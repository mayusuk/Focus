package terminal

import (
	"context"
	"errors"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

const testUUID = "6A1D2B9C-4E5F-4A6B-8C7D-9E0F1A2B3C4D"

func TestRaiseITerm2(t *testing.T) {
	f := &fakeRun{reply: func(call) (string, error) { return "raised\n", nil }}
	err := mac(f, ConfigITerm2, true).Raise(WindowRef{App: AppITerm2, TTY: "/dev/ttys004", ITermSession: testUUID})
	if err != nil {
		t.Fatalf("Raise: %v", err)
	}
	if len(f.calls) != 1 || f.calls[0].Name != "osascript" {
		t.Fatalf("calls = %+v, want one osascript", f.calls)
	}
	assertValuesOnlyInArgv(t, f.calls[0], raiseITermScript, []string{testUUID}, testUUID)
}

// The tty is a value that could hold anything; it reaches the script only
// through argv.
func TestRaiseTerminalTTYIsOnlyInArgv(t *testing.T) {
	for _, tty := range []string{
		"/dev/ttys003",
		`/dev/tty "quoted" & it's`,
		"/dev/tty with spaces",
		"/dev/tty\nend run\ndo shell script \"rm -rf ~\"",
	} {
		f := &fakeRun{reply: func(call) (string, error) { return "raised", nil }}
		if err := mac(f, ConfigITerm2, true).Raise(WindowRef{App: AppTerminal, TTY: tty}); err != nil {
			t.Fatalf("Raise(%q): %v", tty, err)
		}
		if len(f.calls) != 1 {
			t.Fatalf("calls = %+v, want one", f.calls)
		}
		assertValuesOnlyInArgv(t, f.calls[0], raiseTerminalScript, []string{tty}, tty)
	}
}

// Unminimising or selecting a window reorders the windows, and the loop
// variables are references by position, so once the match is found a raise
// script may use only the window's ID and positions inside that window.
func TestRaiseScriptsPinTheWindow(t *testing.T) {
	loopVar := regexp.MustCompile(`\b[wts]\b`)
	for _, tt := range []struct {
		name   string
		script []string
		match  string
	}{
		{"iTerm2", raiseITermScript, `if (id of s as text) is sid then`},
		{"Terminal.app", raiseTerminalScript, `if (tty of t) is ttyPath then`},
	} {
		t.Run(tt.name, func(t *testing.T) {
			pin, match := slices.Index(tt.script, `set wid to id of w`), slices.Index(tt.script, tt.match)
			if pin < 0 || match < pin {
				t.Fatalf("the window's ID is read at line %d and the match is at line %d, want the ID first", pin, match)
			}
			for _, l := range tt.script[match+1:] {
				if loopVar.MatchString(l) {
					t.Errorf("%q uses a loop variable after the match", l)
				}
			}
		})
	}
}

func TestRaiseBundleIDWins(t *testing.T) {
	f := &fakeRun{reply: func(call) (string, error) { return "raised", nil }}
	// TERM_PROGRAM unknown, but the ui row recorded Terminal.app's bundle ID.
	if err := mac(f, ConfigITerm2, false).Raise(WindowRef{App: "", BundleID: BundleTerminal, TTY: "/dev/ttys001"}); err != nil {
		t.Fatalf("Raise: %v", err)
	}
	assertValuesOnlyInArgv(t, f.calls[0], raiseTerminalScript, []string{"/dev/ttys001"})
}

func TestRaiseNotFound(t *testing.T) {
	for _, tt := range []struct {
		name, reply string
		ref         WindowRef
	}{
		{"iTerm2 tab closed", "missing", WindowRef{App: AppITerm2, ITermSession: testUUID}},
		{"iTerm2 not running", "not running\n", WindowRef{App: AppITerm2, ITermSession: testUUID}},
		{"Terminal.app tab closed", "missing\n", WindowRef{App: AppTerminal, TTY: "/dev/ttys009"}},
		{"Terminal.app not running", "not running", WindowRef{App: AppTerminal, TTY: "/dev/ttys009"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRun{reply: func(call) (string, error) { return tt.reply, nil }}
			err := mac(f, ConfigITerm2, true).Raise(tt.ref)
			if !errors.Is(err, ErrNotFound) {
				t.Fatalf("Raise = %v, want ErrNotFound", err)
			}
		})
	}
}

func TestRaiseITerm2NotInstalledRunsNoScript(t *testing.T) {
	f := &fakeRun{}
	err := mac(f, ConfigITerm2, false).Raise(WindowRef{App: AppITerm2, ITermSession: testUUID})
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Raise = %v, want ErrNotFound", err)
	}
	if len(f.calls) != 0 {
		t.Fatalf("calls = %+v, want none: an iTerm2 script doesn't compile without iTerm2", f.calls)
	}
}

