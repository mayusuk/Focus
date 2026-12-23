package core

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// How often the poller asks, and how long it waits (the core-polling task).
const (
	// TicketsEvery is how often each project's tickets are listed.
	TicketsEvery = 60 * time.Second
	// PRsEvery is how often each session's pull request is read.
	PRsEvery = 30 * time.Second
	// TimeEvery is how often sessions in a prompt's mid-turn window are
	// recomputed, so they leave Working on time.
	TimeEvery = 5 * time.Second
	// MaxBackoff caps the wait after GitHub's rate limit, which doubles on
	// each rate-limited pass.
	MaxBackoff = 10 * time.Minute
	// OutsideEvery is how often Focus looks for outside sessions to assign to
	// a project. A look with nothing new reads only the change counter.
	OutsideEvery = time.Second
	// PollTimeout bounds each tracker or code host call.
	PollTimeout = 30 * time.Second
)

// PaneExit is how a session's pane ended, as the session host reports it:
// tmux's exit status or signal, or Lost when the pane is gone altogether,
// as after a restart, which counts as a clean exit (plan.md, Fact table).
type PaneExit struct {
	Status *int
	Signal string
	Lost   bool
}

// Panes tells whether a session's agent still runs: SessionHost.Exit
// (plan.md, Interfaces), narrowed to the tmux target a session stores.
type Panes interface {
	// Exit returns nil while the pane runs.
	Exit(target string) (*PaneExit, error)
}

// Intervals overrides the poller's timings; a zero field takes its
// default. Tests shorten them.
type Intervals struct {
	Tickets, PRs, Time, Outside, MaxBackoff, Timeout time.Duration
}

// Poller polls GitHub, and the clock, while the TUI runs (plan.md K3): the
// TUI starts it and stops it, and it never blocks a keypress, since it runs
// in its own goroutines and talks to the TUI only through the store.
//
//   - Tickets: every TicketsEvery, and at once on Refresh, each project's
//     list goes into the store in one replace; a failed list keeps the last
//     one, marked stale with its error. A session's ticket, or one an
//     outside session is linked to, that left the list is read once with Tracker.Get and kept off-list, so its row
//     shows the ticket closed (US2.7).
//   - Pull requests: every PRsEvery, each unarchived session's branch. A
//     change is stored and its sessions recomputed, so a merge makes them
//     Done (rule 3) and a new PR gives the pr finish signal (US2.6).
//   - Time: every TimeEvery, the sessions in a prompt's mid-turn window are
//     recomputed, so they leave Working on time, and so are those in a wait
//     nobody has dealt with, such as one whose finish check never ended.
//     Outside sessions whose agent's process is gone lose their rows.
//   - Outside sessions: every OutsideEvery, and at once on SetProjects, each
//     is assigned to the project whose repository it works in.
//   - Start-up: before the loops, every session not Done has its pane
//     checked; one lost or dead with no exit recorded gets one, and every
//     session is recomputed (US2.9, FR-016).
//
// GitHub's rate limit makes a loop wait twice as long each time, up to
// MaxBackoff; every failure is stored as stale, and none stops the poller.
type Poller struct {
	Store   *store.Store
	Drivers Drivers
	Tracker tracker.Tracker
	Host    codehost.CodeHost
	// Projects are the projects whose tickets are listed. Once the poller
	// has started, only SetProjects changes them.
	Projects []config.Project
	// Configured says that Projects come from a config that loaded. Until then
	// the outside sessions stay in the projects they are in. SetProjects sets
	// it.
	Configured bool
	// Processes tells whether the outside sessions' agents still run; nil
	// skips the check.
	Processes ProcessReader
	// Panes checks the sessions' panes at start-up; nil skips the check.
	Panes Panes
	// Signals are the finish signals checked when the start-up check finds
	// a clean exit, as focus hook checks them on pane-died.
	Signals map[config.Finish]FinishSignal
	// Capture returns a dead pane's last lines, for a crash found at
	// start-up. Nil leaves the output out.
	Capture func(target string, lines int) (string, error)
	// Alerts notifies the developer about a new wait a pass finds, such as
	// an agent that hasn't been heard from; nil doesn't.
	Alerts *Alerts
	// Now is the clock; time.Now when nil.
	Now   func() time.Time
	Every Intervals
	// Errors gets each error a pass ends with, from the poller's
	// goroutines, for the log. Nil drops them.
	Errors func(error)
	// Passed is called after each pass over the tickets and each over the
	// time, when a workflow may have a ticket to take or a slot free. It runs
	// on the poller's goroutines, so it must not wait. Nil does nothing.
	Passed func()

	// mu guards Projects, Configured, projectsSet, cancel, refresh and
	// reassign.
	mu     sync.Mutex
	cancel context.CancelFunc
	// refresh asks for a ticket pass, and reassign for one over the outside
	// sessions.
	refresh, reassign chan struct{}
	// projectsSet counts the calls of SetProjects.
	projectsSet int
	wg          sync.WaitGroup

	// inWindow are the sessions the last time pass found in a prompt's
	// mid-turn window; only the time loop uses it.
	inWindow map[string]bool
	// processErr is the last time pass's failure to read processes; only the
	// time loop uses it.
	processErr string
	// assigned is what the last good pass over the outside sessions went by;
	// only that loop uses it.
	assigned *assignedFrom
}

