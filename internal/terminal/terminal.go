// Package terminal controls the terminal Focus runs in, on macOS: it raises
// the window and tab of the running TUI, opens Focus in a new window, and
// asks macOS which app and tab are in front (plan.md, Interfaces, Terminal;
// Risks R3 and R4; spikes/FINDINGS.md, changes 2, 4 and 7).
//
// iTerm2 and Terminal.app are driven with AppleScript through osascript, and
// the front app is read with lsappinfo. Every command goes through a RunFunc,
// so tests stub them. Values, such as a tty or the command Focus is opened
// with, never go into a script's text: every script takes them through
// `on run argv`.
package terminal

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// The terminal apps Focus knows, as their TERM_PROGRAM names them.
const (
	AppITerm2   = "iTerm.app"
	AppTerminal = "Apple_Terminal"
)

// Their bundle IDs, as lsappinfo names them.
const (
	BundleITerm2      = "com.googlecode.iterm2"
	BundleTerminal    = "com.apple.Terminal"
	BundleLoginWindow = "com.apple.loginwindow" // in front while the screen is locked
)

// The values of config.toml's [defaults] terminal (config.Defaults.Terminal).
const (
	ConfigITerm2   = "iterm2"
	ConfigTerminal = "terminal"
)

// Terminal is plan.md's Terminal interface: raise Focus's window, or open
// Focus in a new one.
type Terminal interface {
	Raise(w WindowRef) error
	OpenFocus(args []string) error
}

// WindowRef is the window and tab the TUI runs in, as the ui row records it.
type WindowRef struct {
	App      string // TERM_PROGRAM: AppITerm2 or AppTerminal
	BundleID string // BundleITerm2 or BundleTerminal; BundleFor(App) when empty
	TTY      string // the tab's tty, such as /dev/ttys003
	// ITermSession is iTerm2's session UUID, the part of ITERM_SESSION_ID
	// after the colon. Empty for Terminal.app.
	ITermSession string
}

// bundle is the ref's bundle ID, from App when BundleID is empty.
func (w WindowRef) bundle() string {
	if w.BundleID != "" {
		return w.BundleID
	}
	return BundleFor(w.App)
}

// BundleFor is the bundle ID of the terminal TERM_PROGRAM names, or "" for a
// terminal Focus can't control.
func BundleFor(termProgram string) string {
	switch termProgram {
	case AppITerm2:
		return BundleITerm2
	case AppTerminal:
		return BundleTerminal
	}
	return ""
}

var uuidRE = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

// ParseITermSessionID returns the session UUID from iTerm2's
// ITERM_SESSION_ID, such as "w0t1p0:6A1D2B9C-...". The "w0t1p0" part is the
// window, tab and pane at launch and goes stale when tabs move; the UUID is
// what AppleScript's `id of session` returns. Never read it inside tmux,
// whose panes keep the value of the client that started the server.
func ParseITermSessionID(v string) (string, error) {
	id := v
	if i := strings.LastIndexByte(v, ':'); i >= 0 {
		id = v[i+1:]
	}
	if !uuidRE.MatchString(id) {
		return "", fmt.Errorf("terminal: ITERM_SESSION_ID %q has no session UUID", v)
	}
	return strings.ToUpper(id), nil
}

// ErrNotFound is returned by Raise when the window isn't open any more, or
// the terminal isn't running.
var ErrNotFound = errors.New("terminal: Focus's window is not open")

// ErrUnsupported is returned for a window in a terminal Focus can't control.
var ErrUnsupported = errors.New("terminal: Focus can control only iTerm2 and Terminal.app")

// iTermPaths are where iTerm2 is installed.
var iTermPaths = []string{"/Applications/iTerm.app", "~/Applications/iTerm.app"}

// Defaults for Mac's timeouts. The first script sent to a terminal may wait
// for the developer to answer macOS's Automation prompt.
const (
	DefaultTimeout      = 60 * time.Second
	DefaultFrontTimeout = 3 * time.Second
)

// Mac controls iTerm2 and Terminal.app. The zero value is not ready: use New.
type Mac struct {
	// Configured is config.Defaults.Terminal: ConfigITerm2 or ConfigTerminal.
	Configured string
	// Run runs a command. ExecRun when nil.
	Run RunFunc
	// Home is the home folder, for ~/Applications. os.UserHomeDir when empty.
	Home string
	// Exists reports whether a path exists. A stat when nil.
	Exists func(path string) bool
	// Timeout bounds Raise and OpenFocus; FrontTimeout each command of Front.
	Timeout      time.Duration
	FrontTimeout time.Duration
}

var _ Terminal = (*Mac)(nil)

// New returns a Mac that opens Focus in the configured terminal.
func New(configured string) *Mac {
	return &Mac{Configured: configured}
}

