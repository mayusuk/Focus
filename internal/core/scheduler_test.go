package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// schedProject is a project with a repo acme/<name> for each of repos and the
// workflow wf.
func schedProject(name string, wf *config.Workflow, repos ...string) config.Project {
	p := config.Project{Name: name, Workflow: wf}
	for _, r := range repos {
		p.Repos = append(p.Repos, config.Repo{Path: "/src/" + r, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: r}})
	}
	return p
}

func shipWorkflow(limit int) *config.Workflow {
	return &config.Workflow{Name: "ship", Finish: config.FinishPR, AutoStart: true, MaxSessions: limit, Template: "Do {{ticket.title}}.\n"}
}

// mine are the developer's tickets of acme/<repo>.
func mine(repo string, numbers ...int) []store.Ticket {
	var out []store.Ticket
	for _, n := range numbers {
		out = append(out, store.Ticket{Repo: "acme/" + repo, Number: n, Title: fmt.Sprintf("Ticket %d", n), Author: "dev", State: "OPEN"})
	}
	return out
}

func fresh(tickets ...store.Ticket) store.TicketSet {
	return store.TicketSet{Tickets: tickets, FetchedAt: t0}
}

func workflowSession(st string, archived bool) store.Session {
	return store.Session{ID: "s", Project: "web", Repo: "acme/web", TicketNumber: 1, Origin: store.OriginWorkflow, Workflow: "ship",
		State: st, Archived: archived}
}

// chosen are the starts of nextStarts, as "project repo#number".
func chosen(in scheduleFacts) []string {
	out := []string{}
	for _, r := range nextStarts(in) {
		out = append(out, r.Project.Name+" "+r.Ticket.String())
	}
	return out
}

