package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tui"
)

// TestTUIPassesThePoller: focus gives the TUI the Project view and the
// poller as its background work, so the poller starts and stops with it.
func TestTUIPassesThePoller(t *testing.T) {
	a, fake, _ := tuiApp(t, "")
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if _, ok := fake.opts.Views[1].(*tui.ProjectView); !ok {
		t.Errorf("the second view is %T, want the Project view", fake.opts.Views[1])
	}
	if _, ok := fake.opts.Background.(*background); !ok {
		t.Errorf("the background work is %T, want the poller and the workflow starts", fake.opts.Background)
	}
}

// pollApp is an app whose gh and code host answer nothing, with its data
// directory and an open store.
func pollApp(t *testing.T) (*app, config.Paths, *store.Store, *atomic.Int32) {
	t.Helper()
	paths := config.Paths{Dir: filepath.Join(t.TempDir(), "Focus")}
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	var calls atomic.Int32
	a.gh = ghcli.RunnerFunc(func(context.Context, []string) (ghcli.Result, error) {
		calls.Add(1)
		return ghcli.Result{}, errors.New("no gh in this test")
	})
	a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) { return nil, nil }}
	return a, paths, st, &calls
}

// TestBuildPoller: the poller reads the config's projects, and checks the
// panes through Focus's tmux server for the data directory.
func TestBuildPoller(t *testing.T) {
	a, paths, st, _ := pollApp(t)
	p := a.buildPoller(paths, st, a.drivers(nil))
	if p.Store != st || p.Tracker == nil || p.Host == nil || p.Drivers[`claude`] == nil {
		t.Errorf("poller %+v", p)
	}
	if len(p.Projects) != 0 {
		t.Errorf("projects %v from a data directory with no config.toml", p.Projects)
	}
	if _, ok := p.Panes.(tmuxPanes); !ok || p.Capture == nil {
		t.Errorf("panes %T and capture %v, want Focus's tmux server", p.Panes, p.Capture != nil)
	}
	for _, f := range []config.Finish{config.FinishPR, config.FinishPush, config.FinishDone} {
		if p.Signals[f] == nil {
			t.Errorf("no %s finish signal", f)
		}
	}
	if _, err := os.Stat(filepath.Join(paths.Dir, "tmux.conf")); err != nil {
		t.Errorf("the tmux config wasn't written: %v", err)
	}

	// A config that doesn't load leaves the projects out and says why in
	// focus.log; Focus without its own path skips the pane check.
	if err := os.WriteFile(paths.Config(), []byte("[[project]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	a.focusBin = func() (string, error) { return "", os.ErrNotExist }
	p = a.buildPoller(paths, st, a.drivers(nil))
	if len(p.Projects) != 0 || p.Panes != nil || p.Capture != nil {
		t.Errorf("poller with a broken config and no path: projects %v, panes %v", p.Projects, p.Panes)
	}
	log, _ := os.ReadFile(paths.Log())
	for _, want := range []string{"poll error=", "the backlogs aren't polled", "aren't checked at start-up"} {
		if !strings.Contains(string(log), want) {
			t.Errorf("focus.log doesn't say %q:\n%s", want, log)
		}
	}
}

// TestPollerStartsAndStops: Start returns at once and the poller runs in
// the background; Refresh before or while it runs is safe; Stop waits for
// it, and the poller can start again.
func TestPollerStartsAndStops(t *testing.T) {
	a, paths, st, _ := pollApp(t)
	built := make(chan *core.Poller, 2)
	release := make(chan struct{})
	b := a.newPoller(paths, st, a.drivers(nil))
	build := b.build
	b.build = func() (*core.Poller, error) {
		<-release
		p, err := build()
		built <- p
		return p, err
	}
	ctx := context.Background()
	if err := b.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := b.Start(ctx); err == nil {
		t.Error("a second Start succeeded")
	}
	b.Refresh() // before the poller exists: nothing to ask
	close(release)
	select {
	case <-built:
	case <-time.After(5 * time.Second):
		t.Fatal("the poller wasn't built")
	}
	deadline := time.Now().Add(5 * time.Second)
	for {
		b.mu.Lock()
		running := b.p != nil
		b.mu.Unlock()
		if running {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the poller didn't start")
		}
		time.Sleep(10 * time.Millisecond)
	}
	b.Refresh()
	b.Stop()
	b.Stop() // a second Stop does nothing
	if err := b.Start(ctx); err != nil {
		t.Errorf("Start after Stop: %v", err)
	}
	b.Stop()
}

// TestPollerStopBeforeItStarts: a Stop while the config is still being
// read waits for it and starts nothing.
func TestPollerStopBeforeItStarts(t *testing.T) {
	var built atomic.Bool
	release := make(chan struct{})
	b := &poller{
		build: func() (*core.Poller, error) {
			<-release
			built.Store(true)
			return &core.Poller{}, nil
		},
		report: func(err error) { t.Errorf("reported %v", err) },
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	stopped := make(chan struct{})
	go func() {
		b.Stop()
		close(stopped)
	}()
	time.Sleep(20 * time.Millisecond)
	close(release)
	select {
	case <-stopped:
	case <-time.After(5 * time.Second):
		t.Fatal("Stop didn't return")
	}
	if !built.Load() {
		t.Error("Stop returned before the build finished")
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.p != nil {
		t.Error("a poller started after Stop")
	}
}

// TestPaneExit maps the tmux host's exits onto the poller's.
func TestPaneExit(t *testing.T) {
	if got := paneExit(nil); got != nil {
		t.Errorf("a running pane = %+v, want nil", got)
	}
	if got := paneExit(&host.Exit{Lost: true, Status: 1}); got == nil || !got.Lost || got.Status != nil || got.Signal != "" {
		t.Errorf("lost = %+v", got)
	}
	if got := paneExit(&host.Exit{Signal: 9}); got == nil || got.Signal != "9" || got.Status != nil || got.Lost {
		t.Errorf("killed = %+v", got)
	}
	for _, status := range []int{0, 3} {
		if got := paneExit(&host.Exit{Status: status}); got == nil || got.Status == nil || *got.Status != status || got.Signal != "" {
			t.Errorf("exit %d = %+v", status, got)
		}
	}
}
