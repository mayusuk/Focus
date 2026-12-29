package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// The Project view's empty states (FR-045); Keys.Text fills in the keys.
const (
	NoSessionsText     = "No sessions yet. Pick a ticket and press {dispatch} to dispatch."
	EmptyBacklogText   = "The backlog is empty"
	LoadingBacklogText = "Loading the backlog…"
	NoMatchText        = "No tickets match the filter. {back} clears it."
	// These two are for a project that isn't in the config.
	NoBacklogText      = "This project isn't in the config, so it has no backlog here. Its sessions work as usual."
	NoSessionsLeftText = "No sessions left."
)

// The pages of the first pane.
const (
	sessionsPage = iota
	archivedPage
)

// noAssignee is the filter's word for tickets with no assignee, as GitHub's
// search writes it.
const noAssignee = "no:assignee"

// ProjectOptions configures the Project view.
type ProjectOptions struct {
	// Refresh asks the poller to list the tickets now (core.Poller's
	// Refresh); nil when nothing polls.
	Refresh func()
	// Now is the clock, for wait times and a stale backlog's age; time.Now
	// when nil.
	Now func() time.Time
	// Dispatch starts a session (core.Dispatcher's Dispatch); nil when
	// this Focus can't dispatch.
	Dispatch func(ctx context.Context, req core.DispatchRequest) (core.Dispatched, error)
	// Drivers are the agents Focus can start, which the dispatch picker
	// offers and checks when it opens.
	Drivers core.Drivers
	// Steer steers sessions from the peek panel (core.Dispatcher's
	// commands); nil when this Focus can't.
	Steer Steer
	// Capture reads the last lines of a session's pane, for the peek panel
	// (core.Dispatcher's Capture, which refuses a session Focus can't
	// reach); nil when this Focus can't.
	Capture func(s store.Session, lines int) (string, error)
	// Attach attaches the terminal to a session (core.Dispatcher's
	// CheckAttach and Attach); nil when this Focus can't.
	Attach Attacher
	// PeekEvery overrides PeekEvery; zero takes the default.
	PeekEvery time.Duration
	// Scheduler is what the workflow scheduler knows now (core.Scheduler's
	// State), for the header. It is read as the view is drawn, so it must not
	// wait; nil when no workflow starts sessions here.
	Scheduler func() core.SchedulerState
}

// ProjectView is the Project view (spec.md, Views): one project's sessions
// in state order (FR-014), each with its row (FR-011), then its backlog
// (FR-003), which a filter narrows (FR-004). Its archived sessions have a
// page of their own beside those. The peek panel's pane sits beside the list.
type ProjectView struct {
	opts ProjectOptions
	// list is the Sessions page's list, and archived the Archived page's.
	list     *List
	archived *List
	panes    []*Pane
	// keys names the keys in the view's texts.
	keys Keys

	// mu guards project, which Load reads off the UI goroutine.
	mu      sync.Mutex
	project string

	// What the view shows, changed only on the UI goroutine.
	data   projectData
	loaded bool
	filter backlogFilter
	// choosing is set while the filter is being typed, so the labels and
	// assignees to choose from show above the list.
	choosing bool

	// The config, which names the project's agent, model and repos for a
	// dispatch, as the Projects view last read it.
	cfg    *config.Config
	cfgErr error
	// lastCfg is the config last read without an error, which is the one an
	// attach uses, and by which workflows go on starting sessions.
	lastCfg *config.Config
	// picker is the dispatch picker while it is open, and pickers counts
	// those opened, so a late agent check finds its own.
	picker  *picker
	pickers int
	// starting holds the tickets being dispatched, by their keys, whose rows
	// show Starting…; selectKey is the row to select once it shows, such as
	// the session a dispatch made.
	starting  map[string]*startingTicket
	selectKey string
	// attaching is the session whose check before an attach is running,
	// empty when none is, and attachGen counts the checks started, so a
	// late one that isn't the latest is dropped.
	attaching string
	attachGen int
	// resuming holds the sessions whose resume is running.
	resuming map[string]bool
	// busy says what is being done to a session: a check, an archive, a
	// removal or a cleanup, one at a time.
	busy map[string]string

	// peek is the peek panel's state.
	peek peekState
	// openGroups holds the IDs of the ticket groups whose sessions show.
	openGroups map[string]bool

	// linker is the open list of tickets to link an outside session to, and gone
	// what became of the outside session that was selected, for Shown to say.
	linker *linker
	gone   string
	// openLater is the outside session to open once the config is read, nil for
	// none.
	openLater *store.OutsideSession
}

