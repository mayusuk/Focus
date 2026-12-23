package core

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
)

const doctorFocusBin = "/opt/homebrew/bin/focus"

// cmdResult is a fake command's output and error.
type cmdResult struct {
	out string
	err error
}

// ghResult is a fake gh call's result, or the error of a gh that could not
// run.
type ghResult struct {
	res ghcli.Result
	err error
}

var notFound = &exec.Error{Name: "x", Err: exec.ErrNotFound}

// doctorFake is everything Doctor runs, answered from tables. Any command
// not in them fails the test.
type doctorFake struct {
	t     *testing.T
	cmds  map[string]cmdResult // "git --version", "claude auth status --json", ...
	gh    map[string]ghResult  // "auth status --hostname github.com", "api graphql"
	hooks bool                 // Focus's hooks are installed for doctorFocusBin
	// manager is launchctl managername's answer, and iterm says that iTerm2
	// is installed.
	manager string
	iterm   bool
	// osascript answers the Automation check; allowed when nil. asked are
	// the scripts it was given, and notices what Doctor said.
	osascript func(ctx context.Context) (string, error)
	asked     []string
	notices   []string
	cfg       *config.Config
	cfgErr    error
	ghRuns    []string
}

// healthyFake is a Mac with everything in place, and one project with a
// board.
func healthyFake(t *testing.T) *doctorFake {
	return &doctorFake{
		t: t,
		cmds: map[string]cmdResult{
			"git --version":              {out: "git version 2.47.1 (Apple Git-154)\n"},
			"tmux -V":                    {out: "tmux 3.5a\n"},
			"claude --version":           {out: "2.1.353 (Claude Code)\n"},
			"claude auth status --json":  {out: `{"loggedIn": true}`},
			"terminal-notifier -version": {out: "terminal-notifier 2.0.0.\n"},
		},
		manager: "Aqua",
		iterm:   true,
		gh: map[string]ghResult{
			"auth status --hostname github.com": {res: ghcli.Result{Stdout: authFixture(t, "with_read_project.txt")}},
		},
		hooks: true,
		cfg: &config.Config{File: "/home/config.toml", Projects: []config.Project{
			{Name: "api"},
			{Name: "web", Tracker: config.Tracker{Kind: "github", Board: &config.Board{Owner: "acme", Number: 7}}},
		}},
	}
}

func authFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "gh-auth-status", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func (f *doctorFake) run(_ context.Context, name string, args ...string) ([]byte, error) {
	line := strings.Join(append([]string{name}, args...), " ")
	r, ok := f.cmds[line]
	if !ok {
		f.t.Errorf("unexpected command %q", line)
		return nil, errors.New("unexpected command")
	}
	return []byte(r.out), r.err
}

func (f *doctorFake) runGH(_ context.Context, args []string) (ghcli.Result, error) {
	key := strings.Join(args, " ")
	if len(args) > 2 && args[0] == "api" && args[1] == "graphql" {
		if args[3] != "query="+probeQuery {
			f.t.Errorf("gh %s: want the probe query", key)
		}
		key = "api graphql"
	}
	f.ghRuns = append(f.ghRuns, key)
	r, ok := f.gh[key]
	if !ok {
		f.t.Errorf("unexpected gh call %q", key)
		return ghcli.Result{}, errors.New("unexpected gh call")
	}
	return r.res, r.err
}

// terminal is the main terminal on the fake Mac.
func (f *doctorFake) terminal(configured string) *terminal.Mac {
	return &terminal.Mac{Configured: configured, Home: "/Users/dev",
		Exists: func(p string) bool { return f.iterm && p == "/Applications/iTerm.app" },
		Run: func(ctx context.Context, name string, args ...string) (string, error) {
			switch name {
			case "launchctl":
				return f.manager + "\n", nil
			case "osascript":
				f.asked = append(f.asked, strings.Join(args, " "))
				if len(f.notices) != 1 {
					f.t.Errorf("said %q before asking the terminal, want one line", f.notices)
				}
				if f.osascript != nil {
					return f.osascript(ctx)
				}
				return "1\n", nil
			}
			f.t.Errorf("unexpected command %s %q", name, args)
			return "", errors.New("unexpected command")
		}}
}

// quietTerminal is terminal with no GUI session, for tests about other rows.
func (f *doctorFake) quietTerminal(configured string) *terminal.Mac {
	f.manager = "Background"
	return f.terminal(configured)
}

