package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// The Done line (spec.md, FR-049; docs/plans/2026-12-29-project-tabs-and-ticket-details.md,
// decisions 8, 11 and 14). Running's Done sessions and ticket groups are behind
// one row, the last in state order. Enter opens it to them and closes it again,
// as it does a ticket group. It is closed each time the project is opened from
// the Projects view.

const doneKey = "done"

// doneRow is the Done line.
type doneRow struct {
	// sessions counts the Done sessions, each of a ticket group's too.
	sessions int
	// tickets counts the tickets that a Done group left open (groupRow.stillOpen).
	tickets int
	open    bool
}

// Key implements Row.
func (r doneRow) Key() string { return doneKey }

// Text implements Row. It leaves out the sessions while the line is closed, so
// search doesn't find them.
func (r doneRow) Text() string {
	glyph, _ := stateGlyph(rules.Done)
	text := fmt.Sprintf("%s Done (%d)", glyph, r.sessions)
	switch {
	case r.open || r.tickets == 0:
		return text // while it is open, each group says so itself
	case r.tickets == 1:
		return text + " · 1 ticket still open"
	}
	return fmt.Sprintf("%s · %d tickets still open", text, r.tickets)
}

// Render implements Row.
func (r doneRow) Render(width int, selected bool) string {
	_, style := stateGlyph(rules.Done)
	return style.Render(ansi.Truncate(r.Text(), max(width, 0), "…"))
}

// advice says how to reach the line's sessions, for a key that works on one
// session.
func (r doneRow) advice(k Keys) string {
	what := "1 Done session"
	if r.sessions != 1 {
		what = fmt.Sprintf("%d Done sessions", r.sessions)
	}
	if r.open {
		return "This line is for " + what + ": choose one below it"
	}
	return "This line is for " + what + ": " + k.Text(Project, "open it with {peek} first and choose a session")
}

// newDoneRow is the line over rows, the Done sessions and groups of entries.
func newDoneRow(entries []listEntry, rows []Row, open bool) doneRow {
	out := doneRow{open: open}
	for _, e := range entries {
		if e.group != nil {
			out.sessions += len(e.group.sessions)
		} else {
			out.sessions++
		}
	}
	tickets := map[string]bool{}
	for _, r := range rows {
		if g, ok := r.(groupRow); ok && g.stillOpen() != "" {
			s := g.g.first().session
			tickets[strings.ToLower(fmt.Sprintf("%s#%d", s.TicketRepoName(), s.TicketNumber))] = true
		}
	}
	out.tickets = len(tickets)
	return out
}

// setRunning rebuilds the Running tab's list: the project's sessions and ticket
// groups, and the outside sessions linked to a ticket, in their places, with the
// Done ones behind their line. The selection stays on its row, or near it when
// that went.
func (v *ProjectView) setRunning(linked []listEntry) {
	l := v.lists[runningPage]
	was, had := l.Selected()
	under := v.underDone()
	entries := orderEntries(append(groupSessions(v.data.sessions, v.repos()), linked...))
	if len(entries) == 0 {
		l.SetRows([]Row{NoteRow{ID: "note:sessions", Label: v.emptyText(NoSessionsText, NoSessionsLeftText)}})
		return
	}
	at := slices.IndexFunc(entries, func(e listEntry) bool { return e.place() == groupDone })
	if at < 0 {
		at = len(entries)
	}
	// Also with nothing Done, so that an offer never opens the line later.
	offered := v.takeOffered(entries)
	cols := &sessionColumns{}
	rows := v.headedRows(entries[:at], cols)
	line, shut := len(rows), false
	if done := entries[at:]; len(done) > 0 {
		var below []Row
		for _, e := range done {
			below = append(below, v.rowsOf(e, cols)...)
		}
		selected := had && relatedRow(rows, was) < 0 && relatedRow(below, was) >= 0
		if offered || slices.ContainsFunc(below, v.wanted) || selected && !under && !v.reopening {
			v.doneOpen = true
		}
		shut = selected && !v.doneOpen
		rows = append(rows, newDoneRow(done, below, v.doneOpen))
		if v.doneOpen {
			rows = append(rows, below...)
		}
	}
	cols.measureRows(rows)
	l.SetRows(rows)
	if shut {
		l.Select(line)
	} else if i := relatedRow(rows, was); had && i >= 0 {
		l.Select(i)
	}
}

// offer brings sessions, whose cleanup Focus offers now, out from behind the Done
// line. The selection and the tab stay. While another view shows, the sessions
// may not be Done here yet: then the line opens once they are read.
func (v *ProjectView) offer(sessions []store.Session) {
	if len(sessions) == 0 {
		return
	}
	if v.offered == nil {
		v.offered = map[string]bool{}
	}
	for _, s := range sessions {
		v.offered[s.ID] = true
	}
	v.setRows()
}

// takeOffered reports whether an offered session is behind the Done line, and
// forgets each that is Done, so that the developer can close the line again. A
// Done session of a ticket group that isn't Done is in the group's row.
func (v *ProjectView) takeOffered(entries []listEntry) bool {
	found := false
	for _, e := range entries {
		sessions := []sessionData{e.session}
		if e.group != nil {
			sessions = e.group.sessions
		}
		for _, sd := range sessions {
			if id := sd.session.ID; v.offered[id] && statusOf(sd.session).State == rules.Done {
				delete(v.offered, id)
				found = found || e.place() == groupDone
			}
		}
	}
	return found
}

// underDone reports whether Running's selection is below the Done line.
func (v *ProjectView) underDone() bool {
	l := v.lists[runningPage]
	_, ok := l.Selected()
	i := slices.IndexFunc(l.Rows(), func(r Row) bool { return r.Key() == doneKey })
	return ok && i >= 0 && l.Index() > i
}

// selectedDone is the selected row when it is the Done line.
func (v *ProjectView) selectedDone() (doneRow, bool) {
	r, _ := v.shown().Selected()
	d, ok := r.(doneRow)
	return d, ok
}

// setDoneOpen opens or closes the Done line. Closing it from below selects it.
func (v *ProjectView) setDoneOpen(open bool) {
	v.doneOpen = open
	v.setRows()
	if open {
		// The line is the last row, so in a long list the sessions would open
		// out of sight.
		l := v.lists[runningPage]
		l.Reveal(l.Len() - 1)
	}
}

// donePeek is the panel on the Done line: its text, and how to reach its
// sessions.
func donePeek(k Keys, r doneRow, width int) []string {
	text := "Choose a session below the line to work on it."
	if !r.open {
		text = k.Text(Project, "{peek} opens the line to its sessions.")
	}
	lines := []string{r.Render(width, false), ""}
	for _, l := range wrapText(text, width) {
		lines = append(lines, styles.muted.Render(l))
	}
	return lines
}