// Start starts polling in the background, with the start-up check first,
// and returns at once. It fails when the poller is already running.
func (p *Poller) Start(ctx context.Context) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.cancel != nil {
		return errors.New("core: the poller is already running")
	}
	ctx, cancel := context.WithCancel(ctx)
	p.cancel = cancel
	p.refresh, p.reassign = make(chan struct{}, 1), make(chan struct{}, 1)
	refresh, reassign := p.refresh, p.reassign
	p.wg.Add(1)
	go func() {
		defer p.wg.Done()
		p.report(ctx, p.reconcile(ctx))
		if ctx.Err() != nil {
			return
		}
		p.wg.Add(4)
		go p.loop(ctx, p.every().Tickets, refresh, p.thenPassed(p.pollTickets))
		go p.loop(ctx, p.every().PRs, nil, p.pollPRs)
		go p.loop(ctx, p.every().Time, nil, p.thenPassed(p.pollTime))
		go p.loop(ctx, p.every().Outside, reassign, p.assignOutside)
	}()
	return nil
}

// thenPassed is pass followed by Passed, whether or not pass failed.
func (p *Poller) thenPassed(pass func(context.Context) error) func(context.Context) error {
	if p.Passed == nil {
		return pass
	}
	return func(ctx context.Context) error {
		defer p.Passed()
		return pass(ctx)
	}
}

// Stop stops polling and returns once every goroutine has ended. A call
// in flight is cancelled. Stopping a poller that isn't running does
// nothing; a stopped poller can start again.
func (p *Poller) Stop() {
	p.mu.Lock()
	cancel := p.cancel
	p.cancel, p.refresh, p.reassign = nil, nil, nil
	p.mu.Unlock()
	if cancel != nil {
		cancel()
	}
	p.wg.Wait()
}

// Refresh asks for the tickets at once, as the TUI's refresh key does. It
// never blocks; a refresh already asked for and not yet started covers it.
func (p *Poller) Refresh() {
	p.mu.Lock()
	defer p.mu.Unlock()
	kick(p.refresh)
}

// SetProjects changes the projects whose tickets are listed, as when the
// developer edited the config, and lists them at once. The outside sessions
// are assigned to the new ones at once too. A pass that is running
// ends with the projects it started with, and another follows it. Projects
// that are polled as before start no pass. It never blocks, and it works
// whether or not the poller runs.
func (p *Poller) SetProjects(projects []config.Project) {
	p.mu.Lock()
	defer p.mu.Unlock()
	same := slices.EqualFunc(p.Projects, projects, polledAlike)
	p.Projects = slices.Clone(projects)
	p.Configured = true
	p.projectsSet++
	kick(p.reassign)
	if !same {
		kick(p.refresh)
	}
}

// polledAlike reports whether a and b list the same tickets: they have the
// same name, tracker and repos. Polling doesn't use the rest.
func polledAlike(a, b config.Project) bool {
	return a.Name == b.Name && reflect.DeepEqual(a.Tracker, b.Tracker) && slices.Equal(a.Repos, b.Repos)
}

// projects are the projects as they are now, for one pass.
func (p *Poller) projects() []config.Project {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.Projects
}

