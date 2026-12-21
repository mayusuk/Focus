package core

import (
	"errors"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
)

// attachHost is a session host whose Exit answers as set, and whose Attach
// records the target and the status of each of requests at that moment.
type attachHost struct {
	host.SessionHost
	st       *store.Store
	requests []string

	exit      *host.Exit
	exitErr   error
	attachErr error

	attached []host.Target
	// seen is each request's status when Attach ran.
	seen map[string]string
}

func (h *attachHost) Where() string { return config.Host }

func (h *attachHost) Exit(host.Target) (*host.Exit, error) { return h.exit, h.exitErr }

func (h *attachHost) Attach(t host.Target) error {
	h.attached = append(h.attached, t)
	h.seen = map[string]string{}
	for _, id := range h.requests {
		r, err := h.st.GetRequest(ctx, id)
		if err != nil {
			return err
		}
		h.seen[id] = r.Status
	}
	return h.attachErr
}

// newAttachFixture is a session Blocked: permission on two held requests,
// and a Dispatcher whose host is an attachHost.
func newAttachFixture(t *testing.T) (*steerFixture, *attachHost) {
	t.Helper()
	f := newSteerFixture(t)
	h := &attachHost{st: f.st, requests: []string{"req-1", "req-2"}}
	f.d.Host = h
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	f.hold(permission("Write", "req-2"))
	f.wantStatus(perm)
	return f, h
}

// TestAttachReleasesHeldRequestsFirst: Attach releases every request the
// session holds before it calls the host's Attach (K7), so the agent's own
// dialog is what the developer sees.
func TestAttachReleasesHeldRequestsFirst(t *testing.T) {
	f, h := newAttachFixture(t)
	if err := f.d.Attach(ctx, f.id); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if len(h.attached) != 1 || h.attached[0] != host.Target(f.id) {
		t.Fatalf("host attached %v, want %s once", h.attached, f.id)
	}
	for _, id := range h.requests {
		if h.seen[id] != store.RequestReleased {
			t.Errorf("%s was %q when Attach ran, want released", id, h.seen[id])
		}
	}
	if e := f.lastEvent(); e.Kind == "permission-released" {
		t.Errorf("last event %s %s, want no release event", e.Source, e.Kind)
	}
	// Released, the requests no longer hold the session: the agent's own
	// dialog does, so it stays Blocked: permission, and the panel can't
	// answer them.
	if s, err := f.st.GetSession(ctx, f.id); err != nil || s.State != "blocked" {
		t.Errorf("session after the attach: %+v, %v; want blocked", s.State, err)
	}
	if _, err := f.d.Approve(ctx, "req-1"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("Approve after an attach: %v, want ErrNotWaiting", err)
	}
}

// TestAttachWithNothingHeld attaches without writing an event.
func TestAttachWithNothingHeld(t *testing.T) {
	f := newSteerFixture(t)
	h := &attachHost{st: f.st}
	f.d.Host = h
	f.blocked()
	before := f.lastEvent()
	if err := f.d.Attach(ctx, f.id); err != nil {
		t.Fatalf("Attach: %v", err)
	}
	if len(h.attached) != 1 {
		t.Fatalf("host attached %v, want once", h.attached)
	}
	if after := f.lastEvent(); after.ID != before.ID {
		t.Errorf("Attach wrote event %s %s with nothing held", after.Source, after.Kind)
	}
	f.wantStatus(question)
}

// TestAttachReturnsTheHostsError passes on what ended the attach.
func TestAttachReturnsTheHostsError(t *testing.T) {
	f, h := newAttachFixture(t)
	h.attachErr = errors.New("tmux attach -t fs-1: exit status 1")
	if err := f.d.Attach(ctx, f.id); err == nil || !strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("Attach: %v, want the host's error", err)
	}
}

// TestAttachRefusals: an attach to a session Focus can't reach, or whose
// pane has died, is refused with the reason, releases nothing and never
// reaches the host's Attach.
func TestAttachRefusals(t *testing.T) {
	cases := []struct {
		name   string
		change func(s *store.Session)
		host   func(h *attachHost)
		is     error
		in     string
	}{
		{name: "no tmux target", change: func(s *store.Session) { s.TmuxTarget = "" }, is: ErrUnreachable, in: "no tmux target"},
		{name: "another host", change: func(s *store.Session) { s.Host = "build-box" }, is: ErrUnreachable, in: `runs on "build-box"`},
		{name: "started outside Focus", change: func(s *store.Session) { s.Origin = "outside" }, is: ErrUnreachable, in: "started outside Focus"},
		{name: "pane died", host: func(h *attachHost) { h.exit = &host.Exit{Status: 3} }, is: ErrPaneGone, in: "its agent exit status 3"},
		{name: "pane killed", host: func(h *attachHost) { h.exit = &host.Exit{Signal: 9} }, is: ErrPaneGone, in: "killed by signal 9"},
		{name: "session gone", host: func(h *attachHost) { h.exit = &host.Exit{Lost: true} }, is: ErrPaneGone, in: "its tmux session is gone"},
		{name: "host fails", host: func(h *attachHost) { h.exitErr = errors.New("no server") }, in: "no server"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f, h := newAttachFixture(t)
			if c.change != nil {
				if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
					c.change(s)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
			}
			if c.host != nil {
				c.host(h)
			}
			_, checkErr := f.d.CheckAttach(ctx, f.id)
			err := f.d.Attach(ctx, f.id)
			for name, err := range map[string]error{"CheckAttach": checkErr, "Attach": err} {
				if err == nil || !strings.Contains(err.Error(), c.in) || (c.is != nil && !errors.Is(err, c.is)) {
					t.Errorf("%s: %v, want an error with %q", name, err, c.in)
				}
			}
			if len(h.attached) != 0 {
				t.Errorf("host attached %v after a refusal", h.attached)
			}
			for _, id := range h.requests {
				if got := f.status(id); got != store.RequestHeld {
					t.Errorf("%s is %q after a refusal, want still held", id, got)
				}
			}
		})
	}
}

// TestCheckAttach returns the session when it can be attached to.
func TestCheckAttach(t *testing.T) {
	f, _ := newAttachFixture(t)
	s, err := f.d.CheckAttach(ctx, f.id)
	if err != nil {
		t.Fatalf("CheckAttach: %v", err)
	}
	if s.ID != f.id || s.TmuxTarget != f.id {
		t.Errorf("CheckAttach returned %s with target %q", s.ID, s.TmuxTarget)
	}
	if got := f.status("req-1"); got != store.RequestHeld {
		t.Errorf("req-1 is %q after a check, want still held", got)
	}
}
