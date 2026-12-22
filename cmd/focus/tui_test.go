package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/tui"
)

// fakeTUI stands in for tui.Run: it records what it got and returns err.
type fakeTUI struct {
	calls int
	opts  tui.RunOptions
	// during runs while the fake TUI "runs".
	during func()
	err    error
}

// tuiApp is an app for focus with no arguments, in a fresh data directory,
// with $TMUX as given and a fake TUI.
func tuiApp(t *testing.T, tmux string) (*app, *fakeTUI, config.Paths) {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "Focus")
	t.Setenv(config.HomeEnv, dir)
	a, _, _ := testApp("")
	a.getenv = func(k string) string {
		if k == "TMUX" {
			return tmux
		}
		return os.Getenv(k)
	}
	fake := &fakeTUI{}
	a.runTUI = func(_ context.Context, opts tui.RunOptions) error {
		fake.calls++
		fake.opts = opts
		if fake.during != nil {
			fake.during()
		}
		return fake.err
	}
	return a, fake, config.Paths{Dir: dir}
}

func TestTUIStarts(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	fake.during = func() {
		// While the TUI runs, it holds the lock with its pid.
		_, err := tui.TakeLock(paths.Lock(), 1)
		var open *tui.AlreadyOpenError
		if !errors.As(err, &open) || open.PID != os.Getpid() {
			t.Errorf("TakeLock while the TUI runs = %v, want it held by pid %d", err, os.Getpid())
		}
		if fake.opts.Store == nil {
			t.Error("the TUI got no store")
		}
	}
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if fake.calls != 1 {
		t.Fatalf("the TUI ran %d times, want once", fake.calls)
	}
	if fake.opts.PID != os.Getpid() {
		t.Errorf("the TUI got pid %d, want %d", fake.opts.PID, os.Getpid())
	}
	if _, err := os.Stat(paths.DB()); err != nil {
		t.Errorf("the database wasn't created: %v", err)
	}
	// Once it quits, the lock is free.
	l, err := tui.TakeLock(paths.Lock(), 1)
	if err != nil {
		t.Fatalf("TakeLock after the TUI quit: %v", err)
	}
	l.Release()
}

// TestTUIOpensOnProjects: the TUI opens on the Projects view, reading
// config.toml from the data directory, with the shell's other views after
// it.
func TestTUIOpensOnProjects(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	views := fake.opts.Views
	if len(views) != 3 || views[0].ID() != tui.Projects || views[1].ID() != tui.Project || views[2].ID() != tui.Diff {
		t.Fatalf("the TUI got views %v, want Projects, Project and Diff", views)
	}
	if _, ok := views[2].(*tui.DiffView); !ok {
		t.Errorf("the third view is %T, want the Diff view", views[2])
	}
	pv, ok := views[0].(*tui.ProjectsView)
	if !ok {
		t.Fatalf("the first view is %T, want the Projects view", views[0])
	}
	if got := pv.ConfigFile(); got != paths.Config() {
		t.Errorf("the Projects view reads %s, want %s", got, paths.Config())
	}
}

// TestTUIActionLog: with FOCUS_ACTION_LOG set, the TUI appends the name of
// each action a key runs to that file; unset, it is told of none.
func TestTUIActionLog(t *testing.T) {
	a, fake, _ := tuiApp(t, "")
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if fake.opts.KeyAction != nil {
		t.Error("without FOCUS_ACTION_LOG the TUI got a KeyAction")
	}

	log := filepath.Join(t.TempDir(), "actions.log")
	t.Setenv(ActionLogEnv, log)
	a, fake, _ = tuiApp(t, "")
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if fake.opts.KeyAction == nil {
		t.Fatal("with FOCUS_ACTION_LOG the TUI got no KeyAction")
	}
	fake.opts.KeyAction("down")
	fake.opts.KeyAction("jump-next-blocked")
	b, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := string(b), "down\njump-next-blocked\n"; got != want {
		t.Errorf("the action log holds %q, want %q", got, want)
	}
}

// actionLog drops a write it can't make rather than fail the key press.
func TestActionLogIgnoresAFileItCannotWrite(t *testing.T) {
	if actionLog("") != nil {
		t.Error("actionLog(\"\") is not nil")
	}
	actionLog(filepath.Join(t.TempDir(), "no-such-dir", "actions.log"))("down")
}

// TestTUIHookOffers: the TUI's hooks offer is focus hooks install's
// changes, one for each agent, and says so when Focus can't find its own path.
func TestTUIHookOffers(t *testing.T) {
	file := settingsHome(t, "")
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	a.runCmd = agentsOnPath(t, "claude", "codex")
	offers, err := a.hookOffers()
	if err != nil || len(offers) != 2 {
		t.Fatalf("hookOffers = %+v, %v; want one for each agent", offers, err)
	}
	for i, want := range []struct{ label, file, trust string }{
		{"Claude Code", file, ""}, {"Codex", codexHooks(t, ""), trustMessage},
	} {
		if o := offers[i]; o.Label != want.label || o.Patch.File != want.file || o.TrustStep != want.trust || !o.Asks() {
			t.Errorf("offer %d = %+v, want the install's change to %s", i, o, want.file)
		}
	}
	a.focusBin = func() (string, error) { return "", os.ErrNotExist }
	if offers, err = a.hookOffers(); err == nil || !strings.Contains(err.Error(), "can't tell where this focus binary is") || offers != nil {
		t.Errorf("hookOffers without a path = %+v, %v; want an error and no offer", offers, err)
	}
}

func TestTUIRefusesInsideTmux(t *testing.T) {
	a, fake, paths := tuiApp(t, "/private/tmp/tmux-501/default,1234,0")
	code := a.run(nil)
	if code != exitError {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got, want := fmt.Sprint(a.stderr), "Focus can't run inside your own tmux in this version\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if fake.calls != 0 {
		t.Error("the TUI ran inside tmux")
	}
	if _, err := os.Stat(paths.Dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data directory was made: %v", err)
	}
}

func TestTUIRefusesASecondFocus(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	first, err := tui.TakeLock(paths.Lock(), 4242)
	if err != nil {
		t.Fatal(err)
	}
	defer first.Release()
	if code := a.run(nil); code != exitError {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got, want := fmt.Sprint(a.stderr), "Focus is already open (pid 4242)\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
	if fake.calls != 0 {
		t.Error("a second TUI ran")
	}
}

func TestTUITakesOverALeftLock(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	// A Focus that died left its pid, and no lock.
	if err := os.WriteFile(paths.Lock(), []byte("99999999\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if fake.calls != 1 {
		t.Errorf("the TUI ran %d times, want once", fake.calls)
	}
}

func TestTUIFailure(t *testing.T) {
	a, fake, _ := tuiApp(t, "")
	fake.err = errors.New("terminal gone")
	if code := a.run(nil); code != exitError {
		t.Errorf("exit code = %d, want 1", code)
	}
	if got, want := fmt.Sprint(a.stderr), "focus: terminal gone\n"; got != want {
		t.Errorf("stderr = %q, want %q", got, want)
	}
}
