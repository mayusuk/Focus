package main

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
)

// workflowStarts runs core.Scheduler while the TUI does (plan.md K16): a pass
// each time it is kicked, in a goroutine of its own, since a pass may wait for
// GitHub to tell the developer's login. It works from the projects of the
// config the Projects view last read, so before one has loaded nothing starts,
// and one with a problem leaves the last good one's.
type workflowStarts struct {
	// build makes the scheduler, a new one for each Start.
	build func() *core.Scheduler
	// report gets, for focus.log, what kept a pass from deciding, and what
	// went wrong in a start: its message in the TUI soon goes.
	report func(error)
	// kicked holds the pass asked for and not yet begun.
	kicked chan struct{}

	mu       sync.Mutex
	s        *core.Scheduler
	cancel   context.CancelFunc
	done     chan struct{}
	projects []config.Project
	// told are the starts the TUI hasn't taken yet.
	told []core.WorkflowStart
}

// newWorkflowStarts is the TUI's, which starts a ticket as the picker does,
// through dispatch, and reads the login through gh.
func (a *app) newWorkflowStarts(paths config.Paths, st *store.Store, dispatch func(context.Context, core.DispatchRequest) (core.Dispatched, error)) *workflowStarts {
	return &workflowStarts{
		build: func() *core.Scheduler {
			return &core.Scheduler{Store: st, Dispatch: dispatch, Login: a.ghClient(), Now: a.now}
		},
		report: func(err error) { a.logLine(paths, "workflow", err) },
		kicked: make(chan struct{}, 1),
	}
}

// Start begins to pass when kicked, until Stop or ctx ends, and returns at
// once. Once started, it does nothing until it is stopped.
func (w *workflowStarts) Start(ctx context.Context) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.cancel != nil {
		return
	}
	ctx, cancel := context.WithCancel(ctx)
	s, done := w.build(), make(chan struct{})
	s.Started = w.tell
	w.s, w.cancel, w.done = s, cancel, done
	go func() {
		defer close(done)
		for {
			select {
			case <-ctx.Done():
				return
			case <-w.kicked:
			}
			if err := s.Pass(ctx, w.current); err != nil && ctx.Err() == nil {
				w.report(err)
			}
		}
	}()
}

// Stop ends the passes, and gives a start under way the few seconds that
// core.Scheduler's Stop does. No start begins after it.
func (w *workflowStarts) Stop() {
	w.mu.Lock()
	s, cancel, done := w.s, w.cancel, w.done
	w.mu.Unlock()
	if cancel == nil {
		return
	}
	cancel()
	<-done
	s.Stop()
	w.mu.Lock()
	w.s, w.cancel, w.done = nil, nil, nil
	w.mu.Unlock()
}

// kick asks for a pass, now or after the one running. It never waits.
func (w *workflowStarts) kick() {
	select {
	case w.kicked <- struct{}{}:
	default:
	}
}

// SetProjects gives the projects of a config that loaded, and looks at once
// for what they may start.
func (w *workflowStarts) SetProjects(projects []config.Project) {
	w.mu.Lock()
	w.projects = projects
	w.mu.Unlock()
	w.kick()
}

func (w *workflowStarts) current() []config.Project {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.projects
}

func (w *workflowStarts) tell(st core.WorkflowStart) {
	// One the developer dispatched first didn't fail.
	if st.Err != nil && !errors.Is(st.Err, core.ErrHasSession) && !errors.Is(st.Err, core.ErrTaken) {
		w.report(fmt.Errorf("%s couldn't start %s in %s: %w", st.Workflow, st.Ticket, st.Project, st.Err))
	}
	for _, warning := range st.Dispatched.Warnings {
		w.report(fmt.Errorf("%s, starting %s in %s: %s", st.Workflow, st.Ticket, st.Project, warning))
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.told = append(w.told, st)
}

// Take returns the starts that ended since it was last called. They wait here
// while the TUI can't take them, as when an editor has the terminal.
func (w *workflowStarts) Take() []core.WorkflowStart {
	w.mu.Lock()
	defer w.mu.Unlock()
	out := w.told
	w.told = nil
	return out
}

// State is what the scheduler knows now, for the Project view's header.
func (w *workflowStarts) State() core.SchedulerState {
	w.mu.Lock()
	s := w.s
	w.mu.Unlock()
	if s == nil {
		return core.SchedulerState{}
	}
	return s.State()
}