// projectData is what Load reads from the store for one project.
type projectData struct {
	project  string
	sessions []sessionData
	// archived are the project's archived sessions, the latest first.
	archived []sessionData
	backlog  store.TicketSet
	// active are every project's unarchived sessions, and taken the tickets
	// ever dispatched, for how the workflow stands.
	active []store.Session
	taken  []store.TakenTicket
	// outside are the project's sessions started outside Focus, allOutside those
	// of every project and none, and tickets the project's cached tickets, to
	// link one to.
	outside    []outsideTicket
	allOutside []store.OutsideSession
	tickets    store.TicketSet
}

// outsideTicket is an outside session with the ticket it is linked to, nil when
// it has none or the ticket isn't cached.
type outsideTicket struct {
	session store.OutsideSession
	ticket  *store.Ticket
}

// sessionData is one session with what its row shows beside it: its
// ticket as the tracker last gave it, and its branch's pull request.
type sessionData struct {
	session store.Session
	ticket  *store.Ticket
	pr      *store.PullRequest
	waiting core.Waiting
	// held are the permission requests a Blocked: permission session
	// holds for the panel, oldest first.
	held []core.HeldPermission
}

// NewProjectView returns the Project view, showing no project until the
// Projects view names one.
func NewProjectView(opts ProjectOptions) *ProjectView {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	v := &ProjectView{opts: opts, list: &List{Empty: "Loading…"}, archived: &List{Empty: "Loading…"}}
	v.peek.requests = &List{}
	v.panes = []*Pane{
		{Weight: 3, Pages: []*Page{
			{Title: "Sessions", List: v.list, Above: v.above, Status: v.status},
			{Title: "Archived", List: v.archived},
		}},
		// The peek panel: what the selected session shows, above the
		// permission requests it holds. Closed, it leaves the list the width.
		{Weight: 2, Pages: []*Page{{Title: "Peek", List: v.peek.requests, Above: v.peekAbove}}, Hidden: v.peekHidden},
	}
	return v
}

// SetKeys implements KeyNamer.
func (v *ProjectView) SetKeys(k Keys) { v.keys = k }

// text is a text of the view's, with the keys of the actions it names
// (Keys.Text).
func (v *ProjectView) text(format string, args ...any) string {
	return v.keys.Text(Project, format, args...)
}

func (v *ProjectView) ID() ViewID     { return Project }
func (v *ProjectView) Panes() []*Pane { return v.panes }

// Title is the project's name.
func (v *ProjectView) Title() string {
	if p := v.Project(); p != "" {
		return p
	}
	return "Project"
}

// List returns the list of sessions and tickets.
func (v *ProjectView) List() *List { return v.list }

// onArchived reports whether the Archived page shows.
func (v *ProjectView) onArchived() bool { return v.panes[0].PageIndex() == archivedPage }

// shown is the list on the page shown, whose selection the keys, the hints
// and the peek panel go by.
func (v *ProjectView) shown() *List { return v.panes[0].Page().List }

// SelectedSession returns the selected row's session on the page shown, and
// false when the selection is not a session.
func (v *ProjectView) SelectedSession() (store.Session, bool) {
	r, ok := v.selectedSession()
	return r.sd.session, ok
}

// Project returns the name of the project shown.
func (v *ProjectView) Project() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.project
}

// ShowProject makes the view show project name. A different project starts
// with nothing loaded and no filter.
func (v *ProjectView) ShowProject(name string) {
	v.mu.Lock()
	same := v.project == name
	v.project = name
	v.mu.Unlock()
	if same {
		return
	}
	v.data, v.loaded, v.filter, v.choosing = projectData{}, false, backlogFilter{}, false
	v.openGroups, v.gone = nil, ""
	v.closePeek()
	for _, l := range []*List{v.list, v.archived} {
		l.SetRows(nil)
		l.Select(0)
	}
	v.panes[0].ShowPage(sessionsPage)
}

// Actions are the view's own: dispatch a ticket, or a finished session's
// ticket again; close a ticket group; filter and refresh the backlog; the
// peek panel's; archive, remove and clean up; attach; link an outside session
// to a ticket; and b, which jumps to the next blocked session from any view.
// The dispatch picker's and the link list's come with them, in their own
// scopes.
func (v *ProjectView) Actions() []Action {
	in := []ViewID{Project}
	actions := append(append(v.peekActions(), v.lifecycleActions()...), v.attachActions()...)
	actions = append(append(actions, v.pickerActions()...), v.linkActions()...)
	return append(actions,
		Action{Name: "dispatch", Views: in, Keys: []string{"d"}, Hint: "dispatch", Run: v.dispatch},
		Action{Name: "dispatch-again", Views: in, Keys: []string{"ctrl+d"}, Hint: "dispatch again", Run: v.dispatchAgain},
		Action{Name: "close-group", Views: in, Keys: []string{"h", "left"}, Hint: "close group", Run: v.closeGroup},
		Action{Name: "filter", Views: in, Keys: []string{"f"}, Hint: "filter backlog", Run: v.openFilter},
		Action{Name: "refresh", Views: in, Keys: []string{"R"}, Hint: "refresh backlog", Run: v.refresh},
	)
}

