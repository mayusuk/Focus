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
			return core.Dispatched{}, fmt.Errorf("can't dispatch: %w", err)
		}
		return d.Dispatch(ctx, req)
	}
}

// dispatcher makes the Dispatcher for the data directory: the tracker
// through gh, worktrees under the data directory, and Focus's tmux server,
// whose config takes cfg's [attached] settings, or the defaults when cfg
// is nil. Its errors say what is missing and leave out what the caller
// was doing: the TUI's dispatch, steering, pane reads and check sends all
// make one.
func (a *app) dispatcher(paths config.Paths, st *store.Store, drivers core.Drivers, cfg *config.Config) (*core.Dispatcher, error) {
	bin, err := a.focusBin()
	if err != nil {
		return nil, fmt.Errorf("Focus doesn't know its own path, which its tmux server and the agent's focus done need: %w", err)
	}
	settings := tmux.Settings{Focus: bin, DetachWindowMS: config.DefaultDetachWindowMS, DetachKey: config.DefaultDetachKey}
	if cfg != nil {
		settings.DetachWindowMS, settings.DetachKey = cfg.Attached.DetachWindowMS, cfg.Attached.DetachKey
	}
	server := a.host
	if server == nil {
		if server, err = tmux.ForDataDir(paths.Dir, settings); err != nil {
			return nil, fmt.Errorf("set up Focus's tmux server: %w", err)
		}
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
		Alerts:     a.alerts(st, paths),
		Now:        a.now,
	}, nil
}

// tuiSteer is the peek panel's Steer and pane reader. Each command runs on
// a core.Dispatcher made as a dispatch's is, from the config as last read;
// the panel reads panes through the first one made, whose tmux server is
// the same.
type tuiSteer struct {
	dispatcher func() (*core.Dispatcher, error)

	mu     sync.Mutex
	reader *core.Dispatcher
}

// newTUISteer is the panel's steering for the data directory.
func (a *app) newTUISteer(paths config.Paths, st *store.Store, drivers core.Drivers, cfg func() *config.Config) *tuiSteer {
	return &tuiSteer{dispatcher: func() (*core.Dispatcher, error) {
		return a.dispatcher(paths, st, drivers, cfg())
	}}
}

// make makes a Dispatcher, and keeps the first for reading panes.
func (s *tuiSteer) make() (*core.Dispatcher, error) {
	d, err := s.dispatcher()
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if s.reader == nil {
		s.reader = d
	}
	s.mu.Unlock()
	return d, nil
}

// run makes a Dispatcher and runs one command on it.
func (s *tuiSteer) run(cmd func(d *core.Dispatcher) (store.Session, error)) (store.Session, error) {
	d, err := s.make()
	if err != nil {
		return store.Session{}, err
	}
	return cmd(d)
}

func (s *tuiSteer) Reply(ctx context.Context, id, text string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Reply(ctx, id, text) })
}

func (s *tuiSteer) FollowUp(ctx context.Context, id, text string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.FollowUp(ctx, id, text) })
}

func (s *tuiSteer) Approve(ctx context.Context, requestID string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Approve(ctx, requestID) })
}

func (s *tuiSteer) Deny(ctx context.Context, requestID, note string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Deny(ctx, requestID, note) })
}

func (s *tuiSteer) Stop(ctx context.Context, id string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Stop(ctx, id) })
}

// Resume starts a Stopped or Failed session's agent again.
func (s *tuiSteer) Resume(ctx context.Context, id string, opts core.ResumeOptions) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Resume(ctx, id, opts) })
}

func (s *tuiSteer) MarkDone(ctx context.Context, id string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.MarkDone(ctx, id) })
}

// AgentRuns reports whether a session's agent still runs.
func (s *tuiSteer) AgentRuns(ctx context.Context, id string) (bool, error) {
	d, err := s.make()
	if err != nil {
		return false, err
	}
	return d.AgentRuns(ctx, id)
}

// Archive puts a session out of the lists, stopping its agent first.
func (s *tuiSteer) Archive(ctx context.Context, id string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Archive(ctx, id) })
}

// Unarchive brings an archived session back.
func (s *tuiSteer) Unarchive(ctx context.Context, id string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.Unarchive(ctx, id) })
}

// CheckRemoval says what Remove or CleanUp would stop and lose, for the
// question before either.
func (s *tuiSteer) CheckRemoval(ctx context.Context, id string) (core.Removal, error) {
	d, err := s.make()
	if err != nil {
		return core.Removal{}, err
	}
	return d.CheckRemoval(ctx, id)
}

// Remove deletes a session with its worktree and branch.
func (s *tuiSteer) Remove(ctx context.Context, id string, opts core.RemoveOptions) (core.Removed, error) {
	d, err := s.make()
	if err != nil {
		return core.Removed{}, err
	}
	return d.Remove(ctx, id, opts)
}

// CleanUp deletes a Done session's worktree and branch, and keeps the session.
func (s *tuiSteer) CleanUp(ctx context.Context, id string, opts core.RemoveOptions) (core.Removed, error) {
	d, err := s.make()
	if err != nil {
		return core.Removed{}, err
	}
	return d.CleanUp(ctx, id, opts)
}

func (s *tuiSteer) CheckAttach(ctx context.Context, id string) (store.Session, error) {
	return s.run(func(d *core.Dispatcher) (store.Session, error) { return d.CheckAttach(ctx, id) })
}

// Attach releases the session's held requests, then attaches the terminal
// to it, in the same window, until the developer detaches.
func (s *tuiSteer) Attach(ctx context.Context, id string) error {
	_, err := s.run(func(d *core.Dispatcher) (store.Session, error) { return store.Session{}, d.Attach(ctx, id) })
	return err
}

// Capture reads the last lines of a session's pane, for the peek panel. It
// refuses a session Focus can't reach, as steering does (core.Dispatcher's
// Capture).
func (s *tuiSteer) Capture(session store.Session, lines int) (string, error) {
	s.mu.Lock()
	d := s.reader
	s.mu.Unlock()
	if d == nil {
		var err error
		if d, err = s.make(); err != nil {
			return "", err
		}
	}
	return d.Capture(session, lines)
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
