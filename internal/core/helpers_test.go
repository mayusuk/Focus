package core

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

var ctx = context.Background()

// t0 is the tests' start time.
var t0 = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)

// clock is a test clock that each call moves on by a millisecond, so events
// recorded one after another have increasing times.
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: t0} }

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(time.Millisecond)
	return c.t
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// emptyDB is the file of a new focus.db with every migration applied and
// nothing in it. Nearly every test here opens a database of its own, and
// migrating each one is slow under -race, so the migrations run once and each
// test gets a copy. The store package's tests cover the migrations.
var emptyDB = sync.OnceValues(func() (db []byte, err error) {
	dir, err := os.MkdirTemp("", "focus-core-db-")
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, os.RemoveAll(dir)) }()
	path := filepath.Join(dir, "focus.db")
	s, err := store.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	// Closing the last connection moves the write-ahead log into the file, so
	// the file alone is the whole database.
	if err := s.Close(); err != nil {
		return nil, err
	}
	if fi, err := os.Stat(path + "-wal"); err == nil && fi.Size() > 0 {
		return nil, errors.New("closing the store left a write-ahead log")
	}
	return os.ReadFile(path)
})

// newStore opens an empty store of the test's own.
func newStore(t *testing.T) *store.Store {
	t.Helper()
	db, err := emptyDB()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "focus.db")
	if err := os.WriteFile(path, db, 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// sessionOrigin is the origin of the sessions the fixtures make, which
// TestSessionsOfBothOrigins changes. No test here runs in parallel.
var sessionOrigin = store.OriginFocus

// session is a session as dispatch would store it, before any event.
func session(id string, finish config.Finish) store.Session {
	return store.Session{
		ID: id, Project: "demo", RepoPath: "/src/demo", Repo: "acme/demo", Agent: "claude",
		WorktreePath: "/wt/demo/pr-7", Branch: "pr-#7", BaseBranch: "main", TmuxTarget: id,
		Finish: string(finish), Origin: sessionOrigin,
	}
}

func insert(t *testing.T, st *store.Store, s store.Session) {
	t.Helper()
	if _, err := st.InsertSession(ctx, s); err != nil {
		t.Fatal(err)
	}
}

// fakeDriver is a driver whose summary is fixed; nothing else is called.
type fakeDriver struct {
	agent.AgentDriver
	summary string
}

func (d fakeDriver) Summary(path string) (string, error) {
	if path == "" {
		return "", nil
	}
	return d.summary, nil
}

// fakeHeads stands in for workspace.Git's heads.
type fakeHeads struct {
	mu            sync.Mutex
	local, pushed string
	err           error
}

func (h *fakeHeads) set(local, pushed string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.local, h.pushed = local, pushed
}

func (h *fakeHeads) Heads(workspace.Worktree) (string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.local, h.pushed, h.err
}

func (h *fakeHeads) LocalHeads(workspace.Worktree) (string, string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.local, h.pushed, h.err
}

func (h *fakeHeads) PushedHead(workspace.Worktree) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.pushed, h.err
}

// fakeHost is a code host whose PRForBranch answers from a function.
type fakeHost struct {
	codehost.CodeHost
	mu    sync.Mutex
	calls int
	pr    func(ctx context.Context) (*codehost.PullRequest, error)
}

func (h *fakeHost) PRForBranch(ctx context.Context, repo config.GitHubRepo, branch string) (*codehost.PullRequest, error) {
	h.mu.Lock()
	h.calls++
	h.mu.Unlock()
	return h.pr(ctx)
}

func (h *fakeHost) Calls() int {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.calls
}

// countingSignal counts its checks and answers as told.
type countingSignal struct {
	mu    sync.Mutex
	calls int
	given bool
	err   error
}

func (c *countingSignal) Given(context.Context, store.Session) (bool, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.calls++
	return c.given, c.err
}

func (c *countingSignal) Calls() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.calls
}

// fixture is a store with one session and a Hook on it.
type fixture struct {
	t     *testing.T
	st    *store.Store
	clock *clock
	heads *fakeHeads
	host  *fakeHost
	hook  *Hook
	id    string
}