// Hints puts first what a first-time user needs next, so that it shows at 80
// columns (SC-008): on a session's row, clean up when it is Done and has a
// worktree, the peek panel's answers and attach when they apply to its state;
// on a ticket group's row, Enter, and dispatch once every session is Stopped
// or Done; on a ticket, dispatch. The jump to the next blocked session follows
// on every row, and then what else applies: diff, dispatch once the session is
// Stopped or Done, mark done and stop, and archive and remove, which come
// early once the agent has ended. The Archived page's hints leave out what
// works only on the Sessions page, and zoom shows only while the panel is
// open, since it is refused without it.
func (v *ProjectView) Hints() []string {
	out := v.peekHints()
	move := []string{"down", "up", "search"}
	if !v.peekHidden() {
		move = append(move, "zoom")
	}
	move = append(move, "back", "command-line")
	r, isSession := v.selectedSession()
	_, isOutside := v.selectedOutside()
	if v.onArchived() {
		if isSession {
			out = append(out, "archive", "remove")
		}
		out = append(out, "jump-next-blocked", "next-page")
		if isSession {
			out = append(out, "diff")
		}
		return append(out, move...)
	}
	tail := []string{"filter", "refresh"}
	if g, isGroup := v.selectedGroup(); (isGroup && g.g.finished()) || (!isGroup && !isSession && !isOutside) {
		out = append(out, "dispatch")
	}
	out = append(out, "jump-next-blocked")
	if isOutside {
		out = append(out, "diff")
	}
	if isSession {
		out = append(out, "diff")
		if v.refusal("stop", r) != "" {
			out = append(out, "dispatch")
		}
		for _, name := range []string{"mark-done", "stop"} {
			if v.refusal(name, r) == "" {
				out = append(out, name)
			}
		}
		if r.member != "" {
			out = append(out, "close-group")
		}
		switch st, _ := r.status(); st.State {
		case rules.Stopped, rules.Failed, rules.Done:
			tail = append([]string{"archive", "remove"}, tail...)
		default:
			tail = append(tail, "archive", "remove")
		}
	}
	out = append(append(append(out, tail...), "next-page"), move...)
	if v.notInConfig() {
		out = slices.DeleteFunc(out, func(name string) bool { return name == "dispatch" || name == "filter" || name == "refresh" })
	}
	return out
}

// LastConfig implements ConfigKeeper.
func (v *ProjectView) LastConfig() *config.Config { return v.lastCfg }

// notInConfig reports whether the config loaded without the project shown,
// as after it was renamed or taken out. Its sessions stay; its backlog, which
// nothing refreshes any more, doesn't show.
func (v *ProjectView) notInConfig() bool {
	name := v.Project()
	return name != "" && v.cfg != nil && v.cfgErr == nil && v.cfg.Project(name) == nil
}

// Load reads the project's sessions and archived sessions, each with its
// ticket and pull request, and its backlog.
func (v *ProjectView) Load(ctx context.Context, st *store.Store) (any, error) {
	name := v.Project()
	d := projectData{project: name}
	if name == "" {
		return d, nil
	}
	sessions, err := st.ProjectSessions(ctx, name)
	if err != nil {
		return nil, err
	}
	if d.sessions, err = loadSessions(ctx, st, sessions); err != nil {
		return nil, err
	}
	archived, err := st.ArchivedSessions(ctx, name)
	if err != nil {
		return nil, err
	}
	if d.archived, err = loadSessions(ctx, st, archived); err != nil {
		return nil, err
	}
	if d.backlog, err = st.Backlog(ctx, name); err != nil {
		return nil, err
	}
	if d.allOutside, err = st.OutsideSessions(ctx); err != nil {
		return nil, err
	}
	if d.outside, err = loadOutside(ctx, st, name, d.allOutside); err != nil {
		return nil, err
	}
	if len(d.outside) > 0 {
		if d.tickets, err = st.Tickets(ctx, name); err != nil {
			return nil, err
		}
	}
	if v.opts.Scheduler != nil {
		if d.active, err = st.ActiveSessions(ctx); err != nil {
			return nil, err
		}
		if d.taken, err = st.TakenTickets(ctx); err != nil {
			return nil, err
		}
	}
	return d, nil
}

