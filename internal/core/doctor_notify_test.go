package core

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/terminal"
)

func TestDoctorTerminalNotifier(t *testing.T) {
	for _, tc := range []struct {
		name   string
		result cmdResult
		status CheckStatus
		detail string
		fix    string
	}{
		{"ok", cmdResult{out: "terminal-notifier 2.0.0.\n"}, CheckOK, "installed, version 2.0.0", ""},
		{"no version", cmdResult{out: "\n"}, CheckOK, "installed", ""},
		{"not installed", cmdResult{err: notFound}, CheckWarning, "Notifications will have no click action and won't group.",
			"Install with `brew install terminal-notifier`"},
		{"fails", cmdResult{err: errors.New("exit status 1")}, CheckWarning, "`terminal-notifier -version` failed, so notifications may not show: exit status 1",
			"brew reinstall terminal-notifier"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.cmds["terminal-notifier -version"] = tc.result
			checks := f.doctor()
			wantRow(t, row(t, checks, "terminal-notifier"), tc.status, tc.detail, tc.fix)
			if AnyMissing(checks) {
				t.Error("AnyMissing = true, want doctor to pass")
			}
		})
	}
}

// deniedScript is osascript as macOS refuses it.
func deniedScript(context.Context) (string, error) {
	return "", &terminal.CommandError{Name: "osascript", Err: errors.New("exit status 1"),
		Stderr: "execution error: Not authorized to send Apple events to iTerm. (-1743)"}
}

func TestDoctorAutomation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		setup  func(f *doctorFake)
		status CheckStatus
		detail string
		fix    string
		asks   string // the bundle asked, "" for none
	}{
		{"allowed", func(*doctorFake) {}, CheckOK, "the app that ran Focus may control iTerm2", "", terminal.BundleITerm2},
		{"allowed, Terminal.app", func(f *doctorFake) { f.cfg.Defaults.Terminal = config.TerminalApp },
			CheckOK, "may control Terminal.app", "", terminal.BundleTerminal},
		{"denied", func(f *doctorFake) { f.osascript = deniedScript }, CheckWarning, "macOS doesn't let Focus control iTerm2 (-1743)",
			"open System Settings, Privacy & Security, Automation, and allow the app that ran Focus to control iTerm2", terminal.BundleITerm2},
		{"no GUI session", func(f *doctorFake) { f.manager = "Background" }, CheckSkipped, "there is no GUI session here", FixNoGUISession, ""},
		{"not running", func(f *doctorFake) {
			f.osascript = func(context.Context) (string, error) { return "not running\n", nil }
		}, CheckSkipped, "iTerm2 isn't running", "Open iTerm2, then run focus doctor again", terminal.BundleITerm2},
		{"another error", func(f *doctorFake) {
			f.osascript = func(context.Context) (string, error) { return "", errors.New("boom") }
		}, CheckWarning, "Focus couldn't tell whether it may control iTerm2", "Run focus doctor again", terminal.BundleITerm2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			tc.setup(f)
			checks := f.doctor()
			wantRow(t, row(t, checks, "Automation"), tc.status, tc.detail, tc.fix)
			if AnyMissing(checks) {
				t.Error("AnyMissing = true, want doctor to pass")
			}
			if tc.asks == "" {
				if len(f.asked)+len(f.notices) != 0 {
					t.Errorf("asked %q after saying %q, want neither", f.asked, f.notices)
				}
				return
			}
			if len(f.asked) != 1 || !strings.Contains(f.asked[0], tc.asks) {
				t.Errorf("asked %q, want %s once", f.asked, tc.asks)
			}
			if len(f.notices) != 1 || !strings.Contains(f.notices[0], "macOS may ask") {
				t.Errorf("said %q, want that macOS may ask", f.notices)
			}
		})
	}
}

