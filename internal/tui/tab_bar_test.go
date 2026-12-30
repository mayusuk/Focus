package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// barRouter shows a project with sessions that need the developer on Running
// (three, two of them in one ticket group, and a linked outside one), Outside
// (two) and Archived (one Failed).
func barRouter(t *testing.T, rebind func(*Action)) (*router, *store.Store) {
	t.Helper()
	linked := linkedOutside
	linked.status, linked.waiting = blockedOn(rules.Question), core.Waiting{Question: "Which page?"}
	r, st := outsideRouter(t, rebind, askOutside, permOutside, workOutside, linked)
	failed := rules.Status{State: rules.Failed}
	seedSessions(t, st, everyState[6], everyState[8],
		seeded{id: "g-api", ticket: 40, title: "Both repos", group: "g", status: blockedOn(rules.Question)},
		seeded{id: "g-web", ticket: 40, title: "Both repos", group: "g", repo: "acme/web", status: failed},
		seeded{id: "gone", ticket: 41, title: "Given up", status: failed, archived: true})
	r.load()
	return r, st
}

// bar is the project's page bar as drawn, without its colours.
func (r *router) bar() string {
	line := strings.Split(stripped(r.m), "\n")[1]
	line, _, _ = strings.Cut(line, "││")
	return strings.TrimSpace(strings.Trim(line, "│"))
}

// firstOpen opens project name from the Projects view, and leaves the read of it
// to the caller.
func (r *router) firstOpen(name string) {
	r.t.Helper()
	r.m.GoTo(Projects)
	r.load()
	r.on(name)
	r.press("enter")
	if r.m.Current().ID() != Project || r.project.Project() != name {
		r.t.Fatalf("Enter on %s shows the %s view on %q", name, r.m.Current().ID(), r.project.Project())
	}
}

func (r *router) wantPage(what string, page int) {
	r.t.Helper()
	if got := r.project.panes[0].PageIndex(); got != page {
		r.t.Errorf("%s: %s shows, want %s", what, tabs[got].title, tabs[page].title)
	}
}

// TestTabBarGolden snapshots the page bar on each tab, at 80 and 200 columns,
// with the panel closed and open.
func TestTabBarGolden(t *testing.T) {
	for page, row := range [numPages]string{"group:g", askKey, "ticket:acme/api#2", "session:gone"} {
		for _, open := range []bool{false, true} {
			if open && page == backlogPage {
				continue // it has nothing to peek at
			}
			for _, size := range [][2]int{{80, 24}, {200, 24}} {
				name := strings.ToLower(tabs[page].title)
				if open {
					name += "-peek"
				}
				t.Run(fmt.Sprintf("%s-%dx%d", name, size[0], size[1]), func(t *testing.T) {
					r, _ := barRouter(t, nil)
					r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
					r.on(row)
					r.project.peek.open = open
					out := stripped(r.m)
					checkSize(t, out, size[0], size[1])
					golden.RequireEqual(t, out)
				})
			}
		}
	}
}

// TestTabCounts: the counts and badges count sessions, so both of a ticket
// group's, and the badges agree with the status line. Archived has no badge, a
// filter leaves Backlog's count, and the badge is amber, on every tab.
func TestTabCounts(t *testing.T) {
	r, _ := barRouter(t, nil)
	const want = "1 Running (5) ◆3 │ 2 Outside (3) ◆2 │ 3 Backlog (5) │ 4 Archived (1)"
	for _, tab := range tabs {
		r.press(tab.key)
		if got := r.bar(); got != want {
			t.Errorf("on %s the bar is %q, want %q", tab.title, got, want)
		}
		for _, badge := range []string{"◆3", "◆2"} {
			if s := r.m.Render(); !strings.Contains(s, styles.blocked.Render(badge)) {
				t.Errorf("on %s %s isn't amber", tab.title, badge)
			}
		}
	}
	if n := r.m.Counts().Project("api").Blocked; n != 3+2 {
		t.Errorf("the status line counts %d, the badges 5", n)
	}
	r.press("3", "f", "b", "u", "g", "enter")
	if got := r.bar(); !strings.HasPrefix(got, want) || !strings.Contains(got, "filter: bug") {
		t.Errorf("with a filter the bar is %q", got)
	}
}

