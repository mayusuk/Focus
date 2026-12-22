package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// focusSession is a session as dispatch stores it.
func focusSession(id string, finish config.Finish) store.Session {
	return store.Session{ID: id, Project: "demo", Repo: "acme/demo", Agent: "claude", Branch: "pr-#7",
		WorktreePath: "/nonexistent/worktree", TmuxTarget: id, Finish: string(finish)}
}

func wantStatus(t *testing.T, s store.Session, want rules.Status) core.Waiting {
	t.Helper()
	got, ok := core.ParseStatus(s.State, s.Reason)
	if !ok || got != want {
		t.Fatalf("stored status %q %q, want %v", s.State, s.Reason, want)
	}
	w, err := core.ReadWaiting(s.Waiting)
	if err != nil {
		t.Fatal(err)
	}
	return w
}

func TestHookOutsideFocusDoesNothing(t *testing.T) {
	h := newHome(t)
	for _, args := range [][]string{{"hook", "claude"}} {
		a, stdout, stderr := testApp("")
		a.stdin = failingReader{t}
		start := time.Now()
		if code := a.run(args); code != 0 {
			t.Errorf("%v: exit %d, want 0", args, code)
		}
		if took := time.Since(start); took > 50*time.Millisecond {
			t.Errorf("%v took %v, want under 50ms", args, took)
		}
		if stdout.Len()+stderr.Len() != 0 {
			t.Errorf("%v printed %q %q, want nothing", args, stdout, stderr)
		}
	}
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was created (%v); a hook outside Focus must write nothing", err)
	}
}

func TestHookForASessionFocusDoesNotKnow(t *testing.T) {
	for name, setup := range map[string]func(t *testing.T) *home{
		"no database": func(t *testing.T) *home { return newHome(t) },
		"no such row": func(t *testing.T) *home { return newHome(t, focusSession("other", config.FinishPR)) },
	} {
		t.Run(name, func(t *testing.T) {
			h := setup(t)
			t.Setenv(SessionEnv, "ghost")
			var before int64
			if _, err := os.Stat(h.db()); err == nil {
				before = h.changes()
			}
			for _, args := range [][]string{{"hook", "claude"}, {"hook", "tmux", "pane-died", "ghost", "1", ""}} {
				a, stdout, stderr := testApp(payload(t, "stop.json"))
				if code := a.run(args); code != 0 {
					t.Errorf("%v: exit %d, want 0", args, code)
				}
				if stdout.Len()+stderr.Len() != 0 {
					t.Errorf("%v printed %q %q, want nothing", args, stdout, stderr)
				}
			}
			if _, err := os.Stat(h.db()); err == nil {
				if after := h.changes(); after != before {
					t.Errorf("the store changed (%d to %d)", before, after)
				}
			} else if name != "no database" {
				t.Fatal(err)
			}
			if name == "no database" {
				if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
					t.Errorf("the data directory was created (%v)", err)
				}
			}
			if lines := h.logLines(); len(lines) != 0 {
				t.Errorf("log lines %q, want none", lines)
			}
		})
	}
}

func TestHookMalformedPayloadWritesNothing(t *testing.T) {
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "agent", "claude", "testdata", "hooks", "malformed-*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no malformed payloads found: %v", err)
	}
	inputs := map[string]string{"empty": "", "not JSON": "hello"}
	for _, f := range files {
		name := filepath.Base(f)
		// This one is malformed only when the caller names another event;
		// focus hook claude names none.
		if name == "malformed-wrong-event.json" {
			continue
		}
		inputs[name] = payload(t, name)
	}
	for name, in := range inputs {
		t.Run(name, func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishPR))
			t.Setenv(SessionEnv, "fs-1")
			before := h.changes()
			a, stdout, stderr := testApp(in)
			if code := a.run([]string{"hook", "claude"}); code != exitError {
				t.Errorf("exit %d, want %d (never 2, which Claude Code reads as block)", code, exitError)
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout %q, want nothing: Claude Code would read it as an answer", stdout)
			}
			if !strings.HasPrefix(stderr.String(), "focus hook claude: ") {
				t.Errorf("stderr %q, want the error", stderr)
			}
			if after := h.changes(); after != before {
				t.Errorf("the store changed (%d to %d)", before, after)
			}
			if evs := h.events("fs-1"); len(evs) != 0 {
				t.Errorf("events %v, want none", evs)
			}
			lines := h.logLines()
			if len(lines) != 1 || !strings.Contains(lines[0], "session=fs-1") || !strings.Contains(lines[0], "error=") {
				t.Errorf("log %q, want one line with the error", lines)
			}
		})
	}
}

