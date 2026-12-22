package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// What focus hook claude prints for each answer (FINDINGS, Inputs for
// Phase 1), one line each.
const (
	printedAllow      = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}` + "\n"
	printedDenyNote   = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"use the staging DB"}}}` + "\n"
	printedDenyNoNote = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"The developer denied this from Focus."}}}` + "\n"
)

var drivers = core.Drivers{claude.Name: &claude.Driver{}}

// hookRun is how one focus hook run ended.
type hookRun struct {
	code           int
	stdout, stderr string
}

// holdInProcess runs focus hook claude in this process with a recorded
// payload, for session fs-1, and returns where its end arrives.
func holdInProcess(t *testing.T, file string, setup func(a *app)) <-chan hookRun {
	t.Helper()
	return holdAgent(t, claude.Name, file, setup)
}

// holdAgent is holdInProcess for focus hook <agent>.
func holdAgent(t *testing.T, agent, file string, setup func(a *app)) <-chan hookRun {
	t.Helper()
	a, stdout, stderr := testApp(agentPayload(t, agent, file))
	if setup != nil {
		setup(a)
	}
	done := make(chan hookRun, 1)
	go func() {
		code := a.run([]string{"hook", agent})
		done <- hookRun{code, stdout.String(), stderr.String()}
	}()
	return done
}

// waitHeld waits until session fs-1 holds n requests, and returns their IDs.
func (h *home) waitHeld(n int) []string {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	deadline := time.Now().Add(10 * time.Second)
	for {
		held, err := st.HeldRequests(context.Background(), "fs-1")
		if err != nil {
			h.t.Fatal(err)
		}
		// The hold inserts its row before it records the event and
		// recomputes, so wait for those too: the n-th request's event, and
		// the state it gives.
		evs, err := st.EventsSince(context.Background(), "fs-1", time.Time{})
		if err != nil {
			h.t.Fatal(err)
		}
		asked := 0
		for _, e := range evs {
			if e.Kind == core.KindName(rules.KindPermissionRequest) {
				asked++
			}
		}
		s, err := st.GetSession(context.Background(), "fs-1")
		if err != nil {
			h.t.Fatal(err)
		}
		recomputed := s.State == core.StateName(rules.Blocked) && s.Reason == core.ReasonName(rules.Permission)
		if len(held) >= n && asked >= n && recomputed {
			ids := make([]string, len(held))
			for i, r := range held {
				ids[i] = r.ID
			}
			return ids
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("%d requests held after 10s, want %d", len(held), n)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (h *home) request(id string) store.Request {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	r, err := st.GetRequest(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return r
}

func (h *home) answer(id string, allow bool, note string) error {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	_, err := core.Answer(context.Background(), st, drivers, id, allow, note, time.Now())
	return err
}

func (h *home) release() []string {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	ids, err := core.Release(context.Background(), st, drivers, "fs-1", time.Now())
	if err != nil {
		h.t.Fatal(err)
	}
	return ids
}

func ended(t *testing.T, done <-chan hookRun) hookRun {
	t.Helper()
	select {
	case r := <-done:
		return r
	case <-time.After(10 * time.Second):
		t.Fatal("focus hook claude did not exit within 10s")
	}
	return hookRun{}
}

// wantReleased checks a run that released its request: exit 0, no output,
// the row released, and a log line saying why.
func (h *home) wantReleased(r hookRun, id, why string) {
	h.t.Helper()
	if r.code != 0 || r.stdout != "" || r.stderr != "" {
		h.t.Errorf("exit %d, stdout %q, stderr %q; want 0 and no output, so the agent shows its own dialog", r.code, r.stdout, r.stderr)
	}
	if got := h.request(id).Status; got != store.RequestReleased {
		h.t.Errorf("request is %q, want released", got)
	}
	h.wantLogged(id, "outcome=released:"+why)
}

// wantLogged waits for the hook's last log line for request id to say
// what.
func (h *home) wantLogged(id, what string) {
	h.t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		lines := h.logLines()
		var mine []string
		for _, l := range lines {
			if strings.Contains(l, "request="+id+" ") {
				mine = append(mine, l)
			}
		}
		if len(mine) == 2 && strings.Contains(mine[1], what) {
			if !strings.Contains(mine[0], "event=PermissionRequest request="+id+` outcome=held state="Blocked: permission"`) {
				h.t.Errorf("first log line %q, want the hold", mine[0])
			}
			return
		}
		if time.Now().After(deadline) {
			h.t.Fatalf("log for %s: %q, want a held line, then one with %s", id, mine, what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func TestHookPermissionAnswers(t *testing.T) {
	cases := []struct {
		name    string
		allow   bool
		note    string
		printed string
		outcome string
	}{
		{"allow", true, "", printedAllow, "outcome=allow state=Working"},
		{"deny with a note", false, "use the staging DB", printedDenyNote, "outcome=deny state=Working"},
		{"deny without a note", false, "", printedDenyNoNote, "outcome=deny state=Working"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishPR))
			t.Setenv(SessionEnv, "fs-1")
			done := holdInProcess(t, "permission-request-bash.json", nil)
			id := h.waitHeld(1)[0]
			if !strings.HasPrefix(id, "focus-") {
				t.Errorf("request ID %q, want one Focus made", id)
			}
			w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Permission})
			if w.RequestID != id || w.Tool != "Bash" || !w.Held || !w.OtherChoices || len(w.ToolInput) == 0 {
				t.Errorf("waiting %+v, want the held Bash request, with its other choices", w)
			}
			select {
			case r := <-done:
				t.Fatalf("the hook ended before an answer: %+v", r)
			case <-time.After(300 * time.Millisecond):
			}

			if err := h.answer(id, c.allow, c.note); err != nil {
				t.Fatalf("Answer: %v", err)
			}
			r := ended(t, done)
			if r.code != 0 || r.stderr != "" {
				t.Errorf("exit %d, stderr %q", r.code, r.stderr)
			}
			if r.stdout != c.printed {
				t.Errorf("printed %q, want %q", r.stdout, c.printed)
			}
			wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Working})
			h.wantLogged(id, c.outcome)
		})
	}
}

func TestHookPermissionTwoHeldAtOnce(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	first := holdInProcess(t, "permission-request-bash.json", nil)
	h.waitHeld(1)
	second := holdInProcess(t, "permission-request-write.json", nil)
	ids := h.waitHeld(2)

	if err := h.answer(ids[1], false, "use the staging DB"); err != nil {
		t.Fatal(err)
	}
	if r := ended(t, second); r.code != 0 || r.stdout != printedDenyNote {
		t.Errorf("second: exit %d, printed %q", r.code, r.stdout)
	}
	select {
	case r := <-first:
		t.Fatalf("the first hook ended on the second's answer: %+v", r)
	case <-time.After(300 * time.Millisecond):
	}
	if w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Permission}); w.RequestID != ids[0] {
		t.Errorf("waiting on %q, want the first request still", w.RequestID)
	}
	if err := h.answer(ids[0], true, ""); err != nil {
		t.Fatal(err)
	}
	if r := ended(t, first); r.code != 0 || r.stdout != printedAllow {
		t.Errorf("first: exit %d, printed %q", r.code, r.stdout)
	}
	wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Working})
}

func TestHookPermissionReleasedOnAttach(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	done := holdInProcess(t, "permission-request-bash.json", nil)
	id := h.waitHeld(1)[0]
	if ids := h.release(); len(ids) != 1 || ids[0] != id {
		t.Fatalf("Release = %v, want %s", ids, id)
	}
	h.wantReleased(ended(t, done), id, core.ReleasedByFocus)
	if err := h.answer(id, true, ""); err == nil {
		t.Error("an answer after the release succeeded")
	}
}

func TestHookPermissionDeadline(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	start := time.Now()
	done := holdInProcess(t, "permission-request-bash.json", func(a *app) { a.holdDeadline = 500 * time.Millisecond })
	id := h.waitHeld(1)[0]
	r := ended(t, done)
	if took := time.Since(start); took < 500*time.Millisecond {
		t.Errorf("released after %v, before the deadline", took)
	}
	h.wantReleased(r, id, core.ReleasedDeadline)
	// The agent now shows its own dialog: the session still waits on the
	// permission, but the panel can no longer answer it.
	w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Permission})
	if w.Held || w.RequestID != id {
		t.Errorf("waiting %+v, want %s, not held", w, id)
	}
}

func TestHookPermissionDeadlineIsBeforeTheTimeout(t *testing.T) {
	a := newApp()
	if a.holdDeadline != 0 {
		t.Errorf("hold deadline %v set, want the agent's driver to give it", a.holdDeadline)
	}
	for name, seconds := range map[string]int{claude.Name: claude.PermissionTimeout, codex.Name: codex.PermissionTimeout} {
		timeout := time.Duration(seconds) * time.Second
		got, err := core.HoldDeadline(a.drivers(nil)[name], "PermissionRequest")
		if err != nil || got != timeout-5*time.Minute {
			t.Errorf("%s: hold deadline %v, %v; want 5 minutes before the hook's %v timeout", name, got, err, timeout)
		}
	}
}

func TestHookPermissionOutsideFocusIsNeverHeld(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	a, stdout, stderr := testApp(payload(t, "permission-request-bash.json"))
	start := time.Now()
	if code := a.run([]string{"hook", "claude"}); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if took := time.Since(start); took > 50*time.Millisecond {
		t.Errorf("took %v, want an exit at once", took)
	}
	if stdout.Len()+stderr.Len() != 0 {
		t.Errorf("printed %q %q", stdout, stderr)
	}
	st := h.open()
	defer st.Close()
	if held, _ := st.HeldRequests(context.Background(), "fs-1"); len(held) != 0 {
		t.Errorf("held %+v for a session Focus didn't start", held)
	}
}

// hookEnv is the environment for a focus hook claude process of session
// fs-1 in h.
func (h *home) hookEnv() []string {
	return append(environWithout(SessionEnv, "FOCUS_HOME"), "FOCUS_HOME="+h.dir, SessionEnv+"=fs-1")
}

// startHookProcess runs the built focus binary as Claude Code does, with a
// recorded payload, and returns it with its output and where its exit
// arrives.
func startHookProcess(t *testing.T, h *home, file string) (*exec.Cmd, *bytes.Buffer, *bytes.Buffer, <-chan struct{}) {
	t.Helper()
	cmd := exec.Command(focusBin, "hook", "claude")
	cmd.Env = h.hookEnv()
	cmd.Stdin = strings.NewReader(payload(t, file))
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			_ = cmd.Process.Kill()
			<-exited
		}
	})
	return cmd, &stdout, &stderr, exited
}

func waitExit(t *testing.T, exited <-chan struct{}) {
	t.Helper()
	select {
	case <-exited:
	case <-time.After(10 * time.Second):
		t.Fatal("focus hook claude did not exit within 10s")
	}
}

// TestHookPermissionHeldWithoutSpinning: the built binary holds a request
// for 2 seconds with no answer, using almost no CPU, then exits on a
// release.
func TestHookPermissionHeldWithoutSpinning(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	cmd, stdout, stderr, exited := startHookProcess(t, h, "permission-request-bash.json")
	id := h.waitHeld(1)[0]
	select {
	case <-exited:
		t.Fatalf("the hook exited with no answer: stdout %q, stderr %q", stdout, stderr)
	case <-time.After(2 * time.Second):
	}
	if got := h.request(id).Status; got != store.RequestHeld {
		t.Fatalf("request is %q after 2s, want held", got)
	}
	h.release()
	waitExit(t, exited)
	h.wantReleased(hookRun{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}, id, core.ReleasedByFocus)
	cpu := cmd.ProcessState.UserTime() + cmd.ProcessState.SystemTime()
	t.Logf("CPU for a 2s hold: %v", cpu)
	// Starting up and opening the store take some; a busy wait would take
	// most of the 2 seconds.
	if cpu > 400*time.Millisecond {
		t.Errorf("the hold used %v of CPU in 2s; it must wait on the counter, not spin", cpu)
	}
}

func TestHookPermissionReleasedOnASignal(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run(sig.String(), func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishPR))
			cmd, stdout, stderr, exited := startHookProcess(t, h, "permission-request-bash.json")
			id := h.waitHeld(1)[0]
			if err := cmd.Process.Signal(sig); err != nil {
				t.Fatal(err)
			}
			waitExit(t, exited)
			h.wantReleased(hookRun{cmd.ProcessState.ExitCode(), stdout.String(), stderr.String()}, id, core.ReleasedSignal)
		})
	}
}

// TestHookPermissionReleasedWhenTheAgentGoes: the agent that ran the hook
// is killed with SIGKILL, which signals no hook; the hook notices it was
// re-parented and releases.
func TestHookPermissionReleasedWhenTheAgentGoes(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	dir := t.TempDir()
	in, out, pidFile := filepath.Join(dir, "payload.json"), filepath.Join(dir, "out"), filepath.Join(dir, "pid")
	if err := os.WriteFile(in, []byte(payload(t, "permission-request-bash.json")), 0o600); err != nil {
		t.Fatal(err)
	}
	// The shell stands in for the agent: it runs the hook and waits.
	agent := exec.Command("/bin/sh", "-c", `"$0" hook claude <"$1" >"$2" 2>&1 & echo $! >"$3"; wait`, focusBin, in, out, pidFile)
	agent.Env = h.hookEnv()
	if err := agent.Start(); err != nil {
		t.Fatal(err)
	}
	id := h.waitHeld(1)[0]
	b, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(b)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = syscall.Kill(pid, syscall.SIGKILL) })

	if err := agent.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	_ = agent.Wait()
	gone := time.Now()
	h.wantLogged(id, "outcome=released:"+core.ReleasedParent)
	t.Logf("released %v after the agent was killed", time.Since(gone).Round(time.Millisecond))
	if got := h.request(id).Status; got != store.RequestReleased {
		t.Errorf("request is %q, want released", got)
	}
	// It exits: signal 0 finds no such process once it has.
	deadline := time.Now().Add(5 * time.Second)
	for syscall.Kill(pid, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatal("the hook was still running 5s after its release")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if b, err := os.ReadFile(out); err != nil || len(b) != 0 {
		t.Errorf("the hook printed %q (%v), want nothing", b, err)
	}
}
