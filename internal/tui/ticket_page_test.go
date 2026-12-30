package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/store"
)

// setTicket stores the tickets of backlogTickets, with change made to number n.
func (r *router) setTicket(st *store.Store, n int, change func(t *store.Ticket)) {
	r.t.Helper()
	tickets := backlogTickets()
	for i := range tickets {
		if tickets[i].Number == n {
			change(&tickets[i])
		}
	}
	r.setTickets(st, tickets)
}

func (r *router) setTickets(st *store.Store, tickets []store.Ticket) {
	r.t.Helper()
	if err := st.ReplaceTickets(ctx, "api", tickets, tNow); err != nil {
		r.t.Fatal(err)
	}
	r.load()
}

// ticketRouter shows the Backlog tab of a project whose ticket 2 has every field
// and body as its description.
func ticketRouter(t *testing.T, body string) (*router, *store.Store) {
	t.Helper()
	r, st := tabsRouter(t, nil)
	r.setTicket(st, 2, func(k *store.Ticket) {
		k.Body, k.Author, k.Assignees, k.Created = body, "dev3", []string{"dev1", "dev2"}, tNow.Add(-73*time.Hour)
	})
	r.on(tabRow[backlogPage])
	return r, st
}

// wantTicket checks which ticket's page shows, 0 for none, and that the row under
// it is that ticket's.
func (r *router) wantTicket(what string, n int) {
	r.t.Helper()
	got := 0
	if p := r.project.ticket; p != nil {
		got = p.t.Number
	}
	if got != n {
		r.t.Errorf("%s: the page of ticket %d shows, want %d", what, got, n)
	}
	if head := strings.Split(stripped(r.m), "\n")[1]; strings.Contains(head, "Ticket #") != (n != 0) {
		r.t.Errorf("%s: the header is %q", what, head)
	}
	if row, ok := r.project.lists[backlogPage].Selected(); n != 0 && (!ok || !strings.HasSuffix(row.Key(), fmt.Sprintf("#%d", n))) {
		r.t.Errorf("%s: the row under the page is %v", what, row)
	}
}

