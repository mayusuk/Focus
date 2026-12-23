package tui

import (
	"context"
	"errors"
	"fmt"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Open requests (FR-039, US9.2; plan decisions 3, 9 and 10). A click on a
// notification runs focus open, which leaves a request in the store. The
// TUI takes it at its next read after the change counter moves, and opens
// the session as b would. focus --open starts the TUI with a request
// already waiting.

// NoticeFor is how long a notice from focus open stays in the status line:
// longer than other messages, since the developer may first have to find
// the window it couldn't raise.
const NoticeFor = time.Minute

// asked is one request from focus open.
type asked struct {
	// notice is a line to show; session is empty then.
	notice string
	// session is the ID of the session to open, and found its record, nil
	// when there is no such session. err is a failure to look it up.
	session string
	found   *store.Session
	// outside is found for an outside session's ID, nil also when its agent's
	// process is gone, and agent, which only such a request has, its agent's
	// name.
	outside *store.OutsideSession
	agent   string
	err     error
}

// SessionOpener is a view that opens a session, as the Project view does.
type SessionOpener interface {
	OpenSession(m *Model, s store.Session) tea.Cmd
}

// takeAsked claims what focus open asked, and looks up its session. A click
// made while the TUI was away still counts. An outside session killed without
// a hook keeps its row until the poller's next pass, so procs, which may be
// nil, tells whether it still runs. It runs off the UI goroutine.
func takeAsked(ctx context.Context, st *store.Store, procs core.ProcessReader, now time.Time, away store.Away) ([]asked, error) {
	reqs, err := st.TakeUIRequests(ctx, now, away)
	if err != nil {
		return nil, err
	}
	var out []asked
	for _, r := range reqs {
		if r.Kind == store.RequestKindNotice {
			out = append(out, asked{notice: r.Payload})
			continue
		}
		a := asked{session: r.Payload}
		if agent, agentSessionID, ok := store.ParseOutsideID(r.Payload); ok {
			a.agent = agent
			o, err := st.GetOutside(ctx, agent, agentSessionID)
			switch {
			case err == nil:
				// A look-up that fails says nothing, so the row counts.
				if ended, _ := core.OutsideEnded(procs, o); !ended {
					a.outside = &o
				}
			case !errors.Is(err, store.ErrNotFound):
				a.err = err
			}
			out = append(out, a)
			continue
		}
		s, err := st.GetSession(ctx, r.Payload)
		switch {
		case err == nil:
			a.found = &s
		case !errors.Is(err, store.ErrNotFound):
			a.err = err
		}
		out = append(out, a)
	}
	return out, nil
}

// answer does what focus open asked.
func (m *Model) answer(r readDone) tea.Cmd {
	if r.askErr != nil {
		m.Fail("Couldn't read what focus open asked: " + r.askErr.Error())
		// Try again at the next tick, as after a failed read of the counts.
		m.read = false
		return nil
	}
	var cmds []tea.Cmd
	for _, a := range r.asked {
		switch {
		case a.notice != "":
			m.Fail(oneLine(a.notice))
			m.msg.until = m.now().Add(NoticeFor)
		case a.err != nil:
			m.Fail(fmt.Sprintf("Couldn't open session %s: %v", oneLine(a.session), a.err))
		case a.agent != "" && a.outside == nil:
			m.Fail(fmt.Sprintf("That %s session outside Focus has ended", oneLine(core.AgentLabel(a.agent))))
		case a.outside != nil:
			// No view lists the outside sessions yet, so this says where it runs,
			// as b does.
			m.Inform(outsideText(*a.outside))
			m.msg.until = m.now().Add(NoticeFor)
		case a.found == nil:
			// There is nowhere to go, so what the developer is doing stays.
			m.Fail(fmt.Sprintf("Session %s no longer exists", oneLine(a.session)))
		case a.found.Archived:
			// It was put out of sight on purpose, so this only says where it is.
			m.Fail(fmt.Sprintf("%s is archived: it is on the Archived page of %s", label(*a.found), oneLine(a.found.Project)))
		default:
			cmds = append(cmds, m.openSession(*a.found))
		}
	}
	return tea.Batch(cmds...)
}

// outsideText says that an outside session waits, or runs, and where.
func outsideText(o store.OutsideSession) string {
	does := "runs"
	if o.State == core.StateName(rules.Blocked) {
		does = "waits for you"
	}
	return fmt.Sprintf("%s %s %s", oneLine(core.AgentLabel(o.Agent)), does, core.OutsideWhere(o))
}

// openSession leaves Insert mode and any overlay as Esc would, and opens s
// in the Project view.
func (m *Model) openSession(s store.Session) tea.Cmd {
	o, ok := m.views[Project].(SessionOpener)
	if !ok {
		m.Fail("This Focus can't open sessions")
		return nil
	}
	m.cancelInput()
	m.closeOverlays()
	m.pending = nil
	return o.OpenSession(m, s)
}
