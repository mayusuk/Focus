package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// SessionEnv names the variable that tells an agent's hooks, and its
// `focus done`, which Focus session they belong to.
const SessionEnv = "FOCUS_SESSION"

// ErrHasSession refuses a dispatch for a ticket that already has a session
// which is not archived, unless it is a dispatch again (FR-007, US1.5).
var ErrHasSession = errors.New("this ticket already has a session")

// ErrTaken refuses a workflow's start of a ticket that was dispatched before,
// in any project, whatever became of its session (Phase 4 plan decision 15).
var ErrTaken = errors.New("this ticket was dispatched before, so no workflow takes it")

// AgentUnavailableError refuses a dispatch to an agent that is missing, too
// old or logged out, with what is wrong and the fix for each (FR-032).
type AgentUnavailableError struct {
	Agent    string
	Problems []agent.Problem
	// Resuming says it was a resume that was refused, not a dispatch.
	Resuming bool
}

func (e *AgentUnavailableError) Error() string {
	parts := make([]string, 0, len(e.Problems))
	for _, p := range e.Problems {
		s := p.Message
		if p.Fix != "" {
			s += ". Fix: " + p.Fix
		}
		parts = append(parts, s)
	}
	if len(parts) == 0 {
		parts = append(parts, AgentLabel(e.Agent)+" can't run")
	}
	what := "can't dispatch to "
	if e.Resuming {
		what = "can't start "
	}
	return what + AgentLabel(e.Agent) + ": " + strings.Join(parts, "; ")
}

// Dispatcher starts sessions and records the prompts Focus sends them
// (plan.md, Architecture, Core). Its fields are what it works through; tests
// pass fakes for all but the store.
type Dispatcher struct {
	Store      *store.Store
	Drivers    Drivers
	Tracker    tracker.Tracker
	Workspaces workspace.Workspaces
	Host       host.SessionHost
	// CodeHost is where sessions' pull requests are, for SendFailedCheck.
	CodeHost codehost.CodeHost
	// FocusBin is the focus binary's absolute path. Its folder goes first
	// on the agent's PATH, so the agent's `focus done` runs this focus.
	FocusBin string
	// Alerts notifies the developer when a command leaves its session in a
	// new wait, such as an agent that couldn't start; nil doesn't.
	Alerts *Alerts
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// NewID makes Focus's ID for a new session, and NewAgentSessionID the
	// agent's session ID (a UUID) for an agent that takes one; random when
	// nil.
	NewID             func() string
	NewAgentSessionID func() string
}

// DispatchRequest is one dispatch, as the dispatch picker gives it.
type DispatchRequest struct {
	Project config.Project
	Ticket  tracker.TicketID
	// Agent and Model are the picker's; an empty Agent takes the project's.
	// An empty Model takes the project's when the agent is the project's,
	// and the agent's own default otherwise.
	Agent string
	Model string
	// Repos are the project's repositories to work the ticket in, each in a
	// session and worktree of its own (FR-040). None takes the ticket's own,
	// as the project's config names it. The sessions of several form a ticket
	// group.
	Repos []config.Repo
	// Note is the developer's note, added to the first prompt.
	Note string
	// Again dispatches a ticket that already has a session, in a second
	// session and worktree (US1.5). The TUI warns before it sets this.
	Again bool
	// Origin is who asks: store.OriginFocus, the default, for the developer,
	// or store.OriginWorkflow for the project's workflow, whose sessions count
	// toward its limit.
	Origin string
}

// Dispatched is what a dispatch made.
type Dispatched struct {
	// Session is the session as stored once the agent started. Of a dispatch
	// into several repos it is the first that started, or else the first
	// stored.
	Session store.Session
	// Warnings are the problems it carried on past, such as a fetch that
	// failed so the worktree starts from what was last fetched. For several
	// repos, each names its own.
	Warnings []string
	// GroupID is the ticket group's ID, empty for one repo.
	GroupID string
	// Repos says what happened in each repo, in the request's order. It is
	// empty when the dispatch was refused as a whole.
	Repos []RepoDispatched
}

