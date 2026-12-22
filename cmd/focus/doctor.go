package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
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
func (a *app) doctor() int {
	var in core.DoctorConfig
	paths, err := config.DefaultPaths()
	if err != nil {
		in = a.doctorConfig("", nil, err, nil)
	} else {
		cfg, cfgErr := config.Load(paths.Dir)
		in = a.doctorConfig(paths.Config(), cfg, cfgErr, hooksSeenIn(paths))
	}

	checks, err := core.Doctor(context.Background(), in)
	if err != nil {
		fmt.Fprintln(a.stderr, "focus:", err)
		return exitError
	}
	printChecks(a, checks)
	if core.AnyMissing(checks) {
		return exitError
	}
	return exitOK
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
	switch {
	case missing > 0:
		fmt.Fprintf(a.stdout, "%s missing and %s. Fix what is missing, then run focus doctor again.\n",
			plural(missing, "check"), plural(warnings, "warning"))
	case warnings > 0:
		fmt.Fprintf(a.stdout, "Nothing is missing; %s to look at.\n", plural(warnings, "warning"))
	default:
		fmt.Fprintln(a.stdout, "Everything Focus needs is in place.")
	}
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
