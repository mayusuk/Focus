package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"strings"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// Workflow starts (US14, FR-035, plan.md K16; Phase 4 plan decisions 13 to 17
// and 21). A workflow with auto_start takes the developer's own tickets, one
// after another, within its limit, while Focus is open.

// The scheduler's timings.
const (
	// SchedulerRetry is how long a workflow waits after a start that failed,
	// and how long until an agent that couldn't run, or a login that couldn't
	// be read, is tried again.
	SchedulerRetry = time.Minute
	// BacklogMaxAge is how old a backlog may be for a workflow to take a
	// ticket from it. Tickets are listed every TicketsEvery, so this allows
	// for a few lists missed, but not for last week's, as when Focus opens.
	BacklogMaxAge = 5 * time.Minute
	// WorkflowStartTimeout bounds one start, as the TUI bounds a dispatch.
	WorkflowStartTimeout = 2 * time.Minute
	// StartGrace is how long a start under way may go on once the scheduler
	// is to end; it is cancelled then.
	StartGrace = 4 * time.Second
	// SchedulerStopLimit is the longest Stop takes.
	SchedulerStopLimit = 5 * time.Second
)

// LoginReader tells who the developer is: ghcli.Client.
type LoginReader interface {
	// Login is the developer's login at the tracker.
	Login(ctx context.Context) (string, error)
}

// WorkflowStart is what came of a session a workflow started, or tried to.
type WorkflowStart struct {
	Project  string
	Workflow string
	Ticket   tracker.TicketID
	// Dispatched is what the dispatch made, a Failed session included.
	Dispatched Dispatched
	// Err is why the agent didn't start, nil when it did.
	Err error
}

// Scheduler starts sessions for the workflows with auto_start. Each Pass
// decides what to start now and starts it in the background, so whoever runs
// the passes sets their pace. It has no pass of its own.
type Scheduler struct {
	Store *store.Store
	// Dispatch starts a ticket: Dispatcher.Dispatch.
	Dispatch func(context.Context, DispatchRequest) (Dispatched, error)
	// Login says whose tickets a workflow may take. It is asked once, and
	// again after a failure.
	Login LoginReader
	// Started hears of each start when it has ended, from its goroutine. Nil
	// doesn't.
	Started func(WorkflowStart)
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	// passing lets one Pass run at a time. It guards loginRetry.
	passing    sync.Mutex
	loginRetry time.Time

	// mu guards the rest. It is never held during a call, so State is quick.
	mu sync.Mutex
	// login is the developer's login once it is read, and loginErr why the
	// last read failed.
	login    string
	loginErr error
	// starting are the workflows with a start under way, each with its agent,
	// and waiting those that wait after a failed one.
	starting map[string]string
	waiting  map[string]hold
	// lost is each project's last start that failed without a session, by the
	// project's name, until a pass sees a session for its ticket.
	lost map[string]StartFailure
	// down are the agents that couldn't run when last tried.
	down map[string]hold
	// quit is closed by Stop.
	quit    chan struct{}
	stopped bool
	wg      sync.WaitGroup

	// grace and stopLimit replace StartGrace and SchedulerStopLimit in tests.
	grace, stopLimit time.Duration
}

// hold keeps a workflow or an agent from being tried until a time, with the
// failure behind it.
type hold struct {
	until time.Time
	why   StartFailure
}

func (s *Scheduler) now() time.Time {
	if s.Now == nil {
		return time.Now()
	}
	return s.Now()
}