func TestNextStarts(t *testing.T) {
	// facts are one project whose backlog has the developer's tickets 1 to 3.
	facts := func() scheduleFacts {
		return scheduleFacts{
			projects: []config.Project{schedProject("web", shipWorkflow(1), "web")},
			backlogs: map[string]store.TicketSet{"web": fresh(mine("web", 1, 2, 3)...)},
			login:    "dev", now: t0.Add(time.Minute),
		}
	}
	set := func(change func(s *store.TicketSet)) func(*scheduleFacts) {
		return func(in *scheduleFacts) {
			s := in.backlogs["web"]
			change(&s)
			in.backlogs["web"] = s
		}
	}
	for _, c := range []struct {
		name   string
		change func(in *scheduleFacts)
		want   []string
	}{
		{"the first ticket", func(*scheduleFacts) {}, []string{"web acme/web#1"}},
		{"backlog order, not number order", set(func(s *store.TicketSet) { s.Tickets = mine("web", 9, 2) }), []string{"web acme/web#9"}},
		{"someone else's ticket first", set(func(s *store.TicketSet) { s.Tickets[0].Author = "ana" }), []string{"web acme/web#2"}},
		{"only someone else's", set(func(s *store.TicketSet) {
			for i := range s.Tickets {
				s.Tickets[i].Author = "ana"
			}
		}), nil},
		{"a deleted account's", set(func(s *store.TicketSet) { s.Tickets[0].Author = "" }), []string{"web acme/web#2"}},
		{"the login in another case", func(in *scheduleFacts) { in.login = "DEV" }, []string{"web acme/web#1"}},
		{"no known login", func(in *scheduleFacts) { in.login = "" }, nil},
		{"no known login, and a deleted account's ticket", func(in *scheduleFacts) {
			in.login = ""
			set(func(s *store.TicketSet) { s.Tickets[0].Author = "" })(in)
		}, nil},
		{"a ticket with a session", func(in *scheduleFacts) {
			in.sessions = []store.Session{{Project: "web", Repo: "Acme/Web", TicketNumber: 1, Origin: store.OriginFocus, State: "working"}}
		}, []string{"web acme/web#2"}},
		{"a ticket whose session is archived or removed", func(in *scheduleFacts) {
			in.taken = []store.TakenTicket{{Project: "web", Repo: "Acme/web", Number: 1}, {Project: "web", Repo: "acme/web", Number: 2}}
		}, []string{"web acme/web#3"}},
		{"taken in another project", func(in *scheduleFacts) {
			in.taken = []store.TakenTicket{{Project: "side", Repo: "acme/web", Number: 1}}
		}, []string{"web acme/web#2"}},
		{"the same number taken in another repo", func(in *scheduleFacts) {
			in.taken = []store.TakenTicket{{Project: "web", Repo: "acme/api", Number: 1}}
		}, []string{"web acme/web#1"}},
		{"all taken", func(in *scheduleFacts) {
			for n := range 4 {
				in.taken = append(in.taken, store.TakenTicket{Project: "web", Repo: "acme/web", Number: n})
			}
		}, nil},
		{"the last refresh failed", set(func(s *store.TicketSet) { s.Error = "no network" }), nil},
		{"never refreshed", set(func(s *store.TicketSet) { s.FetchedAt = time.Time{} }), nil},
		{"refreshed 5 minutes ago", func(in *scheduleFacts) { in.now = t0.Add(BacklogMaxAge) }, []string{"web acme/web#1"}},
		{"refreshed over 5 minutes ago", func(in *scheduleFacts) { in.now = t0.Add(BacklogMaxAge + time.Second) }, nil},
		{"auto_start = false", func(in *scheduleFacts) { in.projects[0].Workflow.AutoStart = false }, nil},
		{"no workflow", func(in *scheduleFacts) { in.projects[0].Workflow = nil }, nil},
		{"a start under way", func(in *scheduleFacts) { in.held = map[string]bool{"ship": true} }, nil},
		{"another workflow's start under way", func(in *scheduleFacts) { in.held = map[string]bool{"other": true} }, []string{"web acme/web#1"}},
		{"the agent can't run", func(in *scheduleFacts) { in.down = map[string]bool{"claude": true} }, nil},
		{"another agent can't run", func(in *scheduleFacts) { in.down = map[string]bool{"codex": true} }, []string{"web acme/web#1"}},
		{"a ticket of a repo no longer in the project", set(func(s *store.TicketSet) {
			s.Tickets = append(mine("old", 1), mine("web", 2)...)
		}), []string{"web acme/web#2"}},
		{"a limit of 2 starts one at a time", func(in *scheduleFacts) { in.projects[0].Workflow.MaxSessions = 2 }, []string{"web acme/web#1"}},
		{"a shared workflow goes on to the next project", func(in *scheduleFacts) {
			in.projects = append(in.projects, schedProject("api", in.projects[0].Workflow, "api"))
			in.backlogs["web"], in.backlogs["api"] = fresh(), fresh(mine("api", 5)...)
		}, []string{"api acme/api#5"}},
		{"two workflows in projects that share a repo", func(in *scheduleFacts) {
			other := shipWorkflow(1)
			other.Name = "other"
			in.projects = append(in.projects, schedProject("side", other, "web"))
			in.backlogs["side"] = fresh(mine("web", 1, 2)...)
		}, []string{"web acme/web#1", "side acme/web#2"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			in := facts()
			c.change(&in)
			if got := chosen(in); !slices.Equal(got, c.want) {
				t.Errorf("starts %v, want %v", got, c.want)
			}
		})
	}
}

// TestSlots: which sessions of a workflow with a limit of 1 keep it from
// starting another (Phase 4 plan decision 13).
func TestSlots(t *testing.T) {
	other := func(change func(s *store.Session)) store.Session {
		s := workflowSession("working", false)
		change(&s)
		return s
	}
	for _, c := range []struct {
		name string
		s    store.Session
		free bool
	}{
		{"just stored", workflowSession("", false), false},
		{"Working", workflowSession("working", false), false},
		{"Blocked", workflowSession("blocked", false), false},
		{"Failed", workflowSession("failed", false), false},
		{"Ready for review", workflowSession("ready-for-review", false), true},
		{"Stopped", workflowSession("stopped", false), true},
		{"Done", workflowSession("done", false), true},
		{"archived, Failed", workflowSession("failed", true), true},
		{"archived, Stopped", workflowSession("stopped", true), true},
		{"dispatched by hand", other(func(s *store.Session) { s.Origin, s.Workflow = store.OriginFocus, "" }), true},
		{"another workflow's", other(func(s *store.Session) { s.Workflow = "other" }), true},
		{"in another project", other(func(s *store.Session) { s.Project, s.Repo = "api", "acme/api" }), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := chosen(scheduleFacts{
				projects: []config.Project{schedProject("web", shipWorkflow(1), "web")},
				sessions: []store.Session{c.s},
				backlogs: map[string]store.TicketSet{"web": fresh(mine("web", 2)...)},
				login:    "dev", now: t0,
			})
			if (len(got) == 1) != c.free {
				t.Errorf("starts %v, want a free slot: %v", got, c.free)
			}
		})
	}
}

