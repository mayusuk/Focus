package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// startFeed is a scheduler's starts, as the model takes them.
type startFeed struct {
	mu    sync.Mutex
	told  []core.WorkflowStart
	taken int
}

func (f *startFeed) add(ss ...core.WorkflowStart) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.told = append(f.told, ss...)
}

func (f *startFeed) take() []core.WorkflowStart {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.told
	f.told = nil
	f.taken += len(out)
	return out
}

func wfStart(project string, number int, err error) core.WorkflowStart {
	return core.WorkflowStart{Project: project, Workflow: "ship-feature", Ticket: tracker.TicketID{Repo: "acme/" + project, Number: number}, Err: err}
}

func TestWorkflowStartIsAnnounced(t *testing.T) {
	feed := &startFeed{}
	p := start(t, Options{Views: []View{newListView(Projects, 3)}, WorkflowStarts: feed.take, MessageFor: time.Second})
	feed.add(wfStart("api", 12, nil))
	if waitMessage(p, "ship-feature started #12 in api") {
		t.Error("a start shows as a failure")
	}
	// A failure waits while that message shows.
	feed.add(wfStart("api", 13, errors.New("no space left on device")))
	if !waitMessage(p, "ship-feature couldn't start #13 in api: no space left on device") {
		t.Error("a failed start doesn't show as a failure")
	}
}

// TestWorkflowStartWaitsForTyping: while a reply is being typed nothing
// shows, and afterwards one message names what started meanwhile.
func TestWorkflowStartWaitsForTyping(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, everyState...)
	feed := &startFeed{}
	v := NewProjectView(ProjectOptions{Steer: &fakeSteer{}, Now: func() time.Time { return tNow }})
	v.ShowProject("api")
	p := start(t, Options{Store: st, Views: []View{v}, WorkflowStarts: feed.take, MessageFor: 500 * time.Millisecond}, 120, 30)
	p.look(func(m *Model) { v.SetKeys(defaultKeys()) })
	p.waitFor(5*time.Second, "the Project view to load", func(m *Model) bool { return v.loaded })
	selectRow(p, v, "session:ask")
	p.keys("r")
	p.waitFor(5*time.Second, "the reply line", func(m *Model) bool { return m.Mode() == Insert })
	p.typeText("yes, keep")
	feed.add(wfStart("api", 41, nil), wfStart("web", 7, nil))
	p.waitFor(5*time.Second, "the starts to be read", func(m *Model) bool { return len(m.started.started) == 2 })
	time.Sleep(2 * WatchEvery)
	p.look(func(m *Model) {
		if msg, _ := m.Message(); msg != "" || m.Mode() != Insert || m.input.ti.Value() != "yes, keep" {
			t.Errorf("while typing: message %q, mode %v", msg, m.Mode())
		}
	})
	p.keys("esc")
	waitMessage(p, "Workflows started 2 sessions: ship-feature #41 in api, ship-feature #7 in web")
}

// TestStartWatch: a failure that repeats every minute is said once, until a
// start works, and a ticket the developer dispatched first is no failure.
func TestStartWatch(t *testing.T) {
	out, disk := errors.New("not logged in"), errors.New("disk full")
	var told []core.WorkflowStart
	w := startWatch{take: func() []core.WorkflowStart { return told }}
	for i, step := range []struct {
		err             error
		started, failed int
	}{
		{out, 0, 1}, {out, 0, 1}, {disk, 0, 2}, {fmt.Errorf("%w (s1)", core.ErrHasSession), 0, 2}, {core.ErrTaken, 0, 2},
		{nil, 1, 2}, {disk, 1, 3},
	} {
		told = []core.WorkflowStart{wfStart("api", i, step.err)}
		w.read()
		if len(w.started) != step.started || len(w.failed) != step.failed {
			t.Errorf("step %d: %d started and %d failed to say, want %d and %d", i, len(w.started), len(w.failed), step.started, step.failed)
		}
	}
	m := newModel(t, Options{})
	m.started = w
	m.announceStarted()
	if msg, failure := m.Message(); !failure || msg != "3 workflow starts failed. The last: ship-feature couldn't start #6 in api: disk full" {
		t.Errorf("the message is %q, failure %v", msg, failure)
	}
}

// TestStartWatchAcrossProjects: projects on different agents that share a
// workflow each have their own failure, so neither is said again while it
// stays the same, also after a start in the other works.
func TestStartWatchAcrossProjects(t *testing.T) {
	claude, codex := errors.New("Claude Code is not logged in"), errors.New("Codex is not logged in")
	var told []core.WorkflowStart
	w := startWatch{take: func() []core.WorkflowStart { return told }}
	for i, step := range []struct {
		api, web error
		failed   int
	}{
		{claude, codex, 2}, {claude, codex, 2}, {nil, codex, 2}, {claude, codex, 3},
	} {
		told = []core.WorkflowStart{wfStart("api", 12, step.api), wfStart("web", 7, step.web)}
		w.read()
		if len(w.failed) != step.failed {
			t.Errorf("minute %d: %d failures to say, want %d", i, len(w.failed), step.failed)
		}
	}
}

