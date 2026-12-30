package tui

import (
	"encoding/json"
	"fmt"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// seeded is a session to store for the Project view's tests.
type seeded struct {
	id      string
	ticket  int
	title   string
	status  rules.Status
	since   time.Duration // before tNow
	waiting *core.Waiting
	output  string
	summary string
	pr      *store.PullRequest
	// closed stores the ticket as the tracker closed it.
	closed bool
	// target is the session's tmux target, whose pane the peek panel reads.
	target string
	// ticketRepo is the ticket's "owner/name" when it is not the
	// session's repo, acme/api.
	ticketRepo string
	// agent and model are the session's; Claude Code on opus when empty.
	agent, model string
	// group is the session's ticket group, and repo and branch are its own
	// in place of acme/api and pr-#<ticket>.
	group, repo, branch string
	// cleaned leaves the session without a worktree, and archived puts it on
	// the Archived tab.
	cleaned, archived bool
}

// seedSessions stores sessions of project api, in repo acme/api, each
// created an hour before it entered its state.
func seedSessions(t *testing.T, st *store.Store, sessions ...seeded) {
	t.Helper()
	for _, s := range sessions {
		ss := store.Session{
			ID: s.id, Project: "api", Repo: "acme/api", TicketNumber: s.ticket, TicketTitle: s.title,
			Agent: "claude", Model: "opus", Branch: fmt.Sprintf("pr-#%d", s.ticket), Origin: store.OriginFocus,
			State: core.StateName(s.status.State), Reason: core.ReasonName(s.status.Reason),
			StateSince: tNow.Add(-s.since), Created: tNow.Add(-s.since - time.Hour),
			LastOutput: s.output, Summary: s.summary, TmuxTarget: s.target, TicketRepo: s.ticketRepo,
		}
		ss.GroupID, ss.Archived = s.group, s.archived
		if !s.cleaned {
			ss.WorktreePath = "/worktrees/" + s.id
		}
		if s.repo != "" {
			ss.Repo = s.repo
		}
		if s.branch != "" {
			ss.Branch = s.branch
		}
		if s.agent != "" {
			ss.Agent, ss.Model = s.agent, s.model
		}
		if s.waiting != nil {
			b, err := json.Marshal(s.waiting)
			if err != nil {
				t.Fatal(err)
			}
			ss.Waiting = b
		}
		if _, err := st.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
		if s.pr != nil {
			pr := *s.pr
			pr.Repo, pr.Branch = ss.Repo, ss.Branch
			if err := st.UpsertPR(ctx, pr); err != nil {
				t.Fatal(err)
			}
		}
	}
}

// checks is a pull request's checks as the store keeps them.
func checks(results ...string) json.RawMessage {
	var cs []codehost.Check
	for i, r := range results {
		cs = append(cs, codehost.Check{Name: fmt.Sprint("check ", i), State: "COMPLETED", Conclusion: r})
	}
	b, _ := json.Marshal(cs)
	return b
}

// everyState is one session in each state, and in each Blocked reason,
// each with what its row shows.
var everyState = []seeded{
	{id: "perm", ticket: 12, title: "Add the dispatch picker", status: rules.Status{State: rules.Blocked, Reason: rules.Permission},
		since: 4 * time.Minute, summary: "Runs the tests before the picker change",
		waiting: &core.Waiting{RequestID: "r1", Tool: "Bash", ToolInput: json.RawMessage(`{"command":"npm test -- --watch=false"}`), Held: true}},
	{id: "ask", ticket: 14, title: "Rename the config key", status: rules.Status{State: rules.Blocked, Reason: rules.Question},
		since: 12 * time.Minute, summary: "Should I keep the old key as an alias?",
		waiting: &core.Waiting{Question: "Should I keep the old key as an alias?"}},
	{id: "limit", ticket: 15, title: "Cache the board query", status: rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin},
		since: time.Minute, waiting: &core.Waiting{Limit: "usage limit", Message: "Limit resets at 3pm"}},
	{id: "unclear", ticket: 16, title: "Retry gh on a 502", status: rules.Status{State: rules.Blocked, Reason: rules.Unclear},
		since: 30 * time.Minute, waiting: &core.Waiting{Hint: core.HintNoHooks}},
	{id: "failed", ticket: 17, title: "Parse the new hook payload", status: rules.Status{State: rules.Failed},
		since: 2 * time.Hour, waiting: &core.Waiting{Exit: "exit status 3"}, output: "running tests\npanic: nil map\n\n"},
	{id: "review", ticket: 18, title: "Show the PR's checks", status: rules.Status{State: rules.ReadyForReview},
		since: 20 * time.Minute, summary: "Opened PR #31 with the checks column",
		pr: &store.PullRequest{Number: 31, State: "OPEN", Checks: checks("SUCCESS", "SKIPPED")}},
	{id: "working", ticket: 19, title: "Drop the old migration", status: rules.Status{State: rules.Working},
		since: 3 * time.Minute, summary: "Editing internal/store/schema.go", closed: true,
		pr: &store.PullRequest{Number: 32, State: "OPEN", Draft: true, Checks: checks("SUCCESS", "")}},
	{id: "stopped", ticket: 20, title: "Try the other parser", status: rules.Status{State: rules.Stopped},
		since: 5 * time.Hour, pr: &store.PullRequest{Number: 29, State: "CLOSED", Checks: checks("FAILURE")}},
	{id: "done", ticket: 21, title: "Bump Go", status: rules.Status{State: rules.Done},
		since: 26 * time.Hour, pr: &store.PullRequest{Number: 27, State: "MERGED", Merged: true, Checks: checks("SUCCESS")}},
}