// TestTabCountsUnknown: a tab whose number isn't known shows none, and no tab
// shows a badge at zero.
func TestTabCountsUnknown(t *testing.T) {
	st := newStore(t)
	r := newRouter(t, st, nil)
	if got, want := r.bar(), "1 Running (0) │ 2 Outside (0) │ 3 Backlog │ 4 Archived (0)"; got != want {
		t.Errorf("with a backlog never fetched the bar is %q, want %q", got, want)
	}
	seedBacklog(t, st, tNow)
	r.load()
	if got, want := r.bar(), "1 Running (0) │ 2 Outside (0) │ 3 Backlog (7) │ 4 Archived (0)"; got != want {
		t.Errorf("the bar is %q, want %q", got, want)
	}
	r.project.SetConfig(&config.Config{}, nil)
	if got, want := r.bar(), "1 Running (0) │ 2 Outside (0) │ 3 Backlog │ 4 Archived (0)"; got != want {
		t.Errorf("not in the config, the bar is %q, want %q", got, want)
	}
	r.project.ShowProject("web")
	if got, want := r.bar(), "1 Running │ 2 Outside │ 3 Backlog │ 4 Archived"; got != want {
		t.Errorf("while loading the bar is %q, want %q", got, want)
	}
}

// TestNarrowTabBar: the counts go first, then the names of the tabs that don't
// show, then the spaces between the tabs, and the keys only when they are too
// wide even then. The badges and the whole name
// of the tab that shows stay, in the 44 columns there are at 80 with the panel
// open (plan decision 5).
func TestNarrowTabBar(t *testing.T) {
	bar := func(shown, badge int, key func(i int) string) *Pane {
		p := &Pane{page: shown}
		for i, tab := range tabs {
			got := Tab{Key: key(i), Name: tab.title, Short: tab.short, Count: 10}
			if i == runningPage || i == outsidePage {
				got.Badge = badge
			}
			p.Pages = append(p.Pages, &Page{Tab: func() Tab { return got }})
		}
		return p
	}
	plain := func(i int) string { return tabs[i].key }
	wide := func(int) string { return "Ctrl-Shift-↑" }
	ctrl := func(i int) string { return "Ctrl-" + tabs[i].key }
	none := func(int) string { return "" }
	for _, tc := range []struct {
		shown, badge, width int
		key                 func(int) string
		want                string
	}{
		{runningPage, 5, 80, plain, "1 Running (10) ◆5 │ 2 Outside (10) ◆5 │ 3 Backlog (10) │ 4 Archived (10)"},
		{runningPage, 5, 72, plain, "1 Running (10) ◆5 │ 2 Outside (10) ◆5 │ 3 Backlog (10) │ 4 Archived (10)"},
		{runningPage, 5, 71, plain, "1 Running ◆5 │ 2 Outside ◆5 │ 3 Backlog │ 4 Archived"},
		{runningPage, 5, 51, plain, "1 Running ◆5 │ 2 Out ◆5 │ 3 Back │ 4 Arch"},
		{runningPage, 12, 44, plain, "1 Running ◆12 │ 2 Out ◆12 │ 3 Back │ 4 Arch"},
		{outsidePage, 12, 44, plain, "1 Run ◆12 │ 2 Outside ◆12 │ 3 Back │ 4 Arch"},
		{backlogPage, 12, 44, plain, "1 Run ◆12 │ 2 Out ◆12 │ 3 Backlog │ 4 Arch"},
		{archivedPage, 12, 44, plain, "1 Run ◆12 │ 2 Out ◆12 │ 3 Back │ 4 Archived"},
		{runningPage, 5, 36, plain, "1 Running ◆5 │ 2 ◆5 │ 3 │ 4"},
		{runningPage, 5, 27, plain, "1 Running ◆5 │ 2 ◆5 │ 3 │ 4"},
		{runningPage, 5, 26, plain, "1 Running ◆5│2 ◆5│3│4"},
		{runningPage, 5, 10, plain, "1 Running ◆5│2 ◆5│3│4"},
		{runningPage, 5, 47, ctrl, "Ctrl-1 Running ◆5 │ Ctrl-2 ◆5 │ Ctrl-3 │ Ctrl-4"},
		{runningPage, 12, 44, ctrl, "Ctrl-1 Running ◆12│Ctrl-2 ◆12│Ctrl-3│Ctrl-4"},
		{archivedPage, 12, 44, ctrl, "Ctrl-1 ◆12│Ctrl-2 ◆12│Ctrl-3│Ctrl-4 Archived"},
		{runningPage, 5, 40, ctrl, "Running ◆5 │ Out ◆5 │ Back │ Arch"},
		{runningPage, 5, 44, wide, "Running ◆5 │ Out ◆5 │ Back │ Arch"},
		{runningPage, 5, 10, none, "Running ◆5│Out ◆5│Back│Arch"},
		{runningPage, 0, 80, none, "Running (10) │ Outside (10) │ Backlog (10) │ Archived (10)"},
	} {
		got := ansi.Strip(bar(tc.shown, tc.badge, tc.key).titles(tc.width))
		if got != tc.want {
			t.Errorf("%s in %d columns, badge %d: %q (%d wide), want %q", tabs[tc.shown].title, tc.width, tc.badge, got, lipgloss.Width(got), tc.want)
		}
	}
}

