package main

import (
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/tui"
)

// readKeymap reads keymap.toml and checks it against Focus's actions. check
// is its row in focus doctor.
func readKeymap(paths config.Paths) (km *config.Keymap, check *core.KeymapCheck) {
	km = config.LoadKeymap(paths.Dir)
	check = &core.KeymapCheck{File: km.File, Found: km.Found}
	check.Changed, check.Problems = tui.CheckKeymap(km)
	return km, check
}

// tmuxSettings are what Focus's tmux config is rendered from: the focus
// binary, and how to leave an attached session, from keymap.toml, config.toml
// and the defaults, in that order. Everything that makes a tmux server for the
// data directory takes them from here. cfg is nil when no config has loaded.
func (a *app) tmuxSettings(bin string, cfg *config.Config) tmux.Settings {
	attached := config.MergeAttached(cfg, a.keymap)
	return tmux.Settings{Focus: bin, DetachWindowMS: attached.DetachWindowMS, DetachKey: attached.DetachKey}
}
