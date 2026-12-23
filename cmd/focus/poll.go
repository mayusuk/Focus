package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"strconv"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/store"
	trackergh "github.com/mayusuk/focus/internal/tracker/github"
	"github.com/mayusuk/focus/internal/workspace"
)

// background is the TUI's background work (tui.Background): the poller, and
// the workflow starts beside it.
type background struct {
	*poller
	starts *workflowStarts
}

// newBackground has the workflows look for a start after each of poll's
// passes over the tickets and the time.
func newBackground(poll *poller, starts *workflowStarts) *background {
	poll.passed = starts.kick
	return &background{poller: poll, starts: starts}
}

// Start starts both, and returns at once.
func (b *background) Start(ctx context.Context) error {
	if err := b.poller.Start(ctx); err != nil {
		return err
	}
	b.starts.Start(ctx)
	return nil
}

// Stop ends the starts first, so that none begins while the poller stops.
func (b *background) Stop() {
	b.starts.Stop()
	b.poller.Stop()
}

// SetProjects gives both the projects of a config that loaded.
func (b *background) SetProjects(projects []config.Project) {
	b.poller.SetProjects(projects)
	b.starts.SetProjects(projects)
}

// poller is the part of the background work that polls: core.Poller, which
// polls GitHub and the clock while the TUI runs (plan.md K3). The config
// runs git for every repo, so Start reads it in the background and starts
// the poller once it has; until then, and when it doesn't load, the TUI
// runs without polling the tracker. SetProjects then keeps it on the
// projects of the config the Projects view last read.
type poller struct {
	// build reads the config and makes the poller.
	build func() (*core.Poller, error)
	// report gets what went wrong, for focus.log.
	report func(error)
	// passed is core.Poller's Passed.
	passed func()

	mu     sync.Mutex
	p      *core.Poller
	cancel context.CancelFunc
	done   chan struct{}
	// projects are what SetProjects last gave, and set whether it gave any,
	// for a poller that is still being built.
	projects []config.Project
	set      bool
}

// Start reads the config and starts the poller in the background, and
// returns at once.
func (b *poller) Start(ctx context.Context) error {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan struct{})
	b.mu.Lock()
	if b.cancel != nil {
		b.mu.Unlock()
		cancel()
		return errors.New("the poller is already running")
	}
	b.cancel, b.done = cancel, done
	b.mu.Unlock()
	go func() {
		defer close(done)
		p, err := b.build()
		if err != nil {
			b.report(err)
			return
		}
		if ctx.Err() != nil {
			return
		}
		b.mu.Lock()
		defer b.mu.Unlock()
		if b.set {
			p.SetProjects(b.projects)
		}
		p.Passed = b.passed
		if err := p.Start(ctx); err != nil {
			b.report(err)
			return
		}
		b.p = p
	}()
	return nil
}

// Stop stops the poller, and returns once it has stopped.
func (b *poller) Stop() {
	b.mu.Lock()
	cancel, done := b.cancel, b.done
	b.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	b.mu.Lock()
	p := b.p
	b.p, b.cancel, b.done = nil, nil, nil
	b.projects, b.set = nil, false
	b.mu.Unlock()
	if p != nil {
		p.Stop()
	}
}

// Refresh asks the poller to list the tickets now; before it has started,
// there is nothing to ask, and its first pass lists them anyway.
func (b *poller) Refresh() {
	b.mu.Lock()
	p := b.p
	b.mu.Unlock()
	if p != nil {
		p.Refresh()
	}
}

// SetProjects gives the poller the projects of a config that loaded, whose
// tickets it lists at once when they changed. A poller still being built
// takes them before it starts. It never waits for a pass.
func (b *poller) SetProjects(projects []config.Project) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.projects, b.set = projects, true
	if b.p != nil {
		b.p.SetProjects(projects)
	}
}

// newPoller is the TUI's poller for the data directory, with the real gh,
// tmux and git, and its failures appended to focus.log.
func (a *app) newPoller(paths config.Paths, st *store.Store, drivers core.Drivers) *poller {
	return &poller{
		build: func() (*core.Poller, error) { return a.buildPoller(paths, st, drivers), nil },
		report: func(err error) {
			a.logLine(paths, "poll", err)
		},
	}
}

