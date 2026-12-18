package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const testPoll = 20 * time.Millisecond

func testEnv(dir string, hold time.Duration) func(string) string {
	return func(k string) string {
		switch k {
		case "FOCUS_SPIKE_DIR":
			return dir
		case "FOCUS_SPIKE_HOLD":
			return hold.String()
		case "FOCUS_SPIKE_POLL":
			return testPoll.String()
		}
		return ""
	}
}

type hookResult struct {
	code           int
	stdout, stderr string
	took           time.Duration
}

// startHook runs `hook <agent>` in the background with the payload on stdin.
func startHook(ctx context.Context, t *testing.T, dir, agent string, payload []byte, hold time.Duration) <-chan hookResult {
	t.Helper()
	ch := make(chan hookResult, 1)
	go func() {
		var stdout, stderr bytes.Buffer
		start := time.Now()
		code := run(ctx, []string{"hook", agent}, bytes.NewReader(payload), &stdout, &stderr, testEnv(dir, hold))
		ch <- hookResult{code, stdout.String(), stderr.String(), time.Since(start)}
	}()
	return ch
}

// waitHeld waits until a request is held for session and returns it.
func waitHeld(t *testing.T, s Store, session string) Pending {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p, err := s.PendingFor(session); err == nil {
			return p
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("no request held for %s", session)
	return Pending{}
}

func answer(t *testing.T, dir, session string, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := run(context.Background(), append([]string{"answer", session}, args...), strings.NewReader(""), &stdout, &stderr, testEnv(dir, time.Minute))
	return code, stdout.String(), stderr.String()
}

func assertNothingHeld(t *testing.T, s Store) {
	t.Helper()
	ps, err := s.ListPending()
	if err != nil {
		t.Fatal(err)
	}
	if len(ps) != 0 {
		t.Errorf("held requests left behind: %+v", ps)
	}
	answers, _ := filepath.Glob(filepath.Join(s.Dir, "answers", "*.json"))
	if len(answers) != 0 {
		t.Errorf("answers left behind: %v", answers)
	}
}

func decisionOf(t *testing.T, stdout string) permissionDecision {
	t.Helper()
	var out hookOutput
	if err := json.Unmarshal([]byte(stdout), &out); err != nil {
		t.Fatalf("stdout %q is not hook JSON: %v", stdout, err)
	}
	if out.HookSpecificOutput.HookEventName != "PermissionRequest" {
		t.Errorf("hookEventName = %q", out.HookSpecificOutput.HookEventName)
	}
	return out.HookSpecificOutput.Decision
}

// TestHookAnswers runs the whole hook for each agent and decision, answering
// only after several poll intervals have passed.
func TestHookAnswers(t *testing.T) {
	samples := map[string]string{
		"claude": "claude-permission-request.json",
		"codex":  "codex-permission-request.json",
	}
	cases := []struct {
		name     string
		args     []string
		behavior string
		message  string
	}{
		{"allow", []string{"allow"}, "allow", ""},
		{"deny with note", []string{"deny", "not", "on", "main"}, "deny", "not on main"},
		{"deny without note", []string{"deny"}, "deny", defaultDenyNote},
		{"release", []string{"release"}, "", ""},
	}
	for agent, file := range samples {
		for _, c := range cases {
			t.Run(agent+"/"+c.name, func(t *testing.T) {
				t.Parallel()
				dir := t.TempDir()
				s := Store{Dir: dir}
				payload := readTestdata(t, file)
				req, _ := ParseRequest(agent, payload)

				done := startHook(context.Background(), t, dir, agent, payload, time.Minute)
				p := waitHeld(t, s, req.SessionID)
				if p.Agent != agent || p.Tool != req.Tool || p.Summary != req.Summary() {
					t.Errorf("held %+v", p)
				}
				time.Sleep(3 * testPoll) // the answer comes late
				if code, _, stderr := answer(t, dir, req.SessionID, c.args...); code != 0 {
					t.Fatalf("answer exit %d: %s", code, stderr)
				}
				r := <-done
				if r.code != 0 {
					t.Fatalf("hook exit %d, stderr %q", r.code, r.stderr)
				}
				if r.took < 3*testPoll {
					t.Errorf("hook returned after %s, before the answer", r.took)
				}
				if c.behavior == "" {
					if r.stdout != "" {
						t.Errorf("release printed %q, want no output", r.stdout)
					}
				} else {
					d := decisionOf(t, r.stdout)
					if d.Behavior != c.behavior || d.Message != c.message {
						t.Errorf("decision = %+v, want %s %q", d, c.behavior, c.message)
					}
				}
				assertNothingHeld(t, s)
			})
		}
	}
}

func TestHookMalformedPayload(t *testing.T) {
	for _, file := range []string{"malformed-truncated.json", "malformed-wrong-event.json"} {
		t.Run(file, func(t *testing.T) {
			dir := t.TempDir()
			r := <-startHook(context.Background(), t, dir, "claude", readTestdata(t, file), time.Minute)
			if r.code == 0 {
				t.Fatal("exit 0, want non-zero")
			}
			if r.stdout != "" {
				t.Errorf("stdout = %q, want empty", r.stdout)
			}
			if !strings.HasPrefix(r.stderr, "r1-permission-hold: parse claude payload") || strings.Count(r.stderr, "\n") != 1 {
				t.Errorf("stderr = %q, want one clean error line", r.stderr)
			}
			assertNothingHeld(t, Store{Dir: dir})
			// The raw payload is still captured, for debugging a format change.
			if got, _ := filepath.Glob(filepath.Join(dir, "captured", "claude-*.json")); len(got) != 1 {
				t.Errorf("captured = %v, want one file", got)
			}
		})
	}
}

func TestHookDeadlineReleases(t *testing.T) {
	dir := t.TempDir()
	r := <-startHook(context.Background(), t, dir, "codex", readTestdata(t, "codex-permission-request.json"), 5*testPoll)
	if r.code != 0 || r.stdout != "" {
		t.Fatalf("exit %d stdout %q, want a silent exit 0 (release)", r.code, r.stdout)
	}
	if r.took < 5*testPoll {
		t.Errorf("released after %s, before the deadline", r.took)
	}
	assertNothingHeld(t, Store{Dir: dir})
	log, _ := os.ReadFile(filepath.Join(dir, "hook.log"))
	if !strings.Contains(string(log), "deadline after") {
		t.Errorf("hook.log = %q, want the deadline recorded", log)
	}
}

// TestHookCancelled is the agent being interrupted or exiting: the hook gets
// a signal (or loses its parent), releases and cleans up.
func TestHookCancelled(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	ctx, cancel := context.WithCancel(context.Background())
	done := startHook(ctx, t, dir, "claude", readTestdata(t, "claude-permission-request.json"), time.Minute)
	waitHeld(t, s, "abc123")
	cancel()
	select {
	case r := <-done:
		if r.code != 0 || r.stdout != "" {
			t.Errorf("exit %d stdout %q, want a silent exit 0", r.code, r.stdout)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("hook still running after cancel")
	}
	assertNothingHeld(t, s)
}

func TestAnswerAfterRelease(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	payload := readTestdata(t, "claude-permission-request.json")

	done := startHook(context.Background(), t, dir, "claude", payload, time.Minute)
	waitHeld(t, s, "abc123")
	if code, _, stderr := answer(t, dir, "abc123", "release"); code != 0 {
		t.Fatalf("release: %s", stderr)
	}
	<-done

	// A late allow, from a panel that had not caught up, must not be stored...
	code, _, stderr := answer(t, dir, "abc123", "allow")
	if code == 0 || !strings.Contains(stderr, ErrNoPending.Error()) {
		t.Fatalf("late allow: exit %d stderr %q, want a no-pending error", code, stderr)
	}
	assertNothingHeld(t, s)

	// ...so the session's next request waits for its own answer.
	next := startHook(context.Background(), t, dir, "claude", payload, 6*testPoll)
	r := <-next
	if r.stdout != "" {
		t.Errorf("next request was answered by the stale allow: %q", r.stdout)
	}
}

func TestWaitIgnoresAnswerToEarlierRequest(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	req, _ := ParseRequest("claude", readTestdata(t, "claude-permission-request.json"))
	old, err := s.Hold(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Answer(req.SessionID, Allow, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	// A new request for the session starts; the old answer is dropped.
	p, err := s.Hold(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	if p.ID == old.ID {
		t.Fatal("request IDs repeat")
	}
	if out := s.Wait(context.Background(), p, testPoll, 3*testPoll); out.Reason != "deadline" {
		t.Errorf("outcome = %+v, want a deadline release", out)
	}
	// Even if an old answer file is written later, it does not match.
	if err := writeJSON(s.answerPath(req.SessionID), Answer{RequestID: old.ID, Decision: Allow}); err != nil {
		t.Fatal(err)
	}
	if out := s.Wait(context.Background(), p, testPoll, 3*testPoll); out.Reason != "deadline" {
		t.Errorf("outcome = %+v, want a deadline release", out)
	}
}

func TestWaitAnswerAtDeadline(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	req, _ := ParseRequest("codex", readTestdata(t, "codex-permission-request.json"))
	p, _ := s.Hold(req, time.Now())
	if _, err := s.Answer(req.SessionID, Deny, "no", time.Now()); err != nil {
		t.Fatal(err)
	}
	// A poll interval longer than the hold: only the last look sees the answer.
	out := s.Wait(context.Background(), p, time.Hour, testPoll)
	if out.Decision != Deny || out.Note != "no" || out.Reason != "answered" {
		t.Errorf("outcome = %+v", out)
	}
}

func TestTwoSessionsHeldAtOnce(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	a := startHook(context.Background(), t, dir, "claude", readTestdata(t, "claude-permission-request.json"), time.Minute)
	b := startHook(context.Background(), t, dir, "codex", readTestdata(t, "codex-permission-request.json"), time.Minute)
	waitHeld(t, s, "abc123")
	waitHeld(t, s, "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33")

	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pending"}, nil, &stdout, &stderr, testEnv(dir, time.Minute)); code != 0 {
		t.Fatalf("pending: %s", stderr.String())
	}
	if !strings.Contains(stdout.String(), "Bash: rm -rf node_modules") || !strings.Contains(stdout.String(), "Bash: git push origin HEAD") {
		t.Errorf("pending = %q", stdout.String())
	}

	answer(t, dir, "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33", "deny")
	answer(t, dir, "abc123", "allow")
	var wg sync.WaitGroup
	for _, ch := range []<-chan hookResult{a, b} {
		wg.Add(1)
		go func() { defer wg.Done(); <-ch }()
	}
	wg.Wait()
	assertNothingHeld(t, s)
}

func TestRunUsage(t *testing.T) {
	dir := t.TempDir()
	cases := map[string]struct {
		args []string
		env  func(string) string
		code int
		want string
	}{
		"no args":        {nil, testEnv(dir, time.Minute), 2, "usage:"},
		"hook no agent":  {[]string{"hook"}, testEnv(dir, time.Minute), 2, "usage:"},
		"answer short":   {[]string{"answer", "s"}, testEnv(dir, time.Minute), 2, "usage:"},
		"bad decision":   {[]string{"answer", "s", "maybe"}, testEnv(dir, time.Minute), 2, "unknown decision"},
		"nothing held":   {[]string{"answer", "s", "allow"}, testEnv(dir, time.Minute), 1, "no held permission request"},
		"unknown agent":  {[]string{"hook", "gemini"}, testEnv(dir, time.Minute), 1, "unknown agent"},
		"bad hold value": {[]string{"pending"}, func(k string) string { return map[string]string{"FOCUS_SPIKE_HOLD": "soon"}[k] }, 2, "FOCUS_SPIKE_HOLD"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			var stdout, stderr bytes.Buffer
			code := run(context.Background(), c.args, strings.NewReader("{}"), &stdout, &stderr, c.env)
			if code != c.code || !strings.Contains(stderr.String(), c.want) {
				t.Errorf("exit %d stderr %q, want %d and %q", code, stderr.String(), c.code, c.want)
			}
		})
	}
}

func TestFileKey(t *testing.T) {
	if got := fileKey("../../etc/passwd"); strings.ContainsAny(got, "/") {
		t.Errorf("fileKey kept a path separator: %q", got)
	}
	if got := fileKey("abc-123_X.y"); got != "abc-123_X.y" {
		t.Errorf("fileKey changed a safe ID: %q", got)
	}
}
