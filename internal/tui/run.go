package tui

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/store"
)

// HeartbeatEvery is how often the running TUI renews its ui row, so a dead
// or reused pid is never taken for it.
const HeartbeatEvery = 5 * time.Second

// Background is work that runs only while the TUI does, such as
// core.Poller's GitHub polling (plan.md K3). Run starts it before the
// first frame and stops it after the last.
type Background interface {
	Start(ctx context.Context) error
	Stop()
}

// RunOptions configures Run.
type RunOptions struct {
	Options
	// Background runs while the TUI does; nil runs nothing. The
	// tui-project-view task passes the Poller here.
	Background Background
	// PID is this process's pid, for the ui row.
	PID int
	// HeartbeatEvery overrides HeartbeatEvery; zero takes the default.
	HeartbeatEvery time.Duration
	// ProgramOptions are passed to Bubble Tea, such as its input and
	// output in tests.
	ProgramOptions []tea.ProgramOption
}

// Run runs the TUI until the developer quits or ctx ends. It records the
// TUI in the store's ui row and renews it every HeartbeatEvery, and
// clears it on the way out. Quitting stops nothing but the TUI: tmux owns
// the sessions (SC-007).
func Run(ctx context.Context, opts RunOptions) error {
	st := opts.Store
	if st == nil {
		return errors.New("tui: Run needs a store")
	}
	if opts.PID <= 0 {
		return errors.New("tui: Run needs the pid")
	}
	m, err := New(opts.Options)
	if err != nil {
		return err
	}
	now := m.now
	if err := st.PutUI(ctx, store.UI{PID: opts.PID, Heartbeat: now()}); err != nil {
		return err
	}
	ctx, cancel := context.WithCancel(ctx)
	var wg sync.WaitGroup
	defer func() {
		cancel()
		wg.Wait()
		// The context is done by now; clearing the row must still happen.
		clearCtx, done := context.WithTimeout(context.Background(), readTimeout)
		defer done()
		st.ClearUI(clearCtx, opts.PID)
	}()
	every := opts.HeartbeatEvery
	if every <= 0 {
		every = HeartbeatEvery
	}
	wg.Add(1)
	go func() {
		defer wg.Done()
		t := time.NewTicker(every)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				// A failed beat is tried again at the next one.
				st.PutUI(ctx, store.UI{PID: opts.PID, Heartbeat: now()})
			}
		}
	}()
	if opts.Background != nil {
		if err := opts.Background.Start(ctx); err != nil {
			return fmt.Errorf("tui: start the background work: %w", err)
		}
		defer opts.Background.Stop()
	}
	popts := append([]tea.ProgramOption{tea.WithContext(ctx)}, opts.ProgramOptions...)
	_, err = tea.NewProgram(m, popts...).Run()
	if errors.Is(err, tea.ErrProgramKilled) && ctx.Err() != nil {
		return nil
	}
	return err
}
