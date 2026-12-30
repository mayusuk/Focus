package tui

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// outsider is a session started outside Focus to store for the tests. It runs
// in iTerm2 on ttys00<pid>.
type outsider struct {
	id, agent, project string
	pid                int
	status             rules.Status
	waiting            core.Waiting
	summary, output    string
	// worktree is where it works, and checkout the main checkout of that;
	// both empty outside git, when folder says where it works.
	worktree, checkout, folder string
	branch                     string
	// ticket of acme/api is the one it is linked to.
	ticket int
}

var working = rules.Status{State: rules.Working}

func blockedOn(r rules.Reason) rules.Status { return rules.Status{State: rules.Blocked, Reason: r} }

// seedOutside stores sessions, and links those with a ticket.
func seedOutside(t *testing.T, st *store.Store, sessions ...outsider) {
	t.Helper()
	for _, s := range sessions {
		putOutside(t, st, s)
		if s.ticket != 0 {
			if _, err := st.LinkOutside(ctx, orDefault(s.agent, "claude"), s.id, "acme/api", s.ticket); err != nil {
				t.Fatal(err)
			}
		}
	}
}

func putOutside(t *testing.T, st *store.Store, s outsider) {
	t.Helper()
	_, _, err := st.UpsertOutside(ctx, orDefault(s.agent, "claude"), s.id, store.OutsideProcess{PID: s.pid, Started: tNow},
		func(o *store.OutsideSession, _ store.OutsideBefore) error {
			o.Project, o.State, o.Reason = s.project, core.StateName(s.status.State), core.ReasonName(s.status.Reason)
			o.Summary, o.LastOutput, o.Branch = s.summary, s.output, s.branch
			o.Terminal, o.TTY = "iTerm.app", fmt.Sprintf("/dev/ttys%03d", s.pid)
			o.WorktreePath, o.CheckoutPath, o.Folder = s.worktree, s.checkout, orDefault(s.folder, s.worktree)
			b, err := json.Marshal(s.waiting)
			o.Waiting = b
			return err
		})
	if err != nil {
		t.Fatal(err)
	}
}

// The outside sessions of most tests: three in api with no ticket, one of them
// in the developer's checkout, and one linked to acme/api#3.
var (
	askOutside = outsider{id: "ask", project: "api", pid: 1, status: blockedOn(rules.Question), branch: "main",
		waiting: core.Waiting{Question: "Shall I drop the old index?"}, output: "Shall I drop the old index?",
		summary: "Speeds up the board query", worktree: "/src/api", checkout: "/src/api"}
	permOutside = outsider{id: "perm", agent: "codex", project: "api", pid: 2, status: blockedOn(rules.Permission), branch: "try-it",
		waiting: core.Waiting{Tool: "Bash", ToolInput: json.RawMessage(`{"command":"make test"}`)},
		summary: "Tries another parser", output: "I'll run the tests.", worktree: "/src/api-try", checkout: "/src/api"}
	workOutside = outsider{id: "work", project: "api", pid: 3, status: working, branch: "docs",
		summary: "Writes the docs", output: "Now the last page.", worktree: "/src/api-docs", checkout: "/src/api"}
	linkedOutside = outsider{id: "linked", project: "api", pid: 4, status: working, branch: "board", ticket: 3,
		summary: "Reads the board", output: "Reading the board.", worktree: "/src/api-board", checkout: "/src/api"}
	otherOutside = outsider{id: "other", pid: 5, status: blockedOn(rules.Question), waiting: core.Waiting{Question: "Which colour?"},
		summary: "Restyles the site", output: "Which colour?", worktree: "/Users/dev/site", checkout: "/Users/dev/site"}
	noGitOutside = outsider{id: "nogit", agent: "codex", pid: 6, status: working, summary: "Sorts the notes", folder: "/Users/dev/notes"}
)

// outsideRouter is newRouter over a store with sessions, with the config read
// by the Projects view too.
func outsideRouter(t *testing.T, rebind func(*Action), sessions ...outsider) (*router, *store.Store) {
	t.Helper()
	t.Setenv("HOME", "/Users/dev")
	st := newStore(t)
	seedBacklog(t, st, tNow.Add(-time.Minute))
	seedOutside(t, st, sessions...)
	r := newRouter(t, st, rebind)
	r.projects.Receive(r.m, configRead{cfg: apiConfig()})
	return r, st
}

// on selects the row called key in the view shown.
func (r *router) on(key string) {
	r.t.Helper()
	if r.m.Current().ID() == Project {
		if !pick(r.project, key) {
			r.t.Fatalf("no row %s", key)
		}
		return
	}
	l := r.m.FocusedPane().Page().List
	i := slices.IndexFunc(l.Rows(), func(row Row) bool { return row.Key() == key })
	if i < 0 {
		r.t.Fatalf("no row %s", key)
	}
	l.Select(i)
}

func (r *router) selectedKey() string {
	l := r.m.FocusedPane().Page().List
	if l == nil { // a ticket's page
		return ""
	}
	row, ok := l.Selected()
	if !ok {
		return ""
	}
	return row.Key()
}

// jump presses b and lets what it opens load.
func (r *router) jump() {
	r.t.Helper()
	r.run("b")
	r.load()
}

const (
	askKey    = "session:outside:claude:ask"
	permKey   = "session:outside:codex:perm"
	workKey   = "session:outside:claude:work"
	linkedKey = "session:outside:claude:linked"
	otherKey  = "session:outside:claude:other"
	noGitKey  = "session:outside:codex:nogit"
)

