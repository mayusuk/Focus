package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/tui"
)

// startsHost is a session host that only records the agents it starts.
type startsHost struct {
	host.SessionHost
	mu     sync.Mutex
	starts []string // the sessions' folders
}

func (h *startsHost) Where() string { return config.Host }

func (h *startsHost) Start(id, dir string, _ []string, _ map[string]string) (host.Target, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starts = append(h.starts, dir)
	return host.Target(id), nil
}

func (h *startsHost) count() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return len(h.starts)
}

// workflowApp is a TUI app on a fake host, with a project api whose workflow
// is ship. gh knows its tickets, the newest first as the backlog has them: #9
// by someone else, then #4, #3 and #2 by dev, who is logged in.
type workflowApp struct {
	t     *testing.T
	a     *app
	fake  *fakeTUI
	paths config.Paths
	host  *startsHost
	block string
}

func newWorkflowApp(t *testing.T) *workflowApp {
	t.Helper()
	settingsHome(t, "")
	for k, v := range map[string]string{"GIT_CONFIG_NOSYSTEM": "1", "GIT_AUTHOR_NAME": "Focus Test", "GIT_AUTHOR_EMAIL": "test@example.com",
		"GIT_COMMITTER_NAME": "Focus Test", "GIT_COMMITTER_EMAIL": "test@example.com",
		// The origin is on GitHub: a fetch fails at once, and the worktree
		// starts from what was last fetched.
		"GIT_ALLOW_PROTOCOL": "file"} {
		t.Setenv(k, v)
	}
	w := &workflowApp{t: t, host: &startsHost{}}
	w.a, w.fake, w.paths = tuiApp(t, "")
	src := t.TempDir()
	w.block = projectBlock(t, src, "api") + "workflow = \"ship\"\n"
	dir := filepath.Join(src, "api")
	runGit(t, dir, "commit", "--quiet", "--allow-empty", "-m", "first")
	runGit(t, dir, "update-ref", "refs/remotes/origin/main", "HEAD")

	w.a.focusBin = func() (string, error) { return testFocusBin, nil }
	w.a.host = w.host
	w.a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) { return nil, nil }}
	w.a.runCmd = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		if out, ok := healthyCmds[line]; ok {
			return []byte(out), nil
		}
		return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
	}
	issue := func(n int, author string) string {
		return fmt.Sprintf(`{"number":%d,"title":"Ticket %d","state":"OPEN","url":"https://github.com/acme/api/issues/%d","author":{"login":%q}}`, n, n, n, author)
	}
	w.a.gh = ghcli.RunnerFunc(func(_ context.Context, args []string) (ghcli.Result, error) {
		out := ""
		switch line := strings.Join(args, " "); {
		case strings.HasPrefix(line, "issue list"):
			out = "[" + strings.Join([]string{issue(9, "ana"), issue(4, "dev"), issue(3, "dev"), issue(2, "dev")}, ",") + "]"
		case strings.HasPrefix(line, "issue view"):
			var n int
			fmt.Sscan(args[2], &n)
			out = issue(n, "dev")
		case line == "api user --jq .login":
			out = "dev\n"
		case strings.HasPrefix(line, "auth status"):
			out = loggedInStatus
		default:
			return ghcli.Result{}, fmt.Errorf("unexpected gh %v", args)
		}
		return ghcli.Result{Stdout: []byte(out)}, nil
	})
	return w
}

// write writes the config, and the workflow's file with auto_start as given.
func (w *workflowApp) write(autoStart bool, more string) {
	w.t.Helper()
	dir := filepath.Join(w.paths.Dir, "workflows")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.t.Fatal(err)
	}
	for file, text := range map[string]string{
		filepath.Join(dir, "ship.md"): fmt.Sprintf("---\nauto_start = %v\n---\nDo {{ticket.title}}.\n", autoStart),
		w.paths.Config():              w.block + more,
	} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			w.t.Fatal(err)
		}
	}
}

// run runs focus with a TUI that does what during does, given what reads the
// config again as when the editor exits after e.
func (w *workflowApp) run(during func(bg *background, reread func())) {
	w.t.Helper()
	w.fake.during = func() {
		m, err := tui.New(tui.Options{Views: w.fake.opts.Views})
		if err != nil {
			w.t.Fatal(err)
		}
		bg := w.fake.opts.Background.(*background)
		if err := bg.Start(context.Background()); err != nil {
			w.t.Fatal(err)
		}
		defer bg.Stop()
		view := w.fake.opts.Views[0].(*tui.ProjectsView)
		reread := func() { view.Receive(m, view.Start(m)()) }
		reread()
		during(bg, reread)
	}
	if code := w.a.run(nil); code != exitOK {
		w.t.Fatalf("exit code = %d, want 0; stderr %q", code, w.a.stderr)
	}
}