// kick asks the loop that c belongs to for a pass, now or after the one
// running. A nil c, of a poller that doesn't run, asks nobody. The caller
// holds p.mu.
func kick(c chan<- struct{}) {
	select {
	case c <- struct{}{}:
	default:
	}
}

// loop runs pass at once, then every interval, or at once when kicked,
// until ctx ends. After a rate-limited pass it waits as backoff says.
func (p *Poller) loop(ctx context.Context, interval time.Duration, kick <-chan struct{}, pass func(context.Context) error) {
	defer p.wg.Done()
	b := backoff{base: interval, max: p.every().MaxBackoff}
	t := time.NewTimer(0)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-kick:
		}
		err := pass(ctx)
		if ctx.Err() != nil {
			return
		}
		p.report(ctx, err)
		t.Reset(b.next(err))
	}
}

func (p *Poller) report(ctx context.Context, err error) {
	if err != nil && ctx.Err() == nil && p.Errors != nil {
		p.Errors(err)
	}
}

// backoff is how long a loop waits before its next pass: its interval,
// or after GitHub's rate limit twice the last wait, up to max.
type backoff struct {
	base, max time.Duration
	cur       time.Duration
}

func (b *backoff) next(err error) time.Duration {
	if !rateLimited(err) {
		b.cur = 0
		return b.base
	}
	if b.cur == 0 {
		b.cur = b.base
	}
	b.cur *= 2
	if b.cur > b.max {
		b.cur = b.max
	}
	return b.cur
}

// rateLimited reports whether err is, or holds, GitHub's rate limit.
func rateLimited(err error) bool {
	return err != nil && ghcli.IsKind(err, ghcli.RateLimited)
}

func (p *Poller) every() Intervals {
	e := p.Every
	if e.Tickets <= 0 {
		e.Tickets = TicketsEvery
	}
	if e.PRs <= 0 {
		e.PRs = PRsEvery
	}
	if e.Time <= 0 {
		e.Time = TimeEvery
	}
	if e.Outside <= 0 {
		e.Outside = OutsideEvery
	}
	if e.MaxBackoff <= 0 {
		e.MaxBackoff = MaxBackoff
	}
	if e.Timeout <= 0 {
		e.Timeout = PollTimeout
	}
	return e
}

func (p *Poller) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}
	return p.Now()
}

// pollTickets refreshes every project's tickets. After a rate limit the
// projects left are not asked; they are marked stale with its error.
func (p *Poller) pollTickets(ctx context.Context) error {
	wanted, err := p.wantedTickets(ctx)
	if err != nil {
		return err
	}
	var errs []error
	var limited error
	for _, proj := range p.projects() {
		if limited != nil {
			if err := p.Store.RecordTicketError(ctx, proj.Name, limited.Error(), p.now()); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := p.refreshTickets(ctx, proj, wanted[proj.Name]); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, err)
			if rateLimited(err) {
				limited = err
			}
		}
	}
	return errors.Join(errs...)
}

// ticketKey names a ticket; repos compare without case, as GitHub's do.
type ticketKey struct {
	repo   string
	number int
}

func keyOf(repo string, number int) ticketKey {
	return ticketKey{repo: strings.ToLower(repo), number: number}
}

// wantedTickets are the tickets that sessions' rows show, by project: those of
// the unarchived sessions, then those outside sessions are linked to.
func (p *Poller) wantedTickets(ctx context.Context) (map[string][]tracker.TicketID, error) {
	sessions, err := p.Store.ActiveSessions(ctx)
	if err != nil {
		return nil, err
	}
	outside, err := p.Store.OutsideSessions(ctx)
	if err != nil {
		return nil, err
	}
	out := map[string][]tracker.TicketID{}
	add := func(project, repo string, number int) {
		if repo != "" && number > 0 {
			out[project] = append(out[project], tracker.TicketID{Repo: repo, Number: number})
		}
	}
	for _, s := range sessions {
		// The ticket may be in another repo than the session's worktree.
		add(s.Project, s.TicketRepoName(), s.TicketNumber)
	}
	for _, o := range outside {
		add(o.TicketProject, o.TicketRepo, o.TicketNumber)
	}
	return out, nil
}

