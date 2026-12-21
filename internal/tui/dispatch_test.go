package tui

import (
	"context"
	"errors"
	"fmt"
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

// fakeDriver is an agent driver whose Check says what the test wants.
type fakeDriver struct {
	agent.AgentDriver
	name   string
	status agent.AgentStatus
	err    error
}

func (d *fakeDriver) Name() string { return d.name }
func (d *fakeDriver) Check(context.Context) (agent.AgentStatus, error) {
	return d.status, d.err
}

// readyClaude is Claude Code installed and logged in.
var readyClaude = agent.AgentStatus{Installed: true, LoggedIn: true, Version: "2.1.353",
	Models: []string{"opus", "sonnet", "haiku"}, HooksInstalled: true}

// fakeDispatch stands in for core.Dispatcher's Dispatch: it records each
// request, and by default stores a Working session for it, as a dispatch
// does.
type fakeDispatch struct {
	st *store.Store
	// do, when set, does the dispatch instead.
	do func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error)

	mu   sync.Mutex
	reqs []core.DispatchRequest
}

func (f *fakeDispatch) dispatch(ctx context.Context, req core.DispatchRequest) (core.Dispatched, error) {
	f.mu.Lock()
	f.reqs = append(f.reqs, req)
	n := len(f.reqs)
	f.mu.Unlock()
	if f.do != nil {
		return f.do(ctx, f.st, n, req)
	}
	s, err := f.st.InsertSession(ctx, dispatchedSession(n, req, "working"))
	return core.Dispatched{Session: s}, err
}

// dispatchedSession is the n-th session a dispatch stores, in state.
func dispatchedSession(n int, req core.DispatchRequest, state string) store.Session {
	return store.Session{ID: fmt.Sprintf("fs-%d", n), Project: req.Project.Name, Repo: req.Ticket.Repo,
		TicketNumber: req.Ticket.Number, TicketTitle: "Dispatched", Agent: req.Agent, Model: req.Model,
		Branch: fmt.Sprintf("pr-#%d", req.Ticket.Number), Origin: store.OriginFocus, State: state,
		StateSince: tNow, Created: tNow}
}

func (f *fakeDispatch) requests() []core.DispatchRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]core.DispatchRequest(nil), f.reqs...)
}

// apiConfig is the config with project api: Claude Code on opus, in two
// repos.
func apiConfig() *config.Config {
	return &config.Config{Projects: []config.Project{{
		Name: "api", Agent: "claude", Model: "opus",
		Repos: []config.Repo{
			{Path: "/src/api", Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "api"}},
			{Path: "/src/web", Base: "develop", GitHub: config.GitHubRepo{Owner: "acme", Name: "web"}},
		},
	}}}
}

// dispatchSetup is what a dispatch test starts with.
type dispatchSetup struct {
	status   agent.AgentStatus
	cfg      *config.Config
	sessions []seeded
	do       func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error)
	size     []int
}

// startDispatch runs the Project view on api, with its backlog and
// sessions, the config, a fake Claude Code driver and a fake dispatch.
func startDispatch(t *testing.T, s dispatchSetup) (*program, *ProjectView, *fakeDispatch) {
	t.Helper()
	st := newStore(t)
	seedSessions(t, st, s.sessions...)
	seedBacklog(t, st, tNow.Add(-time.Minute), s.sessions...)
	f := &fakeDispatch{st: st, do: s.do}
	if s.cfg == nil {
		s.cfg = apiConfig()
	}
	opts := ProjectOptions{Dispatch: f.dispatch,
		Drivers: core.Drivers{"claude": &fakeDriver{name: "claude", status: s.status}}}
	size := s.size
	if size == nil {
		size = []int{100, 30}
	}
	p, v := startProject(t, st, opts, size...)
	p.look(func(m *Model) { v.SetConfig(s.cfg, nil) })
	return p, v, f
}

// selectRow selects the row with key.
func selectRow(p *program, v *ProjectView, key string) {
	p.t.Helper()
	found := false
	p.look(func(m *Model) {
		for i, r := range v.list.Rows() {
			if r.Key() == key {
				v.list.Select(i)
				found = true
			}
		}
	})
	if !found {
		p.t.Fatalf("no row %q in %v", key, keysOf(p, v))
	}
}

