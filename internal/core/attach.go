package core

import (
	"context"
	"errors"
	"fmt"

	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
)

// ErrPaneGone refuses an attach to a session whose pane has died, or whose
// tmux session is gone: there is no agent to attach to.
var ErrPaneGone = errors.New("its pane has closed, so there is nothing to attach to")

// CheckAttach refuses an attach Focus can't make (FR-018): to a session on
// another host or started outside Focus, one with no tmux target, or one
// whose pane has died. It returns the session as stored.
func (d *Dispatcher) CheckAttach(ctx context.Context, id string) (store.Session, error) {
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	exit, err := d.Host.Exit(host.Target(s.TmuxTarget))
	if err != nil {
		return store.Session{}, fmt.Errorf("read session %s's pane: %w", s.ID, err)
	}
	if exit != nil {
		how := "its agent " + exit.String()
		if exit.Lost {
			how = "its tmux session is gone"
		}
		return store.Session{}, fmt.Errorf("session %s: %s: %w", s.ID, how, ErrPaneGone)
	}
	return s, nil
}

// Attach attaches the developer's terminal to session id in place
// (FR-018, US3.3 to US3.5) and returns when they detach. First it releases
// every permission request the session holds (K7), so the agent shows its
// own dialog for each on attach. It refuses as CheckAttach does, and then
// releases nothing.
func (d *Dispatcher) Attach(ctx context.Context, id string) error {
	s, err := d.CheckAttach(ctx, id)
	if err != nil {
		return err
	}
	// A release keeps the session in the wait it was in, so there is nothing
	// new to notify about.
	if _, err := Release(ctx, d.Store, d.Drivers, id, d.now()); err != nil {
		return fmt.Errorf("release session %s's permission requests before the attach: %w", id, err)
	}
	return d.Host.Attach(host.Target(s.TmuxTarget))
}
