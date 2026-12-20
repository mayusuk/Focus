package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"text/tabwriter"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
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

// claudeDriver is Claude Code's driver for focus doctor and focus hooks:
// its settings file is a.claudeSettings, and its commands run through
// a.runCmd when a test sets it.
func (a *app) claudeDriver(focusBin string, models []string) *claude.Driver {
	d := claude.New(focusBin, models)
	if a.claudeSettings != "" {
		d.SettingsFile = a.claudeSettings
	}
	if a.runCmd != nil {
		d.Run = claude.Runner(a.runCmd)
	}
	return d
}

// doctor is focus doctor: it prints core.Doctor's checks as a table, each
// with its fix, and exits 1 if any is missing (plan.md, Commands; US12.1).
func (a *app) doctor() int {
	var in core.DoctorConfig
	paths, err := config.DefaultPaths()
	if err != nil {
		in = a.doctorConfig("", nil, err)
	} else {
		cfg, cfgErr := config.Load(paths.Dir)
		in = a.doctorConfig(paths.Config(), cfg, cfgErr)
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

// doctorConfig is what focus doctor and the TUI's checks look at: the
// config file as it loaded, or why it didn't, and the agent drivers.
func (a *app) doctorConfig(file string, cfg *config.Config, cfgErr error) core.DoctorConfig {
	// Without its own path, Focus can't tell whether the hooks are its;
	// the hooks row says so.
	bin, _ := a.focusBin()
	return core.DoctorConfig{
		ConfigFile: file, Config: cfg, ConfigErr: cfgErr,
		Agents: []agent.AgentDriver{a.claudeDriver(bin, claudeModels(cfg))},
		Run:    a.runCmd, GH: a.gh,
	}
}

// claudeModels are the models the config names for Claude Code.
func claudeModels(cfg *config.Config) []string {
	if cfg == nil {
		return nil
	}
	var ms []string
	if cfg.Defaults.Agent == claude.Name && cfg.Defaults.Model != "" {
		ms = append(ms, cfg.Defaults.Model)
	}
	for _, p := range cfg.Projects {
		if p.Agent == claude.Name && p.Model != "" {
			ms = append(ms, p.Model)
		}
	}
	return ms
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
