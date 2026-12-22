package main

import (
	"bytes"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
)

const waitLimit = 5 * time.Second

func TestMain(m *testing.M) {
	// The test binary doubles as the spike's main: the focus program in a
	// pty or a tmux pane, and the tmux hook command.
	if os.Getenv(asMainEnv) == "1" {
		os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

func TestLogRecordRoundTrip(t *testing.T) {
	at := time.Date(2026, 12, 17, 9, 30, 1, 123456789, time.UTC)
	r := logRecord{Time: at, Source: srcTmuxHook, Event: "client-focus-in", Detail: "/dev/ttys003\t%0\nx"}
	got, err := parseLogLine(r.String())
	if err != nil {
		t.Fatal(err)
	}
	if !got.Time.Equal(at) || got.Source != r.Source || got.Event != r.Event || got.Detail != "/dev/ttys003 %0 x" {
		t.Errorf("round trip = %+v", got)
	}
	for _, bad := range []string{"", "a\tb\tc", "yesterday\tprogram\tfocus\t"} {
		if _, err := parseLogLine(bad); err == nil {
			t.Errorf("parseLogLine(%q) succeeded", bad)
		}
	}

	path := filepath.Join(t.TempDir(), "log")
	l := newEventLog(path)
	l.add(srcProgram, "focus", "direct")
	l.add(srcProbe, "change", "in front: ours")
	recs, err := readLog(path)
	if err != nil || len(recs) != 2 || recs[0].Event != "focus" || recs[1].Source != srcProbe {
		t.Fatalf("readLog = %+v, %v", recs, err)
	}
}

func TestRenderConfig(t *testing.T) {
	conf, err := renderConfig("/tmp/r4/hook.sh")
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range []string{
		"set -g focus-events on",
		`set-hook -g client-focus-in  "run-shell -b \"sh '/tmp/r4/hook.sh' client-focus-in '#{client_name}' '#{pane_id}'\""`,
		`set-hook -g pane-focus-out   "run-shell -b \"sh '/tmp/r4/hook.sh' pane-focus-out '#{client_name}' '#{pane_id}'\""`,
	} {
		if !strings.Contains(conf, line+"\n") {
			t.Errorf("config lacks line %q", line)
		}
	}
	if strings.Contains(conf, "{{") {
		t.Error("config still holds template markers")
	}
	if _, err := renderConfig(`/tmp/it's/hook.sh`); err == nil {
		t.Error("renderConfig accepted a path with a quote")
	}
	if got, want := hookScript("/x/it's", "/l og"), `exec env FOCUS_R4_AS_MAIN=1 '/x/it'\''s' hooklog -log '/l og' "$@"`; !strings.Contains(got, want) {
		t.Errorf("hookScript = %q, want it to contain %q", got, want)
	}
}

func TestHookLogCommand(t *testing.T) {
	path := filepath.Join(t.TempDir(), "log")
	if code := dispatch([]string{"hooklog", "-log", path, "pane-focus-out", "/dev/ttys003", "%1"}, nil, os.Stdout, os.Stderr); code != 0 {
		t.Fatalf("hooklog exit %d", code)
	}
	recs, err := readLog(path)
	if err != nil || len(recs) != 1 || recs[0] != (logRecord{Time: recs[0].Time, Source: srcTmuxHook, Event: "pane-focus-out", Detail: "/dev/ttys003 %1"}) {
		t.Fatalf("log = %+v, %v", recs, err)
	}
	if code := dispatch([]string{"hooklog", "-log", path}, nil, os.Stdout, &bytes.Buffer{}); code == 0 {
		t.Error("hooklog without a hook name succeeded")
	}
}

// The tmux client writes to the writers dispatch was given, not to the
// process's own stdout and stderr (review finding F1).
func TestAttachUsesGivenWriters(t *testing.T) {
	srv := &server{socket: "unused", config: "/unused.conf"}
	var stdout, stderr bytes.Buffer
	cmd := srv.attach(sessionName, os.Stdin, &stdout, &stderr)
	if cmd.Stdin != os.Stdin || cmd.Stdout != &stdout || cmd.Stderr != &stderr {
		t.Errorf("attach wired stdin %v, stdout %v, stderr %v; want the ones passed in", cmd.Stdin, cmd.Stdout, cmd.Stderr)
	}
	if got, want := strings.Join(cmd.Args[1:], " "), "-L unused -f /unused.conf attach-session -t "+sessionName; got != want {
		t.Errorf("attach args = %q, want %q", got, want)
	}
}

// stop must end a process and what it started within a bounded time, so a
// stuck process fails the test instead of hanging the run.
func TestPTYProcessStopKillsTheGroup(t *testing.T) {
	cmd := exec.Command("/bin/sh", "-c", `sleep 60 & echo "child $!"; wait`)
	p := startOnPTY(t, cmd, false)
	var child int
	waitFor(t, "the shell to start its child", func() bool {
		_, after, ok := strings.Cut(string(p.screen.Bytes()), "child ")
		if !ok {
			return false
		}
		n, err := strconv.Atoi(strings.TrimSpace(strings.SplitN(after, "\n", 2)[0]))
		child = n
		return err == nil
	})
	start := time.Now()
	p.stop(t)
	if !p.exitedWithin(0) {
		t.Fatal("stop returned with the shell still running")
	}
	if took := time.Since(start); took > waitLimit {
		t.Errorf("stop took %v, want at most %v", took, waitLimit)
	}
	waitFor(t, "the shell's child to be killed with its group", func() bool {
		return syscall.Kill(child, 0) == syscall.ESRCH
	})
}

// exitedWithin(0) must report a process that has exited, every time. A
// zero-length timer is ready at once, so a select between it and done picks
// either at random; that made TestPTYProcessStopKillsTheGroup fail about
// half the time (review finding F2).
func TestExitedWithinZeroAfterExit(t *testing.T) {
	p := &ptyProcess{done: make(chan struct{})}
	if p.exitedWithin(0) {
		t.Fatal("exitedWithin(0) = true for a process still running")
	}
	close(p.done)
	for i := 0; i < 1000; i++ {
		if !p.exitedWithin(0) {
			t.Fatalf("exitedWithin(0) = false for an exited process (try %d)", i+1)
		}
	}
}

// TestEvidenceGoesToStepSummary checks that results reach the GitHub Actions
// job summary, where a passing run shows them without -v (review finding F3
// on #18: FINDINGS.md deferred to a CI log that never printed them).
func TestEvidenceGoesToStepSummary(t *testing.T) {
	summary := filepath.Join(t.TempDir(), "summary.md")
	if err := os.WriteFile(summary, []byte("earlier\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	evidence(t, "focus-%s: hook %s fired: %v", "out", "pane-focus-out", true)
	got, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	want := "earlier\n- R4 spike: TestEvidenceGoesToStepSummary: focus-out: hook pane-focus-out fired: true\n"
	if string(got) != want {
		t.Errorf("summary = %q, want %q", got, want)
	}

	t.Setenv("GITHUB_STEP_SUMMARY", "")
	evidence(t, "not written anywhere") // must not panic
	if got2, _ := os.ReadFile(summary); string(got2) != want {
		t.Errorf("summary changed with GITHUB_STEP_SUMMARY empty: %q", got2)
	}
}

// TestEvidenceOnceWritesTheSummaryOnce checks that a value logged in every
// run of a test reaches the job summary only once (review finding F1 on #35:
// with -count=5 the tmux version was listed six times on a PR's summary).
func TestEvidenceOnceWritesTheSummaryOnce(t *testing.T) {
	summary := filepath.Join(t.TempDir(), "summary.md")
	t.Setenv("GITHUB_STEP_SUMMARY", summary)
	var once sync.Once
	evidenceOnce(t, &once, "tmux: %s", "tmux 3.5a (/opt/homebrew/bin/tmux)")
	evidenceOnce(t, &once, "tmux: %s", "tmux 3.5a (/opt/homebrew/bin/tmux)")
	got, err := os.ReadFile(summary)
	if err != nil {
		t.Fatal(err)
	}
	want := "- R4 spike: TestEvidenceOnceWritesTheSummaryOnce: tmux: tmux 3.5a (/opt/homebrew/bin/tmux)\n"
	if string(got) != want {
		t.Errorf("summary = %q, want %q", got, want)
	}

	// With the summary unset, a once's first use writes nothing.
	var other sync.Once
	t.Setenv("GITHUB_STEP_SUMMARY", "")
	evidenceOnce(t, &other, "not written anywhere") // must not panic
	if got2, _ := os.ReadFile(summary); string(got2) != want {
		t.Errorf("summary changed with GITHUB_STEP_SUMMARY empty: %q", got2)
	}
}

func TestProgramCommandLeavesOutEmptyValues(t *testing.T) {
	got := strings.Join(programCommand("/bin/r4", "/l", "", "iTerm.app", "", time.Second, true), " ")
	want := "env FOCUS_R4_AS_MAIN=1 /bin/r4 program -log /l -label tmux -term-program iTerm.app -probe-every 1s -ask-tab"
	if got != want {
		t.Errorf("programCommand = %q, want %q", got, want)
	}
}

// TestProgramOnPTY runs the focus program on a pseudo-terminal, the way a
// terminal window runs it, and plays the terminal: it checks that the program
// turns focus reporting on and asks whether the mode is known, sends the
// reports a terminal would send, and checks the log.
func TestProgramOnPTY(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "events.log")
	cmd := exec.Command(testExe(t), "direct", "-log", logPath, "-term-program", "Apple_Terminal")
	cmd.Env = append(os.Environ(), asMainEnv+"=1")
	// The program needs a terminal on its stdin, not a controlling one, so
	// it gets its own process group rather than a session.
	p := startOnPTY(t, cmd, false)
	master, screen := p.master, p.screen

	waitFor(t, "the program to turn on focus reporting", func() bool {
		return bytes.Contains(screen.Bytes(), []byte(enableFocusReporting+requestFocusMode))
	})
	write(t, master, "\x1b[?1004;2$y") // a terminal that knows the mode
	waitLog(t, logPath, srcProgram, "mode-report")
	start := time.Now()
	write(t, master, focusOut)
	waitLog(t, logPath, srcProgram, "blur")
	evidence(t, "blur logged %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	write(t, master, "x"+focusIn)
	waitLog(t, logPath, srcProgram, "focus")
	waitFor(t, "the screen to show IN FRONT", func() bool { return bytes.Contains(screen.Bytes(), []byte("IN FRONT")) })
	write(t, master, "q")
	if !p.exitedWithin(waitLimit) {
		t.Fatalf("program did not quit on q within %v%s\n%s", waitLimit, tail(screen), p.processState())
	}
	if p.err != nil {
		t.Fatalf("program exited with %v%s", p.err, tail(screen))
	}
	if !bytes.Contains(screen.Bytes(), []byte(disableFocusReporting)) {
		t.Errorf("program did not turn focus reporting off on exit%s", tail(screen))
	}
	recs, _ := readLog(logPath)
	var events []string
	for _, r := range recs {
		events = append(events, r.Event)
	}
	if got, want := strings.Join(events, " "), "start mode-report blur focus stop"; got != want {
		t.Errorf("logged events %q, want %q", got, want)
	}
	if !strings.Contains(recs[0].Detail, "tty /dev/") {
		t.Errorf("start record %q lacks the program's tty", recs[0].Detail)
	}
}

// TestTmuxPassesFocusEvents runs the program in a private tmux server with
// focus-events on and the four focus hooks, attaches a real tmux client
// through a pseudo-terminal, and plays the terminal window the client runs
// in: it sends the focus-out and focus-in reports a terminal sends, and
// checks which hooks fire and whether the program in the pane still gets the
// events. CI runs this with Homebrew's tmux.
func TestTmuxPassesFocusEvents(t *testing.T) {
	tmuxPath := requireTmux(t)
	exe := testExe(t)
	logPath := filepath.Join(t.TempDir(), "events.log")

	socket := fmt.Sprintf("focus-r4-test-%d-%d", os.Getpid(), socketSeq.Add(1))
	srv, err := newServer(socket, exe, logPath)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := srv.kill(); err != nil {
			t.Errorf("killing tmux server %s: %v", socket, err)
		}
	})
	if err := srv.startSession(sessionName, programCommand(exe, logPath, "/dev/ttys999", "Apple_Terminal", "", 0, false)); err != nil {
		t.Fatal(err)
	}
	waitLog(t, logPath, srcProgram, "start")

	client := srv.command("attach-session", "-t", sessionName)
	client.Env = append(client.Env, "TERM=xterm-256color")
	// A tmux client runs in its own session on its terminal, as in a window.
	p := startOnPTY(t, client, true)
	master, screen := p.master, p.screen
	waitFor(t, "the tmux client to attach", func() bool {
		c, err := srv.clients()
		return err == nil && len(c) == 1
	})

	// tmux asks the client's terminal for focus reports when focus-events is
	// on, but only once it knows the terminal's features: when the terminal
	// answers its primary device attributes query, or when tmux gives up
	// waiting for that answer after 5 seconds (TTY_QUERY_TIMEOUT in tty.c).
	// That timeout raced this test's own 5 second wait and made the test
	// fail at random, so the test answers the query, as a terminal would.
	// The longer wait still lets the test pass on tmux's timeout if a tmux
	// sends no query or ignores the answer.
	answered, attached := false, time.Now()
	waitForWithin(t, "tmux to turn on focus reporting on the client's terminal", 3*waitLimit, func() bool {
		out := screen.Bytes()
		if !answered && bytes.Contains(out, []byte(primaryDAQuery)) {
			write(t, master, primaryDAReply)
			answered = true
		}
		return bytes.Contains(out, []byte(enableFocusReporting))
	}, func() string { return fmt.Sprintf("; answered the DA query: %v%s", answered, tail(screen)) })
	t.Logf("focus reporting on %v after attach (answered tmux's DA query: %v)", time.Since(attached).Round(time.Millisecond), answered)
	time.Sleep(300 * time.Millisecond) // let attach-time hooks settle
	before := len(mustReadLog(t, logPath))

	start := time.Now()
	write(t, master, focusOut)
	waitLogAfter(t, logPath, before, srcProgram, "blur")
	evidence(t, "blur reached the program in the pane %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	// Hooks run in the background (run-shell -b), so they may log after the
	// program does. The client hook must come; the pane hook may not, so it
	// gets a fixed time after that.
	waitLogAfter(t, logPath, before, srcTmuxHook, "client-focus-out")
	time.Sleep(500 * time.Millisecond)
	out := mustReadLog(t, logPath)[before:]
	before += len(out)

	start = time.Now()
	write(t, master, focusIn)
	waitLogAfter(t, logPath, before, srcProgram, "focus")
	evidence(t, "focus reached the program in the pane %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	waitLogAfter(t, logPath, before, srcTmuxHook, "client-focus-in")
	time.Sleep(500 * time.Millisecond)
	in := mustReadLog(t, logPath)[before:]

	evidenceOnce(t, &versionOnce, "tmux: %s", tmuxVersion(tmuxPath))
	t.Logf("after the terminal sent focus-out:\n%s", formatRecords(out))
	t.Logf("after the terminal sent focus-in:\n%s", formatRecords(in))
	// Which hooks fire is what the spike wants to find out, so the test
	// records each one, in the CI job summary too. It requires the client
	// hooks, which Focus would use, and that they name the client's tty.
	for _, c := range []struct {
		recs []logRecord
		dir  string
	}{{out, "out"}, {in, "in"}} {
		for _, hook := range []string{"client-focus-" + c.dir, "pane-focus-" + c.dir} {
			evidence(t, "focus-%s: hook %s fired: %v", c.dir, hook, hasRecord(c.recs, srcTmuxHook, hook))
		}
		if !hasRecord(c.recs, srcTmuxHook, "client-focus-"+c.dir) {
			t.Errorf("hook client-focus-%s did not fire", c.dir)
		}
	}
	for _, r := range append(out, in...) {
		if r.Source == srcTmuxHook && strings.HasPrefix(r.Event, "client-") && !strings.HasPrefix(r.Detail, "/dev/") {
			t.Errorf("hook %s logged %q, want the client's tty first", r.Event, r.Detail)
		}
	}
}

// evidence logs a result and, in GitHub Actions, also writes it to the job
// summary. go test prints t.Logf output only with -v or for a failing test,
// so on a passing CI run the summary is where the tmux version, the
// latencies and which hooks fired show up (FINDINGS.md, Result).
func evidence(t *testing.T, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	t.Log(msg)
	appendSummary(t.Name() + ": " + msg)
}

// versionOnce keeps the tmux version to one summary line per test binary.
// The version can't change between runs, and with -count=N (check.sh
// --stress, on every pull request) the test runs N times in one binary.
// R2 does the same (versionOnce in spikes/r2-ctrl-c-detach/r2_test.go).
var versionOnce sync.Once

// evidenceOnce is evidence for a value that is the same in every run: it logs
// msg each time, but writes it to the job summary only the first time once
// is used.
func evidenceOnce(t *testing.T, once *sync.Once, format string, args ...any) {
	t.Helper()
	msg := fmt.Sprintf(format, args...)
	t.Log(msg)
	once.Do(func() { appendSummary(t.Name() + ": " + msg) })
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
	fmt.Fprintf(f, "- R4 spike: %s\n", line)
}

func hasRecord(recs []logRecord, source, event string) bool {
	for _, r := range recs {
		if r.Source == source && r.Event == event {
			return true
		}
	}
	return false
}

func formatRecords(recs []logRecord) string {
	var b strings.Builder
	for _, r := range recs {
		fmt.Fprintf(&b, "  %s\n", r)
	}
	return b.String()
}

func mustReadLog(t *testing.T, path string) []logRecord {
	t.Helper()
	recs, err := readLog(path)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

func waitLog(t *testing.T, path, source, event string) {
	t.Helper()
	waitLogAfter(t, path, 0, source, event)
}

// waitLogAfter waits for a record past the first skip records.
func waitLogAfter(t *testing.T, path string, skip int, source, event string) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for {
		if recs, err := readLog(path); err == nil && len(recs) > skip && hasRecord(recs[skip:], source, event) {
			return
		}
		if time.Now().After(deadline) {
			b, _ := os.ReadFile(path)
			t.Fatalf("timed out waiting for %s %s in the log; log:\n%s", source, event, b)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

var socketSeq atomic.Int64

func testExe(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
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

func requireTmux(t *testing.T) string {
	t.Helper()
	integrationOnly(t)
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux not on PATH")
	}
	return path
}

func tmuxVersion(path string) string {
	out, _ := exec.Command(path, "-V").Output()
	return strings.TrimSpace(string(out)) + " (" + path + ")"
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

// ptyProcess is a process the test runs on a pseudo-terminal, standing in
// for a terminal window: the test writes what the user and the terminal
// would send to master, and screen collects what the process writes.
type ptyProcess struct {
	cmd    *exec.Cmd
	master *os.File
	screen *syncBuffer
	done   chan struct{} // closed once Wait returns
	err    error         // Wait's result; read it only after done is closed
}

// startOnPTY starts cmd on a new pseudo-terminal, in its own process group,
// and as the leader of a new session with the pty as its controlling
// terminal if session is set. The test keeps its own copy of the pty's
// slave side open until the process is gone, so the process's exit never
// closes the terminal for the last time and never waits for its output to
// drain. A cleanup stops the process without ever waiting without a limit.
func startOnPTY(t *testing.T, cmd *exec.Cmd, session bool) *ptyProcess {
	t.Helper()
	master, slave := openTestPTY(t)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	if session {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	} else {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	if err := cmd.Start(); err != nil {
		slave.Close()
		t.Fatal(err)
	}
	p := &ptyProcess{cmd: cmd, master: master, screen: &syncBuffer{}, done: make(chan struct{})}
	go func() { p.err = cmd.Wait(); close(p.done) }()
	go drain(master, p.screen)
	t.Cleanup(func() {
		p.stop(t)
		slave.Close()
	})
	return p
}

// exitedWithin reports whether the process has exited, waiting at most d.
// done is checked first on its own: a select picks at random among ready
// cases, and a timer of d <= 0 is ready at once.
func (p *ptyProcess) exitedWithin(d time.Duration) bool {
	select {
	case <-p.done:
		return true
	default:
	}
	if d <= 0 {
		return false
	}
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-p.done:
		return true
	case <-timer.C:
		return false
	}
}

// stop kills the process's whole group and waits a bounded time for it to
// go. If SIGKILL alone doesn't do it, it flushes the terminal, in case the
// process is stuck in the kernel waiting for its output to drain. If even
// that fails, it reports the process's state and leaves it, rather than hang
// the test run.
func (p *ptyProcess) stop(t *testing.T) {
	t.Helper()
	if p.exitedWithin(0) {
		return
	}
	pid := p.cmd.Process.Pid
	// With Setsid or Setpgid the process leads its own group, so -pid is it
	// and anything it started.
	if err := syscall.Kill(-pid, syscall.SIGKILL); err != nil {
		p.cmd.Process.Kill()
	}
	if p.exitedWithin(waitLimit) {
		return
	}
	state := p.processState()
	flushErr := flushPTY(p.master)
	if p.exitedWithin(waitLimit) {
		t.Logf("process %d exited only once its terminal was flushed; before the flush:\n%s", pid, state)
		return
	}
	t.Errorf("process %d did not exit within %v of SIGKILL, nor after a flush of its terminal (flush: %v); leaving it\n%s",
		pid, 2*waitLimit, flushErr, p.processState())
}

// processState describes the process for a failure message: its state and
// what it waits on in the kernel, from ps.
func (p *ptyProcess) processState() string {
	ctx, cancel := context.WithTimeout(context.Background(), waitLimit)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ps", "-o", "pid,pgid,stat,wchan,command", "-p", strconv.Itoa(p.cmd.Process.Pid)).CombinedOutput()
	if err != nil {
		return fmt.Sprintf("ps: %v: %s", err, out)
	}
	return string(out)
}

func write(t *testing.T, f *os.File, s string) {
	t.Helper()
	if _, err := f.WriteString(s); err != nil {
		t.Fatalf("writing %q to the terminal: %v", s, err)
	}
}

// A primary device attributes query and a VT220-class terminal's answer
// (xterm sends one like it). tmux sends the query last of its startup
// queries, and takes the answer as the end of them.
const (
	primaryDAQuery = "\x1b[c"
	primaryDAReply = "\x1b[?62;22c"
)

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	waitForWithin(t, what, waitLimit, ok, nil)
}

// waitForWithin waits up to limit for ok. On a timeout it adds what detail
// returns, if detail is set, to the failure message.
func waitForWithin(t *testing.T, what string, limit time.Duration, ok func() bool, detail func() string) {
	t.Helper()
	deadline := time.Now().Add(limit)
	for !ok() {
		if time.Now().After(deadline) {
			extra := ""
			if detail != nil {
				extra = detail()
			}
			t.Fatalf("timed out after %v waiting for %s%s", limit, what, extra)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func tail(s *syncBuffer) string {
	b := s.Bytes()
	if len(b) > 600 {
		b = b[len(b)-600:]
	}
	return fmt.Sprintf("\nlast terminal output: %q", b)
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
