package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// tabRow is a row of each tab of tabsRouter's project.
var tabRow = [numPages]string{"session:perm", askKey, "ticket:acme/api#2", "session:old-stopped"}

// tabsRouter shows a project with rows on every tab, on Running.
func tabsRouter(t *testing.T, rebind func(*Action)) (*router, *store.Store) {
	t.Helper()
	r, st := outsideRouter(t, rebind, askOutside, permOutside, workOutside, linkedOutside)
	seedSessions(t, st, append(sweepSessions(), archivedRows...)...)
	holdRequests(t, st)
	r.load()
	return r, st
}

// wantTab checks which tab shows and that its row is selected.
func (r *router) wantTab(what string, page int, row string) {
	r.t.Helper()
	if got := r.project.panes[0].PageIndex(); got != page || r.selectedKey() != row {
		r.t.Errorf("%s: %s shows, on %q; want %s, on %q", what, tabs[got].title, r.selectedKey(), tabs[page].title, row)
	}
}

// TestTabKeys: 1 to 4, Tab and Shift-Tab reach every tab, each keeps its
// selection, and the panel closes when the tab changes, not when the tab that
// shows is asked for again (FR-051; plan decisions 1 and 13).
func TestTabKeys(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	v := r.project
	for _, row := range tabRow {
		r.on(row)
	}
	for from := range numPages {
		for to, tab := range tabs {
			r.press(tabs[from].key)
			v.peek.open = true
			r.press(tab.key)
			r.wantTab(tabs[from].key+" then "+tab.key, to, tabRow[to])
			if v.PeekOpen() != (from == to) {
				t.Errorf("%s then %s: the panel is open: %v", tabs[from].key, tab.key, v.PeekOpen())
			}
			v.closePeek()
		}
	}
	r.press("1")
	for _, tc := range []struct {
		key  string
		want []int
	}{{"tab", []int{1, 2, 3, 0}}, {"shift+tab", []int{3, 2, 1, 0}}} {
		for _, page := range tc.want {
			v.peek.open = true
			r.press(tc.key)
			r.wantTab(tc.key, page, tabRow[page])
			if v.PeekOpen() {
				t.Errorf("%s left the panel open", tc.key)
			}
		}
	}
	// From the panel, zoomed too, the keys go to the tab at full width.
	r.on("session:perm")
	r.press("enter", "ctrl+w", "z", "3")
	r.wantTab("3 from the panel", backlogPage, tabRow[backlogPage])
	if v.PeekOpen() || r.m.Zoomed() || r.m.focus[Project] != 0 {
		t.Errorf("after 3 from the panel: open %v, zoomed %v, pane %d", v.PeekOpen(), r.m.Zoomed(), r.m.focus[Project])
	}
}

// TestTabKeysMoved: the tabs' keys can be remapped, and Help and the command
// line have their actions.
func TestTabKeysMoved(t *testing.T) {
	rebind, keys := moved()
	r, _ := tabsRouter(t, rebind)
	for page, tab := range slices.Backward(tabs[:]) {
		r.press(keys[tab.action])
		if !r.project.onTab(page) {
			t.Errorf("%s's new key doesn't show it", tab.action)
		}
	}
	r.press("3")
	if !r.project.onTab(runningPage) {
		t.Error("the old key still works")
	}
	for page, tab := range tabs {
		r.m.runCommand(tab.action)
		if !r.project.onTab(page) {
			t.Errorf("the command %s doesn't show the tab", tab.action)
		}
	}
	r.press(keys["help"])
	rows := helpRowsOf(r.openedHelp())
	for _, tab := range tabs {
		if !slices.ContainsFunc(rows, func(h helpRow) bool { return strings.Contains(h.Text(), tab.action) }) {
			t.Errorf("help doesn't list %s", tab.action)
		}
	}
}

// TestRowsInTheirTab: each kind of row shows on its own tab only.
func TestRowsInTheirTab(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	v := r.project
	v.setDoneOpen(true)
	seen := map[string]int{}
	for page, l := range v.lists {
		for _, row := range l.Rows() {
			if !selectable(row) {
				continue
			}
			if at, ok := seen[row.Key()]; ok {
				t.Errorf("%s is on %s and %s", row.Key(), tabs[at].title, tabs[page].title)
			}
			seen[row.Key()] = page
		}
	}
	for page, rows := range [numPages][]string{
		{"session:perm", doneKey, "session:done", "group:g", linkedKey},
		{askKey, permKey, workKey},
		{"ticket:acme/api#2", "ticket:acme/web#4"},
		{"session:old", "session:olddone"},
	} {
		for _, key := range rows {
			if at, ok := seen[key]; !ok || at != page {
				t.Errorf("%s is on tab %d (shown: %v), want %s", key, at, ok, tabs[page].title)
			}
		}
	}
}