func TestHookClaudeRecordsAndRecomputes(t *testing.T) {
	cases := []struct {
		file    string
		kind    string
		want    rules.Status
		waiting core.Waiting
	}{
		{"user-prompt-submit.json", "turn-started", rules.Status{State: rules.Working}, core.Waiting{}},
		{"pre-tool-use.json", "tool-started", rules.Status{State: rules.Working}, core.Waiting{}},
		{"stop.json", "turn-ended", rules.Status{State: rules.Blocked, Reason: rules.Question},
			core.Waiting{Question: "I've completed the refactoring. Here's a summary..."}},
		{"notification-idle-prompt.json", "idle-prompt", rules.Status{State: rules.Blocked, Reason: rules.Question},
			core.Waiting{Question: "Claude is waiting for your input"}},
		{"stop-failure-rate-limit.json", "limit-or-login", rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin},
			core.Waiting{Limit: "usage limit", Message: "API Error: Rate limit reached"}},
		{"stop-failure-authentication-failed.json", "limit-or-login", rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin},
			core.Waiting{Limit: "login expired", Message: "API Error: OAuth token has expired"}},
		{"session-end.json", "exit", rules.Status{State: rules.Stopped}, core.Waiting{}},
		{"unknown-event.json", core.KindOther, rules.Status{State: rules.Blocked, Reason: rules.Unclear},
			core.Waiting{Hint: core.HintUnknown}},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishDone))
			t.Setenv(SessionEnv, "fs-1")
			a, stdout, stderr := testApp(payload(t, c.file))
			if code := a.run([]string{"hook", "claude"}); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if stdout.Len()+stderr.Len() != 0 {
				t.Errorf("printed %q %q, want nothing", stdout, stderr)
			}
			evs := h.events("fs-1")
			if len(evs) == 0 || evs[0].Kind != c.kind || evs[0].Source != store.SourceAgent {
				t.Fatalf("events %+v, want first a %s from the agent", evs, c.kind)
			}
			w := wantStatus(t, h.session("fs-1"), c.want)
			if !reflect.DeepEqual(w, c.waiting) {
				t.Errorf("waiting %+v, want %+v", w, c.waiting)
			}
		})
	}
}

// fakeHost answers the pr signal from a function.
type fakeHost struct {
	codehost.CodeHost
	pr func(ctx context.Context) (*codehost.PullRequest, error)
}

func (f fakeHost) PRForBranch(ctx context.Context, _ config.GitHubRepo, _ string) (*codehost.PullRequest, error) {
	return f.pr(ctx)
}

func TestHookStopChecksThePRSignal(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	a, _, stderr := testApp(payload(t, "stop.json"))
	a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) {
		return &codehost.PullRequest{Number: 3, URL: "https://github.com/acme/demo/pull/3", State: codehost.Open, HeadSHA: "abc"}, nil
	}}
	if code := a.run([]string{"hook", "claude"}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	s := h.session("fs-1")
	wantStatus(t, s, rules.Status{State: rules.ReadyForReview})
	if s.PRNumber != 3 {
		t.Errorf("PR number %d, want 3", s.PRNumber)
	}
}

// TestHookWhenTheSessionIsRemovedMeanwhile: an agent stopped for a removal
// still sends its last event, and its session can go while the hook runs.
func TestHookWhenTheSessionIsRemovedMeanwhile(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	st, err := store.Open(context.Background(), h.db())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	a, stdout, stderr := testApp(payload(t, "stop.json"))
	a.codeHost = fakeHost{pr: func(ctx context.Context) (*codehost.PullRequest, error) {
		return nil, st.DeleteSession(ctx, "fs-1")
	}}
	if code := a.run([]string{"hook", "claude"}); code != 0 || stdout.Len()+stderr.Len() != 0 {
		t.Errorf("exit %d, printed %q %q; want 0 and nothing", code, stdout, stderr)
	}
	if evs, err := st.EventsSince(context.Background(), "fs-1", time.Time{}); err != nil || len(evs) != 0 {
		t.Errorf("events %v, %v; want none", evs, err)
	}
}