// Pass starts what the projects' workflows may start now, with at most one
// start under way for each workflow and for each agent, and returns without
// waiting for the starts. It reads the developer's login when it has none yet,
// which can take as long as a call to GitHub, so it asks for the current
// projects again after that: a workflow turned off meanwhile starts nothing.
// Once ctx ends or Stop is called no start begins, and one under way has
// StartGrace to finish.
//
// Its error is why it couldn't decide, such as a login that can't be read.
// Starts that fail go to Started.
func (s *Scheduler) Pass(ctx context.Context, current func() []config.Project) error {
	s.passing.Lock()
	defer s.passing.Unlock()
	if ctx.Err() != nil || !anyAutoStart(current()) {
		return nil
	}
	login, err := s.readLogin(ctx)
	if err != nil {
		return err
	}
	if login == "" {
		return nil // it failed a moment ago
	}
	projects := current()

	// What is under way is read before the store: a start that ends in
	// between is either still counted as under way, or in the store.
	in := scheduleFacts{projects: projects, login: login, now: s.now()}
	in.held, in.down = s.holds(in.now)
	if in.sessions, err = s.Store.ActiveSessions(ctx); err != nil {
		return err
	}
	s.forgetLost(in.sessions)
	if in.taken, err = s.Store.TakenTickets(ctx); err != nil {
		return err
	}
	in.backlogs = map[string]store.TicketSet{}
	for _, p := range projects {
		if !autoStarts(p) {
			continue
		}
		if in.backlogs[p.Name], err = s.Store.Backlog(ctx, p.Name); err != nil {
			return err
		}
	}
	for _, req := range nextStarts(in) {
		s.begin(ctx, req)
	}
	return nil
}

// Stop ends the scheduler for good: no start begins any more, and one under
// way gets StartGrace to finish before it is cancelled, as when a dispatch's
// time runs out. Stop returns once all have ended, or after
// SchedulerStopLimit.
func (s *Scheduler) Stop() {
	s.mu.Lock()
	s.init()
	if !s.stopped {
		s.stopped = true
		close(s.quit)
	}
	s.mu.Unlock()

	ended := make(chan struct{})
	go func() {
		s.wg.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(orDefault(s.stopLimit, SchedulerStopLimit)):
	}
}

func orDefault(d, def time.Duration) time.Duration {
	if d > 0 {
		return d
	}
	return def
}

// init makes the maps and the channel. The caller holds s.mu.
func (s *Scheduler) init() {
	if s.quit == nil {
		s.quit = make(chan struct{})
		s.starting, s.waiting, s.down = map[string]string{}, map[string]hold{}, map[string]hold{}
		s.lost = map[string]StartFailure{}
	}
}

// State is what the scheduler knows now. It never waits for a Pass or a start.
func (s *Scheduler) State() SchedulerState {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := SchedulerState{Login: s.login, LoginErr: s.loginErr, Down: map[string]error{},
		Waiting: map[string]StartFailure{}, Lost: maps.Clone(s.lost)}
	// An agent stays down until a start on it gets past its check: nothing
	// else says that it can run again.
	for name, h := range s.down {
		out.Down[name] = h.why.Err
	}
	now := s.now()
	for wf, h := range s.waiting {
		if now.Before(h.until) {
			out.Waiting[wf] = h.why
		}
	}
	return out
}

// readLogin returns the developer's login, which it reads unless it is known.
// It returns none when a read failed less than SchedulerRetry ago. The caller
// holds s.passing.
func (s *Scheduler) readLogin(ctx context.Context) (string, error) {
	s.mu.Lock()
	known := s.login
	s.mu.Unlock()
	if known != "" || s.now().Before(s.loginRetry) {
		return known, nil
	}
	login, err := s.Login.Login(ctx)
	if err == nil && login == "" {
		err = errors.New("it is empty")
	}
	if err != nil {
		login = ""
	}
	s.mu.Lock()
	s.login, s.loginErr = login, err
	s.mu.Unlock()
	if err != nil {
		s.loginRetry = s.now().Add(SchedulerRetry)
		return "", fmt.Errorf("read your login, so no workflow starts a session: %w", err)
	}
	return login, nil
}

// forgetLost drops the lost starts whose tickets have one of sessions: the
// developer dispatched them since. Archiving or removing that session later
// doesn't bring the old failure back.
func (s *Scheduler) forgetLost(sessions []store.Session) {
	have := goneTickets(sessions, nil)
	s.mu.Lock()
	defer s.mu.Unlock()
	maps.DeleteFunc(s.lost, func(_ string, f StartFailure) bool {
		return have[foldTicket(f.Ticket.Repo, f.Ticket.Number)]
	})
}

