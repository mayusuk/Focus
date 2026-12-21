package main

import (
	"bytes"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

// detachWindow is the detach window the tests use, like detach_window_ms.
// Override with: go test -tags integration ./spikes/r2-ctrl-c-detach -args -detach-window=300ms
var detachWindow = flag.Duration("detach-window", 500*time.Millisecond, "detach window for the tmux tests")

const (
	ctrlC       = 0x03
	ctrlBracket = 0x1d
	// maxKeyLatency is how long a Ctrl-C may take to reach the agent through
	// tmux before a developer would notice. The tests log the real figure.
	maxKeyLatency = 150 * time.Millisecond
	waitLimit     = 5 * time.Second
)

func TestMain(m *testing.M) {
	// The test binary doubles as the fake agent inside the tmux pane.
	if os.Getenv(roleEnv) == roleFakeAgent {
		os.Exit(runFakeAgent(os.Stdin, os.Stdout, os.Getenv(stateEnv)))
	}
	os.Exit(m.Run())
}

func TestStateRoundTrip(t *testing.T) {
	want := agentState{SIGINT: 2, CtrlCBytes: 0, CtrlBracket: 1, Other: 7}
	got, err := parseState(want.String() + "\n")
	if err != nil {
		t.Fatal(err)
	}
	if got != want {
		t.Errorf("parseState(String()) = %+v, want %+v", got, want)
	}
	if _, err := parseState("garbage"); err == nil {
		t.Error("parseState(garbage) succeeded, want an error")
	}
}

func TestRenderConfig(t *testing.T) {
	conf, err := renderConfig(321, "/tmp/x/status.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"set -g prefix None",
		"set -g remain-on-exit on",
		"set -g repeat-time 321",
		`set -g status-right "#(sh '/tmp/x/status.sh')"`,
		`bind -r -n C-c send-keys C-c \; switch-client -T focus-ctrl-c`,
		"bind -r -T focus-ctrl-c C-c detach-client",
		"bind -n C-] detach-client",
	} {
		if !strings.Contains(conf, line+"\n") {
			t.Errorf("config lacks line %q", line)
		}
	}
	if strings.Contains(conf, "{{") {
		t.Error("config still holds template markers")
	}
	if _, err := newServer("unused", 0); err == nil {
		t.Error("newServer with a zero window succeeded, want an error")
	}
}

// TestEvidenceGoesToStepSummary checks that measurements reach the GitHub
// Actions job summary, where a passing run shows them without -v.
func TestEvidenceGoesToStepSummary(t *testing.T) {
	summary := filepath.Join(t.TempDir(), "summary.md")
	if err := os.WriteFile(summary, []byte("earlier\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	evidence(t, "Ctrl-C reached the agent in %v", 3*time.Millisecond)
	got, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	want := "earlier\n- R2 spike: TestEvidenceGoesToStepSummary: Ctrl-C reached the agent in 3ms\n"
	if string(got) != want {
		t.Errorf("summary = %q, want %q", got, want)
	}

	t.Setenv("GITHUB_STEP_SUMMARY", "")
	evidence(t, "not written anywhere") // must not panic or create a file
}

// TestFakeAgentOnPTY checks the fake agent and the pty helper without tmux:
// Ctrl-C is a SIGINT, Ctrl-] and other keys are bytes.
func TestFakeAgentOnPTY(t *testing.T) {
	master, slave := openTestPTY(t)
	statePath := filepath.Join(t.TempDir(), "agent.state")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(exe)
	cmd.Env = append(os.Environ(), roleEnv+"="+roleFakeAgent, stateEnv+"="+statePath)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	t.Cleanup(func() {
		cmd.Process.Kill()
		cmd.Wait()
	})
	go drain(master, &syncBuffer{})

	waitFor(t, "fake agent to start", func() bool { _, err := readState(statePath); return err == nil })
	write(t, master, ctrlC)
	waitFor(t, "one SIGINT", func() bool { st, _ := readState(statePath); return st.SIGINT == 1 })
	write(t, master, ctrlBracket, 'x')
	waitFor(t, "Ctrl-] and x as bytes", func() bool {
		st, _ := readState(statePath)
		return st == agentState{SIGINT: 1, CtrlBracket: 1, Other: 1}
	})
}

// One Ctrl-C reaches the agent at once, and the client stays attached.
func TestTmuxSingleCtrlCReachesAgent(t *testing.T) {
	w := *detachWindow
	h := newHarness(t, w)

	latency := h.pressCtrlCAndWait(1)
	evidence(t, "Ctrl-C reached the agent in %v", latency)
	if latency > maxKeyLatency {
		t.Errorf("Ctrl-C took %v to reach the agent, want at most %v", latency, maxKeyLatency)
	}
	time.Sleep(w + 200*time.Millisecond)
	h.requireAttached()
	h.requireState(agentState{SIGINT: 1})
}

// Two Ctrl-C within the window detach; the agent counts exactly one SIGINT,
// and the session is still alive.
func TestTmuxQuickDoubleCtrlCDetaches(t *testing.T) {
	w := *detachWindow
	h := newHarness(t, w)

	first := time.Now()
	h.pressCtrlCAndWait(1)
	time.Sleep(w/5 - time.Since(first))
	evidence(t, "second Ctrl-C %v after the first", time.Since(first).Round(time.Millisecond))
	h.press(ctrlC)
	h.requireDetached()
	time.Sleep(200 * time.Millisecond) // give a stray SIGINT time to arrive
	h.requireState(agentState{SIGINT: 1})
	h.requireSessionAlive()
}

// Two Ctrl-C further apart than the window both reach the agent, and so does
// a third after another slow gap; the client stays attached throughout.
func TestTmuxSlowCtrlCPressesReachAgent(t *testing.T) {
	w := *detachWindow
	h := newHarness(t, w)

	for n := 1; n <= 3; n++ {
		if n > 1 {
			time.Sleep(w + 300*time.Millisecond)
		}
		latency := h.pressCtrlCAndWait(n)
		evidence(t, "Ctrl-C %d reached the agent in %v", n, latency)
		h.requireAttached()
	}
	time.Sleep(w + 200*time.Millisecond)
	h.requireAttached()
	h.requireState(agentState{SIGINT: 3})
}

// Ctrl-] detaches, and the agent sees neither a SIGINT nor the 0x1d byte.
func TestTmuxCtrlBracketDetaches(t *testing.T) {
	h := newHarness(t, *detachWindow)

	h.press(ctrlBracket)
	h.requireDetached()
	time.Sleep(200 * time.Millisecond)
	h.requireState(agentState{})
	h.requireSessionAlive()
}

// Another key typed inside the window goes to the agent, not swallowed by the
// detach table, and a Ctrl-C after it starts a new window instead of detaching.
func TestTmuxOtherKeyAfterCtrlCReachesAgent(t *testing.T) {
	w := *detachWindow
	h := newHarness(t, w)

	h.pressCtrlCAndWait(1)
	h.press('x')
	h.waitState("x to reach the agent", func(st agentState) bool { return st.Other == 1 })
	h.pressCtrlCAndWait(2)
	time.Sleep(w + 200*time.Millisecond)
	h.requireAttached()
	h.requireState(agentState{SIGINT: 2, Other: 1})
}

// The window comes from the config: with 200 ms, presses 300 ms apart both
// reach the agent, which would detach with the 500 ms default, and presses
// 50 ms apart still detach.
//
// Nothing slow runs between the second and third presses: no polling for the
// SIGINT and no tmux fork, only a check that the client process is still
// running. On a loaded runner those could use up the 200 ms window, and the
// third press would then start a new window instead of detaching.
func TestTmuxDetachWindowIsConfigurable(t *testing.T) {
	const w = 200 * time.Millisecond
	const quickGap = 50 * time.Millisecond
	h := newHarness(t, w)

	h.pressCtrlCAndWait(1)
	time.Sleep(300 * time.Millisecond)
	second := time.Now()
	h.press(ctrlC)
	time.Sleep(quickGap - time.Since(second))
	h.requireClientRunning()
	gap := time.Since(second)
	h.press(ctrlC)
	evidence(t, "third Ctrl-C %v after the second", gap.Round(time.Millisecond))
	if gap >= w {
		t.Fatalf("third Ctrl-C was %v after the second, outside the %v window; the runner is too slow for this test", gap, w)
	}
	h.requireDetached()
	time.Sleep(200 * time.Millisecond) // give a stray SIGINT time to arrive
	h.requireState(agentState{SIGINT: 2})
	h.requireSessionAlive()
}

// harness is one private tmux server running the fake agent, with a tmux
// client attached through a pseudo-terminal, as a developer's terminal would be.
type harness struct {
	t         *testing.T
	srv       *server
	statePath string
	master    *os.File
	screen    *syncBuffer
	exited    chan struct{}
}

var socketSeq atomic.Int64

func newHarness(t *testing.T, window time.Duration) *harness {
	t.Helper()
	requireTmux(t)

	socket := fmt.Sprintf("focus-r2-test-%d-%d", os.Getpid(), socketSeq.Add(1))
	srv, err := newServer(socket, window)
	if err != nil {
		t.Fatal(err)
	}
	// Registered before the server starts, so it is killed even if setup fails.
	t.Cleanup(func() {
		if err := srv.kill(); err != nil {
			t.Errorf("killing tmux server %s: %v", socket, err)
		}
	})

	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	h := &harness{t: t, srv: srv, statePath: filepath.Join(srv.dir, "agent.state"), screen: &syncBuffer{}, exited: make(chan struct{})}
	if err := srv.startSession(sessionName, fakeAgentCommand(exe, h.statePath)); err != nil {
		t.Fatal(err)
	}
	h.waitState("the fake agent to start", func(agentState) bool { return true })

	master, slave := openTestPTY(t)
	h.master = master
	client := srv.command("attach-session", "-t", sessionName)
	client.Env = append(client.Env, "TERM=xterm-256color")
	client.Stdin, client.Stdout, client.Stderr = slave, slave, slave
	client.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	go drain(master, h.screen)
	go func() {
		client.Wait()
		close(h.exited)
	}()
	t.Cleanup(func() {
		select {
		case <-h.exited:
		default:
			client.Process.Kill()
			<-h.exited
		}
	})

	// Keys typed before the client puts its terminal in raw mode would signal
	// the client itself, so wait until the server lists it.
	waitFor(t, "the tmux client to attach", func() bool {
		c, err := srv.clients()
		return err == nil && len(c) == 1
	})
	return h
}

func (h *harness) press(keys ...byte) { write(h.t, h.master, keys...) }

// pressCtrlCAndWait presses Ctrl-C, waits for the agent's SIGINT count to
// reach n, and returns how long that took.
func (h *harness) pressCtrlCAndWait(n int) time.Duration {
	h.t.Helper()
	start := time.Now()
	h.press(ctrlC)
	h.waitState(fmt.Sprintf("SIGINT %d", n), func(st agentState) bool { return st.SIGINT >= n })
	return time.Since(start)
}

func (h *harness) state() agentState {
	h.t.Helper()
	st, err := readState(h.statePath)
	if err != nil {
		h.t.Fatalf("reading fake agent state: %v", err)
	}
	return st
}

func (h *harness) waitState(what string, ok func(agentState) bool) {
	h.t.Helper()
	deadline := time.Now().Add(waitLimit)
	for time.Now().Before(deadline) {
		if st, err := readState(h.statePath); err == nil && ok(st) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	st, err := readState(h.statePath)
	h.t.Fatalf("timed out waiting for %s; agent state %v (err %v)%s", what, st, err, h.screenTail())
}

func (h *harness) requireState(want agentState) {
	h.t.Helper()
	if got := h.state(); got != want {
		h.t.Fatalf("agent state = %v, want %v%s", got, want, h.screenTail())
	}
}

// requireClientRunning checks that the tmux client process has not exited,
// without asking the server, so it costs no fork and fits in a detach window.
func (h *harness) requireClientRunning() {
	h.t.Helper()
	select {
	case <-h.exited:
		st, _ := readState(h.statePath)
		h.t.Fatalf("tmux client exited, want it attached; agent state %v%s", st, h.screenTail())
	default:
	}
}

func (h *harness) requireAttached() {
	h.t.Helper()
	h.requireClientRunning()
	c, err := h.srv.clients()
	if err != nil || len(c) != 1 {
		h.t.Fatalf("server lists clients %q (err %v), want one%s", c, err, h.screenTail())
	}
}

func (h *harness) requireDetached() {
	h.t.Helper()
	select {
	case <-h.exited:
	case <-time.After(waitLimit):
		h.t.Fatalf("tmux client still attached; agent state %v%s", h.state(), h.screenTail())
	}
	// The server may take a moment to drop the client after the process exits.
	waitFor(h.t, "the server to drop the client", func() bool {
		c, err := h.srv.clients()
		return err == nil && len(c) == 0
	})
}

func (h *harness) requireSessionAlive() {
	h.t.Helper()
	alive, err := h.srv.sessionAlive(sessionName)
	if err != nil || !alive {
		h.t.Fatalf("session alive = %v (err %v), want the agent still running", alive, err)
	}
}

func (h *harness) screenTail() string {
	b := h.screen.Bytes()
	if len(b) > 600 {
		b = b[len(b)-600:]
	}
	return fmt.Sprintf("\nlast terminal output: %q", b)
}

// integrationOnly skips t unless the tests were built with -tags integration.
// The tests that call it drive real tmux on pseudo-terminals, which a
// sandboxed agent-loop run can't open. scripts/check.sh and CI build with the
// tag, and there a missing tmux or pseudo-terminal fails the test rather
// than skipping it, so a skip can't hide a broken spike.
func integrationOnly(t *testing.T) {
	t.Helper()
	if !integration {
		t.Skip("integration test: needs tmux and a pseudo-terminal; run it with -tags integration (scripts/check.sh)")
	}
}

func requireTmux(t *testing.T) {
	t.Helper()
	integrationOnly(t)
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux not on PATH")
	}
	out, _ := exec.Command(path, "-V").Output()
	version := fmt.Sprintf("using %s (%s)", strings.TrimSpace(string(out)), path)
	t.Log(version)
	versionOnce.Do(func() { appendSummary(version) })
}

var versionOnce sync.Once

// evidence logs a measurement and, in GitHub Actions, also writes it to the
// job summary. go test prints t.Logf output only with -v or for a failing
// test, so on a passing CI run the summary is where the tmux version and the
// timings show up (FINDINGS.md, Result).
func evidence(t *testing.T, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	t.Log(msg)
	appendSummary(t.Name() + ": " + msg)
}

// appendSummary adds a line to $GITHUB_STEP_SUMMARY when it is set.
func appendSummary(line string) {
	path := os.Getenv("GITHUB_STEP_SUMMARY")
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "- R2 spike: %s\n", line)
}

func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	integrationOnly(t)
	master, slave, err := openPTY()
	if err != nil {
		t.Fatalf("no pseudo-terminal: %v", err)
	}
	t.Cleanup(func() { master.Close() })
	if err := setWinsize(slave, 24, 80); err != nil {
		t.Fatal(err)
	}
	return master, slave
}

func write(t *testing.T, f *os.File, b ...byte) {
	t.Helper()
	if _, err := f.Write(b); err != nil {
		t.Fatalf("writing %q to the terminal: %v", b, err)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// drain copies a pty master's output into buf until the read fails.
func drain(master *os.File, buf *syncBuffer) {
	b := make([]byte, 4096)
	for {
		n, err := master.Read(b)
		buf.Write(b[:n])
		if err != nil {
			return
		}
	}
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.buf.Write(p)
}

func (s *syncBuffer) Bytes() []byte {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]byte(nil), s.buf.Bytes()...)
}