// refreshTickets lists one project's tickets and replaces its cached set
// with them, followed by the wanted ones that left the list. A
// failed list keeps the cached set, marked stale with the error.
func (p *Poller) refreshTickets(ctx context.Context, proj config.Project, wanted []tracker.TicketID) error {
	fetched := p.now()
	cctx, cancel := context.WithTimeout(ctx, p.every().Timeout)
	list, err := p.Tracker.List(cctx, proj)
	cancel()
	if err != nil {
		err = fmt.Errorf("list the tickets of %s: %w", proj.Name, err)
		if ctx.Err() != nil {
			return err
		}
		if rerr := p.Store.RecordTicketError(ctx, proj.Name, err.Error(), p.now()); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	old, err := p.Store.Tickets(ctx, proj.Name)
	if err != nil {
		return err
	}
	kept := map[ticketKey]store.Ticket{}
	for _, t := range old.Tickets {
		if t.OffList {
			kept[keyOf(t.Repo, t.Number)] = t
		}
	}

	set := make([]store.Ticket, 0, len(list))
	have := map[ticketKey]bool{}
	for _, t := range list {
		set = append(set, storeTicket(proj.Name, t))
		have[keyOf(t.Repo, t.Number)] = true
	}
	var errs []error
	limited := false
	for _, id := range wanted {
		k := keyOf(id.Repo, id.Number)
		if have[k] {
			continue
		}
		have[k] = true
		// A ticket read as closed since it left the list keeps what it
		// said: one reopened is back on the list. One read as open can
		// still close off the list (it may have left it only because the
		// list is capped), so it is read again on each pass.
		prev, ok := kept[k]
		if ok && !strings.EqualFold(prev.State, ticketOpen) {
			set = append(set, prev)
			continue
		}
		if limited {
			if ok {
				set = append(set, prev)
			}
			continue // read on a later pass
		}
		cctx, cancel := context.WithTimeout(ctx, p.every().Timeout)
		t, err := p.Tracker.Get(cctx, proj, id)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			// Read again on the next pass. A row read before keeps what it
			// said; one never read shows no state till then.
			if ok {
				set = append(set, prev)
			}
			errs = append(errs, fmt.Errorf("read ticket %s#%d of %s: %w", id.Repo, id.Number, proj.Name, err))
			limited = rateLimited(err)
			continue
		}
		st := storeTicket(proj.Name, t)
		st.OffList = true
		set = append(set, st)
	}
	if err := p.Store.ReplaceTickets(ctx, proj.Name, set, fetched); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
}

// ticketOpen is an open ticket's state, as the tracker writes it.
const ticketOpen = "OPEN"

func storeTicket(project string, t tracker.Ticket) store.Ticket {
	return store.Ticket{
		Project: project, Repo: t.Repo, Number: t.Number, Title: t.Title, Body: t.Body, Author: t.Author,
		Labels: t.Labels, Assignees: t.Assignees, State: t.State, URL: t.URL, Created: t.Created,
	}
}

// branchKey names a session's branch in the pull_requests cache.
type branchKey struct{ repo, branch string }

// pollPRs reads the pull request of every unarchived session's branch, once
// per branch, and stores and recomputes on a change. A branch whose cached
// PR merged is not asked again: a merge is final. After a rate limit the
// branches left are not asked; they are marked stale with its error.
func (p *Poller) pollPRs(ctx context.Context) error {
	sessions, err := p.Store.ActiveSessions(ctx)
	if err != nil {
		return err
	}
	var order []branchKey
	ids := map[branchKey][]string{}
	for _, s := range sessions {
		if s.Repo == "" || s.Branch == "" {
			continue
		}
		k := branchKey{s.Repo, s.Branch}
		if ids[k] == nil {
			order = append(order, k)
		}
		ids[k] = append(ids[k], s.ID)
	}
	var errs []error
	var limited error
	for _, k := range order {
		cached, err := p.Store.GetPR(ctx, k.repo, k.branch)
		found := err == nil
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
			continue
		}
		if found && cached.Error == "" && (cached.Merged || cached.State == string(codehost.Merged)) {
			continue
		}
		if limited != nil {
			if err := p.Store.RecordPRError(ctx, k.repo, k.branch, limited.Error(), p.now()); err != nil {
				errs = append(errs, err)
			}
			continue
		}
		if err := p.pollPR(ctx, k, cached, found, ids[k]); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, err)
			if rateLimited(err) {
				limited = err
			}
		}
	}
	return errors.Join(errs...)
}