// RepoDispatched is what a dispatch did in one repo.
type RepoDispatched struct {
	Repo config.Repo
	// Session is the repo's session as stored, Failed when it didn't start,
	// or a zero one when none was stored.
	Session  store.Session
	Warnings []string
	// Err is why the repo's agent didn't start, nil when it did.
	Err error
}

func (d *Dispatcher) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

// Dispatch gives a ticket to an agent in a new worktree in each of the
// request's repos (J2, US1.1 to US1.7, US10.1, FR-007 to FR-010, FR-032,
// FR-040).
//
// Once for them all, it checks the agent and refuses one missing or logged
// out; refuses a ticket that already has a session unless this dispatches
// again; and fetches the ticket with its comments. A refusal here leaves
// nothing behind.
//
// Then, in each repo, it renders the project's workflow with the ticket and
// the note; makes the worktree on a new pr-#<n> branch from the repo's base;
// stores the session with its prompt mark, so it counts as mid-turn at once;
// and starts the agent on the host with FOCUS_SESSION set. The sessions of
// several repos share a new group ID, and their prompts say so.
//
// Past the agent's check and that for a session, the ticket counts as taken,
// whatever happens next: no workflow starts it from then on. Two dispatches of
// one ticket go one after the other, so the second sees the first's session.
//
// The repos go at the same time, so each has all the time ctx gives, and one
// that hangs holds up only the return. One that fails doesn't stop the
// others. Work is never deleted: a failure keeps the worktree, and records
// the session as Failed with the error as its last output. A repo that
// failed before it had a worktree gets such a session too, without one, for
// Resume to try again, as soon as any repo has a worktree. When no repo gets
// one, nothing is stored, and the ticket stays in the backlog (Phase 3 plan,
// decision 12). A workflow's start is the exception: its Failed session is
// always stored, since it holds the workflow's slot, and nobody was watching.
//
// The error is nil only when every repo's agent started; Dispatched.Repos
// says which did.
func (d *Dispatcher) Dispatch(ctx context.Context, req DispatchRequest) (Dispatched, error) {
	unlock, err := lockTicket(ctx, req.Ticket)
	if err != nil {
		return Dispatched{}, err
	}
	defer unlock()
	starts, err := d.planDispatch(ctx, req)
	if err != nil {
		return Dispatched{}, err
	}
	made := newAnyWorktree(len(starts))
	var wg sync.WaitGroup
	for _, st := range starts {
		wg.Go(func() { d.start(ctx, st, made) })
	}
	wg.Wait()
	return dispatched(starts)
}

// anyWorktree tells the repos of a dispatch whether any of them got a
// worktree, as soon as that is known.
type anyWorktree struct {
	mu      sync.Mutex
	pending int  // the repos that haven't settled
	settled bool // known is closed
	made    bool // set before known is closed, and not after
	known   chan struct{}
}

func newAnyWorktree(repos int) *anyWorktree {
	return &anyWorktree{pending: repos, known: make(chan struct{})}
}

// settle says whether one repo got its worktree. Each repo calls it once.
func (a *anyWorktree) settle(made bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.pending--
	if !a.settled && (made || a.pending == 0) {
		a.settled, a.made = true, made
		close(a.known)
	}
}

// wait returns true once a repo has a worktree, and false once every repo
// has failed to get one.
func (a *anyWorktree) wait() bool {
	<-a.known
	return a.made
}

// repoStart is the start of one repo's session: what a dispatch planned, and
// what came of it.
type repoStart struct {
	repo   config.Repo
	wsRepo workspace.Repo
	drv    agent.AgentDriver
	prompt string
	// session is the row to store, and then the row as stored. It has a
	// worktree path once the worktree is made.
	session store.Session
	// stored says the row is in the store.
	stored   bool
	warnings []string
	err      error
}

