package tmux

import (
	"bytes"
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

	"github.com/creack/pty"

	"github.com/mayusuk/focus/internal/host"
)

// These tests drive real tmux, and attach real tmux clients through
// pseudo-terminals, as a developer's terminal would (plan.md, Testing
// strategy; spikes/FINDINGS.md, change 9). Each test has its own server on
// its own socket, killed in t.Cleanup.

const (
	ctrlC       = 0x03
	ctrlBracket = 0x1d
	window      = 500 * time.Millisecond // detach_window_ms in the tests' config
	waitLimit   = 10 * time.Second
)

// integrationOnly skips t unless the tests were built with -tags integration.
// scripts/check.sh and CI build with the tag, and there a missing tmux or
// pseudo-terminal fails the test rather than skipping it.
func integrationOnly(t *testing.T) {
	t.Helper()
	if !integration {
		t.Skip("integration test: needs tmux and a pseudo-terminal; run it with -tags integration (scripts/check.sh)")
	}
}

var versionOnce sync.Once

func requireTmux(t *testing.T) {
	t.Helper()
	integrationOnly(t)
	path, err := exec.LookPath("tmux")
	if err != nil {
		t.Fatal("tmux is not on PATH: brew install tmux")
	}
	v, err := InstalledVersion()
	if err != nil {
		t.Fatal(err)
	}
	if !v.Supported() {
		t.Fatalf("tmux %v at %s is older than %v, which Focus requires", v, path, MinVersion)
	}
	versionOnce.Do(func() { t.Logf("using tmux %v (%s)", v, path) })
}

// testServer is a private tmux server for one test, whose focus binary is a
// stand-in script in a folder with a space in its name. The script appends
// its arguments to log, and prints counts for `status`.
type testServer struct {
	*Server
	t   *testing.T
	dir string // a temporary folder for the test's files
	log string // the stand-in focus binary's log
}

var socketSeq atomic.Int64