// sessions are "<ticket> <origin> <state>" of each session, oldest first.
func (w *workflowApp) sessions(st *store.Store) []string {
	w.t.Helper()
	all, err := st.ActiveSessions(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	var out []string
	for _, s := range all {
		out = append(out, fmt.Sprintf("#%d %s %s", s.TicketNumber, s.Origin, s.State))
	}
	return out
}

func (w *workflowApp) waitSessions(st *store.Store, want ...string) {
	w.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		got := w.sessions(st)
		if slices.Equal(got, want) {
			return
		}
		if time.Now().After(deadline) {
			log, _ := os.ReadFile(w.paths.Log())
			w.t.Fatalf("sessions %v, want %v; focus.log:\n%s", got, want, log)
		}
	}
}

// finish makes the session of ticket n Ready for review, which frees its slot.
func (w *workflowApp) finish(st *store.Store, n int) {
	w.t.Helper()
	all, err := st.ActiveSessions(context.Background())
	if err != nil {
		w.t.Fatal(err)
	}
	for _, s := range all {
		if s.TicketNumber != n {
			continue
		}
		if _, err := st.UpdateSession(context.Background(), s.ID, func(s *store.Session) error {
			s.State, s.Reason = "ready-for-review", ""
			return nil
		}); err != nil {
			w.t.Fatal(err)
		}
	}
}

// aWhile is long enough for a start that shouldn't happen to show.
const aWhile = 500 * time.Millisecond

// TestTUIStartsTheDevelopersTicket: opening the TUI starts the developer's
// first ticket, never someone else's, and says so. Once it has quit nothing
// starts, though a slot is free and the poller's passes would ask (US14.2,
// US14.3).
func TestTUIStartsTheDevelopersTicket(t *testing.T) {
	w := newWorkflowApp(t)
	w.write(true, "")
	w.run(func(bg *background, _ func()) {
		st := w.fake.opts.Store
		w.waitSessions(st, "#4 workflow working")
		var told []core.WorkflowStart
		waitUntil(t, "the start to be told", func() bool {
			told = append(told, w.fake.opts.WorkflowStarts()...)
			return len(told) > 0
		})
		if s := told[0]; len(told) != 1 || s.Err != nil || s.Project != "api" || s.Workflow != "ship" || s.Ticket.Number != 4 {
			t.Errorf("told of %+v", told)
		}
		if st := bg.starts.State(); st.Login != "dev" {
			t.Errorf("the header is told of the login %q", st.Login)
		}

		w.finish(st, 4)
		bg.starts.kick()
		w.waitSessions(st, "#4 workflow ready-for-review", "#3 workflow working")

		bg.Stop()
		w.finish(st, 3)
		bg.Refresh()
		bg.SetProjects(bg.starts.current())
		time.Sleep(aWhile)
		if got := w.sessions(st); len(got) != 2 || w.host.count() != 2 {
			t.Errorf("after the TUI quit: sessions %v, %d agents started", got, w.host.count())
		}
	})
}

// TestFailedStartIsLogged: a ticket that can't be read once is used up without
// a session, so focus.log keeps it with the reason, and the header's facts do
// too.
func TestFailedStartIsLogged(t *testing.T) {
	w := newWorkflowApp(t)
	gh := w.a.gh
	w.a.gh = ghcli.RunnerFunc(func(ctx context.Context, args []string) (ghcli.Result, error) {
		if strings.HasPrefix(strings.Join(args, " "), "issue view") {
			return ghcli.Result{ExitCode: 1, Stderr: []byte("HTTP 502")}, nil
		}
		return gh.Run(ctx, args)
	})
	w.write(true, "")
	w.run(func(bg *background, _ func()) {
		waitUntil(t, "the start to fail", func() bool { return len(w.fake.opts.WorkflowStarts()) > 0 })
		if got := w.sessions(w.fake.opts.Store); len(got) != 0 {
			t.Errorf("sessions %v, want none", got)
		}
		if f := bg.starts.State().Lost["api"]; f.Ticket.Number != 4 || f.Err == nil {
			t.Errorf("the header is told of %+v", f)
		}
	})
	log, err := os.ReadFile(w.paths.Log())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(log), "ship couldn't start acme/api#4 in api: ") || !strings.Contains(string(log), "HTTP 502") {
		t.Errorf("focus.log doesn't have the failed start:\n%s", log)
	}
}

