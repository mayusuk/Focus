package tui

import (
	"errors"
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"

	"github.com/mayusuk/focus/internal/core"
)

// A workflow starts sessions on its own (US14), so the developer hears of it
// as of a merge (merged.go): with a message in the status line, once they
// don't type and no other message shows. How the workflow stands is in the
// Project view's header.

// startWatch holds what workflows started, or couldn't, until it is said.
type startWatch struct {
	// take is Options.WorkflowStarts.
	take            func() []core.WorkflowStart
	started, failed []core.WorkflowStart
	// said is each workflow's last failure since a start of its worked. An
	// agent that is logged out fails again every minute, and is news once.
	said map[string]string
}

// read takes in the starts that ended since the last time.
func (w *startWatch) read() {
	if w.take == nil {
		return
	}
	for _, s := range w.take() {
		switch {
		case s.Err == nil:
			delete(w.said, s.Workflow)
			w.started = append(w.started, s)
		case errors.Is(s.Err, core.ErrHasSession), errors.Is(s.Err, core.ErrTaken):
			// The developer dispatched the ticket first, so nothing failed.
		case w.said[s.Workflow] != s.Err.Error():
			if w.said == nil {
				w.said = map[string]string{}
			}
			w.said[s.Workflow] = s.Err.Error()
			w.failed = append(w.failed, s)
		}
	}
}

// announceStarted says which starts failed, or else which worked, all in one
// message; the others wait for the next one.
func (m *Model) announceStarted() {
	w := &m.started
	if (len(w.started) == 0 && len(w.failed) == 0) || m.mode != Normal || m.msg.text != "" {
		return
	}
	if fs := w.failed; len(fs) > 0 {
		w.failed = nil
		last := fs[len(fs)-1]
		text := fmt.Sprintf("%s couldn't start %s: %s", oneLine(last.Workflow), startedTicket(last), oneLine(last.Err.Error()))
		if len(fs) > 1 {
			text = fmt.Sprintf("%d workflow starts failed. The last: %s", len(fs), text)
		}
		m.Fail(withWarnings(text, last.Dispatched.Warnings))
		return
	}
	ss := w.started
	w.started = nil
	if len(ss) == 1 {
		m.Inform(withWarnings(fmt.Sprintf("%s started %s", oneLine(ss[0].Workflow), startedTicket(ss[0])), ss[0].Dispatched.Warnings))
		return
	}
	names := make([]string, len(ss))
	for i, s := range ss {
		names[i] = oneLine(s.Workflow) + " " + startedTicket(s)
	}
	m.Inform(fmt.Sprintf("Workflows started %d sessions: %s", len(ss), strings.Join(names, ", ")))
}

// startedTicket names a start's ticket and project: "#12 in api".
func startedTicket(s core.WorkflowStart) string {
	return fmt.Sprintf("#%d in %s", s.Ticket.Number, oneLine(s.Project))
}

// standingMinHeight is the least height of a pane's content in which the
// workflow's line may take room from the list.
const standingMinHeight = 8

// standingFits reports whether how the workflow stands fits in room columns
// of the header, after what else that says.
func (v *ProjectView) standingFits(room int) bool {
	parts := append(v.statusParts(), v.standingText())
	return lipgloss.Width(strings.Join(parts, statusSep())) <= room
}

// standingText says how the project's workflow with auto_start stands: that
// it starts tickets and how many sessions run, or why it waits. It is empty
// for a project without one.
func (v *ProjectView) standingText() string {
	if v.opts.Scheduler == nil || !v.loaded || v.lastCfg == nil {
		return ""
	}
	p := v.lastCfg.Project(v.Project())
	if p == nil {
		return ""
	}
	now := v.opts.Now()
	st, ok := core.StandingOf(core.StandingFacts{Project: *p, Sessions: v.data.active, Taken: v.data.taken,
		Backlog: v.data.backlog, State: v.opts.Scheduler(), Now: now})
	if !ok {
		return ""
	}
	name := oneLine(st.Workflow)
	running := fmt.Sprintf(" · %d of %d running", st.Running, st.Limit)
	why := ""
	switch st.Wait {
	case core.NotWaiting:
		return styles.muted.Render(name + " starts your tickets" + running)
	case core.WaitTicket:
		// Nothing is wrong, so it isn't lit.
		if st.Running == 0 {
			running = ""
		}
		return styles.muted.Render(name + " waits: no ticket of yours left" + running)
	case core.WaitFailed:
		where := ticketName(st.Failed)
		if st.Failed.Project != p.Name {
			where += " in " + oneLine(st.Failed.Project)
		}
		why = where + " failed and holds its slot"
	case core.WaitLogin:
		why = "your GitHub login can't be read: " + oneLine(st.Err.Error())
	case core.WaitBacklog:
		b := v.data.backlog
		switch {
		case b.Error != "":
			why = "the last backlog refresh failed"
		case b.FetchedAt.IsZero():
			return styles.muted.Render(name + " waits for the backlog")
		default:
			why = "the backlog is " + age(now.Sub(b.FetchedAt)) + " old"
		}
	case core.WaitAgent:
		why = oneLine(core.AgentProblem(st.Err))
	case core.WaitRetry:
		why = "the last start failed, and it tries again within a minute"
	}
	if st.Running == 0 {
		running = ""
	}
	return styles.blocked.Render(name + " waits: " + why + running)
}