// TestEveryActionOnEveryTab goes over the registry on every tab, with its rows
// and without: each action of the Project view does something or says why not
// (plan, Risks). Only the key of the tab that shows and, on an empty tab, the
// motions change nothing (work plan D13), the panel included. An action added
// later is covered by itself.
func TestEveryActionOnEveryTab(t *testing.T) {
	for _, empty := range []bool{false, true} {
		for page, tab := range tabs {
			r, _ := tabsRouter(t, nil)
			if empty {
				r, _ = outsideRouter(t, nil)
				r.project.data.backlog.Tickets, r.project.data.tickets.Tickets = nil, nil
				r.project.setRows()
			}
			v, m := r.project, r.m
			for _, a := range m.reg.Actions() {
				if !a.WorksIn(Project) {
					continue
				}
				still := a.Name == tab.action || empty && slices.Contains([]string{"down", "up", "top", "bottom"}, a.Name)
				m.GoTo(Project)
				resetPanes(m, Project)
				v.closePeek()
				v.panes[0].ShowPage(page)
				if !empty {
					r.on(tabRow[page])
					if a.Name == "down" || a.Name == "bottom" {
						v.lists[page].Select(0)
					} else if a.Name == "up" || a.Name == "top" {
						v.lists[page].Select(v.lists[page].Len() - 1)
					}
				}
				r.settle()
				row := r.selectedKey()
				cmd := a.Run(m)
				did := cmd != nil || r.said() != "" || m.Overlay() != nil || m.Mode() != Normal || m.Current().ID() != Project ||
					r.selectedKey() != row || !v.onTab(page) || v.PeekOpen()
				if did == still {
					t.Errorf("%s on %s (empty: %v) does or says something: %v, want %v", a.Name, tab.title, empty, did, !still)
				}
				r.settle()
			}
		}
	}
}

// TestWrongTabSays: an action whose rows are on another tab names it and the
// key that goes there.
func TestWrongTabSays(t *testing.T) {
	for _, tc := range []struct {
		row, key, want string
	}{
		{tabRow[backlogPage], "s", "Select a session to stop it, on the Running tab: 1 goes there"},
		{tabRow[backlogPage], "ctrl+d", "Select a Stopped or Done session to dispatch its ticket again, on the Running tab: 1 goes there"},
		{tabRow[backlogPage], "L", LinkOnlyOutsideText + ", on the Outside tab: 2 goes there"},
		{tabRow[runningPage], "L", LinkOnlyOutsideText + ", on the Outside tab: 2 goes there"},
		{tabRow[runningPage], "f", "The filter narrows the backlog, on the Backlog tab: 3 goes there"},
		{tabRow[outsidePage], "f", "The filter narrows the backlog, on the Backlog tab: 3 goes there"},
		{tabRow[archivedPage], "f", "The filter narrows the backlog, on the Backlog tab: 3 goes there"},
	} {
		r, _ := tabsRouter(t, nil)
		r.on(tc.row)
		r.press(tc.key)
		if r.said() != tc.want || r.m.Mode() != Normal || r.selectedKey() != tc.row || r.project.PeekOpen() {
			t.Errorf("%s on %s says %q, want %q", tc.key, tc.row, r.said(), tc.want)
		}
	}
}

// TestDispatchNotInTheConfig: with no row to dispatch from, d in a project that
// isn't in the config says that it has no backlog, as f and R do, on every tab.
func TestDispatchNotInTheConfig(t *testing.T) {
	r, _ := outsideRouter(t, nil)
	r.project.SetConfig(&config.Config{}, nil)
	r.project.setRows()
	for _, tab := range tabs {
		for _, key := range []string{"d", "f", "R"} {
			r.press(tab.key)
			r.settle()
			r.press(key)
			if r.said() != NoBacklogText || r.m.Overlay() != nil {
				t.Errorf("%s on %s says %q, want %q", key, tab.title, r.said(), NoBacklogText)
			}
		}
	}
}