// codexSession is a Codex session that asks a question.
var codexSession = seeded{id: "cx", ticket: 33, title: "Port the parser", agent: "codex", model: "gpt-5.5",
	status: rules.Status{State: rules.Blocked, Reason: rules.Question}, since: 6 * time.Minute,
	waiting: &core.Waiting{Question: "Keep the old parser?"}}

// backlogTickets are api's open tickets: 12, 14 and 21 have sessions, so
// only 1 to 4 are its backlog.
func backlogTickets() []store.Ticket {
	return []store.Ticket{
		{Repo: "acme/api", Number: 3, Title: "Show the board's order", Labels: []string{"feature"}, Assignees: []string{"dev1"}},
		{Repo: "acme/api", Number: 12, Title: "Add the dispatch picker"},
		{Repo: "acme/web", Number: 1, Title: "Fix the login redirect", Labels: []string{"bug"}, Assignees: []string{"dev2"}},
		{Repo: "acme/api", Number: 14, Title: "Rename the config key"},
		{Repo: "acme/api", Number: 2, Title: "Handle a closed board", Labels: []string{"bug", "good first issue"}},
		{Repo: "acme/web", Number: 4, Title: "Dark mode for the settings page"},
		{Repo: "acme/api", Number: 21, Title: "Bump Go"},
	}
}

// seedBacklog stores api's tickets as fetched at fetched, and the
// sessions' closed tickets off the list.
func seedBacklog(t *testing.T, st *store.Store, fetched time.Time, sessions ...seeded) {
	t.Helper()
	tickets := backlogTickets()
	for _, s := range sessions {
		if s.closed {
			tickets = append(tickets, store.Ticket{Repo: "acme/api", Number: s.ticket, Title: s.title, State: "CLOSED", OffList: true})
		}
	}
	if err := st.ReplaceTickets(ctx, "api", tickets, fetched); err != nil {
		t.Fatal(err)
	}
}

// startProject runs the Project view on project api until it has shown
// the store's data.
func startProject(t *testing.T, st *store.Store, opts ProjectOptions, size ...int) (*program, *ProjectView) {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return tNow }
	}
	v := NewProjectView(opts)
	v.ShowProject("api")
	p := start(t, Options{Store: st, Views: []View{v}}, size...)
	p.look(func(m *Model) { v.SetKeys(defaultKeys()) })
	p.waitFor(5*time.Second, "the Project view to load", func(m *Model) bool { return v.loaded })
	return p, v
}

// keysOf is rowKeys read on the UI goroutine, which reloads change.
func keysOf(p *program, v *ProjectView) []string {
	p.t.Helper()
	var out []string
	p.look(func(m *Model) { out = rowKeys(v) })
	return out
}