func TestHookStopWhenThePRCheckFails(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	a, _, stderr := testApp(payload(t, "stop.json"))
	a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) {
		return nil, fmt.Errorf("gh pr list: %w", codehost.ErrTimeout)
	}}
	if code := a.run([]string{"hook", "claude"}); code != 0 {
		t.Fatalf("exit %d, stderr %q: a failed check is no failed hook", code, stderr)
	}
	w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Unclear})
	if w.Hint != "couldn't check the pull request" {
		t.Errorf("hint %q", w.Hint)
	}
	lines := h.logLines()
	if len(lines) != 1 || !strings.Contains(lines[0], `problem="check the pr finish signal: gh pr list: timed out"`) {
		t.Errorf("log %q, want the failed check", lines)
	}
}

// A prompt the developer typed while attached reaches focus hook only as
// UserPromptSubmit. It takes a new prompt mark from the worktree's local
// refs (FR-041, US2.5).
func TestHookTypedPromptTakesAMark(t *testing.T) {
	wt := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		out, err := exec.Command("git", append([]string{"-C", wt, "-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...).CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	git("init", "--quiet", "--initial-branch=pr-#7")
	git("commit", "--quiet", "--allow-empty", "-m", "first")
	head := git("rev-parse", "HEAD")

	s := focusSession("fs-1", config.FinishPR)
	s.WorktreePath = wt
	old := time.Now().Add(-time.Hour).Truncate(time.Second)
	s.PromptMark = store.PromptMark{At: old, PushedHead: "earlier", LocalHead: "earlier"}
	h := newHome(t, s)
	t.Setenv(SessionEnv, "fs-1")
	a, _, stderr := testApp(payload(t, "user-prompt-submit.json"))
	if code := a.run([]string{"hook", "claude"}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	got := h.session("fs-1")
	if !got.PromptMark.At.After(old) || got.PromptMark.LocalHead != head || got.PromptMark.PushedHead != "" {
		t.Errorf("mark %+v, want a new one at %s with nothing pushed", got.PromptMark, head)
	}
	wantStatus(t, got, rules.Status{State: rules.Working})
	if lines := h.logLines(); len(lines) != 1 || strings.Contains(lines[0], "problem=") {
		t.Errorf("log %q, want one line with no problem", lines)
	}
}

func TestHookLogLine(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishDone))
	t.Setenv(SessionEnv, "fs-1")
	for _, file := range []string{"user-prompt-submit.json", "stop.json"} {
		a, _, _ := testApp(payload(t, file))
		if code := a.run([]string{"hook", "claude"}); code != 0 {
			t.Fatalf("%s: exit %d", file, code)
		}
	}
	lines := h.logLines()
	if len(lines) != 2 {
		t.Fatalf("log %q, want a line per run", lines)
	}
	for i, want := range []string{
		`hook claude session=fs-1 event=UserPromptSubmit state=Working took=`,
		`hook claude session=fs-1 event=Stop state="Blocked: question" took=`,
	} {
		stamp, rest, _ := strings.Cut(lines[i], " ")
		if _, err := time.Parse(time.RFC3339Nano, stamp); err != nil {
			t.Errorf("line %d starts %q, want a time: %v", i, stamp, err)
		}
		if !strings.HasPrefix(rest, want) {
			t.Errorf("line %d = %q, want it to start %q", i, rest, want)
		}
	}
	if info, err := os.Stat(h.log()); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("log file mode %v, %v; want 0600", info.Mode(), err)
	}
}

func TestHookPaneDied(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishDone))
	a, stdout, stderr := testApp("")
	var target string
	a.capture = func(tgt string, lines int) (string, error) {
		target = tgt
		return "working...\npanic: boom\n\n", nil
	}
	if code := a.run([]string{"hook", "tmux", "pane-died", "fs-1", "2", ""}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if stdout.Len()+stderr.Len() != 0 {
		t.Errorf("printed %q %q", stdout, stderr)
	}
	s := h.session("fs-1")
	if w := wantStatus(t, s, rules.Status{State: rules.Failed}); w.Exit != "exit status 2" {
		t.Errorf("exit %q", w.Exit)
	}
	if s.LastOutput != "working...\npanic: boom" || target != "fs-1" {
		t.Errorf("last output %q from %q", s.LastOutput, target)
	}
	if evs := h.events("fs-1"); len(evs) != 1 || evs[0].Source != store.SourceTmux || evs[0].Kind != "exit" {
		t.Errorf("events %+v, want one exit from tmux", evs)
	}
	if lines := h.logLines(); len(lines) != 1 || !strings.Contains(lines[0], "hook tmux session=fs-1 event=pane-died state=Failed") {
		t.Errorf("log %q", lines)
	}

	a, _, stderr = testApp("")
	if code := a.run([]string{"hook", "tmux", "pane-died", "fs-1", "three", ""}); code != exitError {
		t.Errorf("a bad status: exit %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "not a number") {
		t.Errorf("stderr %q", stderr)
	}
}

// ui returns the TUI's record, failing when there is none.
func (h *home) ui() store.UI {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	u, err := st.GetUI(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return u
}

// TestHookClientFocus: tmux's client-focus hooks record the TUI's front
// state, with source tmux, when the client's tty is the TUI's, and change
// nothing for another client (plan decision 8).
func TestHookClientFocus(t *testing.T) {
	h := newHome(t)
	st := h.open()
	if err := st.PutUI(context.Background(), store.UI{PID: 4242, TTY: "/dev/ttys003",
		Front: true, FrontSource: store.FrontFocusEvent}); err != nil {
		t.Fatal(err)
	}
	st.Close()

	hook := func(event, tty string) {
		t.Helper()
		a, stdout, stderr := testApp("")
		if code := a.run([]string{"hook", "tmux", event, tty}); code != 0 {
			t.Fatalf("%s %s: exit %d, stderr %q", event, tty, code, stderr)
		}
		if stdout.Len()+stderr.Len() != 0 {
			t.Errorf("%s %s printed %q %q, want nothing", event, tty, stdout, stderr)
		}
	}
	front := func(want bool, src store.FrontSource) {
		t.Helper()
		if u := h.ui(); u.Front != want || u.FrontSource != src || u.PID != 4242 || u.TTY != "/dev/ttys003" {
			t.Errorf("ui row = %+v, want front %v from %q", u, want, src)
		}
	}

	hook("client-focus-out", "/dev/ttys003")
	front(false, store.FrontTmux)
	hook("client-focus-in", "/dev/ttys003")
	front(true, store.FrontTmux)

	// The same state again, and another client's focus, write nothing.
	before := h.changes()
	hook("client-focus-in", "/dev/ttys003")
	hook("client-focus-out", "/dev/ttys009")
	front(true, store.FrontTmux)
	if after := h.changes(); after != before {
		t.Errorf("the store changed (%d to %d)", before, after)
	}

	lines := h.logLines()
	want := []string{
		"hook tmux event=client-focus-out tty=/dev/ttys003 outcome=behind",
		"hook tmux event=client-focus-in tty=/dev/ttys003 outcome=front",
		"hook tmux event=client-focus-in tty=/dev/ttys003 outcome=front,unchanged",
		"hook tmux event=client-focus-out tty=/dev/ttys009 outcome=other-client",
	}
	if len(lines) != len(want) {
		t.Fatalf("log %q, want %d lines", lines, len(want))
	}
	for i, w := range want {
		if !strings.Contains(lines[i], w) {
			t.Errorf("log line %d = %q, want %q", i, lines[i], w)
		}
	}

	// With no TUI, nothing is recorded.
	st = h.open()
	if _, err := st.ClearUI(context.Background(), 4242); err != nil {
		t.Fatal(err)
	}
	st.Close()
	before = h.changes()
	hook("client-focus-in", "/dev/ttys003")
	if after := h.changes(); after != before {
		t.Errorf("with no TUI, the store changed (%d to %d)", before, after)
	}
	if lines := h.logLines(); !strings.Contains(lines[len(lines)-1], "outcome=no-tui") {
		t.Errorf("last log line %q, want outcome=no-tui", lines[len(lines)-1])
	}
}

// TestHookClientFocusLate: a hook that started before the row's front state
// was recorded, as when it waited for the store while the developer detached,
// leaves the TUI's newer state alone.
func TestHookClientFocusLate(t *testing.T) {
	for _, src := range []store.FrontSource{store.FrontFocusEvent, store.FrontEditor} {
		t.Run(string(src), func(t *testing.T) {
			h := newHome(t)
			since := time.Now()
			st := h.open()
			if err := st.PutUI(context.Background(), store.UI{PID: 4242, TTY: "/dev/ttys003",
				FrontSource: src, FrontSince: since}); err != nil {
				t.Fatal(err)
			}
			st.Close()
			hook := func(started time.Time) {
				t.Helper()
				a, _, stderr := testApp("")
				a.now = func() time.Time { return started }
				if code := a.run([]string{"hook", "tmux", "client-focus-in", "/dev/ttys003"}); code != 0 {
					t.Fatalf("exit %d, stderr %q", code, stderr)
				}
			}

			before := h.changes()
			hook(since.Add(-time.Second))
			if u := h.ui(); u.Front || u.FrontSource != src {
				t.Errorf("a late hook replaced the newer state: ui row = %+v", u)
			}
			if after := h.changes(); after != before {
				t.Errorf("the store changed (%d to %d)", before, after)
			}
			if lines := h.logLines(); !strings.Contains(lines[len(lines)-1], "outcome=stale") {
				t.Errorf("last log line %q, want outcome=stale", lines[len(lines)-1])
			}

			// One that started after it is recorded.
			hook(since.Add(time.Second))
			if u := h.ui(); !u.Front || u.FrontSource != store.FrontTmux {
				t.Errorf("after a newer hook, ui row = %+v; want in front from tmux", u)
			}
		})
	}
}

// TestHookClientFocusWithNoDatabase: with no database the hook creates
// nothing, not even the data directory.
func TestHookClientFocusWithNoDatabase(t *testing.T) {
	h := newHome(t)
	a, stdout, stderr := testApp("")
	if code := a.run([]string{"hook", "tmux", "client-focus-in", "/dev/ttys003"}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if stdout.Len()+stderr.Len() != 0 {
		t.Errorf("printed %q %q, want nothing", stdout, stderr)
	}
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was created (%v)", err)
	}
}

func TestDone(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishDone))
	a, stdout, _ := testApp("")
	if code := a.run([]string{"done"}); code != 0 {
		t.Fatalf("outside Focus: exit %d", code)
	}
	if !strings.Contains(stdout.String(), "nothing to record") {
		t.Errorf("outside Focus: stdout %q, want it to say it does nothing here", stdout)
	}

	t.Setenv(SessionEnv, "ghost")
	a, stdout, _ = testApp("")
	if code := a.run([]string{"done"}); code != 0 || !strings.Contains(stdout.String(), "nothing to record") {
		t.Errorf("unknown session: exit %d, stdout %q", code, stdout)
	}

	t.Setenv(SessionEnv, "fs-1")
	for _, file := range []string{"user-prompt-submit.json", "", "stop.json"} {
		a, stdout, stderr := testApp(payload(t, cmpOr(file, "stop.json")))
		args := []string{"hook", "claude"}
		if file == "" {
			args = []string{"done"}
		}
		if code := a.run(args); code != 0 {
			t.Fatalf("%v: exit %d, stderr %q", args, code, stderr)
		}
		if file == "" && !strings.Contains(stdout.String(), "recorded") {
			t.Errorf("focus done: stdout %q", stdout)
		}
	}
	wantStatus(t, h.session("fs-1"), rules.Status{State: rules.ReadyForReview})
	var kinds []string
	for _, e := range h.events("fs-1") {
		kinds = append(kinds, e.Kind)
	}
	if want := []string{"turn-started", "agent-done", "turn-ended", "finish-signal"}; !slices.Equal(kinds, want) {
		t.Errorf("events %v, want %v", kinds, want)
	}
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// timeRuns runs the focus binary n times with env and stdin, and returns
// the median time.
func timeRuns(t *testing.T, n int, env []string, stdin string, args ...string) time.Duration {
	t.Helper()
	var times []time.Duration
	for i := 0; i < n; i++ {
		cmd := exec.Command(focusBin, args...)
		cmd.Env = env
		cmd.Stdin = strings.NewReader(stdin)
		start := time.Now()
		out, err := cmd.CombinedOutput()
		times = append(times, time.Since(start))
		if err != nil || len(out) != 0 {
			t.Fatalf("focus %v: %v, output %q", args, err, out)
		}
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	return times[len(times)/2]
}

func environWithout(keys ...string) []string {
	var env []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !slices.Contains(keys, k) {
			env = append(env, kv)
		}
	}
	return env
}

// outsideBudget is the most a median hook run for a session Focus didn't
// start may take: the hook-pipeline task's 50 ms on a developer's machine.
// CI (any non-empty CI variable, as GitHub Actions sets) gets 200 ms, for
// the reason statusBudget gives: the test times whole process launches on a
// shared runner beside other packages' tests, and took 50.98 ms there with
// no change to the code (#188). go test prints the logged median only with
// -v or on a failure, so a passing CI run doesn't show a slowdown that stays
// under 200 ms: a run without CI set, held to 50 ms, catches it.
func outsideBudget() time.Duration {
	if os.Getenv("CI") != "" {
		return 200 * time.Millisecond
	}
	return 50 * time.Millisecond
}

// TestOutsideBudget: 50 ms on a developer's machine, 200 ms only where the
// CI variable is set.
func TestOutsideBudget(t *testing.T) {
	for ci, want := range map[string]time.Duration{
		"":     50 * time.Millisecond,
		"true": 200 * time.Millisecond,
		"1":    200 * time.Millisecond,
	} {
		t.Setenv("CI", ci)
		if got := outsideBudget(); got != want {
			t.Errorf("CI=%q: outsideBudget() = %v, want %v", ci, got, want)
		}
	}
}

// TestHookBinaryOutsideFocusIsFast runs the built binary as Claude Code
// would for a session Focus didn't start: no output, nothing written, and
// within outsideBudget.
func TestHookBinaryOutsideFocusIsFast(t *testing.T) {
	h := newHome(t)
	env := append(environWithout(SessionEnv), "FOCUS_HOME="+h.dir)
	timeRuns(t, 1, env, payload(t, "stop.json"), "hook", "claude") // the first run of a new binary is slower on macOS
	took := timeRuns(t, 5, env, payload(t, "stop.json"), "hook", "claude")
	t.Logf("median run took %v", took)
	if budget := outsideBudget(); took > budget {
		t.Errorf("median run took %v, want under %v", took, budget)
	}
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was created (%v)", err)
	}
}