// buildPoller reads the config and makes the poller: the projects' tickets
// through the tracker, the sessions' pull requests through the code host,
// and, at start-up, their panes through Focus's tmux server. A config that
// doesn't load leaves the projects out and is logged; the sessions are
// still polled.
func (a *app) buildPoller(paths config.Paths, st *store.Store, drivers core.Drivers) *core.Poller {
	cfg, err := config.Load(paths.Dir)
	var projects []config.Project
	if err != nil {
		a.logLine(paths, "poll", fmt.Errorf("read the config, so the backlogs aren't polled: %w", err))
	} else {
		projects = cfg.Projects
	}
	table := a.processes
	if table == nil {
		table = process.System{}
	}
	gh := a.ghClient()
	codeHost := a.gitHubHost(gh)
	p := &core.Poller{
		Store:    st,
		Drivers:  drivers,
		Tracker:  trackergh.New(gh),
		Host:     codeHost,
		Projects: projects,
		// Without a config that loaded, no outside session moves.
		Configured: err == nil,
		Processes:  table,
		Signals: map[config.Finish]core.FinishSignal{
			config.FinishPR:   &core.PRSignal{Host: codeHost, Store: st, Now: a.now},
			config.FinishPush: core.PushSignal{Heads: workspace.New(paths.Worktrees())},
			config.FinishDone: core.DoneSignal{Store: st},
		},
		Alerts: a.alerts(st, paths),
		Now:    a.now,
		Errors: func(err error) { a.logLine(paths, "poll", err) },
	}
	// The start-up check needs Focus's tmux server, whose config names this
	// focus binary.
	bin, err := a.focusBin()
	if err == nil {
		var server *tmux.Server
		server, err = tmux.ForDataDir(paths.Dir, a.tmuxSettings(bin, cfg))
		if err == nil {
			p.Panes = tmuxPanes{server}
			p.Capture = func(target string, lines int) (string, error) {
				return server.Capture(host.Target(target), lines)
			}
		}
	}
	if err != nil {
		a.logLine(paths, "poll", fmt.Errorf("reach Focus's tmux server, so the sessions' panes aren't checked at start-up: %w", err))
	}
	return p
}

// prPoller makes the poller the Diff view reads its pull request through
// when it opens: RefreshPR stores and recomputes as a poll pass does. It is
// never started.
func (a *app) prPoller(paths config.Paths, st *store.Store, drivers core.Drivers) *core.Poller {
	return &core.Poller{Store: st, Drivers: drivers, Host: a.gitHubHost(a.ghClient()), Alerts: a.alerts(st, paths), Now: a.now}
}

// tmuxPanes is the tmux server's Exit as the poller asks it (core.Panes).
type tmuxPanes struct{ s *tmux.Server }

func (t tmuxPanes) Exit(target string) (*core.PaneExit, error) {
	e, err := t.s.Exit(host.Target(target))
	if err != nil {
		return nil, err
	}
	return paneExit(e), nil
}

// paneExit is a host's exit as the poller reads it; nil while the pane
// runs.
func paneExit(e *host.Exit) *core.PaneExit {
	if e == nil {
		return nil
	}
	switch {
	case e.Lost:
		return &core.PaneExit{Lost: true}
	case e.Signal != 0:
		return &core.PaneExit{Signal: strconv.Itoa(e.Signal)}
	}
	status := e.Status
	return &core.PaneExit{Status: &status}
}

// logLine appends "<time> <command> error=…" to focus.log, in one write.
func (a *app) logLine(paths config.Paths, command string, err error) {
	line := fmt.Sprintf("%s %s error=%s\n", a.now().UTC().Format(time.RFC3339Nano), command, strconv.Quote(err.Error()))
	f, ferr := os.OpenFile(paths.Log(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if ferr != nil {
		return
	}
	defer f.Close()
	_, _ = f.WriteString(line)
}