// TestTicketPageGolden snapshots a ticket's page at 80 and 200 columns: with each
// element of Markdown, at its top and its end, without a description, and gone
// from the list.
func TestTicketPageGolden(t *testing.T) {
	for name, set := range map[string]func(r *router, st *store.Store){
		"page": func(r *router, st *store.Store) { r.press("enter") },
		"end": func(r *router, st *store.Store) {
			r.press("enter")
			r.m.Render()
			r.press("G")
		},
		"empty": func(r *router, st *store.Store) {
			r.on("ticket:acme/web#4")
			r.press("enter")
		},
		"gone": func(r *router, st *store.Store) {
			r.press("enter")
			r.setTickets(st, slices.DeleteFunc(backlogTickets(), func(k store.Ticket) bool { return k.Number == 2 }))
		},
	} {
		for _, size := range [][2]int{{80, 24}, {200, 40}} {
			t.Run(fmt.Sprintf("%s-%dx%d", name, size[0], size[1]), func(t *testing.T) {
				r, st := ticketRouter(t, everyElement)
				r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				set(r, st)
				out := stripped(r.m)
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestTicketPageOpens: Enter opens the page at full width with every field, from
// what is already read, and Esc goes back to the row, with the filter kept.
func TestTicketPageOpens(t *testing.T) {
	r, _ := ticketRouter(t, "The *body*.")
	r.press("f", "b", "u", "g", "enter")
	r.on(tabRow[backlogPage])
	if _, cmd := r.m.Update(keyMsg("enter")); cmd != nil {
		t.Error("Enter started a command")
	}
	r.wantTicket("Enter", 2)
	s := stripped(r.m)
	for _, want := range []string{"Handle a closed board", "acme/api", "bug, good first issue", "@dev3", "@dev1, @dev2", "3d ago", "The body.", CommentsText, "2 of 2"} {
		if !strings.Contains(s, want) {
			t.Errorf("the page lacks %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "Archived (") || strings.Contains(s, "Fix the login redirect") {
		t.Errorf("the list still shows:\n%s", s)
	}
	r.press("esc")
	r.wantTicket("Esc", 0)
	r.wantTab("Esc", backlogPage, tabRow[backlogPage])
	if r.project.filter.empty() {
		t.Error("Esc cleared the filter too")
	}
}

// TestTicketPageSteps: ] and [ follow the filtered order, start at the top, stop
// at the ends with a message, and Esc goes to the row of the last one shown.
func TestTicketPageSteps(t *testing.T) {
	r, _ := ticketRouter(t, strings.Repeat("line\n", 300))
	r.press("f", "b", "u", "g", "enter")
	r.on("ticket:acme/web#1")
	r.press("enter")
	r.wantTicket("Enter", 1)
	r.press("[")
	if want := "There is no ticket before #1 in the list"; r.said() != want {
		t.Errorf("[ on the first says %q, want %q", r.said(), want)
	}
	r.press("]")
	r.wantTicket("]", 2)
	r.m.Render()
	r.press("G")
	if r.project.ticketScroll.offset == 0 {
		t.Error("G didn't scroll")
	}
	r.press("]")
	r.wantTicket("] on the last", 2)
	if want := "There is no ticket after #2 in the list"; r.said() != want {
		t.Errorf("] on the last says %q, want %q", r.said(), want)
	}
	r.press("[")
	r.wantTicket("[", 1)
	if r.project.ticketScroll.offset != 0 {
		t.Error("the next ticket doesn't start at its top")
	}
	r.press("]", "esc")
	r.wantTab("Esc", backlogPage, "ticket:acme/api#2")
	// Without a page there is no next one.
	r.settle()
	r.press("]")
	if want := "Open a ticket with Enter first, to go from one to the next"; r.said() != want || r.project.ticket != nil {
		t.Errorf("] on the list says %q, want %q", r.said(), want)
	}
}

// TestTicketPageScrolls: at 80 by 24, j, k, g g, G and the wheel scroll a long
// description to its end and back, and the end stays in sight when it shrinks.
func TestTicketPageScrolls(t *testing.T) {
	var body strings.Builder
	for i := range 100 {
		fmt.Fprintf(&body, "line %d\n", i+1)
	}
	r, st := ticketRouter(t, body.String()+"the end")
	r.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	r.press("enter")
	shows := func(what string, want ...string) {
		t.Helper()
		s := stripped(r.m)
		checkSize(t, s, 80, 24)
		for _, w := range append(want, CommentsText) {
			if !strings.Contains(s, w) {
				t.Errorf("%s: the page lacks %q:\n%s", what, w, s)
			}
		}
	}
	shows("opened", "Handle a closed board", "lines 1–17 of 109")
	r.press("k")
	shows("k at the top", "lines 1–17 of")
	r.press("j", "j")
	shows("j j", "lines 3–19 of")
	r.press("k")
	shows("k", "lines 2–18 of")
	r.press("G")
	shows("G", "the end", "line 100", "lines 93–109 of 109")
	r.press("j")
	shows("j at the end", "lines 93–109 of")
	r.m.Update(tea.MouseWheelMsg{Button: tea.MouseWheelUp, X: 5, Y: 5})
	shows("the wheel", "lines 92–108 of")
	r.press("g", "g")
	shows("g g", "Handle a closed board", "lines 1–17 of")
	r.press("G")
	r.setTicket(st, 2, func(k *store.Ticket) { k.Body = strings.Repeat("short\n", 20) + "new end" })
	shows("a shorter one", "new end")
	if out := ansi.Strip(r.m.renderLine()); !strings.Contains(out, "] next  [ previous") || !strings.Contains(out, "d dispatch") || !strings.Contains(out, "Esc back") || !strings.Contains(out, "b next blocked") || !strings.Contains(out, "j down") {
		t.Errorf("the hints are %q", out)
	}
}

// TestTicketPageDispatches: d opens the picker for the ticket shown, Esc there
// goes back to the page, and a dispatch to Backlog.
func TestTicketPageDispatches(t *testing.T) {
	r, _ := ticketRouter(t, "x")
	r.on("ticket:acme/web#1")
	r.press("enter", "]", "d")
	pk := r.project.picker
	if pk == nil || pk.ticket.id.Number != 2 || pk.ticket.id.Repo != "acme/api" || pk.again {
		t.Fatalf("d opened %+v", pk)
	}
	r.press("esc")
	r.wantTicket("Esc in the picker", 2)
	r.press("d")
	r.run("enter")
	r.wantTicket("dispatched", 0)
	if !r.project.onTab(backlogPage) || !strings.Contains(r.said(), "Started Claude Code") {
		t.Errorf("after the dispatch: tab %d, %q", r.project.panes[0].PageIndex(), r.said())
	}
	r.load()
	if _, _, ok := rowOf(r.project, "ticket:acme/api#2"); ok || !r.project.onTab(backlogPage) {
		t.Error("the ticket is still in the backlog, or another tab shows")
	}
}

// TestTicketPageOfOneGone: a ticket that leaves the list stays readable and the
// page says so, d refuses it, and ], [ and Esc go on from its place. One that
// comes back is as before.
func TestTicketPageOfOneGone(t *testing.T) {
	without := func(gone ...int) []store.Ticket {
		return slices.DeleteFunc(backlogTickets(), func(k store.Ticket) bool { return slices.Contains(gone, k.Number) })
	}
	// The list is 1, 2, 4.
	for _, tc := range []struct {
		open       string
		gone       []int
		next, prev int
		esc        string
	}{
		{"ticket:acme/api#2", []int{2}, 4, 1, "ticket:acme/web#4"},
		{"ticket:acme/api#2", []int{1, 2}, 4, 0, "ticket:acme/web#4"},
		{"ticket:acme/web#1", []int{1}, 2, 0, "ticket:acme/api#2"},
		{"ticket:acme/web#4", []int{2, 4}, 0, 1, "ticket:acme/web#1"},
		{"ticket:acme/web#4", []int{4}, 0, 2, "ticket:acme/api#2"},
		{"ticket:acme/web#4", []int{1, 2, 3, 4}, 0, 0, ""},
	} {
		for key, want := range map[string]int{"]": tc.next, "[": tc.prev, "esc": 0} {
			r, st := ticketRouter(t, "Still *here*.")
			r.on(tc.open)
			r.press("enter")
			title := r.project.ticket.t.Title
			r.setTickets(st, without(tc.gone...))
			r.load()
			if s := stripped(r.m); !strings.Contains(s, title) || !strings.Contains(s, "has gone from the list: it is no longer in the backlog") {
				t.Errorf("%s gone: the page is\n%s", tc.open, s)
			}
			r.press("d")
			if !strings.Contains(r.said(), "is no longer in the backlog, so it can't be dispatched") || r.m.Overlay() != nil || slices.Contains(r.project.Hints(), "dispatch") {
				t.Errorf("%s gone: d says %q", tc.open, r.said())
			}
			r.settleSaid()
			r.press(key)
			switch {
			case key == "esc":
				r.wantTab("Esc, "+tc.open+" gone", backlogPage, tc.esc)
			case want == 0:
				if !strings.HasPrefix(r.said(), "There is no ticket") {
					t.Errorf("%s with %v gone: %s says %q", tc.open, tc.gone, key, r.said())
				}
			default:
				r.wantTicket(fmt.Sprintf("%s with %v gone, %s", tc.open, tc.gone, key), want)
			}
		}
	}

	r, st := ticketRouter(t, "x")
	r.press("enter")
	r.setTickets(st, without(2))
	r.setTickets(st, backlogTickets())
	r.wantTicket("back again", 2)
	if s := stripped(r.m); strings.Contains(s, "gone from") {
		t.Errorf("the page still says it has gone:\n%s", s)
	}
	// Out of the filter, it is still in the backlog.
	r.press("esc", "f", "b", "u", "g", "enter")
	r.on(tabRow[backlogPage])
	r.press("enter")
	r.setTicket(st, 2, func(k *store.Ticket) { k.Labels = nil })
	if s := stripped(r.m); !strings.Contains(s, "it no longer matches the filter") {
		t.Errorf("the page doesn't say that the filter hides it:\n%s", s)
	}
	r.press("d")
	if r.project.picker == nil {
		t.Errorf("d says %q", r.said())
	}
	// Out of the config, the project has no backlog.
	r.settle()
	r.press("esc")
	r.on("ticket:acme/web#1")
	r.press("enter")
	r.project.SetConfig(&config.Config{}, nil)
	if s := stripped(r.m); !strings.Contains(s, "no longer in the backlog") {
		t.Errorf("the page of a project that left the config:\n%s", s)
	}
}

// settleSaid drops the message.
func (r *router) settleSaid() { r.m.msg = message{} }

// TestTicketPageMakesWay: the jump key, a notification's click, a tab's key and
// opening a project from the Projects view leave the page.
func TestTicketPageMakesWay(t *testing.T) {
	for what, leave := range map[string]func(r *router){
		"b":            func(r *router) { r.jump() },
		"a click":      func(r *router) { r.project.OpenSession(r.m, store.Session{ID: "perm", Project: "api"}) },
		"opened again": func(r *router) { r.project.ShowProject("api"); r.load() },
		"1":            func(r *router) { r.press("1") },
		"3":            func(r *router) { r.press("3") },
	} {
		r, _ := ticketRouter(t, "x")
		r.press("enter")
		leave(r)
		r.wantTicket(what, 0)
		session := what == "b" || what == "a click"
		if session != r.project.PeekOpen() || r.m.focused(r.project) != 0 {
			t.Errorf("%s: the panel is open: %v, pane %d has the focus", what, r.project.PeekOpen(), r.m.focused(r.project))
		}
		if r.project.onTab(backlogPage) != (what == "3") {
			t.Errorf("%s: %s shows", what, tabs[r.project.panes[0].PageIndex()].title)
		}
		if _, ok := r.project.SelectedSession(); session && !ok {
			t.Errorf("%s: no session is selected", what)
		}
	}
}

// TestEveryActionOnATicketPage goes over the registry on the page: each action
// does something or says why not, and none closes the page but those that leave
// it. The motions have nowhere to go on a short page.
func TestEveryActionOnATicketPage(t *testing.T) {
	r, _ := ticketRouter(t, "x")
	leaves := []string{"back", "tab-running", "tab-outside", "tab-backlog", "tab-archived", "quit"}
	for _, a := range r.m.reg.Actions() {
		if !a.WorksIn(Project) {
			continue
		}
		r.settle()
		r.on(tabRow[backlogPage])
		r.press("enter")
		r.m.Render()
		still := slices.Contains([]string{"down", "up", "top", "bottom"}, a.Name)
		cmd := a.Run(r.m)
		p := r.project.ticket
		did := cmd != nil || r.said() != "" || r.m.Overlay() != nil || r.m.Mode() != Normal || p == nil || p.t.Number != 2
		if did == still {
			t.Errorf("%s does or says something: %v, want %v", a.Name, did, !still)
		}
		if (p == nil) != (slices.Contains(leaves, a.Name) && a.Name != "quit") {
			t.Errorf("%s: the page is closed: %v", a.Name, p == nil)
		}
	}
	r.settle()
	r.on(tabRow[backlogPage])
	r.press("enter", "f")
	if want := "The filter narrows the list of tickets: Esc goes back to it"; r.said() != want {
		t.Errorf("f says %q, want %q", r.said(), want)
	}
	r.press("enter")
	if want := "#2 is open already: Esc goes back"; r.said() != want {
		t.Errorf("Enter says %q, want %q", r.said(), want)
	}
}

// TestTicketPageKeysMoved: the page's keys can be remapped, its messages follow,
// and Help lists them.
func TestTicketPageKeysMoved(t *testing.T) {
	rebind, keys := moved()
	r, _ := tabsRouter(t, rebind)
	r.on("ticket:acme/web#1")
	r.press(keys["peek"], keys["next-ticket"])
	r.wantTicket("next-ticket's new key", 2)
	r.press(keys["prev-ticket"])
	r.wantTicket("prev-ticket's new key", 1)
	r.press(keys["filter"])
	if want := keys["back"] + " goes back to it"; !strings.Contains(r.said(), want) {
		t.Errorf("filter says %q, want %q in it", r.said(), want)
	}
	r.press(keys["help"])
	rows := helpRowsOf(r.openedHelp())
	for _, name := range []string{"next-ticket", "prev-ticket", "peek"} {
		if !slices.ContainsFunc(rows, func(h helpRow) bool { return h.name == name && h.keys == keys[name] }) {
			t.Errorf("help doesn't list %s", name)
		}
	}
}

// TestTicketFieldsAreSafe: whatever another person writes in any field of a
// ticket, the page draws the same frame around it, in Focus's colours only.
func TestTicketFieldsAreSafe(t *testing.T) {
	fields := map[string]func(k *store.Ticket, s string){
		"title":       func(k *store.Ticket, s string) { k.Title = s },
		"repository":  func(k *store.Ticket, s string) { k.Repo = "acme/" + s },
		"label":       func(k *store.Ticket, s string) { k.Labels = []string{s, "bug"} },
		"author":      func(k *store.Ticket, s string) { k.Author = s },
		"assignee":    func(k *store.Ticket, s string) { k.Assignees = []string{s, "dev1"} },
		"description": func(k *store.Ticket, s string) { k.Body = s + "\n\n[" + s + "](http://a.example/" + s + ")" },
	}
	r, _ := ticketRouter(t, "x")
	for name, set := range fields {
		for what, bad := range hostile {
			// Its number isn't in the list, whose own ticket would show instead.
			k := store.Ticket{Repo: "acme/api", Number: 99, Title: "Title"}
			set(&k, "seen"+bad)
			r.project.openTicket(k)
			for _, width := range []int{76, 30} {
				out := r.project.ticketContent(width, 60)
				checkSafe(t, what+" in the "+name, out)
				if !strings.Contains(ansi.Strip(out), "seen") {
					t.Errorf("%s in the %s: the field doesn't show:\n%q", what, name, out)
				}
			}
		}
	}
}

// TestTicketPageWithoutFields: what the store doesn't have shows as such.
func TestTicketPageWithoutFields(t *testing.T) {
	r, _ := ticketRouter(t, "<!-- describe the bug -->\n")
	r.press("enter")
	if s := stripped(r.m); !strings.Contains(s, NoDescriptionText) {
		t.Errorf("only a comment:\n%s", s)
	}
	r.press("]")
	s := stripped(r.m)
	for _, want := range []string{NoDescriptionText, "Labels      none", "Author      not known", "Assignees   nobody", "Opened      not known"} {
		if !strings.Contains(s, want) {
			t.Errorf("the page lacks %q:\n%s", want, s)
		}
	}
}

// TestTicketRendersOnce: the description is rendered again only for another
// width or text; the plain text shows when it fails, and one that is too slow
// isn't tried again.
func TestTicketRendersOnce(t *testing.T) {
	defer func() { markdown = renderMarkdown }()
	calls, fail := 0, error(nil)
	markdown = func(s string, width int) (string, error) {
		calls++
		return "drawn " + s, fail
	}
	r, st := ticketRouter(t, "**one**")
	draw := func(what, want string, n int) {
		t.Helper()
		if s := stripped(r.m); !strings.Contains(s, want) || calls != n {
			t.Errorf("%s: rendered %d times, want %d, with %q in\n%s", what, calls, n, want, s)
		}
	}
	size := func(w int) { r.m.Update(tea.WindowSizeMsg{Width: w, Height: 24}) }
	r.press("enter")
	draw("opened", "drawn **one**", 1)
	r.press("j", "k")
	r.load()
	draw("again", "drawn **one**", 1)
	size(90)
	draw("another width", "drawn **one**", 2)
	r.setTicket(st, 2, func(k *store.Ticket) { k.Body = "**two**" })
	draw("another text", "drawn **two**", 3)
	fail = errors.New("broken")
	size(91)
	draw("failed", " **two**", 4)
	size(92)
	draw("failed, another width", " **two**", 5)
	if strings.Contains(stripped(r.m), "drawn") {
		t.Error("a failed rendering shows")
	}
	fail = errMarkdownSlow
	size(93)
	draw("slow", " **two**", 6)
	size(94)
	draw("slow, another width", " **two**", 6)
	fail = nil
	r.setTicket(st, 2, func(k *store.Ticket) { k.Body = "**three**" })
	draw("another text after a slow one", "drawn **three**", 7)
}

// TestSlowTicketIsTriedOnce: a description that took too long to render shows as
// plain text at once when its page opens again, by any way, and only a new text
// is rendered. One that wasn't tried, since others still run, is tried again.
func TestSlowTicketIsTriedOnce(t *testing.T) {
	defer func() { markdown = renderMarkdown }()
	tried, fail := map[string]int{}, errMarkdownSlow
	markdown = func(s string, _ int) (string, error) {
		tried[s]++
		return "drawn " + s, fail
	}
	r, st := ticketRouter(t, "**slow**")
	visit := func(what string, slow int, want string, keys ...string) {
		t.Helper()
		r.press(keys...)
		if s := stripped(r.m); tried["**slow**"] != slow || !strings.Contains(s, want) {
			t.Errorf("%s: tried %d times, want %d, with %q in\n%s", what, tried["**slow**"], slow, want, s)
		}
	}
	visit("opened", 1, " **slow**", "enter")
	visit("opened again", 1, " **slow**", "esc", "enter")
	visit("stepped back to", 1, " **slow**", "]", "[")
	r.project.ShowProject("api")
	r.load()
	r.press("3")
	r.on(tabRow[backlogPage])
	visit("the project opened again", 1, " **slow**", "enter")

	fail = errMarkdownBusy
	r.setTicket(st, 2, func(k *store.Ticket) { k.Body = "**next**" })
	visit("while others run", 1, " **next**")
	fail = nil
	visit("once they end", 1, "drawn **next**", "esc", "enter")
	r.setTicket(st, 2, func(k *store.Ticket) { k.Body = "**slow**" })
	visit("the slow text again", 1, " **slow**")
}

// TestTicketPageAtSmallHeights: the lines that don't scroll give way to the
// ticket when the page is too low for both.
func TestTicketPageAtSmallHeights(t *testing.T) {
	r, st := ticketRouter(t, "The body.")
	r.press("enter")
	draw := func(what string, width, height int, comments, gone bool) {
		t.Helper()
		s := ansi.Strip(r.project.ticketContent(width, height))
		if n := strings.Count(s, "\n") + 1; n != height {
			t.Errorf("%s: %d lines in %d", what, n, height)
		}
		if !strings.Contains(s, "Handle a closed board") {
			t.Errorf("%s: the ticket doesn't show:\n%s", what, s)
		}
		if strings.Contains(s, CommentsText) != comments || strings.Contains(s, "has gone from the list") != gone {
			t.Errorf("%s: want comments %v and gone %v:\n%s", what, comments, gone, s)
		}
	}
	draw("1 row", 76, 1, false, false)
	draw("5 rows", 76, 5, false, false)
	draw("6 rows", 76, 6, true, false)
	r.setTickets(st, nil)
	draw("gone, 5 rows", 76, 5, false, false)
	draw("gone, 6 rows", 76, 6, true, true) // two lines, a blank, one of the ticket, a blank, one
	draw("gone, narrow", 24, 9, false, false)
	if r.project.ticketContent(76, 0) != "" || r.project.ticketContent(0, 9) != "" {
		t.Error("a page without room draws something")
	}
}

// TestTicketPageClosedSaysNothing: what the page would say is empty without it.
func TestTicketPageClosedSaysNothing(t *testing.T) {
	r, _ := ticketRouter(t, "x")
	v := r.project
	if v.ticketStatus() != "" || v.ticketContent(76, 20) != "" {
		t.Error("a page that isn't open says something")
	}
	if tab := v.newTicketPane().Pages[0].Tab(); tab.Name != "Ticket" || tab.Count != -1 {
		t.Errorf("its tab is %+v", tab)
	}
	for _, a := range v.ticketActions()[1:] { // the first works without the page
		if hint := a.HintNow(); hint != "" {
			t.Errorf("%s hints %q", a.Name, hint)
		}
	}
	r.press("?")
	if r.m.focusedScroll() != nil {
		t.Error("text scrolls under an overlay")
	}
}

// TestTicketPageKeepsThePanel: what is under the page stays as it was, the focus
// on the panel included, for a page that opens from a session (#230).
func TestTicketPageKeepsThePanel(t *testing.T) {
	r, _ := ticketRouter(t, "x")
	r.on("session:perm")
	r.press("enter", "ctrl+w")
	r.project.openTicket(store.Ticket{Repo: "acme/api", Number: 12, Title: "Its ticket"})
	if s := stripped(r.m); !strings.Contains(s, "Its ticket") || strings.Contains(s, "Peek") {
		t.Errorf("the page isn't alone:\n%s", s)
	}
	r.press("esc")
	if !r.project.PeekOpen() || r.m.focused(r.project) != 1 || !r.project.onTab(runningPage) || r.project.lists[runningPage].Index() == 0 {
		t.Errorf("after Esc: panel %v, pane %d", r.project.PeekOpen(), r.m.focused(r.project))
	}
}

// TestScroll keeps the window inside the text.
func TestScroll(t *testing.T) {
	lines := []string{"a", "b", "c", "d", "e"}
	var s Scroll
	s.Move(3) // before it was drawn
	for _, tc := range []struct {
		move, height int
		want         string
	}{{0, 2, "ab"}, {1, 2, "bc"}, {9, 2, "de"}, {0, 4, "bcde"}, {0, 9, "abcde"}, {5, 9, "abcde"}, {0, 0, ""}} {
		s.Move(tc.move)
		if got := strings.Join(s.window(lines, tc.height), ""); got != tc.want {
			t.Errorf("move %d, height %d: %q, want %q", tc.move, tc.height, got, tc.want)
		}
	}
	if got := s.window(nil, 3); len(got) != 0 {
		t.Errorf("no lines give %q", got)
	}
}