// TestStartingTicketIsRead: while a ticket is being dispatched, Enter opens its
// page, which says so, and d says it too, on the row and on the page.
func TestStartingTicketIsRead(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	id := tracker.TicketID{Repo: "acme/api", Number: 2}
	r.project.startDispatch(r.m, core.DispatchRequest{Project: apiConfig().Projects[0], Ticket: id}, dispatchTicket{id: id})
	r.on(tabRow[backlogPage])
	for _, keys := range [][]string{{"d"}, {"enter", "d"}} {
		r.settle()
		r.press(keys...)
		if want := "#2 is already starting"; r.said() != want || r.m.Overlay() != nil {
			t.Errorf("%v says %q, want %q", keys, r.said(), want)
		}
	}
	if s := stripped(r.m); !strings.Contains(s, "Ticket #2") || !strings.Contains(s, "Starting…") || slices.Contains(r.project.Hints(), "dispatch") {
		t.Errorf("the page doesn't say Starting…, or offers dispatch:\n%s", s)
	}
}

// TestEmptyTabs: each empty tab says so and what to do next, also for a project
// that isn't in the config (FR-045).
func TestEmptyTabs(t *testing.T) {
	for _, gone := range []bool{false, true} {
		r, _ := outsideRouter(t, nil)
		v := r.project
		v.data.backlog.Tickets = nil
		want := [numPages]string{"No sessions yet. 3 goes to the backlog", "No outside sessions. A Claude Code or Codex session",
			"The backlog is empty. A new issue on GitHub shows here; R looks", byDefault(Project, NoArchivedText)}
		if gone {
			v.SetConfig(&config.Config{}, nil)
			add := " To use the project again, add it to the config: Esc goes back to the projects, and e there opens it."
			want = [numPages]string{NoSessionsLeftText + add, NoOutsideLeftText + add, NoBacklogText + add, want[archivedPage]}
		}
		v.setRows()
		for page, tab := range tabs {
			r.press(tab.key)
			if got := strings.Join(strings.Fields(listText(stripped(r.m))), " "); !strings.Contains(got, want[page]) {
				t.Errorf("%s (not in the config: %v) says\n%s\nwant\n%s", tab.title, gone, got, want[page])
			}
		}
	}
}

// TestFilterIsTheBacklogs: the filter narrows Backlog, whose heading names it,
// stays while another tab shows, and Esc clears it on Backlog only.
func TestFilterIsTheBacklogs(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	v := r.project
	r.press("3", "f", "b", "u", "g", "enter")
	if s := stripped(r.m); !strings.Contains(s, "Backlog (2 of 3) · filter: bug") {
		t.Errorf("the heading doesn't name the filter:\n%s", s)
	}
	r.press("1")
	if s := stripped(r.m); strings.Contains(s, "filter: bug") {
		t.Errorf("Running shows the filter:\n%s", s)
	}
	r.press("esc")
	if r.m.Current().ID() != Projects || v.filter.empty() {
		t.Errorf("Esc on Running: view %s, filter %q", r.m.Current().ID(), v.filter)
	}
	r.m.GoTo(Project)
	r.press("3", "esc")
	if r.m.Current().ID() != Project || !v.filter.empty() {
		t.Errorf("Esc on Backlog: view %s, filter %q", r.m.Current().ID(), v.filter)
	}
}