// loadOutside picks project's sessions out of all, and reads their tickets.
func loadOutside(ctx context.Context, st *store.Store, project string, all []store.OutsideSession) ([]outsideTicket, error) {
	var out []outsideTicket
	for _, o := range all {
		if o.Project != project {
			continue
		}
		ot := outsideTicket{session: o}
		if o.TicketNumber != 0 {
			t, err := st.Ticket(ctx, project, o.TicketRepo, o.TicketNumber)
			switch {
			case err == nil:
				ot.ticket = &t
			case !errors.Is(err, store.ErrNotFound):
				return nil, err
			}
		}
		out = append(out, ot)
	}
	return out, nil
}

// loadSessions reads what the rows of sessions show beside them.
func loadSessions(ctx context.Context, st *store.Store, sessions []store.Session) ([]sessionData, error) {
	var out []sessionData
	for _, s := range sessions {
		sd := sessionData{session: s}
		if s.TicketNumber != 0 {
			t, err := st.Ticket(ctx, s.Project, s.TicketRepoName(), s.TicketNumber)
			switch {
			case err == nil:
				sd.ticket = &t
			case !errors.Is(err, store.ErrNotFound):
				return nil, err
			}
		}
		if s.Repo != "" && s.Branch != "" {
			pr, err := st.GetPR(ctx, s.Repo, s.Branch)
			switch {
			case err == nil:
				sd.pr = &pr
			case !errors.Is(err, store.ErrNotFound):
				return nil, err
			}
		}
		// A Waiting that doesn't read leaves the second line empty rather
		// than failing the whole view.
		sd.waiting, _ = core.ReadWaiting(s.Waiting)
		if status, ok := core.ParseStatus(s.State, s.Reason); ok && status.State == rules.Blocked && status.Reason == rules.Permission {
			held, err := core.HeldPermissions(ctx, st, s.ID)
			if err != nil {
				return nil, err
			}
			sd.held = held
		}
		out = append(out, sd)
	}
	return out, nil
}

// Show takes in what Load read, unless it is another project's.
func (v *ProjectView) Show(data any) {
	d, ok := data.(projectData)
	if !ok || d.project != v.Project() {
		return
	}
	v.data, v.loaded = d, true
	v.settleStarting()
	// A row about to be selected leaves the last one behind.
	pending := v.selectKey != ""
	was, isOutside := v.selectedOutside()
	v.setRows()
	if isOutside && !pending {
		v.followOutside(was)
	}
}

// Clear closes the peek panel, or else clears an active filter, so Esc
// does that before it goes back. The filter is the Sessions page's, so on
// the Archived page Esc leaves it.
func (v *ProjectView) Clear(m *Model) bool {
	if v.peek.open {
		v.closePeek()
		resetPanes(m, Project)
		return true
	}
	if v.filter.empty() || v.onArchived() {
		return false
	}
	v.filter = backlogFilter{}
	v.setRows()
	m.Inform("Filter cleared")
	return true
}

// refresh asks the poller to list the tickets now.
func (v *ProjectView) refresh(m *Model) tea.Cmd {
	if v.notInConfig() {
		m.Inform(NoBacklogText)
		return nil
	}
	if v.opts.Refresh == nil {
		m.Inform("Focus isn't polling GitHub, so there is nothing to refresh")
		return nil
	}
	v.opts.Refresh()
	m.Inform("Refreshing the backlog…")
	return nil
}

// openFilter opens the filter line, which narrows the backlog as it is
// typed: labels, @assignees and no:assignee, separated by commas. Tab
// completes from what the backlog holds; Enter keeps the filter, and Esc
// puts back the one before.
func (v *ProjectView) openFilter(m *Model) tea.Cmd {
	if v.notInConfig() {
		m.Inform(NoBacklogText)
		return nil
	}
	if v.onArchived() {
		m.Inform(v.text("The filter narrows the backlog, on the Sessions page: {next-page} goes there"))
		return nil
	}
	before := v.filter
	v.choosing = true
	return m.StartInput(Prompt{
		Label: "filter: ",
		Text:  before.text,
		OnChange: func(m *Model, text string) {
			v.filter = parseFilter(v.typed(text))
			v.setRows()
		},
		OnSubmit: func(m *Model, text string) tea.Cmd {
			v.choosing = false
			v.filter = parseFilter(text)
			v.setRows()
			return nil
		},
		OnCancel: func(m *Model) {
			v.choosing = false
			v.filter = before
			v.setRows()
		},
		Complete: v.completeFilter,
	})
}