// planDispatch checks all a dispatch needs before any worktree is made, and
// returns a start for each repo. It changes nothing but the record of taken
// tickets. The caller holds the ticket's lock.
func (d *Dispatcher) planDispatch(ctx context.Context, req DispatchRequest) ([]*repoStart, error) {
	p := req.Project
	agentName := req.Agent
	if agentName == "" {
		agentName = projectAgent(p)
	}
	// The project's model is its agent's: another agent without a model
	// starts on its own default.
	model := req.Model
	if model == "" && agentName == projectAgent(p) {
		model = p.Model
	}
	origin, workflow := req.Origin, ""
	switch origin {
	case "":
		origin = store.OriginFocus
	case store.OriginFocus:
	case store.OriginWorkflow:
		if p.Workflow == nil {
			return nil, fmt.Errorf("can't dispatch: project %q has no workflow to start a session", p.Name)
		}
		workflow = p.Workflow.Name
	default:
		return nil, fmt.Errorf("can't dispatch with the origin %q", origin)
	}
	drv := d.Drivers[agentName]
	if drv == nil {
		return nil, fmt.Errorf("can't dispatch to %s: this build of Focus can't start it", AgentLabel(agentName))
	}
	if !filepath.IsAbs(d.FocusBin) {
		return nil, fmt.Errorf("can't dispatch: the focus binary's path %q is not absolute, so the agent couldn't run focus done", d.FocusBin)
	}
	repos, err := dispatchRepos(p, req)
	if err != nil {
		return nil, err
	}

	// The agent must be installed and logged in.
	if err := checkAgent(ctx, drv); err != nil {
		return nil, err
	}

	// One session per ticket, or one group, unless this dispatches again.
	sessions, err := d.ticketSessions(ctx, req.Ticket)
	if err != nil {
		return nil, err
	}
	if !req.Again {
		for _, s := range sessions {
			if s.Project == p.Name {
				return nil, fmt.Errorf("%w (%s)", ErrHasSession, s.ID)
			}
		}
	}

	first, err := d.Store.TakeTicket(ctx, store.TakenTicket{Project: p.Name, Repo: req.Ticket.Repo, Number: req.Ticket.Number})
	if err != nil {
		return nil, err
	}
	if !first && origin == store.OriginWorkflow {
		return nil, ErrTaken
	}

	// The ticket with its comments, and each repo's first prompt.
	t, err := d.Tracker.Get(ctx, p, req.Ticket)
	if err != nil {
		return nil, fmt.Errorf("read the ticket %s: %w", req.Ticket, err)
	}
	wf := p.Workflow
	if wf == nil {
		wf = config.DefaultWorkflow()
	}
	groupID := ""
	if len(repos) > 1 {
		groupID = newGroupID()
	}
	var starts []*repoStart
	for _, repo := range repos {
		workRepo := sessionRepo(repo, t)
		wt := workflowTicket(t, workRepo, groupID != "" || worksElsewhere(sessions, workRepo))
		prompt := wf.Render(wt, req.Note)
		if groupID != "" {
			var others []string
			for _, o := range repos {
				if o.Path != repo.Path {
					others = append(others, repoLabel(o))
				}
			}
			prompt += "\n" + config.GroupParagraph(wt, others)
		}
		starts = append(starts, &repoStart{repo: repo, wsRepo: workspace.RepoFrom(p, repo), drv: drv, prompt: prompt,
			session: store.Session{
				ID:             d.newID(),
				Project:        p.Name,
				RepoPath:       repo.Path,
				Repo:           workRepo,
				TicketRepo:     t.Repo,
				TicketNumber:   t.Number,
				TicketTitle:    t.Title,
				GroupID:        groupID,
				Agent:          agentName,
				Model:          model,
				AgentSessionID: d.newAgentSessionID(drv),
				Origin:         origin,
				Workflow:       workflow,
				Host:           d.Host.Where(),
				BaseBranch:     repo.Base,
				Finish:         string(wf.Finish),
			}})
	}
	return starts, nil
}

