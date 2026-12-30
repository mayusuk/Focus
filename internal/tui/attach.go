package tui

import (
	"context"
	"fmt"
	"io"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
)

// Attach and jump (spec.md, J3.1, J3.4, J4; US3.3 to US3.5; FR-018,
// FR-019, FR-038, SC-003). a attaches the terminal to the selected session
// in place: Bubble Tea steps aside while tmux runs in the same window, and
// Focus comes back on the same view, on the same session, once the client
// detaches. b moves to the next Blocked or Failed session, in any project or in
// none, and opens its peek panel.

// NothingBlockedText is what b says when no session is Blocked or Failed, one
// started outside Focus included.
const NothingBlockedText = "Nothing is blocked"

// AttachCheckTimeout bounds the check before an attach.
const AttachCheckTimeout = 10 * time.Second

// Attacher attaches the terminal to a session: core.Dispatcher's
// CheckAttach and Attach.
type Attacher interface {
	// CheckAttach refuses an attach that can't be made, with the reason.
	CheckAttach(ctx context.Context, id string) (store.Session, error)
	// Attach releases the session's held permission requests, then attaches
	// the terminal and returns when the developer detaches.
	Attach(ctx context.Context, id string) error
}

// The messages of attach and jump.
type (
	// attachChecked is what the check before an attach found.
	attachChecked struct {
		gen      int
		id, name string
		err      error
	}
	// attachDone is the end of an attach: the client detached, or it
	// failed.
	attachDone struct {
		id, name string
		err      error
	}
	// jumpFound lists the Blocked and Failed sessions, longest waiting
	// first, for b, and the outside ones, which come after them.
	jumpFound struct {
		sessions []store.Session
		outside  []store.OutsideSession
		err      error
	}
)

// attachActions are the view's attach and jump.
func (v *ProjectView) attachActions() []Action {
	return []Action{
		{Name: "attach", Views: []ViewID{Project}, Keys: []string{"a"}, Hint: "attach", Run: v.attach},
		// b works in every view, help included; while attached, keys go to the agent.
		{Name: "jump-next-blocked", Overlays: []ViewID{Help}, Keys: []string{"b"}, Hint: "next blocked", Run: v.jump},
	}
}

// attach checks the selected session can be attached to, off the UI
// goroutine; receiveAttach attaches once it can. While a check runs, a
// second a is ignored, so a double tap attaches once.
func (v *ProjectView) attach(m *Model) tea.Cmd {
	r, ok := v.target(m, "attach", "attach to")
	if !ok || v.refuse(m, "attach", r) {
		return nil
	}
	a := v.opts.Attach
	if a == nil {
		m.Fail("This Focus can't attach to sessions")
		return nil
	}
	if v.attaching != "" {
		return nil
	}
	id, name := r.sd.session.ID, label(r.sd.session)
	v.attachGen++
	v.attaching = id
	gen := v.attachGen
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), AttachCheckTimeout)
		defer cancel()
		_, err := a.CheckAttach(ctx, id)
		return attachChecked{gen: gen, id: id, name: name, err: err}
	}
}

// stillOn reports whether the developer is still on session id: the Project
// view shows, in Normal mode with no overlay or ticket's page, with that session
// selected. A
// command that comes back late, after the developer moved on or started
// typing, must not take the terminal or the keyboard.
func (v *ProjectView) stillOn(m *Model, id string) bool {
	if m.Current().ID() != Project || m.Mode() != Normal || m.Overlay() != nil || v.ticket != nil {
		return false
	}
	r, ok := v.selectedSession()
	return ok && r.sd.session.ID == id
}

// attachExec runs an attach while Bubble Tea has stepped aside. The host's
// Attach takes the process's own terminal, so the program's input and
// output are not passed on.
type attachExec struct{ run func() error }

func (e attachExec) Run() error        { return e.run() }
func (attachExec) SetStdin(io.Reader)  {}
func (attachExec) SetStdout(io.Writer) {}
func (attachExec) SetStderr(io.Writer) {}

// receiveAttach takes the messages of an attach.
func (v *ProjectView) receiveAttach(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case attachChecked:
		if msg.gen != v.attachGen || v.attaching != msg.id {
			return nil
		}
		v.attaching = ""
		if msg.err == nil && !v.stillOn(m, msg.id) {
			m.Inform(v.text("Didn't attach to %s: you moved on while Focus checked it. {attach} tries again.", msg.name))
			return nil
		}
		if msg.err != nil {
			m.Fail(fmt.Sprintf("Can't attach to %s: %v", msg.name, msg.err))
			return nil
		}
		a, id := v.opts.Attach, msg.id
		return tea.Exec(attachExec{run: func() error { return a.Attach(context.Background(), id) }}, func(err error) tea.Msg {
			return attachDone{id: msg.id, name: msg.name, err: err}
		})
	case attachDone:
		if msg.err != nil {
			m.Fail(fmt.Sprintf("The attach to %s ended with an error: %v", msg.name, msg.err))
		} else {
			m.Inform("Back from " + msg.name + ". It keeps running.")
		}
		// Bubble Tea handled nothing while the terminal was attached, so the
		// view and its cursor are as they were: reload the session's state.
		return m.Reload()
	}
	return nil
}