// pollPR reads one branch's pull request. A change from the cached one is
// stored, and the branch's sessions recomputed; a failure is recorded
// against the branch, keeping what was cached.
func (p *Poller) pollPR(ctx context.Context, k branchKey, cached store.PullRequest, found bool, sessions []string) error {
	repo, err := githubRepo(k.repo)
	if err != nil {
		return err
	}
	cctx, cancel := context.WithTimeout(ctx, p.every().Timeout)
	pr, err := p.Host.PRForBranch(cctx, repo, k.branch)
	cancel()
	if err != nil {
		err = fmt.Errorf("read the pull request of %s %s: %w", k.repo, k.branch, err)
		if ctx.Err() != nil {
			return err
		}
		if rerr := p.Store.RecordPRError(ctx, k.repo, k.branch, err.Error(), p.now()); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
	at := p.now()
	if pr != nil && !pr.FetchedAt.IsZero() {
		at = pr.FetchedAt
	}
	row, err := cachedPR(k.repo, k.branch, pr, at)
	if err != nil {
		return err
	}
	if !prChanged(cached, found, row) {
		return nil
	}
	if err := savePR(ctx, p.Store, k.repo, k.branch, pr, at, sessions...); err != nil {
		return err
	}
	var errs []error
	for _, id := range sessions {
		if err := p.recompute(ctx, id, p.now()); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// RefreshPR reads one branch's pull request now, as the Diff view does when
// it opens (US4.2): a change is stored and the branch's unarchived sessions
// recomputed, as a poll pass does, and a failure is recorded against the
// branch, keeping what was cached, and returned. It needs only the Store,
// the Host and the Drivers, so it works whether or not the poller runs.
func (p *Poller) RefreshPR(ctx context.Context, repo, branch string) error {
	if p.Host == nil {
		return errors.New("core: no code host to read the pull request from")
	}
	if repo == "" || branch == "" {
		return errors.New("core: a pull request needs a repo and a branch")
	}
	sessions, err := p.Store.ActiveSessions(ctx)
	if err != nil {
		return err
	}
	k := branchKey{repo, branch}
	var ids []string
	for _, s := range sessions {
		if s.Repo == repo && s.Branch == branch {
			ids = append(ids, s.ID)
		}
	}
	cached, err := p.Store.GetPR(ctx, repo, branch)
	found := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return err
	}
	return p.pollPR(ctx, k, cached, found, ids)
}

// prChanged reports whether row, as just fetched, says something the
// cached row doesn't: a new PR, a merge, a draft made ready, a new head, new
// checks or review.
// A cached failure always counts, so the fetch clears it, which also
// settles a session left at Blocked: unclear by a failed pr check.
func prChanged(cached store.PullRequest, found bool, row store.PullRequest) bool {
	if !found {
		return row.Number != 0
	}
	if cached.Error != "" {
		return true
	}
	return cached.Number != row.Number || cached.URL != row.URL || cached.State != row.State || cached.Draft != row.Draft ||
		cached.HeadSHA != row.HeadSHA || cached.Merged != row.Merged || cached.ReviewState != row.ReviewState ||
		!bytes.Equal(checksJSON(cached.Checks), checksJSON(row.Checks))
}

func checksJSON(b []byte) []byte {
	if b = bytes.TrimSpace(b); len(b) == 0 {
		return []byte("null")
	}
	return b
}

// pollTime recomputes every Working session in a prompt's mid-turn window,
// and those the last pass found there, so a session whose window just
// closed (or closed while the machine slept) leaves Working. With Alerts, it
// also recomputes the sessions in a wait nobody has dealt with, such as one
// whose hook was killed during the finish check, so they notify. Then it drops
// the outside sessions that ended without a word, and last notifies about the
// waits of the others that nobody has dealt with. The drop comes first so that
// nobody is notified about a session whose agent is gone.
func (p *Poller) pollTime(ctx context.Context) error {
	return errors.Join(p.pollWindows(ctx), p.dropEnded(ctx), p.notifyOutside(ctx))
}

func (p *Poller) pollWindows(ctx context.Context) error {
	sessions, err := p.Store.ActiveSessions(ctx)
	if err != nil {
		return err
	}
	now := p.now()
	inWindow := map[string]bool{}
	due := maps.Clone(p.inWindow)
	if due == nil {
		due = map[string]bool{}
	}
	for _, s := range sessions {
		if s.State == StateName(rules.Working) && !s.PromptMark.At.IsZero() && now.Sub(s.PromptMark.At) < rules.PromptWindow {
			inWindow[s.ID], due[s.ID] = true, true
		}
		if p.Alerts != nil && waitsUnnotified(s) {
			due[s.ID] = true
		}
	}
	p.inWindow = inWindow
	ids := slices.Sorted(maps.Keys(due))
	var errs []error
	for _, id := range ids {
		if err := p.recompute(ctx, id, now); err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

// reconcile is the start-up check (US2.9, FR-016): every unarchived session
// not Done has its pane checked. A pane gone in a restart, or dead with no
// exit recorded since the session's latest prompt, gets its exit recorded
// as focus hook records pane-died: lost is a clean exit, so the session
// shows Stopped, unless its finish signal came. Then every session is
// recomputed; one still running keeps its state.
func (p *Poller) reconcile(ctx context.Context) error {
	sessions, err := p.Store.ActiveSessions(ctx)
	if err != nil {
		return err
	}
	h := &Hook{Store: p.Store, Drivers: p.Drivers, Signals: p.Signals, Capture: p.Capture, Alerts: p.Alerts, Now: p.Now}
	var errs []error
	for _, s := range sessions {
		if s.Done || s.State == StateName(rules.Done) {
			continue
		}
		if err := p.reconcileOne(ctx, h, s); err != nil && !errors.Is(err, store.ErrNotFound) {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			errs = append(errs, fmt.Errorf("check session %s at start-up: %w", s.ID, err))
		}
	}
	return errors.Join(errs...)
}

func (p *Poller) reconcileOne(ctx context.Context, h *Hook, s store.Session) error {
	// A resume between reading the pane and recording its exit would give the
	// new agent the old one's exit.
	defer lockSession(s.ID)()
	var problem error
	if p.Panes != nil {
		resume, err := h.latestResume(ctx, s.ID)
		if err != nil {
			return err
		}
		ex, err := p.Panes.Exit(targetOf(s))
		switch {
		case err != nil:
			problem = fmt.Errorf("read its pane: %w", err)
		case ex != nil:
			exited, err := exitRecorded(ctx, p.Store, s, p.now())
			if err != nil {
				return err
			}
			if !exited {
				exit, code := ex.rules()
				res, err := h.exited(ctx, s.ID, "start-up", exit, code, ex.Signal, resume)
				if err != nil {
					return err
				}
				for _, pr := range res.Problems {
					problem = errors.Join(problem, errors.New(pr))
				}
				return problem
			}
		}
	}
	return errors.Join(problem, p.recompute(ctx, s.ID, p.now()))
}

// recompute recomputes session id and notifies about it when it is in a
// new wait.
func (p *Poller) recompute(ctx context.Context, id string, now time.Time) error {
	s, err := Recompute(ctx, p.Store, p.Drivers, id, now)
	if err != nil {
		return err
	}
	p.Alerts.Notify(ctx, s)
	return nil
}

// exitRecorded reports whether an exit was recorded since the session's
// latest prompt or resume.
func exitRecorded(ctx context.Context, st *store.Store, s store.Session, now time.Time) (bool, error) {
	mark := markOf(s)
	stored, err := st.EventsSince(ctx, s.ID, mark.At)
	if err != nil {
		return false, err
	}
	return rules.FactsFrom(rulesEvents(decode(stored)), mark, now).Exit.Kind != rules.NotExited, nil
}

// rules is the exit in the rules' terms, as ParseExit reads tmux's: a
// signal or a status other than 0 is a crash; a lost pane, or a dead one
// with nothing to read, is clean.
func (e PaneExit) rules() (rules.Exit, *int) {
	switch {
	case e.Lost:
		return rules.Exit{Kind: rules.ExitedClean}, nil
	case e.Signal != "":
		ex := rules.Exit{Kind: rules.ExitedCrashed}
		if e.Status != nil {
			ex.Status = *e.Status
		}
		return ex, e.Status
	case e.Status != nil && *e.Status != 0:
		return rules.Exit{Kind: rules.ExitedCrashed, Status: *e.Status}, e.Status
	}
	return rules.Exit{Kind: rules.ExitedClean}, e.Status
}