// rowKeys are the keys of the rows that can be selected on the Running, Outside
// and Backlog tabs, in order. It reads the lists, so a test calls it on the UI
// goroutine, as keysOf does.
func rowKeys(v *ProjectView) []string {
	var out []string
	for _, l := range v.lists[:archivedPage] {
		for _, r := range l.Rows() {
			if selectable(r) {
				out = append(out, r.Key())
			}
		}
	}
	return out
}

// TestProjectGolden snapshots the Project view under teatest at 80 and 200
// columns: one session in each state; a group of Blocked sessions with
// different waits; the backlog, a stale one, a filtered one and the filter
// being typed; and each empty state. Run with
// -update to rewrite the snapshots.
func TestProjectGolden(t *testing.T) {
	onTab := func(page int) func(p *program) {
		return func(p *program) { p.keys(tabs[page].key) }
	}
	for _, tc := range []struct {
		name string
		seed func(t *testing.T, st *store.Store)
		keys func(p *program)
	}{
		{name: "states", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, everyState...)
			seedBacklog(t, st, tNow.Add(-time.Minute), everyState...)
		}},
		{name: "blocked-waits", seed: func(t *testing.T, st *store.Store) {
			perm := func(id string, n int, title string, since time.Duration, cmd string) seeded {
				return seeded{id: id, ticket: n, title: title, status: rules.Status{State: rules.Blocked, Reason: rules.Permission},
					since: since, waiting: &core.Waiting{Tool: "Bash", ToolInput: json.RawMessage(fmt.Sprintf(`{"command":%q}`, cmd))}}
			}
			seedSessions(t, st,
				perm("b1", 31, "Waits a minute", time.Minute, "go test ./..."),
				perm("b2", 32, "Waits three hours", 3*time.Hour, "rm -rf build"),
				perm("b3", 33, "Waits 25 minutes", 25*time.Minute, "git push"),
				seeded{id: "w1", ticket: 34, title: "Works", status: rules.Status{State: rules.Working}, since: time.Minute})
			seedBacklog(t, st, tNow.Add(-time.Minute))
		}},
		{name: "stale-backlog", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, everyState[5])
			seedBacklog(t, st, tNow.Add(-time.Hour))
			if err := st.RecordTicketError(ctx, "api", "gh: HTTP 502 Bad Gateway", tNow.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
		}, keys: onTab(backlogPage)},
		{name: "filtered", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, everyState[5])
			seedBacklog(t, st, tNow.Add(-time.Minute))
		}, keys: func(p *program) {
			p.keys("3", "f")
			p.typeText("bug, @dev2")
			p.keys("enter")
		}},
		{name: "filter-prompt", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, everyState[5])
			seedBacklog(t, st, tNow.Add(-time.Minute))
		}, keys: func(p *program) {
			p.keys("3", "f")
			p.typeText("feat")
		}},
		{name: "no-sessions", seed: func(t *testing.T, st *store.Store) {
			seedBacklog(t, st, tNow.Add(-time.Minute))
		}, keys: onTab(runningPage)},
		{name: "empty-backlog", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, everyState[5])
			if err := st.ReplaceTickets(ctx, "api", nil, tNow.Add(-time.Minute)); err != nil {
				t.Fatal(err)
			}
		}, keys: onTab(backlogPage)},
		{name: "backlog", seed: func(t *testing.T, st *store.Store) { seedBacklog(t, st, tNow.Add(-time.Minute)) }, keys: onTab(backlogPage)},
		{name: "no-outside", seed: func(t *testing.T, st *store.Store) {}, keys: onTab(outsidePage)},
		{name: "codex", seed: func(t *testing.T, st *store.Store) {
			seedSessions(t, st, codexSession,
				seeded{id: "cl", ticket: 34, title: "Works", status: rules.Status{State: rules.Working}, since: time.Minute})
			seedBacklog(t, st, tNow.Add(-time.Minute))
		}},
		{name: "loading-backlog", seed: func(t *testing.T, st *store.Store) {}, keys: onTab(backlogPage)},
	} {
		for _, size := range [][2]int{{80, 30}, {200, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				st := newStore(t)
				tc.seed(t, st)
				p, _ := startProject(t, st, ProjectOptions{}, size[0], size[1])
				if tc.keys != nil {
					tc.keys(p)
				}
				out := p.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestProjectOrder: Blocked and Failed first, the longest wait first; then
// Ready for review, Working, Stopped and Done, the newest in its state
// first, the Done ones behind their line; then the backlog in the tracker's order (FR-014, FR-003).
func TestProjectOrder(t *testing.T) {
	st := newStore(t)
	more := append(append([]seeded(nil), everyState...),
		seeded{id: "working-old", ticket: 40, title: "Older work", status: rules.Status{State: rules.Working}, since: time.Hour},
		seeded{id: "working-new", ticket: 41, title: "Newer work", status: rules.Status{State: rules.Working}, since: time.Second})
	seedSessions(t, st, more...)
	seedBacklog(t, st, tNow.Add(-time.Minute))
	p, v := startProject(t, st, ProjectOptions{}, 200, 40)
	want := []string{
		"session:failed", "session:unclear", "session:ask", "session:perm", "session:limit",
		"session:review",
		"session:working-new", "session:working", "session:working-old",
		"session:stopped", "done",
		"ticket:acme/api#3", "ticket:acme/web#1", "ticket:acme/api#2", "ticket:acme/web#4",
	}
	if got := keysOf(p, v); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("rows\n%v\nwant\n%v", got, want)
	}
	var headings []string
	p.look(func(m *Model) {
		for _, l := range []*List{v.lists[runningPage], v.lists[backlogPage]} {
			for _, r := range l.Rows() {
				if !selectable(r) {
					headings = append(headings, r.Text())
				}
			}
		}
	})
	wantHeadings := []string{"Needs you (5)", "Ready for review (1)", "Working (3)", "Stopped (1)", "Backlog (4)"}
	if strings.Join(headings, "|") != strings.Join(wantHeadings, "|") {
		t.Errorf("headings %q, want %q", headings, wantHeadings)
	}
}

// TestProjectRowMovesWithoutAKey: a session whose state changes in the
// store moves to its new place within a second, with no key press, and
// the selection stays on it (US2.1, FR-013).
func TestProjectRowMovesWithoutAKey(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, everyState[5], everyState[6], everyState[7])
	seedBacklog(t, st, tNow.Add(-time.Minute))
	p, v := startProject(t, st, ProjectOptions{}, 200, 40)
	p.keys("j") // from the review row to the working one
	p.look(func(m *Model) {
		if r, _ := v.shown().Selected(); r.Key() != "session:working" {
			t.Fatalf("selected %s, want the working session", r.Key())
		}
	})
	if got := keysOf(p, v)[:3]; strings.Join(got, " ") != "session:review session:working session:stopped" {
		t.Fatalf("rows before %v", got)
	}

	_, err := st.UpdateSession(ctx, "working", func(ss *store.Session) error {
		ss.State, ss.Reason = core.StateName(rules.Blocked), core.ReasonName(rules.Question)
		ss.Waiting = json.RawMessage(`{"question":"Which schema version?"}`)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	p.waitFor(time.Second, "the session to move to the top", func(m *Model) bool {
		keys := rowKeys(v)
		return len(keys) > 0 && keys[0] == "session:working"
	})
	p.look(func(m *Model) {
		if r, _ := v.shown().Selected(); r.Key() != "session:working" {
			t.Errorf("selected %s after the move, want the session that moved", r.Key())
		}
	})
	screen := p.screen()
	for _, want := range []string{"Needs you (1)", "Blocked: question", "Asks: Which schema version?"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen doesn't show %q:\n%s", want, screen)
		}
	}
}

// TestProjectDispatchedTicket: a ticket with a session is in neither the
// backlog's list nor its count (US1.3), and a Stopped or Done session
// still shows its ticket (US1.4).
func TestProjectDispatchedTicket(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, everyState[0], everyState[7], everyState[8])
	seedBacklog(t, st, tNow.Add(-time.Minute))
	p, v := startProject(t, st, ProjectOptions{}, 200, 40)
	for _, key := range keysOf(p, v) {
		for _, n := range []string{"#12", "#21"} {
			if key == "ticket:acme/api"+n {
				t.Errorf("the backlog lists %s, which has a session", n)
			}
		}
	}
	selectRow(p, v, "session:done")
	screen := p.screen()
	for _, want := range []string{
		"#12 Add the dispatch picker",
		"#20 Try the other parser",
		"#21 Bump Go",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen doesn't show %q:\n%s", want, screen)
		}
	}
	p.keys("3")
	if s := p.screen(); !strings.Contains(s, "Backlog (5)") {
		t.Errorf("the backlog doesn't count 5:\n%s", s)
	}
	// The status line's backlog count agrees.
	p.look(func(m *Model) {
		if n := m.Counts().Project("api").Backlog; n != 5 {
			t.Errorf("backlog count %d, want 5", n)
		}
	})
}

