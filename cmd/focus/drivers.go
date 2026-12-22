package main

import (
	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
)

// drivers is every agent Focus can run, by name: the one set that the hook,
// the poller, the dispatcher, the steering commands, the TUI and focus doctor
// work through. cfg gives the config as last read, or nil before one has
// been, so each Check offers the models it names even when the config changes
// while the TUI runs; a nil cfg names none.
func (a *app) drivers(cfg func() *config.Config) core.Drivers {
	// Without its own path, Focus can't tell whether the hooks are its; the
	// drivers' Check says so.
	bin, _ := a.focusBin()
	models := func(agent string) func() []string {
		return func() []string {
			if cfg == nil {
				return nil
			}
			return configModels(cfg(), agent)
		}
	}
	cl, cx := a.claudeDriver(bin), a.codexDriver(bin)
	cl.ModelsFrom, cx.ModelsFrom = models(claude.Name), models(codex.Name)
	return core.Drivers{claude.Name: cl, codex.Name: cx}
}

// inOrder lists the drivers as focus doctor and focus hooks go through them:
// Claude Code, then Codex.
func inOrder(ds core.Drivers) []agent.AgentDriver {
	return []agent.AgentDriver{ds[claude.Name], ds[codex.Name]}
}

// claudeDriver is Claude Code's driver: its settings file is
// a.claudeSettings, and its commands run through a.runCmd when a test sets
// it.
func (a *app) claudeDriver(focusBin string) *claude.Driver {
	d := claude.New(focusBin, nil)
	if a.claudeSettings != "" {
		d.SettingsFile = a.claudeSettings
	}
	if a.runCmd != nil {
		d.Run = claude.Runner(a.runCmd)
	}
	return d
}

// codexDriver is Codex's driver, whose hooks file is Codex's own
// (codex.HooksFile), and whose commands run as claudeDriver's do.
func (a *app) codexDriver(focusBin string) *codex.Driver {
	d := codex.New(focusBin, nil)
	if a.runCmd != nil {
		d.Run = codex.Runner(a.runCmd)
	}
	return d
}

// configModels are the models the config names for agent: the default model
// when it is the default agent, and its projects' own.
func configModels(cfg *config.Config, agent string) []string {
	if cfg == nil {
		return nil
	}
	var ms []string
	if cfg.Defaults.Agent == agent && cfg.Defaults.Model != "" {
		ms = append(ms, cfg.Defaults.Model)
	}
	for _, p := range cfg.Projects {
		if p.Agent == agent && p.Model != "" {
			ms = append(ms, p.Model)
		}
	}
	return ms
}