// hookBudget is the most a hook run for a Focus session may take, with no
// code host call: it must never slow the agent down.
const hookBudget = 500 * time.Millisecond

func TestHookBinaryTimeBudget(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishDone))
	env := append(environWithout(SessionEnv), "FOCUS_HOME="+h.dir, SessionEnv+"=fs-1")
	for _, file := range []string{"pre-tool-use.json", "stop.json"} {
		if took := timeRuns(t, 5, env, payload(t, file), "hook", "claude"); took > hookBudget {
			t.Errorf("%s: median run took %v, over the %v budget", file, took, hookBudget)
		}
	}
	// Ten from the agent, and the one finish check the first Stop made.
	var hooks []string
	for _, ev := range h.events("fs-1") {
		var d struct {
			Hook string `json:"hook"`
		}
		_ = json.Unmarshal(ev.Details, &d)
		hooks = append(hooks, ev.Source+":"+cmpOr(d.Hook, ev.Kind))
	}
	want := []string{"agent:PreToolUse", "agent:PreToolUse", "agent:PreToolUse", "agent:PreToolUse", "agent:PreToolUse",
		"agent:Stop", "focus:finish-check", "agent:Stop", "agent:Stop", "agent:Stop", "agent:Stop"}
	if !slices.Equal(hooks, want) {
		t.Errorf("events %v, want %v", hooks, want)
	}
}