// doctor runs Doctor against the fake, with Claude Code's real driver on
// a settings file in a temporary directory.
func (f *doctorFake) doctor() []Check {
	f.t.Helper()
	settings := filepath.Join(f.t.TempDir(), ".claude", "settings.json")
	drv := &claude.Driver{SettingsFile: settings, FocusBin: doctorFocusBin, Run: claude.Runner(f.run)}
	if f.hooks {
		if err := drv.HookPatch(doctorFocusBin).Write(); err != nil {
			f.t.Fatal(err)
		}
	}
	checks, err := Doctor(context.Background(), DoctorConfig{
		ConfigFile: "/home/config.toml",
		Config:     f.cfg,
		ConfigErr:  f.cfgErr,
		Agents:     []agent.AgentDriver{drv},
		Terminal:   f.terminal,
		Notice:     func(text string) { f.notices = append(f.notices, text) },
		Run:        f.run,
		GH:         ghcli.RunnerFunc(f.runGH),
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return checks
}

// row is the check named name; the test fails when there is not exactly
// one.
func row(t *testing.T, checks []Check, name string) Check {
	t.Helper()
	var found []Check
	for _, c := range checks {
		if c.Name == name {
			found = append(found, c)
		}
	}
	if len(found) != 1 {
		t.Fatalf("%d rows named %q in %+v", len(found), name, checks)
	}
	return found[0]
}

// wantRow checks a row's status, that its detail holds detail, and its fix.
func wantRow(t *testing.T, c Check, status CheckStatus, detail, fix string) {
	t.Helper()
	if c.Status != status || !strings.Contains(c.Detail, detail) || c.Fix != fix {
		t.Errorf("%s = %s %q, fix %q; want %s with %q, fix %q", c.Name, c.Status, c.Detail, c.Fix, status, detail, fix)
	}
}

func names(checks []Check) []string {
	var ns []string
	for _, c := range checks {
		ns = append(ns, c.Name)
	}
	return ns
}

func TestDoctorAllOK(t *testing.T) {
	checks := healthyFake(t).doctor()
	want := []string{"git", "tmux", "GitHub CLI", "GitHub read:project scope",
		"Claude Code", "Claude Code login", "Claude Code hooks",
		"terminal-notifier", "Main terminal", "Automation", "Config"}
	if got := names(checks); !slices.Equal(got, want) {
		t.Fatalf("rows = %q, want %q", got, want)
	}
	for _, c := range checks {
		if c.Status != CheckOK || c.Fix != "" || c.Detail == "" {
			t.Errorf("%+v, want ok with a detail and no fix", c)
		}
	}
	if AnyMissing(checks) {
		t.Error("AnyMissing = true")
	}
	wantRow(t, row(t, checks, "git"), CheckOK, "git version 2.47.1 (Apple Git-154)", "")
	wantRow(t, row(t, checks, "tmux"), CheckOK, "tmux 3.5a", "")
	wantRow(t, row(t, checks, "GitHub CLI"), CheckOK, "logged in to github.com as octocat", "")
	wantRow(t, row(t, checks, "GitHub read:project scope"), CheckOK, "web (board acme/7)", "")
	wantRow(t, row(t, checks, "Claude Code"), CheckOK, "version 2.1.353", "")
	wantRow(t, row(t, checks, "Config"), CheckOK, "/home/config.toml loads, with 2 projects", "")
}

func TestDoctorGit(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result cmdResult
		status CheckStatus
		detail string
		fix    string
	}{
		{"ok", cmdResult{out: "git version 2.39.5\n"}, CheckOK, "git version 2.39.5", ""},
		{"missing", cmdResult{err: notFound}, CheckMissing, "git is not installed", "Install git: xcode-select --install"},
		{"warning", cmdResult{err: errors.New("signal: killed")}, CheckWarning, "`git --version` failed: signal: killed", "Install git: xcode-select --install"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.cmds["git --version"] = tc.result
			checks := f.doctor()
			wantRow(t, row(t, checks, "git"), tc.status, tc.detail, tc.fix)
			if got := AnyMissing(checks); got != (tc.status == CheckMissing) {
				t.Errorf("AnyMissing = %v", got)
			}
		})
	}
}

func TestDoctorTmux(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result cmdResult
		status CheckStatus
		detail string
		fix    string
	}{
		{"ok", cmdResult{out: "tmux 3.3\n"}, CheckOK, "tmux 3.3", ""},
		{"ok, development build", cmdResult{out: "tmux next-3.6\n"}, CheckOK, "tmux 3.6", ""},
		{"not installed", cmdResult{err: notFound}, CheckMissing, "tmux is not installed", "brew install tmux"},
		{"too old", cmdResult{out: "tmux 3.2a\n"}, CheckMissing, "tmux 3.2a is older than 3.3, which Focus needs", "brew upgrade tmux"},
		{"unreadable version", cmdResult{out: "tmux master\n"}, CheckWarning, `can't read the tmux version from "tmux master"`,
			"Focus needs tmux 3.3 or later: brew upgrade tmux"},
		{"fails", cmdResult{err: errors.New("exit status 1")}, CheckWarning, "`tmux -V` failed: exit status 1", "brew reinstall tmux"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.cmds["tmux -V"] = tc.result
			wantRow(t, row(t, f.doctor(), "tmux"), tc.status, tc.detail, tc.fix)
		})
	}
}

