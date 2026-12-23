package core

import (
	"cmp"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

func TestStandingOf(t *testing.T) {
	down := &AgentUnavailableError{Agent: "claude", Problems: []agent.Problem{{Message: "Claude Code is not logged in", Fix: "Run `claude`"}}}
	offline := errors.New("gh is offline")
	lost := StartFailure{Project: "web", Ticket: tracker.TicketID{Repo: "Acme/web", Number: 7}, Err: offline}
	usedUp := func(in *StandingFacts) {
		in.Taken = []store.TakenTicket{{Project: "web", Repo: "acme/web", Number: 7}}
		in.State.Lost = map[string]StartFailure{"web": lost}
	}
	facts := func() StandingFacts {
		return StandingFacts{Project: schedProject("web", shipWorkflow(1), "web"), Backlog: fresh(mine("web", 7)...),
			State: SchedulerState{Login: "dev"}, Now: t0.Add(time.Minute)}
	}
	failed := workflowSession("failed", false)
	for _, c := range []struct {
		name    string
		change  func(in *StandingFacts)
		running int
		wait    Wait
		err     error
	}{
		{"free", func(*StandingFacts) {}, 0, NotWaiting, nil},
		{"full", func(in *StandingFacts) { in.Sessions = []store.Session{workflowSession("working", false)} }, 1, NotWaiting, nil},
		{"full, and the login unread", func(in *StandingFacts) {
			in.Sessions, in.State = []store.Session{workflowSession("blocked", false)}, SchedulerState{LoginErr: offline}
		}, 1, NotWaiting, nil},
		{"over its limit", func(in *StandingFacts) {
			in.Sessions = []store.Session{workflowSession("working", false), workflowSession("blocked", false)}
		}, 2, NotWaiting, nil},
		{"a Failed session holds the slot", func(in *StandingFacts) { in.Sessions = []store.Session{failed} }, 0, WaitFailed, nil},
		{"one of two slots Failed", func(in *StandingFacts) {
			in.Project.Workflow.MaxSessions, in.Sessions = 2, []store.Session{failed}
		}, 0, NotWaiting, nil},
		{"one runs and one Failed", func(in *StandingFacts) {
			in.Project.Workflow.MaxSessions, in.Sessions = 2, []store.Session{workflowSession("working", false), failed}
		}, 1, WaitFailed, nil},
		{"a session that holds no slot", func(in *StandingFacts) {
			in.Sessions = []store.Session{workflowSession("ready-for-review", false), {Origin: store.OriginFocus, State: "working"}}
		}, 0, NotWaiting, nil},
		{"another workflow's", func(in *StandingFacts) {
			other := failed
			other.Workflow = "other"
			in.Sessions = []store.Session{other}
		}, 0, NotWaiting, nil},
		{"the login can't be read", func(in *StandingFacts) { in.State = SchedulerState{LoginErr: offline} }, 0, WaitLogin, offline},
		{"the login isn't read yet", func(in *StandingFacts) { in.State = SchedulerState{} }, 0, NotWaiting, nil},
		{"no backlog yet", func(in *StandingFacts) { in.Backlog = store.TicketSet{} }, 0, WaitBacklog, nil},
		{"the refresh failed", func(in *StandingFacts) { in.Backlog.Error = "HTTP 502" }, 0, WaitBacklog, nil},
		{"an old backlog", func(in *StandingFacts) { in.Now = t0.Add(BacklogMaxAge + time.Second) }, 0, WaitBacklog, nil},
		{"only someone else's ticket", func(in *StandingFacts) { in.Backlog.Tickets[0].Author = "ana" }, 0, WaitTicket, nil},
		{"the only ticket taken", func(in *StandingFacts) {
			in.Taken = []store.TakenTicket{{Project: "side", Repo: "Acme/web", Number: 7}}
		}, 0, WaitTicket, nil},
		{"the agent logged out", func(in *StandingFacts) { in.State.Down = map[string]error{"claude": down} }, 0, WaitAgent, down},
		{"another agent logged out", func(in *StandingFacts) { in.State.Down = map[string]error{"codex": down} }, 0, NotWaiting, nil},
		{"the last start failed", func(in *StandingFacts) { in.State.Waiting = map[string]StartFailure{"ship": lost} }, 0, WaitRetry, offline},
		{"the last start failed, and used up the last ticket", func(in *StandingFacts) {
			usedUp(in)
			in.State.Waiting = map[string]StartFailure{"ship": lost}
		}, 0, WaitRetry, offline},
		{"another workflow's start failed", func(in *StandingFacts) { in.State.Waiting = map[string]StartFailure{"other": lost} }, 0, NotWaiting, nil},
		{"a failed start used up the last ticket a while ago", usedUp, 0, WaitTicket, offline},
		{"and the developer dispatched it since", func(in *StandingFacts) {
			usedUp(in)
			in.Sessions = []store.Session{{Repo: "acme/web", TicketNumber: 7, Origin: store.OriginFocus, State: "working"}}
		}, 0, WaitTicket, nil},
		{"and it left the backlog since", func(in *StandingFacts) {
			usedUp(in)
			in.Backlog.Tickets = nil
		}, 0, WaitTicket, nil},
		{"and there is another ticket", func(in *StandingFacts) {
			usedUp(in)
			in.Backlog = fresh(mine("web", 7, 8)...)
		}, 0, NotWaiting, nil},
		{"another project's lost ticket", func(in *StandingFacts) {
			usedUp(in)
			in.State.Lost = map[string]StartFailure{"api": lost}
		}, 0, WaitTicket, nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := facts()
			c.change(&in)
			got, ok := StandingOf(in)
			if !ok || got.Workflow != "ship" || got.Limit != in.Project.Workflow.MaxSessions || got.Running != c.running || got.Wait != c.wait || cmp.Or(got.Err, got.Start.Err) != c.err {
				t.Errorf("stands as %+v, %v; want %d running, wait %d, error %v", got, ok, c.running, c.wait, c.err)
			}
			if (got.Failed.ID != "") != (c.wait == WaitFailed) {
				t.Errorf("Failed session %q for wait %d", got.Failed.ID, c.wait)
			}
		})
	}
	for name, wf := range map[string]*config.Workflow{"no workflow": nil, "no auto_start": config.DefaultWorkflow()} {
		in := facts()
		in.Project.Workflow = wf
		if got, ok := StandingOf(in); ok {
			t.Errorf("%s: stands as %+v, want nothing to say", name, got)
		}
	}
	if got := AgentProblem(down); got != "Claude Code is not logged in" {
		t.Errorf("AgentProblem = %q", got)
	}
	if got := AgentProblem(offline); got != "gh is offline" {
		t.Errorf("AgentProblem = %q", got)
	}
}

