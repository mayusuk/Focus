package core

import (
	"context"
	"slices"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/codehost"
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

// TestStoreFirstStoresTheStateBeforeTheCheck: with StoreFirst, a hook killed
// during its finish check has already stored the state without the signal;
// without it, the old state is still stored. Either way the check's result
// is stored after it.
func TestStoreFirstStoresTheStateBeforeTheCheck(t *testing.T) {
	for _, c := range []struct {
		name          string
		storeFirst    bool
		e             agent.Event
		pr            *codehost.PullRequest
		err           error
		during, after rules.Status
	}{
		{"a turn's end", true, stop("Which one?"), nil, nil, question, question},
		{"a turn's end with the signal", true, stop("Opened #24."), openPRWithChecks("abc"), nil, question, ready},
		{"a turn's end whose check fails", true, stop("Which one?"), nil, codehost.ErrTimeout, question, unclear},
		{"a clean exit", true, sessionEnd(), nil, nil, stopped, stopped},
		{"without StoreFirst", false, stop("Which one?"), nil, nil, working, question},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.hook.StoreFirst = c.storeFirst
			f.prompt()
			f.agent(turnStarted("Work"))
			f.wantStatus(working)
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) {
				f.wantStatus(c.during)
				return c.pr, c.err
			}
			f.agent(c.e)
			if n := f.host.Calls(); n != 1 {
				t.Errorf("%d code host calls, want 1", n)
			}
			f.wantStatus(c.after)
		})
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

// codexSteerFixture is a steerFixture whose session is a Codex one.
func codexSteerFixture(t *testing.T) *steerFixture {
	t.Helper()
	f := newSteerFixture(t)
	f.hook.Drivers[codex.Name] = &codex.Driver{}
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		s.Agent = codex.Name
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f
}

// TestSteerCodex: reply, follow-up, failed-check send, approve, deny and
// stop work on a Codex session as they do on a Claude Code one, and leave
// its agent alone.
func TestSteerCodex(t *testing.T) {
	blocked := func(f *steerFixture) { f.blocked() }
	readyWithFailedCheck := func(f *steerFixture) {
		f.prompt()
		f.agent(turnStarted("Work"))
		f.heads.set("abc", "abc")
		f.codes.setPR(openPRWithChecks("abc", codehost.Check{Name: "lint", State: "COMPLETED", Conclusion: "FAILURE"}))
		f.codes.logs = map[string]string{"lint": "store.go:12: unused variable x"}
		f.agent(stop("Opened #24."))
		f.wantStatus(ready)
	}
	held := func(f *steerFixture) {
		f.prompt()
		f.hold(permission("Bash", "req-1"))
		f.wantStatus(perm)
	}
	for _, c := range []struct {
		name    string
		setup   func(f *steerFixture)
		run     func(f *steerFixture) (store.Session, error)
		want    rules.Status
		pasted  string // "" when nothing is
		request string // req-1's status after, when there is one
		note    string // req-1's note after
	}{
		{name: "Reply", setup: blocked, want: working, pasted: "Use SQLite.",
			run: func(f *steerFixture) (store.Session, error) { return f.d.Reply(ctx, f.id, "Use SQLite.") }},
		{name: "FollowUp", setup: readyWithFailedCheck, want: working, pasted: "Add tests.",
			run: func(f *steerFixture) (store.Session, error) { return f.d.FollowUp(ctx, f.id, "Add tests.") }},
		{name: "SendFailedCheck", setup: readyWithFailedCheck, want: working,
			pasted: FailedCheckPrompt("lint", "store.go:12: unused variable x"),
			run:    func(f *steerFixture) (store.Session, error) { return f.d.SendFailedCheck(ctx, f.id, "lint") }},
		{name: "Approve", setup: held, want: working, request: store.RequestAllowed,
			run: func(f *steerFixture) (store.Session, error) { return f.d.Approve(ctx, "req-1") }},
		{name: "Deny", setup: held, want: working, request: store.RequestDenied, note: "not that one",
			run: func(f *steerFixture) (store.Session, error) { return f.d.Deny(ctx, "req-1", "not that one") }},
		{name: "Stop", setup: blocked, want: stopped,
			run: func(f *steerFixture) (store.Session, error) { return f.d.Stop(ctx, f.id) }},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := codexSteerFixture(t)
			c.setup(f)
			s, err := c.run(f)
			if err != nil {
				t.Fatalf("%s: %v", c.name, err)
			}
			if got, _ := ParseStatus(s.State, s.Reason); got != c.want || s.Agent != codex.Name {
				t.Errorf("returned %q %q, agent %q; want %v and codex", s.State, s.Reason, s.Agent, c.want)
			}
			f.wantStatus(c.want)
			var want []pasted
			if c.pasted != "" {
				want = []pasted{{"fs-1", c.pasted}}
			}
			if got := f.pastes(); !slices.Equal(got, want) {
				t.Errorf("pasted %+v, want %+v", got, want)
			}
			if c.request != "" {
				r, err := f.st.GetRequest(ctx, "req-1")
				if err != nil {
					t.Fatal(err)
				}
				if r.Status != c.request || r.Note != c.note {
					t.Errorf("req-1 is %q with note %q, want %q with %q", r.Status, r.Note, c.request, c.note)
				}
			}
		})
	}
}
