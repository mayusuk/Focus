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

// The Project view's empty states (FR-045); Keys.Text fills in the keys. The
// Archived tab's is NoArchivedText.
const (
	NoSessionsText     = "No sessions yet. {tab-backlog} goes to the backlog: pick a ticket there and press {dispatch} to dispatch."
	NoOutsideText      = "No outside sessions. A Claude Code or Codex session you start in a terminal, in one of this project's repos, shows here from its first prompt, once focus hooks install has added Focus's hooks."
	EmptyBacklogText   = "The backlog is empty. A new issue on GitHub shows here; {refresh} looks for one now."
	LoadingBacklogText = "Loading the backlog…"
	NoMatchText        = "No tickets match the filter. {back} clears it."
	// These are for a project that isn't in the config. AddProjectText says
	// what to do next; %s is the key that opens the config.
	NoBacklogText      = "This project isn't in the config, so it has no backlog here. Its sessions work as usual."
	NoSessionsLeftText = "No sessions left."
	NoOutsideLeftText  = "This project isn't in the config, so sessions started outside Focus don't show here."
	AddProjectText     = "To use the project again, add it to the config: {back} goes back to the projects, and %s there opens it."
)

// The first pane's pages, which are the view's tabs (FR-051), in order.
const (
	runningPage = iota
	outsidePage
	backlogPage
	archivedPage
	numPages
)

// tabs are each tab's name, what stands for it in a narrow header, and the
// action and key that show it.
var tabs = [numPages]struct{ title, short, action, key string }{
	runningPage:  {"Running", "Run", "tab-running", "1"},
	outsidePage:  {"Outside", "Out", "tab-outside", "2"},
	backlogPage:  {"Backlog", "Back", "tab-backlog", "3"},
	archivedPage: {"Archived", "Arch", "tab-archived", "4"},
}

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