// fakeLogin is a LoginReader that answers as set.
type fakeLogin struct {
	login string
	err   error
	reads int
}

func (f *fakeLogin) Login(context.Context) (string, error) {
	f.reads++
	return f.login, f.err
}

// schedFixture is a groupFixture whose project's workflow starts sessions,
// with the developer's tickets 1 to 5 of acme/demo in its backlog.
type schedFixture struct {
	*groupFixture
	s        *Scheduler
	login    *fakeLogin
	projects []config.Project
	starts   []WorkflowStart // read only after passes and wait
}

func newSchedFixture(t *testing.T, limit int, more ...string) *schedFixture {
	t.Helper()
	f := &schedFixture{groupFixture: newGroupFixture(t, more...), login: &fakeLogin{login: "Dev"}}
	f.project.Workflow = shipWorkflow(limit)
	f.projects = []config.Project{f.project}
	f.tracker.tickets = map[tracker.TicketID]tracker.Ticket{}
	for _, repo := range append([]string{"demo"}, more...) {
		for n := range 6 {
			f.tracker.tickets[tracker.TicketID{Repo: "acme/" + repo, Number: n}] = tracker.Ticket{Repo: "acme/" + repo, Number: n, Title: fmt.Sprintf("Ticket %d", n)}
		}
	}
	f.s = &Scheduler{Store: f.st, Dispatch: f.d.Dispatch, Login: f.login, Now: f.clock.Now}
	var mu sync.Mutex
	f.s.Started = func(st WorkflowStart) {
		mu.Lock()
		defer mu.Unlock()
		f.starts = append(f.starts, st)
	}
	t.Cleanup(f.s.Stop)
	f.refresh("demo", mine("demo", 1, 2, 3, 4, 5)...)
	return f
}

// current are the projects as a pass asks for them.
func (f *schedFixture) current() []config.Project { return f.projects }

// refresh lists a project's tickets, as the poller does every minute.
func (f *schedFixture) refresh(project string, tickets ...store.Ticket) {
	f.t.Helper()
	if err := f.st.ReplaceTickets(ctx, project, tickets, f.clock.Now()); err != nil {
		f.t.Fatal(err)
	}
}

// passes runs n passes, 5 seconds apart, with the backlog kept fresh, and
// waits for the starts of each.
func (f *schedFixture) passes(n int) {
	f.t.Helper()
	for range n {
		f.refresh("demo", mine("demo", 1, 2, 3, 4, 5)...)
		if err := f.s.Pass(ctx, f.current); err != nil {
			f.t.Fatalf("Pass: %v", err)
		}
		f.s.wg.Wait()
		f.clock.Advance(5 * time.Second)
	}
}

// aFewMinutes is how many passes take over three minutes.
const aFewMinutes = 40