// typed is the filter text as far as it applies while it is being typed:
// the last word counts once it names one of the choices, so a word half
// typed doesn't empty the list.
func (v *ProjectView) typed(text string) string {
	i := strings.LastIndex(text, ",")
	last := strings.TrimSpace(text[i+1:])
	for _, c := range v.choices() {
		if strings.EqualFold(c, last) {
			return text
		}
	}
	if i < 0 {
		return ""
	}
	return text[:i]
}

// completeFilter completes the filter's last word from the labels and
// assignees the backlog holds.
func (v *ProjectView) completeFilter(m *Model, text string) string {
	head, word := "", text
	if i := strings.LastIndex(text, ","); i >= 0 {
		head, word = text[:i+1]+" ", text[i+1:]
	}
	word = strings.TrimSpace(word)
	var names []string
	for _, c := range v.choices() {
		if strings.HasPrefix(strings.ToLower(c), strings.ToLower(word)) {
			names = append(names, c)
		}
	}
	switch len(names) {
	case 0:
		m.Fail(fmt.Sprintf("No label or assignee starts with “%s”", word))
		return text
	case 1:
		return strings.TrimLeft(head, " ") + names[0]
	}
	m.Inform(strings.Join(names, "  "))
	shared := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(strings.ToLower(n), strings.ToLower(shared)) {
			shared = shared[:len(shared)-1]
		}
	}
	if len(shared) < len(word) {
		return text
	}
	return strings.TrimLeft(head, " ") + shared
}

// choices are what the filter can name: the backlog's labels, its
// assignees as @login, and no:assignee.
func (v *ProjectView) choices() []string {
	labels, assignees := v.seen()
	out := append([]string(nil), labels...)
	for _, a := range assignees {
		out = append(out, "@"+a)
	}
	return append(out, noAssignee)
}

// seen returns the labels and assignees of the backlog's tickets, each
// once, in alphabetical order without case.
func (v *ProjectView) seen() (labels, assignees []string) {
	add := func(list []string, seen map[string]bool, names []string) []string {
		for _, n := range names {
			if k := strings.ToLower(n); !seen[k] {
				seen[k] = true
				list = append(list, n)
			}
		}
		return list
	}
	ls, as := map[string]bool{}, map[string]bool{}
	for _, t := range v.data.backlog.Tickets {
		labels = add(labels, ls, t.Labels)
		assignees = add(assignees, as, t.Assignees)
	}
	byName := func(list []string) {
		sort.Slice(list, func(i, j int) bool { return strings.ToLower(list[i]) < strings.ToLower(list[j]) })
	}
	byName(labels)
	byName(assignees)
	return labels, assignees
}

// above is how the workflow stands, when the header has no room for it, and
// what the filter can name while it is being typed.
func (v *ProjectView) above(width, height int) string {
	var parts []string
	if text := v.standingText(); text != "" && height >= standingMinHeight && !v.standingFits(v.panes[0].statusRoom(width)) {
		parts = append(parts, strings.Join(wrapItem("", text, width), "\n"))
	}
	if v.choosing {
		parts = append(parts, v.choicesText(width))
	}
	return strings.Join(parts, "\n")
}

// choicesText lists what the filter can name.
func (v *ProjectView) choicesText(width int) string {
	labels, assignees := v.seen()
	var lines []string
	if len(labels) == 0 && len(assignees) == 0 {
		lines = wrapItem("", styles.muted.Render("The backlog's tickets have no labels or assignees; no:assignee matches them all."), width)
	} else {
		if len(labels) > 0 {
			lines = append(lines, wrapItem(styles.muted.Render("Labels: "), oneLine(strings.Join(labels, ", ")), width)...)
		}
		as := []string{}
		for _, a := range assignees {
			as = append(as, "@"+oneLine(a))
		}
		as = append(as, noAssignee)
		lines = append(lines, wrapItem(styles.muted.Render("Assignees: "), strings.Join(as, ", "), width)...)
	}
	lines = append(lines, wrapItem("", styles.muted.Render("Separate them with commas; Tab completes."), width)...)
	return strings.Join(append(lines, ""), "\n")
}

// status is the pane header's: the active filter, a stale backlog's age and
// error, and how the workflow stands, when that fits in room.
func (v *ProjectView) status(room int) string {
	parts := v.statusParts()
	if text := v.standingText(); text != "" && v.standingFits(room) {
		parts = append(parts, text)
	}
	return strings.Join(parts, statusSep())
}