func TestDoctorGitHubCLI(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result ghResult
		status CheckStatus
		detail string
		fix    string
	}{
		{"ok", ghResult{res: ghcli.Result{Stdout: authFixture(t, "with_read_project.txt")}},
			CheckOK, "logged in to github.com as octocat", ""},
		{"ok, on stderr as older gh prints it", ghResult{res: ghcli.Result{Stderr: authFixture(t, "old_format.txt")}},
			CheckOK, "logged in to github.com as octocat", ""},
		{"not installed", ghResult{err: &exec.Error{Name: "gh", Err: exec.ErrNotFound}},
			CheckMissing, "gh is not installed", "brew install gh, then run gh auth login"},
		{"not logged in", ghResult{res: ghcli.Result{Stderr: authFixture(t, "not_logged_in.txt"), ExitCode: 1}},
			CheckMissing, "gh is not logged in to github.com", "gh auth login"},
		{"token revoked", ghResult{res: ghcli.Result{Stdout: authFixture(t, "token_invalid.txt"), ExitCode: 1}},
			CheckMissing, "gh's login to github.com doesn't work: The token in keyring is invalid.", "gh auth login -h github.com"},
		{"unreadable", ghResult{res: ghcli.Result{Stderr: []byte("unknown flag: --hostname\n"), ExitCode: 1}},
			CheckWarning, "Focus couldn't read `gh auth status`", "Run gh auth status, and check that it shows a login to github.com"},
		{"timeout", ghResult{err: context.DeadlineExceeded},
			CheckWarning, "`gh auth status` did not answer in time", "Check your internet connection, then run focus doctor again"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.gh["auth status --hostname github.com"] = tc.result
			checks := f.doctor()
			wantRow(t, row(t, checks, "GitHub CLI"), tc.status, tc.detail, tc.fix)
			// The scope is checked only on a working login.
			hasScopeRow := slices.Contains(names(checks), "GitHub read:project scope")
			if hasScopeRow != (tc.status == CheckOK) {
				t.Errorf("scope row present = %v, rows %q", hasScopeRow, names(checks))
			}
		})
	}
}

func TestDoctorProjectScope(t *testing.T) {
	const (
		ok      = "the gh login has read:project, which web (board acme/7) needs"
		lacks   = "the gh login lacks read:project, which web (board acme/7) needs"
		probed  = "a board query works, which web (board acme/7) needs (gh shows no token scopes, so Focus asked GitHub)"
		noBoard = "the gh login can't read boards, which web (board acme/7) needs"
	)
	insufficient, err := os.ReadFile(filepath.Join("..", "ghcli", "testdata", "insufficient_scopes.json"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		status string // the gh auth status fixture
		probe  *ghResult
		want   CheckStatus
		detail string
		fix    string
	}{
		{"scopes line with read:project", "with_read_project.txt", nil, CheckOK, ok, ""},
		{"scopes line with project", "two_accounts.txt", nil, CheckOK, ok, ""},
		{"older gh's scopes line", "old_format.txt", nil, CheckOK, ok, ""},
		{"scopes line without it", "without_read_project.txt", nil, CheckMissing, lacks, "gh auth refresh -s read:project"},
		{"no scopes line, probe works", "no_scopes_line.txt",
			&ghResult{res: ghcli.Result{Stdout: []byte(`{"data":{"viewer":{"projectsV2":{"totalCount":2}}}}`)}},
			CheckOK, probed, ""},
		{"no scopes line, probe lacks the scope", "no_scopes_line.txt",
			&ghResult{res: ghcli.Result{Stdout: insufficient, ExitCode: 1}},
			CheckMissing, noBoard, "gh auth refresh -s read:project"},
		{"no scopes line, probe can't tell", "no_scopes_line.txt",
			&ghResult{err: context.DeadlineExceeded},
			CheckWarning, "Focus couldn't check the read:project scope: gh did not answer", "check your internet connection; Focus tries again later"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.gh["auth status --hostname github.com"] = ghResult{res: ghcli.Result{Stdout: authFixture(t, tc.status)}}
			if tc.probe != nil {
				f.gh["api graphql"] = *tc.probe
			}
			checks := f.doctor()
			wantRow(t, row(t, checks, "GitHub read:project scope"), tc.want, tc.detail, tc.fix)
			if probed := slices.Contains(f.ghRuns, "api graphql"); probed != (tc.probe != nil) {
				t.Errorf("probe asked = %v, gh runs %q", probed, f.ghRuns)
			}
		})
	}
}

func TestDoctorNoBoardNoScopeRow(t *testing.T) {
	f := healthyFake(t)
	f.gh["auth status --hostname github.com"] = ghResult{res: ghcli.Result{Stdout: authFixture(t, "without_read_project.txt")}}
	f.cfg.Projects = f.cfg.Projects[:1] // api, with no board
	checks := f.doctor()
	if slices.Contains(names(checks), "GitHub read:project scope") || AnyMissing(checks) {
		t.Errorf("rows %+v; want no scope row with no board", checks)
	}
}

func TestDoctorClaudeCode(t *testing.T) {
	type want struct {
		status CheckStatus
		detail string
		fix    string
	}
	for _, tc := range []struct {
		name    string
		setup   func(f *doctorFake)
		install want
		login   *want // nil: no login row
	}{
		{"ok", func(*doctorFake) {}, want{CheckOK, "installed, version 2.1.353", ""}, &want{CheckOK, "logged in", ""}},
		{"not installed", func(f *doctorFake) {
			f.cmds["claude --version"] = cmdResult{err: notFound}
		}, want{CheckMissing, "Claude Code is not installed", "Install Claude Code: curl -fsSL https://claude.ai/install.sh | bash"}, nil},
		{"won't run", func(f *doctorFake) {
			f.cmds["claude --version"] = cmdResult{err: errors.New("exit status 3")}
		}, want{CheckWarning, "`claude --version` failed: exit status 3", "Reinstall or update Claude Code: `claude update`"},
			&want{CheckOK, "logged in", ""}},
		{"logged out", func(f *doctorFake) {
			f.cmds["claude auth status --json"] = cmdResult{out: `{"loggedIn": false}`, err: errors.New("exit status 1")}
		}, want{CheckOK, "installed", ""}, &want{CheckMissing, "Claude Code is not logged in", "Run `claude` once and log in"}},
		{"login unknown", func(f *doctorFake) {
			f.cmds["claude auth status --json"] = cmdResult{err: errors.New("exit status 1")}
		}, want{CheckOK, "installed", ""}, &want{CheckWarning, "Focus couldn't tell whether Claude Code is logged in",
			"Update Claude Code with `claude update`, then run `claude auth status`"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			tc.setup(f)
			checks := f.doctor()
			wantRow(t, row(t, checks, "Claude Code"), tc.install.status, tc.install.detail, tc.install.fix)
			if tc.login == nil {
				if slices.Contains(names(checks), "Claude Code login") {
					t.Errorf("a login row for a Claude Code that is not installed")
				}
			} else {
				wantRow(t, row(t, checks, "Claude Code login"), tc.login.status, tc.login.detail, tc.login.fix)
			}
		})
	}
}