// ProjectView is the Project view (spec.md, Views): one project in four tabs
// (FR-051). Running has the sessions Focus or a workflow started, and the
// outside ones linked to a ticket, in state order (FR-014), each with its row
// (FR-011). Outside has the other outside sessions, Backlog the tickets
// (FR-003), which a filter narrows (FR-004), and Archived the archived
// sessions. The peek panel's pane sits beside the list, and a ticket's page takes
// the place of both (FR-052).
type ProjectView struct {
	opts ProjectOptions
	// lists are the tabs' lists, each with a selection of its own.
	lists [numPages]*List
	panes []*Pane
	// keys names the keys in the view's texts.
	keys Keys

	// mu guards project and opened, which Load reads off the UI goroutine.
	// opened counts the times the Projects view opened a project here.
	mu      sync.Mutex
	project string
	opened  int

	// What the view shows, changed only on the UI goroutine.
	data   projectData
	loaded bool
	filter backlogFilter
	// firstTab is set from when the Projects view opens a project until the
	// first tab is chosen, by the read made on opening it or by the developer.
	firstTab bool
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
	// the session a dispatch made, and showKey says to show its tab then too.
	starting  map[string]*startingTicket
	selectKey string
	showKey   bool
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
	// ticket is the ticket page, nil while it is closed, and ticketScroll where
	// it is scrolled to.
	ticket       *ticketPage
	ticketScroll Scroll
	slowText     slowText
	// openGroups holds the IDs of the ticket groups whose sessions show.
	openGroups map[string]bool
	// doneOpen is set while the Done line's sessions show. reopening is set from
	// when the Projects view opens the project until the read made on opening it
	// is back: until then the line stays closed when the selected session is Done.
	doneOpen, reopening bool
	// offered are the sessions whose cleanup was offered here, by ID, until the
	// view has them as Done.
	offered map[string]bool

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
	project string
	// opened is ProjectView.opened as the read started.
	opened   int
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
	v := &ProjectView{opts: opts}
	v.peek.requests = &List{}
	pages := make([]*Page, numPages)
	for i := range pages {
		v.lists[i] = &List{Empty: "Loading…"}
		pages[i] = &Page{Title: tabs[i].title, List: v.lists[i], Tab: func() Tab { return v.tab(i) }}
	}
	for _, i := range []int{runningPage, backlogPage} {
		pages[i].Above = func(width, height int) string { return v.above(i, width, height) }
		pages[i].Status = func(room int) string { return v.status(i, room) }
	}
	v.panes = []*Pane{
		{Weight: 3, Pages: pages, Hidden: func() bool { return v.ticket != nil }},
		// The peek panel: what the selected session shows, above the
		// permission requests it holds. Closed, it leaves the list the width.
		{Weight: 2, Pages: []*Page{{Title: "Peek", List: v.peek.requests, Above: v.peekAbove}}, Hidden: func() bool { return v.peekHidden() || v.ticket != nil }},
		v.newTicketPane(),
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

// onTab reports whether the tab at page shows.
func (v *ProjectView) onTab(page int) bool { return v.panes[0].PageIndex() == page }

// tab is the tab at page as the header shows it (FR-051). Both of its numbers
// count sessions, as the status line does, so a ticket group of two counts as
// two (plan decision 11). Archived sessions are out of the counts, so that tab
// has no badge.
func (v *ProjectView) tab(page int) Tab {
	t := Tab{Key: v.keys.key(Project, tabs[page].action), Name: tabs[page].title, Short: tabs[page].short, Count: -1}
	if !v.loaded {
		return t
	}
	switch page {
	case runningPage:
		linked := v.outsideOn(page)
		t.Count = len(v.data.sessions) + len(linked)
		sessions := make([]store.Session, len(v.data.sessions))
		for i, sd := range v.data.sessions {
			sessions[i] = sd.session
		}
		t.Badge = len(core.NeedYou(sessions)) + len(core.OutsideNeedYou(linked))
	case outsidePage:
		unlinked := v.outsideOn(page)
		t.Count, t.Badge = len(unlinked), len(core.OutsideNeedYou(unlinked))
	case backlogPage:
		if n := len(v.backlogTickets()); !v.notInConfig() && (n > 0 || !v.data.backlog.FetchedAt.IsZero()) {
			t.Count = n
		}
	case archivedPage:
		t.Count = len(v.data.archived)
	}
	return t
}

// outsideOn are the outside sessions on tab page: those linked to a ticket on
// Running, and the others on Outside.
func (v *ProjectView) outsideOn(page int) []store.OutsideSession {
	return slices.DeleteFunc(v.outsideHere(), func(o store.OutsideSession) bool {
		return (o.TicketNumber != 0) != (page == runningPage)
	})
}

// showTab shows the tab at page, also from a ticket's page. On the one that shows
// it does nothing more, but the developer has chosen it: the first tab no longer
// changes.
func (v *ProjectView) showTab(m *Model, page int) {
	v.firstTab = false
	v.closeTicket()
	if v.onTab(page) {
		return
	}
	v.panes[0].ShowPage(page)
	v.PageTurned(m)
}

// PageTurned implements PageTurner: each tab starts at full width, so the panel
// closes. A row still on its way no longer takes the developer to its tab.
func (v *ProjectView) PageTurned(m *Model) {
	v.firstTab = false
	if v.showKey {
		v.selectKey, v.showKey = "", false
	}
	v.closePeek()
	resetPanes(m, Project)
}

// tabActions show each tab with one key.
func (v *ProjectView) tabActions() []Action {
	out := make([]Action, numPages)
	for i, t := range tabs {
		out[i] = Action{Name: t.action, Views: []ViewID{Project}, Keys: []string{t.key}, Hint: "the " + t.title + " tab",
			HintNow: func() string { return t.title },
			Run: func(m *Model) tea.Cmd {
				v.showTab(m, i)
				return nil
			}}
	}
	return out
}

// tabHints are the actions of the tabs that don't show, those at first before
// the others.
func (v *ProjectView) tabHints(first ...int) []string {
	var out []string
	for _, page := range append(first, runningPage, outsidePage, backlogPage, archivedPage) {
		if name := tabs[page].action; !v.onTab(page) && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// sessionThere is text, which says what an action does on a session, with where
// the sessions are when the tab shown isn't for them.
func (v *ProjectView) sessionThere(text string) string {
	if v.onTab(archivedPage) {
		return text
	}
	return v.there(runningPage, text)
}

// there is text, which says what an action works on, and on another tab than
// page's, where that is and the key that goes there.
func (v *ProjectView) there(page int, text string) string {
	if v.onTab(page) {
		return text
	}
	return text + v.text(", on the "+tabs[page].title+" tab: {"+tabs[page].action+"} goes there")
}

// shown is the list on the tab shown, whose selection the keys, the hints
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

// ShowProject opens project name from the Projects view, also the one that
// showed last: the panel is closed, and the read that follows chooses the first
// tab (chooseTab). Until it is back, Running shows.
func (v *ProjectView) ShowProject(name string) {
	v.switchTo(name)
	v.mu.Lock()
	v.opened++
	v.mu.Unlock()
	v.firstTab = true
	if v.showKey {
		// A row still on its way was for a visit that is over.
		v.selectKey, v.showKey = "", false
	}
	v.closePeek()
	v.closeTicket()
	v.doneOpen, v.reopening, v.offered = false, true, nil
	if v.loaded {
		v.setRows()
	}
	v.panes[0].ShowPage(runningPage)
}

// opening reports whether d is not from before the Projects view last opened a
// project here.
func (v *ProjectView) opening(d projectData) bool {
	v.mu.Lock()
	defer v.mu.Unlock()
	return d.opened == v.opened
}

// chooseTab shows the first tab of a project just opened, which d was read for:
// Running, or Backlog when Running is empty (FR-051). It does so once, and not
// from a read made before the project was opened (plan decision 3).
func (v *ProjectView) chooseTab(d projectData) {
	if !v.firstTab || !v.opening(d) {
		return
	}
	v.firstTab = false
	if v.tab(runningPage).Count == 0 {
		// The panel may be open on a session that was there before.
		v.closePeek()
		v.panes[0].ShowPage(backlogPage)
	}
}

// switchTo makes the view show project name. A different project starts with
// nothing loaded and no filter.
func (v *ProjectView) switchTo(name string) {
	v.mu.Lock()
	same := v.project == name
	v.project = name
	v.mu.Unlock()
	if same {
		return
	}
	v.data, v.loaded, v.filter, v.choosing = projectData{}, false, backlogFilter{}, false
	v.openGroups, v.gone = nil, ""
	v.doneOpen, v.reopening, v.offered = false, false, nil
	v.selectKey, v.showKey = "", false
	v.closePeek()
	v.closeTicket()
	for _, l := range v.lists {
		l.SetRows(nil)
		l.Select(0)
	}
	v.panes[0].ShowPage(runningPage)
}

// Actions are the view's own: show a tab; dispatch a ticket, or a finished session's
// ticket again; close a ticket group or the Done line; filter and refresh the
// backlog; the ticket page's; the peek panel's; archive, remove and clean up; attach; link an outside session
// to a ticket; and b, which jumps to the next blocked session from any view.
// The dispatch picker's and the link list's come with them, in their own
// scopes.
func (v *ProjectView) Actions() []Action {
	in := []ViewID{Project}
	actions := slices.Concat(v.peekActions(), v.lifecycleActions(), v.attachActions(), v.tabActions(), v.ticketActions())
	actions = append(append(actions, v.pickerActions()...), v.linkActions()...)
	return append(actions,
		Action{Name: "dispatch", Views: in, Keys: []string{"d"}, Hint: "dispatch", Run: v.dispatch},
		Action{Name: "dispatch-again", Views: in, Keys: []string{"ctrl+d"}, Hint: "dispatch again", Run: v.dispatchAgain},
		Action{Name: "close-group", Views: in, Keys: []string{"h", "left"}, Hint: "close group", HintNow: v.closeHint, Run: v.closeGroup},
		Action{Name: "filter", Views: in, Keys: []string{"f"}, Hint: "filter backlog", Run: v.openFilter},
		Action{Name: "refresh", Views: in, Keys: []string{"R"}, Hint: "refresh backlog", Run: v.refresh},
	)
}

// Hints puts first what a first-time user needs next, so that it shows at 80
// columns (SC-008): on a session's row, clean up when it is Done and has a
// worktree, the peek panel's answers and attach when they apply to its state;
// on a ticket group's row, Enter, and dispatch once every session is Stopped
// or Done; on the Done line, Enter; on a ticket, dispatch and Enter; on a tab with
// nothing to select, the other tabs. The jump to the next blocked session follows on every row, and then
// what else applies: diff, dispatch once the session is Stopped or Done, mark
// done and stop, the ticket, which the panel names too, and archive and remove, which come early once the agent has
// ended. The other tabs come next, but on a ticket Running comes before the
// filter, since that is where a dispatched ticket goes. Zoom shows only while
// the panel is open, since it is refused without it. A ticket's page has its own.
func (v *ProjectView) Hints() []string {
	if v.ticket != nil {
		return v.configured(v.ticketHints())
	}
	out := v.peekHints()
	move := []string{"next-page", "down", "up", "search"}
	if !v.peekHidden() {
		move = append(move, "zoom")
	}
	move = append(move, "back", "command-line")
	row, _ := v.shown().Selected()
	switch r := row.(type) {
	case nil:
		if v.onTab(backlogPage) {
			out = append(append(out, v.tabHints()...), "refresh", "filter", "jump-next-blocked")
			break
		}
		out = append(append(out, v.tabHints(backlogPage)...), "jump-next-blocked")
	case ticketRow:
		out = append(out, "dispatch", "peek", "jump-next-blocked", tabs[runningPage].action, "filter", "refresh")
		out = append(out, v.tabHints()[1:]...)
	case groupRow:
		if r.g.finished() {
			out = append(out, "dispatch")
		}
		out = append(append(out, "jump-next-blocked"), ticketHint(r)...)
		if v.underDone() && !r.open {
			out = append(out, "close-group")
		}
		out = append(out, v.tabHints()...)
	case doneRow:
		out = append(append(out, "jump-next-blocked"), v.tabHints()...)
	case outsideRow:
		out = append(append(out, "jump-next-blocked", "diff"), ticketHint(r)...)
		out = append(out, v.tabHints()...)
	case sessionRow:
		if v.onTab(archivedPage) {
			out = append(append(out, "archive", "remove", "jump-next-blocked", "diff"), ticketHint(r)...)
			out = append(out, v.tabHints()...)
			break
		}
		out = append(out, "jump-next-blocked", "diff")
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
		out = append(out, ticketHint(r)...)
		ends := []string{"archive", "remove"}
		if v.underDone() && r.member == "" {
			ends = append(ends, "close-group")
		}
		switch st, _ := r.status(); st.State {
		case rules.Stopped, rules.Failed, rules.Done:
			out = append(append(out, ends...), v.tabHints()...)
		default:
			out = append(append(out, v.tabHints()...), ends...)
		}
	}
	return v.configured(append(out, move...))
}

// configured is hints without those that need the project's config, when it isn't
// in there.
func (v *ProjectView) configured(hints []string) []string {
	if !v.notInConfig() {
		return hints
	}
	return slices.DeleteFunc(hints, func(name string) bool { return name == "dispatch" || name == "filter" || name == "refresh" })
}

// ticketHint is the hint that opens row r's ticket, when it has one.
func ticketHint(r Row) []string {
	if hasTicket(r) {
		return []string{"ticket"}
	}
	return nil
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
	v.mu.Lock()
	name := v.project
	d := projectData{project: name, opened: v.opened}
	v.mu.Unlock()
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
	v.chooseTab(d)
	v.settleStarting()
	pending, jumping := v.selectKey != "", v.showKey
	was := map[int]outsideRow{}
	for _, page := range []int{runningPage, outsidePage} {
		row, _ := v.lists[page].Selected()
		if r, ok := row.(outsideRow); ok {
			was[page] = r
		}
	}
	v.setRows()
	if v.opening(d) {
		v.reopening = false
	}
	// A row about to be selected leaves the last one of its tab behind: that is
	// the tab a jump shows, and Running after a dispatch again.
	awaited := runningPage
	if jumping {
		awaited = v.panes[0].PageIndex()
	}
	for page, r := range was {
		if !pending || page != awaited {
			v.followOutside(page, r)
		}
	}
	// The last row may have left the tab, as when the session is linked or
	// archived: then there is nothing left to peek at.
	if _, ok := v.shown().Selected(); !ok && v.selectKey == "" {
		v.closePeek()
	}
}

// Clear closes a ticket's page, or the peek panel, or else clears an active
// filter, so Esc does that before it goes back. The filter is the Backlog tab's,
// so on the others Esc leaves it.
func (v *ProjectView) Clear(m *Model) bool {
	if v.ticket != nil {
		v.closeTicket()
		return true
	}
	if v.peek.open {
		v.closePeek()
		resetPanes(m, Project)
		return true
	}
	if v.filter.empty() || !v.onTab(backlogPage) {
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
	if v.ticket != nil && !v.onSessionTicket() {
		m.Inform(v.text("The filter narrows the list of tickets: {back} goes back to it"))
		return nil
	}
	if !v.onTab(backlogPage) {
		m.Inform(v.there(backlogPage, "The filter narrows the backlog"))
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

// above is what tab page shows above its list: how the workflow stands, when
// the header has no room for it, and what the filter can name while it is being
// typed.
func (v *ProjectView) above(page, width, height int) string {
	var parts []string
	if text := v.standingOn(page); text != "" && height >= standingMinHeight && !v.standingFits(page, v.panes[0].statusRoom(width)) {
		parts = append(parts, strings.Join(wrapItem("", text, width), "\n"))
	}
	if v.choosing && page == backlogPage {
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

// status is what the pane's header says on tab page: on Backlog the active
// filter and a stale backlog's age and error, and how the workflow stands, when
// that fits in room.
func (v *ProjectView) status(page, room int) string {
	parts := v.statusParts(page)
	if text := v.standingOn(page); text != "" && v.standingFits(page, room) {
		parts = append(parts, text)
	}
	return strings.Join(parts, statusSep())
}

func statusSep() string { return styles.muted.Render(" · ") }

// statusParts are what tab page's header says beside how the workflow stands.
func (v *ProjectView) statusParts(page int) []string {
	if page != backlogPage {
		return nil
	}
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

// setRows rebuilds every tab's list, and selects the row selectKey names, if it
// shows now.
func (v *ProjectView) setRows() {
	if !v.loaded {
		for _, l := range v.lists {
			l.Empty = "Loading…"
			l.SetRows(nil)
		}
		return
	}
	linked, unlinked := v.outsideEntries()
	v.setRunning(linked)
	v.lists[outsidePage].SetRows(v.outsideRows(unlinked))
	v.lists[backlogPage].SetRows(v.backlogRows())
	v.setArchived()
	v.followTicket()
	if v.selectKey == "" {
		return
	}
	for _, page := range []int{runningPage, outsidePage} {
		for i, r := range v.lists[page].Rows() {
			if !v.wanted(r) {
				continue
			}
			v.lists[page].Select(i)
			if v.showKey {
				v.panes[0].ShowPage(page)
			}
			v.selectKey, v.showKey = "", false
			return
		}
	}
}

// outsideRows are the Outside tab's: the outside sessions with no ticket, in
// their places.
func (v *ProjectView) outsideRows(unlinked []listEntry) []Row {
	if len(unlinked) == 0 {
		return []Row{NoteRow{ID: "note:outside", Label: v.emptyText(NoOutsideText, NoOutsideLeftText)}}
	}
	cols := &sessionColumns{}
	rows := v.headedRows(orderEntries(unlinked), cols)
	cols.measureRows(rows)
	return rows
}

// emptyText is an empty tab's text, or for a project that isn't in the config,
// gone and how to add the project.
func (v *ProjectView) emptyText(text, gone string) string {
	if v.notInConfig() {
		return gone + " " + v.text(AddProjectText, v.keys.Label(Projects, "edit-config"))
	}
	return v.text(text)
}

// headedRows are the rows of entries, which are in state order, each place under
// its heading. The caller measures them into cols.
func (v *ProjectView) headedRows(entries []listEntry, cols *sessionColumns) []Row {
	var rows []Row
	inPlace := map[group]int{}
	for _, e := range entries {
		inPlace[e.place()]++
	}
	for i, e := range entries {
		g := e.place()
		if i == 0 || entries[i-1].place() != g {
			rows = append(rows, NoteRow{ID: fmt.Sprint("heading:", g), Label: fmt.Sprintf("%s (%d)", groupNames[g], inPlace[g])})
		}
		rows = append(rows, v.rowsOf(e, cols)...)
	}
	return rows
}

// rowsOf are the rows of one entry. An open group's sessions follow its row,
// whatever their own state.
func (v *ProjectView) rowsOf(e listEntry, cols *sessionColumns) []Row {
	switch {
	case e.outside != nil:
		return []Row{v.outsideRowOf(e, cols)}
	case e.group == nil:
		return []Row{newSessionRow(e.session, cols, v.opts.Now)}
	}
	r := groupRow{g: *e.group, open: v.groupOpen(*e.group), cols: cols, now: v.opts.Now}
	rows := []Row{r}
	if r.open {
		for _, m := range r.members() {
			rows = append(rows, m)
		}
	}
	return rows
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

// setArchived rebuilds the Archived tab: each archived session with the same
// row as the others (US13.6).
func (v *ProjectView) setArchived() {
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
	v.lists[archivedPage].SetRows(rows)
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
		return []Row{NoteRow{ID: "heading:backlog", Label: "Backlog"}, NoteRow{ID: "note:backlog", Label: v.emptyText("", NoBacklogText)}}
	}
	b := v.data.backlog
	all := v.backlogTickets()
	shown := v.filter.apply(all)
	heading := fmt.Sprintf("Backlog (%d)", len(all))
	if !v.filter.empty() {
		// The header names the filter too, but a narrow one cuts it short.
		heading = fmt.Sprintf("Backlog (%d of %d) · filter: %s", len(shown), len(all), oneLine(v.filter.String()))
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
		return append(rows, NoteRow{ID: "note:backlog", Label: v.text(EmptyBacklogText)})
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

func (r ticketRow) Key() string { return ticketRowKey(r.t) }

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
