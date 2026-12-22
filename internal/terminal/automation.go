package terminal

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

// ErrNoGUISession is returned by CheckAutomation where macOS can't show its
// Automation prompt, or nobody would see it: over SSH, or in CI.
var ErrNoGUISession = errors.New("terminal: there is no GUI session")

// ErrNotRunning is returned by CheckAutomation when the terminal isn't
// running: asking it anything would launch it.
var ErrNotRunning = errors.New("terminal: the terminal is not running")

// guiManager is what launchctl managername prints in a login session with a
// screen. Over SSH it prints Background, and for a daemon System.
const guiManager = "Aqua"

// CheckAutomation asks the terminal of OpenApp one harmless question, how
// many windows it has, to learn whether macOS lets the app that ran Focus
// control it. The first time, macOS may ask the developer, so asking, when not
// nil, is called with the terminal's name just before.
//
// It never launches the terminal (ErrNotRunning), and asks nothing without a
// GUI session (ErrNoGUISession). A refusal is ErrAutomationDenied.
func (m *Mac) CheckAutomation(ctx context.Context, asking func(terminal string)) error {
	if err := m.guiSession(ctx); err != nil {
		return err
	}
	script, bundle := countTerminalScript, BundleFor(m.OpenApp())
	if bundle == BundleITerm2 {
		script = countITermScript
	}
	if asking != nil {
		asking(appName(bundle))
	}
	ctx, cancel := context.WithTimeout(ctx, m.timeout())
	defer cancel()
	out, err := m.run(ctx, "osascript", osascriptArgs(script)...)
	if err != nil {
		return scriptError(ctx, "ask "+appName(bundle)+" for its windows", bundle, err)
	}
	if strings.TrimSpace(out) == replyNotRunning {
		return fmt.Errorf("%w: %s", ErrNotRunning, appName(bundle))
	}
	return nil
}

// guiSession is nil in a login session with a screen, and ErrNoGUISession
// anywhere else, also when launchctl can't tell.
func (m *Mac) guiSession(ctx context.Context) error {
	ctx, cancel := context.WithTimeout(ctx, m.frontTimeout())
	defer cancel()
	out, err := m.run(ctx, "launchctl", "managername")
	if err != nil {
		return fmt.Errorf("%w: launchctl managername: %w", ErrNoGUISession, err)
	}
	if name := strings.TrimSpace(out); name != guiManager {
		return fmt.Errorf("%w: launchctl managername says %q", ErrNoGUISession, name)
	}
	return nil
}
