package main

import (
	"bytes"
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
)

// focusBin is a focus binary built from this package for the tests that run
// it as a process, as agents and tmux do, and fakeagentBin is test/fakeagent.
var focusBin, fakeagentBin string

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "focus-cmd-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	focusBin = filepath.Join(dir, "focus")
	if err := goBuild(focusBin, "."); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	fakeagentBin = filepath.Join(dir, "fakeagent")
	if err := goBuild(fakeagentBin, "../../test/fakeagent"); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	// Tests time what these two do, so their slow first start happens here.
	for _, c := range [][]string{{focusBin, "--version"}, {fakeagentBin, "--agent", "codex", "--version"}} {
		if err := runOnce(c[0], c[1:]...); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.RemoveAll(dir)
			os.Exit(1)
		}
	}
	// The focus processes the tests run must not put real notifications on a
	// developer's screen, nor ask macOS or a terminal anything.
	bin := filepath.Join(dir, "bin")
	if err := stubSystem(bin); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.RemoveAll(dir)
		os.Exit(1)
	}
	os.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	code := m.Run()
	os.RemoveAll(dir)
	os.Exit(code)
}

// stubSystem fills the folder dir with a terminal-notifier that posts
// nothing, and an osascript and lsappinfo that fail.
func stubSystem(dir string) error {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	for name, script := range map[string]string{
		"terminal-notifier": "#!/bin/sh\nexit 0\n",
		"osascript":         "#!/bin/sh\necho 'osascript stub: not in tests' >&2\nexit 1\n",
		"lsappinfo":         "#!/bin/sh\necho 'lsappinfo stub: not in tests' >&2\nexit 1\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			return err
		}
	}
	return nil
}

func goBuild(out, pkg string) error {
	cmd := exec.Command("go", "build", "-o", out, pkg)
	if b, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build %s: %v\n%s", pkg, err, b)
	}
	return nil
}

// runOnce runs a program to its end, however long it takes. macOS checks a new
// executable when it first starts, which can take seconds on a busy machine, so
// a test that times one runs it once before.
func runOnce(path string, args ...string) error {
	if b, err := exec.Command(path, args...).CombinedOutput(); err != nil {
		return fmt.Errorf("first run of %s: %v\n%s", path, err, b)
	}
	return nil
}

// notifierFunc is a notify.Notifier.
type notifierFunc func(group, title, body, onClick string) error

func (f notifierFunc) Notify(group, title, body, onClick string) error {
	return f(group, title, body, onClick)
}

// testApp is an app with captured streams and stdin from in, whose
// notifications go nowhere, and whose hooks are run by an agent with no
// terminal, whatever runs the tests.
func testApp(in string) (*app, *bytes.Buffer, *bytes.Buffer) {
	var stdout, stderr bytes.Buffer
	a := newApp()
	a.stdin = strings.NewReader(in)
	a.stdout, a.stderr = &stdout, &stderr
	a.capture = func(string, int) (string, error) { return "", fmt.Errorf("no tmux in this test") }
	a.paneState = func(string) core.PaneState { return core.PaneUnknown }
	a.notifier = notifierFunc(func(_, _, _, _ string) error { return nil })
	a.front = func(context.Context, terminal.WindowRef) (terminal.Placement, error) { return terminal.NotInFront, nil }
	a.processes = processTree{os.Getppid(): {Name: "claude"}}
	return a, &stdout, &stderr
}

func TestRunVersion(t *testing.T) {
	for _, arg := range []string{"--version", "version"} {
		t.Run(arg, func(t *testing.T) {
			a, stdout, stderr := testApp("")
			if code := a.run([]string{arg}); code != 0 {
				t.Fatalf("exit code = %d, want 0", code)
			}
			if got, want := stdout.String(), "focus dev\n"; got != want {
				t.Errorf("stdout = %q, want %q", got, want)
			}
			if stderr.Len() != 0 {
				t.Errorf("stderr = %q, want empty", stderr.String())
			}
		})
	}
}

func TestRunVersionFromLdflags(t *testing.T) {
	old := version
	version = "1.2.3"
	t.Cleanup(func() { version = old })

	a, stdout, _ := testApp("")
	if code := a.run([]string{"--version"}); code != 0 {
		t.Fatalf("exit code = %d, want 0", code)
	}
	if got, want := stdout.String(), "focus 1.2.3\n"; got != want {
		t.Errorf("stdout = %q, want %q", got, want)
	}
}