// holds are the workflows that start nothing at now, since a start is under
// way or one just failed, and the agents not to try at now.
func (s *Scheduler) holds(now time.Time) (held, down map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	held, down = map[string]bool{}, map[string]bool{}
	for wf := range s.starting {
		held[wf] = true
	}
	for wf, h := range s.waiting {
		if now.Before(h.until) {
			held[wf] = true
		}
	}
	for name, h := range s.down {
		if now.Before(h.until) {
			down[name] = true
		}
	}
	return held, down
}

// begin starts req in the background, unless the scheduler is to end or
// another start on the same agent is under way. That one may find that the
// agent can't run, and several at once would each check it and each report it;
// a later pass starts what waits here.
func (s *Scheduler) begin(ctx context.Context, req DispatchRequest) {
	workflow, agent := req.Project.Workflow.Name, projectAgent(req.Project)
	s.mu.Lock()
	defer s.mu.Unlock()
	s.init()
	if s.stopped || ctx.Err() != nil {
		return
	}
	for _, busy := range s.starting {
		if busy == agent {
			return
		}
	}
	// The pass read this before it read the store; a start may have ended since.
	if s.now().Before(s.down[agent].until) {
		return
	}
	s.starting[workflow] = agent
	s.wg.Go(func() {
		run, cancel := context.WithTimeout(context.WithoutCancel(ctx), WorkflowStartTimeout)
		defer cancel()
		go s.cancelAfterGrace(ctx, run, cancel)

		out, err := s.Dispatch(run, req)
		s.ended(req, out, err)
		if s.Started != nil {
			s.Started(WorkflowStart{Project: req.Project.Name, Workflow: workflow, Ticket: req.Ticket, Dispatched: out, Err: err})
		}
	})
}

// cancelAfterGrace cancels a start that hasn't ended, as run tells, StartGrace
// after ctx ended or Stop was called.
func (s *Scheduler) cancelAfterGrace(ctx, run context.Context, cancel context.CancelFunc) {
	select {
	case <-run.Done():
		return
	case <-ctx.Done():
	case <-s.quit:
	}
	select {
	case <-run.Done():
	case <-time.After(orDefault(s.grace, StartGrace)):
		cancel()
	}
}

// ended records how the start of req ended.
func (s *Scheduler) ended(req DispatchRequest, out Dispatched, err error) {
	workflow, agent := req.Project.Workflow.Name, projectAgent(req.Project)
	failure := StartFailure{Project: req.Project.Name, Ticket: req.Ticket, Err: err}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.starting, workflow)
	retry := hold{until: s.now().Add(SchedulerRetry), why: failure}
	switch {
	case AgentCantRun(err):
		s.down[agent] = retry
		return
	case errors.Is(err, ErrHasSession), errors.Is(err, ErrTaken):
		// The developer was quicker; the next pass takes the next ticket. The
		// agent was found fit before that.
	case err != nil:
		// Without the wait, a fault such as no network would use up a ticket
		// at every pass.
		s.waiting[workflow] = retry
		if out.Session.ID == "" {
			s.lost[req.Project.Name] = failure
		}
	}
	delete(s.down, agent)
}

// AgentCantRun reports whether a start failed with err because its agent can't
// run or couldn't be checked. That uses up no ticket, and the workflow tries
// again every SchedulerRetry.
func AgentCantRun(err error) bool {
	var check *agentCheckError
	var unavailable *AgentUnavailableError
	return errors.As(err, &check) || errors.As(err, &unavailable)
}

// scheduleFacts is all that nextStarts decides from.
type scheduleFacts struct {
	projects []config.Project
	// sessions are every project's unarchived sessions.
	sessions []store.Session
	// backlogs are the backlogs by project name; a project without one has
	// never been refreshed.
	backlogs map[string]store.TicketSet
	taken    []store.TakenTicket
	login    string
	now      time.Time
	// held are the workflows that start nothing now, and down the agents that
	// can't run, by name.
	held, down map[string]bool
}

