package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/agent/claude"
	ghhost "github.com/mayusuk/focus/internal/codehost/github"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// TestDispatcherForTheTUI: the TUI's dispatcher works in the data
// directory, starts this focus binary's agents on Focus's own tmux server,
// and renders that server's config with the [attached] settings the TUI
// last read, or the defaults before it has read any.
func TestDispatcherForTheTUI(t *testing.T) {
	paths := config.Paths{Dir: t.TempDir()}
	st, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	drivers := core.Drivers{claude.Name: &claude.Driver{}}

	for name, tc := range map[string]struct {
		cfg    *config.Config
		window string
	}{
		"defaults":    {window: "set -g repeat-time 500\n"},
		"from config": {cfg: &config.Config{Attached: config.Attached{DetachWindowMS: 750, DetachKey: "ctrl-]"}}, window: "set -g repeat-time 750\n"},
	} {
		t.Run(name, func(t *testing.T) {
			d, err := a.dispatcher(paths, st, drivers, tc.cfg)
			if err != nil {
				t.Fatal(err)
			}
			if d.Store != st || d.FocusBin != testFocusBin || d.Drivers[claude.Name] != drivers[claude.Name] || d.Tracker == nil {
				t.Errorf("dispatcher %+v", d)
			}
			// SendFailedCheck, the Diff view's S, reads the PR through it.
			if _, ok := d.CodeHost.(*ghhost.Host); !ok {
				t.Errorf("code host %#v, want GitHub through gh", d.CodeHost)
			}
			if ws, ok := d.Workspaces.(*workspace.Git); !ok || ws.Root != paths.Worktrees() {
				t.Errorf("workspaces %#v, want worktrees under %s", d.Workspaces, paths.Worktrees())
			}
			srv, ok := d.Host.(*tmux.Server)
			if !ok || srv.Socket() != tmux.SocketName(paths.Dir) {
				t.Fatalf("host %#v, want Focus's tmux server for %s", d.Host, paths.Dir)
			}
			conf, err := os.ReadFile(filepath.Join(paths.Dir, "tmux.conf"))
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(string(conf), tc.window) || !strings.Contains(string(conf), testFocusBin) {
				t.Errorf("tmux.conf doesn't hold %q and the focus binary:\n%s", tc.window, conf)
			}
		})
	}

	t.Run("no path", func(t *testing.T) {
		b, _, _ := testApp("")
		b.focusBin = func() (string, error) { return "", errors.New("no executable") }
		_, err := b.tuiDispatch(paths, st, drivers, func() *config.Config { return nil })(context.Background(),
			core.DispatchRequest{Project: config.Project{Name: "demo"}})
		if err == nil || !strings.HasPrefix(err.Error(), "can't dispatch: Focus doesn't know its own path") {
			t.Errorf("err = %v, want it to say it can't dispatch, and why", err)
		}
		_, err = b.tuiSendFailedCheck(paths, st, drivers, func() *config.Config { return nil })(context.Background(), "s1", "test")
		if err == nil || !strings.Contains(err.Error(), "Focus doesn't know its own path") {
			t.Errorf("send check err = %v", err)
		}
	})

	t.Run("test code host", func(t *testing.T) {
		b, _, _ := testApp("")
		b.focusBin = func() (string, error) { return testFocusBin, nil }
		b.codeHost = fakeHost{}
		d, err := b.dispatcher(paths, st, drivers, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, ok := d.CodeHost.(fakeHost); !ok {
			t.Errorf("code host %#v, want the test's", d.CodeHost)
		}
	})
}

// TestLastConfig keeps the last config that loaded, and not one that
// failed.
func TestLastConfig(t *testing.T) {
	dir := t.TempDir()
	var l lastConfig
	if l.get() != nil {
		t.Fatal("a config before any was read")
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[attached]\ndetach_window_ms = 650\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.load(dir); err != nil {
		t.Fatal(err)
	}
	if got := l.get(); got == nil || got.Attached.DetachWindowMS != 650 {
		t.Fatalf("get = %+v, want the config read", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("not toml ["), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := l.load(dir); err == nil {
		t.Fatal("a broken config loaded")
	}
	if got := l.get(); got == nil || got.Attached.DetachWindowMS != 650 {
		t.Errorf("get = %+v, want the last config that loaded", got)
	}
}

// TestSteerForTheTUI: the peek panel's commands run on the TUI's
// dispatcher, and its pane reads go to Focus's tmux server; without the
// focus binary's path, both fail and say why.
func TestSteerForTheTUI(t *testing.T) {
	paths := config.Paths{Dir: t.TempDir()}
	st, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	ctx := context.Background()
	if _, err := st.InsertSession(ctx, store.Session{ID: "s1", Project: "demo", Repo: "acme/demo", Host: config.Host,
		Origin: store.OriginFocus, TmuxTarget: "focus-s1", State: "working"}); err != nil {
		t.Fatal(err)
	}
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	s := a.newTUISteer(paths, st, core.Drivers{claude.Name: &claude.Driver{}}, func() *config.Config { return nil })

	out, err := s.MarkDone(ctx, "s1")
	if err != nil {
		t.Fatal(err)
	}
	if !out.Done || out.State != "done" {
		t.Errorf("MarkDone gave %+v, want the session done", out)
	}
	srv, ok := s.reader.Host.(*tmux.Server)
	if !ok || srv.Socket() != tmux.SocketName(paths.Dir) {
		t.Errorf("pane reads go to %#v, want Focus's tmux server for %s", s.reader.Host, paths.Dir)
	}
	// A session Focus can't reach is refused before its target is read on
	// Focus's own tmux server, where it could name another pane.
	for name, change := range map[string]func(*store.Session){
		"another host":          func(s *store.Session) { s.Host = "build-box" },
		"started outside Focus": func(s *store.Session) { s.Origin = "outside" },
	} {
		far := store.Session{ID: "s9", Host: config.Host, Origin: store.OriginFocus, TmuxTarget: "focus-s1"}
		change(&far)
		if _, err := s.Capture(far, 40); !errors.Is(err, core.ErrUnreachable) {
			t.Errorf("Capture of a session %s: %v, want ErrUnreachable", name, err)
		}
	}
	if _, err := s.Resume(ctx, "s1", core.ResumeOptions{}); !errors.Is(err, core.ErrSessionDone) {
		t.Errorf("Resume of a Done session: %v, want ErrSessionDone", err)
	}
	if _, err := s.Approve(ctx, "no-such-request"); !errors.Is(err, core.ErrNotWaiting) {
		t.Errorf("Approve of a request never held: %v, want ErrNotWaiting", err)
	}

	// None of these gets as far as the tmux server.
	if _, err := s.CleanUp(ctx, "s1", core.RemoveOptions{}); !errors.Is(err, core.ErrCleanedUp) {
		t.Errorf("CleanUp of a session with no worktree: %v, want ErrCleanedUp", err)
	}
	if out, err := s.Unarchive(ctx, "s1"); err != nil || out.ID != "s1" {
		t.Errorf("Unarchive of a listed session gave %+v, %v", out, err)
	}
	_, archiveErr := s.Archive(ctx, "none")
	_, checkErr := s.CheckRemoval(ctx, "none")
	_, removeErr := s.Remove(ctx, "none", core.RemoveOptions{})
	for name, err := range map[string]error{"Archive": archiveErr, "CheckRemoval": checkErr, "Remove": removeErr} {
		if !errors.Is(err, store.ErrNotFound) {
			t.Errorf("%s of an unknown session: %v, want ErrNotFound", name, err)
		}
	}

	b, _, _ := testApp("")
	b.focusBin = func() (string, error) { return "", errors.New("no executable") }
	none := b.newTUISteer(paths, st, nil, func() *config.Config { return nil })
	near := store.Session{ID: "s1", Host: config.Host, Origin: store.OriginFocus, TmuxTarget: "focus-s1"}
	_, captureErr := none.Capture(near, 40)
	_, stopErr := none.Stop(ctx, "s1")
	for name, err := range map[string]error{"Capture": captureErr, "Stop": stopErr} {
		// Neither is a dispatch, so neither says it is.
		if err == nil || !strings.Contains(err.Error(), "Focus doesn't know its own path") || strings.Contains(err.Error(), "dispatch") {
			t.Errorf("%s: %v, want the missing path, without \"dispatch\"", name, err)
		}
	}
}
