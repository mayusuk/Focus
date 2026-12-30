package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// sessionTicketRouter is tabsRouter with the ticket of session perm described.
func sessionTicketRouter(t *testing.T) (*router, *store.Store) {
	t.Helper()
	r, st := tabsRouter(t, nil)
	r.setTicket(st, 12, func(k *store.Ticket) {
		k.Body, k.Author, k.Labels, k.Created = everyElement, "dev3", []string{"feature"}, tNow.Add(-73*time.Hour)
	})
	return r, st
}

// pageNumber is the number of the ticket whose page shows, 0 for none.
func (r *router) pageNumber() int {
	if p := r.project.ticket; p != nil {
		return p.t.Number
	}
	return 0
}

// TestSessionTicketGolden snapshots the page of a session's ticket at 80 and 200
// columns: as stored, with only what the session kept, and gone since.
func TestSessionTicketGolden(t *testing.T) {
	for name, set := range map[string]func(r *router, st *store.Store){
		"stored": func(r *router, st *store.Store) { r.press("t") },
		"kept": func(r *router, st *store.Store) {
			r.on("session:ask")
			r.setTickets(st, nil)
			r.press("t")
		},
		"lost": func(r *router, st *store.Store) {
			r.press("t")
			r.setTickets(st, nil)
		},
	} {
		for _, size := range [][2]int{{80, 24}, {200, 40}} {
			t.Run(fmt.Sprintf("%s-%dx%d", name, size[0], size[1]), func(t *testing.T) {
				r, st := sessionTicketRouter(t)
				r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				r.on("session:perm")
				set(r, st)
				out := stripped(r.m)
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestSessionTicketOpens: t shows the ticket of every kind of row that has one,
// and Esc, or the key of the tab it is on, goes back to the same tab and row,
// with the panel, its focus and its zoom as they were.
func TestSessionTicketOpens(t *testing.T) {
	for key, tc := range map[string]struct {
		tab, ticket int
	}{
		"session:perm":  {runningPage, 12},
		"session:done":  {runningPage, 21},
		"group:g":       {runningPage, 57},
		"session:g-web": {runningPage, 57},
		linkedKey:       {runningPage, 3},
		"session:old":   {archivedPage, 2},
	} {
		for _, panel := range [][]string{nil, {"enter"}, {"enter", "ctrl+w"}, {"enter", "ctrl+w", "z"}} {
			if key == "group:g" && panel != nil {
				continue // Enter opens the group
			}
			for _, back := range []string{"esc", tabs[tc.tab].key} {
				what := fmt.Sprintf("%s after %v, %s", key, panel, back)
				r, _ := sessionTicketRouter(t)
				v := r.project
				v.setGroupOpen("g", true)
				r.on(key)
				r.press(panel...)
				pane, zoomed, before := r.m.focused(v), r.m.Zoomed(), stripped(r.m)
				if _, cmd := r.m.Update(keyMsg("t")); cmd != nil {
					t.Errorf("%s: t started a command", what)
				}
				s := stripped(r.m)
				if r.pageNumber() != tc.ticket || !strings.Contains(s, fmt.Sprintf("Ticket #%d", tc.ticket)) || strings.Contains(s, "Archived (") {
					t.Errorf("%s: the page of #%d shows, want #%d:\n%s", what, r.pageNumber(), tc.ticket, s)
				}
				if v.PeekOpen() != (panel != nil) {
					t.Errorf("%s: t changed the panel", what)
				}
				r.load() // as every second
				r.press(back)
				if after := stripped(r.m); after != before {
					t.Errorf("%s: back on\n%s\nwant\n%s", what, after, before)
				}
				if row, _ := v.shown().Selected(); r.pageNumber() != 0 || !v.onTab(tc.tab) || row.Key() != key ||
					v.PeekOpen() != (panel != nil) || r.m.focused(v) != pane || r.m.Zoomed() != zoomed {
					t.Errorf("%s: back on %v, tab %d, panel %v, pane %d", what, row, v.panes[0].PageIndex(), v.PeekOpen(), r.m.focused(v))
				}
			}
		}
	}
}

// TestTicketKeySays: where the selected row has no ticket, t says so and what to
// do; on a ticket's row it opens that.
func TestTicketKeySays(t *testing.T) {
	r, st := sessionTicketRouter(t)
	seedSessions(t, st, seeded{id: "bare", title: "No ticket", status: working})
	r.load()
	r.project.setDoneOpen(false)
	for key, want := range map[string]string{
		"session:bare": "This session has no ticket",
		askKey:         "This session has no ticket: L links it to one",
		doneKey:        "open it with Enter first and choose a session",
	} {
		r.settle()
		r.on(key)
		r.press("t")
		if !strings.Contains(r.said(), want) || r.pageNumber() != 0 {
			t.Errorf("%s: t says %q, want %q", key, r.said(), want)
		}
		if slices.Contains(r.project.Hints(), "ticket") {
			t.Errorf("%s: the hints offer t", key)
		}
	}
	for _, key := range []string{"d", "ctrl+d"} {
		r.settle()
		setState(t, st, "bare", rules.Status{State: rules.Stopped}, 0)
		r.load()
		r.on("session:bare")
		r.press(key)
		if want := "This session has no ticket to dispatch again"; r.said() != want || r.m.input != nil {
			t.Errorf("%s says %q, want %q", key, r.said(), want)
		}
	}
	r.settle()
	r.on("ticket:acme/web#1")
	r.press("t")
	r.wantTicket("t on a ticket's row", 1)
	r.press("t")
	if want := "#1 is open already: Esc goes back"; r.said() != want {
		t.Errorf("t on the page says %q, want %q", r.said(), want)
	}

	r, _ = outsideRouter(t, nil)
	for page, want := range map[int]string{
		runningPage:  "Select a session to read its ticket",
		outsidePage:  "Select a session to read its ticket, on the Running tab: 1 goes there",
		archivedPage: "Select a session to read its ticket",
	} {
		r.press(tabs[page].key, "t")
		if r.said() != want {
			t.Errorf("t on an empty %s says %q, want %q", tabs[page].title, r.said(), want)
		}
	}
}

// TestSessionTicketNotStored: a ticket that isn't stored shows what the session
// kept, and says what isn't known. Once it is stored it shows whole, and one that
// goes while its page is open stays readable.
func TestSessionTicketNotStored(t *testing.T) {
	r, st := sessionTicketRouter(t)
	r.setTickets(st, nil)
	wants := func(what string, want ...string) {
		t.Helper()
		s := stripped(r.m)
		for _, w := range want {
			if !strings.Contains(s, w) {
				t.Errorf("%s: the page lacks %q:\n%s", what, w, s)
			}
		}
		for _, w := range []string{NoBodyText, "Focus no longer has #"} {
			if strings.Contains(s, w) && !slices.ContainsFunc(want, func(x string) bool { return strings.HasPrefix(x, w) }) {
				t.Errorf("%s: the page says %q:\n%s", what, w, s)
			}
		}
	}
	r.on("session:perm")
	r.press("t")
	wants("kept", "Add the dispatch picker", "acme/api", "Labels      not known", "Author      not known", "Assignees   not known", "Opened      not known", NoBodyText)
	r.setTicket(st, 12, func(k *store.Ticket) { k.Body, k.Title = "The body.", "Renamed" })
	wants("stored", "Renamed", "The body.", "Labels      none", "Assignees   nobody")
	r.setTickets(st, nil)
	wants("lost", "Focus no longer has #12 among its tickets. This is how it was last read.", "Renamed", "The body.")
	r.setTicket(st, 12, func(k *store.Ticket) { k.Body, k.State, k.OffList = "It closed.", "CLOSED", true })
	wants("closed", "Ticket #12  closed", "It closed.")
	r.press("esc")

	// An outside session keeps no title.
	r.setTickets(st, nil)
	r.on(linkedKey)
	r.press("t")
	wants("outside", "Ticket #3", "Title not known", "acme/api", NoBodyText)
}

// TestSessionTicketHasNoNeighbours: ] and [ stay on a session's ticket.
func TestSessionTicketHasNoNeighbours(t *testing.T) {
	r, _ := sessionTicketRouter(t)
	r.on(linkedKey)
	r.press("t")
	for _, key := range []string{"]", "["} {
		r.settleSaid()
		r.press(key)
		if want := "A session has one ticket: Esc goes back"; r.said() != want || r.pageNumber() != 3 {
			t.Errorf("%s says %q on #%d, want %q", key, r.said(), r.pageNumber(), want)
		}
	}
	if h := r.project.Hints(); slices.Contains(h, "next-ticket") || slices.Contains(h, "prev-ticket") || !slices.Contains(h, "back") {
		t.Errorf("the hints are %v", h)
	}
}

// TestSessionTicketStaysOpen: a session that becomes Blocked raises the counts
// under the page, which stays, and b then leaves it for a session.
func TestSessionTicketStaysOpen(t *testing.T) {
	r, st := sessionTicketRouter(t)
	r.on("session:working")
	r.press("t")
	before := ansi.Strip(r.m.countsText())
	setState(t, st, "working", blockedOn(rules.Question), 0)
	r.load()
	if after := ansi.Strip(r.m.countsText()); after == before {
		t.Errorf("the counts stayed %q", after)
	}
	if r.pageNumber() != 19 {
		t.Errorf("the page of #%d shows", r.pageNumber())
	}
	r.press("esc")
	r.wantTab("Esc", runningPage, "session:working")
	r.press("t")
	r.jump()
	if r.pageNumber() != 0 || !r.project.PeekOpen() {
		t.Error("b didn't leave the page for a session")
	}
}

// TestSessionTicketDispatches: d and Ctrl-D on the page follow the rules of a
// dispatch again on the row, and one that starts goes back to its tab (US1.5,
// plan decision 15).
func TestSessionTicketDispatches(t *testing.T) {
	for key, want := range map[string]string{
		"session:working": "#19 already has a session, which is Working; dispatch again works on a Stopped or Done session",
		"group:g":         "Dispatch again works once every session of #57 is Stopped or Done: ",
		"session:old":     "#2 is archived: A on its row brings it back first",
		linkedKey:         "Focus didn't start this session, so it can't dispatch its ticket.",
	} {
		for _, press := range []string{"d", "ctrl+d"} {
			r, _ := sessionTicketRouter(t)
			r.on(key)
			r.press("t", press)
			if !strings.HasPrefix(r.said(), want) || r.m.Mode() != Normal || r.pageNumber() == 0 {
				t.Errorf("%s on the page of %s says %q, want %q", press, key, r.said(), want)
			}
			if slices.Contains(r.project.Hints(), "dispatch") {
				t.Errorf("%s: the hints offer d", key)
			}
		}
	}
	for key, n := range map[string]int{"session:stopped": 20, "session:done": 21, "group:g": 57} {
		for _, press := range []string{"d", "ctrl+d"} {
			what := press + " on the page of " + key
			r, st := sessionTicketRouter(t)
			setState(t, st, "g-web", rules.Status{State: rules.Done}, 0)
			r.load()
			r.on(key)
			r.press("t")
			if !slices.Contains(r.project.Hints(), "dispatch") {
				t.Errorf("%s: the hints leave out d", what)
			}
			r.press(press)
			if r.m.input == nil || !strings.HasPrefix(r.m.input.Label, AgainQuestion) {
				t.Fatalf("%s asks nothing, and says %q", what, r.said())
			}
			r.press("n", "enter")
			if r.said() != "Nothing dispatched" || r.pageNumber() != n {
				t.Errorf("%s, then n: says %q on #%d", what, r.said(), r.pageNumber())
			}
			r.press(press, "y", "enter")
			if pk := r.project.picker; pk == nil || !pk.again || pk.ticket.id.Number != n {
				t.Fatalf("%s, then y: the picker is %+v", what, pk)
			}
			r.press("esc")
			if r.pageNumber() != n {
				t.Errorf("%s: Esc in the picker left the page", what)
			}
			r.press(press, "y", "enter")
			r.run("enter")
			r.load()
			if r.pageNumber() != 0 || !r.project.onTab(runningPage) || !strings.HasPrefix(r.said(), "Started ") {
				t.Errorf("%s: after the dispatch #%d shows, on tab %d, saying %q", what, r.pageNumber(), r.project.panes[0].PageIndex(), r.said())
			}
		}
	}
	// Without the project's config there is nothing to dispatch with.
	r, _ := sessionTicketRouter(t)
	r.on("session:stopped")
	r.press("t")
	r.project.SetConfig(&config.Config{}, nil)
	if h := r.project.Hints(); slices.Contains(h, "dispatch") || slices.Contains(h, "refresh") {
		t.Errorf("out of the config the hints are %v", h)
	}
}

// TestSessionTicketWhileStarting: while the ticket is dispatched again, the page
// of its session says Starting…, and d opens no second picker.
func TestSessionTicketWhileStarting(t *testing.T) {
	r, _ := sessionTicketRouter(t)
	r.on("session:stopped")
	r.press("t")
	if s := stripped(r.m); strings.Contains(s, "Starting…") {
		t.Errorf("the page says Starting… before the dispatch:\n%s", s)
	}
	r.press("d", "y", "enter", "enter") // the dispatch it returns never runs
	if r.pageNumber() != 0 || len(r.project.starting) != 1 {
		t.Fatalf("the dispatch didn't start: #%d shows, %d starting", r.pageNumber(), len(r.project.starting))
	}
	r.on("session:stopped")
	r.press("t")
	if head := strings.Split(stripped(r.m), "\n")[1]; !strings.Contains(head, "Ticket #20  Starting…") {
		t.Errorf("the header is %q", head)
	}
	if h := r.project.Hints(); slices.Contains(h, "dispatch") {
		t.Errorf("the hints offer d: %v", h)
	}
	r.press("d", "y", "enter")
	if want := "#20 is already starting"; r.said() != want || r.project.picker != nil || r.m.Overlay() != nil || r.pageNumber() != 20 {
		t.Errorf("d, then y, says %q on #%d, want %q and no picker", r.said(), r.pageNumber(), want)
	}
}

// TestSessionTicketFollowsItsRow: the page goes by the row it was opened from,
// also when a new session is selected under it, its group is down to one session,
// or the session has left the tab.
func TestSessionTicketFollowsItsRow(t *testing.T) {
	r, st := sessionTicketRouter(t)
	v := r.project
	r.on("session:stopped")
	r.press("t")
	v.selectKey = "session:done" // as after a dispatch again
	v.setRows()
	if row, _ := v.lists[runningPage].Selected(); row.Key() != "session:done" {
		t.Fatalf("%s is selected", row.Key())
	}
	r.press("d")
	if r.m.input == nil {
		t.Errorf("d says %q", r.said())
	}
	r.press("esc", "esc")
	r.wantTab("Esc", runningPage, "session:stopped")

	r.on("group:g")
	r.press("t")
	archive(t, st, "g-web")
	r.load()
	r.press("d") // g-api is Stopped
	if r.m.input == nil {
		t.Errorf("d on what is left of the group says %q", r.said())
	}
	r.press("esc", "esc")
	r.wantTab("Esc", runningPage, "session:g-api")

	r.on("session:stopped")
	r.press("t")
	archive(t, st, "stopped")
	r.load()
	r.press("d")
	if want := "The session of #20 has left the Running tab, so its ticket can't be dispatched from here"; r.said() != want || r.m.input != nil {
		t.Errorf("d says %q, want %q", r.said(), want)
	}
	if r.pageNumber() != 20 || slices.Contains(v.Hints(), "dispatch") {
		t.Errorf("the page of #%d shows, with hints %v", r.pageNumber(), v.Hints())
	}
	r.press("esc")
	if !v.onTab(runningPage) || r.selectedKey() == "" {
		t.Errorf("Esc goes to tab %d, on %q", v.panes[0].PageIndex(), r.selectedKey())
	}

	// Once the session is removed, its ticket is in the backlog, and the page has
	// it from there.
	r.on("session:perm")
	r.press("t")
	if err := st.DeleteSession(ctx, "perm"); err != nil {
		t.Fatal(err)
	}
	r.setTicket(st, 12, func(k *store.Ticket) { k.Title = "Renamed since" })
	if s := stripped(r.m); !strings.Contains(s, "Renamed since") || strings.Contains(s, "Focus no longer has") {
		t.Errorf("the page of a removed session's ticket:\n%s", s)
	}
	r.press("esc")

	// A session still to be read doesn't take the developer from the page's tab.
	r.on("session:old")
	v.selectKey, v.showKey = "session:late", true
	r.press("t")
	seedSessions(t, st, seeded{id: "late", ticket: 70, title: "Late", status: working})
	r.load()
	r.press("esc")
	r.wantTab("Esc, with a session still to be read", archivedPage, "session:old")

	// After /clear the same process has a new session ID.
	r.on(linkedKey)
	r.press("t")
	if err := st.DeleteOutside(ctx, "claude", linkedOutside.id); err != nil {
		t.Fatal(err)
	}
	next := linkedOutside
	next.id = "linked-next"
	seedOutside(t, st, next)
	r.load()
	r.press("esc")
	r.wantTab("Esc after /clear", runningPage, "session:outside:claude:linked-next")
}

// TestSessionTicketChoosesItsTab: t on a project that is opened again, before it is
// read, keeps the tab it was pressed on, also when Running turns out empty and the
// project would open on Backlog.
func TestSessionTicketChoosesItsTab(t *testing.T) {
	for _, reads := range []bool{true, false} {
		r, st := outsideRouter(t, nil)
		seedSessions(t, st, seeded{id: "only", ticket: 12, title: "Alone", status: working})
		r.load()
		r.project.ShowProject("api")
		r.on("session:only")
		if reads {
			r.press("t")
		}
		archive(t, st, "only")
		r.load()
		r.press("esc")
		if r.project.onTab(runningPage) != reads {
			t.Errorf("t pressed: %v; %s shows", reads, tabs[r.project.panes[0].PageIndex()].title)
		}
	}
}

// TestEveryActionOnASessionsTicketPage goes over the registry on the page of a
// session's ticket, with the session under it: each action does something or says
// why not, only those that leave the page close it, and none acts on the session.
func TestEveryActionOnASessionsTicketPage(t *testing.T) {
	leaves := []string{"back", "tab-running", "tab-outside", "tab-backlog", "tab-archived"}
	onRow := []string{"reply", "approve", "deny", "stop", "mark-done", "resume", "attach", "archive", "remove", "clean-up", "link", "close-group", "diff"}
	for key, n := range map[string]int{"session:perm": 12, "session:done": 21, "group:g": 57, linkedKey: 3, "session:old": 2} {
		r, _ := sessionTicketRouter(t)
		r.m.Update(tea.WindowSizeMsg{Width: 100, Height: 24})
		for _, a := range r.m.reg.Actions() {
			if !a.WorksIn(Project) {
				continue
			}
			what := a.Name + " on the page of " + key
			r.settle()
			r.on(key)
			r.press("t")
			r.m.Render()
			still := slices.Contains([]string{"down", "up", "top", "bottom"}, a.Name) && key != "session:perm"
			cmd := a.Run(r.m)
			did := cmd != nil || r.said() != "" || r.m.Overlay() != nil || r.m.Mode() != Normal || r.pageNumber() == 0 || r.project.ticketScroll.offset > 0
			if !did && !still && !slices.Contains([]string{"up", "top"}, a.Name) {
				t.Errorf("%s does and says nothing", what)
			}
			if (r.pageNumber() == 0) != slices.Contains(leaves, a.Name) {
				t.Errorf("%s: #%d shows", what, r.pageNumber())
			}
			if want := fmt.Sprintf("Go back with Esc first: this is #%d's ticket", n); slices.Contains(onRow, a.Name) && (r.said() != want || cmd != nil) {
				t.Errorf("%s says %q, want %q", what, r.said(), want)
			}
			if a.Name == "filter" && !strings.HasPrefix(r.said(), "The filter narrows the backlog, on the Backlog tab") {
				t.Errorf("%s says %q", what, r.said())
			}
		}
	}
}

// TestSessionTicketHoldsBackLateWork: an attach that was being checked when t was
// pressed doesn't take the terminal from the page, and a merge's offer names the
// row, since the key doesn't work on the page.
func TestSessionTicketHoldsBackLateWork(t *testing.T) {
	r, _ := sessionTicketRouter(t)
	r.on("session:working")
	r.press("t")
	if r.project.stillOn(r.m, "working") {
		t.Error("the page counts as being on the session's row")
	}
	r.press("esc")
	if !r.project.stillOn(r.m, "working") {
		t.Error("the row doesn't count as being on it")
	}
	r.press("t")
	r.m.merged.waiting = []store.Session{{ID: "working", Project: "api", TicketNumber: 19}}
	r.m.announceMerged()
	if want := "#19 Done: c on its row cleans up. Its pull request merged"; r.said() != want {
		t.Errorf("the merge says %q, want %q", r.said(), want)
	}
}

// TestPeekNamesTheTicketKey: the panel has the key beside the ticket on every
// kind of row, as it is bound, and it stays when the title is cut.
func TestPeekNamesTheTicketKey(t *testing.T) {
	r, st := sessionTicketRouter(t)
	seedSessions(t, st, seeded{id: "bare", title: "No ticket", status: working})
	r.load()
	v := r.project
	v.setGroupOpen("g", true)
	v.peek.open = true
	line := func(key string, width int) string {
		t.Helper()
		r.on(key)
		return strings.Split(ansi.Strip(v.peekAbove(width, 40)), "\n")[1]
	}
	for key, want := range map[string]string{
		"session:perm":  "#12 Add the dispatch picker  t ticket",
		"session:g-web": "web #57 Group  t ticket",
		"group:g":       "#57 Group  t ticket",
		"session:old":   "#2 Handle a closed board  t ticket",
		"session:bare":  "No ticket",
		linkedKey:       "#3 Show the board's order  t ticket",
		askKey:          "",
	} {
		if got := line(key, 100); got != want {
			t.Errorf("%s: the panel's ticket is %q, want %q", key, got, want)
		}
	}
	for width, want := range map[int]string{
		30: "#12 Add the dispatc…  t ticket",
		21: "#12 Add th…  t ticket",
		20: "#12 Add the dispatc…",
	} {
		if got := line("session:perm", width); got != want {
			t.Errorf("in %d columns the ticket is %q, want %q", width, got, want)
		}
	}

	rebind, keys := moved()
	r, _ = tabsRouter(t, rebind)
	r.on("session:perm")
	r.project.peek.open = true
	if got, want := ansi.Strip(r.project.peekAbove(100, 40)), "  "+keys["ticket"]+" ticket\n"; !strings.Contains(got, want) {
		t.Errorf("the panel lacks %q:\n%s", want, got)
	}
	r.press(keys["ticket"])
	if r.pageNumber() != 12 {
		t.Error("the new key doesn't open the ticket")
	}
	r.press(keys["stop"])
	if want := "Go back with " + keys["back"]; !strings.Contains(r.said(), want) {
		t.Errorf("stop says %q, want %q in it", r.said(), want)
	}
}