// TestHookPaneDiedAfterAResume: the hook of a pane that Focus has replaced
// since, whose session's agent runs again, records nothing and logs why.
func TestHookPaneDiedAfterAResume(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishDone))
	a, _, stderr := testApp("")
	a.paneState = func(target string) core.PaneState {
		if target != "fs-1" {
			return core.PaneUnknown
		}
		return core.PaneRuns
	}
	if code := a.run([]string{"hook", "tmux", "pane-died", "fs-1", "2", ""}); code != 0 {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if evs := h.events("fs-1"); len(evs) != 0 {
		t.Errorf("events %+v, want none", evs)
	}
	if lines := h.logLines(); len(lines) != 1 || !strings.Contains(lines[0], "started again") {
		t.Errorf("log %q", lines)
	}
}

func TestParsePaneState(t *testing.T) {
	for out, want := range map[string]core.PaneState{
		"fs-1:0\n":  core.PaneRuns,
		"fs-1:1\n":  core.PaneDead,
		":\n":       core.PaneGone, // tmux's answer for a session that is gone
		"fs-12:0\n": core.PaneGone,
		"":          core.PaneUnknown,
	} {
		if got := parsePaneState("fs-1", out); got != want {
			t.Errorf("%q: %v, want %v", out, got, want)
		}
	}
}
