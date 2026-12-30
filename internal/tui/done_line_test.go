package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

func done(id string, ticket int) seeded {
	return seeded{id: id, ticket: ticket, title: "Finished " + id, status: isDone, since: time.Duration(ticket) * time.Minute}
}

// doneGroup is a ticket group of two Done sessions, group:<id>.
func doneGroup(id string, ticket int) []seeded {
	api, web := done(id+"-api", ticket), done(id+"-web", ticket)
	api.group, web.group, web.repo = id, id, "acme/web"
	return []seeded{api, web}
}

// doneRouter shows project api with sessions, on Running.
func doneRouter(t *testing.T, sessions ...seeded) (*router, *store.Store) {
	t.Helper()
	r, st := outsideRouter(t, nil)
	seedSessions(t, st, sessions...)
	r.load()
	r.press("1")
	return r, st
}

// docsDone stores the Done session docs, of project docs.
func docsDone(t *testing.T, st *store.Store) {
	t.Helper()
	if _, err := st.InsertSession(ctx, store.Session{ID: "docs", Project: "docs", Repo: "acme/docs", TicketNumber: 70,
		State: core.StateName(rules.Done), StateSince: tNow, Created: tNow, Updated: tNow}); err != nil {
		t.Fatal(err)
	}
}

// doneLine is the text of the Done line, empty when there is none.
func (r *router) doneLine() string {
	if page, i, ok := rowOf(r.project, doneKey); ok {
		return r.project.lists[page].Rows()[i].Text()
	}
	return ""
}

// wantDone checks which row is selected and whether the Done line is open.
func (r *router) wantDone(what, row string, open bool) {
	r.t.Helper()
	if got := r.selectedKey(); got != row || r.project.doneOpen != open {
		r.t.Errorf("%s: %s is selected and the line is open: %v; want %s, %v", what, got, r.project.doneOpen, row, open)
	}
}

func (r *router) setState(st *store.Store, id string, status rules.Status) {
	r.t.Helper()
	setState(r.t, st, id, status, 0)
}

// TestDoneLine: Done sessions are behind one line, the last row, with their
// count, a group's sessions each (plan decision 11). With none there is no line.
func TestDoneLine(t *testing.T) {
	working, stopped := everyState[6], everyState[7]
	for _, tc := range []struct {
		name     string
		sessions []seeded
		want     string
		open     []string // the rows below the line once it is open
	}{
		{"none", []seeded{working, stopped}, "", nil},
		{"one", []seeded{working, stopped, done("a", 50)}, "✓ Done (1)", []string{"session:a"}},
		{"two", []seeded{done("a", 50), stopped, done("b", 51)}, "✓ Done (2)", []string{"session:a", "session:b"}},
		{"a group and a session", append(doneGroup("g", 60), done("a", 50), stopped), "✓ Done (3)", []string{"session:a", "group:g"}},
		{"nothing else", []seeded{done("a", 50)}, "✓ Done (1)", []string{"session:a"}},
		{"a group with one working", []seeded{doneGroup("g", 60)[0], {id: "w", ticket: 60, group: "g", repo: "acme/web", status: isWorking}}, "", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, _ := doneRouter(t, tc.sessions...)
			if got := r.doneLine(); got != tc.want {
				t.Fatalf("the line is %q, want %q", got, tc.want)
			}
			if tc.want == "" {
				return
			}
			rows := r.project.lists[runningPage].Rows()
			if last := rows[len(rows)-1].Key(); last != doneKey {
				t.Errorf("the last row is %s, want the line", last)
			}
			if n := strings.Count(stripped(r.m), "Done ("); n != 1 {
				t.Errorf("the screen has %d counts of Done sessions, want 1:\n%s", n, stripped(r.m))
			}
			r.on(doneKey)
			if s := r.m.hintLine(); !strings.Contains(s, "open Done") {
				t.Errorf("the hints don't say that Enter opens the line: %q", s)
			}
			r.press("enter")
			r.wantDone("Enter", doneKey, true)
			if s := r.m.hintLine(); !strings.Contains(s, "close Done") {
				t.Errorf("the hints don't say that Enter closes the line: %q", s)
			}
			var below []string
			for _, row := range r.project.lists[runningPage].Rows()[len(rows):] {
				below = append(below, row.Key())
			}
			if !slices.Equal(below, tc.open) {
				t.Errorf("the rows below the line are %v, want %v", below, tc.open)
			}
			r.load()
			r.wantDone("a refresh", doneKey, true)
			r.press("enter")
			r.wantDone("Enter again", doneKey, false)
			if got := len(r.project.lists[runningPage].Rows()); got != len(rows) {
				t.Errorf("closed again, there are %d rows, want %d", got, len(rows))
			}
		})
	}
}

