package core

import (
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
)

// Capture reads the last lines of session s's pane, for the peek panel. It
// refuses as the steering commands do (ErrUnreachable): a session on
// another host or started outside Focus has a target that names nothing on
// this Focus's tmux server, or another session's pane.
func (d *Dispatcher) Capture(s store.Session, lines int) (string, error) {
	if err := d.reachable(s); err != nil {
		return "", err
	}
	return d.Host.Capture(host.Target(s.TmuxTarget), lines)
}