func newTestServer(t *testing.T, edit ...func(*Settings)) *testServer {
	t.Helper()
	requireTmux(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "focus bin")
	if err := os.Mkdir(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	log := filepath.Join(dir, "focus.log")
	focus := filepath.Join(bin, "focus")
	// tmux runs hooks and the status bar's command at the same time, so each
	// call appends its whole line at once: lines written in parts would mix.
	script := "#!/bin/sh\n" +
		"line=\n" +
		"for a in \"$@\"; do line=\"${line}[${a}]\"; done\n" +
		"printf '%s\\n' \"$line\" >> " + shellQuote(log) + "\n" +
		"if [ \"$1\" = status ]; then echo 'Blocked 0'; fi\n"
	if err := os.WriteFile(focus, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	socket := fmt.Sprintf("focus-test-%d-%d", os.Getpid(), socketSeq.Add(1))
	settings := Settings{Focus: focus, DetachWindowMS: int(window / time.Millisecond), DetachKey: "ctrl-]"}
	for _, e := range edit {
		e(&settings)
	}
	s, err := New(socket, filepath.Join(dir, "tmux.conf"), settings)
	if err != nil {
		t.Fatal(err)
	}
	ts := &testServer{Server: s, t: t, dir: dir, log: log}
	// Registered before any session starts, so the server is killed even if
	// the test fails half way. It runs before t.TempDir's own clean-up.
	t.Cleanup(func() {
		if _, err := s.run(nil, "kill-server"); err != nil && !isMissing(err) {
			t.Errorf("killing tmux server %s: %v", socket, err)
		}
	})
	return ts
}

// tmux runs a tmux command on the test's server and fails the test if it fails.
func (ts *testServer) tmux(args ...string) string {
	ts.t.Helper()
	out, err := ts.run(nil, args...)
	if err != nil {
		ts.t.Fatal(err)
	}
	return strings.TrimSpace(out)
}

func (ts *testServer) start(id string, argv []string, env map[string]string) host.Target {
	ts.t.Helper()
	tg, err := ts.Start(id, ts.dir, argv, env)
	if err != nil {
		ts.t.Fatal(err)
	}
	if tg != host.Target(id) {
		ts.t.Fatalf("Start returned target %q, want %q", tg, id)
	}
	return tg
}

// waitExit waits until Exit reports that the session's program has ended.
func (ts *testServer) waitExit(tg host.Target) *host.Exit {
	ts.t.Helper()
	var exit *host.Exit
	waitFor(ts.t, "the program to exit", func() bool {
		e, err := ts.Exit(tg)
		if err != nil {
			ts.t.Fatal(err)
		}
		exit = e
		return e != nil
	})
	return exit
}

// waitLog waits until the stand-in focus binary has logged line.
func (ts *testServer) waitLog(line string) {
	ts.t.Helper()
	ts.waitLogLine(line, func(l string) bool { return l == line })
}

// waitLogPrefix waits until the stand-in focus binary has logged a line
// starting with prefix, and returns it.
func (ts *testServer) waitLogPrefix(prefix string) string {
	ts.t.Helper()
	return ts.waitLogLine(prefix+"...", func(l string) bool { return strings.HasPrefix(l, prefix) })
}

func (ts *testServer) waitLogLine(what string, ok func(string) bool) string {
	ts.t.Helper()
	deadline := time.Now().Add(waitLimit)
	for {
		b, _ := os.ReadFile(ts.log)
		for _, l := range strings.Split(string(b), "\n") {
			if ok(l) {
				return l
			}
		}
		if time.Now().After(deadline) {
			ts.t.Fatalf("the focus binary never logged %s; its log:\n%s", what, b)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// configProblems lists what shows that the config did not load cleanly:
// errors in show-messages, a source-file of the config that fails or says
// anything, and a pane put into a mode, which is how tmux shows config
// errors to the first client that attaches, swallowing its keys.
func (ts *testServer) configProblems(tg host.Target, client string) []string {
	ts.t.Helper()
	var problems []string
	args := []string{"show-messages"}
	if client != "" {
		args = append(args, "-t", client)
	}
	if out, err := ts.run(nil, args...); err != nil {
		problems = append(problems, fmt.Sprintf("show-messages: %v", err))
	} else {
		for _, l := range strings.Split(out, "\n") {
			if messageShowsProblem(l, ts.config, ts.dir) {
				problems = append(problems, "show-messages: "+l)
			}
		}
	}
	if out, err := ts.run(nil, "source-file", ts.config); err != nil {
		problems = append(problems, fmt.Sprintf("source-file: %v", err))
	} else if strings.TrimSpace(out) != "" {
		problems = append(problems, "source-file printed: "+out)
	}
	if mode := ts.tmux("display-message", "-p", "-t", paneTarget(tg), "#{pane_in_mode}"); mode != "0" {
		problems = append(problems, "the pane is in a mode, as tmux shows config errors")
	}
	return problems
}

// messageShowsProblem reports whether a line of show-messages shows a config
// problem: it names the config file, as a config error does ("<file>:<line>:
// ..."), or it holds a word of a tmux error. tmux 3.2 and later also log
// every command they run there, with its arguments, and those hold the
// test's folder, whose name comes from the test's. So the folder is taken
// out before the words are looked for: a test named ...WithoutErrors must
// not find "error" in its own paths. For the same reason the log of the
// source-file that loads the config, as each Attach runs, is no problem,
// though it names the file: that exact command and nothing after it. An error
// in the file is logged on a line of its own.
func messageShowsProblem(line, config, dir string) bool {
	if strings.HasSuffix(line, " command: source-file "+config) {
		return false
	}
	if strings.Contains(line, config) {
		return true
	}
	dirs := []string{dir}
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		dirs = append(dirs, real)
	}
	for _, d := range dirs {
		line = strings.ReplaceAll(line, d, "<test dir>")
	}
	low := strings.ToLower(line)
	for _, word := range []string{"unknown", "invalid", "error", "usage:", "ambiguous"} {
		if strings.Contains(low, word) {
			return true
		}
	}
	return false
}

// The check itself needs no tmux: lines as tmux logs them.
func TestMessageShowsProblem(t *testing.T) {
	dir := "/var/folders/xy/T/TestIntegrationConfigLoadsWithoutErrors123/001"
	config := dir + "/tmux.conf"
	for line, want := range map[string]bool{
		"Thu Dec 19 22:52:40 2026: command: new-session -d -s cfg -c " + dir + " sleep 300":                         false,
		"Thu Dec 19 22:52:40 2026: command: set-option -g status-right \"#('" + dir + "/focus bin/focus' status)\"": false,
		"Thu Dec 19 22:52:41 2026: /dev/ttys003 command: show-options -gv repeat-time":                              false,
		"09:15: client-2120 command: source-file " + config:                                                         false,
		"": false,
		"09:15: " + config + ":12: unknown command: source-file":                            true,
		"09:15: client-2120 command: source-file " + config + ":12: invalid option: x":      true,
		"09:15: client-2120 command: source-file " + config + ".old":                        true,
		"Thu Dec 19 22:52:40 2026: " + config + ":12: invalid option: focus-no-such-option": true,
		"Thu Dec 19 22:52:40 2026: " + config + ":3: something":                             true,
		"Thu Dec 19 22:52:40 2026: unknown command: sett":                                   true,
		"Thu Dec 19 22:52:40 2026: usage: bind-key [-nr] key command":                       true,
		"Thu Dec 19 22:52:40 2026: ambiguous option: status-r":                              true,
		"Thu Dec 19 22:52:40 2026: parse ERROR in " + dir + "/other":                        true,
	} {
		if got := messageShowsProblem(line, config, dir); got != want {
			t.Errorf("messageShowsProblem(%q) = %v, want %v", line, got, want)
		}
	}
}

func TestIntegrationConfigLoadsWithoutErrors(t *testing.T) {
	ts := newTestServer(t)
	tg := ts.start("cfg", []string{"sleep", "300"}, nil)
	c := ts.attach(tg)

	// The server really did read the config.
	if got := ts.tmux("show-options", "-gv", "repeat-time"); got != "500" {
		t.Errorf("repeat-time = %q, want 500 from the config", got)
	}
	if got := ts.tmux("show-options", "-gv", "prefix"); got != "None" {
		t.Errorf("prefix = %q, want None", got)
	}
	if got := ts.tmux("list-keys", "-T", "focus-ctrl-c"); !strings.Contains(got, "detach-client") {
		t.Errorf("focus-ctrl-c table = %q, want the detach binding", got)
	}
	if problems := ts.configProblems(tg, c.name()); len(problems) > 0 {
		t.Errorf("the config did not load cleanly:\n%s", strings.Join(problems, "\n"))
	}
}

// The check above can fail: a config with a bad line is caught.
func TestIntegrationConfigProblemsAreFound(t *testing.T) {
	ts := newTestServer(t)
	f, err := os.OpenFile(ts.config, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.WriteString("set -g focus-no-such-option on\n"); err != nil {
		t.Fatal(err)
	}
	f.Close()
	tg := ts.start("badcfg", []string{"sleep", "300"}, nil)
	problems := ts.configProblems(tg, "")
	found := false
	for _, p := range problems {
		found = found || strings.HasPrefix(p, "source-file")
	}
	if !found {
		t.Errorf("a bad config line was not found; problems: %q", problems)
	}
}

func TestIntegrationStartPasteCapture(t *testing.T) {
	ts := newTestServer(t)
	exe := testBinary(t)
	work := filepath.Join(ts.dir, "work dir")
	if err := os.Mkdir(work, 0o755); err != nil {
		t.Fatal(err)
	}
	info := filepath.Join(ts.dir, "paste.info")
	out := filepath.Join(ts.dir, "paste.out")
	tg, err := ts.Start("paste-1", work, []string{exe}, map[string]string{
		roleEnv: rolePaste, infoEnv: info, outEnv: out, "FOCUS_SESSION": "paste-1",
	})
	if err != nil {
		t.Fatal(err)
	}

	waitFor(t, "the program to say it is ready", func() bool {
		got, err := ts.Capture(tg, 5)
		return err == nil && strings.Contains(got, "paste helper ready")
	})
	b, err := os.ReadFile(info)
	if err != nil {
		t.Fatal(err)
	}
	fields := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
	if len(fields) != 2 {
		t.Fatalf("program info = %q, want its directory and FOCUS_SESSION", b)
	}
	if got, want := realPath(t, fields[0]), realPath(t, work); got != want {
		t.Errorf("program ran in %q, want %q", got, want)
	}
	if fields[1] != "paste-1" {
		t.Errorf("FOCUS_SESSION = %q, want paste-1", fields[1])
	}

	// About 10 KB over many lines, without a final newline: Enter adds it.
	// Printable text only: some tmux versions filter control characters
	// out of a paste.
	var text strings.Builder
	for i := 0; text.Len() < 10*1024; i++ {
		if i > 0 {
			text.WriteByte('\n')
		}
		fmt.Fprintf(&text, "line %04d: the quick brown fox jumps over the lazy dog; \"quotes\", 'apostrophes', $vars, \\ and #{formats}", i)
	}
	if err := ts.Paste(tg, text.String()); err != nil {
		t.Fatal(err)
	}
	// A bracketed paste: tmux sends line feeds as carriage returns, which
	// the pane's terminal turns back into newlines, and Enter is one more.
	want := "\x1b[200~" + text.String() + "\x1b[201~" + "\n"
	waitFor(t, "the pasted text and Enter", func() bool {
		got, _ := os.ReadFile(out)
		return len(got) >= len(want)
	})
	time.Sleep(200 * time.Millisecond) // anything extra would arrive by now
	got, _ := os.ReadFile(out)
	if string(got) != want {
		t.Fatalf("the program got %d bytes, want %d; first difference at byte %d",
			len(got), len(want), firstDifference(string(got), want))
	}
	if n, _ := ts.run(nil, "list-buffers", "-F", "#{buffer_name}"); strings.Contains(n, "focus-") {
		t.Errorf("Paste left its buffer behind: %q", n)
	}

	// Capture returns the pane's last lines.
	tail := fmt.Sprintf("got %d bytes", len(want))
	waitFor(t, "the program's last line on screen", func() bool {
		got, err := ts.Capture(tg, 3)
		return err == nil && strings.HasSuffix(got, tail)
	})
	got3, err := ts.Capture(tg, 3)
	if err != nil {
		t.Fatal(err)
	}
	if lines := strings.Split(got3, "\n"); len(lines) != 3 || strings.Contains(got3, "\x1b") {
		t.Errorf("Capture(3) = %q, want 3 lines without escape codes", got3)
	}
	if _, err := ts.Capture(host.Target("no-such-session"), 3); err == nil {
		t.Error("Capture of a missing session succeeded")
	}
}

func firstDifference(a, b string) int {
	for i := 0; i < len(a) && i < len(b); i++ {
		if a[i] != b[i] {
			return i
		}
	}
	if len(a) < len(b) {
		return len(a)
	}
	return len(b)
}

func realPath(t *testing.T, p string) string {
	t.Helper()
	r, err := filepath.EvalSymlinks(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

func testBinary(t *testing.T) string {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	return exe
}

// One Ctrl-C reaches the program, and the client stays attached.
func TestIntegrationAttachSingleCtrlCReachesProgram(t *testing.T) {
	h := newAttachHarness(t)
	h.pressCtrlCAndWait(1)
	time.Sleep(window + 200*time.Millisecond)
	h.requireAttached()
	h.requireState(programState{SIGINT: 1})
}

// Two quick Ctrl-C presses detach, and the program sees neither, so its work
// goes on.
func TestIntegrationAttachQuickDoubleCtrlCDetaches(t *testing.T) {
	h := newAttachHarness(t)
	h.c.press(ctrlC)
	time.Sleep(window / 5)
	h.requireState(programState{}) // tmux holds the first press
	h.c.press(ctrlC)
	h.c.requireDetached()
	time.Sleep(window + 200*time.Millisecond) // a held Ctrl-C would arrive by now
	h.requireState(programState{})
	h.requireRunning()
}

// Two Ctrl-C further apart than the window both reach the program.
func TestIntegrationAttachSlowCtrlCPressesReachProgram(t *testing.T) {
	h := newAttachHarness(t)
	h.pressCtrlCAndWait(1)
	time.Sleep(window + 300*time.Millisecond)
	h.requireAttached()
	h.pressCtrlCAndWait(2)
	time.Sleep(window + 200*time.Millisecond)
	h.requireAttached()
	h.requireState(programState{SIGINT: 2})
}

// The detach key detaches, and the program sees neither a SIGINT nor the key.
func TestIntegrationAttachDetachKeyDetaches(t *testing.T) {
	h := newAttachHarness(t)
	h.c.press(ctrlBracket)
	h.c.requireDetached()
	time.Sleep(200 * time.Millisecond)
	h.requireState(programState{})
	h.requireRunning()
}

// With another detach key, as from keymap.toml, that key detaches, and the
// default one reaches the program like any other (US11.5, FR-019).
func TestIntegrationAttachChangedDetachKey(t *testing.T) {
	const ctrlO = 0x0f
	h := newAttachHarness(t, func(s *Settings) { s.DetachKey = "ctrl-o" })
	h.c.press(ctrlBracket)
	h.waitState("Ctrl-] to reach the program", func(st programState) bool { return st.CtrlBracket == 1 })
	h.requireAttached()
	h.c.press(ctrlO)
	h.c.requireDetached()
	time.Sleep(200 * time.Millisecond)
	h.requireState(programState{CtrlBracket: 1})
	h.requireRunning()
}

// Another key inside the window sends the held Ctrl-C at once, and then the
// key itself, whatever key it is.
func TestIntegrationAttachOtherKeyAfterCtrlCReachesProgram(t *testing.T) {
	for name, key := range map[string]string{"letter": "x", "enter": "\r", "escape": "\x1b", "up": "\x1b[A", "accented": "é"} {
		t.Run(name, func(t *testing.T) {
			ts := newTestServer(t)
			out := filepath.Join(ts.dir, "keys")
			tg := ts.start("keys", []string{"sh", "-c", `stty raw -echo; echo ready; exec cat > "$OUT"`}, map[string]string{"OUT": out})
			waitFor(t, "the program to start", func() bool {
				got, err := ts.Capture(tg, 5)
				return err == nil && strings.Contains(got, "ready")
			})
			c := ts.attach(tg)
			c.press(ctrlC)
			time.Sleep(window / 5)
			c.press([]byte(key)...)
			want := "\x03" + key
			waitFor(t, "the Ctrl-C and the key", func() bool {
				got, _ := os.ReadFile(out)
				return len(got) >= len(want)
			})
			time.Sleep(window + 200*time.Millisecond) // the Ctrl-C must not come twice
			if got, _ := os.ReadFile(out); string(got) != want {
				t.Errorf("the program got %q, want %q", got, want)
			}
			c.requireRunning()
		})
	}
}

// So does text pasted inside the window, except on tmux 3.4 and 3.5, which pass
// a paste on without looking at the key bindings (tmux.conf.tmpl).
func TestIntegrationAttachPasteAfterCtrlC(t *testing.T) {
	ts := newTestServer(t)
	if v := ts.tmux("-V"); strings.HasPrefix(v, "tmux 3.4") || strings.HasPrefix(v, "tmux 3.5") {
		t.Skipf("%s sends a paste ahead of a held Ctrl-C", v)
	}
	out := filepath.Join(ts.dir, "keys")
	tg := ts.start("keys", []string{"sh", "-c", `stty raw -echo; printf '\033[?2004hready'; exec cat > "$OUT"`}, map[string]string{"OUT": out})
	waitFor(t, "the program to start", func() bool {
		got, err := ts.Capture(tg, 5)
		return err == nil && strings.Contains(got, "ready")
	})
	c := ts.attach(tg)
	c.press(ctrlC)
	time.Sleep(window / 5)
	const paste = "\x1b[200~fix the bug\x1b[201~"
	c.press([]byte(paste)...)
	time.Sleep(window + 300*time.Millisecond)
	if got, _ := os.ReadFile(out); string(got) != "\x03"+paste {
		t.Errorf("the program got %q, want the Ctrl-C and then the paste", got)
	}
}

// The mouse between two presses changes nothing: the wheel, a click or a
// movement is not a key.
func TestIntegrationAttachMouseBetweenCtrlCPresses(t *testing.T) {
	for name, event := range map[string]string{"wheel": "\x1b[<64;10;10M", "click": "\x1b[<0;10;10M\x1b[<0;10;10m", "movement": "\x1b[<35;11;10M"} {
		t.Run(name, func(t *testing.T) {
			h := newAttachHarness(t)
			h.c.press(ctrlC)
			time.Sleep(window / 5)
			h.c.press([]byte(event)...)
			time.Sleep(window / 5)
			h.c.press(ctrlC)
			h.c.requireDetached()
			time.Sleep(window + 200*time.Millisecond)
			h.requireState(programState{})
			h.requireRunning()
		})
	}
}

// The timer of a Ctrl-C that already went out, with the key after it, leaves a
// later one alone: two more quick presses still detach unseen.
func TestIntegrationAttachStaleCtrlCTimer(t *testing.T) {
	h := newAttachHarness(t)
	h.c.press(ctrlC)
	time.Sleep(window / 5)
	h.c.press('x')
	h.waitState("the Ctrl-C and x", func(st programState) bool { return st.SIGINT == 1 && st.Other == 1 })
	time.Sleep(window * 3 / 10)
	h.c.press(ctrlC)
	time.Sleep(window * 7 / 10) // the first press's timer runs out meanwhile
	h.c.press(ctrlC)
	h.c.requireDetached()
	time.Sleep(window + 200*time.Millisecond)
	h.requireState(programState{SIGINT: 1, Other: 1})
	h.requireRunning()
}

// A server that started with another detach key forgets it when the config is
// loaded again, inside the Ctrl-C window too.
func TestIntegrationReloadForgetsOldDetachKey(t *testing.T) {
	h := newAttachHarness(t, func(s *Settings) { s.DetachKey = "ctrl-b" })
	s, err := New(h.ts.Socket(), h.ts.ConfigPath(), Settings{Focus: filepath.Join(h.ts.dir, "focus bin", "focus"),
		DetachWindowMS: int(window / time.Millisecond), DetachKey: "ctrl-]"})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.reload(); err != nil {
		t.Fatal(err)
	}
	h.c.press(ctrlC)
	time.Sleep(window / 5)
	h.c.press(0x02) // Ctrl-B
	h.waitState("the Ctrl-C and Ctrl-B", func(st programState) bool { return st.SIGINT == 1 && st.Other == 1 })
	h.requireAttached()
}

// The detach key inside the window detaches, and the program still gets the
// held Ctrl-C.
func TestIntegrationAttachDetachKeyAfterCtrlC(t *testing.T) {
	h := newAttachHarness(t)
	h.c.press(ctrlC)
	time.Sleep(window / 5)
	h.c.press(ctrlBracket)
	h.c.requireDetached()
	h.waitState("the held Ctrl-C", func(st programState) bool { return st.SIGINT == 1 })
	time.Sleep(window + 200*time.Millisecond)
	h.requireState(programState{SIGINT: 1})
	h.requireRunning()
}

// A held Ctrl-C never reaches another session, even when the client moves to
// one before the window closes.
func TestIntegrationHeldCtrlCStaysOutOfOtherSessions(t *testing.T) {
	h := newAttachHarness(t)
	other := filepath.Join(h.ts.dir, "other.state")
	h.ts.start("other", []string{testBinary(t)}, map[string]string{roleEnv: roleSIGINT, outEnv: other})
	waitFor(t, "the other program to start", func() bool { _, err := readState(other); return err == nil })
	h.c.press(ctrlC)
	time.Sleep(window / 10)
	h.ts.tmux("switch-client", "-c", h.c.name(), "-t", "=other:")
	time.Sleep(window + 300*time.Millisecond)
	if st, err := readState(other); err != nil || st != (programState{}) {
		t.Errorf("the other session's program saw %v (err %v), want nothing", st, err)
	}
}

// attachHarness is the SIGINT-counting program in a session, with a tmux
// client attached to it through a pseudo-terminal.
type attachHarness struct {
	t     *testing.T
	ts    *testServer
	tg    host.Target
	state string
	c     *ptyClient
}

func newAttachHarness(t *testing.T, edit ...func(*Settings)) *attachHarness {
	t.Helper()
	ts := newTestServer(t, edit...)
	h := &attachHarness{t: t, ts: ts, state: filepath.Join(ts.dir, "sigint.state")}
	h.tg = ts.start("agent", []string{testBinary(t)}, map[string]string{roleEnv: roleSIGINT, outEnv: h.state})
	h.waitState("the program to start", func(programState) bool { return true })
	h.c = ts.attach(h.tg)
	return h
}

func (h *attachHarness) pressCtrlCAndWait(n int) {
	h.t.Helper()
	h.c.press(ctrlC)
	h.waitState(fmt.Sprintf("SIGINT %d", n), func(st programState) bool { return st.SIGINT >= n })
}

func (h *attachHarness) waitState(what string, ok func(programState) bool) {
	h.t.Helper()
	deadline := time.Now().Add(waitLimit)
	for time.Now().Before(deadline) {
		if st, err := readState(h.state); err == nil && ok(st) {
			return
		}
		time.Sleep(2 * time.Millisecond)
	}
	st, err := readState(h.state)
	h.t.Fatalf("timed out waiting for %s; program state %v (err %v)%s", what, st, err, h.c.screenTail())
}

func (h *attachHarness) requireState(want programState) {
	h.t.Helper()
	st, err := readState(h.state)
	if err != nil || st != want {
		h.t.Fatalf("program state = %v (err %v), want %v%s", st, err, want, h.c.screenTail())
	}
}

func (h *attachHarness) requireAttached() {
	h.t.Helper()
	h.c.requireRunning()
	if got := h.ts.clients(); len(got) != 1 {
		h.t.Fatalf("server lists clients %q, want one%s", got, h.c.screenTail())
	}
}

func (h *attachHarness) requireRunning() {
	h.t.Helper()
	exit, err := h.ts.Exit(h.tg)
	if err != nil || exit != nil {
		h.t.Fatalf("Exit = %v, %v; want the program still running", exit, err)
	}
}

// ptyClient is a tmux client, run as Attach runs it, on a pseudo-terminal.
type ptyClient struct {
	t      *testing.T
	ts     *testServer
	pty    *os.File
	screen *syncBuffer
	exited chan struct{}
}

// attach attaches a client to tg on a new pseudo-terminal. The client runs
// in its own session and process group, and clean-up kills the group and
// waits for it with a limit.
func (ts *testServer) attach(tg host.Target) *ptyClient {
	t := ts.t
	t.Helper()
	cmd := ts.attachCommand(tg)
	cmd.Env = append(cmd.Env, "TERM=xterm-256color")
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: 24, Cols: 80}, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("no pseudo-terminal for tmux attach: %v", err)
	}
	c := &ptyClient{t: t, ts: ts, pty: f, screen: &syncBuffer{}, exited: make(chan struct{})}
	go drain(f, c.screen)
	go func() {
		cmd.Wait()
		close(c.exited)
	}()
	t.Cleanup(func() {
		select {
		case <-c.exited:
		default:
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			select {
			case <-c.exited:
			case <-time.After(5 * time.Second):
				t.Errorf("tmux client %d did not exit after SIGKILL", cmd.Process.Pid)
			}
		}
		f.Close()
	})
	// Keys typed before the client puts its terminal in raw mode would
	// signal the client itself, so wait until the server lists it.
	waitFor(t, "the tmux client to attach", func() bool { return len(ts.clients()) == 1 })
	return c
}

// clients lists the names of the clients attached to the server.
func (ts *testServer) clients() []string {
	out, err := ts.run(nil, "list-clients", "-F", "#{client_name}")
	if err != nil || strings.TrimSpace(out) == "" {
		return nil
	}
	return strings.Split(strings.TrimSpace(out), "\n")
}

func (c *ptyClient) name() string {
	c.t.Helper()
	names := c.ts.clients()
	if len(names) != 1 {
		c.t.Fatalf("server lists clients %q, want one", names)
	}
	return names[0]
}

func (c *ptyClient) press(keys ...byte) {
	c.t.Helper()
	if _, err := c.pty.Write(keys); err != nil {
		c.t.Fatalf("typing %q: %v", keys, err)
	}
}

// requireRunning checks the client process has not exited, without asking
// the server.
func (c *ptyClient) requireRunning() {
	c.t.Helper()
	select {
	case <-c.exited:
		c.t.Fatalf("tmux client exited, want it attached%s", c.screenTail())
	default:
	}
}

func (c *ptyClient) requireDetached() {
	c.t.Helper()
	select {
	case <-c.exited:
	case <-time.After(waitLimit):
		c.t.Fatalf("tmux client still attached%s", c.screenTail())
	}
	waitFor(c.t, "the server to drop the client", func() bool { return len(c.ts.clients()) == 0 })
}

func (c *ptyClient) screenTail() string {
	b := c.screen.Bytes()
	if len(b) > 600 {
		b = b[len(b)-600:]
	}
	return fmt.Sprintf("\nlast terminal output: %q", b)
}

// waitFocusReporting waits until tmux has asked the client's terminal to
// report focus.
func (c *ptyClient) waitFocusReporting() {
	c.t.Helper()
	waitFor(c.t, "tmux to ask for focus reports", func() bool {
		return bytes.Contains(c.screen.Bytes(), []byte("\x1b[?1004h"))
	})
}

// TestIntegrationReloadAddsTheFocusHooks: a server that started with a config
// from before the client-focus hooks gets them from the reload an attach
// makes first, and a second reload changes nothing.
func TestIntegrationReloadAddsTheFocusHooks(t *testing.T) {
	ts := newTestServer(t)
	current, err := os.ReadFile(ts.config)
	if err != nil {
		t.Fatal(err)
	}
	var old []string
	for _, l := range strings.Split(string(current), "\n") {
		if !strings.HasPrefix(l, "set-hook -g client-focus-") {
			old = append(old, l)
		}
	}
	if err := os.WriteFile(ts.config, []byte(strings.Join(old, "\n")), 0o644); err != nil {
		t.Fatal(err)
	}
	tg := ts.start("reload", []string{"sleep", "600"}, nil)
	if hooks := ts.tmux("show-hooks", "-g"); strings.Contains(hooks, "hook tmux client-focus-") {
		t.Fatalf("the old config already has the focus hooks:\n%s", hooks)
	}

	// Focus is upgraded: it writes the current config, then attaches.
	if err := os.WriteFile(ts.config, current, 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := ts.reload(); err != nil {
			t.Fatal(err)
		}
	}
	c := ts.attach(tg)
	c.waitFocusReporting()
	tty := c.name()
	c.press([]byte("\x1b[O")...)
	ts.waitLog("[hook][tmux][client-focus-out][" + tty + "]")
	c.press([]byte("\x1b[I")...)
	ts.waitLog("[hook][tmux][client-focus-in][" + tty + "]")
	if problems := ts.configProblems(tg, tty); len(problems) > 0 {
		t.Errorf("after the reload:\n%s", strings.Join(problems, "\n"))
	}
}

// TestIntegrationFocusHooksRunInOrder: tmux finishes one client-focus hook
// before it starts the next, so a slow out is still recorded before the in
// that follows it at once.
func TestIntegrationFocusHooksRunInOrder(t *testing.T) {
	ts := newTestServer(t)
	focus := filepath.Join(ts.dir, "focus bin", "focus")
	script := "#!/bin/sh\n" +
		"if [ \"$1\" = status ]; then exit 0; fi\n" +
		"if [ \"$3\" = client-focus-out ]; then sleep 0.5; fi\n" +
		"echo \"$3\" >> " + shellQuote(ts.log) + "\n" +
		"echo noise; exit 1\n"
	if err := os.WriteFile(focus, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	tg := ts.start("order", []string{"sleep", "600"}, nil)
	c := ts.attach(tg)
	c.waitFocusReporting()
	// The attach itself may report focus; only what follows counts.
	time.Sleep(200 * time.Millisecond)
	before, _ := os.ReadFile(ts.log)
	c.press([]byte("\x1b[O\x1b[I\x1b[O\x1b[I")...)
	const want = "client-focus-out\nclient-focus-in\nclient-focus-out\nclient-focus-in\n"
	var got string
	waitFor(t, "four focus hooks", func() bool {
		b, _ := os.ReadFile(ts.log)
		got = strings.TrimPrefix(string(b), string(before))
		return strings.Count(got, "\n") >= 4
	})
	if got != want {
		t.Errorf("the focus hooks ran in the order\n%s\nwant\n%s", got, want)
	}
	// A hook's output and failure never reach the agent's pane.
	if mode := ts.tmux("display-message", "-p", "-t", paneTarget(tg), "#{pane_in_mode}"); mode != "0" {
		t.Error("a failing focus hook put the agent's pane in a mode")
	}
}

func TestIntegrationExitStatus(t *testing.T) {
	ts := newTestServer(t)
	tg := ts.start("exit-3", []string{"/bin/sh", "-c", "exit 3"}, nil)
	if exit := ts.waitExit(tg); *exit != (host.Exit{Status: 3}) {
		t.Errorf("Exit = %+v, want status 3", *exit)
	}
	// The pane-died hook ran the focus binary with the session and status.
	ts.waitLog("[hook][tmux][pane-died][exit-3][3][]")

	clean := ts.start("exit-0", []string{"/usr/bin/true"}, nil)
	if exit := ts.waitExit(clean); *exit != (host.Exit{}) || !exit.Clean() {
		t.Errorf("Exit = %+v, want a clean status 0", *exit)
	}
}

func TestIntegrationExitSignal(t *testing.T) {
	ts := newTestServer(t)
	tg := ts.start("killed", []string{"/bin/sh", "-c", "kill -KILL $$"}, nil)
	if exit := ts.waitExit(tg); *exit != (host.Exit{Signal: int(syscall.SIGKILL)}) {
		t.Errorf("Exit = %+v, want signal %d", *exit, syscall.SIGKILL)
	}
	// The hook gets the signal as tmux gives it: a name ("kill") where tmux
	// has sys_signame, as on macOS, and a number elsewhere. ParseSignal reads both.
	prefix := "[hook][tmux][pane-died][killed][]["
	line := ts.waitLogPrefix(prefix)
	sig := strings.TrimSuffix(strings.TrimPrefix(line, prefix), "]")
	if n, err := ParseSignal(sig); err != nil || n != int(syscall.SIGKILL) {
		t.Errorf("the pane-died hook got signal %q (%d, %v), want SIGKILL", sig, n, err)
	}
}

func TestIntegrationExitLost(t *testing.T) {
	ts := newTestServer(t)
	tg := ts.start("lost", []string{"sleep", "300"}, nil)
	if exit, err := ts.Exit(tg); err != nil || exit != nil {
		t.Fatalf("Exit of a running program = %+v, %v; want nil", exit, err)
	}
	// A session the server doesn't have, such as one whose name only
	// starts the same as a live one.
	if exit, err := ts.Exit(host.Target("lo")); err != nil || exit == nil || !exit.Lost {
		t.Errorf("Exit of a missing session = %+v, %v; want lost", exit, err)
	}
	ts.tmux("kill-server")
	// The server exits on its next turn; a command that reaches it before
	// then gets a transient error, not "no server running".
	waitFor(t, "the server to exit", func() bool {
		_, err := ts.run(nil, "list-sessions")
		return isMissing(err)
	})
	if exit, err := ts.Exit(tg); err != nil || exit == nil || !exit.Lost || !exit.Clean() {
		t.Errorf("Exit after the server was killed = %+v, %v; want lost", exit, err)
	}
}

func TestIntegrationStop(t *testing.T) {
	ts := newTestServer(t)

	// A program that exits on Ctrl-C stops at once.
	quick := ts.start("stop-quick", []string{"sleep", "300"}, nil)
	keep := ts.start("stop-keep", []string{"sleep", "300"}, nil) // keeps the server up
	begin := time.Now()
	if err := ts.Stop(quick); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(begin); d > 3*time.Second {
		t.Errorf("Stop took %v for a program that exits on Ctrl-C", d)
	}
	if exit, err := ts.Exit(quick); err != nil || exit == nil || !exit.Lost {
		t.Errorf("Exit after Stop = %+v, %v; want the session gone", exit, err)
	}

	// A program that ignores Ctrl-C is killed after the wait.
	ts.stopWait = 300 * time.Millisecond
	state := filepath.Join(ts.dir, "stubborn.state")
	stubborn := ts.start("stop-stubborn", []string{testBinary(t)}, map[string]string{roleEnv: roleSIGINT, outEnv: state})
	waitFor(t, "the program to start", func() bool { _, err := readState(state); return err == nil })
	begin = time.Now()
	if err := ts.Stop(stubborn); err != nil {
		t.Fatal(err)
	}
	if d := time.Since(begin); d < ts.stopWait {
		t.Errorf("Stop returned after %v, before its %v wait", d, ts.stopWait)
	}
	if st, _ := readState(state); st.SIGINT != 1 {
		t.Errorf("the program got %d SIGINTs, want the one Ctrl-C", st.SIGINT)
	}
	if exit, err := ts.Exit(stubborn); err != nil || exit == nil || !exit.Lost {
		t.Errorf("Exit after Stop = %+v, %v; want the session gone", exit, err)
	}

	// Stopping a session that is gone is not an error.
	if err := ts.Stop(quick); err != nil {
		t.Errorf("Stop of a stopped session: %v", err)
	}
	if exit, err := ts.Exit(keep); err != nil || exit != nil {
		t.Errorf("another session was disturbed: Exit = %+v, %v", exit, err)
	}
}

// Sessions keep running after the process that started them exits (SC-007).
func TestIntegrationSessionsOutliveTheirStarter(t *testing.T) {
	ts := newTestServer(t)
	focus := filepath.Join(ts.dir, "focus bin", "focus")
	cmd := exec.Command(testBinary(t))
	cmd.Env = append(os.Environ(), roleEnv+"="+roleStart,
		startEnv+"="+strings.Join([]string{ts.socket, ts.config, focus, "outlive", ts.dir}, "\n"))
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the starter failed: %v: %s", err, out.String())
		}
	case <-time.After(30 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("the starter did not exit; output: %s", out.String())
	}

	time.Sleep(300 * time.Millisecond)
	tg := host.Target("outlive")
	if exit, err := ts.Exit(tg); err != nil || exit != nil {
		t.Fatalf("after its starter exited, Exit = %+v, %v; want the program running", exit, err)
	}
	pid, err := strconv.Atoi(ts.tmux("display-message", "-p", "-t", paneTarget(tg), "#{pane_pid}"))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		t.Errorf("the session's program %d is not running: %v", pid, err)
	}
	if got := ts.tmux("show-environment", "-t", sessionTarget(tg), "FOCUS_SESSION"); got != "FOCUS_SESSION=outlive" {
		t.Errorf("session environment = %q, want FOCUS_SESSION=outlive", got)
	}
}

func waitFor(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(waitLimit)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// drain copies a pty's output into buf until the read fails.
func drain(f *os.File, buf *syncBuffer) {
	b := make([]byte, 4096)
	for {
		n, err := f.Read(b)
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