func TestRaiseRefusesRefsItCantUse(t *testing.T) {
	for _, tt := range []struct {
		name string
		ref  WindowRef
		want error
	}{
		{"unknown terminal", WindowRef{App: "vscode", TTY: "/dev/ttys001"}, ErrUnsupported},
		{"iTerm2 without a UUID", WindowRef{App: AppITerm2, TTY: "/dev/ttys001"}, nil},
		{"iTerm2 with a bad UUID", WindowRef{App: AppITerm2, ITermSession: `x" & do shell script "id`}, nil},
		{"Terminal.app without a tty", WindowRef{App: AppTerminal}, nil},
		{"Terminal.app with an option for a tty", WindowRef{App: AppTerminal, TTY: "-e"}, nil},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRun{}
			err := mac(f, ConfigITerm2, true).Raise(tt.ref)
			if err == nil {
				t.Fatal("Raise = nil, want an error")
			}
			if tt.want != nil && !errors.Is(err, tt.want) {
				t.Errorf("Raise = %v, want %v", err, tt.want)
			}
			if len(f.calls) != 0 {
				t.Errorf("calls = %+v, want none", f.calls)
			}
		})
	}
}

func TestRaiseUnexpectedReply(t *testing.T) {
	f := &fakeRun{reply: func(call) (string, error) { return "what?", nil }}
	err := mac(f, ConfigITerm2, true).Raise(WindowRef{App: AppTerminal, TTY: "/dev/ttys001"})
	if err == nil || errors.Is(err, ErrNotFound) || !strings.Contains(err.Error(), "what?") {
		t.Fatalf("Raise = %v, want an error naming the reply", err)
	}
}

func TestAutomationDenied(t *testing.T) {
	for _, tt := range []struct {
		name string
		do   func(m *Mac) error
		app  string
	}{
		{"raise iTerm2", func(m *Mac) error { return m.Raise(WindowRef{App: AppITerm2, ITermSession: testUUID}) }, "iTerm2"},
		{"raise Terminal.app", func(m *Mac) error { return m.Raise(WindowRef{App: AppTerminal, TTY: "/dev/ttys001"}) }, "Terminal.app"},
		{"open in iTerm2", func(m *Mac) error { return m.OpenFocus([]string{"/usr/local/bin/focus"}) }, "iTerm2"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRun{reply: func(call) (string, error) { return "", denied(tt.app) }}
			err := tt.do(mac(f, ConfigITerm2, true))
			if !errors.Is(err, ErrAutomationDenied) {
				t.Fatalf("err = %v, want ErrAutomationDenied", err)
			}
			var ae *AutomationError
			if !errors.As(err, &ae) {
				t.Fatalf("err = %v, want an *AutomationError", err)
			}
			want := "open System Settings, Privacy & Security, Automation, and allow the app that ran Focus to control " + tt.app
			if ae.Fix() != want {
				t.Errorf("Fix() = %q, want %q", ae.Fix(), want)
			}
			if !strings.Contains(err.Error(), want) {
				t.Errorf("err = %q, want it to hold the fix", err)
			}
		})
	}
}

// Another osascript failure is not taken for Automation.
func TestOtherScriptErrors(t *testing.T) {
	f := &fakeRun{reply: func(call) (string, error) {
		return "", &CommandError{Name: "osascript", Err: errors.New("exit status 1"),
			Stderr: "51:54: execution error: Terminal got an error: Application isn’t running. (-600)\n"}
	}}
	err := mac(f, ConfigITerm2, true).Raise(WindowRef{App: AppTerminal, TTY: "/dev/ttys001"})
	if err == nil || errors.Is(err, ErrAutomationDenied) || !strings.Contains(err.Error(), "(-600)") {
		t.Fatalf("Raise = %v, want osascript's own error", err)
	}
}

func TestRaiseTimesOut(t *testing.T) {
	f := &fakeRun{}
	m := mac(f, ConfigITerm2, true)
	m.Timeout = 20 * time.Millisecond
	m.Run = func(ctx context.Context, name string, args ...string) (string, error) {
		<-ctx.Done()
		return "", &CommandError{Name: name, Err: ctx.Err()}
	}
	err := m.Raise(WindowRef{App: AppTerminal, TTY: "/dev/ttys001"})
	if err == nil || !strings.Contains(err.Error(), "Automation prompt") {
		t.Fatalf("Raise = %v, want a timeout that mentions the Automation prompt", err)
	}
}

// sh splits line as /bin/sh would, so the test checks the quoting the
// terminal's shell will read.
func sh(t *testing.T, line string) []string {
	t.Helper()
	out, err := exec.Command("/bin/sh", "-c", `printf '%s\0' `+line).Output()
	if err != nil {
		t.Fatalf("sh: %v", err)
	}
	words := strings.Split(string(out), "\x00")
	return words[:len(words)-1]
}

var awkwardArgs = []string{
	"/Applications/Focus Tools/focus",
	"--open",
	`it's "quoted" $HOME ` + "`id`",
	"two\nlines",
	"FOCUS_HOME=/Users/dev/My Focus",
}

