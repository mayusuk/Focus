package core

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// fakeTracker answers Get from its tickets.
type fakeTracker struct {
	mu      sync.Mutex
	tickets map[tracker.TicketID]tracker.Ticket
	err     error
	gets    int
}

func (f *fakeTracker) List(context.Context, config.Project) ([]tracker.Ticket, error) {
	return nil, errors.New("not used")
}

func (f *fakeTracker) Get(_ context.Context, _ config.Project, id tracker.TicketID) (tracker.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.gets++
	if f.err != nil {
		return tracker.Ticket{}, f.err
	}
	t, ok := f.tickets[id]
	if !ok {
		return tracker.Ticket{}, fmt.Errorf("no ticket %s", id)
	}
	return t, nil
}

// started is one SessionHost.Start call.
type started struct {
	id, dir string
	argv    []string
	env     map[string]string
}

// fakeSessionHost records its starts, and fails them when err is set, or
// errIn for the worktree's repo folder.
type fakeSessionHost struct {
	host.SessionHost
	mu     sync.Mutex
	starts []started
	err    error
	errIn  map[string]error
}

func (h *fakeSessionHost) Stop(host.Target) error { return nil }

func (h *fakeSessionHost) Where() string { return config.Host }

func (h *fakeSessionHost) Start(id, dir string, argv []string, env map[string]string) (host.Target, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starts = append(h.starts, started{id: id, dir: dir, argv: argv, env: env})
	if err := errors.Join(h.err, h.errIn[filepath.Base(filepath.Dir(dir))]); err != nil {
		return "", err
	}
	return host.Target(id), nil
}

// checkedDriver is Claude Code's driver with Check answered from status.
type checkedDriver struct {
	*claude.Driver
	status agent.AgentStatus
	checks int
}

func (d *checkedDriver) Check(context.Context) (agent.AgentStatus, error) {
	d.checks++
	return d.status, nil
}

func (d *checkedDriver) Summary(string) (string, error) { return "", nil }

var readyClaude = agent.AgentStatus{Installed: true, LoggedIn: true, HooksInstalled: true}

// dispatchFixture is a bare origin with one commit on main, the
// developer's checkout cloned from it, and a Dispatcher with fakes for the
// tracker, the host and the agent's Check, and real git for worktrees.
type dispatchFixture struct {
	t        *testing.T
	st       *store.Store
	clock    *clock
	tracker  *fakeTracker
	host     *fakeSessionHost
	driver   *checkedDriver
	d        *Dispatcher
	project  config.Project
	dev      string // the developer's checkout
	root     string // the worktrees folder
	mainHead string
	before   string // the checkout's snapshot before the test
	ids      int
}

const ticketBody = "The store should keep sessions.\n\nIt needs a schema."

