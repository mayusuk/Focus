package tui

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Ticket groups (spec.md, FR-014, FR-040, US10; Phase 3 plan decisions 15
// to 17). The sessions one dispatch started in several repos share a group
// ID, and show as one row in their group state. Enter opens the row to the
// sessions, which work as any other, and closes it again.

// memberIndent is how far an open group's sessions sit under its row.
const memberIndent = 2

// ticketGroup is the unarchived sessions of one group, two or more, in the
// config's repo order.
type ticketGroup struct {
	id       string
	sessions []sessionData
	// repos names each session's repo, in the order of sessions.
	repos []string
}

// statusOf is a session's stored state; one not yet recomputed counts as
// Working, since it is starting.
func statusOf(s store.Session) rules.Status {
	st, _ := core.ParseStatus(s.State, s.Reason)
	return st
}

// needing are the group's sessions that are Blocked or Failed, longest
// waiting first.
func (g ticketGroup) needing() []store.Session {
	all := make([]store.Session, len(g.sessions))
	for i, sd := range g.sessions {
		all[i] = sd.session
	}
	return core.NeedYou(all)
}

// status is the group state (FR-040). A Blocked group's reason is that of
// its longest-waiting Blocked session.
func (g ticketGroup) status() rules.Status {
	var sts []rules.Status
	for _, s := range g.needing() {
		sts = append(sts, statusOf(s))
	}
	for _, sd := range g.sessions {
		sts = append(sts, statusOf(sd.session))
	}
	return rules.GroupState(sts)
}

// since is what the group's place inside its state goes by: for a group
// that needs the developer, the start of its longest wait, and otherwise
// the latest change among its sessions.
func (g ticketGroup) since() time.Time {
	if ns := g.needing(); placeOf(g.status()) == groupNeedsYou && len(ns) > 0 {
		return core.StateSince(ns[0])
	}
	var latest time.Time
	for _, sd := range g.sessions {
		if at := core.StateSince(sd.session); at.After(latest) {
			latest = at
		}
	}
	return latest
}

// finished reports whether every session is Stopped or Done, so that the
// ticket can be dispatched again.
func (g ticketGroup) finished() bool {
	for _, sd := range g.sessions {
		if st := statusOf(sd.session).State; st != rules.Stopped && st != rules.Done {
			return false
		}
	}
	return true
}

// first is the group's first session, which its ticket is read from: every
// session of a group works the same ticket.
func (g ticketGroup) first() sessionData { return g.sessions[0] }

// listEntry is one place in the list's order: a session, or a ticket group.
// With outside set the session was started outside Focus, and session is it as
// its row shows it (outsideData).
type listEntry struct {
	session sessionData
	group   *ticketGroup
	outside *store.OutsideSession
}

func (e listEntry) place() group {
	if e.group != nil {
		return placeOf(e.group.status())
	}
	return placeOf(statusOf(e.session.session))
}

func (e listEntry) since() time.Time {
	if e.group != nil {
		return e.group.since()
	}
	return core.StateSince(e.session.session)
}

func (e listEntry) id() string {
	if e.group != nil {
		return e.group.id
	}
	return e.session.session.ID
}

// groupSessions gathers the sessions that share a group ID into ticket
// groups, each with its sessions in the order of repos. A group with one
// session left is that session.
func groupSessions(sessions []sessionData, repos []config.Repo) []listEntry {
	members := map[string][]sessionData{}
	for _, sd := range sessions {
		if id := sd.session.GroupID; id != "" {
			members[id] = append(members[id], sd)
		}
	}
	var out []listEntry
	for _, sd := range sessions {
		id := sd.session.GroupID
		ss := members[id]
		switch {
		case len(ss) < 2:
			out = append(out, listEntry{session: sd})
		case ss[0].session.ID == sd.session.ID:
			out = append(out, listEntry{group: newTicketGroup(id, ss, repos)})
		}
	}
	return out
}

func newTicketGroup(id string, sessions []sessionData, repos []config.Repo) *ticketGroup {
	at := func(sd sessionData) int {
		i := slices.IndexFunc(repos, func(r config.Repo) bool {
			return strings.EqualFold(r.GitHub.String(), sd.session.Repo)
		})
		if i < 0 {
			return len(repos)
		}
		return i
	}
	g := &ticketGroup{id: id, sessions: slices.Clone(sessions)}
	slices.SortStableFunc(g.sessions, func(a, b sessionData) int { return at(a) - at(b) })
	// The repo's own name is enough, unless two owners' repos share it.
	names := map[string]int{}
	for _, sd := range g.sessions {
		names[strings.ToLower(shortRepo(sd.session))]++
	}
	for _, sd := range g.sessions {
		name := shortRepo(sd.session)
		if names[strings.ToLower(name)] > 1 && sd.session.Repo != "" {
			name = sd.session.Repo
		}
		g.repos = append(g.repos, oneLine(name))
	}
	return g
}

// shortRepo is a session's repo without its owner, or its folder's name.
func shortRepo(s store.Session) string {
	if s.Repo != "" {
		return s.Repo[strings.LastIndex(s.Repo, "/")+1:]
	}
	if s.RepoPath != "" {
		return filepath.Base(s.RepoPath)
	}
	return "session " + s.ID
}

// groupRow is a ticket group's row: its state with the reason and wait, its
// ticket, a second line with each repo's own state, and once all are Done,
// what is left to do (stillOpen).
type groupRow struct {
	g    ticketGroup
	open bool
	cols *sessionColumns
	now  func() time.Time
}

func (r groupRow) Key() string { return groupKey(r.g.id) }

func groupKey(id string) string { return "group:" + id }

// Text is what the row shows, and while it is closed what its sessions'
// rows would, so search finds the group by their branches and repos.
func (r groupRow) Text() string {
	parts := []string{r.stateText(), r.ticketText(), r.reposText(), r.stillOpen()}
	if !r.open {
		for _, m := range r.members() {
			parts = append(parts, m.Text())
		}
	}
	return strings.Join(parts, " ")
}

// members are the rows of the group's sessions.
func (r groupRow) members() []sessionRow {
	out := make([]sessionRow, len(r.g.sessions))
	for i, sd := range r.g.sessions {
		out[i] = newSessionRow(sd, r.cols, r.now)
		out[i].member = r.g.repos[i]
	}
	return out
}

// stateText is the group state, with the wait while Blocked or Failed.
func (r groupRow) stateText() string {
	st := r.g.status()
	text := st.String()
	if placeOf(st) == groupNeedsYou {
		text += " " + age(max(r.now().Sub(r.g.since()), 0))
	}
	return text
}

func (r groupRow) ticketText() string {
	return newSessionRow(r.g.first(), r.cols, r.now).ticketText()
}

// stillOpen says that a Done group's ticket is still open, since no pull
// request of a group closes its ticket (Phase 3 plan decision 13), and is empty
// otherwise.
func (r groupRow) stillOpen() string {
	first := r.g.first()
	if t := first.ticket; r.g.status().State != rules.Done || t == nil || strings.EqualFold(t.State, "closed") {
		return ""
	}
	return fmt.Sprintf("%s#%d is still open, and no pull request closes it: close it on GitHub.",
		oneLine(first.session.TicketRepoName()), first.session.TicketNumber)
}

// reposText is every repo's own state on one line, as plain text.
func (r groupRow) reposText() string {
	var parts []string
	for _, m := range r.members() {
		parts = append(parts, m.member+" "+m.stateText())
	}
	return strings.Join(parts, " · ")
}

// reposLine draws every repo's own state in width columns. When they don't
// all fit, the sessions that need the developer come first, longest waiting
// first, and the ones left out are counted.
func (r groupRow) reposLine(width int) string {
	sep := styles.muted.Render(" · ")
	members := r.members()
	draw := func() []string {
		parts := make([]string, len(members))
		for i, m := range members {
			_, style := stateGlyph(statusOf(m.sd.session).State)
			parts[i] = m.member + " " + style.Render(m.stateText())
		}
		return parts
	}
	if line := strings.Join(draw(), sep); lipgloss.Width(line) <= width {
		return line
	}
	needing := r.g.needing()
	rank := func(m sessionRow) int {
		i := slices.IndexFunc(needing, func(s store.Session) bool { return s.ID == m.sd.session.ID })
		if i < 0 {
			return len(needing)
		}
		return i
	}
	slices.SortStableFunc(members, func(a, b sessionRow) int { return rank(a) - rank(b) })
	parts := draw()
	more := func(shown int) string {
		return styles.muted.Render(fmt.Sprintf(" · %d more", len(parts)-shown))
	}
	for n := len(parts) - 1; n >= 1; n-- {
		if line := strings.Join(parts[:n], sep) + more(n); lipgloss.Width(line) <= width {
			return line
		}
	}
	rest := more(1)
	line := ansi.Truncate(parts[0], max(width-lipgloss.Width(rest), 0), "…") + rest
	return ansi.Truncate(line, max(width, 0), "…")
}

// Render draws the state and the ticket in the list's columns, where the
// ticket has the rest of the line, and each repo's state below, after a
// mark that says whether the group is open. What is left to do follows,
// wrapped.
func (r groupRow) Render(width int, selected bool) string {
	glyph, style := stateGlyph(r.g.status().State)
	w := r.cols.layout(width)[colState]
	state := ansi.Truncate(r.stateText(), w, "…")
	pad := strings.Repeat(" ", max(w-lipgloss.Width(state), 0)+colGap)
	line := style.Render(glyph) + " " + style.Render(state) + pad + r.ticketText()
	mark := "▸ "
	if r.open {
		mark = "▾ "
	}
	lines := []string{
		ansi.Truncate(line, max(width, 0), "…"),
		ansi.Truncate(styles.muted.Render(mark)+r.reposLine(width-glyphW), max(width, 0), "…"),
	}
	if text := r.stillOpen(); text != "" {
		for _, l := range wrapText(text, width-glyphW) {
			lines = append(lines, strings.Repeat(" ", glyphW)+styles.muted.Render(l))
		}
	}
	return strings.Join(lines, "\n")
}

// advice says how to reach the group's sessions, for a key that works on
// one session.
func (r groupRow) advice(k Keys) string {
	how := k.Text(Project, "open it with {peek} and choose a session")
	if r.open {
		how = "choose one of them below it"
	}
	return fmt.Sprintf("%s is a group of %d sessions: %s", ticketName(r.g.first().session), len(r.g.sessions), how)
}

// selectedGroup is the selected row when it is a ticket group's.
func (v *ProjectView) selectedGroup() (groupRow, bool) {
	r, _ := v.shown().Selected()
	g, ok := r.(groupRow)
	return g, ok
}

// SelectedGroup implements GroupSelector. On the page of a session's ticket the
// session isn't in sight either.
func (v *ProjectView) SelectedGroup() (advice string, ok bool) {
	if v.onSessionTicket() {
		return v.backToRow(), true
	}
	if d, ok := v.selectedDone(); ok {
		return d.advice(v.keys), true
	}
	r, ok := v.selectedGroup()
	if !ok {
		return "", false
	}
	return r.advice(v.keys), true
}

// setGroupOpen opens or closes group id's row.
func (v *ProjectView) setGroupOpen(id string, open bool) {
	if v.openGroups == nil {
		v.openGroups = map[string]bool{}
	}
	v.openGroups[id] = open
	v.setRows()
}

// closeGroup is h: it closes the selected ticket group, also from one of
// its sessions, and leaves the group selected. In the same way it closes the
// Done line, also from a session below it or a group that is closed.
func (v *ProjectView) closeGroup(m *Model) tea.Cmd {
	if v.onSessionTicket() {
		m.Inform(v.backToRow())
		return nil
	}
	if v.closesDone() {
		v.setDoneOpen(false)
		return nil
	}
	if r, ok := v.selectedGroup(); ok {
		v.setGroupOpen(r.g.id, false)
		return nil
	}
	if r, ok := v.selectedSession(); ok && r.member != "" {
		v.setGroupOpen(r.sd.session.GroupID, false)
		return nil
	}
	m.Inform(v.there(runningPage, "Select a ticket group, or one of its sessions, to close the group"))
	return nil
}

// closesDone reports whether h closes the Done line rather than a ticket group.
func (v *ProjectView) closesDone() bool {
	if !v.onTab(runningPage) {
		return false
	}
	if _, ok := v.selectedDone(); ok {
		return true
	}
	if g, ok := v.selectedGroup(); ok && g.open {
		return false
	}
	r, _ := v.selectedSession()
	return v.underDone() && r.member == ""
}

const closeDoneHint = "close Done"

// closeHint is the hint of h where it closes the Done line.
func (v *ProjectView) closeHint() string {
	if v.closesDone() {
		return closeDoneHint
	}
	return ""
}

// rowGroup is the group ID of a session's or a ticket group's row.
func rowGroup(r Row) string {
	switch r := r.(type) {
	case groupRow:
		return r.g.id
	case sessionRow:
		return r.sd.session.GroupID
	}
	return ""
}

// relatedRow is the index in rows of row was, or when it isn't there, of what is
// near it: its ticket group's row, or the one session left of the group. It is
// -1 when there is neither.
func relatedRow(rows []Row, was Row) int {
	if was == nil {
		return -1
	}
	if i := slices.IndexFunc(rows, func(r Row) bool { return r.Key() == was.Key() }); i >= 0 {
		return i
	}
	id := rowGroup(was)
	if id == "" {
		return -1
	}
	// A group's row comes before its sessions.
	return slices.IndexFunc(rows, func(r Row) bool { return rowGroup(r) == id })
}

// groupPeek is the panel on a ticket group's row: the group's state and
// ticket, each session's state with what it waits on, and how to reach the
// sessions.
func groupPeek(k Keys, r groupRow, width int) []string {
	glyph, style := stateGlyph(r.g.status().State)
	lines := []string{
		ansi.Truncate(style.Render(glyph+" "+r.stateText()), width, "…"),
		peekTicket(k, r, r.ticketText(), width),
		"",
	}
	for _, m := range r.members() {
		glyph, style := stateGlyph(statusOf(m.sd.session).State)
		lines = append(lines, wrapItem(style.Render(glyph)+" ", m.member+" "+style.Render(m.stateText()), width)...)
		if text := m.waitsOn(); text != "" {
			lines = append(lines, wrapItem("  ", text, width)...)
		}
	}
	lines = append(lines, "")
	muted := func(t string) {
		for _, l := range wrapText(t, width) {
			lines = append(lines, styles.muted.Render(l))
		}
	}
	if r.open {
		muted("Choose a session below the group to work on it.")
	} else {
		muted(k.Text(Project, "{peek} opens the group to its sessions."))
	}
	return lines
}