// waitChecked waits for the open picker's check of agent.
func waitChecked(p *program, v *ProjectView, name string) {
	p.t.Helper()
	p.waitFor(5*time.Second, "the picker's check of "+name, func(m *Model) bool {
		return v.picker != nil && v.picker.checks[name] != nil
	})
}

// waitRequests waits for n dispatches, and returns them.
func waitRequests(p *program, f *fakeDispatch, n int) []core.DispatchRequest {
	p.t.Helper()
	p.waitFor(5*time.Second, fmt.Sprintf("%d dispatches", n), func(m *Model) bool { return len(f.requests()) >= n })
	return f.requests()
}

// waitMessage waits for the status line's message to hold text.
func waitMessage(p *program, text string) (failure bool) {
	p.t.Helper()
	p.waitFor(5*time.Second, "the message "+text, func(m *Model) bool {
		msg, fail := m.Message()
		failure = fail
		return strings.Contains(msg, text)
	})
	return failure
}

// TestDispatchDefaults: d then Enter dispatches at once with the project's
// agent and model and the ticket's own repo (US1.1, US1.6, US1.7); the
// ticket leaves the backlog and its session shows under Working, selected
// (US1.3, US1.9).
func TestDispatchDefaults(t *testing.T) {
	for _, tc := range []struct {
		ticket   string
		id       tracker.TicketID
		repoPath string
	}{
		{"ticket:acme/api#3", tracker.TicketID{Repo: "acme/api", Number: 3}, "/src/api"},
		{"ticket:acme/web#1", tracker.TicketID{Repo: "acme/web", Number: 1}, "/src/web"},
	} {
		t.Run(tc.id.String(), func(t *testing.T) {
			p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
			selectRow(p, v, tc.ticket)
			p.keys("d", "enter")
			reqs := waitRequests(p, f, 1)
			r := reqs[0]
			if r.Project.Name != "api" || r.Ticket != tc.id || r.Agent != "claude" || r.Model != "opus" ||
				r.Repo.Path != tc.repoPath || r.Note != "" || r.Again {
				t.Errorf("request %+v, want api's %v with claude, opus and %s, no note", r, tc.id, tc.repoPath)
			}
			waitMessage(p, fmt.Sprintf("Started Claude Code · opus on #%d in a new worktree, on pr-#%d.", tc.id.Number, tc.id.Number))
			p.waitFor(5*time.Second, "the new session, selected", func(m *Model) bool {
				r, ok := v.list.Selected()
				return ok && r.Key() == "session:fs-1"
			})
			for _, k := range keysOf(p, v) {
				if k == tc.ticket {
					t.Errorf("%s is still in the backlog", tc.ticket)
				}
			}
			if !strings.Contains(p.screen(), "Working (1)") {
				t.Errorf("no Working group:\n%s", p.screen())
			}
		})
	}
}

// TestDispatchChangesAndNote: a model chosen with l, or typed, a repo
// chosen with l and a note typed in Insert mode all reach the dispatch
// (US1.2, FR-007).
func TestDispatchChangesAndNote(t *testing.T) {
	t.Run("model and note", func(t *testing.T) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitChecked(p, v, "claude")
		p.keys("j", "l", "j", "j", "i")
		p.look(func(m *Model) {
			if m.Mode() != Insert {
				t.Error("i on the note didn't start Insert mode")
			}
		})
		p.typeText("Keep it small.")
		if !strings.Contains(p.screen(), "Keep it small.") {
			t.Errorf("the note isn't shown:\n%s", p.screen())
		}
		p.keys("enter")
		r := waitRequests(p, f, 1)[0]
		if r.Model != "sonnet" || r.Note != "Keep it small." || r.Agent != "claude" || r.Repo.Path != "/src/api" {
			t.Errorf("request %+v, want sonnet with the note", r)
		}
	})
	t.Run("typed model", func(t *testing.T) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "j", "i")
		for range len("opus") {
			p.keys("backspace")
		}
		p.typeText("claude-opus-4-5")
		p.keys("enter")
		p.look(func(m *Model) {
			if m.Overlay() == nil || m.Mode() != Normal {
				t.Error("Enter on the model line left the picker")
			}
		})
		p.keys("enter")
		if r := waitRequests(p, f, 1)[0]; r.Model != "claude-opus-4-5" {
			t.Errorf("model %q, want claude-opus-4-5", r.Model)
		}
	})
	t.Run("repo", func(t *testing.T) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "j", "j", "l", "enter")
		if r := waitRequests(p, f, 1)[0]; r.Repo.Path != "/src/web" || r.Ticket.Repo != "acme/api" {
			t.Errorf("request %+v, want acme/api#3 in /src/web", r)
		}
	})
}