func statusSep() string { return styles.muted.Render(" · ") }

// statusParts are what the header says beside how the workflow stands.
func (v *ProjectView) statusParts() []string {
	var parts []string
	if !v.filter.empty() {
		parts = append(parts, styles.review.Render("Backlog filter: "+v.filter.String()))
	}
	if text := v.staleText(); text != "" {
		parts = append(parts, styles.blocked.Render(text))
	}
	return parts
}

// staleText says the backlog is stale, how old it is and why: "Backlog
// stale 1h: gh: HTTP 502". Empty while the last refresh worked.
func (v *ProjectView) staleText() string {
	b := v.data.backlog
	if !v.loaded || b.Error == "" || v.notInConfig() {
		return ""
	}
	if b.FetchedAt.IsZero() {
		return "Backlog didn't load: " + b.Error
	}
	return fmt.Sprintf("Backlog stale %s: %s", age(v.opts.Now().Sub(b.FetchedAt)), b.Error)
}

// group is a session's or a ticket group's place in the list (FR-014):
// Blocked and Failed first, then Ready for review, Working, Stopped and Done.
type group int

const (
	groupNeedsYou group = iota
	groupReview
	groupWorking
	groupStopped
	groupDone
)

var groupNames = map[group]string{
	groupNeedsYou: "Needs you",
	groupReview:   "Ready for review",
	groupWorking:  "Working",
	groupStopped:  "Stopped",
	groupDone:     "Done",
}

// placeOf is the place of a session, or a ticket group, in state st.
func placeOf(st rules.Status) group {
	switch st.State {
	case rules.Blocked, rules.Failed:
		return groupNeedsYou
	case rules.ReadyForReview:
		return groupReview
	case rules.Stopped:
		return groupStopped
	case rules.Done:
		return groupDone
	}
	return groupWorking
}

// orderEntries sorts sessions and ticket groups into their places; inside
// one, the longest wait first for Blocked and Failed, and the newest to
// enter its state first otherwise.
func orderEntries(entries []listEntry) []listEntry {
	out := append([]listEntry(nil), entries...)
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		pa, pb := a.place(), b.place()
		if pa != pb {
			return pa < pb
		}
		ta, tb := a.since(), b.since()
		if !ta.Equal(tb) {
			if pa == groupNeedsYou {
				return ta.Before(tb)
			}
			return ta.After(tb)
		}
		return a.id() < b.id()
	})
	return out
}

// repos are the project's repos in the config's order, none while the
// config isn't read.
func (v *ProjectView) repos() []config.Repo {
	if v.cfg == nil {
		return nil
	}
	if p := v.cfg.Project(v.Project()); p != nil {
		return p.Repos
	}
	return nil
}

// setRows rebuilds the list: the sessions and ticket groups in their places,
// each place under its heading, then the outside sessions with no ticket under
// Unlinked, then the backlog under its own. An open
// group's sessions follow its row, whatever their own state.
func (v *ProjectView) setRows() {
	v.setArchived()
	if !v.loaded {
		v.list.Empty = "Loading…"
		v.list.SetRows(nil)
		return
	}
	var rows []Row
	linked, unlinked := v.outsideEntries()
	entries := orderEntries(append(groupSessions(v.data.sessions, v.repos()), linked...))
	if len(entries) == 0 && len(unlinked) == 0 {
		text := NoSessionsText
		if v.notInConfig() {
			text = NoSessionsLeftText
		}
		rows = append(rows, NoteRow{ID: "note:sessions", Label: v.text(text)})
	}
	cols := &sessionColumns{}
	inPlace := map[group]int{}
	for _, e := range entries {
		inPlace[e.place()]++
	}
	for i, e := range entries {
		g := e.place()
		if i == 0 || entries[i-1].place() != g {
			rows = append(rows, NoteRow{ID: fmt.Sprint("heading:", g), Label: fmt.Sprintf("%s (%d)", groupNames[g], inPlace[g])})
		}
		if e.outside != nil {
			rows = append(rows, v.outsideRowOf(e, cols))
			continue
		}
		if e.group == nil {
			r := newSessionRow(e.session, cols, v.opts.Now)
			cols.measure(r)
			rows = append(rows, r)
			continue
		}
		r := groupRow{g: *e.group, open: v.groupOpen(*e.group), cols: cols, now: v.opts.Now}
		cols.measureGroup(r)
		rows = append(rows, r)
		if r.open {
			for _, m := range r.members() {
				cols.measure(m)
				rows = append(rows, m)
			}
		}
	}
	if len(unlinked) > 0 {
		rows = append(rows, NoteRow{ID: "heading:unlinked", Label: fmt.Sprintf("Unlinked (%d)", len(unlinked))})
		for _, e := range unlinked {
			rows = append(rows, v.outsideRowOf(e, cols))
		}
	}
	rows = append(rows, v.backlogRows()...)
	v.list.Empty = ""
	was, had := v.list.Selected()
	v.list.SetRows(rows)
	if had {
		v.selectSession(was)
		v.selectRelated(was)
	}
	if v.selectKey == "" {
		return
	}
	for i, r := range rows {
		if v.wanted(r) {
			v.list.Select(i)
			v.selectKey = ""
			break
		}
	}
}