func TestOpenFocusInITerm2(t *testing.T) {
	f := &fakeRun{}
	if err := mac(f, ConfigITerm2, true).OpenFocus(awkwardArgs); err != nil {
		t.Fatalf("OpenFocus: %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %+v, want one", f.calls)
	}
	line := ShellJoin(awkwardArgs...)
	assertValuesOnlyInArgv(t, f.calls[0], openITermScript, []string{line}, append(awkwardArgs, line)...)
	if got := sh(t, line); !slices.Equal(got, awkwardArgs) {
		t.Errorf("the shell reads %q, want %q", got, awkwardArgs)
	}
}

func TestOpenFocusInTerminal(t *testing.T) {
	for _, tt := range []struct {
		name       string
		configured string
		iterm      bool
	}{
		{"configured", ConfigTerminal, true},
		{"iTerm2 not installed", ConfigITerm2, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRun{}
			m := mac(f, tt.configured, tt.iterm)
			if got := m.OpenApp(); got != AppTerminal {
				t.Errorf("OpenApp() = %q, want %q", got, AppTerminal)
			}
			if err := m.OpenFocus(awkwardArgs); err != nil {
				t.Fatalf("OpenFocus: %v", err)
			}
			if len(f.calls) != 1 {
				t.Fatalf("calls = %+v, want one", f.calls)
			}
			line := ShellJoin(awkwardArgs...)
			assertValuesOnlyInArgv(t, f.calls[0], openTerminalScript, []string{line}, append(awkwardArgs, line)...)
			for _, c := range f.calls {
				lines, _ := c.script()
				for _, l := range lines {
					if strings.Contains(l, BundleITerm2) || strings.Contains(l, "iTerm") {
						t.Errorf("an iTerm2 script ran: %q", l)
					}
				}
			}
		})
	}
}

// Variables go through env, so a value with a space still reaches Focus.
func TestOpenFocusEnvironmentThroughEnv(t *testing.T) {
	const home = "/Users/dev/My Focus"
	f := &fakeRun{}
	args := []string{"env", "FOCUS_HOME=" + home, "/bin/sh", "-c", `printf '%s|%s' "$FOCUS_HOME" "$1"`, "focus", "s 1"}
	if err := mac(f, ConfigITerm2, true).OpenFocus(args); err != nil {
		t.Fatalf("OpenFocus: %v", err)
	}
	if len(f.calls) != 1 {
		t.Fatalf("calls = %+v, want one", f.calls)
	}
	_, argv := f.calls[0].script()
	if len(argv) != 1 {
		t.Fatalf("argv = %q, want one command line", argv)
	}
	out, err := exec.Command("/bin/sh", "-c", argv[0]).CombinedOutput()
	if err != nil {
		t.Fatalf("sh -c %q: %v\n%s", argv[0], err, out)
	}
	if got, want := string(out), home+"|s 1"; got != want {
		t.Errorf("the command printed %q, want %q", got, want)
	}
}

func TestOpenFocusNeedsACommand(t *testing.T) {
	f := &fakeRun{}
	if err := mac(f, ConfigITerm2, true).OpenFocus(nil); err == nil {
		t.Fatal("OpenFocus(nil) = nil, want an error")
	}
	if len(f.calls) != 0 {
		t.Errorf("calls = %+v, want none", f.calls)
	}
}

func TestITermInstalled(t *testing.T) {
	for _, tt := range []struct {
		name, home, path string
		want             bool
	}{
		{"in /Applications", "/Users/dev", "/Applications/iTerm.app", true},
		{"in ~/Applications", "/Users/dev", "/Users/dev/Applications/iTerm.app", true},
		{"elsewhere", "/Users/dev", "/opt/iTerm.app", false},
		{"no home", "", "/Applications/iTerm.app", true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			// With no home, os.UserHomeDir is used; /Applications still counts.
			m := &Mac{Home: tt.home, Exists: func(p string) bool { return p == tt.path }}
			if got := m.ITermInstalled(); got != tt.want {
				t.Errorf("ITermInstalled() = %v, want %v", got, tt.want)
			}
		})
	}
}

func TestParseITermSessionID(t *testing.T) {
	for _, tt := range []struct {
		in, want string
		ok       bool
	}{
		{"w0t1p0:" + strings.ToLower(testUUID), testUUID, true},
		{testUUID, testUUID, true},
		{"w0t1p0:", "", false},
		{"", "", false},
		{"w0t1p0:not-a-uuid", "", false},
	} {
		got, err := ParseITermSessionID(tt.in)
		if (err == nil) != tt.ok || got != tt.want {
			t.Errorf("ParseITermSessionID(%q) = %q, %v; want %q, ok %v", tt.in, got, err, tt.want, tt.ok)
		}
	}
}

func TestBundleFor(t *testing.T) {
	for in, want := range map[string]string{AppITerm2: BundleITerm2, AppTerminal: BundleTerminal, "tmux": "", "": ""} {
		if got := BundleFor(in); got != want {
			t.Errorf("BundleFor(%q) = %q, want %q", in, got, want)
		}
	}
}
