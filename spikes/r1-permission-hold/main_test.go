package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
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
	return waitHeldN(t, s, session, 1)[0]
}

// waitHeldN waits until n requests are held for session and returns them.
func waitHeldN(t *testing.T, s Store, session string, n int) []Pending {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if ps, err := s.PendingFor(session); err == nil && len(ps) == n {
			return ps
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatalf("%d requests not held for %s", n, session)
	return nil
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
	s.Clear(old.ID) // the old hook exits
	// A new request for the session starts; the old answer does not match it.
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
	if err := writeJSON(s.answerPath(p.ID), Answer{RequestID: old.ID, Decision: Allow}); err != nil {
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

// TestTwoRequestsInOneSession is two permission requests held at once in the
// same session, as parallel tool calls or subagents make them. Each is held
// under its own request ID and gets its own answer; neither overwrites the
// other.
func TestTwoRequestsInOneSession(t *testing.T) {
	dir := t.TempDir()
	s := Store{Dir: dir}
	payload := readTestdata(t, "claude-permission-request.json")
	a := startHook(context.Background(), t, dir, "claude", payload, time.Minute)
	b := startHook(context.Background(), t, dir, "claude", payload, time.Minute)
	ps := waitHeldN(t, s, "abc123", 2)
	if ps[0].ID == ps[1].ID {
		t.Fatalf("both requests share ID %s", ps[0].ID)
	}

	// pending lists both, each with its request ID.
	var stdout, stderr bytes.Buffer
	if code := run(context.Background(), []string{"pending"}, nil, &stdout, &stderr, testEnv(dir, time.Minute)); code != 0 {
		t.Fatalf("pending: %s", stderr.String())
	}
	for _, p := range ps {
		if !strings.Contains(stdout.String(), p.ID+"\tabc123\tclaude\t") {
			t.Errorf("pending = %q, want a line for request %s", stdout.String(), p.ID)
		}
	}

	// Answering by session is ambiguous now, and answers neither.
	code, _, stderr2 := answer(t, dir, "abc123", "allow")
	if code != 1 || !strings.Contains(stderr2, "answer by request ID") || !strings.Contains(stderr2, ps[0].ID) || !strings.Contains(stderr2, ps[1].ID) {
		t.Errorf("answer by session: exit %d stderr %q, want an ambiguity error naming both IDs", code, stderr2)
	}

	// Answer each by request ID, with different decisions.
	if code, out, stderr := answer(t, dir, ps[0].ID, "deny", "first"); code != 0 || !strings.Contains(out, ps[0].ID) {
		t.Fatalf("deny %s: exit %d stdout %q stderr %q", ps[0].ID, code, out, stderr)
	}
	// One request left: the session alone names it again.
	waitHeld(t, s, "abc123")
	if code, _, stderr := answer(t, dir, "abc123", "allow"); code != 0 {
		t.Fatalf("allow by session: %s", stderr)
	}

	got := map[string]int{}
	for _, ch := range []<-chan hookResult{a, b} {
		r := <-ch
		if r.code != 0 {
			t.Fatalf("hook exit %d: %s", r.code, r.stderr)
		}
		d := decisionOf(t, r.stdout)
		got[d.Behavior+" "+d.Message]++
	}
	if got["deny first"] != 1 || got["allow "] != 1 {
		t.Errorf("decisions = %v, want one deny \"first\" and one allow", got)
	}
	assertNothingHeld(t, s)
}

func TestFindByRequestOrSession(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	req, _ := ParseRequest("codex", readTestdata(t, "codex-permission-request.json"))
	if _, err := s.Find(req.SessionID); !errors.Is(err, ErrNoPending) {
		t.Errorf("Find with nothing held: %v, want ErrNoPending", err)
	}
	p, err := s.Hold(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	for _, target := range []string{p.ID, req.SessionID} {
		if got, err := s.Find(target); err != nil || got.ID != p.ID {
			t.Errorf("Find(%q) = %+v, %v; want request %s", target, got, err, p.ID)
		}
	}
	if _, err := s.Hold(req, time.Now().Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Find(req.SessionID); !errors.Is(err, ErrAmbiguous) {
		t.Errorf("Find by session with two held: %v, want ErrAmbiguous", err)
	}
	if got, err := s.Find(p.ID); err != nil || got.ID != p.ID {
		t.Errorf("Find by request ID with two held = %+v, %v", got, err)
	}
	s.Clear(p.ID)
	if _, err := s.Find(p.ID); !errors.Is(err, ErrNoPending) {
		t.Errorf("Find cleared request: %v, want ErrNoPending", err)
	}
}

// TestSettle covers what Answer decides once its answer is written, for each
// way the hook can have moved on in the meantime.
func TestSettle(t *testing.T) {
	req, _ := ParseRequest("claude", readTestdata(t, "claude-permission-request.json"))
	cases := []struct {
		name string
		hook func(s Store, id string) // what the hook did after the answer was written
		want error
	}{
		{"still held", func(Store, string) {}, nil},
		// The hook's poll took the answer and it exited, before Answer looked.
		{"claimed and cleared", func(s Store, id string) {
			if _, ok := s.claim(id); !ok {
				t.Fatal("claim failed")
			}
			s.Clear(id)
		}, nil},
		// The hook gave up (deadline or cancel) but its last look took it.
		{"withdrawn then claimed", func(s Store, id string) {
			s.withdraw(id)
			if _, ok := s.claim(id); !ok {
				t.Fatal("claim failed")
			}
		}, nil},
		// The hook withdrew and has not looked again yet: Answer wins.
		{"withdrawn, not claimed", func(s Store, id string) { s.withdraw(id) }, ErrNoPending},
		// The hook gave up and cleaned up without ever seeing the answer.
		{"cleared, not claimed", func(s Store, id string) { s.Clear(id) }, ErrNoPending},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			s := Store{Dir: t.TempDir()}
			p, err := s.Hold(req, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			a := Answer{RequestID: p.ID, Decision: Allow, Answered: time.Now().UTC()}
			if err := writeJSON(s.answerPath(p.ID), a); err != nil {
				t.Fatal(err)
			}
			c.hook(s, p.ID)
			if err := s.settle(a); !errors.Is(err, c.want) {
				t.Fatalf("settle = %v, want %v", err, c.want)
			}
			if c.want != nil {
				if _, ok := s.claim(p.ID); ok {
					t.Error("a refused answer can still be claimed")
				}
			}
		})
	}

	// An older answer the hook took does not vouch for a newer one.
	s := Store{Dir: t.TempDir()}
	p, err := s.Hold(req, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	old := Answer{RequestID: p.ID, Decision: Deny, Answered: time.Now().UTC()}
	if err := writeJSON(s.answerPath(p.ID), old); err != nil {
		t.Fatal(err)
	}
	if _, ok := s.claim(p.ID); !ok {
		t.Fatal("claim failed")
	}
	s.Clear(p.ID)
	newer := Answer{RequestID: p.ID, Decision: Allow, Answered: old.Answered.Add(time.Second)}
	if err := s.settle(newer); !errors.Is(err, ErrNoPending) {
		t.Errorf("settle with only an older answer delivered = %v, want ErrNoPending", err)
	}
}

// TestClaimOrRefuse races the hook's last claim against Answer's refusal of
// one answer to a withdrawn request, with nothing in between to stagger them:
// exactly one must win. Each side learns the outcome from its own exclusive
// create, so neither depends on seeing the other's file operations land.
func TestClaimOrRefuse(t *testing.T) {
	req, _ := ParseRequest("claude", readTestdata(t, "claude-permission-request.json"))
	for i := 0; i < 200; i++ {
		s := Store{Dir: t.TempDir()}
		p, err := s.Hold(req, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		a := Answer{RequestID: p.ID, Decision: Allow, Answered: time.Now().UTC()}
		if err := writeJSON(s.answerPath(p.ID), a); err != nil {
			t.Fatal(err)
		}
		s.withdraw(p.ID)
		var claimed bool
		var serr error
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); _, claimed = s.claim(p.ID) }()
		go func() { defer wg.Done(); serr = s.settle(a) }()
		wg.Wait()
		if serr != nil && !errors.Is(serr, ErrNoPending) {
			t.Fatal(serr)
		}
		if claimed != (serr == nil) {
			t.Fatalf("run %d: claimed = %v but settle = %v", i, claimed, serr)
		}
		// Whoever won, the answer cannot be taken again.
		if _, ok := s.claim(p.ID); ok {
			t.Fatalf("run %d: the answer was claimed twice", i)
		}
	}
}

// TestAnswerAgreesWithHook races answers against hooks whose hold ends at
// about the same moment: Answer must succeed exactly when the hook delivers
// the answer, never report a delivered answer as failed or the reverse.
func TestAnswerAgreesWithHook(t *testing.T) {
	req, _ := ParseRequest("claude", readTestdata(t, "claude-permission-request.json"))
	for i := 0; i < 200; i++ {
		s := Store{Dir: t.TempDir()}
		p, err := s.Hold(req, time.Now())
		if err != nil {
			t.Fatal(err)
		}
		hold := time.Duration(i%10) * 100 * time.Microsecond
		done := make(chan Outcome, 1)
		go func() {
			defer s.Clear(p.ID)
			done <- s.Wait(context.Background(), p, 50*time.Microsecond, hold)
		}()
		time.Sleep(time.Duration(i%7) * 100 * time.Microsecond)
		_, aerr := s.Answer(p.ID, Allow, "", time.Now())
		if aerr != nil && !errors.Is(aerr, ErrNoPending) {
			t.Fatal(aerr)
		}
		out := <-done
		if delivered := out.Reason == "answered"; delivered != (aerr == nil) {
			t.Fatalf("run %d: hook outcome %+v but Answer returned %v", i, out, aerr)
		}
	}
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