// TestTabBarKeys: the bar names the keys as keymap.toml has them.
func TestTabBarKeys(t *testing.T) {
	rebind, keys := moved()
	r, _ := barRouter(t, rebind)
	for _, tab := range tabs {
		if want := keys[tab.action] + " " + tab.title; !strings.Contains(r.bar(), want) {
			t.Errorf("the bar is %q, want %q in it", r.bar(), want)
		}
	}
}

// TestBadgeFollowsTheStore: a session that becomes blocked, fails or goes on
// changes its tab's badge with no key pressed, from any tab, which stays (US1.11).
func TestBadgeFollowsTheStore(t *testing.T) {
	r, st := outsideRouter(t, nil, workOutside)
	seedSessions(t, st, everyState[6])
	r.load()
	set := func(state rules.Status) {
		t.Helper()
		if _, err := st.UpdateSession(ctx, "working", func(s *store.Session) error {
			s.State, s.Reason = core.StateName(state.State), core.ReasonName(state.Reason)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		// As the watch does each second.
		r.m.Update(r.m.readStore(false, true)())
	}
	for page, tab := range tabs {
		r.press(tab.key)
		for _, tc := range []struct {
			state rules.Status
			want  string
		}{
			{blockedOn(rules.Question), "1 Running (1) ◆1 │ 2 Outside (1) │"},
			{rules.Status{State: rules.Failed}, "1 Running (1) ◆1 │ 2 Outside (1) │"},
			{rules.Status{State: rules.Working}, "1 Running (1) │ 2 Outside (1) │"},
		} {
			set(tc.state)
			if got := r.bar(); !strings.HasPrefix(got, tc.want) {
				t.Errorf("on %s, %v: the bar is %q, want %q", tab.title, tc.state, got, tc.want)
			}
			r.wantPage(fmt.Sprint(tc.state), page)
		}
	}
	blocked := workOutside
	blocked.status, blocked.waiting = blockedOn(rules.Question), core.Waiting{Question: "Which page?"}
	putOutside(t, st, blocked)
	r.m.Update(r.m.readStore(false, true)())
	if got, want := r.bar(), "1 Running (1) │ 2 Outside (1) ◆1 │"; !strings.HasPrefix(got, want) {
		t.Errorf("the bar is %q, want %q", got, want)
	}
}

// TestFirstTab: a project opens on Running when that holds anything, whatever
// its state, and on Backlog otherwise, also when Outside needs the developer
// (US1.10; plan decision 4).
func TestFirstTab(t *testing.T) {
	archived := seeded{id: "old", ticket: 2, status: rules.Status{State: rules.Failed}, archived: true}
	for _, tc := range []struct {
		name     string
		sessions []seeded
		outside  []outsider
		want     int
	}{
		{"nothing", nil, nil, backlogPage},
		{"a working session", everyState[6:7], nil, runningPage},
		{"a done session", everyState[8:], nil, runningPage},
		{"a linked outside session", nil, []outsider{linkedOutside}, runningPage},
		{"a blocked outside session", nil, []outsider{askOutside}, backlogPage},
		{"an archived session", []seeded{archived}, nil, backlogPage},
	} {
		r, st := outsideRouter(t, nil, tc.outside...)
		seedSessions(t, st, tc.sessions...)
		r.firstOpen("api")
		r.wantPage(tc.name+", before it is read", runningPage)
		r.load()
		r.wantPage(tc.name, tc.want)
	}
}

// TestFirstTabAgain: opening the project that showed last chooses the tab
// afresh, from the read made on opening it, and closes the panel. A read from
// before it doesn't choose (plan decision 3).
func TestFirstTabAgain(t *testing.T) {
	r, st := outsideRouter(t, nil, askOutside)
	r.firstOpen("api")
	r.load()
	r.wantPage("with nothing in Running", backlogPage)

	// The watch reads the project; the developer leaves and comes back, and a
	// session starts, before that read is back.
	r.on(askKey)
	r.press("enter")
	old := r.m.reload(false)()
	r.firstOpen("api")
	if r.project.PeekOpen() {
		t.Error("the project opened with the panel open")
	}
	seedSessions(t, st, everyState[6])
	r.m.Update(old)
	r.wantPage("after a read made before", runningPage)
	r.load()
	r.wantPage("with a session started while Projects showed", runningPage)

	r.press("4")
	if _, err := st.UpdateSession(ctx, "working", func(s *store.Session) error { s.Archived = true; return nil }); err != nil {
		t.Fatal(err)
	}
	r.firstOpen("api")
	// Peeking at the row left over from last time doesn't leave the panel open
	// on Backlog.
	r.press("enter")
	if !r.project.PeekOpen() {
		t.Error("Enter didn't open the panel on the row left over")
	}
	r.load()
	r.wantPage("once it is archived", backlogPage)
	if r.project.PeekOpen() {
		t.Error("the panel is open on Backlog")
	}
}

// TestReopeningKeepsThePlace: opening the project that showed last keeps each
// tab's selection and the filter (work plan D5).
func TestReopeningKeepsThePlace(t *testing.T) {
	r, _ := tabsRouter(t, nil)
	r.press("3", "f", "b", "u", "g", "enter")
	for _, row := range tabRow {
		r.on(row)
	}
	r.firstOpen("api")
	r.load()
	for page, tab := range tabs {
		r.press(tab.key)
		r.wantTab("after opening it again, "+tab.key, page, tabRow[page])
	}
	r.press("3")
	if s := r.bar(); !strings.Contains(s, "Backlog filter: bug") {
		t.Errorf("the bar is %q, want the filter in it", s)
	}
}

// TestFirstTabWhileDispatching: a ticket still being dispatched is nothing in
// Running, so the project opens on Backlog, where its row says so (work plan D6).
func TestFirstTabWhileDispatching(t *testing.T) {
	r, _ := outsideRouter(t, nil)
	id := tracker.TicketID{Repo: "acme/api", Number: 2}
	r.project.startDispatch(r.m, core.DispatchRequest{Project: apiConfig().Projects[0], Ticket: id}, dispatchTicket{id: id})
	r.firstOpen("api")
	r.load()
	r.wantPage("with a dispatch under way", backlogPage)
	if got := r.bar(); !strings.HasPrefix(got, "1 Running (0) │") {
		t.Errorf("the bar is %q, want nothing in Running", got)
	}
	if !slices.ContainsFunc(strings.Split(stripped(r.m), "\n"), func(l string) bool {
		return strings.Contains(l, "#2 Handle a closed board") && strings.Contains(l, "Starting…")
	}) {
		t.Errorf("the ticket's row doesn't say Starting…:\n%s", stripped(r.m))
	}
}

// TestFirstTabGivesWay: a tab the developer goes to, and a row that b, a
// notification or focus open shows, stand when the project's first read is back.
func TestFirstTabGivesWay(t *testing.T) {
	for page, tab := range tabs {
		r, _ := outsideRouter(t, nil)
		r.firstOpen("api")
		r.press(tab.key)
		r.load()
		r.wantPage(tab.key+" while it loads", page)
	}
	r, _ := outsideRouter(t, nil)
	r.firstOpen("api")
	r.press("tab")
	r.load()
	r.wantPage("Tab while it loads", outsidePage)

	r, st := outsideRouter(t, nil, askOutside)
	r.firstOpen("api")
	o, err := st.GetOutside(ctx, "claude", askOutside.id)
	if err != nil {
		t.Fatal(err)
	}
	r.project.OpenOutside(r.m, o)
	r.load()
	r.wantTab("an outside session opened while it loads", outsidePage, askKey)

	// From the Projects view, with nothing in Running.
	r, _ = outsideRouter(t, nil, askOutside)
	r.m.GoTo(Projects)
	r.load()
	r.jump()
	r.wantTab("b from the Projects view", outsidePage, askKey)
	if !r.project.PeekOpen() {
		t.Error("b left the panel closed")
	}

	// A row still on its way when the developer leaves doesn't come back.
	r, st = outsideRouter(t, nil)
	r.project.OpenSession(r.m, store.Session{ID: "late", Project: "api"})
	r.firstOpen("api")
	r.load()
	seedSessions(t, st, seeded{id: "late", ticket: 70, title: "Late", status: rules.Status{State: rules.Working}})
	r.load()
	r.wantPage("a session that was on its way", backlogPage)
}

// TestTabStays: the tab stays through Diff, Help, the end of an attach or of the
// editor, and while sessions start, are archived and go.
func TestTabStays(t *testing.T) {
	for page, tab := range tabs {
		r, st := tabsRouter(t, nil)
		r.press(tab.key)
		check := func(what string) {
			t.Helper()
			r.load()
			r.wantPage(what, page)
		}
		r.m.Open(Diff)
		r.load()
		r.m.Back()
		check("back from Diff")
		r.press("?")
		r.load()
		r.press("esc")
		check("back from Help")
		r.m.Update(attachDone{id: "perm", name: "#12"})
		check("back from an attach")
		r.m.Update(editorDone{})
		check("back from the editor")

		seedSessions(t, st, seeded{id: "new", ticket: 70, title: "New", status: rules.Status{State: rules.Working}})
		check("a session started")
		all, err := st.ProjectSessions(ctx, "api")
		if err != nil {
			t.Fatal(err)
		}
		for _, s := range slices.Backward(all) {
			if _, err := st.UpdateSession(ctx, s.ID, func(s *store.Session) error { s.Archived = true; return nil }); err != nil {
				t.Fatal(err)
			}
		}
		if err := st.DeleteOutside(ctx, "claude", linkedOutside.id); err != nil {
			t.Fatal(err)
		}
		check("every session archived or gone")
		if n := r.project.tab(runningPage).Count; n != 0 {
			t.Errorf("Running still has %d", n)
		}
	}
}
