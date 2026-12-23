package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tui"
	"github.com/mayusuk/focus/internal/workspace"
)

// outsideBusy is how long a hook call from outside Focus waits for the
// database's lock before it gives up, with nothing recorded.
const outsideBusy = time.Second

// hookOutside is focus hook <agent> without a FOCUS_SESSION: a call from a
// session the developer started in a terminal of their own (plan.md K13). It
// must never get in that session's way, so whatever happens it prints nothing
// and exits 0, and an error goes to the log only. With no database, as before
// Focus first ran, it does nothing and creates nothing.
func (a *app) hookOutside(drv agent.AgentDriver) int {
	r := &run{a: a, start: a.now(), command: "hook " + drv.Name(), outcome: "outside", quiet: true}
	paths, err := config.DefaultPaths()
	if err != nil {
		return exitOK // nor is there a log to say so in
	}
	if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
		return exitOK
	}
	r.logPath = paths.Log()
	defer func() {
		// Go's own exit code for a panic is 2, which an agent reads as "block".
		if p := recover(); p != nil {
			r.log(core.Result{}, fmt.Errorf("panic: %v", p))
		}
	}()
	res, err := a.recordOutside(r, paths, drv)
	if err != nil || res.Changed || res.Ended || len(res.Problems) > 0 {
		if res.Ended {
			r.outcome += ",ended"
		}
		r.log(core.Result{Problems: res.Problems,
			Session: store.Session{ID: res.Session.AgentSessionID, State: res.Session.State, Reason: res.Session.Reason}}, err)
	}
	return exitOK
}

// recordOutside reads the payload and records it, noting its session and event
// in r.
func (a *app) recordOutside(r *run, paths config.Paths, drv agent.AgentDriver) (core.OutsideResult, error) {
	payload, err := io.ReadAll(io.LimitReader(a.stdin, maxPayload))
	if err != nil {
		return core.OutsideResult{}, fmt.Errorf("read the payload: %w", err)
	}
	e, err := drv.ParseHook("", payload)
	if err != nil {
		return core.OutsideResult{}, err
	}
	r.session, r.event = e.AgentSessionID, e.Hook
	table := a.processes
	if table == nil {
		table = process.System{}
	}
	// Looked up before the store is opened: an agent with no terminal is never
	// recorded (Phase 4 plan decision 6), and opening the database costs it far
	// more than this look-up. A look-up that failed is Record's to judge, as
	// the session may have its row already.
	proc, procErr := process.Agent(table, a.ppid())
	if procErr == nil && proc.TTY == 0 {
		return core.OutsideResult{}, nil
	}
	ctx := context.Background()
	st, err := store.OpenWaiting(ctx, paths.DB(), outsideBusy)
	if err != nil {
		return core.OutsideResult{}, fmt.Errorf("open the store: %w", err)
	}
	defer st.Close()
	o := &core.Outside{
		Store:   st,
		Drivers: core.Drivers{drv.Name(): drv},
		Agent:   func() (process.Process, error) { return proc, procErr },
		Terminal: func(p process.Process) (core.OutsideTerminal, error) {
			tty, err := table.TTYName(p.TTY)
			if err != nil {
				return core.OutsideTerminal{}, err
			}
			// The hook has the agent's environment, and so its terminal's.
			t := tui.DetectTerminal(a.getenv)
			return core.OutsideTerminal{Program: t.Program, BundleID: t.BundleID, TTY: tty, ITermSession: t.ITermSession}, nil
		},
		Places: workspace.New(paths.Worktrees()),
		Now:    a.now,
	}
	return o.Record(ctx, drv.Name(), e)
}
