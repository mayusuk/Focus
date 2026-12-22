package core

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"regexp"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/terminal"
)

// The fixes of the rows for notifications and their clicks.
const (
	FixTerminalNotifier    = "Install with `brew install terminal-notifier`"
	FixTerminalNotifierRun = "brew reinstall terminal-notifier"
	FixMainTerminal        = "Install iTerm2, or set terminal = \"terminal\" under [defaults] in %s"
	FixNoGUISession        = "Run focus doctor in a terminal on this Mac's own screen"
)

// versionRE finds the version in "terminal-notifier 2.0.0.".
var versionRE = regexp.MustCompile(`\d+(?:\.\d+)+`)

// terminalNotifier checks terminal-notifier. Focus works without it, and
// notifies through AppleScript, so nothing about it is ever missing.
func (d *doctor) terminalNotifier(ctx context.Context) error {
	const name = notify.TerminalNotifier
	out, err := d.run(ctx, name, "-version")
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		d.add(name, CheckWarning, "terminal-notifier is not installed. Notifications will have no click action and won't group.", FixTerminalNotifier)
	case err != nil:
		// One that is there but broken isn't replaced by AppleScript.
		d.add(name, CheckWarning, "`terminal-notifier -version` failed, so notifications may not show: "+commandError(err), FixTerminalNotifierRun)
	default:
		detail := "installed"
		if v := versionRE.Find(out); v != nil {
			detail += ", version " + string(v)
		}
		d.add(name, CheckOK, detail, "")
	}
	return nil
}

// mainTerminal checks which terminal a notification's click opens Focus in
// (FR-039), and whether macOS lets Focus control it.
func (d *doctor) mainTerminal(ctx context.Context) error {
	configured := config.DefaultTerminal
	if c := d.cfg.Config; c != nil && c.Defaults.Terminal != "" {
		configured = c.Defaults.Terminal
	}
	newTerminal := d.cfg.Terminal
	if newTerminal == nil {
		newTerminal = terminal.New
	}
	term := newTerminal(configured)
	app := term.OpenAppName()

	const name = "Main terminal"
	if configured == config.TerminalITerm2 && term.OpenApp() != terminal.AppITerm2 {
		// Plan decision 4.
		d.add(name, CheckWarning, "iTerm2 isn't installed: Focus will open in "+app, fmt.Sprintf(FixMainTerminal, d.configFile()))
	} else {
		d.add(name, CheckOK, "a click on a notification opens Focus in "+app, "")
	}
	return d.automation(ctx, term, app)
}

// automation checks the Automation permission by asking the terminal one
// harmless question (spikes/FINDINGS.md, change 4). A click still opens the
// session without the permission (plan decision 3), so a refusal is a warning.
func (d *doctor) automation(ctx context.Context, term *terminal.Mac, app string) error {
	const name = "Automation"
	actx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
	defer cancel()
	err := term.CheckAutomation(actx, func(app string) {
		if d.cfg.Notice != nil {
			d.cfg.Notice("Checking whether Focus may control " + app + ": macOS may ask you to allow it")
		}
	})
	var denied *terminal.AutomationError
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case err == nil:
		d.add(name, CheckOK, "the app that ran Focus may control "+app+"; macOS may ask once more, for terminal-notifier, when you first click a notification", "")
	case errors.As(err, &denied):
		d.add(name, CheckWarning, "macOS doesn't let Focus control "+app+" (-1743), so Focus can't bring its window to the front", denied.Fix())
	case errors.Is(err, terminal.ErrNoGUISession):
		d.add(name, CheckSkipped, "not checked: there is no GUI session here, as over SSH or in CI, so nobody could answer macOS's question", FixNoGUISession)
	case errors.Is(err, terminal.ErrNotRunning):
		d.add(name, CheckSkipped, "not checked: "+app+" isn't running, and asking it would open it", "Open "+app+", then run focus doctor again")
	case actx.Err() != nil:
		d.add(name, CheckWarning, fmt.Sprintf("%s didn't answer within %s; macOS may still be asking whether to allow it", app, d.cfg.Timeout),
			"Answer macOS's question, then run focus doctor again")
	default:
		d.add(name, CheckWarning, "Focus couldn't tell whether it may control "+app+": "+err.Error(), "Run focus doctor again")
	}
	return nil
}