// start makes st's worktree, stores its session and starts its agent. What
// came of it is in st. Without a worktree, the session is stored as Failed
// once made says that another repo has one, or at once for a workflow's.
func (d *Dispatcher) start(ctx context.Context, st *repoStart, made *anyWorktree) {
	// The worktree, on a branch no one has used.
	wt, warnings, err := d.newWorktree(ctx, st.wsRepo, st.session.Repo, st.session.TicketNumber)
	st.warnings = warnings
	made.settle(err == nil)
	// Stored but not started yet, the session can be neither archived nor
	// removed: the agent would start all the same.
	defer lockSession(st.session.ID)()
	if err != nil {
		st.err = err
		if st.session.Origin == store.OriginWorkflow || made.wait() {
			d.storeUnstarted(ctx, st)
		}
		return
	}
	st.session.WorktreePath, st.session.Branch = wt.Path, wt.Branch

	// The session row, its prompt mark and the prompt event.
	if st.err = d.insert(ctx, st); st.err != nil {
		return
	}
	s, err := prompted(ctx, d.Store, d.Drivers, d.Workspaces, st.session.ID, st.prompt, d.now())
	if err != nil {
		st.session, st.err = d.failed(ctx, st.session, st.prompt, err)
		return
	}
	st.session = s

	// The agent, in the worktree.
	argv := st.drv.LaunchCommand(agent.SessionSpec{ID: s.ID, AgentSessionID: s.AgentSessionID, Model: s.Model}, st.prompt)
	target, err := d.Host.Start(s.ID, s.WorktreePath, argv, d.agentEnv(s.ID))
	if err != nil {
		st.session, st.err = d.failed(ctx, s, st.prompt, fmt.Errorf("start %s: %w", AgentLabel(s.Agent), err))
		return
	}
	// The agent is running now, so a failure to store its target is no
	// failed session: the hooks fall back to the session's ID, which is
	// the target tmux gives it.
	rctx, cancel := recording(ctx)
	defer cancel()
	s, err = d.Store.UpdateSession(rctx, s.ID, func(ss *store.Session) error {
		ss.TmuxTarget = string(target)
		return nil
	})
	if err != nil {
		st.err = err
		return
	}
	st.session = s
}

// insert stores st's session row.
func (d *Dispatcher) insert(ctx context.Context, st *repoStart) error {
	ctx, cancel := recording(ctx)
	defer cancel()
	s, err := d.Store.InsertSession(ctx, st.session)
	if err != nil {
		kept := ""
		if p := st.session.WorktreePath; p != "" {
			kept = fmt.Sprintf(" (its worktree %s is kept)", p)
		}
		return fmt.Errorf("store the session%s: %w", kept, err)
	}
	st.session, st.stored = s, true
	return nil
}

// storeUnstarted stores the session of a repo that got no worktree, Failed
// with why and with its first prompt, so its group shows it, or it holds its
// workflow's slot, and Resume can try the repo again.
func (d *Dispatcher) storeUnstarted(ctx context.Context, st *repoStart) {
	if err := d.insert(ctx, st); err != nil {
		st.err = errors.Join(st.err, err)
		return
	}
	st.session, st.err = d.failed(ctx, st.session, st.prompt, st.err)
}

// newWorktree makes a worktree in repo for ticket number, on a branch no one
// has used. workRepo is the repo's name, as sessions store it. The warnings
// are the problems it carried on past.
//
// A session cleaned up or removed may have taken its branch with it, but not
// the pull request, which GitHub finds by the branch's name: a new session
// under that name would be Done as soon as it was idle (rule 3).
func (d *Dispatcher) newWorktree(ctx context.Context, repo workspace.Repo, workRepo string, number int) (wt workspace.Worktree, warnings []string, err error) {
	used, err := d.Store.UsedBranches(ctx, workRepo)
	if err != nil {
		return wt, nil, err
	}
	branch, err := d.Workspaces.BranchName(repo, number, used...)
	switch {
	case errors.Is(err, workspace.ErrStale):
		warnings = append(warnings, "chose the branch name without asking origin: "+err.Error())
	case err != nil:
		return wt, nil, fmt.Errorf("choose a branch name: %w", err)
	}
	// The workspace takes no context, so time that ran out shows here.
	if err := ctx.Err(); err != nil {
		return wt, warnings, fmt.Errorf("create the worktree: %w", err)
	}
	wt, err = d.Workspaces.Create(repo, branch)
	if err != nil {
		return wt, warnings, fmt.Errorf("create the worktree: %w", err)
	}
	return wt, append(warnings, wt.Warnings...), nil
}

