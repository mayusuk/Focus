package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

const testUUID = "6A1D2B9C-0E3F-4A5B-8C7D-9E0F1A2B3C4D"

func mapEnv(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestParseITermSessionID(t *testing.T) {
	for _, tc := range []struct {
		in, want string
		ok       bool
	}{
		{"w0t1p0:" + testUUID, testUUID, true},
		{"w12t3p4:" + strings.ToLower(testUUID), testUUID, true},
		{testUUID, testUUID, true},
		{"", "", false},
		{"w0t1p0:", "", false},
		{"w0t1p0:not-a-uuid", "", false},
		{"w0t1p0:" + testUUID + "x", "", false},
	} {
		got, err := ParseITermSessionID(tc.in)
		if (err == nil) != tc.ok || got != tc.want {
			t.Errorf("ParseITermSessionID(%q) = %q, %v; want %q, ok=%v", tc.in, got, err, tc.want, tc.ok)
		}
	}
}

func TestDetectWindow(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		tty  string
		want WindowRef
	}{
		{"iTerm2", map[string]string{"TERM_PROGRAM": AppITerm2, "ITERM_SESSION_ID": "w0t0p0:" + testUUID}, "/dev/ttys004",
			WindowRef{App: AppITerm2, ITermID: testUUID, TTY: "/dev/ttys004"}},
		{"Terminal.app", map[string]string{"TERM_PROGRAM": AppTerminal}, "/dev/ttys007",
			WindowRef{App: AppTerminal, TTY: "/dev/ttys007"}},
		// The ID may be stale: tmux does not refresh it on re-attach.
		{"tmux inside iTerm2", map[string]string{"TERM_PROGRAM": "tmux", "TMUX": "/tmp/x,1,0", "ITERM_SESSION_ID": "w0t0p0:" + testUUID}, "/dev/ttys009",
			WindowRef{App: "tmux", TTY: "/dev/ttys009", InTmux: true}},
		{"tmux inside Terminal.app", map[string]string{"TERM_PROGRAM": "tmux", "TMUX": "/tmp/x,1,0"}, "/dev/ttys010",
			WindowRef{App: "tmux", TTY: "/dev/ttys010", InTmux: true}},
		{"no tty", map[string]string{"TERM_PROGRAM": AppTerminal}, "not a tty",
			WindowRef{App: AppTerminal}},
		{"other terminal", map[string]string{"TERM_PROGRAM": "vscode"}, "/dev/ttys001",
			WindowRef{App: "vscode", TTY: "/dev/ttys001"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectWindow(mapEnv(tc.env), tc.tty); got != tc.want {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestParseWindowRef(t *testing.T) {
	for _, tc := range []struct {
		name, json string
		ok         bool
	}{
		{"iTerm2", `{"pid":42,"app":"iTerm.app","iterm_id":"` + testUUID + `"}`, true},
		{"Terminal.app", `{"pid":42,"app":"Apple_Terminal","tty":"/dev/ttys003"}`, true},
		{"truncated", `{"pid":42,"app":"iTerm.app"`, false},
		{"no pid", `{"app":"Apple_Terminal","tty":"/dev/ttys003"}`, false},
		{"iTerm2 without id", `{"pid":42,"app":"iTerm.app"}`, false},
		{"Terminal.app without tty", `{"pid":42,"app":"Apple_Terminal"}`, false},
		{"Terminal.app in tmux", `{"pid":42,"app":"Apple_Terminal","tty":"/dev/ttys003","in_tmux":true}`, false},
		{"iTerm2 in tmux", `{"pid":42,"app":"iTerm.app","iterm_id":"` + testUUID + `","in_tmux":true}`, false},
		{"tmux", `{"pid":42,"app":"tmux","tty":"/dev/ttys003","in_tmux":true}`, false},
		{"other terminal", `{"pid":42,"app":"WarpTerminal","tty":"/dev/ttys003"}`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := ParseWindowRef([]byte(tc.json))
			if (err == nil) != tc.ok {
				t.Errorf("err = %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

func TestChoose(t *testing.T) {
	now := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	w := WindowRef{PID: 42, App: AppITerm2, ITermID: testUUID}
	alive := func(pid int) bool { return pid == 42 }
	for _, tc := range []struct {
		name     string
		w        WindowRef
		recorded bool
		err      error
		beat     time.Time
		want     Action
	}{
		{"running", w, true, nil, now.Add(-time.Second), ActionRaise},
		{"nothing recorded", WindowRef{}, false, nil, time.Time{}, ActionOpen},
		{"unreadable state", w, true, errors.New("state file: bad"), now, ActionOpen},
		{"process gone", WindowRef{PID: 7, App: AppITerm2, ITermID: testUUID}, true, nil, now, ActionOpen},
		{"stale heartbeat (pid reused)", w, true, nil, now.Add(-staleAfter - time.Second), ActionOpen},
		{"heartbeat just inside", w, true, nil, now.Add(-staleAfter), ActionRaise},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, why := Choose(tc.w, tc.recorded, tc.err, tc.beat, now, alive)
			if got != tc.want {
				t.Errorf("Choose = %s (%s), want %s", got, why, tc.want)
			}
		})
	}
}

// scriptAndArgv splits an osascript argument list into its script lines and
// the argv after them.
func scriptAndArgv(t *testing.T, args []string) (script string, argv []string) {
	t.Helper()
	var lines []string
	i := 0
	for ; i+1 < len(args) && args[i] == "-e"; i += 2 {
		lines = append(lines, args[i+1])
	}
	if len(lines) == 0 || lines[0] != "on run argv" || lines[len(lines)-1] != "end run" {
		t.Fatalf("script does not take argv: %q", lines)
	}
	return strings.Join(lines, "\n"), args[i:]
}

func TestRaiseArgs(t *testing.T) {
	script, argv := scriptAndArgv(t, must(RaiseArgs(WindowRef{PID: 1, App: AppITerm2, ITermID: testUUID})))
	if !slices.Equal(argv, []string{testUUID}) {
		t.Errorf("iTerm2 argv = %q", argv)
	}
	for _, want := range []string{`tell application "iTerm2"`, "id of s", "select w", "tell t to select", "tell s to select", "miniaturized", "activate"} {
		if !strings.Contains(script, want) {
			t.Errorf("iTerm2 script lacks %q", want)
		}
	}

	script, argv = scriptAndArgv(t, must(RaiseArgs(WindowRef{PID: 1, App: AppTerminal, TTY: "/dev/ttys003"})))
	if !slices.Equal(argv, []string{"/dev/ttys003"}) {
		t.Errorf("Terminal.app argv = %q", argv)
	}
	for _, want := range []string{`tell application "Terminal"`, "tty of t", "set selected tab of w to t", "set index of w to 1", "miniaturized", "activate"} {
		if !strings.Contains(script, want) {
			t.Errorf("Terminal.app script lacks %q", want)
		}
	}

	if _, err := RaiseArgs(WindowRef{PID: 1, App: "vscode", TTY: "/dev/ttys003"}); err == nil {
		t.Error("RaiseArgs accepted an unknown terminal")
	}
}

func TestOpenArgs(t *testing.T) {
	script, argv := scriptAndArgv(t, OpenArgs(true, "/opt/spike dir/r3", "/tmp/state dir", "api's fix"))
	want := `env 'FOCUS_SPIKE_DIR=/tmp/state dir' '/opt/spike dir/r3' tui 'api'\''s fix'`
	if !slices.Equal(argv, []string{want}) {
		t.Errorf("argv = %q, want %q", argv, want)
	}
	for _, want := range []string{`application "iTerm2" is running`, "create window with default profile", "write text cmd"} {
		if !strings.Contains(script, want) {
			t.Errorf("open script lacks %q", want)
		}
	}
	tscript, targv := scriptAndArgv(t, OpenArgs(false, "/opt/spike dir/r3", "/tmp/state dir", "api's fix"))
	if !slices.Equal(targv, []string{want}) || !strings.Contains(tscript, `tell application "Terminal"`) ||
		!strings.Contains(tscript, "do script cmd") || strings.Contains(tscript, "iTerm2") {
		t.Errorf("Terminal.app open: %q %s", targv, tscript)
	}
	// The command must survive a real shell unchanged.
	out, err := exec.Command("/bin/sh", "-c", "for a in "+strings.TrimPrefix(want, "env ")+`; do printf '[%s]' "$a"; done`).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := string(out); got != "[FOCUS_SPIKE_DIR=/tmp/state dir][/opt/spike dir/r3][tui][api's fix]" {
		t.Errorf("shell split the command as %s", got)
	}
}

// TestScriptsCompile compiles each AppleScript with osacompile, which loads
// the target app's dictionary but sends it no events, so nothing on screen
// changes. iTerm2's terms only compile where iTerm2 is installed.
func TestScriptsCompile(t *testing.T) {
	if _, err := exec.LookPath("osacompile"); err != nil {
		t.Skip("osacompile not on PATH (not macOS)")
	}
	// The same check open makes, so a script open would run is never skipped.
	haveITerm := ITermInstalled(os.Getenv("HOME"), defaultEnv().exists)
	for name, tc := range map[string]struct {
		script []string
		iterm  bool
	}{
		"raise iTerm2":   {raiseITermScript, true},
		"open iTerm2":    {openITermScript, true},
		"raise Terminal": {raiseTerminalScript, false},
		"open Terminal":  {openTerminalScript, false},
		"fallback":       {fallbackScript, false},
	} {
		t.Run(name, func(t *testing.T) {
			if tc.iterm && !haveITerm {
				t.Skip("iTerm2 is not installed, so its terms cannot compile")
			}
			out := filepath.Join(t.TempDir(), "s.scpt")
			args := append([]string{"-o", out}, osascriptArgs(tc.script)...)
			if b, err := exec.Command("osacompile", args...).CombinedOutput(); err != nil {
				t.Errorf("osacompile: %v\n%s", err, b)
			}
		})
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"plain":         "plain",
		"/a/b-c_d.e":    "/a/b-c_d.e",
		"":              "''",
		"two words":     "'two words'",
		"it's":          `'it'\''s'`,
		"$(rm -rf ~)":   `'$(rm -rf ~)'`,
		"a;b|c&d`e`":    "'a;b|c&d`e`'",
		"line\nbreak":   "'line\nbreak'",
		`back\slash"q"`: `'back\slash"q"'`,
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}

func TestNoteText(t *testing.T) {
	one := Note{Session: "api-fix", Body: "Allow Bash: rm -rf node_modules?"}
	if one.Title() != "Focus: api-fix needs you" || one.Message() != "api-fix: Allow Bash: rm -rf node_modules?" {
		t.Errorf("one: %q / %q", one.Title(), one.Message())
	}
	three := Note{Session: "api-fix", Count: 3}
	if three.Title() != "Focus: 3 sessions need you" || three.Message() != "api-fix: Blocked" {
		t.Errorf("three: %q / %q", three.Title(), three.Message())
	}
}

func TestTerminalNotifierArgs(t *testing.T) {
	n := Note{Session: "api-fix", Body: "exited with status 1", Count: 2}
	click := ClickCommand("/Users/me/bin/r3", "/var/folders/x/T/focus-r3-spike", "api-fix")
	if want := "env FOCUS_SPIKE_DIR=/var/folders/x/T/focus-r3-spike /Users/me/bin/r3 open api-fix >>/var/folders/x/T/focus-r3-spike/click.log 2>&1"; click != want {
		t.Errorf("click = %q\nwant    %q", click, want)
	}
	got := TerminalNotifierArgs(n, click)
	want := []string{
		"-group", "focus",
		"-title", "Focus: 2 sessions need you",
		"-message", "api-fix: exited with status 1",
		"-execute", click,
	}
	if !slices.Equal(got, want) {
		t.Errorf("args = %q\nwant   %q", got, want)
	}
	for _, banned := range []string{"-ignoreDnD", "-sender", "-activate"} {
		if slices.Contains(got, banned) {
			t.Errorf("args contain %s", banned)
		}
	}
}

func TestClickCommandQuotesSession(t *testing.T) {
	click := ClickCommand("/bin/echo", "/tmp/d", "x; touch /tmp/pwned")
	if !strings.Contains(click, `open 'x; touch /tmp/pwned' >>`) {
		t.Errorf("session not quoted: %s", click)
	}
}

func TestFallbackArgs(t *testing.T) {
	script, argv := scriptAndArgv(t, FallbackArgs(Note{Session: `say "hi"`, Body: "x"}))
	if !strings.Contains(script, "display notification (item 2 of argv) with title (item 1 of argv)") {
		t.Errorf("script = %s", script)
	}
	if !slices.Equal(argv, []string{`Focus: say "hi" needs you`, `say "hi": x`}) {
		t.Errorf("argv = %q", argv)
	}
}

func must[T any](v T, err error) T {
	if err != nil {
		panic(err)
	}
	return v
}

func TestRequests(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if reqs, off, err := s.ReadRequests(0); err != nil || len(reqs) != 0 || off != 0 {
		t.Fatalf("empty: %v %d %v", reqs, off, err)
	}
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	for _, sess := range []string{"a", "b"} {
		if err := s.AddRequest(Request{Session: sess, At: at}); err != nil {
			t.Fatal(err)
		}
	}
	reqs, off, err := s.ReadRequests(0)
	if err != nil || len(reqs) != 2 || reqs[0].Session != "a" || reqs[1].Session != "b" {
		t.Fatalf("got %v, %v", reqs, err)
	}
	// A half-written line waits for the next read.
	f, _ := os.OpenFile(s.requestsPath(), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`{"session":"c",`)
	f.Close()
	if reqs, off2, _ := s.ReadRequests(off); len(reqs) != 0 || off2 != off {
		t.Fatalf("partial line read: %v %d", reqs, off2)
	}
	f, _ = os.OpenFile(s.requestsPath(), os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString(`"at":"2026-12-17T10:00:00Z"}` + "\n")
	f.Close()
	if reqs, _, _ := s.ReadRequests(off); len(reqs) != 1 || reqs[0].Session != "c" {
		t.Fatalf("completed line: %v", reqs)
	}
	if s.RequestsEnd() == 0 {
		t.Error("RequestsEnd is 0")
	}
}

func TestRecordLoadForget(t *testing.T) {
	s := Store{Dir: t.TempDir()}
	if _, _, ok, err := s.Load(); ok || err != nil {
		t.Fatalf("empty Load: ok=%v err=%v", ok, err)
	}
	w := WindowRef{PID: 42, App: AppTerminal, TTY: "/dev/ttys003"}
	if err := s.Record(w); err != nil {
		t.Fatal(err)
	}
	beat := time.Now().Add(-time.Minute).Truncate(time.Second)
	if err := s.Heartbeat(beat); err != nil {
		t.Fatal(err)
	}
	got, gotBeat, ok, err := s.Load()
	if !ok || err != nil || got != w || !gotBeat.Equal(beat) {
		t.Fatalf("Load = %+v %v %v %v", got, gotBeat, ok, err)
	}
	s.Forget(43) // another stand-in's pid: keep the file
	if _, _, ok, _ := s.Load(); !ok {
		t.Fatal("Forget removed another pid's state")
	}
	s.Forget(42)
	if _, _, ok, _ := s.Load(); ok {
		t.Fatal("Forget kept its own state")
	}
}

// fakeEnv records the programs run instead of running them.
type fakeEnv struct {
	mu   sync.Mutex
	runs [][]string
	fail error
}

func (f *fakeEnv) env(dir string, extra map[string]string) env {
	vars := map[string]string{"FOCUS_SPIKE_DIR": dir}
	for k, v := range extra {
		vars[k] = v
	}
	return env{
		getenv:   mapEnv(vars),
		now:      time.Now,
		alive:    func(pid int) bool { return pid == 4242 },
		lookPath: func(string) (string, error) { return "", exec.ErrNotFound },
		exe:      func() (string, error) { return "/abs/r3", nil },
		tty:      func() string { return "/dev/ttys003" },
		pid:      4242,
		exists:   func(p string) bool { return p == "/Applications/iTerm.app" },
		poll:     10 * time.Millisecond,
		runCmd: func(name string, args ...string) ([]byte, error) {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.runs = append(f.runs, append([]string{name}, args...))
			return []byte("ok\n"), f.fail
		},
	}
}

func (f *fakeEnv) last(t *testing.T) []string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.runs) == 0 {
		t.Fatal("nothing was run")
	}
	return f.runs[len(f.runs)-1]
}

func TestNotifyCommand(t *testing.T) {
	dir := t.TempDir()
	f := &fakeEnv{}
	e := f.env(dir, nil)
	var out, errb bytes.Buffer

	// terminal-notifier missing: AppleScript fallback.
	if code := run(context.Background(), []string{"notify", "api-fix", "needs", "approval"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if got := f.last(t); got[0] != "osascript" || !slices.Contains(got, "api-fix: needs approval") {
		t.Errorf("fallback ran %q", got)
	}

	// terminal-notifier present.
	e.lookPath = func(string) (string, error) { return "/opt/homebrew/bin/terminal-notifier", nil }
	if code := run(context.Background(), []string{"notify", "-count", "2", "api-fix"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := f.last(t)
	if got[0] != "/opt/homebrew/bin/terminal-notifier" || !slices.Contains(got, "Focus: 2 sessions need you") {
		t.Errorf("ran %q", got)
	}
	if i := slices.Index(got, "-execute"); i < 0 || !strings.Contains(got[i+1], "/abs/r3 open api-fix") || !strings.Contains(got[i+1], "FOCUS_SPIKE_DIR="+dir) {
		t.Errorf("click action = %q", got)
	}

	// -fallback forces AppleScript.
	if code := run(context.Background(), []string{"notify", "-fallback", "api-fix"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if got := f.last(t); got[0] != "osascript" {
		t.Errorf("-fallback ran %q", got)
	}

	// A failing notifier is an error, and is logged.
	f.fail = errors.New("exit status 1")
	if code := run(context.Background(), []string{"notify", "api-fix"}, e, &out, &errb); code != 1 {
		t.Errorf("failing notifier: exit %d", code)
	}
	if log, _ := os.ReadFile(filepath.Join(dir, "click.log")); !strings.Contains(string(log), "exit status 1") {
		t.Errorf("click.log lacks the failure:\n%s", log)
	}
}

func TestOpenRaisesRunningStandIn(t *testing.T) {
	dir := t.TempDir()
	f := &fakeEnv{}
	e := f.env(dir, nil)
	s := Store{Dir: dir}
	if err := s.Record(WindowRef{PID: 4242, App: AppITerm2, ITermID: testUUID}); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"open", "api-fix"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := f.last(t)
	if got[0] != "osascript" || got[len(got)-1] != testUUID {
		t.Errorf("ran %q", got)
	}
	reqs, _, _ := s.ReadRequests(0)
	if len(reqs) != 1 || reqs[0].Session != "api-fix" {
		t.Errorf("requests = %v", reqs)
	}
	log, _ := os.ReadFile(filepath.Join(dir, "click.log"))
	for _, want := range []string{"open session=api-fix cwd=", "PATH=", "action=raise"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("click.log lacks %q:\n%s", want, log)
		}
	}
}

func TestOpenStartsNewWindowWhenNotRunning(t *testing.T) {
	dir := t.TempDir()
	f := &fakeEnv{}
	e := f.env(dir, nil)
	s := Store{Dir: dir}
	// A stand-in whose process is gone.
	if err := s.Record(WindowRef{PID: 7, App: AppTerminal, TTY: "/dev/ttys003"}); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"open", "api-fix"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	got := f.last(t)
	if want := "env FOCUS_SPIKE_DIR=" + dir + " /abs/r3 tui api-fix"; got[len(got)-1] != want {
		t.Errorf("command = %q, want %q", got[len(got)-1], want)
	}
	if reqs, _, _ := s.ReadRequests(0); len(reqs) != 0 {
		t.Errorf("open wrote a request for a stand-in that is gone: %v", reqs)
	}
	if !strings.Contains(strings.Join(got, "\n"), "create window with default profile") {
		t.Errorf("did not open in iTerm2: %q", got)
	}

	// Without iTerm2, the new window is Terminal.app's.
	e.exists = func(string) bool { return false }
	if code := run(context.Background(), []string{"open", "api-fix"}, e, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	if got := f.last(t); !slices.Contains(got, "do script cmd") {
		t.Errorf("did not open in Terminal.app: %q", got)
	}
}

func TestITermInstalled(t *testing.T) {
	in := func(paths ...string) func(string) bool {
		return func(p string) bool { return slices.Contains(paths, p) }
	}
	if !ITermInstalled("/Users/me", in("/Applications/iTerm.app")) {
		t.Error("missed /Applications")
	}
	if !ITermInstalled("/Users/me", in("/Users/me/Applications/iTerm.app")) {
		t.Error("missed ~/Applications")
	}
	if ITermInstalled("", in("/Applications/Terminal.app", "/Applications/iTerm.app/x")) {
		t.Error("found iTerm2 where there is none")
	}
}

func TestOpenReportsRaiseFailure(t *testing.T) {
	dir := t.TempDir()
	f := &fakeEnv{fail: errors.New("exit status 1")}
	e := f.env(dir, nil)
	Store{Dir: dir}.Record(WindowRef{PID: 4242, App: AppTerminal, TTY: "/dev/ttys003"})
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"open", "x"}, e, &out, &errb); code != 1 {
		t.Errorf("exit %d, want 1", code)
	}
	// The stand-in must not print "open session x" for a raise that failed.
	if reqs, _, _ := (Store{Dir: dir}).ReadRequests(0); len(reqs) != 0 {
		t.Errorf("a failed raise wrote a request: %v", reqs)
	}
	if log, _ := os.ReadFile(filepath.Join(dir, "click.log")); !strings.Contains(string(log), "err=exit status 1") {
		t.Errorf("click.log lacks the failure:\n%s", log)
	}
}

func TestTUIRecordsAndPrintsRequests(t *testing.T) {
	dir := t.TempDir()
	f := &fakeEnv{}
	e := f.env(dir, map[string]string{"TERM_PROGRAM": AppITerm2, "ITERM_SESSION_ID": "w0t2p0:" + testUUID})
	s := Store{Dir: dir}
	s.AddRequest(Request{Session: "before-start", At: time.Now()}) // must be skipped

	ctx, cancel := context.WithCancel(context.Background())
	pr, pw, _ := os.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- run(ctx, []string{"tui", "api-fix"}, e, pw, os.Stderr)
		pw.Close()
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if w, _, ok, err := s.Load(); ok && err == nil {
			if w.PID != 4242 || w.ITermID != testUUID || w.Session != "api-fix" {
				t.Fatalf("recorded %+v", w)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in never recorded its window")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := s.AddRequest(Request{Session: "db-migrate", At: time.Now()}); err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	chunk := make([]byte, 4096)
	for !strings.Contains(buf.String(), "open session db-migrate") {
		if time.Now().After(deadline) {
			t.Fatalf("request never printed; output:\n%s", buf.String())
		}
		pr.SetReadDeadline(time.Now().Add(100 * time.Millisecond))
		n, _ := pr.Read(chunk)
		buf.Write(chunk[:n])
	}
	cancel()
	if code := <-done; code != 0 {
		t.Errorf("tui exit %d", code)
	}
	rest, _ := readAll(pr)
	buf.Write(rest)
	if strings.Contains(buf.String(), "before-start") {
		t.Errorf("printed a request made before it started:\n%s", buf.String())
	}
	if _, _, ok, _ := s.Load(); ok {
		t.Error("state file left behind after quit")
	}
}

func readAll(f *os.File) ([]byte, error) {
	f.SetReadDeadline(time.Now().Add(time.Second))
	var b bytes.Buffer
	_, err := b.ReadFrom(f)
	return b.Bytes(), err
}

func TestUsage(t *testing.T) {
	e := (&fakeEnv{}).env(t.TempDir(), nil)
	for _, args := range [][]string{nil, {"open"}, {"open", ""}, {"tui", "a", "b"}, {"where", "x"}, {"bogus"}} {
		var out, errb bytes.Buffer
		if code := run(context.Background(), args, e, &out, &errb); code != 2 {
			t.Errorf("%q: exit %d, want 2", args, code)
		}
	}
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"notify"}, e, &out, &errb); code != 1 {
		t.Errorf("notify without a session: exit %d, want 1", code)
	}
}

func TestWhere(t *testing.T) {
	dir := t.TempDir()
	e := (&fakeEnv{}).env(dir, nil)
	var out, errb bytes.Buffer
	if code := run(context.Background(), []string{"where"}, e, &out, &errb); code != 0 || !strings.Contains(out.String(), "open would open: no stand-in recorded") {
		t.Errorf("exit %d: %s%s", code, out.String(), errb.String())
	}
	Store{Dir: dir}.Record(WindowRef{PID: 4242, App: AppTerminal, TTY: "/dev/ttys003"})
	out.Reset()
	run(context.Background(), []string{"where"}, e, &out, &errb)
	if !strings.Contains(out.String(), "open would raise") {
		t.Errorf("where: %s", out.String())
	}
}