// TestTellLogsWhatWentWrong: every failure and warning of a start goes to
// focus.log, but not a ticket the developer dispatched first.
func TestTellLogsWhatWentWrong(t *testing.T) {
	var logged []string
	w := &workflowStarts{report: func(err error) { logged = append(logged, err.Error()) }}
	start := func(err error, warnings ...string) core.WorkflowStart {
		return core.WorkflowStart{Project: "api", Workflow: "ship", Ticket: tracker.TicketID{Repo: "acme/api", Number: 4}, Err: err,
			Dispatched: core.Dispatched{Warnings: warnings}}
	}
	for _, s := range []core.WorkflowStart{start(nil), start(fmt.Errorf("%w (s1)", core.ErrHasSession)), start(core.ErrTaken),
		start(errors.New("disk full")), start(nil, "fetch failed", "old base")} {
		w.tell(s)
	}
	want := []string{"ship couldn't start acme/api#4 in api: disk full", "ship, starting acme/api#4 in api: fetch failed",
		"ship, starting acme/api#4 in api: old base"}
	if !slices.Equal(logged, want) {
		t.Errorf("logged %q, want %q", logged, want)
	}
	if got := w.Take(); len(got) != 5 {
		t.Errorf("the TUI is told of %d starts, want 5", len(got))
	}
}

// TestTellLogsAnAgentThatCantRunOnce: it fails again every minute, so
// focus.log has it once for each workflow and project, until the reason
// changes or a start gets past the agent's check. A failure that may have used
// up a ticket is logged each time.
func TestTellLogsAnAgentThatCantRunOnce(t *testing.T) {
	var logged []string
	w := &workflowStarts{report: func(err error) { logged = append(logged, err.Error()) }}
	out := &core.AgentUnavailableError{Agent: "claude", Problems: []agent.Problem{{Message: "not logged in"}}}
	old := &core.AgentUnavailableError{Agent: "claude", Problems: []agent.Problem{{Message: "too old"}}}
	full := errors.New("disk full")
	starts := []struct {
		project string
		err     error
		logs    bool
	}{
		{"api", out, true},
		{"api", out, false},
		{"web", out, true},
		{"api", out, false},
		{"web", out, false},
		{"api", old, true},
		{"api", out, true},
		{"api", nil, false},
		{"api", out, true},
		{"web", out, false},
		{"api", core.ErrTaken, false}, // the agent was found fit before that
		{"api", out, true},
		{"api", full, true},
		{"api", full, true},
		{"api", out, true},
	}
	for i, c := range starts {
		logged = nil
		w.tell(core.WorkflowStart{Project: c.project, Workflow: "ship", Ticket: tracker.TicketID{Repo: "acme/api", Number: 4}, Err: c.err})
		if (len(logged) == 1) != c.logs || len(logged) > 1 {
			t.Errorf("start %d, in %s with %v: logged %q, want a line: %v", i, c.project, c.err, logged, c.logs)
		}
	}
	if got := w.Take(); len(got) != len(starts) {
		t.Errorf("the TUI is told of %d starts, want all %d", len(got), len(starts))
	}
}

// turnLogin is a login that answers each read with the next of errs, and then
// works.
type turnLogin struct{ errs []error }

func (l *turnLogin) Login(context.Context) (string, error) {
	if len(l.errs) == 0 {
		return "dev", nil
	}
	err := l.errs[0]
	l.errs = l.errs[1:]
	return "", err
}