// TestDoneLineTicketsOpen: the closed line counts the tickets that Done groups
// left open, each once, and the open one leaves that to the groups' notes.
func TestDoneLineTicketsOpen(t *testing.T) {
	ticket := func(n int, state string) store.Ticket {
		return store.Ticket{Repo: "acme/api", Number: n, Title: "T", State: state, OffList: state == "CLOSED"}
	}
	for _, tc := range []struct {
		name     string
		sessions []seeded
		tickets  []store.Ticket
		want     string
	}{
		{"one", doneGroup("g", 60), []store.Ticket{ticket(60, "OPEN")}, "✓ Done (2) · 1 ticket still open"},
		{"two", append(doneGroup("g", 60), doneGroup("h", 61)...), []store.Ticket{ticket(60, "OPEN"), ticket(61, "OPEN")}, "✓ Done (4) · 2 tickets still open"},
		{"one closed", append(doneGroup("g", 60), doneGroup("h", 61)...), []store.Ticket{ticket(60, "OPEN"), ticket(61, "CLOSED")}, "✓ Done (4) · 1 ticket still open"},
		{"two groups on one ticket", append(doneGroup("g", 60), doneGroup("h", 60)...), []store.Ticket{ticket(60, "OPEN")}, "✓ Done (4) · 1 ticket still open"},
		{"a ticket Focus doesn't have", doneGroup("g", 60), nil, "✓ Done (2)"},
		{"a session without a group", []seeded{done("a", 50)}, []store.Ticket{ticket(50, "OPEN")}, "✓ Done (1)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, st := doneRouter(t, tc.sessions...)
			if err := st.ReplaceTickets(ctx, "api", tc.tickets, tNow); err != nil {
				t.Fatal(err)
			}
			r.load()
			const note = "acme/api#60 is still open, and no pull request closes it"
			if got := r.doneLine(); got != tc.want {
				t.Errorf("the closed line is %q, want %q", got, tc.want)
			}
			if strings.Contains(stripped(r.m), note) {
				t.Error("the group's note shows while the line is closed")
			}
			r.on(doneKey)
			r.press("enter")
			if got, want := r.doneLine(), strings.Split(tc.want, " · ")[0]; got != want {
				t.Errorf("the open line is %q, want %q", got, want)
			}
			if got, want := strings.Contains(stripped(r.m), note), strings.Contains(tc.want, "still open"); got != want {
				t.Errorf("open, the group's note shows: %v, want %v", got, want)
			}
		})
	}
}

// TestDoneLineOpensForASession: b's way, a notification and focus open show a
// Done session, or one in a closed Done group, with the line open.
func TestDoneLineOpensForASession(t *testing.T) {
	sessions := append(doneGroup("g", 60), done("a", 50), everyState[6])
	for _, id := range []string{"a", "g-web"} {
		for _, from := range []ViewID{Project, Projects} {
			r, st := doneRouter(t, sessions...)
			r.m.GoTo(from)
			s, err := st.GetSession(ctx, id)
			if err != nil {
				t.Fatal(err)
			}
			r.m.Update(readDone{asked: []asked{{session: id, found: &s}}})
			r.load()
			r.wantDone("focus open "+id, "session:"+id, true)
			if !r.project.PeekOpen() || r.m.Current().ID() != Project {
				t.Errorf("focus open %s: the panel is open: %v, in the %s view", id, r.project.PeekOpen(), r.m.Current().ID())
			}
		}
	}

	// Another project's session, which is read only after the switch.
	r, st := doneRouter(t, sessions...)
	docsDone(t, st)
	s, err := st.GetSession(ctx, "docs")
	if err != nil {
		t.Fatal(err)
	}
	r.project.OpenSession(r.m, s)
	r.load()
	r.wantDone("focus open in another project", "session:docs", true)
	// A session that isn't Done leaves the line closed.
	r, st = doneRouter(t, sessions...)
	if s, err = st.GetSession(ctx, "working"); err != nil {
		t.Fatal(err)
	}
	r.project.OpenSession(r.m, s)
	r.load()
	r.wantDone("focus open on a working session", "session:working", false)
}

