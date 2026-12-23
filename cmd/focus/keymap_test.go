package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tui"
)

func writeDataFile(t *testing.T, file, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestDoctorKeymap: focus doctor says there is no keymap, how many actions
// it changes, or what is wrong with it, which doesn't fail doctor.
func TestDoctorKeymap(t *testing.T) {
	for _, tc := range []struct {
		name, keymap string
		want         []string
	}{
		{"none", "", []string{"ok       Keymap ", "keymap.toml, so every key is the default one"}},
		{"one", "[project]\n\"x\" = \"attach\"\n", []string{"ok       Keymap ", "keymap.toml loads, with the keys of 1 action changed"}},
		{"two", "[project]\n\"D\" = \"attach\"\n\"a\" = \"diff\"\n", []string{"with the keys of 2 actions changed"}},
		{"problems", "[project]\n\"x\" = \"atach\"\n\"cmd-y\" = \"diff\"\n", []string{"warning  Keymap ",
			`[project] "x": there is no action called "atach"`, `[project] "cmd-y": a terminal can't send cmd-y`, "fix: use a plain key"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
			if tc.keymap != "" {
				writeDataFile(t, filepath.Join(os.Getenv(config.HomeEnv), "keymap.toml"), tc.keymap)
			}
			if code := a.run([]string{"doctor"}); code != exitOK {
				t.Errorf("exit %d, want 0:\n%s", code, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// TestTUIReadsTheKeymap: the TUI gets keymap.toml at its start, and starts
// also when the file has problems; its [attached] then doesn't count.
func TestTUIReadsTheKeymap(t *testing.T) {
	for name, tc := range map[string]struct {
		keymap  string
		inForce bool
	}{
		"none":     {"", true},
		"good":     {"[project]\n\"x\" = \"attach\"\n[attached]\ndetach_key = \"f5\"\n", true},
		"problem":  {"[project]\n\"x\" = \"atach\"\n[attached]\ndetach_key = \"f5\"\n", false},
		"not TOML": {"[project\n", false},
	} {
		t.Run(name, func(t *testing.T) {
			a, fake, paths := tuiApp(t, "")
			if tc.keymap != "" {
				writeDataFile(t, paths.Keymap(), tc.keymap)
			}
			if code := a.run(nil); code != exitOK || fake.calls != 1 {
				t.Fatalf("exit code %d, the TUI ran %d times; stderr %q", code, fake.calls, a.stderr)
			}
			if fake.opts.Keymap == nil || fake.opts.Keymap.File != paths.Keymap() {
				t.Errorf("the TUI got the keymap %+v", fake.opts.Keymap)
			}
			if (a.keymap != nil) != tc.inForce {
				t.Errorf("the keymap counts: %v, want %v", a.keymap != nil, tc.inForce)
			}
			if _, err := tui.New(fake.opts.Options); err != nil {
				t.Errorf("the TUI wouldn't start: %v", err)
			}
		})
	}
}

// TestAttachedReachesTmux: [attached] from keymap.toml, config.toml, both or
// neither reaches the tmux config that each of its callers renders.
func TestAttachedReachesTmux(t *testing.T) {
	const inConfig = "[attached]\ndetach_window_ms = 750\ndetach_key = \"ctrl-g\"\n"
	for _, tc := range []struct {
		name, config, keymap string
		want                 []string
	}{
		{"neither", "", "", []string{"set -g repeat-time 500\n", "bind -n C-] detach-client"}},
		{"config", inConfig, "", []string{"set -g repeat-time 750\n", "bind -n C-g detach-client"}},
		{"keymap", "", "[attached]\ndetach_window_ms = 300\ndetach_key = \"f5\"\n", []string{"set -g repeat-time 300\n", "bind -n F5 detach-client"}},
		{"both", inConfig, "[attached]\ndetach_key = \"f5\"\n", []string{"set -g repeat-time 750\n", "bind -n F5 detach-client"}},
		{"keymap with a problem", inConfig, "[attached]\ndetach_key = \"f5\"\ndetach = \"q\"\n", []string{"set -g repeat-time 750\n", "bind -n C-g detach-client"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, _, paths := tuiApp(t, "")
			a.focusBin = func() (string, error) { return testFocusBin, nil }
			a.gh = ghcli.RunnerFunc(func(context.Context, []string) (ghcli.Result, error) {
				return ghcli.Result{}, errors.New("no gh in this test")
			})
			for file, text := range map[string]string{paths.Config(): tc.config, paths.Keymap(): tc.keymap} {
				if text != "" {
					writeDataFile(t, file, text)
				}
			}
			// The TUI's start reads the keymap.
			if code := a.run(nil); code != exitOK {
				t.Fatalf("exit code %d; stderr %q", code, a.stderr)
			}
			st, err := store.Open(context.Background(), paths.DB())
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			cfgs := &lastConfig{}
			if _, err := cfgs.load(paths.Dir); err != nil {
				t.Fatal(err)
			}
			ctx, drivers := context.Background(), a.drivers(nil)
			for caller, call := range map[string]func(){
				"dispatch": func() {
					a.tuiDispatch(paths, st, drivers, cfgs.get)(ctx, core.DispatchRequest{Project: config.Project{Name: "demo"}})
				},
				"steer":      func() { a.newTUISteer(paths, st, drivers, cfgs.get).CheckAttach(ctx, "none") },
				"send check": func() { a.tuiSendFailedCheck(paths, st, drivers, cfgs.get)(ctx, "none", "test") },
				"poller":     func() { a.buildPoller(paths, st, drivers) },
			} {
				file := filepath.Join(paths.Dir, "tmux.conf")
				if err := os.Remove(file); err != nil && !errors.Is(err, os.ErrNotExist) {
					t.Fatal(err)
				}
				call()
				conf, err := os.ReadFile(file)
				if err != nil {
					t.Errorf("%s: %v", caller, err)
					continue
				}
				for _, want := range tc.want {
					if !strings.Contains(string(conf), want) {
						t.Errorf("%s: tmux.conf lacks %q:\n%s", caller, want, conf)
					}
				}
			}
		})
	}
}

// TestDetachKeyFromTheKeymap: with a detach_key and a key for attach in
// keymap.toml, those keys attach and detach in the real TUI, and Ctrl-] no
// longer detaches: it goes to the agent (US11.5, FR-019).
func TestDetachKeyFromTheKeymap(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	writeDataFile(t, filepath.Join(r.home, "keymap.toml"), "[project]\n\"x\" = \"attach\"\n[attached]\ndetach_key = \"ctrl-o\"\n")
	s := r.dispatch("")
	r.waitFor("Blocked: question", rules.Status{State: rules.Blocked, Reason: rules.Question}, nil)

	u := startTUI(r)
	u.press("b")
	u.waitText(0, "Asks:", "b to open the session's peek panel")
	m := u.mark()
	u.press("x")
	r.waitClients("attached", s.ID)
	u.waitText(m, "fake agent: session", "the agent's screen")

	// The key and the root table are the server's, so a detach that is wrong
	// shows as a client gone. The agent's terminal echoes what follows.
	u.press(keyCtrlBracket + "still here")
	r.waitPane("still here")
	r.waitClients("still attached after Ctrl-]", s.ID)

	m = u.mark()
	u.press("\x0f")
	r.waitClients("detached by Ctrl-O")
	u.waitText(m, "Back from #7. It keeps running.", "Focus to come back")
	r.requireAgentRunning()
	u.requireRunning()
}
