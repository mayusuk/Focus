package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
)

// captureHost is a session host whose Capture records the target it read.
type captureHost struct {
	host.SessionHost
	read []host.Target
	err  error
}

func (h *captureHost) Where() string { return config.Host }

func (h *captureHost) Capture(t host.Target, lines int) (string, error) {
	h.read = append(h.read, t)
	return "output of " + string(t), h.err
}

// TestCapture: Capture reads a reachable session's pane, and refuses one
// on another host, one started outside Focus and one with no pane, without
// reading Focus's tmux server.
func TestCapture(t *testing.T) {
	base := store.Session{ID: "s1", Host: config.Host, Origin: store.OriginFocus, TmuxTarget: "focus-s1"}
	cases := []struct {
		name   string
		change func(s *store.Session)
		in     string
	}{
		{name: "reachable"},
		{name: "another host", change: func(s *store.Session) { s.Host = "build-box" }, in: `runs on "build-box"`},
		{name: "started outside Focus", change: func(s *store.Session) { s.Origin = "outside" }, in: "started outside Focus"},
		{name: "no tmux target", change: func(s *store.Session) { s.TmuxTarget = "" }, in: "no tmux target"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			h := &captureHost{}
			d := &Dispatcher{Host: h}
			s := base
			if c.change != nil {
				c.change(&s)
			}
			out, err := d.Capture(s, 40)
			if c.in == "" {
				if err != nil || out != "output of focus-s1" || len(h.read) != 1 {
					t.Errorf("Capture = %q, %v after %d reads; want the pane's output", out, err, len(h.read))
				}
				return
			}
			if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), c.in) {
				t.Errorf("Capture: %v, want ErrUnreachable with %q", err, c.in)
			}
			if len(h.read) != 0 {
				t.Errorf("read %v after a refusal", h.read)
			}
		})
	}
	h := &captureHost{err: errors.New("can't find pane")}
	if _, err := (&Dispatcher{Host: h}).Capture(base, 40); err == nil || !strings.Contains(err.Error(), "can't find pane") {
		t.Errorf("Capture with a failing host: %v, want its error", err)
	}
}