// TestOpenShowsTheTab: b, a notification and focus open show the tab that holds
// the session, also once it is read, and a tab chosen meanwhile stands.
func TestOpenShowsTheTab(t *testing.T) {
	r, st := tabsRouter(t, nil)
	v := r.project
	outside := func(s outsider) store.OutsideSession {
		o, err := st.GetOutside(ctx, orDefault(s.agent, "claude"), s.id)
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	for _, tc := range []struct {
		row  string
		page int
		open func() tea.Cmd
	}{
		{"session:perm", runningPage, func() tea.Cmd { return v.OpenSession(r.m, store.Session{ID: "perm", Project: "api"}) }},
		{"session:g-web", runningPage, func() tea.Cmd { return v.OpenSession(r.m, store.Session{ID: "g-web", Project: "api"}) }},
		{askKey, outsidePage, func() tea.Cmd { return v.OpenOutside(r.m, outside(askOutside)) }},
		{linkedKey, runningPage, func() tea.Cmd { return v.OpenOutside(r.m, outside(linkedOutside)) }},
	} {
		for from := range numPages {
			r.press(tabs[from].key)
			tc.open()
			r.wantTab("opening "+tc.row, tc.page, tc.row)
			if !v.PeekOpen() {
				t.Errorf("opening %s left the panel closed", tc.row)
			}
		}
	}

	// Linked since the click read it: its row is where it is now.
	stale := outside(linkedOutside)
	stale.TicketNumber = 0
	v.OpenOutside(r.m, stale)
	r.wantTab("opening one linked meanwhile", runningPage, linkedKey)

	// One still to be read is selected once it shows, unless the developer has
	// gone to another tab.
	for id, moved := range map[string]bool{"late": false, "later": true} {
		v.OpenSession(r.m, store.Session{ID: id, Project: "api"})
		want, row := runningPage, "session:"+id
		if moved {
			r.press("3")
			want, row = backlogPage, r.selectedKey()
		}
		seedSessions(t, st, seeded{id: id, ticket: 70, title: "Late", status: rules.Status{State: rules.Working}})
		r.load()
		r.wantTab("a session read later, gone to another tab: "+fmt.Sprint(moved), want, row)
		if page, _, ok := rowOf(v, "session:"+id); !ok || page != runningPage || v.PeekOpen() == moved {
			t.Errorf("%s: listed %v on tab %d, the panel open: %v", id, ok, page, v.PeekOpen())
		}
	}
}

// TestTabsWhileLoading: until a project is read, each tab says that it loads,
// and Archived has no count, also when the config changes meanwhile.
func TestTabsWhileLoading(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	r.project.ShowProject("web")
	r.project.SetConfig(apiConfig(), nil)
	r.project.setRows()
	for page, tab := range tabs {
		r.press(tab.key)
		if s := stripped(r.m); !strings.Contains(s, "Loading…") || r.project.lists[page].Len() != 0 || strings.Contains(s, "Archived (") {
			t.Errorf("%s while loading:\n%s", tab.title, s)
		}
	}
}

// TestDispatchStaysOnBacklog: after a dispatch the developer stays on Backlog,
// near the ticket's row, whether it starts or not (FR-051).
func TestDispatchStaysOnBacklog(t *testing.T) {
	for _, fails := range []bool{false, true} {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, sessions: peekStates(),
			do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
				if fails {
					return core.Dispatched{}, errors.New("no worktree")
				}
				s, err := st.InsertSession(ctx, dispatchedSession(n, req, "working"))
				return core.Dispatched{Session: s}, err
			}})
		selectRow(p, v, "ticket:acme/web#1")
		p.keys("d", "enter")
		want := "ticket:acme/api#2" // which takes the ticket's place
		if fails {
			want = "ticket:acme/web#1"
			waitMessage(p, "Couldn't dispatch #1: no worktree")
		} else {
			waitMessage(p, "Started Claude Code · opus on #1")
		}
		p.waitFor(5*time.Second, "the selection near the ticket", func(*Model) bool {
			r, ok := v.shown().Selected()
			_, _, listed := rowOf(v, "ticket:acme/web#1")
			return ok && v.onTab(backlogPage) && r.Key() == want && listed == fails && len(v.starting) == 0
		})
	}
}

// TestDispatchAgainKeepsTheTab: a dispatch again selects the new session on
// Running, and doesn't take the developer there from a tab gone to meanwhile.
func TestDispatchAgainKeepsTheTab(t *testing.T) {
	for _, away := range []bool{false, true} {
		release := make(chan struct{})
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, sessions: peekStates(),
			do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
				<-release
				s, err := st.InsertSession(ctx, dispatchedSession(n, req, "working"))
				return core.Dispatched{Session: s}, err
			}})
		selectRow(p, v, "session:done")
		p.keys("d", "y", "enter", "enter")
		waitRequests(p, f, 1)
		page := runningPage
		if away {
			p.keys("2")
			page = outsidePage
		}
		close(release)
		p.waitFor(5*time.Second, "the new session, selected on Running", func(*Model) bool {
			r, ok := v.lists[runningPage].Selected()
			return ok && r.Key() == "session:fs-1" && v.onTab(page)
		})
	}
}

// TestLinkSelectsANeighbour: linking leaves the developer on Outside, on the
// row next to where the session was, with the panel on it (plan decision 10).
func TestLinkSelectsANeighbour(t *testing.T) {
	r, _ := outsideRouter(t, nil, askOutside, permOutside, workOutside)
	v := r.project
	r.on(askKey)
	r.press("enter", "L")
	r.run("enter")
	r.load()
	r.wantTab("after the link", outsidePage, permKey)
	if page, _, _ := rowOf(v, askKey); page != runningPage || !v.PeekOpen() {
		t.Errorf("the linked session is on tab %d, the panel open: %v", page, v.PeekOpen())
	}
	if !strings.HasSuffix(r.said(), ": it moved to Running") {
		t.Errorf("the link says %q", r.said())
	}
	r.on(askKey)
	r.press("L", "g", "g")
	r.run("enter")
	r.load()
	if !v.onTab(runningPage) || !strings.HasSuffix(r.said(), ": it moved to Outside") {
		t.Errorf("after the unlink tab %d shows, message %q", v.panes[0].PageIndex(), r.said())
	}
}