// dispatched is the result of starts, and their errors as one. For several
// repos, warnings and errors name theirs.
func dispatched(starts []*repoStart) (Dispatched, error) {
	var out Dispatched
	var errs []error
	var first *repoStart // whose session is out.Session: one that started wins
	for _, st := range starts {
		r := RepoDispatched{Repo: st.repo, Warnings: st.warnings, Err: st.err}
		if st.stored {
			r.Session = st.session
			if first == nil || (first.err != nil && st.err == nil) {
				first = st
			}
		}
		out.Repos = append(out.Repos, r)
		name := ""
		if len(starts) > 1 {
			name = repoLabel(st.repo) + ": "
		}
		for _, w := range st.warnings {
			out.Warnings = append(out.Warnings, name+w)
		}
		switch {
		case st.err == nil:
		case name == "":
			errs = append(errs, st.err)
		default:
			errs = append(errs, fmt.Errorf("%s%w", name, st.err))
		}
	}
	if first != nil {
		out.Session, out.GroupID = first.session, first.session.GroupID
	}
	return out, errors.Join(errs...)
}

// Prompt records that Focus sent session id the prompt text: a new prompt
// mark from the branch's heads, and a prompt event, so the session shows
// Working at once. Replies and follow-ups call it.
func (d *Dispatcher) Prompt(ctx context.Context, id, text string) (store.Session, error) {
	return d.notified(ctx)(prompted(ctx, d.Store, d.Drivers, d.Workspaces, id, text, d.now()))
}

// notified passes on what a recompute returned, after notifying about the
// session when it is in a new wait.
func (d *Dispatcher) notified(ctx context.Context) func(store.Session, error) (store.Session, error) {
	return func(s store.Session, err error) (store.Session, error) {
		if err == nil {
			d.Alerts.Notify(ctx, s)
		}
		return s, err
	}
}

// recordTimeout bounds the writes that record what already happened.
const recordTimeout = 10 * time.Second

// recording is a context for those writes. It outlives ctx, so a dispatch
// that ran out of time still leaves a row for its worktree.
func recording(ctx context.Context) (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.WithoutCancel(ctx), recordTimeout)
}

// failed records session s as Failed with cause as its last output, and
// returns it as stored with cause. Its worktree stays. prompt is the first
// prompt of a new session, which is kept for ResumeOptions.StartOver when the
// failure came before it was recorded; a resume passes "".
func (d *Dispatcher) failed(ctx context.Context, s store.Session, prompt string, cause error) (store.Session, error) {
	ctx, cancel := recording(ctx)
	defer cancel()
	out, err := d.notified(ctx)(d.Store.UpdateSessionWriting(ctx, s.ID, func(w store.Writer, ss *store.Session) error {
		at := d.now()
		if prompt != "" {
			evs, err := w.EventsSince(s.ID, time.Time{})
			if err != nil {
				return err
			}
			if firstPrompt(decode(evs)) == "" {
				ss.PromptMark = store.PromptMark{At: at}
				if err := w.AppendEvent(FocusEvent(s.ID, rules.KindPrompt, Details{Message: prompt}, at)); err != nil {
					return err
				}
			}
		}
		exit := Details{Hook: HookDispatch, Exit: exitCrashed, Error: cause.Error(), Output: cause.Error()}
		if err := w.AppendEvent(FocusEvent(s.ID, rules.KindExit, exit, at)); err != nil {
			return err
		}
		return recompute(w.Reader, transcriptSummary{}, ss, at)
	}))
	if err != nil {
		return s, errors.Join(cause, fmt.Errorf("record the failed start: %w", err))
	}
	return out, cause
}