// TestStartWarningsAreSaid: what a start carried on past is in its message,
// with its ticket when the message is about several.
func TestStartWarningsAreSaid(t *testing.T) {
	warned := func(s core.WorkflowStart, warnings ...string) core.WorkflowStart {
		s.Dispatched.Warnings = warnings
		return s
	}
	full := errors.New("disk full")
	for _, c := range []struct {
		name string
		told []core.WorkflowStart
		want string
	}{
		{"one start", []core.WorkflowStart{warned(wfStart("api", 41, nil), "fetch failed")},
			"ship-feature started #41 in api. fetch failed"},
		{"several starts", []core.WorkflowStart{warned(wfStart("api", 41, nil), "fetch failed", "old base"), wfStart("docs", 3, nil), warned(wfStart("web", 7, nil), "no origin")},
			"Workflows started 3 sessions: ship-feature #41 in api, ship-feature #3 in docs, ship-feature #7 in web. #41 in api: fetch failed; #41 in api: old base; #7 in web: no origin"},
		{"several failures", []core.WorkflowStart{warned(wfStart("api", 41, full), "fetch failed"), wfStart("web", 7, full)},
			"2 workflow starts failed. The last: ship-feature couldn't start #7 in web: disk full. #41 in api: fetch failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			m := newModel(t, Options{})
			m.started = startWatch{take: func() []core.WorkflowStart { return c.told }}
			m.started.read()
			m.announceStarted()
			if msg, _ := m.Message(); msg != c.want {
				t.Errorf("the message is\n%q, want\n%q", msg, c.want)
			}
		})
	}
}

// startsTickets is a config whose project api has the workflow ship-feature
// with auto_start.
func startsTickets(limit int) *config.Config {
	return &config.Config{Projects: []config.Project{{Name: "api", Agent: "claude",
		Repos:    []config.Repo{{Path: "/src/api", GitHub: config.GitHubRepo{Owner: "acme", Name: "api"}}},
		Workflow: &config.Workflow{Name: "ship-feature", AutoStart: true, MaxSessions: limit}}}}
}

