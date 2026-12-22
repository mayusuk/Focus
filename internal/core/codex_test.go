package core

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// checkedCodex is Codex's driver, installed and logged in.
type checkedCodex struct{ *codex.Driver }

func (checkedCodex) Check(context.Context) (agent.AgentStatus, error) {
	return agent.AgentStatus{Installed: true, LoggedIn: true, HooksInstalled: true}, nil
}

// codexFixture is a fixture whose session is a Codex one that has sent no
// hook call.
func codexFixture(t *testing.T) *fixture {
	t.Helper()
	f := newFixture(t, config.FinishDone)
	f.hook.Drivers[codex.Name] = fakeDriver{summary: "Adds the store"}
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		s.Agent = codex.Name
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestDispatchCodex: Codex takes no session ID, so Focus stores none at
// dispatch, and the project's Claude Code model isn't passed to it.
func TestDispatchCodex(t *testing.T) {
	f := newDispatchFixture(t)
	f.d.Drivers[codex.Name] = checkedCodex{&codex.Driver{}}
	req := f.request()
	req.Agent = codex.Name
	s := f.dispatch(req).Session
	if s.Agent != codex.Name || s.Model != "" || s.AgentSessionID != "" {
		t.Errorf("agent %q, model %q, agent session ID %q; want codex, no model and no ID", s.Agent, s.Model, s.AgentSessionID)
	}
	argv := f.host.starts[0].argv
	if len(argv) != 3 || !slices.Equal(argv[:2], []string{"codex", "--"}) {
		t.Fatalf("argv %q, want codex -- and the first prompt", argv)
	}
	assertInOrder(t, argv[2], "acme/demo#7: Add the store", "In WAL mode, please.")

	// With no hook call by the end of the window, the hint is Codex's own.
	f.clock.Advance(rules.PromptWindow + time.Second)
	got, err := Recompute(ctx, f.st, f.d.Drivers, s.ID, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	if w, _ := ReadWaiting(got.Waiting); got.Reason != "unclear" || w.Hint != HintUntrustedHooks {
		t.Errorf("%q %q, hint %q; want Blocked: unclear, naming /hooks", got.State, got.Reason, w.Hint)
	}
}

// TestAgentSessionIDComesFromTheFirstEvent: the first event that carries an
// ID stores it; a later one with another ID is recorded and changes nothing.
func TestAgentSessionIDComesFromTheFirstEvent(t *testing.T) {
	f := codexFixture(t)
	for _, step := range []struct{ carries, want string }{{"", ""}, {"codex-1", "codex-1"}, {"codex-2", "codex-1"}} {
		e := turnStarted("go")
		e.AgentSessionID = step.carries
		if res := f.agent(e); res.Session.AgentSessionID != step.want {
			t.Errorf("after an event with ID %q the session has %q, want %q", step.carries, res.Session.AgentSessionID, step.want)
		}
	}
	evs, err := f.st.EventsSince(ctx, f.id, time.Time{})
	if err != nil || len(evs) != 3 {
		t.Errorf("%d events, %v; want all 3", len(evs), err)
	}
}

// TestNoHooksHintOnceCodexHasRunHooks: a Codex session that has sent a hook
// call has trusted hooks, so a later prompt with none after it gets the
// general hint.
func TestNoHooksHintOnceCodexHasRunHooks(t *testing.T) {
	f := codexFixture(t)
	silent := func() Waiting {
		t.Helper()
		f.prompt()
		f.clock.Advance(rules.PromptWindow)
		if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
			t.Fatal(err)
		}
		return f.wantStatus(unclear)
	}
	if w := silent(); w.Hint != HintUntrustedHooks {
		t.Errorf("hint %q before any hook call, want the /hooks one", w.Hint)
	}
	e := stop("Done?")
	e.AgentSessionID = "codex-1"
	f.agent(e)
	if w := silent(); w.Hint != HintNoHooks {
		t.Errorf("hint %q after a hook call, want %q", w.Hint, HintNoHooks)
	}
}

// timedDriver lets its hooks run for a time.
type timedDriver struct {
	fakeDriver
	timeout time.Duration
}

func (timedDriver) Name() string                       { return "timed" }
func (d timedDriver) HookTimeout(string) time.Duration { return d.timeout }
func (untimedDriver) Name() string                     { return "untimed" }

type untimedDriver struct{ fakeDriver }

func TestHoldDeadlineFollowsTheDriver(t *testing.T) {
	if d, err := HoldDeadline(timedDriver{timeout: 20 * time.Minute}, "PermissionRequest"); err != nil || d != 20*time.Minute-HoldMargin {
		t.Errorf("HoldDeadline = %v, %v; want %v", d, err, 20*time.Minute-HoldMargin)
	}
	// Too short to hold, or unknown: never a hold the agent would kill.
	for _, drv := range []agent.AgentDriver{timedDriver{timeout: HoldMargin}, untimedDriver{}} {
		if d, err := HoldDeadline(drv, "PermissionRequest"); err == nil {
			t.Errorf("%s: HoldDeadline = %v, want an error", drv.Name(), d)
		}
	}
}

// TestSteerCodex: a reply and Stop work on a
// Codex session as they do on a Claude Code one, and leave its agent alone.
func TestSteerCodex(t *testing.T) {
	f := newSteerFixture(t)
	f.hook.Drivers[codex.Name] = &codex.Driver{}
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		s.Agent = codex.Name
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.blocked()
	if _, err := f.d.Reply(ctx, f.id, "Use SQLite."); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	f.wantStatus(working)
	if got := f.pastes(); len(got) != 1 || got[0] != (pasted{"fs-1", "Use SQLite."}) {
		t.Errorf("pasted %+v, want the reply into fs-1", got)
	}
	if _, err := f.d.Stop(ctx, f.id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if s := f.session(); s.State != "stopped" || s.Agent != codex.Name {
		t.Errorf("state %q, agent %q; want stopped and codex", s.State, s.Agent)
	}
}