// HookDispatch names the exit Focus records for an agent it could not
// start; the Failed row says so.
const HookDispatch = "dispatch"

// agentEnv is what the agent's environment gains: FOCUS_SESSION, and the
// focus binary's folder first on PATH, so `focus done` runs this focus.
func (d *Dispatcher) agentEnv(id string) map[string]string {
	path := filepath.Dir(d.FocusBin)
	if p := os.Getenv("PATH"); p != "" {
		path += string(os.PathListSeparator) + p
	}
	return map[string]string{SessionEnv: id, "PATH": path}
}

func (d *Dispatcher) newID() string {
	if d.NewID != nil {
		return d.NewID()
	}
	return NewSessionID()
}

// newAgentSessionID is the session ID the agent starts under, or "" for an
// agent that chooses its own: its first hook event stores that one.
func (d *Dispatcher) newAgentSessionID(drv agent.AgentDriver) string {
	if t, ok := drv.(agent.SessionIDTaker); !ok || !t.TakesSessionID() {
		return ""
	}
	if d.NewAgentSessionID != nil {
		return d.NewAgentSessionID()
	}
	return NewUUID()
}

// NewSessionID is a new random Focus session ID: "fs-" and 12 hex digits,
// which tmux takes as a session name unchanged.
func NewSessionID() string {
	var b [6]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return "fs-" + hex.EncodeToString(b[:])
}

// newGroupID is a new random ID for a ticket group.
func newGroupID() string { return "group-" + strings.TrimPrefix(NewSessionID(), "fs-") }

// NewUUID is a random (version 4) UUID, as Claude Code's --session-id needs.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// projectAgent is the agent project p's sessions start on by default.
func projectAgent(p config.Project) string {
	if p.Agent == "" {
		return config.DefaultAgent
	}
	return p.Agent
}

// agentCheckError says an agent couldn't be checked, so it wasn't started.
type agentCheckError struct {
	agent string
	err   error
}

func (e *agentCheckError) Error() string {
	return "check " + AgentLabel(e.agent) + ": " + e.err.Error()
}
func (e *agentCheckError) Unwrap() error { return e.err }

// checkAgent refuses an agent that is missing, below its minimum version or
// logged out (US5.3).
func checkAgent(ctx context.Context, drv agent.AgentDriver) error {
	st, err := drv.Check(ctx)
	if err != nil {
		return &agentCheckError{agent: drv.Name(), err: err}
	}
	return Unavailable(drv.Name(), st)
}

// Unavailable is the refusal a dispatch to an agent with status st gets:
// an *AgentUnavailableError when it is missing, too old or logged out, and
// nil when it can be dispatched to (FR-032). A problem Focus couldn't be sure of,
// and missing hooks, don't stop a dispatch: focus doctor reports them, and
// a session without hooks shows Blocked: unclear with that hint. The
// dispatch picker asks it too, so it refuses what Dispatch would.
func Unavailable(name string, st agent.AgentStatus) error {
	var blocking []agent.Problem
	for _, p := range st.Problems {
		if !p.Warning && (p.Area == agent.AreaInstall || p.Area == agent.AreaLogin) {
			blocking = append(blocking, p)
		}
	}
	if len(blocking) > 0 || !st.Installed {
		return &AgentUnavailableError{Agent: name, Problems: blocking}
	}
	return nil
}