func TestDoctorClaudeHooks(t *testing.T) {
	f := healthyFake(t)
	wantRow(t, row(t, f.doctor(), "Claude Code hooks"), CheckOK, "Focus's hooks are in place and run this focus", "")

	f = healthyFake(t)
	f.hooks = false
	checks := f.doctor()
	wantRow(t, row(t, checks, "Claude Code hooks"), CheckMissing, "Focus's hooks are not all in", "Run `focus hooks install` to add Focus's hooks")
	if !AnyMissing(checks) {
		t.Error("AnyMissing = false with no hooks")
	}
}

func TestDoctorClaudeHooksForAMovedFocus(t *testing.T) {
	f := healthyFake(t)
	settings := filepath.Join(t.TempDir(), "settings.json")
	old := &claude.Driver{SettingsFile: settings}
	if err := old.HookPatch("/usr/local/bin/focus").Write(); err != nil {
		t.Fatal(err)
	}
	drv := &claude.Driver{SettingsFile: settings, FocusBin: doctorFocusBin, Run: claude.Runner(f.run)}
	checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{drv},
		Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, row(t, checks, "Claude Code hooks"), CheckMissing,
		"Focus's hooks in "+settings+" run /usr/local/bin/focus, not this focus (/opt/homebrew/bin/focus)",
		"Run `focus hooks install` to point them at this focus")
}

func TestDoctorClaudeHooksUnreadable(t *testing.T) {
	f := healthyFake(t)
	settings := filepath.Join(t.TempDir(), "settings.json")
	if err := os.WriteFile(settings, []byte(`{"hooks": `), 0o600); err != nil {
		t.Fatal(err)
	}
	drv := &claude.Driver{SettingsFile: settings, FocusBin: doctorFocusBin, Run: claude.Runner(f.run)}
	checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{drv},
		Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, row(t, checks, "Claude Code hooks"), CheckMissing, "not valid JSON",
		"Fix the JSON in "+settings+", then run `focus hooks install`")

	// Without its own path, Focus can't tell whether the hooks are its.
	drv.FocusBin = ""
	checks, err = Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{drv},
		Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, row(t, checks, "Claude Code hooks"), CheckWarning, "Focus doesn't know its own path", "Run Focus from its installed path")
}

func TestDoctorConfig(t *testing.T) {
	t.Run("ok", func(t *testing.T) {
		f := healthyFake(t)
		f.cfg.Projects = f.cfg.Projects[:1]
		wantRow(t, row(t, f.doctor(), "Config"), CheckOK, "/home/config.toml loads, with 1 project", "")
	})
	t.Run("no projects yet", func(t *testing.T) {
		f := healthyFake(t)
		f.cfg.Projects = nil
		checks := f.doctor()
		wantRow(t, row(t, checks, "Config"), CheckWarning, "no projects yet in /home/config.toml",
			"Add a [[project]] with its name and repos to /home/config.toml")
		if AnyMissing(checks) {
			t.Error("no projects counts as missing")
		}
	})
	t.Run("warnings", func(t *testing.T) {
		f := healthyFake(t)
		f.cfg.Warnings = []config.Problem{{File: "/home/workflows/ship.md", Project: "web",
			Message: `finish = "done", but the workflow never says to run focus done`, Fix: "add a line that tells the agent to run focus done"}}
		checks := f.doctor()
		var rows []Check
		for _, c := range checks {
			if c.Name == "Config" {
				rows = append(rows, c)
			}
		}
		if len(rows) != 2 {
			t.Fatalf("config rows %+v, want the file and its warning", rows)
		}
		wantRow(t, rows[0], CheckOK, "loads", "")
		wantRow(t, rows[1], CheckWarning, `/home/workflows/ship.md: project "web": finish = "done", but the workflow never says to run focus done`,
			"add a line that tells the agent to run focus done")
	})
	t.Run("problems, a row each", func(t *testing.T) {
		f := healthyFake(t)
		f.cfg = nil
		f.cfgErr = config.Problems{
			{File: "/home/config.toml", Message: `unknown key "defaults.agnet"`, Fix: "check its spelling"},
			{File: "/home/config.toml", Project: "web", Message: `agent "gpt" is not known`, Fix: `use "claude" or "codex"`},
		}
		checks := f.doctor()
		var rows []Check
		for _, c := range checks {
			if c.Name == "Config" {
				rows = append(rows, c)
			}
		}
		if len(rows) != 2 {
			t.Fatalf("config rows %+v, want one per problem", rows)
		}
		wantRow(t, rows[0], CheckMissing, `/home/config.toml: unknown key "defaults.agnet"`, "check its spelling")
		wantRow(t, rows[1], CheckMissing, `/home/config.toml: project "web": agent "gpt" is not known`, `use "claude" or "codex"`)
		if !AnyMissing(checks) {
			t.Error("AnyMissing = false with a config that doesn't load")
		}
		// With no config, Focus can't know of a board, so there is no
		// scope row.
		if slices.Contains(names(checks), "GitHub read:project scope") {
			t.Error("a scope row with no config")
		}
	})
	t.Run("keymap", func(t *testing.T) {
		const file = "/home/keymap.toml"
		for _, tc := range []struct {
			k      KeymapCheck
			status CheckStatus
			detail string
			fix    string
		}{
			{KeymapCheck{File: file}, CheckOK, "no /home/keymap.toml, so every key is the default one", ""},
			{KeymapCheck{File: file, Found: true, Changed: 1}, CheckOK, "/home/keymap.toml loads, with the keys of 1 action changed", ""},
			{KeymapCheck{File: file, Found: true}, CheckOK, "with the keys of 0 actions changed", ""},
			{KeymapCheck{File: file, Found: true, Problems: config.Problems{{File: file, Message: `[diff] "x": no`, Fix: "do"}}},
				CheckWarning, `/home/keymap.toml: [diff] "x": no`, "do"},
		} {
			d := doctor{cfg: DoctorConfig{Keymap: &tc.k}}
			d.keymap()
			wantRow(t, row(t, d.checks, CheckKeymap), tc.status, tc.detail, tc.fix)
		}
	})
	t.Run("other error", func(t *testing.T) {
		f := healthyFake(t)
		f.cfg = nil
		f.cfgErr = errors.New("permission denied")
		wantRow(t, row(t, f.doctor(), "Config"), CheckMissing, "/home/config.toml doesn't load: permission denied", "Fix /home/config.toml")
	})
}