// wanted reports whether r is the row to select: selectKey's, or the one
// session left of the ticket group it names, once no more of that group's
// are on their way.
func (v *ProjectView) wanted(r Row) bool {
	if r.Key() == v.selectKey {
		return true
	}
	s, ok := r.(sessionRow)
	if !ok || s.sd.session.GroupID == "" || groupKey(s.sd.session.GroupID) != v.selectKey {
		return false
	}
	for _, st := range v.starting {
		if st.group == s.sd.session.GroupID {
			return false
		}
	}
	return true
}

// setArchived rebuilds the Archived page: each archived session with the same
// row as the others (US13.6), and how many there are in the page's title.
func (v *ProjectView) setArchived() {
	page := v.panes[0].Pages[archivedPage]
	if !v.loaded {
		page.Title = "Archived"
		v.archived.SetRows(nil)
		return
	}
	page.Title = fmt.Sprintf("Archived (%d)", len(v.data.archived))
	rows := []Row{}
	cols := &sessionColumns{}
	for _, sd := range v.data.archived {
		r := newSessionRow(sd, cols, v.opts.Now)
		cols.measure(r)
		rows = append(rows, r)
	}
	if len(rows) == 0 {
		rows = append(rows, NoteRow{ID: "note:archived", Label: v.text(NoArchivedText)})
	}
	v.archived.SetRows(rows)
}

// groupOpen reports whether group g's sessions show. A session about to be
// selected, as b and focus open do, opens its group.
func (v *ProjectView) groupOpen(g ticketGroup) bool {
	for _, sd := range g.sessions {
		if v.selectKey == sessionKey(sd.session.ID) {
			if v.openGroups == nil {
				v.openGroups = map[string]bool{}
			}
			v.openGroups[g.id] = true
		}
	}
	return v.openGroups[g.id]
}

// backlogRows are the backlog's heading and its tickets, or a note saying
// why there are none.
func (v *ProjectView) backlogRows() []Row {
	if v.notInConfig() {
		return []Row{NoteRow{ID: "heading:backlog", Label: "Backlog"}, NoteRow{ID: "note:backlog", Label: NoBacklogText}}
	}
	b := v.data.backlog
	all := v.backlogTickets()
	shown := v.filter.apply(all)
	heading := fmt.Sprintf("Backlog (%d)", len(all))
	if !v.filter.empty() {
		heading = fmt.Sprintf("Backlog (%d of %d)", len(shown), len(all))
	}
	rows := []Row{NoteRow{ID: "heading:backlog", Label: heading}}
	switch {
	case len(all) == 0 && b.FetchedAt.IsZero() && b.Error == "":
		// No fetch has finished yet.
		return []Row{NoteRow{ID: "heading:backlog", Label: "Backlog"}, NoteRow{ID: "note:backlog", Label: LoadingBacklogText}}
	case len(all) == 0 && b.FetchedAt.IsZero():
		return []Row{NoteRow{ID: "heading:backlog", Label: "Backlog"},
			NoteRow{ID: "note:backlog", Label: v.text("Focus couldn't read the backlog: %s. {refresh} tries again.", b.Error)}}
	}
	if b.Error != "" {
		// The header says so too, but a narrow one cuts the error short.
		rows = append(rows, NoteRow{ID: "note:stale", Label: v.text(
			"This list is from %s ago; the last refresh failed: %s. {refresh} tries again.", age(v.opts.Now().Sub(b.FetchedAt)), b.Error)})
	}
	switch {
	case len(all) == 0:
		return append(rows, NoteRow{ID: "note:backlog", Label: EmptyBacklogText})
	case len(shown) == 0:
		return append(rows, NoteRow{ID: "note:backlog", Label: v.text(NoMatchText)})
	}
	for _, t := range shown {
		key := dispatchTicket{id: tracker.TicketID{Repo: t.Repo, Number: t.Number}}.key()
		rows = append(rows, ticketRow{t: t, starting: v.starting[key] != nil})
	}
	return rows
}