// TestSchedulerState: what the header is told of the login, of an agent that
// can't run and of a start that failed, and that each goes once it is mended.
func TestSchedulerState(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.login.err = errors.New("gh is offline")
	_ = f.s.Pass(ctx, f.current)
	if st := f.s.State(); st.Login != "" || st.LoginErr == nil {
		t.Errorf("with no login: %+v", st)
	}
	f.login.err = nil
	f.clock.Advance(SchedulerRetry)
	f.driver.status = agent.AgentStatus{}
	f.passes(1)
	if st := f.s.State(); st.Login != "Dev" || st.LoginErr != nil || st.Down["claude"] == nil {
		t.Errorf("with no agent: %+v", st)
	}
	f.clock.Advance(SchedulerRetry)
	if st := f.s.State(); st.Down["claude"] == nil {
		t.Error("the agent counts as fit before it was tried again")
	}
	f.driver.status = readyClaude
	f.tracker.err = errors.New("no network")
	f.passes(1)
	st := f.s.State()
	failure, waits := st.Waiting["ship"]
	if st.Down["claude"] != nil || !waits || failure.Project != "demo" || failure.Ticket.Number != 1 || failure.Err == nil || st.Lost["demo"] != failure {
		t.Errorf("after a failed start: %+v", st)
	}
	f.clock.Advance(SchedulerRetry)
	st = f.s.State()
	if _, waits := st.Waiting["ship"]; waits || st.Lost["demo"] != failure {
		t.Errorf("after the wait: %+v", st)
	}
}

// TestPassAsksForTheProjectsAfterTheLogin: a workflow turned off while the
// login is being read starts nothing.
func TestPassAsksForTheProjectsAfterTheLogin(t *testing.T) {
	f := newSchedFixture(t, 1)
	asked := 0
	if err := f.s.Pass(ctx, func() []config.Project {
		if asked++; asked == 1 {
			return f.projects
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.s.wg.Wait()
	if f.login.reads != 1 {
		t.Errorf("the login was read %d times, want 1", f.login.reads)
	}
	f.wantTickets("turned off meanwhile")
}

// TestPollerPassed: the poller says when a pass over the tickets, or over the
// time, has ended, also one that failed.
func TestPollerPassed(t *testing.T) {
	for name, every := range map[string]Intervals{
		"tickets": {Tickets: time.Millisecond, PRs: time.Hour, Time: time.Hour},
		"time":    {Tickets: time.Hour, PRs: time.Hour, Time: time.Millisecond},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			tr := newTracker()
			tr.set("demo", nil, errors.New("HTTP 502"))
			p := f.poller(tr, "demo")
			p.Every, p.Errors = every, func(error) {}
			var passed atomic.Int32
			p.Passed = func() { passed.Add(1) }
			if err := p.Start(ctx); err != nil {
				t.Fatal(err)
			}
			waitFor(t, "several passes", func() bool { return passed.Load() > 4 })
			p.Stop()
		})
	}
}

func TestDoctorWorkflowStarts(t *testing.T) {
	const login = "api user --jq .login"
	auto := func(f *doctorFake) {
		ship, other := shipWorkflow(2), shipWorkflow(1)
		other.Name = "triage"
		f.cfg.Projects = []config.Project{{Name: "api", Workflow: ship}, {Name: "web", Workflow: ship},
			{Name: "docs", Workflow: other}, {Name: "manual", Workflow: config.DefaultWorkflow()}}
	}
	f := healthyFake(t)
	auto(f)
	f.gh[login] = ghResult{res: ghcli.Result{Stdout: []byte("octocat\n")}}
	wantRow(t, row(t, f.doctor(), CheckAutoStart), CheckOK,
		"while Focus is open, these workflows start the tickets octocat created: ship in api, web, 2 at once; triage in docs, 1 at once", "")

	f = healthyFake(t)
	auto(f)
	f.gh[login] = ghResult{err: notFound}
	got := row(t, f.doctor(), CheckAutoStart)
	wantRow(t, got, CheckWarning, "Focus can't read your GitHub login (gh is not installed), so these workflows start nothing: ship in api, web, 2 at once; triage in docs, 1 at once",
		"install the GitHub CLI (brew install gh), then run gh auth login")
}