// A prompt nobody answers is cut off by the timeout, and the other rows still
// come.
func TestDoctorAutomationPromptUnanswered(t *testing.T) {
	f := healthyFake(t)
	f.osascript = func(ctx context.Context) (string, error) {
		<-ctx.Done()
		return "", errors.New("signal: killed")
	}
	checks, err := Doctor(context.Background(), DoctorConfig{Config: f.cfg, Terminal: f.terminal,
		Notice: func(text string) { f.notices = append(f.notices, text) },
		Run:    f.run, GH: ghcli.RunnerFunc(f.runGH), Timeout: 100 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	wantRow(t, row(t, checks, "Automation"), CheckWarning, "iTerm2 didn't answer within 100ms", "Answer macOS's question, then run focus doctor again")
	wantRow(t, row(t, checks, "Config"), CheckOK, "loads", "")
}

func TestDoctorMainTerminal(t *testing.T) {
	const fallbackFix = `Install iTerm2, or set terminal = "terminal" under [defaults] in /home/config.toml`
	for _, tc := range []struct {
		name       string
		configured string
		iterm      bool
		status     CheckStatus
		detail     string
		fix        string
	}{
		{"iTerm2", config.TerminalITerm2, true, CheckOK, "opens Focus in iTerm2", ""},
		{"by default", "", true, CheckOK, "opens Focus in iTerm2", ""},
		{"Terminal.app", config.TerminalApp, true, CheckOK, "opens Focus in Terminal.app", ""},
		{"Terminal.app, no iTerm2", config.TerminalApp, false, CheckOK, "opens Focus in Terminal.app", ""},
		{"iTerm2 missing", config.TerminalITerm2, false, CheckWarning, "iTerm2 isn't installed: Focus will open in Terminal.app", fallbackFix},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := healthyFake(t)
			f.cfg.Defaults.Terminal, f.iterm = tc.configured, tc.iterm
			checks := f.doctor()
			wantRow(t, row(t, checks, "Main terminal"), tc.status, tc.detail, tc.fix)
			if AnyMissing(checks) {
				t.Error("AnyMissing = true, want doctor to pass")
			}
			if !tc.iterm && (len(f.asked) != 1 || strings.Contains(f.asked[0], terminal.BundleITerm2)) {
				t.Errorf("asked %q, want Terminal.app, as naming iTerm2 needs it installed", f.asked)
			}
		})
	}
	// A config that doesn't load leaves the default.
	f := healthyFake(t)
	f.cfg, f.cfgErr = nil, errors.New("permission denied")
	wantRow(t, row(t, f.doctor(), "Main terminal"), CheckOK, "opens Focus in iTerm2", "")
}

// The caller's context ending during the new checks is an error, not a row.
func TestDoctorCancelledDuringTheNotificationChecks(t *testing.T) {
	for _, during := range []string{"terminal-notifier", "osascript"} {
		t.Run(during, func(t *testing.T) {
			f := healthyFake(t)
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f.osascript = func(context.Context) (string, error) { cancel(); return "", context.Canceled }
			run := func(c context.Context, name string, args ...string) ([]byte, error) {
				if name == during {
					cancel()
					return nil, context.Canceled
				}
				return f.run(c, name, args...)
			}
			_, err := Doctor(ctx, DoctorConfig{Config: f.cfg, Agents: []agent.AgentDriver{}, Terminal: f.terminal,
				Notice: func(text string) { f.notices = append(f.notices, text) }, Run: run, GH: ghcli.RunnerFunc(f.runGH)})
			if !errors.Is(err, context.Canceled) {
				t.Errorf("Doctor = %v, want context.Canceled", err)
			}
		})
	}
}

func TestSumUp(t *testing.T) {
	of := func(ss ...CheckStatus) []Check {
		cs := []Check{{Status: CheckOK}}
		for _, s := range ss {
			cs = append(cs, Check{Status: s})
		}
		return cs
	}
	for want, checks := range map[string][]Check{
		"Everything Focus needs is in place":                         of(),
		"Nothing is missing; 1 warning to look at":                   of(CheckWarning),
		"Nothing is missing; 1 check skipped":                        of(CheckSkipped),
		"Nothing is missing; 2 warnings to look at, 1 check skipped": of(CheckWarning, CheckSkipped, CheckWarning),
		"Nothing is missing; 2 checks skipped":                       slices.Concat(of(CheckSkipped), of(CheckSkipped)),
	} {
		if got := SumUp(checks); got != want {
			t.Errorf("SumUp = %q, want %q", got, want)
		}
	}
}