// backlogFilter is the filter as typed, and what it means.
type backlogFilter struct {
	text string
	f    tracker.Filter
}

// parseFilter reads a filter: words separated by commas, each a label, an
// @assignee or no:assignee.
func parseFilter(text string) backlogFilter {
	out := backlogFilter{text: strings.TrimSpace(text)}
	for _, w := range strings.Split(text, ",") {
		w = strings.TrimSpace(w)
		switch {
		case w == "" || w == "@":
		case strings.EqualFold(w, noAssignee):
			out.f.Unassigned = true
		case strings.HasPrefix(w, "@"):
			out.f.Assignees = append(out.f.Assignees, w[1:])
		default:
			out.f.Labels = append(out.f.Labels, w)
		}
	}
	return out
}

func (f backlogFilter) empty() bool { return f.f.Empty() }

// String is the filter as the header shows it.
func (f backlogFilter) String() string {
	var words []string
	words = append(words, f.f.Labels...)
	for _, a := range f.f.Assignees {
		words = append(words, "@"+a)
	}
	if f.f.Unassigned {
		words = append(words, noAssignee)
	}
	return strings.Join(words, ", ")
}

// apply narrows tickets with github-tracker's filter (FR-004).
func (f backlogFilter) apply(tickets []store.Ticket) []store.Ticket {
	if f.empty() {
		return tickets
	}
	var out []store.Ticket
	for _, t := range tickets {
		if f.f.Match(tracker.Ticket{Repo: t.Repo, Number: t.Number, Labels: t.Labels, Assignees: t.Assignees}) {
			out = append(out, t)
		}
	}
	return out
}

// ticketRow is one backlog ticket: its number and title, and its repo,
// labels and assignees as room allows. While it is being dispatched, it
// says Starting… instead of its labels and assignees.
type ticketRow struct {
	t        store.Ticket
	starting bool
}

func (r ticketRow) Key() string { return fmt.Sprintf("ticket:%s#%d", r.t.Repo, r.t.Number) }

func (r ticketRow) Text() string {
	if r.starting {
		return fmt.Sprintf("#%d %s %s Starting…", r.t.Number, oneLine(r.t.Title), r.t.Repo)
	}
	return oneLine(fmt.Sprintf("#%d %s %s %s %s", r.t.Number, r.t.Title, r.t.Repo,
		strings.Join(r.t.Labels, " "), strings.Join(r.t.Assignees, " ")))
}

// Render draws "○ #12 Title", then the repo, labels and assignees on the
// right. As the width narrows, the assignees go, then the labels, then the
// title is cut, down to 16 columns, before the repo goes too.
func (r ticketRow) Render(width int, selected bool) string {
	left := fmt.Sprintf("○ #%d %s", r.t.Number, oneLine(r.t.Title))
	if r.starting {
		left = fmt.Sprintf("◐ #%d %s", r.t.Number, oneLine(r.t.Title))
		return r.layout(left, []string{"Starting… · " + r.t.Repo}, width)
	}
	metas := []string{r.t.Repo}
	if len(r.t.Labels) > 0 {
		metas = append(metas, metas[len(metas)-1]+" · "+oneLine(strings.Join(r.t.Labels, ", ")))
	}
	if len(r.t.Assignees) > 0 {
		as := make([]string, len(r.t.Assignees))
		for i, a := range r.t.Assignees {
			as[i] = "@" + oneLine(a)
		}
		metas = append(metas, metas[len(metas)-1]+" · "+strings.Join(as, ", "))
	}
	return r.layout(left, metas, width)
}

// layout draws left with the widest of metas that fits on the right, the
// first of them down to a title cut to 16 columns, and left alone after
// that.
func (r ticketRow) layout(left string, metas []string, width int) string {
	line := func(meta string, room int) string {
		l := ansi.Truncate(left, room, "…")
		gap := width - lipgloss.Width(l) - lipgloss.Width(meta)
		return l + strings.Repeat(" ", gap) + styles.muted.Render(meta)
	}
	for i := len(metas) - 1; i >= 0; i-- {
		if room := width - lipgloss.Width(metas[i]) - colGap; room >= lipgloss.Width(left) {
			return line(metas[i], room)
		}
	}
	leftMin := min(lipgloss.Width(left), 16+len(fmt.Sprint(r.t.Number)))
	if room := width - lipgloss.Width(metas[0]) - colGap; room >= leftMin {
		return line(metas[0], room)
	}
	return ansi.Truncate(left, width, "…")
}
