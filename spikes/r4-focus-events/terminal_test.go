package main

import (
	"bytes"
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
	master, slave := openTestPTY(t)
	logPath := filepath.Join(t.TempDir(), "events.log")
	exe := testExe(t)
	cmd := exec.Command(exe, "direct", "-log", logPath, "-term-program", "Apple_Terminal")
	cmd.Env = append(os.Environ(), asMainEnv+"=1")
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	exited := make(chan error, 1)
	go func() { exited <- cmd.Wait() }()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			cmd.Process.Kill()
			<-exited
		}
	})
	screen := &syncBuffer{}
	go drain(master, screen)

	waitFor(t, "the program to turn on focus reporting", func() bool {
		return bytes.Contains(screen.Bytes(), []byte(enableFocusReporting+requestFocusMode))
	})
	write(t, master, "\x1b[?1004;2$y") // a terminal that knows the mode
	waitLog(t, logPath, srcProgram, "mode-report")
	start := time.Now()
	write(t, master, focusOut)
	waitLog(t, logPath, srcProgram, "blur")
	t.Logf("blur logged %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	write(t, master, "x"+focusIn)
	waitLog(t, logPath, srcProgram, "focus")
	waitFor(t, "the screen to show IN FRONT", func() bool { return bytes.Contains(screen.Bytes(), []byte("IN FRONT")) })
	write(t, master, "q")
	select {
	case err := <-exited:
		if err != nil {
			t.Fatalf("program exited with %v%s", err, tail(screen))
		}
	case <-time.After(waitLimit):
		t.Fatalf("program did not quit on q%s", tail(screen))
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

	master, slave := openTestPTY(t)
	client := srv.command("attach-session", "-t", sessionName)
	client.Env = append(client.Env, "TERM=xterm-256color")
	client.Stdin, client.Stdout, client.Stderr = slave, slave, slave
	client.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	if err := client.Start(); err != nil {
		t.Fatal(err)
	}
	slave.Close()
	exited := make(chan struct{})
	go func() { client.Wait(); close(exited) }()
	t.Cleanup(func() {
		select {
		case <-exited:
		default:
			client.Process.Kill()
			<-exited
		}
	})
	screen := &syncBuffer{}
	go drain(master, screen)
	waitFor(t, "the tmux client to attach", func() bool {
		c, err := srv.clients()
		return err == nil && len(c) == 1
	})

	// tmux asks the client's terminal for focus reports when focus-events is on.
	waitFor(t, "tmux to turn on focus reporting on the client's terminal", func() bool {
		return bytes.Contains(screen.Bytes(), []byte(enableFocusReporting))
	})
	time.Sleep(300 * time.Millisecond) // let attach-time hooks settle
	before := len(mustReadLog(t, logPath))

	start := time.Now()
	write(t, master, focusOut)
	waitLogAfter(t, logPath, before, srcProgram, "blur")
	t.Logf("blur reached the program in the pane %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	time.Sleep(500 * time.Millisecond) // hooks run in the background (run-shell -b)
	out := mustReadLog(t, logPath)[before:]
	before += len(out)

	start = time.Now()
	write(t, master, focusIn)
	waitLogAfter(t, logPath, before, srcProgram, "focus")
	t.Logf("focus reached the program in the pane %v after the terminal sent it", time.Since(start).Round(time.Microsecond))
	time.Sleep(500 * time.Millisecond)
	in := mustReadLog(t, logPath)[before:]

	t.Logf("tmux: %s", tmuxVersion(tmuxPath))
	t.Logf("after the terminal sent focus-out:\n%s", formatRecords(out))
	t.Logf("after the terminal sent focus-in:\n%s", formatRecords(in))
	// Which hooks fire is what the spike wants to find out, so the test logs
	// each one. It requires the client hooks, which Focus would use, and
	// that they name the client's tty.
	for _, c := range []struct {
		recs []logRecord
		dir  string
	}{{out, "out"}, {in, "in"}} {
		for _, hook := range []string{"client-focus-" + c.dir, "pane-focus-" + c.dir} {
			t.Logf("focus-%s: hook %s fired: %v", c.dir, hook, hasRecord(c.recs, srcTmuxHook, hook))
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

func requireTmux(t *testing.T) string {
	t.Helper()
	path, err := exec.LookPath("tmux")
	if err != nil {
		skipOutsideCI(t, "tmux not on PATH")
	}
	return path
}

func tmuxVersion(path string) string {
	out, _ := exec.Command(path, "-V").Output()
	return strings.TrimSpace(string(out)) + " (" + path + ")"
}

// skipOutsideCI skips the test, except in CI, where tmux and a pseudo-terminal
// must be available and a skip would hide a broken spike.
func skipOutsideCI(t *testing.T, reason string) {
	t.Helper()
	if os.Getenv("CI") != "" {
		t.Fatal(reason + " (CI must run this test)")
	}
	t.Skip(reason)
}

func openTestPTY(t *testing.T) (master, slave *os.File) {
	t.Helper()
	master, slave, err := openPTY()
	if err != nil {
		skipOutsideCI(t, fmt.Sprintf("no pseudo-terminal: %v", err))
	}
	t.Cleanup(func() { master.Close() })
	if err := setWinsize(slave, 24, 80); err != nil {
		t.Fatal(err)
	}
	return master, slave
}

func write(t *testing.T, f *os.File, s string) {
	t.Helper()
	if _, err := f.WriteString(s); err != nil {
		t.Fatalf("writing %q to the terminal: %v", s, err)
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
