package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/store"
)

// doctorApp is an app whose commands are answered from cmds and whose gh
// prints authStatus, on a Mac where HOME and FOCUS_HOME are temporary.
func doctorApp(t *testing.T, cmds map[string]string, missing []string, authStatus string, hooks bool) (*app, *strings.Builder) {
	t.Helper()
	newHome(t)
	settingsHome(t, "")
	if hooks {
		if code, _, errOut := runHooksWith(t, bothAgents, "", "install", "--yes"); code != exitOK {
			t.Fatalf("install hooks: %s", errOut)
		}
	}
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	a.runCmd = func(_ context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		for _, m := range missing {
			if m == name {
				return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
			}
		}
		out, ok := cmds[line]
		if !ok {
			t.Errorf("unexpected command %q", line)
			return nil, errors.New("unexpected command")
		}
		return []byte(out), nil
	}
	a.gh = ghcli.RunnerFunc(func(_ context.Context, args []string) (ghcli.Result, error) {
		if strings.Join(args, " ") != "auth status --hostname github.com" {
			t.Errorf("unexpected gh %q", args)
		}
		return ghcli.Result{Stdout: []byte(authStatus)}, nil
	})
	var out strings.Builder
	a.stdout = &out
	return a, &out
}

var healthyCmds = map[string]string{
	"git --version":             "git version 2.47.1\n",
	"tmux -V":                   "tmux 3.5a\n",
	"claude --version":          "2.1.353 (Claude Code)\n",
	"claude auth status --json": `{"loggedIn": true}`,
	"codex --version":           "codex-cli 0.179.0\n",
	"codex login status":        "",
}

const loggedInStatus = "github.com\n  ✓ Logged in to github.com account octocat (keyring)\n  - Active account: true\n  - Token scopes: 'repo'\n"

func TestDoctorNothingMissing(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
	if code := a.run([]string{"doctor"}); code != exitOK {
		t.Errorf("exit %d, want 0:\n%s", code, out)
	}
	lines := strings.Split(out.String(), "\n")
	if !strings.HasPrefix(lines[0], "STATUS") || !strings.Contains(lines[0], "CHECK") || !strings.Contains(lines[0], "DETAIL") {
		t.Errorf("header = %q", lines[0])
	}
	for _, want := range []string{
		"ok       git ",
		"git version 2.47.1",
		"ok       tmux ",
		"ok       GitHub CLI ",
		"logged in to github.com as octocat",
		"ok       Claude Code hooks ",
		"ok       Codex hooks ",
		"warning  Codex hook trust ",
		"fix: " + trustMessage,
		// No projects yet is a warning, which doesn't fail doctor.
		"warning  Config ",
		"fix: Add a [[project]] with its name and repos to " + filepath.Join(os.Getenv("FOCUS_HOME"), "config.toml"),
		"Nothing is missing; 2 warnings to look at.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

func TestDoctorMissingExitsOne(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, []string{"tmux"}, loggedInStatus, false)
	if code := a.run([]string{"doctor"}); code != exitError {
		t.Errorf("exit %d, want 1:\n%s", code, out)
	}
	for _, want := range []string{
		"missing  tmux ",
		"tmux is not installed",
		"fix: brew install tmux",
		"missing  Claude Code hooks ",
		"missing  Codex hooks ",
		"fix: Run `focus hooks install` to add Focus's hooks",
		"3 checks missing and 1 warning. Fix what is missing, then run focus doctor again.",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// A Mac with one agent is fine: the other is a warning. One with neither is
// not.
func TestDoctorOneAgentIsEnough(t *testing.T) {
	for _, tc := range []struct {
		missing []string
		code    int
		want    []string
	}{
		{[]string{"codex"}, exitOK, []string{"warning  Codex ", "Codex is not installed", "fix: Install Codex 0.124 or later"}},
		{[]string{"claude"}, exitOK, []string{"warning  Claude Code ", "Claude Code is not installed"}},
		{[]string{"claude", "codex"}, exitError, []string{"missing  Claude Code ", "missing  Codex "}},
	} {
		t.Run(strings.Join(tc.missing, "+"), func(t *testing.T) {
			a, out := doctorApp(t, healthyCmds, tc.missing, loggedInStatus, true)
			if code := a.run([]string{"doctor"}); code != tc.code {
				t.Errorf("exit %d, want %d:\n%s", code, tc.code, out)
			}
			for _, want := range tc.want {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
		})
	}
}

// focus doctor reads hook trust from the database, and makes none to look.
func TestDoctorHookTrust(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
	db := filepath.Join(os.Getenv("FOCUS_HOME"), "focus.db")
	if code := a.run([]string{"doctor"}); code != exitOK || !strings.Contains(out.String(), "warning  Codex hook trust ") {
		t.Errorf("exit %d with no database:\n%s", code, out)
	}
	if exists(db) {
		t.Error("focus doctor made a database")
	}

	st, err := store.Open(context.Background(), db)
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.InsertSession(context.Background(), store.Session{ID: "s", Project: "p", Agent: "codex"}); err != nil {
		t.Fatal(err)
	}
	if _, err := st.AppendEvent(context.Background(), store.Event{Session: "s", Source: store.SourceAgent, Kind: "turn-started"}); err != nil {
		t.Fatal(err)
	}
	a, out2 := doctorAgain(a)
	if code := a.run([]string{"doctor"}); code != exitOK || !strings.Contains(out2.String(), "ok       Codex hook trust ") {
		t.Errorf("exit %d after a hook event:\n%s", code, out2)
	}
}

// doctorAgain is a with a fresh output.
func doctorAgain(a *app) (*app, *strings.Builder) {
	var out strings.Builder
	a.stdout = &out
	return a, &out
}

func TestDoctorConfigProblems(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
	dir := os.Getenv("FOCUS_HOME")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "config.toml"), []byte("[defaults]\nagnet = \"claude\"\nagent = \"gpt\"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code := a.run([]string{"doctor"}); code != exitError {
		t.Errorf("exit %d, want 1:\n%s", code, out)
	}
	if n := strings.Count(out.String(), "missing  Config "); n != 2 {
		t.Errorf("%d config rows, want one per problem:\n%s", n, out)
	}
	if !strings.Contains(out.String(), `unknown key "defaults.agnet"`) {
		t.Errorf("output lacks the unknown key:\n%s", out)
	}
}

func TestDoctorUsage(t *testing.T) {
	a, stdout, stderr := testApp("")
	if code := a.run([]string{"doctor", "--fix"}); code != exitUsage || stdout.Len() != 0 || stderr.String() != "usage: focus doctor\n" {
		t.Errorf("focus doctor --fix = %d, %q, %q", code, stdout, stderr)
	}
}