func TestDoctorCancelled(t *testing.T) {
	f := healthyFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := Doctor(ctx, DoctorConfig{Config: f.cfg, Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Doctor = %v, want context.Canceled", err)
	}
}

func TestCheckStatusString(t *testing.T) {
	for s, want := range map[CheckStatus]string{CheckOK: "ok", CheckWarning: "warning", CheckMissing: "missing", CheckSkipped: "skipped", 9: "CheckStatus(9)"} {
		if got := s.String(); got != want {
			t.Errorf("%d.String() = %q, want %q", int(s), got, want)
		}
	}
}

func TestParseAuthStatus(t *testing.T) {
	for _, tc := range []struct {
		file string
		want AuthStatus
	}{
		{"with_read_project.txt", AuthStatus{LoggedIn: true, Account: "octocat", HasScopes: true,
			Scopes: []string{"gist", "read:org", "read:project", "repo", "workflow"}}},
		{"without_read_project.txt", AuthStatus{LoggedIn: true, Account: "octocat", HasScopes: true,
			Scopes: []string{"gist", "read:org", "repo", "workflow"}}},
		{"no_scopes_line.txt", AuthStatus{LoggedIn: true, Account: "octocat-bot[bot]"}},
		{"two_accounts.txt", AuthStatus{LoggedIn: true, Account: "octocat", HasScopes: true,
			Scopes: []string{"project", "read:org", "repo"}}},
		{"old_format.txt", AuthStatus{LoggedIn: true, Account: "octocat", HasScopes: true,
			Scopes: []string{"gist", "read:org", "read:project", "repo"}}},
		{"not_logged_in.txt", AuthStatus{NotLoggedIn: true}},
		{"token_invalid.txt", AuthStatus{Failed: true, Account: "octocat", Problem: "The token in keyring is invalid."}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			got := ParseAuthStatus(string(authFixture(t, tc.file)))
			if got.LoggedIn != tc.want.LoggedIn || got.Failed != tc.want.Failed || got.NotLoggedIn != tc.want.NotLoggedIn ||
				got.Account != tc.want.Account || got.Problem != tc.want.Problem || got.HasScopes != tc.want.HasScopes ||
				!slices.Equal(got.Scopes, tc.want.Scopes) {
				t.Errorf("ParseAuthStatus = %+v, want %+v", got, tc.want)
			}
		})
	}
	if got := ParseAuthStatus(""); got.LoggedIn || got.Failed || got.NotLoggedIn {
		t.Errorf("ParseAuthStatus(\"\") = %+v, want nothing known", got)
	}
}