func (f *schedFixture) setState(id, state string) {
	f.t.Helper()
	if _, err := f.st.UpdateSession(ctx, id, func(s *store.Session) error {
		s.State, s.Reason, s.Waiting = state, "", nil
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// wantTickets checks which tickets have an unarchived session, oldest first.
func (f *schedFixture) wantTickets(when string, want ...int) {
	f.t.Helper()
	got := []int{}
	all, err := f.st.ActiveSessions(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	for _, s := range all {
		got = append(got, s.TicketNumber)
	}
	if !slices.Equal(got, want) {
		f.t.Errorf("%s: sessions for tickets %v, want %v", when, got, want)
	}
}

// wantTaken checks how many tickets are recorded as taken.
func (f *schedFixture) wantTaken(want int) {
	f.t.Helper()
	if got, err := f.st.TakenTickets(ctx); err != nil || len(got) != want {
		f.t.Errorf("taken %v, %v; want %d tickets", got, err, want)
	}
}

func TestSchedulerStartsWithinItsLimit(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.passes(3)
	f.wantTickets("at the limit", 1)
	s := f.sessions()[0]
	if s.Origin != store.OriginWorkflow || s.Workflow != "ship" || s.State != "working" || s.Model != "sonnet" || s.Agent != "claude" ||
		s.Repo != "acme/demo" || s.Branch != "pr-#1" {
		t.Errorf("started %+v", s)
	}
	if p := f.firstPromptOf(s.ID); p != "Do Ticket 1.\n" {
		t.Errorf("first prompt %q", p)
	}
	if len(f.starts) != 1 || f.starts[0].Err != nil || f.starts[0].Workflow != "ship" || f.starts[0].Dispatched.Session.ID != s.ID {
		t.Errorf("told of %+v", f.starts)
	}

	for _, held := range []string{"blocked", "failed"} {
		f.setState(s.ID, held)
		f.passes(1)
		f.wantTickets(held, 1)
	}
	f.setState(s.ID, "ready-for-review")
	f.passes(2)
	f.wantTickets("the first is ready", 1, 2)

	// A follow-up takes the first back to Working: two run with a limit of 1.
	// Neither is stopped, and nothing starts until both slots are free.
	f.setState(s.ID, "working")
	f.passes(2)
	f.wantTickets("over the limit", 1, 2)
	second := f.sessions()[1]
	if got, _ := f.st.GetSession(ctx, s.ID); got.Stopped || second.Stopped {
		t.Error("a session over the limit was stopped")
	}
	f.setState(second.ID, "done")
	f.passes(2)
	f.wantTickets("at the limit again", 1, 2)
	f.setState(s.ID, "stopped")
	f.passes(2)
	f.wantTickets("under the limit", 1, 2, 3)

	// Neither archiving nor removing brings a ticket back to the workflow.
	third := f.sessions()[2]
	f.setState(third.ID, "failed")
	for _, id := range []string{s.ID, third.ID} {
		if _, err := f.st.UpdateSession(ctx, id, func(s *store.Session) error { s.Archived = true; return nil }); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.DeleteSession(ctx, second.ID); err != nil {
		t.Fatal(err)
	}
	f.passes(2)
	f.wantTickets("the first three archived or removed", 4)
	f.wantTaken(4)
}

// TestSchedulerSharesALimitAcrossProjects: two projects with one workflow and
// a limit of 2 run two sessions in all, and tickets with the same number in
// their repos are different tickets.
func TestSchedulerSharesALimitAcrossProjects(t *testing.T) {
	f := newSchedFixture(t, 2, "web")
	web := f.project
	web.Name, web.Repos = "side", f.project.Repos[1:]
	f.projects[0].Repos = f.project.Repos[:1]
	f.projects = append(f.projects, web)
	pass := func() {
		f.refresh("demo", mine("demo", 1)...)
		f.refresh("side", mine("web", 1, 2)...)
		if err := f.s.Pass(ctx, f.current); err != nil {
			t.Fatal(err)
		}
		f.s.wg.Wait()
	}
	for range 4 {
		pass()
	}
	all, err := f.st.ActiveSessions(ctx)
	if err != nil || len(all) != 2 || all[0].Repo != "acme/demo" || all[0].TicketNumber != 1 || all[1].Repo != "acme/web" || all[1].TicketNumber != 1 {
		t.Fatalf("sessions %+v, %v; want acme/demo#1 and acme/web#1", all, err)
	}
	f.setState(all[0].ID, "done")
	pass()
	f.wantTickets("one of two is done", 1, 1, 2)
}

func TestSchedulerStartsACrashingAgentOnce(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.passes(1)
	hook := &Hook{Store: f.st, Drivers: f.d.Drivers, Heads: workspace.New(f.root), Now: f.clock.Now}
	id := f.sessions()[0].ID
	if _, err := hook.PaneDied(ctx, id, "1", ""); err != nil {
		t.Fatal(err)
	}
	f.passes(aFewMinutes)
	f.wantTickets("minutes after the crash", 1)
	if s := f.sessions()[0]; s.State != "failed" {
		t.Errorf("state %q, want failed", s.State)
	}
	if len(f.host.starts) != 1 {
		t.Errorf("%d agents started, want 1", len(f.host.starts))
	}
}

// TestSchedulerWithoutAWorktree: a fault that lasts, such as a full disk,
// takes one ticket and leaves one Failed session with the reason, which holds
// the slot until it is archived.
func TestSchedulerWithoutAWorktree(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.d.Host = &lifeHost{running: map[string]bool{}}
	f.ws.createErr["demo"] = errors.New("no space left on device")
	f.passes(aFewMinutes)
	f.wantTickets("minutes later", 1)
	f.wantTaken(1)
	s := f.sessions()[0]
	if s.State != "failed" || !strings.Contains(s.LastOutput, "no space left on device") || !NeverHadWorktree(s) || s.Workflow != "ship" {
		t.Errorf("stored %+v, want Failed with the reason and no worktree", s)
	}
	if len(f.starts) != 1 || f.starts[0].Err == nil || f.starts[0].Dispatched.Session.ID != s.ID {
		t.Errorf("told of %+v, want the one failed start with its session", f.starts)
	}

	if _, err := f.d.Archive(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	f.passes(1)
	f.wantTickets("the first is archived", 2)

	// Resume tries again, and gives the session its worktree.
	delete(f.ws.createErr, "demo")
	got, err := f.d.Resume(ctx, f.sessions()[0].ID, ResumeOptions{StartOver: true})
	if err != nil || got.State != "working" || got.WorktreePath == "" || got.Origin != store.OriginWorkflow {
		t.Errorf("resumed as %+v, %v; want Working in a worktree", got, err)
	}
	f.passes(aFewMinutes)
	f.wantTickets("the second works", 2)
}

// TestSchedulerWaitsAfterAFailureWithoutASession: a ticket that can't be read
// counts as taken, and the workflow takes the next only after a minute.
func TestSchedulerWaitsAfterAFailureWithoutASession(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.tracker.err = errors.New("no network")
	f.passes(12) // within the minute
	f.wantTaken(1)
	f.passes(2)
	f.wantTaken(2)
	f.wantTickets("no ticket can be read")
	f.tracker.err = nil
	f.passes(13)
	f.wantTickets("the network is back", 3)
}

// TestALostStartIsForgottenOnceDispatched: a ticket whose start failed without
// a session is lost until the developer dispatches it. Archiving that session
// doesn't bring the old failure back, and another ticket's session leaves it.
func TestALostStartIsForgottenOnceDispatched(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.d.Host = &lifeHost{running: map[string]bool{}}
	f.tracker.err = errors.New("no network")
	f.passes(1)
	f.tracker.err = nil
	lost := func(when string, want bool) {
		t.Helper()
		if got, ok := f.s.State().Lost["demo"]; ok != want || (want && got.Ticket.Number != 1) {
			t.Errorf("%s: lost %+v, %v; want ticket 1 lost: %v", when, got, ok, want)
		}
	}
	dispatch := func(n int) store.Session {
		t.Helper()
		out, err := f.d.Dispatch(ctx, DispatchRequest{Project: f.project, Origin: store.OriginFocus, Ticket: tracker.TicketID{Repo: "acme/demo", Number: n}})
		if err != nil {
			t.Fatal(err)
		}
		return out.Session
	}
	lost("after the failure", true)
	dispatch(5)
	f.passes(1)
	lost("another ticket has a session", true)
	s := dispatch(1)
	f.passes(1)
	lost("dispatched by hand", false)
	f.setState(s.ID, "stopped")
	if _, err := f.d.Archive(ctx, s.ID); err != nil {
		t.Fatal(err)
	}
	f.passes(1)
	lost("dispatched by hand and archived", false)
}

func TestSchedulerWithAnAgentThatCantRun(t *testing.T) {
	for name, fail := range map[string]func(d *checkedDriver){
		"missing": func(d *checkedDriver) { d.status = agent.AgentStatus{} },
		"logged out": func(d *checkedDriver) {
			d.status = agent.AgentStatus{Installed: true, Problems: []agent.Problem{{Area: agent.AreaLogin, Message: "not logged in"}}}
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := newSchedFixture(t, 1)
			// A second workflow on the same agent asks no more often.
			other := f.project
			other.Name, other.Workflow = "side", shipWorkflow(1)
			other.Workflow.Name = "other"
			fail(f.driver)
			f.passes(1)
			if f.driver.checks != 1 {
				t.Fatalf("the agent was checked %d times in the first pass", f.driver.checks)
			}
			f.projects = append(f.projects, other)
			f.refresh("side", mine("demo", 4, 5)...)
			f.passes(11)
			if f.driver.checks != 1 {
				t.Errorf("the agent was checked %d times within a minute, want 1", f.driver.checks)
			}
			f.refresh("side", mine("demo", 4, 5)...)
			f.passes(12)
			if f.driver.checks != 2 {
				t.Errorf("the agent was checked %d times within two minutes, want 2", f.driver.checks)
			}
			f.wantTaken(0)
			f.wantTickets("the agent can't run")
			var un *AgentUnavailableError
			if len(f.starts) != 2 || !errors.As(f.starts[0].Err, &un) {
				t.Errorf("told of %+v, want two refusals", f.starts)
			}

			f.driver.status = readyClaude
			f.refresh("side", mine("demo", 4, 5)...)
			f.passes(13)
			f.wantTickets("the agent can run", 1, 4)
		})
	}
}

// TestWorkflowsShareTheCheckOfAnAgentThatCantRun: two workflows with a free
// slot from the first pass, on one agent not yet known to be down, check it
// once a minute between them, and one refusal is told for each check.
func TestWorkflowsShareTheCheckOfAnAgentThatCantRun(t *testing.T) {
	f := newSchedFixture(t, 1)
	side := f.project
	side.Name, side.Workflow = "side", shipWorkflow(1)
	side.Workflow.Name = "other"
	f.projects = append(f.projects, side)
	passes := func(n int) {
		for range n {
			f.refresh("side", mine("demo", 4, 5)...)
			f.passes(1)
		}
	}
	want := func(when string, n int) {
		t.Helper()
		if f.driver.checks != n || len(f.starts) != n {
			t.Errorf("%s: %d checks and %d refusals told, want %d of each", when, f.driver.checks, len(f.starts), n)
		}
	}
	f.driver.status = agent.AgentStatus{}
	passes(1)
	want("the first pass", 1)
	passes(11)
	want("within a minute", 1)
	passes(12)
	want("within two minutes", 2)
	f.wantTaken(0)

	f.driver.status = readyClaude
	passes(14)
	f.wantTickets("the agent can run", 1, 4)
}

// TestOneStartPerAgentAtATime: while a start on an agent is under way, no
// other workflow starts on it, so a start that got past its check can't clear
// what a later one found. A workflow on another agent goes on.
func TestOneStartPerAgentAtATime(t *testing.T) {
	goOn := make(chan struct{})
	began := make(chan string, 3)
	s := &Scheduler{Dispatch: func(_ context.Context, r DispatchRequest) (Dispatched, error) {
		began <- r.Project.Name
		<-goOn
		return Dispatched{}, nil
	}}
	begin := func(name, agentName string) {
		p := schedProject(name, shipWorkflow(1), name)
		p.Workflow.Name, p.Agent = name, agentName
		s.begin(ctx, DispatchRequest{Project: p})
	}
	begin("first", "claude")
	begin("second", "claude")
	begin("third", "codex")
	got := []string{<-began, <-began}
	slices.Sort(got)
	close(goOn)
	s.wg.Wait()
	if len(began) != 0 || !slices.Equal(got, []string{"first", "third"}) {
		t.Errorf("started %v and %d more, want only first and third", got, len(began))
	}
	begin("second", "claude")
	s.wg.Wait()
	if len(began) != 1 {
		t.Error("the second didn't start once the first had ended")
	}
}

func TestSchedulerReadsTheLoginOnce(t *testing.T) {
	f := newSchedFixture(t, 1)
	f.login.err = errors.New("gh is offline")
	if err := f.s.Pass(ctx, f.current); err == nil || !strings.Contains(err.Error(), "gh is offline") {
		t.Errorf("Pass: %v, want the login's error", err)
	}
	f.login.err = nil
	f.passes(11)
	if f.login.reads != 1 {
		t.Errorf("the login was read %d times within a minute of the failure, want 1", f.login.reads)
	}
	f.wantTickets("no login")
	f.passes(5)
	if f.login.reads != 2 {
		t.Errorf("the login was read %d times, want 2", f.login.reads)
	}
	f.wantTickets("with a login", 1)

	// A config with no workflow that starts sessions never asks.
	quiet := &fakeLogin{}
	s := &Scheduler{Store: f.st, Login: quiet}
	if err := s.Pass(ctx, func() []config.Project {
		return []config.Project{schedProject("web", config.DefaultWorkflow(), "web")}
	}); err != nil || quiet.reads != 0 {
		t.Errorf("Pass without auto_start: %v, and the login was read %d times", err, quiet.reads)
	}
}

// TestOneSessionPerTicket: a dispatch by hand and one by the scheduler of one
// ticket, at the same moment, make one session, whichever comes first.
func TestOneSessionPerTicket(t *testing.T) {
	f := newSchedFixture(t, 5)
	for n := 1; n <= 5; n++ {
		var hand error
		begin := make(chan struct{})
		var wg sync.WaitGroup
		wg.Go(func() {
			<-begin
			_, hand = f.d.Dispatch(ctx, DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: n}})
		})
		// What a pass does once it has chosen the ticket.
		reqs := nextStarts(scheduleFacts{projects: f.projects, login: "dev", now: t0,
			backlogs: map[string]store.TicketSet{"demo": fresh(mine("demo", n)...)}})
		if len(reqs) != 1 {
			t.Fatalf("ticket %d: chose %v", n, reqs)
		}
		wg.Go(func() {
			<-begin
			f.s.begin(ctx, reqs[0])
		})
		close(begin)
		wg.Wait()
		f.s.wg.Wait()
		if hand != nil && !errors.Is(hand, ErrHasSession) {
			t.Errorf("ticket %d: the dispatch by hand failed: %v", n, hand)
		}
	}
	f.wantTickets("after the races", 1, 2, 3, 4, 5)
	for _, st := range f.starts {
		if st.Err != nil && !errors.Is(st.Err, ErrHasSession) && !errors.Is(st.Err, ErrTaken) {
			t.Errorf("the scheduler's start of %s failed: %v", st.Ticket, st.Err)
		}
	}
}

// TestADispatchWaitsForAnotherOfItsTicket: the second dispatch of a ticket
// waits while the first makes its worktree, and is then refused; its own time
// may run out before.
func TestADispatchWaitsForAnotherOfItsTicket(t *testing.T) {
	f := newSchedFixture(t, 1)
	creating, goOn := make(chan struct{}), make(chan struct{})
	f.ws.onCreate = func(string) { close(creating); <-goOn }
	if err := f.s.Pass(ctx, f.current); err != nil {
		t.Fatal(err)
	}
	<-creating
	req := DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 1}}
	short, cancel := context.WithTimeout(ctx, 20*time.Millisecond)
	defer cancel()
	if _, err := f.d.Dispatch(short, req); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("Dispatch whose time ran out: %v", err)
	}
	refused := make(chan error, 1)
	go func() { _, err := f.d.Dispatch(ctx, req); refused <- err }()
	// A pass meanwhile starts nothing: the workflow's start is under way.
	if err := f.s.Pass(ctx, f.current); err != nil {
		t.Fatal(err)
	}
	close(goOn)
	if err := <-refused; !errors.Is(err, ErrHasSession) {
		t.Errorf("the second Dispatch: %v, want ErrHasSession", err)
	}
	f.s.wg.Wait()
	f.wantTickets("one start", 1)
}