// TestProjectRowsKeepStateAndTicket: at 80 and 200 columns, every session
// row shows its state and its ticket, also beside the open panel; at 200
// columns with the panel closed it shows every column.
func TestProjectRowsKeepStateAndTicket(t *testing.T) {
	for _, tc := range []struct {
		width int
		peek  bool
	}{{80, false}, {80, true}, {200, false}, {200, true}} {
		width := tc.width
		t.Run(fmt.Sprint(width, " peek ", tc.peek), func(t *testing.T) {
			st := newStore(t)
			seedSessions(t, st, everyState...)
			seedBacklog(t, st, tNow.Add(-time.Minute), everyState...)
			p, v := startProject(t, st, ProjectOptions{}, width, 60)
			p.look(func(*Model) { v.setDoneOpen(true) })
			if tc.peek {
				p.keys("enter")
			}
			lines := strings.Split(p.screen(), "\n")
			for _, s := range everyState {
				var line string
				for _, l := range lines {
					if strings.Contains(l, fmt.Sprintf("#%d ", s.ticket)) {
						line = l
						break
					}
				}
				if line == "" {
					t.Errorf("no row shows ticket #%d", s.ticket)
					continue
				}
				if !strings.Contains(line, s.status.String()) {
					t.Errorf("the row of #%d doesn't show %q: %q", s.ticket, s.status.String(), line)
				}
				if width == 200 && !tc.peek {
					for _, want := range []string{"acme/api", "Claude Code", "opus", fmt.Sprintf("pr-#%d", s.ticket), "focus", s.summary} {
						if !strings.Contains(line, want) {
							t.Errorf("at 200 columns, the row of #%d doesn't show %q: %q", s.ticket, want, line)
						}
					}
				}
			}
		})
	}
}