// TestOutsideEndsOnItsTab: an outside session that ends closes the panel and
// says so while its tab shows, and quietly leaves the list otherwise.
func TestOutsideEndsOnItsTab(t *testing.T) {
	for _, away := range []bool{false, true} {
		r, st := outsideRouter(t, nil, askOutside, workOutside)
		seedSessions(t, st, everyState[0])
		r.load()
		r.on(askKey)
		if away {
			r.on("session:perm")
		}
		r.press("enter")
		if err := st.DeleteOutside(ctx, "claude", askOutside.id); err != nil {
			t.Fatal(err)
		}
		r.load()
		if r.project.PeekOpen() != away || strings.Contains(r.said(), "ended") == away {
			t.Errorf("on another tab: %v; the panel is open: %v, message %q", away, r.project.PeekOpen(), r.said())
		}
	}
}

// TestOutsideFollowedWhileADispatchAgainIsPending: a dispatch again waits to
// select its session on Running, so on Outside the selected session is followed
// as ever: its end closes the panel and says so, and after /clear the selection
// and the panel stay on it. The new session is selected on Running either way.
func TestOutsideFollowedWhileADispatchAgainIsPending(t *testing.T) {
	for _, cleared := range []bool{false, true} {
		for _, arrived := range []bool{false, true} {
			r, st := outsideRouter(t, nil, askOutside, workOutside, linkedOutside)
			seedSessions(t, st, everyState[7])
			r.load()
			v := r.project
			r.on(linkedKey)
			v.dispatched(r.m, dispatchDone{again: true, agent: "claude", ticket: dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 20}},
				out: core.Dispatched{Session: store.Session{ID: "fs-9", Project: "api", Agent: "claude", Branch: "pr-#20-2"}}})
			r.on(askKey)
			r.press("enter")

			clear := func(s outsider) string {
				if err := st.DeleteOutside(ctx, "claude", s.id); err != nil {
					t.Fatal(err)
				}
				if !cleared {
					return ""
				}
				s.id += "-next"
				seedOutside(t, st, s)
				return "session:outside:claude:" + s.id
			}
			next := clear(askOutside)
			clear(linkedOutside)
			if arrived {
				seedSessions(t, st, seeded{id: "fs-9", ticket: 20, title: "Again", status: rules.Status{State: rules.Working}})
			}
			r.load()

			what := fmt.Sprintf("after /clear %v, the new session read %v", cleared, arrived)
			if cleared {
				r.wantTab(what, outsidePage, next)
			}
			if v.PeekOpen() != cleared || strings.Contains(r.said(), "ended") == cleared {
				t.Errorf("%s: the panel is open: %v, message %q", what, v.PeekOpen(), r.said())
			}
			if row, _ := v.lists[runningPage].Selected(); arrived && (row == nil || row.Key() != "session:fs-9") {
				t.Errorf("%s: Running has %v selected, want the new session", what, row)
			}
		}
	}
}

// TestFailedDispatchNamesTheProject: when a dispatch fails and leaves sessions,
// the message says where they are, with the project once another one shows.
func TestFailedDispatchNamesTheProject(t *testing.T) {
	failed := errors.New("no server")
	session := func(repo string) store.Session {
		return store.Session{ID: "fs-" + repo, Project: "api", Repo: "acme/" + repo, TicketNumber: 3, State: "failed"}
	}
	one := core.Dispatched{Session: session("api")}
	group := core.Dispatched{Session: session("api"), GroupID: "g"}
	for _, repo := range apiConfig().Projects[0].Repos {
		group.Repos = append(group.Repos, core.RepoDispatched{Repo: repo, Session: session(repo.GitHub.Name), Err: failed})
	}
	for _, tc := range []struct {
		name, shown string
		out         core.Dispatched
		want        string
	}{
		{"one, its project", "api", one, "Couldn't dispatch #3: no server. Its session is on Running."},
		{"one, another project", "web", one, "Couldn't dispatch #3: no server. Its session is on Running in api."},
		{"nothing stored", "web", core.Dispatched{}, "Couldn't dispatch #3: no server"},
		{"a group, its project", "api", group, "Couldn't dispatch #3 in acme/api and acme/web: no server. The group's row on Running shows them all."},
		{"a group, another project", "web", group, "Couldn't dispatch #3 in acme/api and acme/web: no server. The group's row on Running in api shows them all."},
	} {
		r, _ := outsideRouter(t, nil)
		r.project.ShowProject(tc.shown)
		r.load()
		r.project.dispatched(r.m, dispatchDone{ticket: dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 3}}, out: tc.out, err: failed})
		if r.said() != tc.want {
			t.Errorf("%s: says %q, want %q", tc.name, r.said(), tc.want)
		}
	}
}