// TestDispatchByAWorkflowRefusesATakenTicket: also one whose session is gone,
// or that was dispatched in another project. The developer may dispatch it.
func TestDispatchByAWorkflowRefusesATakenTicket(t *testing.T) {
	f := newSchedFixture(t, 1)
	for n, project := range map[int]string{1: "demo", 2: "side"} {
		if _, err := f.st.TakeTicket(ctx, store.TakenTicket{Project: project, Repo: "Acme/Demo", Number: n}); err != nil {
			t.Fatal(err)
		}
		req := DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: n}, Origin: store.OriginWorkflow}
		if _, err := f.d.Dispatch(ctx, req); !errors.Is(err, ErrTaken) {
			t.Errorf("a workflow's dispatch of ticket %d: %v, want ErrTaken", n, err)
		}
		f.nothingMade()
	}
	s := f.dispatch(DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 1}}).Session
	if s.Origin != store.OriginFocus || s.Workflow != "" {
		t.Errorf("by hand: origin %q, workflow %q", s.Origin, s.Workflow)
	}
	if _, err := f.d.Dispatch(ctx, DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 3}, Origin: "outside"}); err == nil {
		t.Error("a dispatch with an unknown origin went ahead")
	}
}

func TestNoStartOnceTheSchedulerEnds(t *testing.T) {
	ended, cancel := context.WithCancel(ctx)
	cancel()
	for name, pass := range map[string]func(f *schedFixture) error{
		"its context ended": func(f *schedFixture) error { return f.s.Pass(ended, f.current) },
		"stopped":           func(f *schedFixture) error { f.s.Stop(); return f.s.Pass(ctx, f.current) },
	} {
		t.Run(name, func(t *testing.T) {
			f := newSchedFixture(t, 1)
			if err := pass(f); err != nil {
				t.Fatal(err)
			}
			f.s.wg.Wait()
			f.wantTickets("after the end")
			f.wantTaken(0)
		})
	}
	t.Run("its context ends while it decides", func(t *testing.T) {
		f := newSchedFixture(t, 1)
		c, cancel := context.WithCancel(ctx)
		defer cancel()
		f.s.begin(c, DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 1}, Origin: store.OriginWorkflow})
		cancel()
		f.s.wg.Wait() // else the second would wait for the first anyway
		f.s.begin(c, DispatchRequest{Project: f.project, Ticket: tracker.TicketID{Repo: "acme/demo", Number: 2}, Origin: store.OriginWorkflow})
		f.s.wg.Wait()
		f.wantTickets("only what was under way", 1)
	})
}