// TestSessionRowText checks each part of a row: the wait, the closed
// ticket, the PR's state and checks, and what a Blocked or Failed session
// waits on.
func TestSessionRowText(t *testing.T) {
	now := func() time.Time { return tNow }
	row := func(s seeded, ticket *store.Ticket) sessionRow {
		ss := store.Session{ID: s.id, TicketNumber: s.ticket, TicketTitle: s.title,
			State: core.StateName(s.status.State), Reason: core.ReasonName(s.status.Reason),
			StateSince: tNow.Add(-s.since), LastOutput: s.output, Summary: s.summary}
		sd := sessionData{session: ss, ticket: ticket, pr: s.pr}
		if s.waiting != nil {
			sd.waiting = *s.waiting
		}
		return newSessionRow(sd, &sessionColumns{}, now)
	}
	for _, tc := range []struct {
		name              string
		row               sessionRow
		state, ticket, pr string
		waitsOn           string
	}{
		{"permission", row(everyState[0], nil), "Blocked: permission 4m", "#12 Add the dispatch picker", "",
			"Wants to use Bash: npm test -- --watch=false"},
		{"question", row(everyState[1], nil), "Blocked: question 12m", "#14 Rename the config key", "",
			"Asks: Should I keep the old key as an alias?"},
		{"limit", row(everyState[2], nil), "Blocked: limit or login 1m", "#15 Cache the board query", "",
			"usage limit: Limit resets at 3pm"},
		{"unclear", row(everyState[3], nil), "Blocked: unclear 30m", "#16 Retry gh on a 502", "", core.HintNoHooks},
		{"failed", row(everyState[4], nil), "Failed 2h", "#17 Parse the new hook payload", "",
			"Exited (exit status 3): panic: nil map"},
		{"review", row(everyState[5], nil), "Ready for review", "#18 Show the PR's checks", "PR #31 open ✓", ""},
		{"closed ticket, draft PR", row(everyState[6], &store.Ticket{Title: "Drop the old migrations", State: "CLOSED"}),
			"Working", "#19 closed · Drop the old migrations", "PR #32 draft …", ""},
		{"closed PR", row(everyState[7], nil), "Stopped", "#20 Try the other parser", "PR #29 closed ✗", ""},
		{"merged PR", row(everyState[8], nil), "Done", "#21 Bump Go", "PR #27 merged ✓", ""},
		{"stale PR", row(seeded{ticket: 5, status: rules.Status{State: rules.Working},
			pr: &store.PullRequest{Number: 9, State: "OPEN", Error: "gh: timeout"}}, nil), "Working", "#5 ", "PR #9 open (stale)", ""},
		{"not recomputed", row(seeded{ticket: 6, title: "New"}, nil), "Starting", "#6 New", "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if tc.name == "not recomputed" {
				tc.row.sd.session.State, tc.row.sd.session.Reason = "", ""
			}
			c := tc.row.cells()
			if c[colState] != tc.state || c[colTicket] != tc.ticket || c[colPR] != tc.pr {
				t.Errorf("state %q, ticket %q, PR %q; want %q, %q, %q", c[colState], c[colTicket], c[colPR], tc.state, tc.ticket, tc.pr)
			}
			if got := tc.row.waitsOn(); got != tc.waitsOn {
				t.Errorf("waits on %q, want %q", got, tc.waitsOn)
			}
		})
	}
}