// TestDispatchCancel: Esc closes the picker and dispatches nothing; Esc on
// the note line goes back to the picker.
func TestDispatchCancel(t *testing.T) {
	p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
	selectRow(p, v, "ticket:acme/api#3")
	p.keys("d", "i")
	p.typeText("half a thought")
	p.keys("esc")
	p.look(func(m *Model) {
		if m.Overlay() == nil || m.Mode() != Normal {
			t.Error("Esc on the note line closed the picker")
		}
	})
	p.keys("esc")
	p.look(func(m *Model) {
		if m.Overlay() != nil {
			t.Error("Esc didn't close the picker")
		}
		if msg, _ := m.Message(); msg != "Dispatch cancelled" {
			t.Errorf("message %q", msg)
		}
	})
	time.Sleep(50 * time.Millisecond)
	if reqs := f.requests(); len(reqs) != 0 {
		t.Errorf("dispatched %+v", reqs)
	}
	// The list's keys work again.
	p.keys("j")
	p.look(func(m *Model) {
		if r, _ := v.list.Selected(); r.Key() != "ticket:acme/api#12" {
			t.Errorf("j selected %q", r.Key())
		}
	})
}

// TestDispatchRefusesAnAgentThatCantRun: a missing or logged-out agent
// shows its fix in the picker and can't be dispatched to (US5.3, FR-032);
// an agent with no driver can't either, and another can be picked.
func TestDispatchRefusesAnAgentThatCantRun(t *testing.T) {
	for name, tc := range map[string]struct {
		status   agent.AgentStatus
		problem  string
		fix      string
		refusal  string
		problems []agent.Problem
	}{
		"missing": {
			status: agent.AgentStatus{Problems: []agent.Problem{{Area: agent.AreaInstall,
				Message: "Claude Code is not installed (no `claude` on PATH)", Fix: "Install Claude Code"}}},
			problem: "Claude Code is not installed", fix: "fix: Install Claude Code",
		},
		"logged out": {
			status: agent.AgentStatus{Installed: true, Problems: []agent.Problem{{Area: agent.AreaLogin,
				Message: "Claude Code is not logged in", Fix: "Run `claude` once and log in"}}},
			problem: "Claude Code is not logged in", fix: "fix: Run `claude` once and log in",
		},
	} {
		t.Run(name, func(t *testing.T) {
			p, v, f := startDispatch(t, dispatchSetup{status: tc.status})
			selectRow(p, v, "ticket:acme/api#3")
			p.keys("d")
			waitChecked(p, v, "claude")
			screen := p.screen()
			for _, want := range []string{tc.problem, tc.fix, "can't dispatch"} {
				if !strings.Contains(screen, want) {
					t.Errorf("the picker doesn't show %q:\n%s", want, screen)
				}
			}
			p.keys("enter")
			if !waitMessage(p, "can't dispatch to Claude Code: "+tc.problem) {
				t.Error("the refusal isn't shown as an error")
			}
			p.look(func(m *Model) {
				if m.Overlay() == nil {
					t.Error("the picker closed")
				}
			})
			time.Sleep(50 * time.Millisecond)
			if reqs := f.requests(); len(reqs) != 0 {
				t.Errorf("dispatched %+v", reqs)
			}
		})
	}
	t.Run("no driver", func(t *testing.T) {
		cfg := apiConfig()
		cfg.Projects[0].Agent, cfg.Projects[0].Model = "codex", "gpt-5"
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, cfg: cfg})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		if s := p.screen(); !strings.Contains(s, "‹ Codex ›") || !strings.Contains(s, "can't start Codex") {
			t.Errorf("the picker doesn't say Codex can't start:\n%s", s)
		}
		p.keys("enter")
		waitMessage(p, "can't dispatch to Codex: this build of Focus can't start it")
		// Claude Code, on its own default model: gpt-5 is Codex's.
		p.keys("l", "enter")
		r := waitRequests(p, f, 1)[0]
		if r.Agent != "claude" || r.Model != "" {
			t.Errorf("agent %q model %q, want claude on its default", r.Agent, r.Model)
		}
	})
	t.Run("check failed", func(t *testing.T) {
		// A check that fails doesn't refuse: Dispatch checks again and says
		// why.
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
		p.look(func(m *Model) {
			v.opts.Drivers["claude"].(*fakeDriver).err = errors.New("claude auth status timed out")
		})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitChecked(p, v, "claude")
		if s := p.screen(); !strings.Contains(s, "couldn't check it") || !strings.Contains(s, "claude auth status timed out") {
			t.Errorf("the picker doesn't show the failed check:\n%s", s)
		}
		p.keys("enter")
		waitRequests(p, f, 1)
	})
}

