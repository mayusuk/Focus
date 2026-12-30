package tui

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Sessions started outside Focus (spec.md, US8, FR-036 to FR-038, What works
// per session origin; Phase 4 plan decisions 7, 8, 11, 12 and 28). They share
// the look of a session's row, but are rows of their own type, so no steering
// or lifecycle command can reach one: selectedSession is false on them.

const (
	// outsideOrigin is the origin column of an outside session (FR-011).
	outsideOrigin = "outside"
	// checkoutMark marks a session that works in the developer's own checkout.
	// The panel explains it with the same mark.
	checkoutMark = "! "
	// CheckoutText is what the panel says of such a session.
	CheckoutText = "Not isolated: it works in your own checkout, beside your own changes. Focus never moves it."
	// PlaceUnreadText is what it says when git couldn't be read in the folder.
	PlaceUnreadText = "Focus couldn't read git in its folder, so it can't tell whether it works in your own checkout."
	// LinkOnlyOutsideText is what the link key says on any other row.
	LinkOnlyOutsideText = "Link works on a session started outside Focus"
	// NoSummaryText stands for the summary of a session that has none yet.
	NoSummaryText = "No summary yet"
)

// outsideRow is one session started outside Focus. Its columns are a session
// row's, drawn from row, which holds the session as one of Focus's would be.
type outsideRow struct {
	o   store.OutsideSession
	at  core.Isolation
	row sessionRow
}

// Key implements Row.
func (r outsideRow) Key() string { return r.row.Key() }

// Text implements Row.
func (r outsideRow) Text() string { return r.row.Text() }

// Render implements Row.
func (r outsideRow) Render(width int, selected bool) string { return r.row.Render(width, selected) }

// outsideKey is the key of o's row, by the ID that notifications name it with.
func outsideKey(o store.OutsideSession) string { return sessionKey(o.ID()) }

// sameProcess reports whether a and b are sessions of one agent process, as
// before and after /clear.
func sameProcess(a, b store.OutsideSession) bool {
	return a.PID != 0 && a.Agent == b.Agent && a.PID == b.PID && a.PIDStarted.Equal(b.PIDStarted)
}

// outsideData is o with what a session's row shows, all of it safe to draw.
// ticket is the one it is linked to, nil when it isn't cached.
func outsideData(projects []config.Project, o store.OutsideSession, ticket *store.Ticket) sessionData {
	sd := sessionData{ticket: ticket, session: store.Session{
		ID: o.ID(), Project: o.Project, Repo: oneLine(outsideRepo(projects, o)), Branch: oneLine(o.Branch),
		Agent: o.Agent, Origin: outsideOrigin, State: o.State, Reason: o.Reason, Summary: o.Summary,
		TicketRepo: o.TicketRepo, TicketNumber: o.TicketNumber,
		Created: o.Created, Updated: o.Updated, StateSince: o.StateSince,
	}}
	// One that doesn't read leaves the second line empty, as for any session.
	sd.waiting, _ = core.ReadWaiting(o.Waiting)
	return sd
}

// outsideRepo is the repo o works in: as the config names it, or else its
// checkout's folder; empty outside git.
func outsideRepo(projects []config.Project, o store.OutsideSession) string {
	if o.CheckoutPath == "" {
		return ""
	}
	for _, p := range projects {
		if p.Name != o.Project {
			continue
		}
		for _, r := range p.Repos {
			if r.Path == "" || r.GitHub.Name == "" {
				continue
			}
			if config.SamePath(r.Path, o.CheckoutPath) || config.SamePath(r.Path, o.WorktreePath) {
				return r.GitHub.String()
			}
		}
	}
	return filepath.Base(o.CheckoutPath)
}

// newOutsideRow is o's row. name takes the ticket's column when it isn't
// linked to a ticket: its summary in a project, and its folder under Other
// sessions.
func newOutsideRow(projects []config.Project, o store.OutsideSession, sd sessionData, name string,
	cols *sessionColumns, now func() time.Time) outsideRow {
	at := core.OutsideIsolation(projects, o)
	if o.TicketNumber == 0 {
		sd.session.TicketTitle = name
	}
	row := newSessionRow(sd, cols, now)
	if at == core.InCheckout {
		row.mark = checkoutMark
	}
	return outsideRow{o: o, at: at, row: row}
}

// unlinkedName is what a session without a ticket is about.
func unlinkedName(o store.OutsideSession) string { return orDefault(oneLine(o.Summary), NoSummaryText) }

// outsideAgent names o in messages: "the Claude Code session".
func outsideAgent(o store.OutsideSession) string {
	return "the " + orDefault(oneLine(core.AgentLabel(o.Agent)), "agent's") + " session"
}

// startSentence is text with its first letter in upper case.
func startSentence(text string) string {
	if text == "" {
		return ""
	}
	return strings.ToUpper(text[:1]) + text[1:]
}

// outsideRefusal says why action can't be done to o, and where to go instead
// (US8.4). Actions that work on it, and those that aren't about a session,
// give an empty text.
func outsideRefusal(action string, o store.OutsideSession) string {
	where := "It runs " + core.OutsideWhere(o)
	switch action {
	case "reply", "approve", "deny":
		return where + ": answer it there"
	case "attach":
		return where + ": go to it there"
	}
	if what := map[string]string{
		"stop": "stop it", "resume": "resume it", "mark-done": "mark it done", "archive": "archive it", "remove": "remove it",
		"clean-up": "clean up after it", "dispatch": "dispatch its ticket", "dispatch-again": "dispatch its ticket",
	}[action]; what != "" {
		return "Focus didn't start this session, so it can't " + what + ". " + where
	}
	return ""
}

// outsidePeek is the panel on an outside session, in at most height lines:
// its state and ticket, where it runs, what it waits on, its summary and its
// latest message, whose end shows when it doesn't fit.
func outsidePeek(k Keys, r outsideRow, width, height int) string {
	o, w := r.o, r.row.sd.waiting
	st, _ := r.row.status()
	glyph, style := stateGlyph(st.State)
	var lines []string
	text := func(t string) { lines = append(lines, wrapText(t, width)...) }
	muted := func(t string) {
		for _, l := range wrapText(t, width) {
			lines = append(lines, styles.muted.Render(l))
		}
	}
	lines = append(lines, ansi.Truncate(style.Render(glyph+" "+r.row.stateText())+
		styles.muted.Render(" · "+oneLine(core.AgentLabel(o.Agent))), width, "…"))
	if o.TicketNumber != 0 {
		lines = append(lines, peekTicket(k, r, r.row.ticketText(), width))
	}
	lines = append(lines, "")

	where := "It runs " + core.OutsideWhere(o)
	if st.State == rules.Blocked {
		where += ": answer it there"
	}
	text(where + ".")
	switch r.at {
	case core.InCheckout:
		for _, l := range wrapItem(checkoutMark, CheckoutText, width) {
			lines = append(lines, styles.blocked.Render(l))
		}
	case core.IsolationUnknown:
		muted(PlaceUnreadText)
	}

	clean := func(s string) string { return strings.TrimSpace(visible(ansi.Strip(s))) }
	said, summary, last := "", clean(o.Summary), clean(o.LastOutput)
	if st.State == rules.Blocked {
		lines = append(lines, "")
		switch st.Reason {
		case rules.Question:
			said = orDefault(clean(w.Question), summary)
			muted("Asks:")
			text(orDefault(said, "Nothing: its turn ended without a message."))
		case rules.Permission:
			text("Wants to use " + orDefault(oneLine(w.Tool), "a tool"))
			for _, l := range inputLines(w.ToolInput) {
				text("  " + l)
			}
		case rules.LimitOrLogin:
			said = clean(w.Message)
			text(limitTitle(oneLine(w.Limit)))
			if said != "" {
				text(said)
			}
		default:
			text(UnclearText)
		}
	}
	if summary != "" && summary != said {
		lines = append(lines, "")
		muted("Summary:")
		text(summary)
	}
	switch last {
	case "":
		lines = append(lines, "")
		muted("No message from it yet.")
	case said, summary:
		// It shows above.
	default:
		lines = append(lines, "")
		muted("Its latest message:")
		message := wrapText(last, width)
		if room := height - len(lines); len(message) > room {
			message = message[len(message)-max(room, 0):]
		}
		lines = append(lines, message...)
	}
	return strings.Join(lines[:min(len(lines), height)], "\n")
}

// outsideGone follows the selected outside session was when its row left the
// list: next is the row that takes its place, the same process's under a new
// session ID as after /clear, and says what became of it otherwise. all are
// the outside sessions there are, and here those in the list.
func outsideGone(was store.OutsideSession, all, here []store.OutsideSession) (next string, says string) {
	for _, o := range here {
		if sameProcess(was, o) {
			return outsideKey(o), ""
		}
	}
	for _, o := range all {
		if outsideKey(o) != outsideKey(was) && !sameProcess(was, o) {
			continue
		}
		if o.Project == "" {
			return "", startSentence(outsideAgent(o)) + " left this project: it now runs " + core.OutsideWhere(o)
		}
		return "", startSentence(outsideAgent(o)) + " is now in project " + oneLine(o.Project)
	}
	// The end comes first: the status line cuts a long folder short.
	return "", startSentence(outsideAgent(was)) + " ended: it ran " + core.OutsideWhere(was)
}

func hasOutside(sessions []store.OutsideSession, key string) bool {
	return slices.ContainsFunc(sessions, func(o store.OutsideSession) bool { return outsideKey(o) == key })
}

// OutsideSelector is a view with a selected outside session, such as the
// Project view.
type OutsideSelector interface {
	SelectedOutside() (store.OutsideSession, bool)
}

// SelectedOutside implements OutsideSelector.
func (v *ProjectView) SelectedOutside() (store.OutsideSession, bool) {
	r, ok := v.selectedOutside()
	return r.o, ok
}

// selectedOutside is the selected row on the page shown, when it is an outside
// session.
func (v *ProjectView) selectedOutside() (outsideRow, bool) {
	r, _ := v.shown().Selected()
	o, ok := r.(outsideRow)
	return o, ok
}

// projects are the projects of the last config that loaded, as the poller goes
// by when it assigns the outside sessions.
func (v *ProjectView) projects() []config.Project {
	if v.lastCfg == nil {
		return nil
	}
	return v.lastCfg.Projects
}

// refuseOutside tells the developer why action can't be done to the selected
// outside session, and reports whether one is selected.
func (v *ProjectView) refuseOutside(m *Model, action string) bool {
	r, ok := v.selectedOutside()
	if ok {
		m.Inform(outsideRefusal(action, r.o))
	}
	return ok
}

// outsideEntries are the outside sessions linked to a ticket, as entries of the
// list, and unlinked the others, in state order.
func (v *ProjectView) outsideEntries() (linked, unlinked []listEntry) {
	for _, od := range v.data.outside {
		o := od.session
		e := listEntry{session: outsideData(v.projects(), o, od.ticket), outside: &o}
		if o.TicketNumber != 0 {
			linked = append(linked, e)
		} else {
			unlinked = append(unlinked, e)
		}
	}
	return linked, orderEntries(unlinked)
}

// outsideRowOf is the row of an outside session's entry, not measured yet.
func (v *ProjectView) outsideRowOf(e listEntry, cols *sessionColumns) outsideRow {
	r := newOutsideRow(v.projects(), *e.outside, e.session, unlinkedName(*e.outside), cols, v.opts.Now)
	if e.outside.TicketNumber == 0 {
		// Its summary is in the ticket's column. The second line falls back on it.
		r.row.sd.waiting.Question = orDefault(r.row.sd.waiting.Question, e.outside.Summary)
		r.row.sd.session.Summary = ""
	}
	return r
}

// outsideHere are the project's outside sessions.
func (v *ProjectView) outsideHere() []store.OutsideSession {
	out := make([]store.OutsideSession, len(v.data.outside))
	for i, od := range v.data.outside {
		out[i] = od.session
	}
	return out
}

// followOutside keeps up with the outside session that was selected on tab page
// before the list was read again. When that tab shows and the session has ended,
// the panel closes; the message waits for Shown, which has the model.
func (v *ProjectView) followOutside(page int, was outsideRow) {
	here := v.outsideHere()
	if hasOutside(here, was.Key()) {
		return
	}
	next, says := outsideGone(was.o, v.data.allOutside, here)
	if next == "" {
		if v.onTab(page) {
			v.closePeek()
			v.gone = says
		}
		return
	}
	for i, r := range v.lists[page].Rows() {
		if r.Key() == next {
			v.lists[page].Select(i)
		}
	}
}

// Shown implements ShownView: it says what became of the outside session that
// was selected, and closes the list of tickets of one that is gone. Where
// showing the data closed the panel, the list gets the focus.
func (v *ProjectView) Shown(m *Model) {
	if v.peekHidden() {
		resetPanes(m, Project)
	}
	if l := v.linker; l != nil && !l.follow() {
		m.cancelInput()
		m.closeOverlays()
		if v.gone == "" {
			v.gone = l.says
		}
	}
	if v.gone != "" {
		m.Inform(v.gone)
		v.gone = ""
	}
}

// OpenOutside moves to outside session o with its panel open: in its project,
// or under Other sessions on the Projects view. b and focus open both land on
// one this way.
func (v *ProjectView) OpenOutside(m *Model, o store.OutsideSession) tea.Cmd {
	v.openLater = nil
	project := o.Project
	if project == "" {
		if v.cfg == nil && v.cfgErr == nil {
			// Only the config tells which project it is in, and Focus is still
			// reading it, as when a click started Focus: openHeld goes on.
			v.openLater = &o
			return nil
		}
		// Focus may not have assigned a new one yet.
		project = core.OutsideProject(v.projects(), o)
	}
	if project != "" {
		page := outsidePage
		if o.TicketNumber != 0 {
			page = runningPage
		}
		return v.openRow(m, project, outsideKey(o), page)
	}
	pv, ok := m.views[Projects].(*ProjectsView)
	if !ok {
		m.Inform(startSentence(outsideAgent(o)) + " runs " + core.OutsideWhere(o))
		return nil
	}
	return pv.openOther(m, o)
}

// openHeld opens the outside session that OpenOutside held back until the
// config was read.
func (v *ProjectView) openHeld(m *Model) tea.Cmd {
	if v.openLater == nil {
		return nil
	}
	m.leaveInput()
	return v.OpenOutside(m, *v.openLater)
}

// The list of tickets to link an outside session to (US8.3, FR-037).

// linkDone is the end of a link, or of taking one away.
type linkDone struct {
	done string
	err  error
}

// linkRow is one choice in the list: a ticket, or none, which unlinks.
type linkRow struct {
	t       store.Ticket
	none    bool
	current bool
}

// Key implements Row.
func (r linkRow) Key() string {
	if r.none {
		return "none"
	}
	return ticketRow{t: r.t}.Key()
}

// Text implements Row.
func (r linkRow) Text() string {
	if r.none {
		return "No ticket"
	}
	return ticketRow{t: r.t}.Text()
}

// Render implements Row.
func (r linkRow) Render(width int, selected bool) string {
	if r.none {
		return ansi.Truncate("No ticket", width, "…")
	}
	const linked = "  linked"
	if r.current && width > 2*len(linked) {
		return ticketRow{t: r.t}.Render(width-len(linked), selected) + styles.review.Render(linked)
	}
	return ticketRow{t: r.t}.Render(width, selected)
}

// linker is the open list of tickets for one outside session.
type linker struct {
	v    *ProjectView
	o    store.OutsideSession
	list *List
	// says is what became of the session, once it is gone.
	says string
}

// openTickets are the project's open tickets, those with a session too.
func (v *ProjectView) openTickets() []store.Ticket {
	var out []store.Ticket
	for _, t := range v.data.tickets.Tickets {
		if !t.OffList {
			out = append(out, t)
		}
	}
	return out
}

func isTicketOf(o store.OutsideSession, t store.Ticket) bool {
	return o.TicketNumber != 0 && o.TicketNumber == t.Number && strings.EqualFold(o.TicketRepo, t.Repo)
}

// setRows lists the tickets as last read, and "No ticket" first when the
// session is linked.
func (l *linker) setRows() {
	var rows []Row
	if l.o.TicketNumber != 0 {
		rows = append(rows, linkRow{none: true})
	}
	tickets := l.v.openTickets()
	for _, t := range tickets {
		rows = append(rows, linkRow{t: t, current: isTicketOf(l.o, t)})
	}
	if len(tickets) == 0 {
		rows = append(rows, NoteRow{ID: "note:tickets", Label: "The project has no open tickets."})
	}
	l.list.SetRows(rows)
}

// follow takes in the session and the tickets as last read, and reports false
// when the session is no longer in the project.
func (l *linker) follow() bool {
	here := l.v.outsideHere()
	key := outsideKey(l.o)
	if !hasOutside(here, key) {
		if key, l.says = outsideGone(l.o, l.v.data.allOutside, here); key == "" {
			return false
		}
	}
	for _, o := range here {
		if outsideKey(o) == key {
			l.o = o
		}
	}
	l.setRows()
	return true
}

// link is L: on an outside session it opens the list of tickets to link it to.
func (v *ProjectView) link(m *Model) tea.Cmd {
	if m.Current().ID() == Projects {
		if pv, ok := m.Current().(*ProjectsView); ok {
			pv.linkOther(m)
		}
		return nil
	}
	if v.onSessionTicket() {
		m.Inform(v.backToRow())
		return nil
	}
	r, ok := v.selectedOutside()
	if !ok {
		m.Inform(v.there(outsidePage, LinkOnlyOutsideText))
		return nil
	}
	if r.o.TicketNumber == 0 && len(v.openTickets()) == 0 {
		b := v.data.tickets
		switch {
		case b.FetchedAt.IsZero() && b.Error != "":
			m.Fail(v.text("Focus couldn't read the project's tickets: %s. {refresh} tries again.", oneLine(b.Error)))
		case b.FetchedAt.IsZero():
			m.Inform("Focus is still reading the project's tickets; try again in a moment")
		default:
			m.Inform("There is no open ticket in " + oneLine(v.Project()) + " to link it to")
		}
		return nil
	}
	l := &linker{v: v, o: r.o, list: &List{}}
	l.setRows()
	l.list.Select(0)
	for i, row := range l.list.Rows() {
		if lr, ok := row.(linkRow); ok && lr.current {
			l.list.Select(i)
		}
	}
	v.linker = l
	m.OpenOverlay(l)
	return nil
}

// linkHint is the hint of L on the selected row.
func (v *ProjectView) linkHint() string {
	if r, ok := v.selectedOutside(); ok && r.o.TicketNumber != 0 {
		return "change ticket"
	}
	return ""
}

// linkActions are the link key, and those of the list it opens.
func (v *ProjectView) linkActions() []Action {
	in := []ViewID{Link}
	return []Action{
		{Name: "link", Views: []ViewID{Project, Projects}, Keys: []string{"L"}, Hint: "link to a ticket", HintNow: v.linkHint, Run: v.link},
		{Name: "link-choose", Views: in, Keys: []string{"enter"}, Hint: "link to the ticket", Run: func(m *Model) tea.Cmd {
			if v.linker == nil {
				return nil
			}
			return v.linker.choose(m)
		}},
		{Name: "link-cancel", Views: in, Keys: []string{"esc", "ctrl+c"}, Hint: "cancel", Run: func(m *Model) tea.Cmd {
			if v.linker != nil {
				v.linker.Cancel(m)
				m.Inform("Nothing changed")
			}
			return nil
		}},
	}
}

// choose links the session to the selected ticket, or ends its link.
func (l *linker) choose(m *Model) tea.Cmd {
	row, ok := l.list.Selected()
	if !ok {
		m.Inform("There is no ticket to choose")
		return nil
	}
	r, st, o := row.(linkRow), m.Store(), l.o
	l.Cancel(m)
	if r.current {
		m.Inform(fmt.Sprintf("It is linked to #%d already", r.t.Number))
		return nil
	}
	if st == nil {
		m.Fail("This Focus can't link sessions")
		return nil
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
		defer cancel()
		if r.none {
			_, err := st.UnlinkOutside(ctx, o.Agent, o.AgentSessionID)
			return linkDone{done: fmt.Sprintf("Unlinked %s from #%d%s", outsideAgent(o), o.TicketNumber, movedTo(outsidePage)), err: err}
		}
		_, err := st.LinkOutside(ctx, o.Agent, o.AgentSessionID, r.t.Repo, r.t.Number)
		if errors.Is(err, store.ErrNotFound) {
			// Either of the two may be gone.
			if _, gone := st.GetOutside(ctx, o.Agent, o.AgentSessionID); gone == nil {
				err = fmt.Errorf("#%d is no longer among the project's tickets", r.t.Number)
			}
		}
		done := fmt.Sprintf("Linked %s to #%d", outsideAgent(o), r.t.Number)
		if o.TicketNumber == 0 {
			done += movedTo(runningPage)
		}
		return linkDone{done: done, err: err}
	}
}

// movedTo ends the message of a link that moves the session to tab page, where
// the developer doesn't follow it.
func movedTo(page int) string { return ": it moved to " + tabs[page].title }

// linked says what a link did.
func (v *ProjectView) linked(m *Model, d linkDone) tea.Cmd {
	switch {
	case errors.Is(d.err, store.ErrNotFound):
		m.Fail("Nothing linked: the session has ended")
	case errors.Is(d.err, store.ErrNoProject):
		m.Fail("Nothing linked: the session is no longer in a project")
	case d.err != nil:
		m.Fail("Couldn't change the link: " + oneLine(d.err.Error()))
	default:
		m.Inform(d.done)
	}
	return m.Reload()
}

// Scope implements Overlay.
func (l *linker) Scope() ViewID { return Link }

// Cancel implements Overlay.
func (l *linker) Cancel(m *Model) {
	m.CloseOverlay()
	l.v.linker = nil
}

// List implements Lister.
func (l *linker) List() *List { return l.list }

// Hints implements Overlay.
func (l *linker) Hints() []KeyHint {
	return []KeyHint{
		{[]string{"link-choose"}, "link"},
		{[]string{"link-cancel"}, "cancel"},
		{[]string{"down", "up"}, "move"},
		{[]string{"search"}, "search"},
		{[]string{"top", "bottom"}, "top/bottom"},
	}
}

// Render implements Overlay.
func (l *linker) Render(width, height int) string {
	return renderListPanel("Link "+outsideAgent(l.o)+" to a ticket", l.list, width, height)
}

// Other sessions, on the Projects view: the outside sessions in no project.

// selectedOther is the selected row when it is an outside session.
func (v *ProjectsView) selectedOther() (outsideRow, bool) {
	r, _ := v.list.Selected()
	o, ok := r.(outsideRow)
	return o, ok
}

// otherRows are the sessions in no project, in state order, under a heading
// with their counts.
func (v *ProjectsView) otherRows() []Row {
	var entries []listEntry
	for _, o := range v.others() {
		entries = append(entries, listEntry{session: outsideData(v.projects(), o, nil), outside: &o})
	}
	if len(entries) == 0 {
		return nil
	}
	var working, blocked int
	cols := &sessionColumns{}
	rows := []Row{nil}
	for _, e := range orderEntries(entries) {
		if e.place() == groupNeedsYou {
			blocked++
		} else {
			working++
		}
		e.session.session.Repo = "" // the folder says it
		r := newOutsideRow(v.projects(), *e.outside, e.session, oneLine(core.ShortPath(e.outside.Folder)), cols, v.opts.Now)
		cols.measure(r.row)
		rows = append(rows, r)
	}
	rows[0] = NoteRow{ID: "heading:other", Label: fmt.Sprintf("%s: Working %d · Blocked %d", OtherSessionsText, working, blocked)}
	return rows
}

// OtherSessionsText heads the outside sessions that are in no project.
const OtherSessionsText = "Other sessions"

// others are the sessions in no project, without those that Focus is about to
// put in one.
func (v *ProjectsView) others() []store.OutsideSession {
	var out []store.OutsideSession
	for _, o := range v.data.outside {
		if o.Project == "" && core.OutsideProject(v.projects(), o) == "" {
			out = append(out, o)
		}
	}
	return out
}

// followOther is followOutside for the Projects view.
func (v *ProjectsView) followOther(was outsideRow) {
	here := v.others()
	if hasOutside(here, was.Key()) {
		return
	}
	all := slices.Clone(v.data.outside)
	for i, o := range all {
		if o.Project == "" {
			all[i].Project = core.OutsideProject(v.projects(), o)
		}
	}
	next, says := outsideGone(was.o, all, here)
	if next == "" {
		v.peekOpen, v.gone = false, says
		return
	}
	v.selectKey = next
	v.selectWanted()
}

// Shown implements ShownView.
func (v *ProjectsView) Shown(m *Model) {
	if v.gone != "" {
		m.Inform(v.gone)
		v.gone = ""
	}
}

// openOther shows the Projects view with session o selected and its panel
// open.
func (v *ProjectsView) openOther(m *Model, o store.OutsideSession) tea.Cmd {
	v.selectKey, v.peekOpen = outsideKey(o), true
	v.selectWanted()
	resetPanes(m, Projects)
	return m.GoTo(Projects)
}

// resetPanes gives the list of view id, Projects or Project, the focus and ends
// the view's zoom, as its panel opens or closes. Both would otherwise outlive
// the panel's pane, and take the keys or the room the next time it opens.
func resetPanes(m *Model, id ViewID) { m.focus[id], m.zoom[id] = 0, false }

// peekHidden reports whether the panel's pane is left out: it shows only while
// it is open on one of the Other sessions, so the projects have the width.
func (v *ProjectsView) peekHidden() bool {
	_, ok := v.selectedOther()
	return !v.peekOpen || !ok
}

// peekAbove draws the panel.
func (v *ProjectsView) peekAbove(width, height int) string {
	r, ok := v.selectedOther()
	if !ok || width <= 0 || height <= 0 {
		return ""
	}
	return outsidePeek(v.keys, r, width, height)
}

// openHint is Enter's hint on one of the Other sessions.
func (v *ProjectsView) openHint() string {
	if _, ok := v.selectedOther(); ok {
		return "peek"
	}
	return ""
}

// linkOther says why the selected row can't be linked: a ticket belongs to a
// project.
func (v *ProjectsView) linkOther(m *Model) {
	r, ok := v.selectedOther()
	switch {
	case !ok:
		m.Inform(LinkOnlyOutsideText)
	case r.at == core.NotInGit:
		m.Inform("Only a session in a project's repo can be linked, and its folder isn't in a git repo")
	default:
		m.Inform(v.text("Its repo must be in a project first: {edit-config} adds it to the config"))
	}
}