// TestLoginFailureIsLoggedOnce: a login that can't be read is tried every
// minute, and focus.log has the failure again only when it changes.
func TestLoginFailureIsLoggedOnce(t *testing.T) {
	st, err := store.Open(context.Background(), filepath.Join(t.TempDir(), "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	offline, refused := errors.New("offline"), errors.New("refused")
	login := &turnLogin{errs: []error{offline, offline, offline, refused, refused}}
	var seconds atomic.Int64
	var logged []string // read only after Stop
	w := &workflowStarts{
		build: func() *core.Scheduler {
			return &core.Scheduler{Store: st, Login: login, Now: func() time.Time { return time.Unix(seconds.Load(), 0) }}
		},
		report: func(err error) { logged = append(logged, err.Error()) },
		kicked: make(chan struct{}, 1),
	}
	w.Start(context.Background())
	defer w.Stop()
	w.SetProjects([]config.Project{{Name: "api", Workflow: &config.Workflow{Name: "ship", AutoStart: true, MaxSessions: 1}}})
	// Most passes come within the minute, and read nothing.
	waitUntil(t, "the login", func() bool {
		seconds.Add(5)
		w.kick()
		return w.State().Login == "dev"
	})
	w.Stop()
	if len(logged) != 2 || !strings.Contains(logged[0], "offline") || !strings.Contains(logged[1], "refused") {
		t.Errorf("logged %q, want each reason once", logged)
	}
}

// TestTimePassStartsTheNext: with no refresh, no kick and no key, the poller's
// pass over the time notices a slot that was freed.
func TestTimePassStartsTheNext(t *testing.T) {
	w := newWorkflowApp(t)
	w.write(true, "")
	w.run(func(_ *background, _ func()) {
		w.waitSessions(w.fake.opts.Store, "#4 workflow working")
		w.finish(w.fake.opts.Store, 4)
		w.waitSessions(w.fake.opts.Store, "#4 workflow ready-for-review", "#3 workflow working")
	})
}

// TestAutoStartFollowsTheConfig: turned on, a workflow starts once the config
// is read again, without a restart; a config with a problem keeps the last
// good one; and turned off, it starts nothing more, and its session goes on.
func TestAutoStartFollowsTheConfig(t *testing.T) {
	w := newWorkflowApp(t)
	w.write(false, "")
	w.run(func(bg *background, reread func()) {
		st := w.fake.opts.Store
		waitUntil(t, "the backlog", func() bool {
			set, err := st.Backlog(context.Background(), "api")
			return err == nil && len(set.Tickets) == 4
		})
		bg.starts.kick()
		time.Sleep(aWhile)
		if got := w.sessions(st); len(got) != 0 {
			t.Fatalf("without auto_start: sessions %v", got)
		}

		w.write(true, "")
		reread()
		w.waitSessions(st, "#4 workflow working")

		w.write(false, "[[project]\n")
		reread()
		w.finish(st, 4)
		bg.starts.kick()
		w.waitSessions(st, "#4 workflow ready-for-review", "#3 workflow working")

		w.write(false, "")
		reread()
		w.finish(st, 4)
		bg.starts.kick()
		time.Sleep(aWhile)
		if got := w.sessions(st); !slices.Equal(got, []string{"#4 workflow ready-for-review", "#3 workflow working"}) {
			t.Errorf("turned off with a session at work: sessions %v", got)
		}
		w.finish(st, 3)
		bg.starts.kick()
		time.Sleep(aWhile)
		if got := w.sessions(st); len(got) != 2 {
			t.Errorf("turned off with a free slot: sessions %v", got)
		}
	})
}

// TestOtherCommandsStartNothing: with a ticket ready to take and a free slot,
// focus hook, status, open and doctor start no session.
func TestOtherCommandsStartNothing(t *testing.T) {
	w := newWorkflowApp(t)
	w.write(true, "")
	t.Setenv(SessionEnv, "s1")
	st, err := store.Open(context.Background(), w.paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.InsertSession(context.Background(), store.Session{ID: "s1", Project: "api", Repo: "acme/api", Agent: "claude",
		Origin: store.OriginWorkflow, Workflow: "ship", State: "ready-for-review", TicketNumber: 9}); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTickets(context.Background(), "api",
		[]store.Ticket{{Repo: "acme/api", Number: 2, Title: "Ticket 2", Author: "dev", State: "OPEN"}}, time.Now()); err != nil {
		t.Fatal(err)
	}
	(&fakeTerminal{}).use(w.a)
	for _, args := range [][]string{{"hook", "claude"}, {"hook", "tmux", "pane-died", "s1", "0", ""}, {"status"}, {"open", "s1"}, {"open"}, {"doctor"}} {
		w.a.stdin = strings.NewReader(payload(t, "stop.json"))
		w.a.run(args)
		time.Sleep(aWhile / 5)
		all, err := st.ActiveSessions(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		taken, err := st.TakenTickets(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if len(all) != 1 || len(taken) != 0 || w.host.count() != 0 {
			t.Errorf("focus %s: %d sessions, tickets %v taken, %d agents started; want only the one there was",
				strings.Join(args, " "), len(all), taken, w.host.count())
		}
	}
	if w.fake.calls != 0 {
		t.Error("a TUI ran")
	}
}

// TestDoctorNamesTheWorkflowsThatStart, and warns when the login can't be
// read, which doesn't fail doctor.
func TestDoctorNamesTheWorkflowsThatStart(t *testing.T) {
	w := newWorkflowApp(t)
	w.write(true, "")
	doctor := func() string {
		var out strings.Builder
		w.a.stdout = &out
		w.a.run([]string{"doctor"})
		return out.String()
	}
	if out := doctor(); !strings.Contains(out, "these workflows start the tickets dev created: ship in api, 1 at once") {
		t.Errorf("doctor doesn't name the workflow:\n%s", out)
	}
	gh := w.a.gh
	w.a.gh = ghcli.RunnerFunc(func(ctx context.Context, args []string) (ghcli.Result, error) {
		if args[0] == "api" {
			return ghcli.Result{ExitCode: 1, Stderr: []byte("HTTP 502")}, nil
		}
		return gh.Run(ctx, args)
	})
	if out := doctor(); !strings.Contains(out, "warning  "+core.CheckAutoStart) || !strings.Contains(out, "can't read your GitHub login") {
		t.Errorf("doctor doesn't warn about the login:\n%s", out)
	}
}