// TestDispatchAgain: on a Stopped or Done session's row, d (or
// dispatch-again) warns first; n does nothing, and y opens the picker,
// which dispatches with the again flag (FR-007, US1.5). A session that
// isn't finished can't be dispatched again.
func TestDispatchAgain(t *testing.T) {
	sessions := []seeded{everyState[6], everyState[7], everyState[8]} // working, stopped, done
	for _, key := range []string{"d", "ctrl+d"} {
		t.Run(key, func(t *testing.T) {
			p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, sessions: sessions})
			selectRow(p, v, "session:stopped")
			p.keys(key)
			if s := p.screen(); !strings.Contains(s, AgainQuestion) {
				t.Errorf("no warning:\n%s", s)
			}
			p.keys("n", "enter")
			p.look(func(m *Model) {
				if m.Overlay() != nil {
					t.Error("n opened the picker")
				}
				if msg, _ := m.Message(); msg != "Nothing dispatched" {
					t.Errorf("message %q", msg)
				}
			})

			p.keys(key, "y", "enter")
			p.look(func(m *Model) {
				if m.Overlay() == nil || v.picker == nil || !v.picker.again {
					t.Fatal("y didn't open the picker to dispatch again")
				}
			})
			if s := p.screen(); !strings.Contains(s, "Dispatch #20 again: Try the other parser") ||
				!strings.Contains(s, "on a new branch such as pr-#20-2") {
				t.Errorf("the picker doesn't say it dispatches again:\n%s", s)
			}
			p.keys("enter")
			r := waitRequests(p, f, 1)[0]
			if !r.Again || r.Ticket != (tracker.TicketID{Repo: "acme/api", Number: 20}) || r.Agent != "claude" ||
				r.Model != "opus" || r.Repo.Path != "/src/api" {
				t.Errorf("request %+v, want acme/api#20 again with claude and opus", r)
			}
		})
	}
	t.Run("done", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, sessions: sessions})
		selectRow(p, v, "session:done")
		p.keys("d")
		if s := p.screen(); !strings.Contains(s, AgainQuestion) {
			t.Errorf("no warning on a Done session:\n%s", s)
		}
	})
	t.Run("working", func(t *testing.T) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, sessions: sessions})
		selectRow(p, v, "session:working")
		p.keys("d")
		p.look(func(m *Model) {
			if m.Mode() != Normal || m.Overlay() != nil {
				t.Error("a Working session's ticket was offered again")
			}
		})
		waitMessage(p, "#19 already has a session, which is Working")
		if len(f.requests()) != 0 {
			t.Error("dispatched")
		}
	})
}