// jump lists the Blocked and Failed sessions off the UI goroutine, for
// receiveJump.
func (v *ProjectView) jump(m *Model) tea.Cmd {
	st := m.Store()
	if st == nil {
		m.Inform(NothingBlockedText)
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
		defer cancel()
		ss, outside, err := blockedSessions(ctx, st)
		return jumpFound{sessions: ss, outside: outside, err: err}
	}
}

// jumpedFrom is the key of the row b moves on from: the session the Project
// view shows selected, or is about to, as after a b whose view hasn't loaded
// yet, or one of the Projects view's Other sessions. It is empty elsewhere,
// where b starts from the longest waiting.
func (v *ProjectView) jumpedFrom(m *Model) string {
	switch cur := m.Current().(type) {
	case *ProjectView:
		if strings.HasPrefix(v.selectKey, sessionKey("")) {
			return v.selectKey
		}
		switch r, _ := v.shown().Selected(); r.(type) {
		case sessionRow, outsideRow:
			return r.Key()
		}
	case *ProjectsView:
		if cur.selectKey != "" {
			return cur.selectKey
		}
		if r, ok := cur.selectedOther(); ok {
			return r.Key()
		}
	}
	return ""
}

// blockedSessions are the sessions that are Blocked or Failed, in every
// project, longest waiting first, and then the outside sessions that are.
func blockedSessions(ctx context.Context, st *store.Store) ([]store.Session, []store.OutsideSession, error) {
	all, err := st.ActiveSessions(ctx)
	if err != nil {
		return nil, nil, err
	}
	outside, err := st.OutsideSessions(ctx)
	if err != nil {
		return nil, nil, err
	}
	return core.NeedYou(all), core.OutsideNeedYou(outside), nil
}

// receiveJump moves to the session after the one b moved on from, or the
// longest waiting, with the peek panel open. The outside sessions come last,
// since Focus can only say where they run (Phase 4 plan decision 12).
func (v *ProjectView) receiveJump(m *Model, msg jumpFound) tea.Cmd {
	if msg.err != nil {
		m.Fail("Couldn't look for blocked sessions: " + msg.err.Error())
		return nil
	}
	type stop struct {
		key  string
		open func() tea.Cmd
	}
	var stops []stop
	for _, s := range msg.sessions {
		stops = append(stops, stop{sessionKey(s.ID), func() tea.Cmd { return v.OpenSession(m, s) }})
	}
	for _, o := range msg.outside {
		stops = append(stops, stop{outsideKey(o), func() tea.Cmd { return v.OpenOutside(m, o) }})
	}
	if len(stops) == 0 {
		m.Inform(NothingBlockedText)
		return nil
	}
	if m.overlay != nil {
		// Whatever is open now closes, not only the help b was pressed in: by
		// the time the list came, help may have closed over the picker, or a
		// picker opened. The line being typed in it goes with it.
		m.cancelInput()
		m.closeOverlays()
	}
	// The session to move on from is read now, not when b was pressed, so
	// a second b before the first one's list came moves on from the first.
	after := v.jumpedFrom(m)
	next := stops[0]
	for i, s := range stops {
		if s.key == after {
			next = stops[(i+1)%len(stops)]
			break
		}
	}
	return next.open()
}

// OpenSession moves to session s: its project's view, with s selected and
// the peek panel open; a session in a ticket group opens its group. b and
// focus open both land on a session this way.
func (v *ProjectView) OpenSession(m *Model, s store.Session) tea.Cmd {
	v.openLater = nil
	return v.openRow(m, s.Project, sessionKey(s.ID), runningPage)
}

// openRow shows project with the row called key selected, now or once it is
// read, and the peek panel open, on the tab that holds the row. Until it is read
// that is page, where the row belongs as far as the caller knows. A ticket's page
// closes.
func (v *ProjectView) openRow(m *Model, project, key string, page int) tea.Cmd {
	v.switchTo(project)
	v.firstTab, v.reopening = false, false
	v.closeTicket()
	v.panes[0].ShowPage(page)
	v.selectKey, v.showKey = key, true
	if v.loaded {
		v.setRows()
	}
	var cmds []tea.Cmd
	if !v.peek.open {
		v.peek.open = true
		v.peek.gen++
		cmds = append(cmds, v.readPane(v.peek.gen))
	}
	// The list has the focus, and the panel shows beside it.
	resetPanes(m, Project)
	return tea.Batch(append(cmds, m.GoTo(Project))...)
}