func newDispatchFixture(t *testing.T) *dispatchFixture {
	t.Helper()
	isolateGit(t)
	tmp, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	origin := filepath.Join(tmp, "origin.git")
	f := &dispatchFixture{
		t:     t,
		st:    newStore(t),
		clock: newClock(),
		dev:   filepath.Join(tmp, "dev"),
		root:  filepath.Join(tmp, "focus-home", "worktrees"),
	}
	gitT(t, tmp, "init", "--quiet", "--bare", "--initial-branch=main", origin)
	gitT(t, tmp, "clone", "--quiet", origin, f.dev)
	if err := os.WriteFile(filepath.Join(f.dev, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitT(t, f.dev, "checkout", "--quiet", "-b", "main")
	gitT(t, f.dev, "add", ".")
	gitT(t, f.dev, "commit", "--quiet", "-m", "first")
	gitT(t, f.dev, "push", "--quiet", "origin", "main")
	f.mainHead = gitT(t, f.dev, "rev-parse", "HEAD")
	// The developer is busy on a branch of their own, with work not
	// committed, which no dispatch may touch.
	gitT(t, f.dev, "checkout", "--quiet", "-b", "my-work")
	if err := os.WriteFile(filepath.Join(f.dev, "notes.txt"), []byte("mine\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	f.before = checkoutSnapshot(t, f.dev)
	t.Cleanup(func() {
		if after := checkoutSnapshot(t, f.dev); after != f.before {
			t.Errorf("the developer's checkout changed (SC-006):\nbefore:\n%s\nafter:\n%s", f.before, after)
		}
	})

	f.project = config.Project{
		Name: "demo", Agent: claude.Name, Model: "sonnet", Workflow: config.DefaultWorkflow(),
		Repos: []config.Repo{{Path: f.dev, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "demo"}}},
	}
	f.tracker = &fakeTracker{tickets: map[tracker.TicketID]tracker.Ticket{
		{Repo: "acme/demo", Number: 7}: {
			Repo: "acme/demo", Number: 7, Title: "Add the store", Body: ticketBody,
			Comments: []tracker.Comment{
				{Author: "ana", Body: "Use SQLite."},
				{Author: "ben", Body: "In WAL mode, please."},
			},
		},
	}}
	f.host = &fakeSessionHost{}
	f.driver = &checkedDriver{Driver: &claude.Driver{Bin: "claude"}, status: readyClaude}
	f.d = &Dispatcher{
		Store:      f.st,
		Drivers:    Drivers{claude.Name: f.driver},
		Tracker:    f.tracker,
		Workspaces: workspace.New(f.root),
		Host:       f.host,
		FocusBin:   "/opt/focus/bin/focus",
		Now:        f.clock.Now,
		NewID: func() string {
			f.ids++
			return fmt.Sprintf("fs-%d", f.ids)
		},
		NewAgentSessionID: NewUUID,
	}
	return f
}

func (f *dispatchFixture) request() DispatchRequest {
	return DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 7}, Origin: sessionOrigin}
}

func (f *dispatchFixture) dispatch(req DispatchRequest) Dispatched {
	f.t.Helper()
	out, err := f.d.Dispatch(ctx, req)
	if err != nil {
		f.t.Fatalf("Dispatch: %v", err)
	}
	return out
}

func (f *dispatchFixture) sessions() []store.Session {
	f.t.Helper()
	ss, err := f.st.ProjectSessions(ctx, "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	return ss
}

// branches are the developer's repository's pr-# branches.
func (f *dispatchFixture) branches() []string {
	f.t.Helper()
	out := gitT(f.t, f.dev, "for-each-ref", "--format=%(refname:short)", "refs/heads/pr-#*")
	if out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// worktrees are the folders under the worktrees folder, as paths relative
// to it, three levels down: project, repo, branch.
func (f *dispatchFixture) worktrees() []string {
	f.t.Helper()
	matches, err := filepath.Glob(filepath.Join(f.root, "*", "*", "*"))
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, m := range matches {
		rel, _ := filepath.Rel(f.root, m)
		out = append(out, rel)
	}
	return out
}

// nothingCreated checks a refused dispatch left nothing behind.
func (f *dispatchFixture) nothingCreated() {
	f.t.Helper()
	if ss := f.sessions(); len(ss) != 0 {
		f.t.Errorf("sessions stored: %+v", ss)
	}
	if b := f.branches(); len(b) != 0 {
		f.t.Errorf("branches made: %v", b)
	}
	if w := f.worktrees(); len(w) != 0 {
		f.t.Errorf("worktrees made: %v", w)
	}
	if len(f.host.starts) != 0 {
		f.t.Errorf("host started %+v", f.host.starts)
	}
}

func TestDispatchStartsTheAgentInANewWorktree(t *testing.T) {
	f := newDispatchFixture(t)
	req := f.request()
	req.Note = "Keep it small."
	out := f.dispatch(req)
	s := out.Session

	wantPath := filepath.Join(f.root, "demo", "demo", "pr-7")
	if s.WorktreePath != wantPath {
		t.Errorf("worktree %q, want %q", s.WorktreePath, wantPath)
	}
	if got := gitT(t, wantPath, "rev-parse", "--abbrev-ref", "HEAD"); got != "pr-#7" {
		t.Errorf("worktree's branch %q, want pr-#7", got)
	}
	if got := gitT(t, wantPath, "rev-parse", "HEAD"); got != f.mainHead {
		t.Errorf("worktree starts at %s, want main's %s", got, f.mainHead)
	}

	if len(f.host.starts) != 1 {
		t.Fatalf("host starts: %+v", f.host.starts)
	}
	st := f.host.starts[0]
	if st.id != s.ID || st.dir != wantPath {
		t.Errorf("started %q in %q, want %q in %q", st.id, st.dir, s.ID, wantPath)
	}
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(s.AgentSessionID) {
		t.Errorf("agent session ID %q is not a UUID", s.AgentSessionID)
	}
	wantArgv := []string{"claude", "--session-id", s.AgentSessionID, "--model", "sonnet", "--"}
	if len(st.argv) != len(wantArgv)+1 || !slices.Equal(st.argv[:len(wantArgv)], wantArgv) {
		t.Fatalf("argv %q, want %q and the first prompt", st.argv, wantArgv)
	}
	prompt := st.argv[len(wantArgv)]
	assertInOrder(t, prompt, "acme/demo#7: Add the store", "The store should keep sessions.", "It needs a schema.",
		"@ana", "Use SQLite.", "@ben", "In WAL mode, please.", "Keep it small.")
	if !strings.Contains(prompt, `"Fixes #7"`) {
		t.Errorf("the first prompt is not the default workflow's:\n%s", prompt)
	}

	if st.env[SessionEnv] != s.ID {
		t.Errorf("FOCUS_SESSION=%q, want %q", st.env[SessionEnv], s.ID)
	}
	if !strings.HasPrefix(st.env["PATH"], "/opt/focus/bin"+string(os.PathListSeparator)) {
		t.Errorf("PATH=%q does not start with the focus binary's folder", st.env["PATH"])
	}

	want := store.Session{
		ID: s.ID, Project: "demo", RepoPath: f.dev, Repo: "acme/demo", TicketRepo: "acme/demo", TicketNumber: 7, TicketTitle: "Add the store",
		Agent: "claude", Model: "sonnet", AgentSessionID: s.AgentSessionID, Origin: "focus", Host: config.Host,
		TmuxTarget: s.ID, WorktreePath: wantPath, Branch: "pr-#7", BaseBranch: "main",
		State: "working", Finish: "pr",
	}
	got := s
	got.PromptMark, got.Created, got.Updated, got.StateSince = store.PromptMark{}, time.Time{}, time.Time{}, time.Time{}
	if fmt.Sprintf("%+v", got) != fmt.Sprintf("%+v", want) {
		t.Errorf("stored\n%+v\nwant\n%+v", got, want)
	}
	if s.PromptMark.At.IsZero() || s.PromptMark.LocalHead != f.mainHead || s.PromptMark.PushedHead != "" {
		t.Errorf("prompt mark %+v, want a time, main's head %s and nothing pushed", s.PromptMark, f.mainHead)
	}
	stored, err := f.st.GetSession(ctx, s.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !stored.Updated.Equal(s.Updated) {
		t.Errorf("returned updated %v, stored %v", s.Updated, stored.Updated)
	}
	stored.Updated, s.Updated = time.Time{}, time.Time{}
	if fmt.Sprintf("%+v", stored) != fmt.Sprintf("%+v", s) {
		t.Errorf("returned\n%+v\nbut stored\n%+v", s, stored)
	}

	evs, err := f.st.EventsSince(ctx, s.ID, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != "prompt" || evs[0].Source != store.SourceFocus {
		t.Fatalf("events %+v, want one prompt from Focus", evs)
	}
	if d := decode(evs)[0].Details; d.Message != prompt {
		t.Errorf("the prompt event keeps %q, want the first prompt", d.Message)
	}
	if len(out.Warnings) != 0 {
		t.Errorf("warnings %q", out.Warnings)
	}
	if strings.Contains(prompt, "spans several repositories") {
		t.Errorf("a dispatch into one repo has the group's paragraph:\n%s", prompt)
	}
	if out.GroupID != "" || len(out.Repos) != 1 || out.Repos[0].Session.ID != s.ID || out.Repos[0].Err != nil {
		t.Errorf("group %q, repos %+v; want no group and the one repo", out.GroupID, out.Repos)
	}
}

func TestDispatchCountsAsMidTurnFor30Seconds(t *testing.T) {
	f := newDispatchFixture(t)
	s := f.dispatch(f.request()).Session
	f.clock.Advance(29 * time.Second)
	got, err := Recompute(ctx, f.st, f.d.Drivers, s.ID, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "working" {
		t.Errorf("29 seconds after dispatch: %q %q, want working", got.State, got.Reason)
	}
	f.clock.Advance(2 * time.Second)
	got, err = Recompute(ctx, f.st, f.d.Drivers, s.ID, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	w, _ := ReadWaiting(got.Waiting)
	if got.State != "blocked" || got.Reason != "unclear" || w.Hint != HintNoHooks {
		t.Errorf("31 seconds after dispatch with no hook call: %q %q %+v, want Blocked: unclear, no hooks", got.State, got.Reason, w)
	}
}

func TestDispatchTakesThePickersAgentModelAndWorkflow(t *testing.T) {
	f := newDispatchFixture(t)
	wf := &config.Workflow{Name: "ship", Finish: config.FinishDone, MaxSessions: 1,
		Template: "Do {{ticket.repo}}#{{ticket.number}}.\n\n{{note}}\n\nWhen finished, run `focus done`.\n"}
	f.project.Workflow = wf
	req := f.request()
	req.Agent, req.Model = claude.Name, "opus"
	s := f.dispatch(req).Session
	if s.Model != "opus" || s.Finish != "done" {
		t.Errorf("model %q finish %q, want opus and done", s.Model, s.Finish)
	}
	argv := f.host.starts[0].argv
	if !slices.Contains(argv, "opus") {
		t.Errorf("argv %q has no opus", argv)
	}
	if got, want := argv[len(argv)-1], "Do acme/demo#7.\n\nWhen finished, run `focus done`.\n"; got != want {
		t.Errorf("first prompt %q, want %q", got, want)
	}
}

func TestDispatchWithoutModelUsesTheAgentsDefault(t *testing.T) {
	f := newDispatchFixture(t)
	f.project.Model = ""
	s := f.dispatch(f.request()).Session
	if s.Model != "" || slices.Contains(f.host.starts[0].argv, "--model") {
		t.Errorf("model %q, argv %q; want no model", s.Model, f.host.starts[0].argv)
	}
}

// TestDispatchKeepsTheProjectsModelForItsAgentOnly: the project's model is
// its agent's, so another agent picked without a model starts on its own
// default rather than on a model it may not have.
func TestDispatchKeepsTheProjectsModelForItsAgentOnly(t *testing.T) {
	f := newDispatchFixture(t)
	f.project.Agent = "codex"
	f.project.Model = "gpt-5"
	req := f.request()
	req.Agent = claude.Name
	s := f.dispatch(req).Session
	if s.Agent != claude.Name || s.Model != "" || slices.Contains(f.host.starts[0].argv, "--model") {
		t.Errorf("agent %q model %q, argv %q; want claude on its own default", s.Agent, s.Model, f.host.starts[0].argv)
	}
}

func TestUnavailable(t *testing.T) {
	for name, tc := range map[string]struct {
		status agent.AgentStatus
		want   bool
	}{
		"ready":                           {status: agent.AgentStatus{Installed: true, LoggedIn: true}},
		"missing":                         {status: agent.AgentStatus{Problems: []agent.Problem{{Area: agent.AreaInstall, Message: "no claude"}}}, want: true},
		"not installed, no problem named": {status: agent.AgentStatus{}, want: true},
		"logged out": {status: agent.AgentStatus{Installed: true,
			Problems: []agent.Problem{{Area: agent.AreaLogin, Message: "not logged in"}}}, want: true},
		"couldn't tell": {status: agent.AgentStatus{Installed: true,
			Problems: []agent.Problem{{Area: agent.AreaLogin, Message: "couldn't tell", Warning: true}}}},
		"no hooks": {status: agent.AgentStatus{Installed: true, LoggedIn: true,
			Problems: []agent.Problem{{Area: agent.AreaHooks, Message: "no hooks"}}}},
	} {
		t.Run(name, func(t *testing.T) {
			err := Unavailable(claude.Name, tc.status)
			var un *AgentUnavailableError
			if got := errors.As(err, &un); got != tc.want {
				t.Fatalf("Unavailable = %v, want refused %v", err, tc.want)
			}
			if tc.want && un.Agent != claude.Name {
				t.Errorf("agent %q, want claude", un.Agent)
			}
		})
	}
}

func TestDispatchRefusesAMissingOrLoggedOutAgent(t *testing.T) {
	for name, status := range map[string]agent.AgentStatus{
		"missing": {Problems: []agent.Problem{{Area: agent.AreaInstall,
			Message: "Claude Code is not installed (no `claude` on PATH)", Fix: "Install Claude Code"}}},
		"too old": {Installed: true, LoggedIn: true, Problems: []agent.Problem{{Area: agent.AreaInstall,
			Message: "Codex 0.123.0 is older than 0.124", Fix: "Upgrade Codex"}}},
		"logged out": {Installed: true, Problems: []agent.Problem{{Area: agent.AreaLogin,
			Message: "Claude Code is not logged in", Fix: "Run `claude` once and log in"}}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newDispatchFixture(t)
			f.driver.status = status
			_, err := f.d.Dispatch(ctx, f.request())
			var ue *AgentUnavailableError
			if !errors.As(err, &ue) {
				t.Fatalf("Dispatch: %v, want an AgentUnavailableError", err)
			}
			p := status.Problems[0]
			if !strings.Contains(err.Error(), p.Message) || !strings.Contains(err.Error(), p.Fix) {
				t.Errorf("error %q lacks %q or its fix %q", err, p.Message, p.Fix)
			}
			if f.tracker.gets != 0 {
				t.Errorf("the ticket was read %d times", f.tracker.gets)
			}
			f.nothingCreated()
		})
	}
}

func TestDispatchGoesAheadWhenFocusCantTellOrHooksAreMissing(t *testing.T) {
	f := newDispatchFixture(t)
	f.driver.status = agent.AgentStatus{Installed: true, Problems: []agent.Problem{
		{Area: agent.AreaLogin, Message: "Focus couldn't tell whether Claude Code is logged in", Warning: true},
		{Area: agent.AreaHooks, Message: "Focus's hooks are not all in settings.json"},
	}}
	f.dispatch(f.request())
	if len(f.sessions()) != 1 {
		t.Errorf("sessions %d, want 1", len(f.sessions()))
	}
}

func TestDispatchRefusesAnAgentWithoutADriver(t *testing.T) {
	f := newDispatchFixture(t)
	req := f.request()
	req.Agent = "codex"
	if _, err := f.d.Dispatch(ctx, req); err == nil || !strings.Contains(err.Error(), "Codex") {
		t.Errorf("Dispatch to codex: %v, want a refusal that names Codex", err)
	}
	f.nothingCreated()
}

func TestDispatchAgain(t *testing.T) {
	f := newDispatchFixture(t)
	first := f.dispatch(f.request()).Session

	_, err := f.d.Dispatch(ctx, f.request())
	if !errors.Is(err, ErrHasSession) {
		t.Fatalf("second Dispatch: %v, want ErrHasSession", err)
	}
	if !strings.Contains(err.Error(), "this ticket already has a session") {
		t.Errorf("error %q", err)
	}
	if n := len(f.sessions()); n != 1 {
		t.Errorf("sessions %d after a refused dispatch, want 1", n)
	}
	if b := f.branches(); !slices.Equal(b, []string{"pr-#7"}) {
		t.Errorf("branches %v after a refused dispatch", b)
	}

	req := f.request()
	req.Again = true
	second := f.dispatch(req).Session
	if second.ID == first.ID || second.AgentSessionID == first.AgentSessionID {
		t.Errorf("the second session reuses the first's IDs: %s %s", second.ID, second.AgentSessionID)
	}
	if second.Branch != "pr-#7-2" || second.WorktreePath != filepath.Join(f.root, "demo", "demo", "pr-7-2") {
		t.Errorf("second session on %q at %q, want pr-#7-2 at pr-7-2", second.Branch, second.WorktreePath)
	}
	if n := len(f.sessions()); n != 2 {
		t.Errorf("sessions %d, want 2", n)
	}
	if w := f.worktrees(); !slices.Equal(w, []string{"demo/demo/pr-7", "demo/demo/pr-7-2"}) {
		t.Errorf("worktrees %v", w)
	}
}

func TestDispatchIgnoresArchivedSessionsAndOtherTickets(t *testing.T) {
	f := newDispatchFixture(t)
	insert(t, f.st, store.Session{ID: "old", Project: "demo", Repo: "ACME/demo", TicketNumber: 7, Archived: true})
	insert(t, f.st, store.Session{ID: "other", Project: "demo", Repo: "acme/demo", TicketNumber: 8})
	insert(t, f.st, store.Session{ID: "elsewhere", Project: "demo", Repo: "acme/web", TicketNumber: 7})
	s := f.dispatch(f.request()).Session
	if s.Branch != "pr-#7" {
		t.Errorf("branch %q", s.Branch)
	}
	// The check compares repos without case, as GitHub does.
	insert(t, f.st, store.Session{ID: "upper", Project: "demo", Repo: "ACME/Demo", TicketNumber: 9})
	f.tracker.tickets[tracker.TicketID{Repo: "acme/demo", Number: 9}] = tracker.Ticket{Repo: "acme/demo", Number: 9, Title: "Nine"}
	req := f.request()
	req.Ticket.Number = 9
	if _, err := f.d.Dispatch(ctx, req); !errors.Is(err, ErrHasSession) {
		t.Errorf("Dispatch of a ticket with a session under another case: %v, want ErrHasSession", err)
	}
}

func TestDispatchStartFailureLeavesAFailedSessionAndTheWorktree(t *testing.T) {
	f := newDispatchFixture(t)
	f.host.err = errors.New("tmux: server exited unexpectedly")
	out, err := f.d.Dispatch(ctx, f.request())
	if err == nil || !strings.Contains(err.Error(), "server exited unexpectedly") {
		t.Fatalf("Dispatch: %v, want the host's error", err)
	}
	ss := f.sessions()
	if len(ss) != 1 {
		t.Fatalf("sessions %+v, want one", ss)
	}
	s := ss[0]
	if out.Session.ID != s.ID {
		t.Errorf("returned session %q, stored %q", out.Session.ID, s.ID)
	}
	if s.State != "failed" || !strings.Contains(s.LastOutput, "server exited unexpectedly") {
		t.Errorf("stored %q with last output %q, want failed with the error", s.State, s.LastOutput)
	}
	if w, _ := ReadWaiting(s.Waiting); w.Exit != "didn't start" {
		t.Errorf("waiting %+v, want exit \"didn't start\"", w)
	}
	if _, err := os.Stat(filepath.Join(s.WorktreePath, "README.md")); err != nil {
		t.Errorf("the worktree is gone: %v", err)
	}
	if b := f.branches(); !slices.Equal(b, []string{"pr-#7"}) {
		t.Errorf("branches %v, want pr-#7 kept", b)
	}
	// Failed stays Failed as time passes.
	f.clock.Advance(time.Minute)
	got, err := Recompute(ctx, f.st, f.d.Drivers, s.ID, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if st, _ := ParseStatus(got.State, got.Reason); st != (rules.Status{State: rules.Failed}) {
		t.Errorf("a minute later: %q %q", got.State, got.Reason)
	}
}

func TestDispatchFailuresBeforeTheWorktreeLeaveNothing(t *testing.T) {
	t.Run("ticket unreadable", func(t *testing.T) {
		f := newDispatchFixture(t)
		f.tracker.err = errors.New("gh: rate limited")
		if _, err := f.d.Dispatch(ctx, f.request()); err == nil || !strings.Contains(err.Error(), "rate limited") {
			t.Fatalf("Dispatch: %v", err)
		}
		f.nothingCreated()
	})
	t.Run("no repo for the ticket", func(t *testing.T) {
		f := newDispatchFixture(t)
		req := f.request()
		req.Ticket.Repo = "acme/web"
		if _, err := f.d.Dispatch(ctx, req); err == nil || !strings.Contains(err.Error(), "acme/web") {
			t.Fatalf("Dispatch: %v", err)
		}
		f.nothingCreated()
	})
	t.Run("base branch missing", func(t *testing.T) {
		f := newDispatchFixture(t)
		f.project.Repos[0].Base = "trunk"
		if _, err := f.d.Dispatch(ctx, f.request()); err == nil || !strings.Contains(err.Error(), "trunk") {
			t.Fatalf("Dispatch: %v", err)
		}
		f.nothingCreated()
	})
	t.Run("focus binary path not absolute", func(t *testing.T) {
		f := newDispatchFixture(t)
		f.d.FocusBin = "focus"
		if _, err := f.d.Dispatch(ctx, f.request()); err == nil {
			t.Fatal("Dispatch with a relative focus path succeeded")
		}
		f.nothingCreated()
	})
}

func TestDispatchToAChosenRepo(t *testing.T) {
	f := newDispatchFixture(t)
	req := f.request()
	req.Repos = f.project.Repos[:1]
	s := f.dispatch(req).Session
	if s.RepoPath != f.dev || s.Repo != "acme/demo" {
		t.Errorf("repo %q at %q", s.Repo, s.RepoPath)
	}
}

// TestDispatchAcrossRepos: a ticket dispatched into another repo is linked
// to its own repo's ticket, not to the work repo's ticket of that number
// (#93 F1, #95 F1).
func TestDispatchAcrossRepos(t *testing.T) {
	f := newDispatchFixture(t)
	f.project.Repos = append(f.project.Repos, config.Repo{Path: "/src/web", Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "web"}})
	f.tracker.tickets[tracker.TicketID{Repo: "acme/web", Number: 7}] = tracker.Ticket{Repo: "acme/web", Number: 7, Title: "Web's ticket"}
	req := f.request()
	req.Ticket = tracker.TicketID{Repo: "acme/web", Number: 7}
	req.Repos = f.project.Repos[:1] // acme/demo
	s := f.dispatch(req).Session
	if s.Repo != "acme/demo" || s.TicketRepo != "acme/web" || s.TicketNumber != 7 || s.TicketTitle != "Web's ticket" {
		t.Errorf("session repo %q, ticket %s#%d %q; want acme/demo, acme/web#7", s.Repo, s.TicketRepo, s.TicketNumber, s.TicketTitle)
	}

	// acme/web#7 has its session now, so it is refused without Again.
	if _, err := f.d.Dispatch(ctx, req); !errors.Is(err, ErrHasSession) {
		t.Errorf("dispatching acme/web#7 again: %v, want ErrHasSession", err)
	}
	// acme/demo#7 is another ticket, which has no session yet.
	other := f.dispatch(f.request()).Session
	if other.Repo != "acme/demo" || other.TicketRepo != "acme/demo" {
		t.Errorf("acme/demo#7's session: repo %q, ticket repo %q", other.Repo, other.TicketRepo)
	}
}

// TestDispatchNamesTheTicketFromTheWorkRepo: acme/web#7 worked on in acme/api
// is named in full, and is closed by the pull request only when no unarchived
// session works on it in a different repo (#132).
func TestDispatchNamesTheTicketFromTheWorkRepo(t *testing.T) {
	web := config.GitHubRepo{Owner: "acme", Name: "web"}
	api := config.GitHubRepo{Owner: "acme", Name: "api"}
	session := func(project, repo string, archived bool) *store.Session {
		return &store.Session{ID: "earlier", Project: project, Repo: repo, TicketRepo: "acme/web", TicketNumber: 7, Archived: archived}
	}
	otherTicket := session("demo", "acme/web", false)
	otherTicket.TicketNumber = 8
	for _, tt := range []struct {
		name    string
		repo    config.GitHubRepo // where the session works
		earlier *store.Session
		want    string
	}{
		{"its own repo", web, nil, "Fixes #7"},
		{"its own repo in another case", config.GitHubRepo{Owner: "acme", Name: "Web"}, nil, "Fixes #7"},
		{"another repo", api, nil, "Fixes acme/web#7"},
		{"a session in a different repo", api, session("demo", "acme/web", false), "Part of acme/web#7"},
		{"its own repo, a session in a different one", web, session("demo", "acme/api", false), "Part of #7"},
		{"a different repo's session in another project", api, session("side", "acme/web", false), "Part of acme/web#7"},
		{"a session in the same repo", api, session("demo", "acme/api", false), "Fixes acme/web#7"},
		{"a session in the same repo in another case", api, session("demo", "Acme/API", false), "Fixes acme/web#7"},
		{"an archived session in a different repo", api, session("demo", "acme/web", true), "Fixes acme/web#7"},
		{"another ticket's session in a different repo", api, otherTicket, "Fixes acme/web#7"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := newDispatchFixture(t)
			f.project.Repos[0].GitHub = tt.repo
			id := tracker.TicketID{Repo: "acme/web", Number: 7}
			f.tracker.tickets[id] = tracker.Ticket{Repo: "acme/web", Number: 7, Title: "Web's ticket"}
			if tt.earlier != nil {
				insert(t, f.st, *tt.earlier)
			}
			f.dispatch(DispatchRequest{Project: f.project, Ticket: id, Repos: f.project.Repos, Again: true})
			argv := f.host.starts[0].argv
			want := "Work on acme/web#7: Web's ticket\n\n" +
				"When done, commit, push the branch and open a draft PR whose body says \"" + tt.want + "\".\n"
			if got := argv[len(argv)-1]; got != want {
				t.Errorf("first prompt\n%s\nwant\n%s", got, want)
			}
		})
	}
}

// TestDispatchInAnotherProjectIsNotRefused: a ticket's session in one project
// doesn't refuse its dispatch in another.
func TestDispatchInAnotherProjectIsNotRefused(t *testing.T) {
	f := newDispatchFixture(t)
	insert(t, f.st, store.Session{ID: "side", Project: "side", Repo: "acme/demo", TicketNumber: 7})
	f.dispatch(f.request())
}

func TestPromptTakesANewMark(t *testing.T) {
	f := newDispatchFixture(t)
	s := f.dispatch(f.request()).Session
	gitT(t, s.WorktreePath, "commit", "--quiet", "--allow-empty", "-m", "work")
	head := gitT(t, s.WorktreePath, "rev-parse", "HEAD")
	f.clock.Advance(time.Minute)

	got, err := f.d.Prompt(ctx, s.ID, "Please add tests.")
	if err != nil {
		t.Fatal(err)
	}
	if !got.PromptMark.At.After(s.PromptMark.At) || got.PromptMark.LocalHead != head {
		t.Errorf("mark %+v, want a later one at %s", got.PromptMark, head)
	}
	if got.State != "working" {
		t.Errorf("state %q after a prompt, want working", got.State)
	}
	evs, err := f.st.EventsSince(ctx, s.ID, got.PromptMark.At)
	if err != nil {
		t.Fatal(err)
	}
	if len(evs) != 1 || evs[0].Kind != "prompt" || decode(evs)[0].Details.Message != "Please add tests." {
		t.Errorf("events since the mark %+v, want the prompt", evs)
	}
}

func TestNewIDs(t *testing.T) {
	seen := map[string]bool{}
	tmuxName := regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	uuid := regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-4[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`)
	for range 100 {
		id, u := NewSessionID(), NewUUID()
		if !tmuxName.MatchString(id) || !strings.HasPrefix(id, "fs-") || seen[id] {
			t.Errorf("session ID %q", id)
		}
		if !uuid.MatchString(u) || seen[u] {
			t.Errorf("UUID %q", u)
		}
		seen[id], seen[u] = true, true
	}
}

func TestAgentUnavailableErrorText(t *testing.T) {
	e := &AgentUnavailableError{Agent: "claude", Problems: []agent.Problem{
		{Message: "Claude Code is not installed", Fix: "Install it"},
		{Message: "Claude Code is not logged in"},
	}}
	want := "can't dispatch to Claude Code: Claude Code is not installed. Fix: Install it; Claude Code is not logged in"
	if e.Error() != want {
		t.Errorf("Error() = %q, want %q", e.Error(), want)
	}
	e.Resuming = true
	if want = strings.Replace(want, "dispatch to", "start", 1); e.Error() != want {
		t.Errorf("Error() for a resume = %q, want %q", e.Error(), want)
	}
}

// assertInOrder checks that s holds each part, in order.
func assertInOrder(t *testing.T, s string, parts ...string) {
	t.Helper()
	at := 0
	for _, p := range parts {
		i := strings.Index(s[at:], p)
		if i < 0 {
			t.Errorf("%q is missing, or out of order, in:\n%s", p, s)
			return
		}
		at += i + len(p)
	}
}

// isolateGit points git's global configuration at an empty file and gives
// it an identity, so the developer's gitconfig never changes a test.
func isolateGit(t *testing.T) {
	t.Helper()
	global := filepath.Join(t.TempDir(), "gitconfig")
	if err := os.WriteFile(global, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{
		"GIT_CONFIG_GLOBAL":   global,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Focus Test",
		"GIT_AUTHOR_EMAIL":    "test@example.com",
		"GIT_COMMITTER_NAME":  "Focus Test",
		"GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		t.Setenv(k, v)
	}
}

func gitT(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s%s", strings.Join(args, " "), err, out, errOut.String())
	}
	return strings.TrimSpace(string(out))
}

// checkoutSnapshot is what the developer sees of their checkout: its
// branch, head, status and every file outside .git with its content's hash.
func checkoutSnapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "branch %s\n", gitT(t, dir, "rev-parse", "--abbrev-ref", "HEAD"))
	fmt.Fprintf(&b, "head %s\n", gitT(t, dir, "rev-parse", "HEAD"))
	fmt.Fprintf(&b, "status\n%s\n", gitT(t, dir, "status", "--porcelain", "--untracked-files=all", "--ignored"))
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			if rel == ".git" {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, fmt.Sprintf("%s %x", rel, sha256.Sum256(data)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	b.WriteString(strings.Join(files, "\n"))
	return b.String()
}