func TestRunUnrecognised(t *testing.T) {
	cases := map[string]struct {
		args []string
		says string
	}{
		"unknown flag":    {[]string{"--help"}, "not built yet"},
		"unknown cmd":     {[]string{"dispatch"}, "not built yet"},
		"status + more":   {[]string{"status", "now"}, "usage: focus status"},
		"version + more":  {[]string{"--version", "extra"}, "not built yet"},
		"-version":        {[]string{"-version"}, "not built yet"},
		"hook alone":      {[]string{"hook"}, "usage: focus hook"},
		"hook gemini":     {[]string{"hook", "gemini"}, "usage: focus hook claude | focus hook codex | focus hook tmux"},
		"hook codex more": {[]string{"hook", "codex", "Stop"}, "usage: focus hook"},
		"hook tmux":       {[]string{"hook", "tmux", "pane-died", "s", "0"}, "usage: focus hook"},
		"hook tmux other": {[]string{"hook", "tmux", "client-focus-in", "s", "0", ""}, "usage: focus hook"},
		"focus, no tty":   {[]string{"hook", "tmux", "client-focus-out"}, "usage: focus hook"},
		"pane focus":      {[]string{"hook", "tmux", "pane-focus-in", "/dev/ttys003"}, "usage: focus hook"},
		"done + more":     {[]string{"done", "now"}, "usage: focus done"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			a, stdout, stderr := testApp("")
			if code := a.run(c.args); code == 0 {
				t.Fatalf("exit code = 0, want non-zero")
			}
			if stdout.Len() != 0 {
				t.Errorf("stdout = %q, want empty", stdout.String())
			}
			msg := stderr.String()
			if !strings.HasSuffix(msg, "\n") || strings.Count(msg, "\n") != 1 {
				t.Errorf("stderr = %q, want one line", msg)
			}
			if !strings.Contains(msg, c.says) {
				t.Errorf("stderr = %q, want it to say %q", msg, c.says)
			}
		})
	}
}

// home is a FOCUS_HOME for one test, with a store holding the sessions
// given. FOCUS_SESSION starts unset.
type home struct {
	t   *testing.T
	dir string
}

func newHome(t *testing.T, sessions ...store.Session) *home {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	h := &home{t: t, dir: filepath.Join(root, "focus-home")}
	t.Setenv("FOCUS_HOME", h.dir)
	t.Setenv(SessionEnv, "")
	if len(sessions) > 0 {
		st := h.open()
		for _, s := range sessions {
			if _, err := st.InsertSession(context.Background(), s); err != nil {
				t.Fatal(err)
			}
		}
		st.Close()
	}
	return h
}

func (h *home) db() string  { return filepath.Join(h.dir, "focus.db") }
func (h *home) log() string { return filepath.Join(h.dir, "focus.log") }

func (h *home) open() *store.Store {
	h.t.Helper()
	st, err := store.Open(context.Background(), h.db())
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}

func (h *home) session(id string) store.Session {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	s, err := st.GetSession(context.Background(), id)
	if err != nil {
		h.t.Fatal(err)
	}
	return s
}

func (h *home) events(id string) []store.Event {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	evs, err := st.EventsSince(context.Background(), id, time.Time{})
	if err != nil {
		h.t.Fatal(err)
	}
	return evs
}

func (h *home) changes() int64 {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	n, err := st.Changes(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return n
}

func (h *home) logLines() []string {
	h.t.Helper()
	b, err := os.ReadFile(h.log())
	if os.IsNotExist(err) {
		return nil
	}
	if err != nil {
		h.t.Fatal(err)
	}
	return strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
}

// payload reads a recorded Claude Code hook payload.
func payload(t *testing.T, name string) string {
	t.Helper()
	return agentPayload(t, "claude", name)
}

// agentPayload reads a recorded hook payload of the agent's.
func agentPayload(t *testing.T, agent, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "..", "internal", "agent", agent, "testdata", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// failingReader fails the test if anything reads it.
type failingReader struct{ t *testing.T }

func (r failingReader) Read([]byte) (int, error) {
	r.t.Error("the hook read its input")
	return 0, io.EOF
}