func (m *Mac) run(ctx context.Context, name string, args ...string) (string, error) {
	if m.Run != nil {
		return m.Run(ctx, name, args...)
	}
	return ExecRun(ctx, name, args...)
}

func (m *Mac) timeout() time.Duration {
	if m.Timeout > 0 {
		return m.Timeout
	}
	return DefaultTimeout
}

func (m *Mac) frontTimeout() time.Duration {
	if m.FrontTimeout > 0 {
		return m.FrontTimeout
	}
	return DefaultFrontTimeout
}

// ITermInstalled reports whether iTerm2 is in /Applications or
// ~/Applications. A script that names iTerm2 doesn't compile without it.
func (m *Mac) ITermInstalled() bool {
	exists := m.Exists
	if exists == nil {
		exists = func(p string) bool { _, err := os.Stat(p); return err == nil }
	}
	home := m.Home
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	for _, p := range iTermPaths {
		if rest, ok := strings.CutPrefix(p, "~/"); ok {
			if home == "" {
				continue
			}
			p = filepath.Join(home, rest)
		}
		if exists(p) {
			return true
		}
	}
	return false
}

// OpenApp is the terminal OpenFocus uses: the configured one, except that
// iTerm2 falls back to Terminal.app when it isn't installed (plan decision 4).
func (m *Mac) OpenApp() string {
	if m.Configured == ConfigTerminal || !m.ITermInstalled() {
		return AppTerminal
	}
	return AppITerm2
}

// OpenAppName is OpenApp's name as the developer knows it: "iTerm2" or
// "Terminal.app".
func (m *Mac) OpenAppName() string { return appName(BundleFor(m.OpenApp())) }

// Raise brings w's window and tab to the front: iTerm2 by session UUID,
// Terminal.app by tty. A window that isn't open any more, or a terminal
// that isn't running, is ErrNotFound; macOS refusing Automation is an
// *AutomationError, which is ErrAutomationDenied.
func (m *Mac) Raise(w WindowRef) error {
	var args []string
	switch w.bundle() {
	case BundleITerm2:
		if !uuidRE.MatchString(w.ITermSession) {
			return fmt.Errorf("terminal: raise iTerm2: the window has no session UUID (%q)", w.ITermSession)
		}
		if !m.ITermInstalled() {
			return fmt.Errorf("%w: iTerm2 is not installed", ErrNotFound)
		}
		args = osascriptArgs(raiseITermScript, w.ITermSession)
	case BundleTerminal:
		if !strings.HasPrefix(w.TTY, "/dev/") {
			return fmt.Errorf("terminal: raise Terminal.app: the window has no tty (%q)", w.TTY)
		}
		args = osascriptArgs(raiseTerminalScript, w.TTY)
	default:
		return fmt.Errorf("%w, not %q", ErrUnsupported, w.App)
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout())
	defer cancel()
	out, err := m.run(ctx, "osascript", args...)
	if err != nil {
		return scriptError(ctx, "raise "+appName(w.bundle()), w.bundle(), err)
	}
	switch reply := strings.TrimSpace(out); reply {
	case replyRaised:
		return nil
	case replyNotRunning:
		return fmt.Errorf("%w: %s is not running", ErrNotFound, appName(w.bundle()))
	case replyMissing:
		return fmt.Errorf("%w: %s has no such tab", ErrNotFound, appName(w.bundle()))
	default:
		return fmt.Errorf("terminal: raise %s: unexpected reply %q", appName(w.bundle()), reply)
	}
}

// OpenFocus opens a new window in OpenApp that runs args, the command line
// that starts Focus, shell-quoted into one line. In iTerm2 the window that
// iTerm2 opens at launch is reused when it wasn't running.
//
// args[0] is the program. Pass environment variables through env, as in
// {"env", "FOCUS_HOME=...", "<focus>", "--open", "<session>"}: each argument
// is quoted as a whole word, so a leading FOCUS_HOME=... whose value needs
// quotes would be read as the name of the command.
func (m *Mac) OpenFocus(args []string) error {
	if len(args) == 0 {
		return errors.New("terminal: open Focus: no command")
	}
	line := ShellJoin(args...)
	app := m.OpenApp()
	script := openTerminalScript
	if app == AppITerm2 {
		script = openITermScript
	}
	ctx, cancel := context.WithTimeout(context.Background(), m.timeout())
	defer cancel()
	if _, err := m.run(ctx, "osascript", osascriptArgs(script, line)...); err != nil {
		return scriptError(ctx, "open Focus in "+appName(BundleFor(app)), BundleFor(app), err)
	}
	return nil
}

// appName is the name a developer knows the terminal by.
func appName(bundle string) string {
	switch bundle {
	case BundleITerm2:
		return "iTerm2"
	case BundleTerminal:
		return "Terminal.app"
	}
	return bundle
}