// TestOutsideGolden snapshots a project with outside sessions, one linked and
// one in the checkout, with the panel closed and open on a question, a
// permission and a Working session; the Other sessions, and their panel; and
// the list of tickets.
func TestOutsideGolden(t *testing.T) {
	all := []outsider{askOutside, permOutside, workOutside, linkedOutside, otherOutside, noGitOutside}
	for _, tc := range []struct {
		name string
		set  func(r *router)
	}{
		{"project", func(r *router) { r.on(askKey) }},
		{"question", func(r *router) { r.on(askKey); r.press("enter") }},
		{"permission", func(r *router) { r.on(permKey); r.press("enter") }},
		{"working", func(r *router) { r.on(workKey); r.press("enter") }},
		{"linked", func(r *router) { r.on(linkedKey); r.press("enter") }},
		{"link-list", func(r *router) { r.on(linkedKey); r.press("L") }},
		{"other", func(r *router) { r.m.GoTo(Projects); r.load(); r.on(otherKey) }},
		{"other-peek", func(r *router) { r.m.GoTo(Projects); r.load(); r.on(otherKey); r.press("enter") }},
	} {
		for _, size := range [][2]int{{80, 24}, {200, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				r, _ := outsideRouter(t, nil, all...)
				r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				tc.set(r)
				out := stripped(r.m)
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestOutsideRowsMoveWithoutAKey: a row appears, changes state and goes with no
// key pressed, on both views (FR-013, US8.1).
func TestOutsideRowsMoveWithoutAKey(t *testing.T) {
	for _, view := range []ViewID{Project, Projects} {
		t.Run(string(view), func(t *testing.T) {
			st := newStore(t)
			seedBacklog(t, st, tNow)
			p, v := startRouter(t, st)
			s := workOutside
			if view == Project {
				p.keys("enter")
				p.waitFor(5*time.Second, "api to load", func(*Model) bool { return v.loaded })
			} else {
				s.project = ""
			}
			shows := func(what string, want bool, texts ...string) {
				t.Helper()
				p.waitFor(5*time.Second, what, func(m *Model) bool {
					for _, text := range texts {
						if strings.Contains(stripped(m), text) != want {
							return false
						}
					}
					return true
				})
			}
			if view == Project {
				p.keys("2")
			}
			shows("no session", false, "◐ Working", OtherSessionsText)
			seedOutside(t, st, s)
			shows("the new session", true, "◐ Working", map[ViewID]string{Project: "Working (1)", Projects: "Other sessions: Working 1 · Blocked 0"}[view])
			s.status, s.waiting = blockedOn(rules.Question), core.Waiting{Question: "Which page?"}
			putOutside(t, st, s)
			shows("its question", true, "Blocked: question", "Asks: Which page?")
			if err := st.DeleteOutside(ctx, "claude", s.id); err != nil {
				t.Fatal(err)
			}
			shows("it gone", false, "Which page?", "Needs you", OtherSessionsText)
		})
	}
}

// TestOutsideOrder: linked sessions are among the project's in state order, the
// others on Outside in state order, and the linked ticket isn't on Backlog.
func TestOutsideOrder(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	st := newStore(t)
	seedBacklog(t, st, tNow)
	seedSessions(t, st, everyState[5], everyState[7]) // Ready for review and Stopped
	seedOutside(t, st, workOutside, linkedOutside, permOutside, askOutside)
	r := newRouter(t, st, nil)
	var got []string
	for page, l := range r.project.lists[:archivedPage] {
		got = append(got, tabs[page].title)
		for _, row := range l.Rows() {
			if n, ok := row.(NoteRow); ok {
				got = append(got, n.Label)
				continue
			}
			got = append(got, row.Key())
		}
	}
	want := []string{"Running", "Ready for review (1)", "session:review", "Working (1)", linkedKey, "Stopped (1)", "session:stopped",
		"Outside", "Needs you (2)", permKey, askKey, "Working (1)", workKey, "Backlog", "Backlog (6)", "ticket:acme/api#12", "ticket:acme/web#1", "ticket:acme/api#14",
		"ticket:acme/api#2", "ticket:acme/web#4", "ticket:acme/api#21"}
	if !slices.Equal(got, want) {
		t.Errorf("rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestOutsideRowColumns: a row has the session row's columns, and the mark only
// in the developer's own checkout.
func TestOutsideRowColumns(t *testing.T) {
	r, _ := outsideRouter(t, nil, askOutside, workOutside, linkedOutside)
	text := func(key string) string {
		r.on(key)
		row, _ := r.project.shown().Selected()
		return ansi.Strip(row.Render(200, false))
	}
	for key, want := range map[string][]string{
		askKey:    {"Blocked: question", "! Speeds up the board query", "acme/api", "main", "Claude Code", "outside", "Asks: Shall I drop"},
		workKey:   {"Working", "Writes the docs", "acme/api", "docs", "outside"},
		linkedKey: {"Working", "#3 Show the board's order", "Reads the board", "outside"},
	} {
		got := text(key)
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the row lacks %q:\n%s", key, w, got)
			}
		}
		if strings.Contains(got, checkoutMark) != (key == askKey) {
			t.Errorf("%s: the mark is wrong:\n%s", key, got)
		}
	}
}

// worksOnOutside are the actions of the Project view that do something on an
// outside session's row. Every other one must refuse.
var worksOnOutside = []string{"peek", "link", "down", "up", "top", "bottom", "search", "command-line", "help",
	"next-page", "prev-page", "tab-running", "tab-outside", "tab-backlog", "tab-archived", "next-pane", "zoom", "back", "quit", "jump-next-blocked", "filter", "refresh", "diff",
	"next-ticket", "prev-ticket", "ticket"}

// TestOutsideActions goes over the registry: on an outside row each action of
// the Project view works, or says why not, and none calls a command that steers
// a session or changes its life. An action added later fails here until it does
// one of the two (US8.4).
func TestOutsideActions(t *testing.T) {
	r, _ := outsideRouter(t, nil, askOutside, permOutside, workOutside, linkedOutside)
	v, m := r.project, r.m
	where := "It runs in iTerm2 (ttys00"
	for _, key := range []string{askKey, permKey, workKey, linkedKey} {
		for _, open := range []bool{false, true} {
			for _, a := range m.reg.Actions() {
				if !a.WorksIn(Project) || slices.Contains(worksOnOutside, a.Name) {
					continue
				}
				r.on(key)
				v.peek.open = open
				cmd := a.Run(m)
				said := r.said()
				switch a.Name {
				case "close-group":
					if said == "" {
						t.Errorf("%s says nothing", a.Name)
					}
				case "search-next", "search-prev":
				default:
					if !strings.Contains(said, where) {
						t.Errorf("%s on %s says %q, want where it runs", a.Name, key, said)
					}
				}
				if cmd != nil || m.Mode() != Normal || m.Overlay() != nil || m.Current().ID() != Project || r.selectedKey() != key {
					t.Errorf("%s on %s did something: command %v, mode %v, overlay %v", a.Name, key, cmd != nil, m.Mode(), m.Overlay())
				}
				if slices.Contains(v.Hints(), a.Name) {
					t.Errorf("the hints on %s offer %s", key, a.Name)
				}
				r.settle()
			}
		}
	}
	steer, attach := v.opts.Steer.(*fakeSteer), v.opts.Attach.(*fakeAttach)
	if len(steer.calls) != 0 || steer.checks != 0 || len(attach.calls) != 0 || len(v.busy) != 0 || len(v.resuming) != 0 {
		t.Errorf("steered: %v, %d checks, attached %v", steer.calls, steer.checks, attach.calls)
	}

	r.on(askKey)
	for name, want := range map[string]string{
		"reply":     "It runs in iTerm2 (ttys001), in /src/api: answer it there",
		"attach":    "It runs in iTerm2 (ttys001), in /src/api: go to it there",
		"stop":      "Focus didn't start this session, so it can't stop it. It runs in iTerm2 (ttys001), in /src/api",
		"dispatch":  "Focus didn't start this session, so it can't dispatch its ticket. It runs in iTerm2 (ttys001), in /src/api",
		"mark-done": "Focus didn't start this session, so it can't mark it done. It runs in iTerm2 (ttys001), in /src/api",
	} {
		a, _ := m.reg.Action(name)
		a.Run(m)
		if r.said() != want {
			t.Errorf("%s says %q, want %q", name, r.said(), want)
		}
	}
	if got := v.Hints()[:3]; !slices.Equal(got, []string{"peek", "link", "jump-next-blocked"}) {
		t.Errorf("the hints start with %v", got)
	}
}

// TestOutsidePeek: what the panel says in each state, and where it works.
func TestOutsidePeek(t *testing.T) {
	limit := outsider{id: "limit", project: "api", pid: 7, status: blockedOn(rules.LimitOrLogin), folder: "/src/api",
		waiting: core.Waiting{Limit: rules.UsageLimit.String(), Message: "Resets at 3pm"}, worktree: "/src/api-l", checkout: "/src/api"}
	quiet := outsider{id: "quiet", project: "api", pid: 8, status: working, worktree: "/src/api-q", checkout: "/src/api"}
	// Stopped in its first turn, so it has a summary and no message.
	first := limit
	first.id, first.pid, first.summary = "first", 9, "Tidies the tests"
	r, st := outsideRouter(t, nil, askOutside, permOutside, workOutside, linkedOutside, limit, quiet, first)
	r.project.peek.open = true
	for key, want := range map[string][]string{
		askKey: {"Blocked: question <1m · Claude Code", "It runs in iTerm2 (ttys001), in /src/api: answer it there.", CheckoutText,
			"Asks:", "Shall I drop the old index?", "Summary:", "Speeds up the board query"},
		permKey:                        {"Blocked: permission <1m · Codex", "answer it there.", "Wants to use Bash", "make test", "Its latest message:", "I'll run the tests."},
		workKey:                        {"Working · Claude Code", "It runs in iTerm2 (ttys003), in /src/api-docs.", "Writes the docs", "Now the last page."},
		linkedKey:                      {"#3 Show the board's order", "Reading the board."},
		"session:outside:claude:limit": {"Stopped by a usage limit.", "Resets at 3pm", "answer it there"},
		"session:outside:claude:quiet": {"No message from it yet."},
		"session:outside:claude:first": {"Stopped by a usage limit.", "Resets at 3pm", "Summary:", "Tidies the tests", "No message from it yet."},
	} {
		r.on(key)
		got := ansi.Strip(r.project.peekAbove(200, 40))
		for _, w := range want {
			if !strings.Contains(got, w) {
				t.Errorf("%s: the panel lacks %q:\n%s", key, w, got)
			}
		}
		if key != askKey && strings.Contains(got, "Not isolated") {
			t.Errorf("%s: the panel says it isn't isolated:\n%s", key, got)
		}
		if strings.HasSuffix(strings.TrimSpace(got), "Its latest message:") {
			t.Errorf("%s: the panel heads a message that isn't there:\n%s", key, got)
		}
		if strings.Count(got, "Shall I drop") > 1 {
			t.Errorf("the question shows twice:\n%s", got)
		}
	}

	// A long message shows its end, below where the session runs.
	long := workOutside
	long.output = strings.Repeat("word\n", 100) + "The end."
	putOutside(t, st, long)
	r.load()
	r.on(workKey)
	got := strings.Split(ansi.Strip(r.project.peekAbove(28, 15)), "\n")
	if len(got) != 15 || got[14] != "The end." || !strings.Contains(strings.Join(got, " "), "ttys003") {
		t.Errorf("a long message shows as\n%s", strings.Join(got, "\n"))
	}
	for h := range 20 {
		if n := len(strings.Split(r.project.peekAbove(28, h), "\n")); n > max(h, 1) {
			t.Errorf("in %d lines the panel draws %d", h, n)
		}
	}
}

// TestOutsidePlaceUnread: when git couldn't be read, the panel says so instead
// of either claim.
func TestOutsidePlaceUnread(t *testing.T) {
	r, st := outsideRouter(t, nil, askOutside)
	if _, _, err := st.UpsertOutside(ctx, "claude", "ask", store.OutsideProcess{PID: 1, Started: tNow},
		func(o *store.OutsideSession, _ store.OutsideBefore) error {
			o.PlaceUnread, o.WorktreePath, o.CheckoutPath = true, "", ""
			return nil
		}); err != nil {
		t.Fatal(err)
	}
	r.load()
	r.on(askKey)
	r.press("enter")
	if got := ansi.Strip(r.project.peekAbove(200, 40)); !strings.Contains(got, PlaceUnreadText) || strings.Contains(got, CheckoutText) {
		t.Errorf("the panel:\n%s", got)
	}
}

// TestOutsideTextIsSafe: text from an outside agent can't move the cursor,
// change colours or reorder what is drawn, on any view (acceptance of #202).
func TestOutsideTextIsSafe(t *testing.T) {
	const evil = "a\x1b[2J\x1b]52;c;eA==\x07\x1b[31mred\u202e\rb\x9b1m"
	for _, project := range []string{"api", ""} {
		for _, status := range []rules.Status{working, blockedOn(rules.Question), blockedOn(rules.Permission), blockedOn(rules.LimitOrLogin)} {
			s := outsider{id: "evil", project: project, pid: 1, status: status, summary: evil, output: evil + "\n" + evil, branch: evil,
				folder: "/src/" + evil, worktree: "/src/x" + evil, checkout: "/src/x" + evil,
				waiting: core.Waiting{Question: evil, Tool: evil, ToolInput: json.RawMessage(`{"command":"a\u001b[2Jb"}`), Limit: evil, Message: evil}}
			r, _ := outsideRouter(t, nil, s)
			if project == "" {
				r.m.GoTo(Projects)
				r.load()
			}
			r.on("session:outside:claude:evil")
			r.press("enter")
			if project != "" {
				r.press("r")
			} else {
				r.press("L")
			}
			for _, part := range []string{r.m.Render(), r.said()} {
				for _, bad := range []string{"\x1b[2J", "\x1b]52", "\x07", "\x1b[31m", "\u202e", "\r", "\x9b"} {
					if strings.Contains(part, bad) {
						t.Errorf("project %q, %s: %q reaches the screen", project, status, bad)
					}
				}
			}
		}
	}
}

// backlogKeys are the tickets the backlog shows, with its heading.
func backlogKeys(v *ProjectView) []string {
	var out []string
	for _, r := range v.lists[backlogPage].Rows() {
		out = append(out, r.Text()[:min(len(r.Text()), 12)])
	}
	return out
}

// TestLink walks US8.3: link, change the link and unlink. The ticket leaves the
// backlog and its count, and comes back at its place. The session moves between
// Outside and Running, where its row is selected, and the developer stays: on a
// tab left empty the panel closes.
func TestLink(t *testing.T) {
	r, st := outsideRouter(t, nil, workOutside)
	v := r.project
	before := backlogKeys(v)
	count := func() int {
		totals, err := core.Counts(ctx, st)
		if err != nil {
			t.Fatal(err)
		}
		return totals.Project("api").Backlog
	}
	total := count()
	r.on(workKey)
	r.press("enter", "L")
	if v.linker == nil {
		t.Fatalf("L opened no list: %q", r.said())
	}
	if first := v.linker.list.Rows()[0]; first.Text() == "No ticket" {
		t.Error("a session with no ticket offers No ticket")
	}
	choose := func(says string, moves bool) {
		t.Helper()
		r.run("enter")
		if r.said() != says || r.m.Overlay() != nil || v.linker != nil {
			t.Errorf("message %q, overlay %v; want %q", r.said(), r.m.Overlay(), says)
		}
		r.load()
		if moves {
			if r.selectedKey() != "" || v.PeekOpen() {
				t.Errorf("after it %s is selected on the tab it left, the panel open: %v", r.selectedKey(), v.PeekOpen())
			}
			r.on(workKey)
			r.press("enter")
		}
		if r.selectedKey() != workKey || !v.PeekOpen() {
			t.Errorf("after it %s is selected, the panel open: %v", r.selectedKey(), v.PeekOpen())
		}
	}
	r.press("j") // from #3 to #12
	choose("Linked the Claude Code session to #12: it moved to Running", true)
	if got := backlogKeys(v); len(got) != len(before)-1 || strings.Contains(strings.Join(got, "|"), "#12") || count() != total-1 {
		t.Errorf("the backlog is %q, and counts %d", got, count())
	}
	if s := stripped(r.m); !v.onTab(runningPage) || !strings.Contains(s, "#12 Add the dispatch picker") {
		t.Errorf("the session isn't under its ticket:\n%s", s)
	}

	// The list now starts on the ticket it has; choosing that changes nothing.
	r.press("L")
	if row, _ := v.linker.list.Selected(); row.Key() != "ticket:acme/api#12" || v.linker.list.Rows()[0].Text() != "No ticket" {
		t.Errorf("the list starts on %s, with %q first", row.Key(), v.linker.list.Rows()[0].Text())
	}
	r.press("enter")
	if r.said() != "It is linked to #12 already" {
		t.Errorf("choosing the same ticket says %q", r.said())
	}
	r.press("L", "k")
	choose("Linked the Claude Code session to #3", false)
	if s := strings.Join(backlogKeys(v), "|"); !strings.Contains(s, "#12") || strings.Contains(s, "#3 ") {
		t.Errorf("after the change the backlog is %q", s)
	}
	r.press("L", "g", "g")
	choose("Unlinked the Claude Code session from #3: it moved to Outside", true)
	if !v.onTab(outsidePage) {
		t.Error("the unlinked session isn't on Outside")
	}
	if got := backlogKeys(v); !slices.Equal(got, before) || count() != total {
		t.Errorf("after unlinking the backlog is %q, count %d; want %q, %d", got, count(), before, total)
	}
}

// TestLinkListKeys: Esc and Ctrl-C change nothing, a search with no match says
// so, and the keys of the view do nothing in the list.
func TestLinkListKeys(t *testing.T) {
	for _, key := range []string{"esc", "ctrl+c"} {
		r, st := outsideRouter(t, nil, workOutside)
		r.on(workKey)
		r.press("L", "j", key)
		if r.m.Overlay() != nil || r.project.linker != nil || r.said() != "Nothing changed" {
			t.Errorf("%s left overlay %v, message %q", key, r.m.Overlay(), r.said())
		}
		if o, err := st.GetOutside(ctx, "claude", "work"); err != nil || o.TicketNumber != 0 {
			t.Errorf("%s linked it to #%d, %v", key, o.TicketNumber, err)
		}
	}
	r, _ := outsideRouter(t, nil, workOutside)
	r.on(workKey)
	r.press("L", "/", "z", "z", "enter")
	if r.said() != "No match for “zz”" || r.project.linker == nil {
		t.Errorf("a search with no match says %q, list %v", r.said(), r.project.linker)
	}
	r.press("/", "d", "a", "r", "k", "enter")
	if row, _ := r.project.linker.list.Selected(); row.Key() != "ticket:acme/web#4" {
		t.Errorf("the search went to %s", row.Key())
	}
	at := r.project.linker.list.Index()
	r.press("d", "s", "X", "b", "tab", ":", "L")
	if r.project.linker == nil || r.project.linker.list.Index() != at || r.m.Mode() != Normal {
		t.Error("a key of the view reached it from the list")
	}
	// Help opens over the list, and closes back on it.
	r.press("?")
	if h := r.openedHelp(); h == nil || h.title != "Link list" {
		t.Fatalf("help over the list is %+v", h)
	}
	r.press("q")
	if r.m.Overlay() != Overlay(r.project.linker) {
		t.Errorf("after help the overlay is %v", r.m.Overlay())
	}
}

// TestLinkRefusals: L on what can't be linked, and in a project with no open
// tickets, says why and opens nothing.
func TestLinkRefusals(t *testing.T) {
	r, st := outsideRouter(t, nil, workOutside, linkedOutside, otherOutside, noGitOutside)
	says := func(want string) {
		t.Helper()
		r.press("L")
		if r.said() != want || r.m.Overlay() != nil {
			t.Errorf("L says %q, overlay %v; want %q", r.said(), r.m.Overlay(), want)
		}
	}
	r.on("ticket:acme/api#2")
	says(LinkOnlyOutsideText + ", on the Outside tab: 2 goes there")
	r.m.GoTo(Projects)
	r.load()
	r.on("api")
	says(LinkOnlyOutsideText)
	r.on(otherKey)
	says("Its repo must be in a project first: e adds it to the config")
	r.on(noGitKey)
	says("Only a session in a project's repo can be linked, and its folder isn't in a git repo")

	r.m.GoTo(Project)
	if err := st.ReplaceTickets(ctx, "api", nil, tNow); err != nil {
		t.Fatal(err)
	}
	r.load()
	r.on(workKey)
	says("There is no open ticket in api to link it to")
	// A linked one can still be unlinked, though its ticket is off the list.
	r.on(linkedKey)
	r.press("L")
	if l := r.project.linker; l == nil || len(l.list.Rows()) != 2 {
		t.Fatalf("the list of a linked session is %+v, message %q", l, r.said())
	}
	r.run("enter")
	if o, err := st.GetOutside(ctx, "claude", "linked"); err != nil || o.TicketNumber != 0 {
		t.Errorf("still linked to #%d, %v", o.TicketNumber, err)
	}
	r.project.data.tickets = store.TicketSet{}
	r.on(workKey)
	says("Focus is still reading the project's tickets; try again in a moment")
	r.project.data.tickets.Error = "gh: HTTP 502"
	says("Focus couldn't read the project's tickets: gh: HTTP 502. R tries again.")
}

// TestOutsideEndsWhileTheListIsOpen: the list closes, with the search being
// typed in it and help over it, and the message says that the session ended.
func TestOutsideEndsWhileTheListIsOpen(t *testing.T) {
	for _, keys := range [][]string{nil, {"/", "b"}, {"?"}} {
		r, st := outsideRouter(t, nil, workOutside)
		r.on(workKey)
		r.press(append([]string{"L"}, keys...)...)
		if err := st.DeleteOutside(ctx, "claude", "work"); err != nil {
			t.Fatal(err)
		}
		r.load()
		if r.m.Overlay() != nil || r.project.linker != nil || r.m.Mode() != Normal {
			t.Errorf("%v: overlay %v, mode %v", keys, r.m.Overlay(), r.m.Mode())
		}
		if want := "The Claude Code session ended: it ran in iTerm2 (ttys003), in /src/api-docs"; r.said() != want {
			t.Errorf("%v: message %q, want %q", keys, r.said(), want)
		}
	}
	// It ends between the last read and Enter: the link says so.
	r, st := outsideRouter(t, nil, workOutside)
	r.on(workKey)
	r.press("L")
	if err := st.DeleteOutside(ctx, "claude", "work"); err != nil {
		t.Fatal(err)
	}
	r.run("enter")
	if r.said() != "Nothing linked: the session has ended" {
		t.Errorf("message %q", r.said())
	}
	// The ticket goes in between instead.
	r, st = outsideRouter(t, nil, workOutside)
	r.on(workKey)
	r.press("L")
	if err := st.ReplaceTickets(ctx, "api", nil, tNow); err != nil {
		t.Fatal(err)
	}
	r.run("enter")
	if !strings.HasSuffix(r.said(), "#3 is no longer among the project's tickets") {
		t.Errorf("message %q", r.said())
	}
}

// TestOutsideEnds: one that ends while selected closes the panel, moves the
// selection as for a removed session, and says so; one that goes elsewhere says
// where, and one that starts over with /clear keeps the panel.
func TestOutsideEnds(t *testing.T) {
	const ended = "The Claude Code session ended: it ran in iTerm2 (ttys003), in /src/api-docs"
	for _, open := range []bool{false, true} {
		r, st := outsideRouter(t, nil, askOutside, workOutside)
		r.on(workKey)
		r.project.peek.open = open
		if err := st.DeleteOutside(ctx, "claude", "work"); err != nil {
			t.Fatal(err)
		}
		r.load()
		if r.selectedKey() != askKey || r.project.PeekOpen() || r.said() != ended {
			t.Errorf("open %v: %s is selected, the panel open: %v, message %q", open, r.selectedKey(), r.project.PeekOpen(), r.said())
		}
	}

	// Another one ending says nothing.
	r, st := outsideRouter(t, nil, askOutside, workOutside)
	r.on(askKey)
	r.press("enter")
	if err := st.DeleteOutside(ctx, "claude", "work"); err != nil {
		t.Fatal(err)
	}
	r.load()
	if r.selectedKey() != askKey || !r.project.PeekOpen() || r.said() != "" {
		t.Errorf("another's end: %s is selected, message %q", r.selectedKey(), r.said())
	}

	// /clear puts a new session ID on the same process.
	next := askOutside
	next.id = "next"
	putOutside(t, st, next)
	r.load()
	if r.selectedKey() != "session:outside:claude:next" || !r.project.PeekOpen() || r.said() != "" {
		t.Errorf("after /clear %s is selected, message %q", r.selectedKey(), r.said())
	}

	// The agent goes to a folder in no project.
	next.project, next.worktree, next.checkout = "", "/Users/dev/site", "/Users/dev/site"
	putOutside(t, st, next)
	r.load()
	if want := "The Claude Code session left this project: it now runs in iTerm2 (ttys001), in ~/site"; r.said() != want || r.project.PeekOpen() {
		t.Errorf("message %q, want %q", r.said(), want)
	}

	// The same on the Projects view.
	r, st = outsideRouter(t, nil, otherOutside, noGitOutside)
	r.m.GoTo(Projects)
	r.load()
	r.on(noGitKey)
	r.press("enter")
	if err := st.DeleteOutside(ctx, "codex", "nogit"); err != nil {
		t.Fatal(err)
	}
	r.load()
	if want := "The Codex session ended: it ran in iTerm2 (ttys006), in ~/notes"; r.said() != want || r.selectedKey() != otherKey || r.projects.peekOpen {
		t.Errorf("message %q on %s, the panel open: %v", r.said(), r.selectedKey(), r.projects.peekOpen)
	}
}

// TestOtherSessionGetsAProject: a config that takes in the selected session's
// repo closes the panel and says where the session went, before the store is
// read again. One that doesn't leaves the panel open. In another view, the
// message waits for the Projects view.
func TestOtherSessionGetsAProject(t *testing.T) {
	const moved = "The Claude Code session is now in project site"
	withSite := func() *config.Config {
		cfg := apiConfig()
		cfg.Projects = append(cfg.Projects, config.Project{Name: "site", Agent: "claude", Repos: []config.Repo{
			{Path: "/Users/dev/site", Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "site"}},
		}})
		return cfg
	}
	peeking := func(key string) *router {
		r, _ := outsideRouter(t, nil, otherOutside, noGitOutside)
		r.m.GoTo(Projects)
		r.load()
		r.on(key)
		r.press("enter")
		return r
	}

	r := peeking(otherKey)
	r.m.Update(configRead{cfg: withSite()})
	if r.said() != moved || r.projects.peekOpen || r.selectedKey() == otherKey {
		t.Errorf("message %q, the panel open: %v, on %s", r.said(), r.projects.peekOpen, r.selectedKey())
	}

	for _, tc := range []struct {
		name, key string
		cfg       *config.Config
	}{
		{"the same config", otherKey, apiConfig()},
		{"another session's repo", noGitKey, withSite()},
	} {
		r := peeking(tc.key)
		r.m.Update(configRead{cfg: tc.cfg})
		if r.said() != "" || r.projects.peekHidden() || r.selectedKey() != tc.key {
			t.Errorf("%s: message %q, the panel closed: %v, on %s", tc.name, r.said(), r.projects.peekHidden(), r.selectedKey())
		}
	}

	r = peeking(otherKey)
	r.m.GoTo(Project)
	r.load()
	r.m.Update(configRead{cfg: withSite()})
	if r.said() != "" {
		t.Errorf("the Project view says %q", r.said())
	}
	r.m.GoTo(Projects)
	r.load()
	if r.said() != moved || r.projects.peekOpen {
		t.Errorf("back on the Projects view: message %q, the panel open: %v", r.said(), r.projects.peekOpen)
	}
}

// TestOutsideEndShowsInTheStatusLine: the status line cuts a long message
// short, and still says that the session ended, however deep its folder is.
func TestOutsideEndShowsInTheStatusLine(t *testing.T) {
	deep := workOutside
	deep.worktree = "/src/" + strings.Repeat("a-long-folder/", 12) + "api"
	deep.checkout = deep.worktree
	for _, width := range []int{80, 200} {
		r, st := outsideRouter(t, nil, askOutside, deep)
		r.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		r.on(workKey)
		if err := st.DeleteOutside(ctx, "claude", "work"); err != nil {
			t.Fatal(err)
		}
		r.load()
		line := ansi.Strip(r.m.renderStatus())
		if !strings.Contains(line, "The Claude Code session ended") || !strings.Contains(line, "…") {
			t.Errorf("%d columns: the status line is %q", width, line)
		}
	}
}

// TestOtherSessions: they show below the projects with their counts and
// folders, Enter peeks at one there, and the panel's pane shows only then.
func TestOtherSessions(t *testing.T) {
	r, _ := outsideRouter(t, nil, askOutside, otherOutside, noGitOutside)
	r.m.GoTo(Projects)
	r.load()
	var got []string
	for _, row := range r.projects.list.Rows() {
		got = append(got, row.Key())
	}
	if want := []string{"api", "heading:other", otherKey, noGitKey}; !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
	s := stripped(r.m)
	for _, want := range []string{"Other sessions: Working 1 · Blocked 1", "! ~/site", "~/notes", "Asks: Which colour?"} {
		if !strings.Contains(s, want) {
			t.Errorf("the view lacks %q:\n%s", want, s)
		}
	}
	peeks := func(want bool) {
		t.Helper()
		if got := strings.Contains(stripped(r.m), "It runs in iTerm2"); got != want {
			t.Errorf("the panel shows: %v, want %v:\n%s", got, want, stripped(r.m))
		}
	}
	r.press("enter") // on the project, which opens
	if r.m.Current().ID() != Project {
		t.Fatal("Enter on a project didn't open it")
	}
	r.m.GoTo(Projects)
	r.on(otherKey)
	peeks(false)
	r.press("ctrl+w")
	if r.said() != "This view has one pane" {
		t.Errorf("Ctrl-W with the panel closed says %q", r.said())
	}
	r.press("enter")
	peeks(true)
	if r.m.Current().ID() != Projects {
		t.Error("Enter left the Projects view")
	}
	r.press("ctrl+w", "z")
	peeks(true)
	r.press("z", "ctrl+w", "j")
	peeks(true) // it follows the cursor
	r.press("g", "g")
	peeks(false) // on a project there is nothing to peek at
	r.on(otherKey)
	r.press("ctrl+w", "enter") // Enter in the panel's pane closes it
	peeks(false)
	r.press("j")
	if r.selectedKey() != noGitKey {
		t.Errorf("with the panel closed j went to %s: the list lost the focus", r.selectedKey())
	}
}

// TestOtherPanelStartsAfresh: however the panel was left, Enter opens it beside
// the list, which has the focus, and closing it leaves no zoom behind.
func TestOtherPanelStartsAfresh(t *testing.T) {
	for _, left := range [][]string{{"ctrl+w"}, {"z"}, {"ctrl+w", "z"}} {
		r, _ := outsideRouter(t, nil, otherOutside, noGitOutside)
		r.m.GoTo(Projects)
		r.load()
		r.on(otherKey)
		r.press("enter")
		r.press(left...)
		r.press("enter")
		if !r.projects.peekHidden() || r.m.Zoomed() {
			t.Errorf("%v: after Enter the panel is closed: %v, the view zoomed: %v", left, r.projects.peekHidden(), r.m.Zoomed())
		}
		r.press("enter")
		if s := stripped(r.m); !strings.Contains(s, "It runs in iTerm2") || !strings.Contains(s, OtherSessionsText) {
			t.Errorf("%v: Enter again doesn't show the panel beside the list:\n%s", left, s)
		}
		r.press("j")
		if r.selectedKey() != noGitKey {
			t.Errorf("%v: with the panel open again j went to %q: the list lost the focus", left, r.selectedKey())
		}
	}
}

// TestOtherHints: the keys for panes show only while the panel is open, since
// they are refused without it.
func TestOtherHints(t *testing.T) {
	r, _ := outsideRouter(t, nil, otherOutside)
	r.m.GoTo(Projects)
	r.load()
	r.on(otherKey)
	for _, open := range []bool{false, true, false} {
		for _, name := range []string{"next-pane", "zoom"} {
			if got := slices.Contains(r.projects.Hints(), name); got != open {
				t.Errorf("the panel open: %v, the hints have %s: %v", open, name, got)
			}
		}
		r.press("enter")
	}
}

// TestFirstRunWithOtherSessions: a session outside any project doesn't take the
// place of the example of how to add one, nor of the key for it (US12.3). A
// project taken out of the config still shortens the text.
func TestFirstRunWithOtherSessions(t *testing.T) {
	r, st := outsideRouter(t, nil, otherOutside)
	r.projects.Receive(r.m, configRead{cfg: &config.Config{}})
	r.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	r.m.GoTo(Projects)
	r.load()
	s := stripped(r.m)
	for _, want := range []string{"No projects yet.", "[[project]]", `name    = "my-app"`, "Other sessions: Working 0 · Blocked 1", "~/site"} {
		if !strings.Contains(s, want) {
			t.Errorf("the first run lacks %q:\n%s", want, s)
		}
	}
	if got := ansi.Strip(r.m.hintLine()); !strings.HasPrefix(got, "e edit config  Enter peek") {
		t.Errorf("the hints are %q", got)
	}

	seedSessions(t, st, everyState[0])
	r.load()
	if s := stripped(r.m); strings.Contains(s, "[[project]]") || !strings.Contains(s, NotInConfigText) {
		t.Errorf("with a project taken out of the config:\n%s", s)
	}
}

// TestJumpToOutside: b takes the outside sessions after every session Focus can
// answer for, longest waiting first, with the panel open, and wraps around.
// With only an outside one Blocked it opens that (Phase 4 plan decision 12).
func TestJumpToOutside(t *testing.T) {
	r, st := outsideRouter(t, nil, otherOutside, askOutside, workOutside)
	seedSessions(t, st, everyState[0], everyState[4]) // failed is the longest waiting
	r.load()
	r.on(workKey)
	for i, want := range []string{"session:failed", "session:perm", otherKey, askKey, "session:failed"} {
		r.jump()
		view, open := Project, r.project.PeekOpen()
		if want == otherKey {
			view, open = Projects, !r.projects.peekHidden()
		}
		if r.selectedKey() != want || r.m.Current().ID() != view || !open {
			t.Fatalf("b %d landed on %s in %s, the panel open: %v; want %s", i+1, r.selectedKey(), r.m.Current().ID(), open, want)
		}
	}

	for _, only := range []outsider{askOutside, otherOutside} {
		r, _ := outsideRouter(t, nil, only, workOutside)
		r.m.GoTo(Projects)
		r.load()
		for range 2 {
			r.jump()
			if want := "session:outside:claude:" + only.id; r.selectedKey() != want || !strings.Contains(stripped(r.m), "It runs in iTerm2") {
				t.Errorf("b landed on %s, want %s with its panel", r.selectedKey(), want)
			}
		}
	}

	// One that Focus hasn't assigned yet goes to its project all the same.
	early := askOutside
	early.project = ""
	r, st = outsideRouter(t, nil, early)
	r.jump()
	if r.m.Current().ID() != Project || r.project.Project() != "api" {
		t.Errorf("b went to %s", r.m.Current().ID())
	}
	putOutside(t, st, askOutside)
	r.load()
	if r.selectedKey() != askKey {
		t.Errorf("once assigned, %s is selected", r.selectedKey())
	}
}

// TestNoSessionsWithOutside: Running and Outside each say when they are empty,
// and what to do next (FR-045). A linked outside session is on Running.
func TestNoSessionsWithOutside(t *testing.T) {
	for _, tc := range []struct {
		sessions []outsider
		running  bool // whether Running is empty
		outside  bool
	}{{nil, true, true}, {[]outsider{workOutside}, true, false}, {[]outsider{linkedOutside}, false, true}, {[]outsider{otherOutside}, true, true}} {
		r, _ := outsideRouter(t, nil, tc.sessions...)
		r.press("1")
		if got := strings.Contains(stripped(r.m), "No sessions yet. 3 goes to the backlog: pick a ticket there and press d to dispatch."); got != tc.running {
			t.Errorf("with %d outside sessions Running says there are none: %v, want %v", len(tc.sessions), got, tc.running)
		}
		r.press("2")
		if got := strings.Contains(stripped(r.m), "No outside sessions."); got != tc.outside {
			t.Errorf("with %d outside sessions Outside says there are none: %v, want %v", len(tc.sessions), got, tc.outside)
		}
	}
}

// TestOutsideTextsFollowTheKeys moves every action to another key, and fails
// on a text about an outside session that still names a default one (US11.5).
func TestOutsideTextsFollowTheKeys(t *testing.T) {
	rebind, keys := moved()
	r, _ := outsideRouter(t, rebind, askOutside, permOutside, workOutside, linkedOutside, otherOutside)
	s := newSweep(t, keys)
	for _, key := range []string{askKey, permKey, workKey, linkedKey} {
		r.on(key)
		s.check("the hints", r.m.hintLine(), "peek", "link", "jump-next-blocked")
		r.project.peek.open = true
		s.check("the panel", r.project.peekAbove(200, 40))
		for _, a := range r.m.reg.Actions() {
			if text := outsideRefusal(a.Name, askOutside.stored()); text != "" {
				s.check("the refusal of "+a.Name, text)
			}
		}
	}
	r.press(keys["link"])
	s.check("the list of tickets", r.project.linker.Render(78, 30)+"\n"+r.m.renderLine(), "link-choose", "link-cancel", "down", "up", "search")
	r.press(keys["link-cancel"])
	if r.project.linker != nil {
		t.Error("the moved cancel key didn't close the list")
	}
	r.m.GoTo(Projects)
	r.load()
	r.on(otherKey)
	s.check("the hints on Other sessions", r.m.hintLine(), "open-project")
	r.press(keys["link"])
	s.check("linking one of the Other sessions", r.said(), "edit-config")
}

// stored is s as an OutsideSession, for texts alone.
func (s outsider) stored() store.OutsideSession {
	return store.OutsideSession{Agent: orDefault(s.agent, "claude"), AgentSessionID: s.id, Terminal: "iTerm.app", Folder: s.folder}
}

// TestOutsideRepo: the repo is named as the config has it, by the checkout's
// folder when the config doesn't have it, and not at all outside git.
func TestOutsideRepo(t *testing.T) {
	dir := t.TempDir()
	projects := []config.Project{{Name: "x", Repos: []config.Repo{{Path: filepath.Join(dir, "a"), GitHub: config.GitHubRepo{Owner: "o", Name: "a"}},
		{Path: filepath.Join(dir, "b")}}}}
	for checkout, want := range map[string]string{filepath.Join(dir, "a"): "o/a", filepath.Join(dir, "b"): "b", "": ""} {
		if got := outsideRepo(projects, store.OutsideSession{Project: "x", CheckoutPath: checkout, WorktreePath: checkout}); got != want {
			t.Errorf("%s is %q, want %q", checkout, got, want)
		}
	}
}

// TestProjectPanelEsc: with the panel open, one Esc closes only the panel, on
// every tab with sessions: the view, the tab and the row stay. A ticket group's row
// is TestTicketGroupEsc's.
func TestProjectPanelEsc(t *testing.T) {
	r, st := outsideRouter(t, nil, askOutside, linkedOutside)
	sessions := peekStates()
	for i, s := range sessions {
		sessions[i].archived = s.id == "done"
	}
	seedSessions(t, st, sessions...)
	r.load()
	for _, tc := range []struct {
		row  string
		page int
	}{
		{"session:ask", runningPage}, {linkedKey, runningPage}, {askKey, outsidePage}, {"session:done", archivedPage},
	} {
		r.on(tc.row)
		r.press("enter")
		if !r.project.PeekOpen() {
			t.Fatalf("%s: Enter didn't open the panel", tc.row)
		}
		r.press("ctrl+w", "z", "esc")
		if r.project.PeekOpen() || r.m.Current().ID() != Project || r.project.panes[0].PageIndex() != tc.page || r.selectedKey() != tc.row || r.m.Zoomed() {
			t.Errorf("%s: after Esc the panel is open: %v, view %s, page %d, on %s, zoomed %v", tc.row,
				r.project.PeekOpen(), r.m.Current().ID(), r.project.panes[0].PageIndex(), r.selectedKey(), r.m.Zoomed())
		}
	}
}

// TestOutsideEndUnzooms: an outside session that ends while its panel is zoomed
// closes the panel, and the list has the focus, unzoomed.
func TestOutsideEndUnzooms(t *testing.T) {
	r, st := outsideRouter(t, nil, askOutside, workOutside)
	r.on(askKey)
	r.press("enter", "ctrl+w", "z")
	if !r.m.Zoomed() || r.m.focus[Project] != 1 {
		t.Fatal("the panel isn't zoomed")
	}
	if err := st.DeleteOutside(ctx, "claude", "ask"); err != nil {
		t.Fatal(err)
	}
	r.load()
	if r.project.PeekOpen() || r.m.Zoomed() || r.m.focus[Project] != 0 {
		t.Errorf("the panel is open: %v, zoomed %v, pane %d focused", r.project.PeekOpen(), r.m.Zoomed(), r.m.focus[Project])
	}
}