// TestSelectedBecomesDone: the selected session, ticket group, or what is left
// of a group stays selected and in sight when it becomes Done. Another one that
// does goes behind the line, which stays closed when there is no cleanup to offer.
func TestSelectedBecomesDone(t *testing.T) {
	group := func() []seeded {
		out := doneGroup("g", 60)
		out[1].status = isWorking
		return out
	}
	bare := everyState[6]
	bare.cleaned = true
	archive := func(t *testing.T, st *store.Store, id string) {
		if _, err := st.UpdateSession(ctx, id, func(s *store.Session) error { s.Archived = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name     string
		sessions []seeded
		on       string
		change   func(t *testing.T, st *store.Store)
		want     string
		open     bool
	}{
		{"the session", []seeded{everyState[6], everyState[7]}, "session:working",
			func(t *testing.T, st *store.Store) { merge(t, st, "working") }, "session:working", true},
		{"another session, with no cleanup to offer", []seeded{bare, everyState[7]}, "session:stopped",
			func(t *testing.T, st *store.Store) { merge(t, st, "working") }, "session:stopped", false},
		{"the group", group(), "group:g",
			func(t *testing.T, st *store.Store) { merge(t, st, "g-web") }, "group:g", true},
		{"a session of the group, itself Done before", group(), "session:g-api",
			func(t *testing.T, st *store.Store) { merge(t, st, "g-web") }, "session:g-api", true},
		{"the one left of the group", group(), "session:g-web",
			func(t *testing.T, st *store.Store) { archive(t, st, "g-web") }, "session:g-api", true},
	} {
		for _, away := range []bool{false, true} { // on another tab meanwhile
			t.Run(fmt.Sprint(tc.name, " away ", away), func(t *testing.T) {
				r, st := doneRouter(t, tc.sessions...)
				if strings.HasPrefix(tc.on, "session:g-") {
					r.project.setGroupOpen("g", true)
				}
				r.on(tc.on)
				if away {
					r.press("2")
				}
				tc.change(t, st)
				r.load()
				r.press("1")
				r.wantDone("after the change", tc.want, tc.open)
			})
		}
	}

	// One that is selected below the line and goes on leaves it, and keeps the
	// selection.
	r, st := doneRouter(t, done("a", 50), done("b", 51))
	r.on("session:a")
	r.setState(st, "a", isWorking)
	r.load()
	r.wantDone("a Done session that works again", "session:a", true)
	if got := r.doneLine(); got != "✓ Done (1)" {
		t.Errorf("the line is %q", got)
	}
}

// TestOpeningFoldsDone: opening the project from the Projects view closes the
// line, also when the selected session became Done meanwhile, and selects the
// line in its place. Coming back in another way keeps it (plan decisions 3, 8).
func TestOpeningFoldsDone(t *testing.T) {
	sessions := []seeded{done("a", 50), everyState[6], everyState[7]}
	r, st := doneRouter(t, sessions...)
	r.on("session:a")
	r.m.Open(Diff)
	r.load()
	r.m.Back()
	r.load()
	r.wantDone("back from Diff", "session:a", true)

	// So do b and a notification, from the Projects view.
	seedSessions(t, st, everyState[1])
	r.load()
	r.m.GoTo(Projects)
	r.load()
	r.jump()
	r.wantDone("b from the Projects view", "session:ask", true)
	r.m.GoTo(Projects)
	r.load()
	s, err := st.GetSession(ctx, "working")
	if err != nil {
		t.Fatal(err)
	}
	r.m.Update(readDone{asked: []asked{{session: s.ID, found: &s}}})
	r.load()
	r.wantDone("a notification from the Projects view", "session:working", true)
	r.on("session:a")

	r.firstOpen("api")
	r.wantDone("opened again, before it is read", doneKey, false)
	r.load()
	r.wantDone("opened again", doneKey, false)

	r.on("session:stopped")
	r.press("1")
	r.project.setDoneOpen(true)
	r.firstOpen("api")
	r.load()
	r.wantDone("opened again on another row", "session:stopped", false)

	// A read from before the opening doesn't count as the one made on it.
	r.on("session:working")
	r.m.GoTo(Projects)
	r.load()
	merge(t, st, "working")
	r.m.GoTo(Project)
	old := r.m.reload(false)()
	r.firstOpen("api")
	r.m.Update(old)
	r.wantDone("a read from before", doneKey, false)
	r.load()
	r.wantDone("one that became Done while Projects showed", doneKey, false)

	// From then on the selected session opens it again.
	r.on("session:stopped")
	merge(t, st, "stopped")
	r.load()
	r.wantDone("one that became Done after", "session:stopped", true)

	// Enter before the read is back stands.
	r.firstOpen("api")
	r.on(doneKey)
	r.press("enter")
	r.load()
	r.wantDone("opened while it loads", doneKey, true)

	// Another project starts with its own closed.
	docsDone(t, st)
	r.project.ShowProject("docs")
	r.load()
	r.wantDone("another project", doneKey, false)
}

// TestActionsOnTheDoneLine: every action of the Project view does something on
// the line or says why not, and those that need a session say how to reach one,
// with the line closed and open.
func TestActionsOnTheDoneLine(t *testing.T) {
	advice := map[bool]string{
		false: "This line is for 1 Done session: open it with Enter first and choose a session",
		true:  "This line is for 1 Done session: choose one below it",
	}
	needs := []string{"attach", "reply", "approve", "deny", "stop", "resume", "mark-done", "archive", "remove", "clean-up",
		"dispatch", "dispatch-again", "diff"}
	for _, open := range []bool{false, true} {
		r, _ := doneRouter(t, done("a", 50), everyState[7])
		for _, name := range needs {
			a, ok := r.m.reg.Action(name)
			if !ok {
				t.Fatalf("no action %s", name)
			}
			r.settle()
			r.project.setDoneOpen(open)
			r.on(doneKey)
			a.Run(r.m)
			if got := r.said(); got != advice[open] || r.m.Mode() != Normal || r.m.Current().ID() != Project {
				t.Errorf("%s, line open %v: says %q, want %q", name, open, got, advice[open])
			}
		}
	}
	r, _ := doneRouter(t, done("a", 50), done("b", 51))
	r.on(doneKey)
	r.press("a")
	if got, want := r.said(), "This line is for 2 Done sessions: open it with Enter first and choose a session"; got != want {
		t.Errorf("with two: %q, want %q", got, want)
	}
}

// TestCloseDone: h closes the line from itself, from a session below it, and
// from a group that is closed; an open group closes first (work plan D4).
func TestCloseDone(t *testing.T) {
	r, _ := doneRouter(t, append(doneGroup("g", 60), done("a", 50), everyState[7])...)
	r.on("session:a")
	if s := ansi.Strip(r.m.hintLine()); !strings.Contains(s, "h close Done") {
		t.Errorf("a Done session's hints don't name h: %q", s)
	}
	r.press("h")
	r.wantDone("h on a session", doneKey, false)
	r.press("h")
	r.wantDone("h on the closed line", doneKey, false)
	r.press("enter", "h")
	r.wantDone("h on the open line", doneKey, false)

	r.project.setGroupOpen("g", true)
	r.project.setDoneOpen(true)
	r.on("session:g-web")
	r.press("h")
	r.wantDone("h on a group's session", "group:g", true)
	r.press("h")
	r.wantDone("h on the closed group", doneKey, false)

	r.on("session:stopped")
	r.project.setDoneOpen(true)
	r.press("h")
	r.wantDone("h above the line", "session:stopped", true)
	if s := r.said(); !strings.Contains(s, "Select a ticket group") {
		t.Errorf("h above the line says %q", s)
	}
}

// TestSearchDone: search finds a Done session only while the line is open (plan
// decision 14).
func TestSearchDone(t *testing.T) {
	r, _ := doneRouter(t, append(doneGroup("g", 60), done("a", 50), everyState[7])...)
	r.on("session:stopped")
	for _, what := range []string{"Finished a", "pr-#60"} {
		r.press("/")
		for _, c := range what {
			r.press(string(c))
		}
		r.press("enter")
		if s := r.said(); !strings.Contains(s, "No match") {
			t.Errorf("closed, a search for %q says %q", what, s)
		}
		r.wantDone("a search for "+what, "session:stopped", false)
	}
	r.project.setDoneOpen(true)
	r.press("/", "F", "i", "n", "i", "s", "h", "e", "d", " ", "a", "enter")
	r.wantDone("a search with the line open", "session:a", true)
}

// TestDoneLinePanel: with the panel open the line says how to reach its
// sessions, and Enter opens the line, not the panel.
func TestDoneLinePanel(t *testing.T) {
	r, _ := doneRouter(t, done("a", 50), everyState[7])
	r.on("session:stopped")
	r.press("enter", "j")
	r.wantDone("j", doneKey, false)
	if s := peekOf(stripped(r.m)); !strings.Contains(s, "✓ Done (1)") || !strings.Contains(s, "Enter opens the line to its sessions.") {
		t.Errorf("the panel on the closed line:\n%s", s)
	}
	r.press("enter")
	if s := peekOf(stripped(r.m)); !strings.Contains(s, "Choose a session below the line") {
		t.Errorf("the panel on the open line:\n%s", s)
	}
	r.press("esc")
	if r.project.PeekOpen() || r.m.Current().ID() != Project {
		t.Error("Esc didn't close only the panel")
	}
	r.wantDone("Esc", doneKey, true)
}

// TestOpeningDoneScrolls: in a list longer than the screen, Enter on the line
// brings its sessions into sight, and the line stays (work plan D7).
func TestOpeningDoneScrolls(t *testing.T) {
	for _, n := range []int{2, 40} {
		var sessions []seeded
		for i := range 30 {
			sessions = append(sessions, seeded{id: fmt.Sprint("w", i), ticket: 100 + i, title: "Works", status: isWorking})
		}
		for i := range n {
			sessions = append(sessions, done(fmt.Sprint("d", i), 200+i))
		}
		r, _ := doneRouter(t, sessions...)
		r.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		r.press("G")
		if s := stripped(r.m); !strings.Contains(s, "› ✓ Done (") {
			t.Fatalf("G isn't on the line:\n%s", s)
		}
		r.press("enter")
		s := stripped(r.m)
		for _, want := range []string{"› ✓ Done (", "Finished d0", "Finished d1"} {
			if !strings.Contains(s, want) {
				t.Errorf("%d Done: %q doesn't show:\n%s", n, want, s)
			}
		}
		if n == 40 {
			// Going down and back up scrolls as in any list.
			r.press("j", "k")
			if s := stripped(r.m); !strings.Contains(s, "› ✓ Done (") {
				t.Errorf("j and k left the line:\n%s", s)
			}
		}
		r.press("enter")
		if s := stripped(r.m); !strings.Contains(s, "› ✓ Done (") {
			t.Errorf("closing it left the line:\n%s", s)
		}
	}
}

// TestDoneLineNotInConfig: a project that isn't in the config folds its Done
// sessions too, and dispatch isn't offered.
func TestDoneLineNotInConfig(t *testing.T) {
	r, _ := doneRouter(t, done("a", 50))
	r.project.SetConfig(&config.Config{}, nil)
	r.on(doneKey)
	if r.doneLine() != "✓ Done (1)" || slices.Contains(r.project.Hints(), "dispatch") {
		t.Errorf("the line is %q, with the hints %v", r.doneLine(), r.project.Hints())
	}
}

// TestCleanupOfferOpensTheLine: when Focus offers the cleanup of a session that a
// merge made Done, the line opens in the open project, once, and neither the
// selection nor the tab moves. The message says where the key works (work plan
// D9).
func TestCleanupOfferOpensTheLine(t *testing.T) {
	start := func(t *testing.T) (*router, *store.Store) {
		r, st := doneRouter(t, done("a", 50), everyState[5], everyState[6], everyState[7])
		r.on("session:stopped")
		return r, st
	}
	for _, tc := range []struct {
		name  string
		ids   []string
		on    string
		tab   int
		says  string
		count string
	}{
		{"one", []string{"working"}, "session:stopped", runningPage,
			"#19 Done: c on its row cleans up. Its pull request merged", "✓ Done (2)"},
		{"the selected one", []string{"working"}, "session:working", runningPage,
			"#19 Done: c cleans up. Its pull request merged", "✓ Done (2)"},
		{"several", []string{"review", "working"}, "session:stopped", runningPage,
			"2 Done: c on each row cleans up: #18, #19. Their pull requests merged", "✓ Done (3)"},
		{"several, one selected", []string{"review", "working"}, "session:working", runningPage,
			"2 Done: c on each row cleans up: #18, #19. Their pull requests merged", "✓ Done (3)"},
		{"with the line selected", []string{"working"}, doneKey, runningPage,
			"#19 Done: c on its row cleans up. Its pull request merged", "✓ Done (2)"},
		{"on another tab", []string{"working"}, "session:stopped", backlogPage,
			"#19 Done: c on its row cleans up, on the Running tab: 1 goes there. Its pull request merged", "✓ Done (2)"},
		{"several, on another tab", []string{"review", "working"}, "session:stopped", outsidePage,
			"2 Done: c on each row cleans up: #18, #19, on the Running tab: 1 goes there. Their pull requests merged", "✓ Done (3)"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, st := start(t)
			r.on(tc.on)
			r.press(tabs[tc.tab].key)
			row := r.selectedKey()
			merge(t, st, tc.ids...)
			r.load()
			said := r.said()
			for _, id := range tc.ids {
				if s, err := st.GetSession(ctx, id); err != nil || !strings.Contains(said, fmt.Sprint("#", s.TicketNumber)) {
					t.Errorf("%q doesn't name %s (%v)", said, id, err)
				}
				if _, _, ok := rowOf(r.project, "session:"+id); !ok {
					t.Errorf("%s has no row", id)
				}
			}
			// The store's order isn't the message's concern.
			if said != tc.says && said != strings.Replace(tc.says, "#18, #19", "#19, #18", 1) {
				t.Errorf("Focus says %q, want %q", said, tc.says)
			}
			r.wantPage("after the offer", tc.tab)
			r.wantDone("after the offer", row, true)
			if got := r.doneLine(); got != tc.count {
				t.Errorf("the line is %q, want %q", got, tc.count)
			}
			r.press("1")
			r.wantDone("back on Running", tc.on, true)

			// Closed by the developer, it stays closed.
			r.project.setDoneOpen(false)
			r.load()
			if r.project.doneOpen {
				t.Error("the line opened again by itself")
			}
		})
	}

	t.Run("while another message shows", func(t *testing.T) {
		r, st := start(t)
		r.m.Inform("Something else")
		merge(t, st, "working")
		r.load()
		r.wantDone("before the offer", "session:stopped", false)
		r.m.msg = message{}
		r.m.announceMerged()
		r.wantDone("after the offer", "session:stopped", true)
	})
	t.Run("in the Diff view", func(t *testing.T) {
		r, st := start(t)
		r.m.Open(Diff)
		r.load()
		merge(t, st, "working")
		r.load()
		if s := r.said(); s != "api #19 Done: c on its row cleans up. Its pull request merged" {
			t.Errorf("Focus says %q", s)
		}
		r.m.Back()
		r.load()
		r.wantDone("back from Diff", "session:stopped", true)
	})
	t.Run("in the Projects view", func(t *testing.T) {
		r, st := start(t)
		r.m.GoTo(Projects)
		r.load()
		merge(t, st, "working")
		r.load()
		if s := r.said(); s != "api #19 Done: c on its row cleans up. Its pull request merged" {
			t.Errorf("Focus says %q", s)
		}
		r.firstOpen("api")
		r.load()
		r.wantDone("opened after the offer", "session:stopped", false)
	})
	t.Run("in another project", func(t *testing.T) {
		r, _ := start(t)
		r.m.merged.waiting = []store.Session{{ID: "docs", Project: "docs", TicketNumber: 70}}
		r.m.announceMerged()
		r.wantDone("another project's offer", "session:stopped", false)
		if s := r.said(); s != "docs #70 Done: c on its row cleans up. Its pull request merged" {
			t.Errorf("Focus says %q", s)
		}
	})
	t.Run("a group that isn't Done", func(t *testing.T) {
		group := doneGroup("g", 60)
		group[0].status, group[1].status = isWorking, isWorking
		r, st := doneRouter(t, append(group, done("a", 50), everyState[7])...)
		r.on("session:stopped")
		merge(t, st, "g-api")
		r.load()
		r.wantDone("one of the group's sessions", "session:stopped", false)
		r.m.msg = message{}
		merge(t, st, "g-web")
		r.load()
		r.wantDone("the last of them", "session:stopped", true)
	})
	t.Run("a group that isn't Done, with nothing else Done", func(t *testing.T) {
		group := doneGroup("g", 60)
		group[0].status, group[1].status, group[1].cleaned = isWorking, isWorking, true
		r, st := doneRouter(t, append(group, everyState[7])...)
		r.on("session:stopped")
		merge(t, st, "g-api")
		r.load()
		if s := r.said(); !strings.HasPrefix(s, "#60 in acme/api Done: c on its row") {
			t.Errorf("Focus says %q, want the offer", s)
		}
		// The other one has no worktree, so its merge offers nothing.
		r.m.msg = message{}
		merge(t, st, "g-web")
		r.load()
		if s := r.said(); s != "" {
			t.Errorf("Focus says %q", s)
		}
		r.wantDone("the group is Done without an offer", "session:stopped", false)
	})
}