func newFixture(t *testing.T, finish config.Finish) *fixture {
	t.Helper()
	f := &fixture{t: t, st: newStore(t), clock: newClock(), heads: &fakeHeads{}, id: "fs-1"}
	f.host = &fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) { return nil, nil }}
	insert(t, f.st, session(f.id, finish))
	f.hook = &Hook{
		Store:   f.st,
		Drivers: Drivers{"claude": fakeDriver{summary: "Adds the store"}},
		Signals: map[config.Finish]FinishSignal{
			config.FinishPR:   &PRSignal{Host: f.host, Store: f.st, Timeout: 100 * time.Millisecond, Now: f.clock.Now},
			config.FinishPush: PushSignal{Heads: f.heads},
			config.FinishDone: DoneSignal{Store: f.st},
		},
		Heads: f.heads,
		Now:   f.clock.Now,
	}
	return f
}

// prompt records a prompt from Focus, as dispatch and follow-up do.
func (f *fixture) prompt() store.Session {
	f.t.Helper()
	s, err := Prompted(ctx, f.st, f.hook.Drivers, f.heads, f.id, f.clock.Now())
	if err != nil {
		f.t.Fatalf("Prompted: %v", err)
	}
	return s
}

// agent sends the hook an agent event and returns the result.
func (f *fixture) agent(e agent.Event) Result {
	f.t.Helper()
	res, err := f.hook.Agent(ctx, f.id, e)
	if err != nil {
		f.t.Fatalf("Agent(%s): %v", e.Hook, err)
	}
	return res
}

func (f *fixture) session() store.Session {
	f.t.Helper()
	s, err := f.st.GetSession(ctx, f.id)
	if err != nil {
		f.t.Fatal(err)
	}
	return s
}

// wantStatus checks the stored status and returns what it waits on.
func (f *fixture) wantStatus(want rules.Status) Waiting {
	f.t.Helper()
	s := f.session()
	got, ok := ParseStatus(s.State, s.Reason)
	if !ok || got != want {
		f.t.Fatalf("stored status %q %q, want %v", s.State, s.Reason, want)
	}
	w, err := ReadWaiting(s.Waiting)
	if err != nil {
		f.t.Fatalf("waiting %q: %v", s.Waiting, err)
	}
	return w
}

// Agent events as the Claude Code driver parses them.
func turnStarted(prompt string) agent.Event {
	return agent.Event{Hook: "UserPromptSubmit", Kind: rules.KindTurnStarted, Message: prompt, TranscriptPath: "/t/s.jsonl"}
}

func tool(name string) agent.Event {
	return agent.Event{Hook: "PreToolUse", Kind: rules.KindToolStarted, Tool: name, ToolInput: json.RawMessage(`{"command":"make"}`)}
}

func stop(msg string) agent.Event {
	return agent.Event{Hook: "Stop", Kind: rules.KindTurnEnded, Message: msg, TranscriptPath: "/t/s.jsonl"}
}

func permission(tool, id string) agent.Event {
	return agent.Event{Hook: "PermissionRequest", Kind: rules.KindPermissionRequest, Tool: tool, RequestID: id,
		ToolInput: json.RawMessage(`{"command":"rm -rf build"}`)}
}

func limit(k rules.LimitKind, msg string) agent.Event {
	return agent.Event{Hook: "StopFailure", Kind: rules.KindLimitOrLogin, Limit: k, Message: msg}
}

func sessionEnd() agent.Event {
	return agent.Event{Hook: "SessionEnd", Kind: rules.KindExit, Exit: rules.Exit{Kind: rules.ExitedClean}}
}

var (
	working   = rules.Status{State: rules.Working}
	ready     = rules.Status{State: rules.ReadyForReview}
	stopped   = rules.Status{State: rules.Stopped}
	failed    = rules.Status{State: rules.Failed}
	done      = rules.Status{State: rules.Done}
	question  = rules.Status{State: rules.Blocked, Reason: rules.Question}
	perm      = rules.Status{State: rules.Blocked, Reason: rules.Permission}
	limitOrIn = rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}
	unclear   = rules.Status{State: rules.Blocked, Reason: rules.Unclear}
)