// TestDoctorAgentCheckStalls: an agent command that never returns, such as
// claude auth status waiting on a keychain prompt, is cut off by the
// timeout and shows as a warning row; the other rows still come (#91 F1).
func TestDoctorAgentCheckStalls(t *testing.T) {
	for _, stalls := range []string{"claude --version", "claude auth status --json"} {
		t.Run(stalls, func(t *testing.T) {
			f := healthyFake(t)
			run := func(c context.Context, name string, args ...string) ([]byte, error) {
				if strings.Join(append([]string{name}, args...), " ") == stalls {
					<-c.Done()
					return nil, c.Err()
				}
				return f.run(c, name, args...)
			}
			drv := &claude.Driver{SettingsFile: filepath.Join(t.TempDir(), "settings.json"), FocusBin: doctorFocusBin, Run: claude.Runner(run)}
			start := time.Now()
			checks, err := Doctor(context.Background(), DoctorConfig{
				Config: f.cfg, Agents: []agent.AgentDriver{drv},
				Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH), Timeout: 100 * time.Millisecond,
			})
			if err != nil {
				t.Fatalf("Doctor: %v", err)
			}
			if took := time.Since(start); took > 5*time.Second {
				t.Errorf("Doctor took %v with a 100ms timeout", took)
			}
			wantRow(t, row(t, checks, "Claude Code"), CheckWarning, "didn't finish within 100ms", FixDoctorAgain)
			if slices.Contains(names(checks), "Claude Code login") {
				t.Error("a login row from a check that didn't finish")
			}
			wantRow(t, row(t, checks, "Config"), CheckOK, "loads", "")
		})
	}
}

// TestDoctorCancelledDuringTheAgentCheck: the caller's context ending is
// still an error, not a warning row.
func TestDoctorCancelledDuringTheAgentCheck(t *testing.T) {
	f := healthyFake(t)
	ctx, cancel := context.WithCancel(context.Background())
	run := func(c context.Context, name string, args ...string) ([]byte, error) {
		if name == "claude" {
			cancel()
			<-c.Done()
			return nil, c.Err()
		}
		return f.run(c, name, args...)
	}
	drv := &claude.Driver{SettingsFile: filepath.Join(t.TempDir(), "settings.json"), FocusBin: doctorFocusBin, Run: claude.Runner(run)}
	_, err := Doctor(ctx, DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{drv}, Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if !errors.Is(err, context.Canceled) {
		t.Errorf("Doctor = %v, want context.Canceled", err)
	}
}

const codexTrustFix = "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries."

// codexDoctor runs Doctor against the fake with both agents' real drivers,
// Codex's on a temporary CODEX_HOME, whose hooks run hooksBin (none when
// empty).
func (f *doctorFake) codexDoctor(hooksBin string, seen func(context.Context, string) (bool, error)) []Check {
	f.t.Helper()
	f.t.Setenv("CODEX_HOME", f.t.TempDir())
	cl := &claude.Driver{SettingsFile: filepath.Join(f.t.TempDir(), "settings.json"), FocusBin: doctorFocusBin, Run: claude.Runner(f.run)}
	if err := cl.HookPatch(doctorFocusBin).Write(); err != nil {
		f.t.Fatal(err)
	}
	cx := codex.New(doctorFocusBin, nil)
	cx.Run = codex.Runner(f.run)
	if hooksBin != "" {
		if err := cx.HookPatch(hooksBin).Write(); err != nil {
			f.t.Fatal(err)
		}
	}
	checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{cl, cx},
		HooksSeen: seen, Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH)})
	if err != nil {
		f.t.Fatal(err)
	}
	return checks
}

// withCodex adds a ready Codex to a healthy fake.
func withCodex(t *testing.T) *doctorFake {
	f := healthyFake(t)
	f.cmds["codex --version"] = cmdResult{out: "codex-cli 0.179.0\n"}
	f.cmds["codex login status"] = cmdResult{}
	return f
}

// codexProject makes Codex the agent of one of the config's projects.
func codexProject(f *doctorFake) { f.cfg.Projects[0].Agent = "codex" }