// nextStarts chooses what to start now: for each workflow with auto_start
// that isn't held and has a slot free, the first ticket in backlog order that
// the developer created and that nobody has taken. A workflow that several
// projects share goes through them in the config's order. It is a pure
// function.
func nextStarts(in scheduleFacts) []DispatchRequest {
	if in.login == "" {
		return nil
	}
	used := map[string]int{} // slots, by workflow
	for _, s := range in.sessions {
		if holdsSlot(s) {
			used[s.Workflow]++
		}
	}
	gone := goneTickets(in.sessions, in.taken)

	var out []DispatchRequest
	chosen := map[string]bool{}
	for _, p := range in.projects {
		if !autoStarts(p) {
			continue
		}
		wf := p.Workflow
		if chosen[wf.Name] || in.held[wf.Name] || used[wf.Name] >= wf.MaxSessions || in.down[projectAgent(p)] {
			continue
		}
		set := in.backlogs[p.Name]
		if !freshBacklog(set, in.now) {
			continue
		}
		if t, ok := nextTicket(p, set, in.login, gone); ok {
			gone[foldTicket(t.Repo, t.Number)], chosen[wf.Name] = true, true
			out = append(out, DispatchRequest{Project: p, Origin: store.OriginWorkflow, Ticket: t})
		}
	}
	return out
}

// goneTickets are the tickets no workflow takes, by foldTicket: those with a
// session, and those dispatched before.
func goneTickets(sessions []store.Session, taken []store.TakenTicket) map[tracker.TicketID]bool {
	gone := map[tracker.TicketID]bool{}
	for _, s := range sessions {
		gone[foldTicket(s.TicketRepoName(), s.TicketNumber)] = true
	}
	for _, t := range taken {
		gone[foldTicket(t.Repo, t.Number)] = true
	}
	return gone
}

// freshBacklog reports whether a workflow may take a ticket from the backlog
// set: its last refresh worked, and is at most BacklogMaxAge old.
func freshBacklog(set store.TicketSet, now time.Time) bool {
	return set.Error == "" && !set.FetchedAt.IsZero() && now.Sub(set.FetchedAt) <= BacklogMaxAge
}

// nextTicket is the first ticket of project p's backlog that login created and
// that isn't gone.
func nextTicket(p config.Project, set store.TicketSet, login string, gone map[tracker.TicketID]bool) (tracker.TicketID, bool) {
	for _, t := range set.Tickets {
		if strings.EqualFold(t.Author, login) && !gone[foldTicket(t.Repo, t.Number)] && hasRepo(p, t.Repo) {
			return tracker.TicketID{Repo: t.Repo, Number: t.Number}, true
		}
	}
	return tracker.TicketID{}, false
}

// holdsSlot reports whether session s counts toward the limit of the workflow
// that started it (Phase 4 plan decision 13). A Failed one does: an agent that
// fails at launch would otherwise run through the whole backlog. So does one
// with no state yet, whose agent is only starting.
func holdsSlot(s store.Session) bool {
	if s.Origin != store.OriginWorkflow || s.Archived {
		return false
	}
	st, ok := ParseStatus(s.State, s.Reason)
	if !ok {
		return true
	}
	switch st.State {
	case rules.ReadyForReview, rules.Stopped, rules.Done:
		return false
	}
	return true
}

func autoStarts(p config.Project) bool { return p.Workflow != nil && p.Workflow.AutoStart }

func anyAutoStart(projects []config.Project) bool {
	for _, p := range projects {
		if autoStarts(p) {
			return true
		}
	}
	return false
}

// foldTicket names a ticket so that the same one always compares equal:
// GitHub's repo names have no letter case.
func foldTicket(repo string, number int) tracker.TicketID {
	return tracker.TicketID{Repo: strings.ToLower(repo), Number: number}
}

// hasRepo reports whether a session of project p can work in repo, a ticket's
// own. The backlog may still have tickets of a repo the config just dropped.
func hasRepo(p config.Project, repo string) bool {
	_, err := dispatchRepos(p, DispatchRequest{Ticket: tracker.TicketID{Repo: repo}})
	return err == nil
}
