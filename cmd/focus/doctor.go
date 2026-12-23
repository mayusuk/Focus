package main

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/store"
)

// executable is this focus binary's absolute path, as it was run. Symbolic
// links are kept, so Homebrew's /opt/homebrew/bin/focus stays the same path
// across upgrades.
func executable() (string, error) {
	p, err := os.Executable()
	if err != nil {
		return "", err
	}
	return filepath.Abs(p)
}

// doctor is focus doctor: it prints core.Doctor's checks as a table, each
// with its fix, and exits 1 if any is missing (plan.md, Commands; US12.1).
// With testNotification, focus doctor --notify, it then posts a test
// notification, and exits 1 also when that can't be posted.
func (a *app) doctor(testNotification bool) int {
	var in core.DoctorConfig
	paths, err := config.DefaultPaths()
	if err != nil {
		in = a.doctorConfig("", nil, err, nil)
	} else {
		cfg, cfgErr := config.Load(paths.Dir)
		in = a.doctorConfig(paths.Config(), cfg, cfgErr, hooksSeenIn(paths))
		_, in.Keymap = readKeymap(paths)
	}

	// Before the table and apart from it, since macOS may ask at once.
	in.Notice = func(text string) { fmt.Fprintln(a.stderr, text) }
	checks, err := core.Doctor(context.Background(), in)
	if err != nil {
		fmt.Fprintln(a.stderr, "focus:", err)
		return exitError
	}
	printChecks(a, checks)
	code := exitOK
	if core.AnyMissing(checks) {
		code = exitError
	}
	if testNotification {
		fmt.Fprintln(a.stdout)
		if err := a.testNotification(paths); err != nil {
			fmt.Fprintf(a.stderr, "focus: couldn't post a test notification: %v\n", err)
			return exitError
		}
	}
	return code
}

// testTitle is the test notification's title, which the developer looks for.
const testTitle = "Focus test"

// testNotification posts one notification as Focus posts its own, in the same
// group, and asks whether it appeared, since macOS has no way to tell
// (spikes/FINDINGS.md, change 7). Its click runs focus open with no session,
// which only raises a running Focus. An answer of no isn't an error: Do Not
// Disturb may well be on.
func (a *app) testNotification(paths config.Paths) error {
	if paths.Dir == "" {
		return errors.New("Focus has no data directory")
	}
	bin, err := a.focusBin()
	if err != nil {
		return fmt.Errorf("find this focus binary: %w", err)
	}
	click, err := notify.ClickCommand(paths.Dir, bin, "")
	if err != nil {
		return err
	}
	n := a.notifier
	if n == nil {
		n = notify.System{}
	}
	// macOS lists AppleScript's notifications under Script Editor.
	sender, body := "terminal-notifier", "Click to bring Focus's window to the front, if Focus is running."
	if t, ok := n.(interface{ Available() (notify.Tool, error) }); ok {
		tool, err := t.Available()
		if err != nil {
			return err
		}
		if tool.Fallback() {
			sender, body = "Script Editor", "Without terminal-notifier, clicking this doesn't open Focus."
		}
	}
	if err := n.Notify(paths.NotifyGroup(), testTitle, body, click); err != nil {
		return err
	}
	fmt.Fprintf(a.stdout, "Posted a test notification titled %q.\n", testTitle)
	if a.confirm(bufio.NewReader(a.stdin), "Did it appear?") {
		fmt.Fprintln(a.stdout, "Notifications work.")
		return nil
	}
	fmt.Fprintf(a.stdout, "Allow notifications for %s in System Settings, Notifications.\n", sender)
	fmt.Fprintln(a.stdout, "Do Not Disturb and other Focus modes hold notifications back too: turn them off, then run focus doctor --notify again.")
	return nil
}

// hooksSeenIn answers core.DoctorConfig.HooksSeen from the data directory's
// database. With none yet, no session has run, so it has seen nothing, and it
// never creates one.
func hooksSeenIn(paths config.Paths) func(context.Context, string) (bool, error) {
	return func(ctx context.Context, agent string) (bool, error) {
		if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
			return false, nil
		}
		st, err := store.Open(ctx, paths.DB())
		if err != nil {
			return false, err
		}
		defer st.Close()
		return core.HooksSeen(ctx, st, agent)
	}
}

// doctorConfig is what focus doctor and the TUI's checks look at: the
// config file as it loaded, or why it didn't, the agent drivers, and whether
// an agent's hooks have been seen to run.
func (a *app) doctorConfig(file string, cfg *config.Config, cfgErr error, hooksSeen func(context.Context, string) (bool, error)) core.DoctorConfig {
	return core.DoctorConfig{
		ConfigFile: file, Config: cfg, ConfigErr: cfgErr,
		Agents:    inOrder(a.drivers(func() *config.Config { return cfg })),
		HooksSeen: hooksSeen,
		Terminal:  a.mainTerminal,
		Run:       a.runCmd, GH: a.gh,
	}
}

// printChecks writes the checks as a table, a check's fix on the line under
// it, then a line that sums them up.
func printChecks(a *app, checks []core.Check) {
	w := tabwriter.NewWriter(a.stdout, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "STATUS\tCHECK\tDETAIL")
	missing, warnings := 0, 0
	for _, c := range checks {
		fmt.Fprintf(w, "%s\t%s\t%s\n", c.Status, c.Name, c.Detail)
		if c.Fix != "" {
			fmt.Fprintf(w, "\t\tfix: %s\n", c.Fix)
		}
		switch c.Status {
		case core.CheckMissing:
			missing++
		case core.CheckWarning:
			warnings++
		}
	}
	w.Flush()
	fmt.Fprintln(a.stdout)
	if missing > 0 {
		fmt.Fprintf(a.stdout, "%s missing and %s. Fix what is missing, then run focus doctor again.\n",
			plural(missing, "check"), plural(warnings, "warning"))
	} else {
		fmt.Fprintln(a.stdout, core.SumUp(checks)+".")
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
