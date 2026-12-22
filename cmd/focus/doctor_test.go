package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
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
	a.mainTerminal = func(configured string) *terminal.Mac {
		return &terminal.Mac{Configured: configured, Home: "/Users/dev",
			Exists: func(p string) bool { return p == "/Applications/iTerm.app" },
			Run: func(_ context.Context, name string, _ ...string) (string, error) {
				if name == "launchctl" {
					return "Aqua\n", nil
				}
				return "1\n", nil
			}}
	}
	a.notifier = notifierFunc(func(_, _, _, _ string) error {
		t.Error("focus doctor posted a notification")
		return nil
	})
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
	"git --version":              "git version 2.47.1\n",
	"tmux -V":                    "tmux 3.5a\n",
	"claude --version":           "2.1.353 (Claude Code)\n",
	"claude auth status --json":  `{"loggedIn": true}`,
	"codex --version":            "codex-cli 0.179.0\n",
	"codex login status":         "",
	"terminal-notifier -version": "terminal-notifier 2.0.0.\n",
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
		"ok       terminal-notifier ",
		"installed, version 2.0.0",
		"ok       Main terminal ",
		"a click on a notification opens Focus in iTerm2",
		"ok       Automation ",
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
	if code := a.run([]string{"doctor", "--fix"}); code != exitUsage || stdout.Len() != 0 || stderr.String() != "usage: focus doctor [--notify]\n" {
		t.Errorf("focus doctor --fix = %d, %q, %q", code, stdout, stderr)
	}
}

// Focus works without terminal-notifier, through AppleScript.
func TestDoctorWithoutTerminalNotifier(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, []string{"terminal-notifier"}, loggedInStatus, true)
	if code := a.run([]string{"doctor"}); code != exitOK {
		t.Errorf("exit %d, want 0:\n%s", code, out)
	}
	for _, want := range []string{
		"warning  terminal-notifier ",
		"Notifications will have no click action and won't group.",
		"fix: Install with `brew install terminal-notifier`",
	} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// focus doctor says that macOS may ask, on stderr, before the table.
func TestDoctorSaysMacOSMayAsk(t *testing.T) {
	a, _ := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
	var both strings.Builder
	a.stdout, a.stderr = &both, &both
	if code := a.run([]string{"doctor"}); code != exitOK {
		t.Errorf("exit %d, want 0:\n%s", code, &both)
	}
	if !strings.HasPrefix(both.String(), "Checking whether Focus may control iTerm2: macOS may ask you to allow it\nSTATUS") {
		t.Errorf("output doesn't start with what macOS may ask:\n%s", &both)
	}
}

// A check that was skipped isn't a problem, and the last line counts it.
func TestDoctorWithoutAGUISession(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
	a.mainTerminal = func(configured string) *terminal.Mac {
		return &terminal.Mac{Configured: configured, Exists: func(string) bool { return true },
			Run: func(_ context.Context, name string, _ ...string) (string, error) {
				if name != "launchctl" {
					t.Errorf("ran %s without a GUI session", name)
				}
				return "Background\n", nil
			}}
	}
	if code := a.run([]string{"doctor"}); code != exitOK {
		t.Errorf("exit %d, want 0:\n%s", code, out)
	}
	for _, want := range []string{"skipped  Automation ", "there is no GUI session here",
		"Nothing is missing; 2 warnings to look at, 1 check skipped."} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out)
		}
	}
}

// post is one notification a stub notifier was asked for.
type post struct{ group, title, body, click string }

// stubNotifier records its posts, and says which tool it posts with.
type stubNotifier struct {
	posts []post
	tool  string
	none  error // neither tool is there
	err   error
}

func (s *stubNotifier) Available() (notify.Tool, error) { return notify.Tool{Name: s.tool}, s.none }

func (s *stubNotifier) Notify(group, title, body, onClick string) error {
	s.posts = append(s.posts, post{group, title, body, onClick})
	return s.err
}

func TestDoctorNotify(t *testing.T) {
	const question = "Did it appear? [y/N] "
	for _, tc := range []struct {
		name, tool, in string
		want, not      []string
	}{
		{"yes", notify.TerminalNotifier, "y\n", []string{question + "Notifications work."}, []string{"System Settings"}},
		{"no", notify.TerminalNotifier, "n\n",
			[]string{question, "Allow notifications for terminal-notifier in System Settings, Notifications.", "Do Not Disturb"},
			[]string{"Notifications work."}},
		{"no answer", notify.TerminalNotifier, "", []string{question, "System Settings, Notifications"}, []string{"Notifications work."}},
		{"no, through AppleScript", notify.AppleScript, "n\n",
			[]string{"Allow notifications for Script Editor in System Settings, Notifications.", "Do Not Disturb"}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
			n := &stubNotifier{tool: tc.tool}
			a.notifier, a.stdin = n, strings.NewReader(tc.in)
			if code := a.run([]string{"doctor", "--notify"}); code != exitOK {
				t.Errorf("exit %d, want 0:\n%s", code, out)
			}
			dir := os.Getenv("FOCUS_HOME")
			click, err := notify.ClickCommand(dir, testFocusBin, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(n.posts) != 1 {
				t.Fatalf("posted %+v, want one", n.posts)
			}
			if p := n.posts[0]; p.group != (config.Paths{Dir: dir}).NotifyGroup() || p.title != testTitle || p.body == "" || p.click != click {
				t.Errorf("posted %+v, want Focus's group and the click %q", p, click)
			}
			// The checks come first, as without --notify.
			for _, want := range append([]string{"STATUS", "Nothing is missing", `Posted a test notification titled "Focus test".`}, tc.want...) {
				if !strings.Contains(out.String(), want) {
					t.Errorf("output lacks %q:\n%s", want, out)
				}
			}
			for _, not := range tc.not {
				if strings.Contains(out.String(), not) {
					t.Errorf("output has %q:\n%s", not, out)
				}
			}
		})
	}
}

// A notification that can't be posted asks nothing, and fails.
func TestDoctorNotifyFails(t *testing.T) {
	for name, tc := range map[string]struct {
		n     *stubNotifier
		posts int
	}{
		"the post fails": {&stubNotifier{tool: notify.TerminalNotifier, err: errors.New("boom")}, 1},
		"no tool":        {&stubNotifier{none: errors.New("boom")}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			a, out := doctorApp(t, healthyCmds, nil, loggedInStatus, true)
			var stderr strings.Builder
			a.notifier, a.stderr = tc.n, &stderr
			if code := a.run([]string{"doctor", "--notify"}); code != exitError {
				t.Errorf("exit %d, want 1", code)
			}
			if !strings.HasSuffix(stderr.String(), "focus: couldn't post a test notification: boom\n") || strings.Contains(out.String(), "Did it appear?") {
				t.Errorf("stderr %q, output:\n%s", &stderr, out)
			}
			if len(tc.n.posts) != tc.posts {
				t.Errorf("posted %+v, want %d", tc.n.posts, tc.posts)
			}
		})
	}
}

// Something missing still fails doctor when the notification appeared.
func TestDoctorNotifyKeepsTheChecksExitCode(t *testing.T) {
	a, out := doctorApp(t, healthyCmds, []string{"tmux"}, loggedInStatus, true)
	n := &stubNotifier{tool: notify.TerminalNotifier}
	a.notifier, a.stdin = n, strings.NewReader("y\n")
	if code := a.run([]string{"doctor", "--notify"}); code != exitError || len(n.posts) != 1 {
		t.Errorf("exit %d with %d posts, want 1 and one:\n%s", code, len(n.posts), out)
	}
}