// TestDispatchAgainUsesTheTicketsRepo: a session whose worktree is in
// acme/api but whose ticket is acme/web#4 dispatches acme/web#4 again, with
// web's title and repo, not acme/api#4 (D4: a session names its ticket by
// its ticket repo).
func TestDispatchAgainUsesTheTicketsRepo(t *testing.T) {
	cross := seeded{id: "cross", ticket: 4, title: "An old title", ticketRepo: "acme/web",
		status: rules.Status{State: rules.Stopped}, since: time.Hour}
	p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, sessions: []seeded{cross}})
	selectRow(p, v, "session:cross")
	p.keys("d", "y", "enter")
	p.look(func(m *Model) {
		if v.picker == nil || !v.picker.again {
			t.Fatal("y didn't open the picker to dispatch again")
		}
	})
	if s := p.screen(); !strings.Contains(s, "Dispatch #4 again: Dark mode for the settings page") {
		t.Errorf("the picker doesn't name web's ticket:\n%s", s)
	}
	p.keys("enter")
	r := waitRequests(p, f, 1)[0]
	if !r.Again || r.Ticket != (tracker.TicketID{Repo: "acme/web", Number: 4}) || r.Repo.Path != "/src/web" {
		t.Errorf("request %+v, want acme/web#4 again in /src/web", r)
	}
}

// TestDispatchError: a failed dispatch shows its error in the message
// area; a session that failed to start shows Failed on its row, selected.
func TestDispatchError(t *testing.T) {
	t.Run("refused", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude,
			do: func(context.Context, *store.Store, int, core.DispatchRequest) (core.Dispatched, error) {
				return core.Dispatched{}, errors.New("create the worktree: fatal: a branch named 'pr-#3' already exists")
			}})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "enter")
		if !waitMessage(p, "Couldn't dispatch #3: create the worktree: fatal: a branch named 'pr-#3' already exists") {
			t.Error("the error isn't shown as one")
		}
		if !strings.Contains(p.statusLine(), "Couldn't dispatch #3") {
			t.Errorf("status line %q", p.statusLine())
		}
		// The ticket is still in the backlog, no longer starting.
		p.look(func(m *Model) {
			if r, _ := v.list.Selected(); r.Key() != "ticket:acme/api#3" || r.(ticketRow).starting {
				t.Errorf("selected %q, want the ticket, not starting", r.Key())
			}
		})
	})
	t.Run("failed start", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude,
			do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
				s := dispatchedSession(n, req, "failed")
				s.LastOutput = "start Claude Code: tmux: no server running"
				stored, err := st.InsertSession(ctx, s)
				if err != nil {
					return core.Dispatched{}, err
				}
				return core.Dispatched{Session: stored}, errors.New("start Claude Code: tmux: no server running")
			}})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "enter")
		waitMessage(p, "Couldn't dispatch #3: start Claude Code: tmux: no server running")
		p.waitFor(5*time.Second, "the Failed session, selected", func(m *Model) bool {
			r, ok := v.list.Selected()
			return ok && r.Key() == "session:fs-1"
		})
		if s := p.screen(); !strings.Contains(s, "Failed") || !strings.Contains(s, "tmux: no server running") {
			t.Errorf("no Failed row:\n%s", s)
		}
	})
}

// TestDispatchStarting: while a dispatch runs, the picker is closed and
// the ticket's row says Starting….
func TestDispatchStarting(t *testing.T) {
	release := make(chan struct{})
	var once sync.Once
	t.Cleanup(func() { once.Do(func() { close(release) }) })
	p, v, f := startDispatch(t, dispatchSetup{status: readyClaude,
		do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
			<-release
			stored, err := st.InsertSession(ctx, dispatchedSession(n, req, "working"))
			return core.Dispatched{Session: stored}, err
		}})
	selectRow(p, v, "ticket:acme/api#3")
	p.keys("d", "enter")
	waitRequests(p, f, 1)
	p.look(func(m *Model) {
		if m.Overlay() != nil {
			t.Error("the picker is still open")
		}
	})
	if s := p.screen(); !strings.Contains(s, "◐ #3 Show the board's order") || !strings.Contains(s, "Starting… · acme/api") {
		t.Errorf("the row doesn't say Starting…:\n%s", s)
	}
	// d on it again says it is starting.
	p.keys("d")
	waitMessage(p, "#3 is already starting")
	once.Do(func() { close(release) })
	waitMessage(p, "Started Claude Code")
	// The row says Starting… until the reload brings the session.
	p.waitFor(5*time.Second, "the new session's row", func(m *Model) bool {
		return !strings.Contains(stripped(m), "Starting…") && len(v.starting) == 0
	})
}