// TestSchedulerStop: a start under way gets a moment to finish, and is then
// cancelled; Stop returns even when that doesn't end it.
func TestSchedulerStop(t *testing.T) {
	const limit = 2 * time.Second
	stopIn := func(t *testing.T, s *Scheduler) time.Duration {
		began := time.Now()
		s.Stop()
		took := time.Since(began)
		if took > limit+5*time.Second {
			t.Errorf("Stop took %s, with a limit of %s", took, limit)
		}
		return took
	}
	setUp := func(t *testing.T, grace time.Duration, dispatch func(c context.Context) error) (*Scheduler, chan error) {
		got := make(chan error, 1)
		under := make(chan struct{})
		s := &Scheduler{grace: grace, stopLimit: limit, Started: func(st WorkflowStart) { got <- st.Err },
			Dispatch: func(c context.Context, _ DispatchRequest) (Dispatched, error) {
				close(under)
				return Dispatched{}, dispatch(c)
			}}
		s.begin(ctx, DispatchRequest{Project: schedProject("web", shipWorkflow(1), "web")})
		<-under
		return s, got
	}
	t.Run("one that finishes in time", func(t *testing.T) {
		s, got := setUp(t, time.Minute, func(c context.Context) error {
			time.Sleep(50 * time.Millisecond)
			return c.Err()
		})
		stopIn(t, s)
		select {
		case err := <-got:
			if err != nil {
				t.Errorf("the start was cancelled: %v", err)
			}
		default:
			t.Error("Stop returned before the start had finished")
		}
	})
	t.Run("one that takes too long", func(t *testing.T) {
		s, got := setUp(t, 20*time.Millisecond, func(c context.Context) error { <-c.Done(); return c.Err() })
		stopIn(t, s)
		select {
		case err := <-got:
			if !errors.Is(err, context.Canceled) {
				t.Errorf("the start ended with %v, want it cancelled", err)
			}
		default:
			t.Error("Stop returned before the cancelled start had ended")
		}
	})
	t.Run("one that can't be cancelled", func(t *testing.T) {
		goOn := make(chan struct{})
		s, got := setUp(t, 20*time.Millisecond, func(context.Context) error { <-goOn; return nil })
		if took := stopIn(t, s); took < limit {
			t.Errorf("Stop returned after %s, before its limit of %s", took, limit)
		}
		s.Stop() // a second one waits too, and must not panic
		close(goOn)
		<-got
	})
	if StartGrace >= SchedulerStopLimit {
		t.Error("a cancelled start gets no time to end")
	}
}
