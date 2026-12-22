package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tui"
	"github.com/mayusuk/focus/internal/workspace"
)

// openTUI is focus with no arguments: the TUI (plan.md, Commands). It refuses
// inside the developer's own tmux and when Focus is already open (FR-033),
// then holds the lock file for as long as it runs. Quitting leaves every
// session running (SC-007).
//
// With a session, it is focus --open <session>: the TUI starts at that
// session, and when Focus is already open, the running one opens it.
func (a *app) openTUI(session string) int {
	if err := tui.CheckNotInTmux(a.getenv); err != nil {
		fmt.Fprintln(a.stderr, err)
		return exitError
	}
	paths, err := config.DefaultPaths()
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: find the data directory: %v\n", err)
		return exitError
	}
	if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
		fmt.Fprintf(a.stderr, "focus: %v\n", err)
		return exitError
	}
	lock, err := tui.TakeLock(paths.Lock(), os.Getpid())
	if err != nil {
		var open *tui.AlreadyOpenError
		if errors.As(err, &open) {
			if session != "" {
				return a.handOver(paths, session, open.PID)
			}
			fmt.Fprintln(a.stderr, err)
		} else {
			fmt.Fprintf(a.stderr, "focus: %v\n", err)
		}
		return exitError
	}
	defer lock.Release()
	if a.runTUI == nil {
		a.runTUI = tui.Run
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	st, err := store.Open(ctx, paths.DB())
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: %v\n", err)
		return exitError
	}
	defer st.Close()
	if session != "" {
		// The TUI takes the request at its first read of the store.
		if err := st.RequestOpen(ctx, session, a.now()); err != nil {
			fmt.Fprintf(a.stderr, "focus: %v\n", err)
			return exitError
		}
	}
	// The Projects view reads the config; a dispatch takes the one it last
	// read.
	cfgs := &lastConfig{}
	projects := tui.NewProjectsView(tui.ProjectsOptions{
		Dir:        paths.Dir,
		LoadConfig: cfgs.load,
		Doctor: func(ctx context.Context, cfg *config.Config, cfgErr error) ([]core.Check, error) {
			return core.Doctor(ctx, a.doctorConfig(paths.Config(), cfg, cfgErr))
		},
		HooksPatch: a.hooksPatch,
		Getenv:     a.getenv,
	})
	// The poller runs while the TUI does, and the Project view's refresh
	// asks it for the tickets now. The Project view dispatches through
	// core.Dispatcher, to the agents the picker checks.
	poll := a.newPoller(paths, st)
	bin, _ := a.focusBin()
	drivers := core.Drivers{claude.Name: a.pickerDriver(bin, cfgs.get)}
	// The peek panel steers sessions and reads their panes the same way,
	// and a attaches to them in this window.
	steer := a.newTUISteer(paths, st, drivers, cfgs.get)
	project := tui.NewProjectView(tui.ProjectOptions{
		Refresh:  poll.Refresh,
		Drivers:  drivers,
		Dispatch: a.tuiDispatch(paths, st, drivers, cfgs.get),
		Steer:    steer,
		Capture:  steer.Capture,
		Attach:   steer,
	})
	// The Diff view reads worktrees with git and pull requests through the
	// code host. Its fetch on open stores the pull request as a poll pass
	// does, and S sends a failed check through core.Dispatcher.
	codeHost := a.gitHubHost(a.ghClient())
	prs := &core.Poller{Store: st, Drivers: drivers, Host: codeHost, Now: a.now}
	diffView := tui.NewDiffView(tui.DiffOptions{
		Workspaces:      workspace.New(paths.Worktrees()),
		CodeHost:        codeHost,
		RefreshPR:       prs.RefreshPR,
		SendFailedCheck: a.tuiSendFailedCheck(paths, st, drivers, cfgs.get),
	})
	err = a.runTUI(ctx, tui.RunOptions{
		Options: tui.Options{Store: st, Views: tui.Views(projects, project, diffView),
			KeyAction: actionLog(a.getenv(ActionLogEnv))},
		Background: poll,
		PID:        os.Getpid(),
		Terminal:   tui.DetectTerminal(a.getenv, os.Stdin, os.Stdout),
	})
	if err != nil {
		fmt.Fprintf(a.stderr, "focus: %v\n", err)
		return exitError
	}
	return exitOK
}

// pickerDriver is the TUI's Claude Code driver. It is made before the
// config is read, so its Check offers the models of the config as last
// read (cfg), as focus doctor's does from the config it reads.
func (a *app) pickerDriver(bin string, cfg func() *config.Config) *claude.Driver {
	d := a.claudeDriver(bin, nil)
	d.ModelsFrom = func() []string { return claudeModels(cfg()) }
	return d
}

// ActionLogEnv names a file the TUI appends the name of each action a key
// runs to, one per line. The end-to-end suite sets it to check that every
// action is reached by its key (SC-004); unset, nothing is written.
const ActionLogEnv = "FOCUS_ACTION_LOG"

// actionLog returns what appends an action's name to the file at path, or
// nil when path is empty. A write that fails is dropped: the log is the
// suite's, and must never get in the developer's way.
func actionLog(path string) func(name string) {
	if path == "" {
		return nil
	}
	return func(name string) {
		f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		_, _ = f.WriteString(name + "\n")
	}
}
