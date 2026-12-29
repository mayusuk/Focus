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
	// said is the last failure of each workflow in each project since a start
	// there worked. An agent that is logged out fails again every minute, and
	// is news once. Projects that share a workflow can differ in their agents,
	// and so in their failures.
	said map[startPlace]string
}

// startPlace is a workflow in one of its projects.
type startPlace struct{ workflow, project string }

// read takes in the starts that ended since the last time.
func (w *startWatch) read() {
	if w.take == nil {
		return
	}
	for _, s := range w.take() {
		place := startPlace{s.Workflow, s.Project}
		switch {
		case s.Err == nil:
			delete(w.said, place)
			w.started = append(w.started, s)
		case errors.Is(s.Err, core.ErrHasSession), errors.Is(s.Err, core.ErrTaken):
			// The developer dispatched the ticket first, so nothing failed.
		case w.said[place] != s.Err.Error():
			if w.said == nil {
				w.said = map[startPlace]string{}
			}
			w.said[place] = s.Err.Error()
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
		m.Fail(withStartWarnings(text, fs))
		return
	}
	ss := w.started
	w.started = nil
	if len(ss) == 1 {
		m.Inform(withStartWarnings(fmt.Sprintf("%s started %s", oneLine(ss[0].Workflow), startedTicket(ss[0])), ss))
		return
	}
	names := make([]string, len(ss))
	for i, s := range ss {
		names[i] = oneLine(s.Workflow) + " " + startedTicket(s)
	}
	m.Inform(withStartWarnings(fmt.Sprintf("Workflows started %d sessions: %s", len(ss), strings.Join(names, ", ")), ss))
}

// withStartWarnings is text followed by the problems the starts ss carried on
// past, each with its ticket when there are several starts.
func withStartWarnings(text string, ss []core.WorkflowStart) string {
	var warnings []string
	for _, s := range ss {
		for _, w := range s.Dispatched.Warnings {
			if len(ss) > 1 {
				w = startedTicket(s) + ": " + w
			}
			warnings = append(warnings, oneLine(w))
		}
	}
	if len(warnings) > 0 {
		text = strings.TrimRight(text, ". ") + "."
	}
	return withWarnings(text, warnings)
}

// startedTicket names a start's ticket and project: "#12 in api".
func startedTicket(s core.WorkflowStart) string {
	return fmt.Sprintf("#%d in %s", s.Ticket.Number, oneLine(s.Project))
}

// standingMinHeight is the least height of a pane's content in which the
// workflow's line may take room from the list.
const standingMinHeight = 8

// standingFits reports whether how the workflow stands fits in room columns
// of tab page's header, after what else that says.
func (v *ProjectView) standingFits(page, room int) bool {
	parts := append(v.statusParts(page), v.standingOn(page))
	return lipgloss.Width(strings.Join(parts, statusSep())) <= room
}

// standingOn is how the workflow stands as tab page shows it: always on
// Running, whose sessions it is about, and on Backlog while a problem keeps it
// from starting any, since a project with nothing running is watched there.
func (v *ProjectView) standingOn(page int) string {
	text, problem := v.standing()
	switch {
	case text == "":
	case problem && (page == runningPage || page == backlogPage):
		return styles.blocked.Render(text)
	case page == runningPage:
		return styles.muted.Render(text)
	}
	return ""
}

// standing says how the project's workflow with auto_start stands: that it
// starts tickets and how many sessions run, or why it waits, and whether that
// is a problem. The text is empty for a project without one.
func (v *ProjectView) standing() (text string, problem bool) {
	if v.opts.Scheduler == nil || !v.loaded || v.lastCfg == nil {
		return "", false
	}
	p := v.lastCfg.Project(v.Project())
	if p == nil {
		return "", false
	}
	now := v.opts.Now()
	st, ok := core.StandingOf(core.StandingFacts{Project: *p, Sessions: v.data.active, Taken: v.data.taken,
		Backlog: v.data.backlog, State: v.opts.Scheduler(), Now: now})
	if !ok {
		return "", false
	}
	name := oneLine(st.Workflow)
	running := fmt.Sprintf(" · %d of %d running", st.Running, st.Limit)
	why := ""
	switch st.Wait {
	case core.NotWaiting:
		return name + " starts your tickets" + running, false
	case core.WaitTicket:
		if st.Start.Err != nil {
			why = "no ticket of yours left, and " + startFailure(st.Start, p.Name)
			break
		}
		// Nothing is wrong.
		if st.Running == 0 {
			running = ""
		}
		return name + " waits: no ticket of yours left" + running, false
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
			return name + " waits for the backlog", false
		default:
			why = "the backlog is " + age(now.Sub(b.FetchedAt)) + " old"
		}
	case core.WaitAgent:
		why = oneLine(core.AgentProblem(st.Err))
	case core.WaitRetry:
		// Its next start may be of another ticket, so this promises none.
		why = startFailure(st.Start, p.Name)
	}
	if st.Running == 0 {
		running = ""
	}
	return name + " waits: " + why + running, true
}

// startFailure says which start failed and why, and in which project unless
// that is the one shown.
func startFailure(f core.StartFailure, shown string) string {
	where := fmt.Sprintf("#%d", f.Ticket.Number)
	if f.Project != shown {
		where += " in " + oneLine(f.Project)
	}
	return where + " couldn't start: " + oneLine(f.Err.Error())
}