// TestColumnsDropFromTheRight: as the width narrows, the columns go from
// the right, the summary first; state and ticket stay.
func TestColumnsDropFromTheRight(t *testing.T) {
	cols := &sessionColumns{}
	r := newSessionRow(sessionData{session: store.Session{
		ID: "s", TicketNumber: 7, TicketTitle: "A ticket", Repo: "acme/api", Agent: "claude", Model: "opus",
		Branch: "pr-#7", Origin: "focus", Summary: "Writing the tests for the new parser",
		State: core.StateName(rules.Working)}}, cols, nil)
	cols.measure(r)
	prev := numCols + 1
	for width := 200; width >= 20; width-- {
		w := cols.layout(width)
		if w[colState] == 0 || w[colTicket] == 0 {
			t.Fatalf("at %d columns the state or ticket dropped: %v", width, w)
		}
		n, dropped := 0, false
		for i, cw := range w {
			if cw > 0 {
				n++
			}
			if i <= colTicket || cols.natural[i] == 0 {
				continue
			}
			if cw == 0 {
				dropped = true
			} else if dropped {
				t.Errorf("at %d columns column %d shows after a dropped one: %v", width, i, w)
			}
		}
		if n > prev {
			t.Errorf("at %d columns more columns show than at %d", width, width+1)
		}
		prev = n
		if line := r.Render(width, false); ansi.StringWidth(line) > width {
			t.Errorf("at %d columns the row is wider: %q", width, ansi.Strip(line))
		}
	}
}

// TestProjectFilter: f narrows the backlog by label and assignee as it is
// typed; the header shows it; Tab completes; Esc while typing puts back
// the filter before, and Esc in Normal mode clears it before going back
// (FR-004, US1.8).
func TestProjectFilter(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, everyState[5])
	seedBacklog(t, st, tNow.Add(-time.Minute))
	p, v := startProject(t, st, ProjectOptions{}, 200, 40)
	backlog := func() []string {
		var out []string
		for _, k := range rowKeys(v) {
			if strings.HasPrefix(k, "ticket:") {
				out = append(out, strings.TrimPrefix(k, "ticket:"))
			}
		}
		return out
	}
	check := func(what string, want ...string) {
		t.Helper()
		var got []string
		p.look(func(m *Model) { got = backlog() })
		if strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: backlog %v, want %v", what, got, want)
		}
	}

	p.keys("3", "f")
	p.typeText("bu")
	p.keys("tab")
	p.look(func(m *Model) {
		if m.input == nil || m.input.ti.Value() != "bug" {
			t.Errorf("Tab completed to %v, want bug", m.input)
		}
	})
	check("typing bug", "acme/web#1", "acme/api#2")
	p.typeText(", @dev2")
	check("bug, @dev2", "acme/web#1")
	p.keys("enter")
	if s := p.screen(); !strings.Contains(s, "Backlog filter: bug, @dev2") || !strings.Contains(s, "Backlog (1 of 7)") {
		t.Errorf("the header or heading doesn't show the filter:\n%s", s)
	}

	// Esc while typing puts the filter back as it was.
	p.keys("f")
	p.typeText(", feature")
	p.keys("esc")
	check("after Esc on the filter line", "acme/web#1")

	p.keys("f")
	for range len("bug, @dev2") {
		p.keys("backspace")
	}
	p.typeText("no:assignee")
	p.keys("enter")
	check("no:assignee", "acme/api#12", "acme/api#14", "acme/api#2", "acme/web#4", "acme/api#21")

	// Esc clears the filter, and stays on the view.
	p.keys("esc")
	check("after Esc", "acme/api#3", "acme/api#12", "acme/web#1", "acme/api#14", "acme/api#2", "acme/web#4", "acme/api#21")
	p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("Esc with a filter left the view for %s", m.Current().ID())
		}
		if msg, _ := m.Message(); msg != "Filter cleared" {
			t.Errorf("message %q", msg)
		}
	})
	if s := p.screen(); strings.Contains(s, "Backlog filter:") {
		t.Errorf("the header still shows a filter:\n%s", s)
	}
	p.keys("f")
	p.typeText("nothing-has-this")
	p.keys("enter")
	if s := p.screen(); !strings.Contains(s, byDefault(Project, NoMatchText)) {
		t.Errorf("a filter matching nothing doesn't say so:\n%s", s)
	}
}