// TestWorkflowHeaderGolden snapshots how a project's workflow stands, in the
// header, or above the list where the header has no room, and the origin of
// the session it started. Run with -update to rewrite the snapshots.
func TestWorkflowHeaderGolden(t *testing.T) {
	known := core.SchedulerState{Login: "dev1"}
	lost := func(project string, number int) core.StartFailure {
		return core.StartFailure{Project: project, Ticket: tracker.TicketID{Repo: "acme/" + project, Number: number}, Err: errors.New("no network")}
	}
	at := func(state rules.State, reason rules.Reason) *rules.Status {
		return &rules.Status{State: state, Reason: reason}
	}
	// With no session the project opens on Backlog, where only a problem shows.
	running := []string{"1"}
	for _, tc := range []struct {
		name string
		// session is the state of the workflow's session on #40, if any.
		session *rules.Status
		state   core.SchedulerState
		limit   int
		// age is the backlog's, none when negative, and stale its error.
		age   time.Duration
		stale string
		// others leaves only other people's tickets.
		others bool
		keys   []string
		want   string
	}{
		{name: "running", session: at(rules.Working, 0), state: known, want: "ship-feature starts your tickets · 1 of 1 running"},
		{name: "free-slot", state: known, keys: running, limit: 2, want: "ship-feature starts your tickets · 0 of 2 running"},
		{name: "failed", session: at(rules.Failed, 0), state: known, want: "ship-feature waits: #40 failed and holds its slot"},
		{name: "no-ticket", state: known, keys: running, others: true, want: "ship-feature waits: no ticket of yours left"},
		{name: "refresh-failed", state: known, age: time.Hour, stale: "gh: HTTP 502", want: "ship-feature waits: the last backlog refresh failed"},
		{name: "old-backlog", state: known, age: 12 * time.Minute, want: "ship-feature waits: the backlog is 12m old"},
		{name: "no-backlog", state: known, keys: running, age: -1, want: "ship-feature waits for the backlog"},
		{name: "logged-out", state: core.SchedulerState{Login: "dev1", Down: map[string]error{"claude": &core.AgentUnavailableError{Agent: "claude",
			Problems: []agent.Problem{{Message: "Claude Code is not logged in", Fix: "Run `claude` once"}}}}},
			want: "ship-feature waits: Claude Code is not logged in"},
		{name: "no-login", state: core.SchedulerState{LoginErr: errors.New("gh did not answer within 30s")},
			want: "ship-feature waits: your GitHub login can't be read: gh did not answer within 30s"},
		{name: "start-failed", state: core.SchedulerState{Login: "dev1", Waiting: map[string]core.StartFailure{"ship-feature": lost("web", 7)}},
			want: "ship-feature waits: #7 in web couldn't start: no network"},
		{name: "start-lost", state: core.SchedulerState{Login: "dev1", Lost: map[string]core.StartFailure{"api": lost("api", 2)}}, others: true,
			want: "ship-feature waits: no ticket of yours left, and #2 couldn't start: no network"},
		{name: "filtering", session: at(rules.Failed, 0), state: known, keys: []string{"3", "f"}, want: "ship-feature waits: #40 failed and holds its slot"},
	} {
		for _, size := range [][2]int{{80, 30}, {200, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				st := newStore(t)
				if tc.session != nil {
					seedSessions(t, st, seeded{id: "wf", ticket: 40, title: "Taken by the workflow", status: *tc.session, since: 3 * time.Minute})
					if _, err := st.UpdateSession(ctx, "wf", func(s *store.Session) error {
						s.Origin, s.Workflow = store.OriginWorkflow, "ship-feature"
						return nil
					}); err != nil {
						t.Fatal(err)
					}
				}
				if tc.age >= 0 {
					tickets := []store.Ticket{{Repo: "acme/api", Number: 3, Title: "Show the board's order", Author: "dev1"},
						{Repo: "acme/api", Number: 2, Title: "Handle a closed board", Author: "dev2"}}
					if tc.others {
						tickets = tickets[1:]
					}
					if err := st.ReplaceTickets(ctx, "api", tickets, tNow.Add(-tc.age)); err != nil {
						t.Fatal(err)
					}
				}
				if tc.stale != "" {
					if err := st.RecordTicketError(ctx, "api", tc.stale, tNow.Add(-time.Minute)); err != nil {
						t.Fatal(err)
					}
				}
				p, v := startProject(t, st, ProjectOptions{Scheduler: func() core.SchedulerState { return tc.state }}, size[0], size[1])
				p.look(func(m *Model) { v.SetConfig(startsTickets(max(tc.limit, 1)), nil) })
				p.keys(tc.keys...)
				out := p.screen()
				checkSize(t, out, size[0], size[1])
				if !strings.Contains(listText(out), tc.want) {
					t.Errorf("the screen doesn't say %q:\n%s", tc.want, out)
				}
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestWorkflowHeaderTabs: how the workflow stands shows on Running, on Backlog
// only while a problem keeps it from starting tickets, and nowhere else.
func TestWorkflowHeaderTabs(t *testing.T) {
	for _, tc := range []struct {
		name  string
		state core.SchedulerState
		want  []int
	}{
		{"starting", core.SchedulerState{Login: "dev1"}, []int{runningPage}},
		{"a problem", core.SchedulerState{LoginErr: errors.New("no answer")}, []int{runningPage, backlogPage}},
	} {
		for _, width := range []int{80, 200} {
			st := newStore(t)
			seedBacklog(t, st, tNow)
			p, v := startProject(t, st, ProjectOptions{Scheduler: func() core.SchedulerState { return tc.state }}, width, 30)
			p.look(func(*Model) { v.SetConfig(startsTickets(1), nil) })
			var got []int
			for page := range numPages {
				p.keys(tabs[page].key)
				if strings.Contains(listText(p.screen()), "ship-feature") {
					got = append(got, page)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("%s at %d columns: the workflow shows on tabs %v, want %v", tc.name, width, got, tc.want)
			}
		}
	}
}

// listText is the list pane's text in one line, so that a wrapped line reads
// as it was written.
func listText(screen string) string {
	var words []string
	for _, l := range strings.Split(screen, "\n") {
		if list, _, _ := strings.Cut(l, "││"); strings.HasPrefix(list, "│") {
			words = append(words, strings.Fields(strings.Trim(list, "│"))...)
		}
	}
	return strings.Join(words, " ")
}

// TestWorkflowHeaderFollowsTheConfig: turning auto_start off takes the text
// away, and a config with a problem leaves it, as it leaves the scheduler.
func TestWorkflowHeaderFollowsTheConfig(t *testing.T) {
	st := newStore(t)
	seedBacklog(t, st, tNow)
	p, v := startProject(t, st, ProjectOptions{Scheduler: func() core.SchedulerState { return core.SchedulerState{Login: "dev1"} }}, 200, 30)
	p.keys("1")
	shows := func(when string, cfg *config.Config, err error, want bool) {
		t.Helper()
		p.look(func(m *Model) { v.SetConfig(cfg, err) })
		if got := strings.Contains(p.screen(), "ship-feature"); got != want {
			t.Errorf("%s: the workflow shows: %v, want %v", when, got, want)
		}
	}
	shows("on", startsTickets(1), nil, true)
	shows("a config with a problem", nil, errors.New("broken"), true)
	off := startsTickets(1)
	off.Projects[0].Workflow.AutoStart = false
	shows("off", off, nil, false)
	shows("a project without a workflow", &config.Config{Projects: []config.Project{{Name: "api"}}}, nil, false)
	shows("not in the config", &config.Config{}, nil, false)
}
