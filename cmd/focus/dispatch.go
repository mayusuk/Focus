package main

import (
	"context"
	"fmt"
	"sync"

	"github.com/mayusuk/focus/internal/codehost"
	ghhost "github.com/mayusuk/focus/internal/codehost/github"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/store"
	trackergh "github.com/mayusuk/focus/internal/tracker/github"
	"github.com/mayusuk/focus/internal/workspace"
)

// lastConfig keeps the config the TUI last read without an error, so a
// dispatch renders Focus's tmux config with the same [attached] settings
// the developer sees, without reading config.toml again.
type lastConfig struct {
	mu  sync.Mutex
	cfg *config.Config
}

// load is config.Load, remembering what it read.
func (l *lastConfig) load(dir string) (*config.Config, error) {
	cfg, err := config.Load(dir)
	if err == nil {
		l.mu.Lock()
		l.cfg = cfg
		l.mu.Unlock()
	}
	return cfg, err
}

// get returns the config last read, nil before one has.
func (l *lastConfig) get() *config.Config {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.cfg
}

// tuiDispatch is the dispatch picker's Dispatch: a core.Dispatcher with the
// real gh, git and Focus's tmux server, made for each dispatch from the
// config as last read.
func (a *app) tuiDispatch(paths config.Paths, st *store.Store, drivers core.Drivers, cfg func() *config.Config) func(context.Context, core.DispatchRequest) (core.Dispatched, error) {
	return func(ctx context.Context, req core.DispatchRequest) (core.Dispatched, error) {
		d, err := a.dispatcher(paths, st, drivers, cfg())
		if err != nil {
			return core.Dispatched{}, err
		}
		return d.Dispatch(ctx, req)
	}
}

// dispatcher makes the Dispatcher for the data directory: the tracker
// through gh, worktrees under the data directory, and Focus's tmux server,
// whose config takes cfg's [attached] settings, or the defaults when cfg
// is nil.
func (a *app) dispatcher(paths config.Paths, st *store.Store, drivers core.Drivers, cfg *config.Config) (*core.Dispatcher, error) {
	bin, err := a.focusBin()
	if err != nil {
		return nil, fmt.Errorf("can't dispatch: Focus doesn't know its own path, which the agent needs for focus done: %w", err)
	}
	settings := tmux.Settings{Focus: bin, DetachWindowMS: config.DefaultDetachWindowMS, DetachKey: config.DefaultDetachKey}
	if cfg != nil {
		settings.DetachWindowMS, settings.DetachKey = cfg.Attached.DetachWindowMS, cfg.Attached.DetachKey
	}
	server, err := tmux.ForDataDir(paths.Dir, settings)
	if err != nil {
		return nil, fmt.Errorf("can't dispatch: set up Focus's tmux server: %w", err)
	}
	gh := a.ghClient()
	return &core.Dispatcher{
		Store:      st,
		Drivers:    drivers,
		Tracker:    trackergh.New(gh),
		Workspaces: workspace.New(paths.Worktrees()),
		Host:       server,
		CodeHost:   a.gitHubHost(gh),
		FocusBin:   bin,
		Now:        a.now,
	}, nil
}

// tuiSendFailedCheck is the Diff view's SendFailedCheck: a core.Dispatcher
// made for each send, as for a dispatch.
func (a *app) tuiSendFailedCheck(paths config.Paths, st *store.Store, drivers core.Drivers, cfg func() *config.Config) func(context.Context, string, string) (store.Session, error) {
	return func(ctx context.Context, id, check string) (store.Session, error) {
		d, err := a.dispatcher(paths, st, drivers, cfg())
		if err != nil {
			return store.Session{}, err
		}
		return d.SendFailedCheck(ctx, id, check)
	}
}

// ghClient is gh, or the test's runner.
func (a *app) ghClient() *ghcli.Client {
	if a.gh != nil {
		return &ghcli.Client{Runner: a.gh}
	}
	return ghcli.New()
}

// gitHubHost is the code host: the test's, or GitHub through gh.
func (a *app) gitHubHost(gh *ghcli.Client) codehost.CodeHost {
	if a.codeHost != nil {
		return a.codeHost
	}
	return ghhost.New(gh)
}
