package core

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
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
	// Repo is the repository the worktree is made in. A zero Repo takes
	// the ticket's own, as the project's config names it.
	Repo config.Repo
	// Note is the developer's note, added to the first prompt.
	Note string
	// Again dispatches a ticket that already has a session, in a second
	// session and worktree (US1.5). The TUI warns before it sets this.
	Again bool
}

// Dispatched is what a dispatch made: the session as stored once the agent
// started, and the problems it carried on past, such as a fetch that failed
// so the worktree starts from what was last fetched.
type Dispatched struct {
	Session  store.Session
	Warnings []string
}

func (d *Dispatcher) now() time.Time {
	if d.Now == nil {
		return time.Now()
	}
	return d.Now()
}

// Dispatch gives a ticket to an agent in a new worktree (J2, US1.1 to
// US1.7, FR-007 to FR-010, FR-032). It checks the agent and refuses one
// missing or logged out; refuses a ticket that already has a session unless
// this dispatches again; fetches the ticket with its comments and renders
// the project's workflow with it and the note; makes the worktree on a new
// pr-#<n> branch from the repo's base; stores the session with its prompt
// mark, so it counts as mid-turn at once; and starts the agent on the host
// with FOCUS_SESSION set.
//
// A refusal or failure before the worktree exists leaves nothing behind.
// After that, a failure keeps the worktree (work is never deleted) and,
// once the session row exists, records the session as Failed with the error
// as its last output.
func (d *Dispatcher) Dispatch(ctx context.Context, req DispatchRequest) (Dispatched, error) {
	p := req.Project
	projectAgent := p.Agent
	if projectAgent == "" {
		projectAgent = config.DefaultAgent
	}
	agentName := req.Agent
	if agentName == "" {
		agentName = projectAgent
	}
	// The project's model is its agent's: another agent without a model
	// starts on its own default.
	model := req.Model
	if model == "" && agentName == projectAgent {
		model = p.Model
	}
	drv := d.Drivers[agentName]
	if drv == nil {
		return Dispatched{}, fmt.Errorf("can't dispatch to %s: this build of Focus can't start it", AgentLabel(agentName))
	}
	if !filepath.IsAbs(d.FocusBin) {
		return Dispatched{}, fmt.Errorf("can't dispatch: the focus binary's path %q is not absolute, so the agent couldn't run focus done", d.FocusBin)
	}
	repo, err := dispatchRepo(p, req)
	if err != nil {
		return Dispatched{}, err
	}

	// 1. The agent must be installed and logged in.
	if err := checkAgent(ctx, drv); err != nil {
		return Dispatched{}, err
	}

	// 2. One session per ticket, unless this dispatches again.
	sessions, err := d.ticketSessions(ctx, req.Ticket)
	if err != nil {
		return Dispatched{}, err
	}
	if !req.Again {
		for _, s := range sessions {
			if s.Project == p.Name {
				return Dispatched{}, fmt.Errorf("%w (%s)", ErrHasSession, s.ID)
			}
		}
	}

	// 3. The ticket with its comments, and the first prompt.
	t, err := d.Tracker.Get(ctx, p, req.Ticket)
	if err != nil {
		return Dispatched{}, fmt.Errorf("read the ticket %s: %w", req.Ticket, err)
	}
	wf := p.Workflow
	if wf == nil {
		wf = config.DefaultWorkflow()
	}
	workRepo := sessionRepo(repo, t)
	firstPrompt := wf.Render(workflowTicket(t, workRepo, worksElsewhere(sessions, workRepo)), req.Note)

	// 4. The worktree, on a branch no one has used. A session cleaned up or
	// removed may have taken its branch with it, but not the pull request,
	// which GitHub finds by the branch's name: a new session under that name
	// would be Done as soon as it was idle (rule 3).
	var out Dispatched
	wsRepo := workspace.RepoFrom(p, repo)
	used, err := d.Store.UsedBranches(ctx, workRepo)
	if err != nil {
		return Dispatched{}, err
	}
	branch, err := d.Workspaces.BranchName(wsRepo, t.Number, used...)
	switch {
	case errors.Is(err, workspace.ErrStale):
		out.Warnings = append(out.Warnings, "chose the branch name without asking origin: "+err.Error())
	case err != nil:
		return Dispatched{}, fmt.Errorf("choose a branch name: %w", err)
	}
	wt, err := d.Workspaces.Create(wsRepo, branch)
	if err != nil {
		return Dispatched{}, fmt.Errorf("create the worktree: %w", err)
	}
	out.Warnings = append(out.Warnings, wt.Warnings...)

	// 5. The session row, its prompt mark and the prompt event.
	s := store.Session{
		ID:             d.newID(),
		Project:        p.Name,
		RepoPath:       repo.Path,
		Repo:           workRepo,
		TicketRepo:     t.Repo,
		TicketNumber:   t.Number,
		TicketTitle:    t.Title,
		Agent:          agentName,
		Model:          model,
		AgentSessionID: d.newAgentSessionID(drv),
		Origin:         store.OriginFocus,
		Host:           d.Host.Where(),
		WorktreePath:   wt.Path,
		Branch:         wt.Branch,
		BaseBranch:     repo.Base,
		Finish:         string(wf.Finish),
	}
	// Stored but not started yet, the session can be neither archived nor
	// removed: the agent would start all the same.
	defer lockSession(s.ID)()
	if _, err := d.Store.InsertSession(ctx, s); err != nil {
		return out, fmt.Errorf("store the session (its worktree %s is kept): %w", wt.Path, err)
	}
	if _, err := prompted(ctx, d.Store, d.Drivers, d.Workspaces, s.ID, firstPrompt, d.now()); err != nil {
		return d.failed(ctx, out, s.ID, err)
	}

	// 6. The agent, in the worktree.
	argv := drv.LaunchCommand(agent.SessionSpec{ID: s.ID, AgentSessionID: s.AgentSessionID, Model: model}, firstPrompt)
	target, err := d.Host.Start(s.ID, wt.Path, argv, d.agentEnv(s.ID))
	if err != nil {
		return d.failed(ctx, out, s.ID, fmt.Errorf("start %s: %w", AgentLabel(agentName), err))
	}
	// The agent is running now, so a failure to store its target is no
	// failed session: the hooks fall back to the session's ID, which is
	// the target tmux gives it.
	stored, err := d.Store.UpdateSession(ctx, s.ID, func(ss *store.Session) error {
		ss.TmuxTarget = string(target)
		return nil
	})
	if err != nil {
		return out, err
	}
	out.Session = stored
	return out, nil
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

// failed records session id as Failed with cause as its last output, and
// returns cause. Its worktree stays.
func (d *Dispatcher) failed(ctx context.Context, out Dispatched, id string, cause error) (Dispatched, error) {
	at := d.now()
	e := store.Event{Session: id, Time: at, Source: store.SourceFocus, Kind: kindNames[rules.KindExit],
		Details: mustJSON(Details{Hook: HookDispatch, Exit: exitCrashed, Error: cause.Error(), Output: cause.Error()})}
	if _, err := d.Store.AppendEvent(ctx, e); err != nil {
		return out, errors.Join(cause, fmt.Errorf("record the failed start: %w", err))
	}
	s, err := d.notified(ctx)(Recompute(ctx, d.Store, d.Drivers, id, at))
	if err != nil {
		return out, errors.Join(cause, err)
	}
	out.Session = s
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

// NewUUID is a random (version 4) UUID, as Claude Code's --session-id needs.
func NewUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	h := hex.EncodeToString(b[:])
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

// checkAgent refuses an agent that is missing, below its minimum version or
// logged out (US5.3).
func checkAgent(ctx context.Context, drv agent.AgentDriver) error {
	st, err := drv.Check(ctx)
	if err != nil {
		return fmt.Errorf("check %s: %w", AgentLabel(drv.Name()), err)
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

// dispatchRepo is the repo the worktree goes in: the request's, or the
// project's repo the ticket is in.
func dispatchRepo(p config.Project, req DispatchRequest) (config.Repo, error) {
	if req.Repo.Path != "" {
		return req.Repo, nil
	}
	for _, r := range p.Repos {
		if strings.EqualFold(r.GitHub.String(), req.Ticket.Repo) {
			return r, nil
		}
	}
	return config.Repo{}, fmt.Errorf("project %q has no repo %s for the ticket %s", p.Name, req.Ticket.Repo, req.Ticket)
}

// sessionRepo is the owner/name a session stores: its repo's GitHub name,
// where its PR is, or the ticket's when the repo has none.
func sessionRepo(r config.Repo, t tracker.Ticket) string {
	if r.GitHub.Owner != "" && r.GitHub.Name != "" {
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