// dispatchRepos are the repos to start a session in: the request's, as the
// project's config has them, or the project's repo the ticket is in. It
// refuses a repo that isn't the project's, one named twice, and two whose
// worktrees would share a folder.
func dispatchRepos(p config.Project, req DispatchRequest) ([]config.Repo, error) {
	if len(req.Repos) == 0 {
		for _, r := range p.Repos {
			if strings.EqualFold(r.GitHub.String(), req.Ticket.Repo) {
				return []config.Repo{r}, nil
			}
		}
		return nil, fmt.Errorf("project %q has no repo %s for the ticket %s", p.Name, req.Ticket.Repo, req.Ticket)
	}
	var out []config.Repo
	for _, want := range req.Repos {
		i := slices.IndexFunc(p.Repos, func(r config.Repo) bool { return r.Path == want.Path })
		if i < 0 {
			return nil, fmt.Errorf("can't dispatch: project %q has no repo %s", p.Name, repoLabel(want))
		}
		r := p.Repos[i]
		for _, o := range out {
			if o.Path == r.Path || (hasGitHub(r) && strings.EqualFold(o.GitHub.String(), r.GitHub.String())) {
				return nil, fmt.Errorf("can't dispatch: the repo %s is named twice", repoLabel(r))
			}
			if strings.EqualFold(workspace.RepoFrom(p, o).Name, workspace.RepoFrom(p, r).Name) {
				return nil, fmt.Errorf("can't dispatch into both %s and %s: they have the same name, so their worktrees would share a folder",
					repoLabel(o), repoLabel(r))
			}
		}
		out = append(out, r)
	}
	return out, nil
}

func hasGitHub(r config.Repo) bool { return r.GitHub.Owner != "" && r.GitHub.Name != "" }

// repoLabel names a repo in messages: its GitHub name, or its path.
func repoLabel(r config.Repo) string {
	if hasGitHub(r) {
		return r.GitHub.String()
	}
	return r.Path
}

// sessionRepo is the owner/name a session stores: its repo's GitHub name,
// where its PR is, or the ticket's when the repo has none.
func sessionRepo(r config.Repo, t tracker.Ticket) string {
	if hasGitHub(r) {
		return r.GitHub.String()
	}
	return t.Repo
}

// ticketSessions are the sessions of ticket id that are not archived, in any
// project: a pull request closes the ticket whichever project it came from.
func (d *Dispatcher) ticketSessions(ctx context.Context, id tracker.TicketID) ([]store.Session, error) {
	all, err := d.Store.ActiveSessions(ctx)
	if err != nil {
		return nil, err
	}
	var out []store.Session
	for _, s := range all {
		if s.TicketNumber == id.Number && strings.EqualFold(s.TicketRepoName(), id.Repo) {
			out = append(out, s)
		}
	}
	return out, nil
}

// ticketLocks holds a chan struct{} of size 1 for each ticket dispatched, by
// its repo in lower case and its number.
var ticketLocks sync.Map

// lockTicket keeps this process's dispatches of ticket id apart, the
// developer's and the scheduler's, and returns the unlock. A dispatch holds it
// from before its check for a session until after it has stored its own. Only
// one Focus dispatches at a time (FR-033). Waiting ends with ctx.
func lockTicket(ctx context.Context, id tracker.TicketID) (unlock func(), err error) {
	id.Repo = strings.ToLower(id.Repo)
	v, _ := ticketLocks.LoadOrStore(id, make(chan struct{}, 1))
	lock := v.(chan struct{})
	select {
	case lock <- struct{}{}:
		return func() { <-lock }, nil
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for another dispatch of %s: %w", id, ctx.Err())
	}
}

// worksElsewhere reports whether one of sessions works in a repo other than
// workRepo.
func worksElsewhere(sessions []store.Session, workRepo string) bool {
	for _, s := range sessions {
		if !strings.EqualFold(s.Repo, workRepo) {
			return true
		}
	}
	return false
}

// workflowTicket is the ticket as a workflow template names it, for a session
// that works in workRepo. keepOpen says its pull request must not close the
// ticket.
func workflowTicket(t tracker.Ticket, workRepo string, keepOpen bool) config.Ticket {
	cs := make([]config.Comment, len(t.Comments))
	for i, c := range t.Comments {
		cs[i] = config.Comment{Author: c.Author, Body: c.Body}
	}
	return config.Ticket{Repo: t.Repo, Number: t.Number, Title: t.Title, Body: t.Body, Comments: cs,
		WorkRepo: workRepo, KeepOpen: keepOpen}
}