func TestDoctorCodex(t *testing.T) {
	loggedOut := &exec.ExitError{Stderr: []byte("Not logged in\n")}
	seen := func(context.Context, string) (bool, error) { return true, nil }
	for _, tc := range []struct {
		name     string
		setup    func(f *doctorFake)
		hooksBin string
		seen     func(context.Context, string) (bool, error)
		row      string
		status   CheckStatus
		detail   string
		fix      string
		fails    bool
		// rows are Codex's rows.
		rows []string
	}{
		{name: "trust seen", hooksBin: doctorFocusBin, seen: seen, row: "Codex hook trust", status: CheckOK, detail: "seen",
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "trust unknown", hooksBin: doctorFocusBin, row: "Codex hook trust", status: CheckWarning, detail: "unknown", fix: codexTrustFix,
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "trust can't be read", hooksBin: doctorFocusBin,
			seen: func(context.Context, string) (bool, error) { return false, errors.New("disk I/O error") },
			row:  "Codex hook trust", status: CheckWarning, detail: "couldn't read its events: disk I/O error", fix: codexTrustFix,
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "not installed, Claude Code ready", setup: func(f *doctorFake) { f.cmds["codex --version"] = cmdResult{err: notFound} },
			row: "Codex", status: CheckWarning, detail: "Codex is not installed (no `codex` on PATH); Focus works with Claude Code alone",
			fix: "Install Codex 0.124 or later: npm install -g @openai/codex", rows: []string{"Codex"}},
		{name: "neither ready", setup: func(f *doctorFake) {
			f.cmds["codex --version"] = cmdResult{err: notFound}
			f.cmds["claude auth status --json"] = cmdResult{out: `{"loggedIn": false}`}
		}, row: "Codex", status: CheckMissing, detail: "Codex is not installed", fails: true,
			fix: "Install Codex 0.124 or later: npm install -g @openai/codex", rows: []string{"Codex"}},
		{name: "0.123", setup: func(f *doctorFake) { f.cmds["codex --version"] = cmdResult{out: "codex-cli 0.123.0\n"} },
			hooksBin: doctorFocusBin, seen: seen, row: "Codex", status: CheckMissing, detail: "Codex 0.123.0 is older than 0.124", fails: true,
			fix:  "Upgrade Codex to 0.124 or later: npm install -g @openai/codex@latest, or brew upgrade codex if Homebrew installed it",
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "0.150, without every hook", setup: func(f *doctorFake) { f.cmds["codex --version"] = cmdResult{out: "codex-cli 0.150.0\n"} },
			hooksBin: doctorFocusBin, seen: seen, row: "Codex", status: CheckWarning, detail: "Codex 0.150.0 has no hook for a usage limit or an expired login",
			fix:  "Upgrade Codex to 0.164 or later: npm install -g @openai/codex@latest, or brew upgrade codex if Homebrew installed it",
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "logged out", setup: func(f *doctorFake) { f.cmds["codex login status"] = cmdResult{err: loggedOut} },
			hooksBin: doctorFocusBin, seen: seen, row: "Codex login", status: CheckMissing, detail: "Codex is not logged in", fix: "Run `codex login`", fails: true,
			rows: []string{"Codex", "Codex login", "Codex hooks", "Codex hook trust"}},
		{name: "hooks missing", setup: codexProject, seen: seen, row: "Codex hooks", status: CheckMissing, detail: "Focus's hooks are not all in", fails: true,
			fix: "Run `focus hooks install` to add Focus's hooks", rows: []string{"Codex", "Codex login", "Codex hooks"}},
		{name: "hooks for another focus", setup: codexProject, hooksBin: "/usr/local/bin/focus", row: "Codex hooks", status: CheckMissing, fails: true,
			detail: "run /usr/local/bin/focus, not this focus (/opt/homebrew/bin/focus)",
			fix:    "Run `focus hooks install` to point them at this focus", rows: []string{"Codex", "Codex login", "Codex hooks"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withCodex(t)
			if tc.setup != nil {
				tc.setup(f)
			}
			checks := f.codexDoctor(tc.hooksBin, tc.seen)
			wantRow(t, row(t, checks, tc.row), tc.status, tc.detail, tc.fix)
			if got := AnyMissing(checks); got != tc.fails {
				t.Errorf("AnyMissing = %v, want %v: %+v", got, tc.fails, checks)
			}
			var rows []string
			for _, n := range names(checks) {
				if strings.HasPrefix(n, "Codex") {
					rows = append(rows, n)
				}
			}
			if !slices.Equal(rows, tc.rows) {
				t.Errorf("rows = %q, want %q", rows, tc.rows)
			}
		})
	}
}

// What is wrong with an agent that can't run is a notice while another agent
// can, and only then. Missing hooks alone don't make one.
func TestDoctorNotices(t *testing.T) {
	loggedOut := func(f *doctorFake) {
		f.cmds["codex login status"] = cmdResult{err: &exec.ExitError{Stderr: []byte("Not logged in\n")}}
	}
	for _, tc := range []struct {
		name     string
		setup    func(f *doctorFake)
		hooksBin string
		want     []string
	}{
		{"both ready", func(*doctorFake) {}, doctorFocusBin, nil},
		{"Codex missing", func(f *doctorFake) { f.cmds["codex --version"] = cmdResult{err: notFound} }, "", []string{"Codex"}},
		{"Codex too old", func(f *doctorFake) { f.cmds["codex --version"] = cmdResult{out: "codex-cli 0.118.0\n"} }, doctorFocusBin, []string{"Codex"}},
		{"Codex logged out", loggedOut, doctorFocusBin, []string{"Codex login"}},
		{"Codex logged out, no hooks", loggedOut, "", []string{"Codex login", "Codex hooks"}},
		{"Codex without hooks", func(*doctorFake) {}, "", nil},
		{"Claude Code missing", func(f *doctorFake) { f.cmds["claude --version"] = cmdResult{err: notFound} }, doctorFocusBin, []string{"Claude Code"}},
		{"neither ready", func(f *doctorFake) {
			f.cmds["claude --version"] = cmdResult{err: notFound}
			loggedOut(f)
		}, doctorFocusBin, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withCodex(t)
			tc.setup(f)
			var got []string
			for _, c := range f.codexDoctor(tc.hooksBin, nil) {
				if c.Notice {
					got = append(got, c.Name)
				}
			}
			if !slices.Equal(got, tc.want) {
				t.Errorf("notices %q, want %q", got, tc.want)
			}
		})
	}
}

