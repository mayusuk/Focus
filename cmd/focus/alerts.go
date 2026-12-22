package main

import (
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/tui"
)

// alerts is what notifies the developer about sessions of the data
// directory, the same for focus hook and for the TUI's poller and steering
// commands. What goes wrong is only logged, in focus.log.
func (a *app) alerts(st *store.Store, paths config.Paths) *core.Alerts {
	n := a.notifier
	if n == nil {
		n = notify.System{}
	}
	front := a.front
	if front == nil {
		front = terminal.New("").Front
	}
	return &core.Alerts{
		Store:    st,
		Notifier: n,
		Front:    front,
		Group:    paths.NotifyGroup(),
		Click: func(session string) (string, error) {
			bin, err := a.focusBin()
			if err != nil {
				return "", err
			}
			return notify.ClickCommand(paths.Dir, bin, session)
		},
		HeartbeatEvery: tui.HeartbeatEvery,
		Now:            a.now,
		Errors:         func(err error) { a.logLine(paths, "notify", err) },
	}
}