func TestParseFilter(t *testing.T) {
	f := parseFilter(" bug , good first issue,@dev1, NO:ASSIGNEE, @, ")
	if strings.Join(f.f.Labels, "|") != "bug|good first issue" || strings.Join(f.f.Assignees, "|") != "dev1" || !f.f.Unassigned {
		t.Errorf("parseFilter = %+v", f.f)
	}
	if f.String() != "bug, good first issue, @dev1, no:assignee" {
		t.Errorf("String = %q", f.String())
	}
	if !parseFilter(" , ").empty() {
		t.Error("a filter of commas isn't empty")
	}
}

// TestProjectRefresh: R asks the poller for the tickets now; with no
// poller, it says there is nothing to refresh.
func TestProjectRefresh(t *testing.T) {
	st := newStore(t)
	var asked atomic.Int32
	p, _ := startProject(t, st, ProjectOptions{Refresh: func() { asked.Add(1) }}, 200, 40)
	p.keys("R")
	p.look(func(m *Model) {
		if asked.Load() != 1 {
			t.Errorf("Refresh was called %d times, want once", asked.Load())
		}
		if msg, _ := m.Message(); msg != "Refreshing the backlog…" {
			t.Errorf("message %q", msg)
		}
	})

	p2, _ := startProject(t, newStore(t), ProjectOptions{}, 200, 40)
	p2.keys("R")
	p2.look(func(m *Model) {
		if msg, _ := m.Message(); !strings.Contains(msg, "nothing to refresh") {
			t.Errorf("message %q", msg)
		}
	})
}

// TestShowProjectSwitches: naming another project shows its own data, with
// no filter carried over, and the path through the views names it.
func TestShowProjectSwitches(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, everyState[5])
	seedBacklog(t, st, tNow.Add(-time.Minute))
	addSession(t, st, "web", rules.Working, 0)
	p, v := startProject(t, st, ProjectOptions{}, 200, 40)
	p.keys("3", "f")
	p.typeText("bug")
	p.keys("enter")
	p.look(func(m *Model) {
		v.ShowProject("web")
		if !v.filter.empty() || v.loaded {
			t.Error("a new project kept the filter or the old data")
		}
	})
	var reload tea.Cmd
	p.look(func(m *Model) { reload = m.Reload() })
	p.tm.Send(reload())
	p.waitFor(5*time.Second, "web to load", func(m *Model) bool { return v.loaded })
	screen := p.screen()
	if strings.Contains(screen, "Show the PR's checks") || !strings.Contains(screen, "Working (1)") {
		t.Errorf("web's view:\n%s", screen)
	}
	p.keys("3")
	if s := p.screen(); !strings.Contains(s, LoadingBacklogText) {
		t.Errorf("web's backlog:\n%s", s)
	}
	if line := p.statusLine(); !strings.Contains(line, "web") {
		t.Errorf("status line %q doesn't name web", line)
	}
}