// Hooks missing from an agent that no project uses are only a warning, which
// the TUI doesn't show at start, while another agent is ready.
func TestDoctorHooksOfAnUnusedAgent(t *testing.T) {
	const unused = "; no project in the config uses Codex"
	for _, tc := range []struct {
		name     string
		setup    func(f *doctorFake)
		hooksBin string
		status   CheckStatus
	}{
		{"unused", func(*doctorFake) {}, "", CheckWarning},
		{"unused, hooks for another focus", func(*doctorFake) {}, "/usr/local/bin/focus", CheckWarning},
		{"unused and its CLI is broken", func(f *doctorFake) {
			f.cmds["codex --version"] = cmdResult{err: errors.New("spawn ENOENT")}
			f.cmds["codex login status"] = cmdResult{err: errors.New("spawn ENOENT")}
		}, "", CheckWarning},
		{"a project uses it", codexProject, "", CheckMissing},
		{"the default agent", func(f *doctorFake) { f.cfg.Defaults.Agent = "codex" }, "", CheckMissing},
		{"no config", func(f *doctorFake) { f.cfg = nil }, "", CheckMissing},
		{"Claude Code logged out", func(f *doctorFake) {
			f.cmds["claude auth status --json"] = cmdResult{out: `{"loggedIn": false}`}
		}, "", CheckMissing},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := withCodex(t)
			tc.setup(f)
			checks := f.codexDoctor(tc.hooksBin, nil)
			got := row(t, checks, "Codex hooks")
			if got.Status != tc.status || got.Notice || got.Fix == "" {
				t.Errorf("Codex hooks = %+v, want %v with a fix and no notice", got, tc.status)
			}
			warning := tc.status == CheckWarning
			if strings.HasSuffix(got.Detail, unused) != warning {
				t.Errorf("detail %q; want it to end in %q: %v", got.Detail, unused, warning)
			}
			if AnyMissing(checks) == warning {
				t.Errorf("AnyMissing = %v, want %v: %+v", !warning, warning, checks)
			}
		})
	}
}

// Claude Code missing with Codex ready is a warning too, with no hooks row,
// since focus hooks install would skip it.
func TestDoctorCodexAlone(t *testing.T) {
	f := withCodex(t)
	f.cmds["claude --version"] = cmdResult{err: notFound}
	checks := f.codexDoctor(doctorFocusBin, nil)
	wantRow(t, row(t, checks, "Claude Code"), CheckWarning, "Focus works with Codex alone", "Install Claude Code: curl -fsSL https://claude.ai/install.sh | bash")
	if AnyMissing(checks) || slices.Contains(names(checks), "Claude Code hooks") {
		t.Errorf("rows %+v; want nothing missing and no Claude Code hooks row", checks)
	}
}

// The timeout bounds Codex's check as it bounds Claude Code's.
func TestDoctorCodexCheckStalls(t *testing.T) {
	f := withCodex(t)
	drv := &codex.Driver{HooksFile: filepath.Join(t.TempDir(), "hooks.json"), FocusBin: doctorFocusBin,
		Run: func(c context.Context, _ string, _ ...string) ([]byte, error) {
			<-c.Done()
			return nil, c.Err()
		}}
	checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{drv},
		Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH), Timeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, row(t, checks, "Codex"), CheckWarning, "didn't finish within 100ms", FixDoctorAgain)
}

// An agent whose check timed out isn't known to work, so it doesn't soften the
// other one's "not installed", whichever of the two it is.
func TestDoctorOneAgentStallsTheOtherIsMissing(t *testing.T) {
	stall := func(c context.Context, _ string, _ ...string) ([]byte, error) {
		<-c.Done()
		return nil, c.Err()
	}
	missing := func(context.Context, string, ...string) ([]byte, error) { return nil, notFound }
	for _, tc := range []struct {
		name             string
		claude, codex    func(context.Context, string, ...string) ([]byte, error)
		stalled, missing string
	}{
		{"Claude Code stalls", stall, missing, "Claude Code", "Codex"},
		{"Codex stalls", missing, stall, "Codex", "Claude Code"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{
				&claude.Driver{SettingsFile: filepath.Join(t.TempDir(), "settings.json"), FocusBin: doctorFocusBin, Run: tc.claude},
				&codex.Driver{HooksFile: filepath.Join(t.TempDir(), "hooks.json"), FocusBin: doctorFocusBin, Run: tc.codex},
			}, Terminal: f.quietTerminal, Run: f.run, GH: ghcli.RunnerFunc(f.runGH), Timeout: 100 * time.Millisecond})
			if err != nil {
				t.Fatal(err)
			}
			wantRow(t, row(t, checks, tc.stalled), CheckWarning, "didn't finish within 100ms", FixDoctorAgain)
			c := row(t, checks, tc.missing)
			if c.Status != CheckMissing || !strings.Contains(c.Detail, "is not installed") || strings.Contains(c.Detail, "Focus works with") {
				t.Errorf("%s = %s %q; want missing, with no claim that Focus works with %s", c.Name, c.Status, c.Detail, tc.stalled)
			}
			if !AnyMissing(checks) {
				t.Error("AnyMissing = false with no agent known to be ready")
			}
		})
	}
}

// focus done is the agent's own command, not a hook, so it shows no trust.
func TestHooksSeen(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()
	if _, err := st.InsertSession(ctx, store.Session{ID: "s", Project: "p", Agent: codex.Name}); err != nil {
		t.Fatal(err)
	}
	h := &Hook{Store: st}
	if _, err := h.Done(ctx, "s"); err != nil {
		t.Fatal(err)
	}
	if seen, err := HooksSeen(ctx, st, codex.Name); err != nil || seen {
		t.Errorf("after focus done: HooksSeen = %v, %v; want false", seen, err)
	}
	if _, err := st.AppendEvent(ctx, AgentEvent("s", agent.Event{Hook: "PostModelRequest"}, time.Now())); err != nil {
		t.Fatal(err)
	}
	if seen, err := HooksSeen(ctx, st, codex.Name); err != nil || !seen {
		t.Errorf("after a hook event: HooksSeen = %v, %v; want true", seen, err)
	}
}