// TestDispatchStaysStartingUntilTheSessionShows: once a dispatch is done,
// its ticket's row keeps saying Starting… until the view's data has the new
// session, so it doesn't flash back into the backlog in between.
func TestDispatchStaysStartingUntilTheSessionShows(t *testing.T) {
	p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude})
	p.look(func(m *Model) {
		t3 := dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 3}}
		v.starting = map[string]bool{t3.key(): true}
		before := v.data
		starting := func() bool {
			for _, r := range v.list.Rows() {
				if tr, ok := r.(ticketRow); ok && tr.t.Number == 3 {
					return tr.starting
				}
			}
			return false
		}
		v.setRows()
		if !starting() {
			t.Fatal("#3 isn't a Starting… row in the backlog to begin with")
		}
		v.dispatched(m, dispatchDone{ticket: t3, agent: "claude",
			out: core.Dispatched{Session: store.Session{ID: "fs-9", Project: v.Project(), Agent: "claude", Branch: "pr-#3"}}})
		if !starting() {
			t.Error("the row went back to the backlog before the reload")
		}
		// Data read before the session was stored still has it starting.
		v.Show(before)
		if !starting() {
			t.Error("data without the new session cleared Starting…")
		}
		after := before
		after.sessions = append(append([]sessionData(nil), before.sessions...),
			sessionData{session: store.Session{ID: "fs-9", Project: v.Project(), State: "working"}})
		v.Show(after)
		if len(v.starting) != 0 || len(v.started) != 0 {
			t.Errorf("starting %v, started %v after the session showed", v.starting, v.started)
		}
	})
}

// TestDispatchWithoutConfigOrDispatcher: d says why it can't open the
// picker.
func TestDispatchWithoutConfigOrDispatcher(t *testing.T) {
	t.Run("config not read", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude})
		p.look(func(m *Model) { v.SetConfig(nil, nil) })
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitMessage(p, "Focus is still reading the config")
	})
	t.Run("config broken", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude})
		p.look(func(m *Model) { v.SetConfig(nil, errors.New("bad")) })
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitMessage(p, "Focus can't dispatch while the config has problems")
	})
	t.Run("project gone", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, cfg: &config.Config{}})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitMessage(p, `the config has no project called "api" any more`)
	})
	t.Run("no dispatcher", func(t *testing.T) {
		st := newStore(t)
		seedBacklog(t, st, tNow.Add(-time.Minute))
		p, v := startProject(t, st, ProjectOptions{})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitMessage(p, "This Focus can't dispatch")
	})
	t.Run("on a heading", func(t *testing.T) {
		st := newStore(t)
		p, _ := startProject(t, st, ProjectOptions{})
		p.keys("d")
		waitMessage(p, "Select a backlog ticket to dispatch it")
	})
}

// TestDispatchConfigFromProjectsView: the Project view takes the config the
// Projects view reads.
func TestDispatchConfigFromProjectsView(t *testing.T) {
	v := NewProjectView(ProjectOptions{})
	m := newModel(t, Options{Views: []View{v}})
	cfg := apiConfig()
	v.Receive(m, configRead{cfg: cfg})
	v.ShowProject("api")
	if p, err := v.configProject(); err != nil || p.Name != "api" {
		t.Errorf("configProject = %+v, %v", p, err)
	}
}

// TestDispatchPickerGolden snapshots the picker over the Project view: with
// Claude Code ready, and with it missing.
func TestDispatchPickerGolden(t *testing.T) {
	missing := agent.AgentStatus{Problems: []agent.Problem{{Area: agent.AreaInstall,
		Message: "Claude Code is not installed (no `claude` on PATH)", Fix: "Install Claude Code: npm install -g @anthropic-ai/claude-code"}}}
	for _, tc := range []struct {
		name   string
		status agent.AgentStatus
		keys   []string
	}{
		{name: "ready", status: readyClaude},
		{name: "note", status: readyClaude, keys: []string{"j", "j", "j", "i"}},
		{name: "missing-agent", status: missing},
	} {
		for _, size := range [][2]int{{80, 30}, {200, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				p, v, _ := startDispatch(t, dispatchSetup{status: tc.status, size: size[:]})
				selectRow(p, v, "ticket:acme/api#3")
				p.keys("d")
				waitChecked(p, v, "claude")
				p.keys(tc.keys...)
				if tc.name == "note" {
					p.typeText("Keep it small.")
				}
				out := p.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}
