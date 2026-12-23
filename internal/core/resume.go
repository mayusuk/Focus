package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Resuming a session (US13.1, FR-046; Phase 3 plan decisions 1 to 3).

// Refusals of a resume, each wrapped with the session it refuses. Resume
// also refuses with ErrSessionDone, ErrUnreachable and AgentUnavailableError.
var (
	// ErrNotResumable refuses a session whose agent may still run.
	ErrNotResumable = errors.New("only a Stopped or Failed session can be resumed: reply to it, or stop it first")
	// ErrArchived refuses an archived session.
	ErrArchived = errors.New("it is archived; bring it back first")
	// ErrWorktreeGone refuses a session whose worktree folder is gone.
	ErrWorktreeGone = errors.New("its worktree folder is gone; dispatch its ticket again")
	// ErrNoConversation refuses a session with no conversation Focus knows
	// of: it never learned the agent's session ID, or no hook call ever came
	// from the agent, as when it never started. ResumeOptions.StartOver
	// starts the agent again instead.
	ErrNoConversation = errors.New("it has no earlier conversation to go back to; start its agent again with the first prompt")
	// ErrMergedNeedsPrompt refuses a resume that sends no prompt when the pull
	// request has merged. An idle session with a merged pull request is Done
	// (rule 3), so it could be neither replied to nor resumed again.
	ErrMergedNeedsPrompt = errors.New("its pull request has merged, so without a prompt it would only show Done; resume it with a prompt")
)

// ErrPromptNotSent says the session was resumed, but without the prompt,
// since its agent takes none when it resumes.
var ErrPromptNotSent = errors.New("the session is resumed, but the text was not sent: its agent takes none when it resumes; reply to it instead")

// ResumeWarning is the error of a resume that did start the agent, but made
// its worktree past problems the developer should know of, such as a fetch
// that failed so the worktree starts from what was last fetched.
type ResumeWarning struct {
	SessionID string
	Warnings  []string
}

func (e *ResumeWarning) Error() string {
	return fmt.Sprintf("session %s is resumed in a new worktree, but: %s", e.SessionID, strings.Join(e.Warnings, "; "))
}

// ResumeOptions are how to resume a session.
type ResumeOptions struct {
	// Prompt is what the agent starts on; blank resumes without one.
	Prompt string
	// StartOver starts a new conversation on the session's first prompt,
	// followed by Prompt, for a session refused with ErrNoConversation. A
	// session whose dispatch got no worktree gets one first.
	StartOver bool
}

// Resume starts the agent of a Stopped or Failed session again, in the same
// worktree and under the same Focus session ID, with its earlier
// conversation, and returns the session as stored. The state rules start
// again: the stop and the exit no longer count, nor does a mark-done from
// before the stop.
//
// With a prompt, the session gets a new prompt mark and shows Working at
// once, and its finish signal must come again. Without one it shows Blocked:
// unclear with HintResumed until the agent's first event.
//
// A refusal changes nothing. After the checks, the old pane goes first,
// dead or alive, so a late event of the old agent comes before the resume. An
// agent that doesn't start leaves the session Failed with the error, as in
// Dispatch.
//
// StartOver on a session that never had a worktree makes it, after the
// checks. If that fails, nothing changes; once made, it is the session's,
// whatever fails after it. The problems that making it carried on past come
// back as a *ResumeWarning when the agent started, and in the error when it
// didn't.
func (d *Dispatcher) Resume(ctx context.Context, id string, opts ResumeOptions) (store.Session, error) {
	s, warnings, err := d.resume(ctx, id, opts)
	switch {
	case len(warnings) == 0:
		return s, err
	case err != nil:
		return s, fmt.Errorf("%w (about its new worktree: %s)", err, strings.Join(warnings, "; "))
	}
	return s, &ResumeWarning{SessionID: id, Warnings: warnings}
}

// resume is Resume, with the warnings about the worktree it made apart.
func (d *Dispatcher) resume(ctx context.Context, id string, opts ResumeOptions) (_ store.Session, warnings []string, _ error) {
	// Another resume or a stop of the session must not stop the pane this one
	// starts.
	defer lockSession(id)()

	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, warnings, err
	}
	if err := d.resumable(s); err != nil {
		return store.Session{}, warnings, err
	}
	r, err := d.planResume(ctx, s, opts)
	if err != nil {
		return store.Session{}, warnings, err
	}

	getPR := func(repo, branch string) (store.PullRequest, error) { return d.Store.GetPR(ctx, repo, branch) }
	if err := r.checkMerged(getPR, s); err != nil {
		return store.Session{}, warnings, err
	}

	if NeverHadWorktree(s) {
		if s, warnings, err = d.giveWorktree(ctx, s); err != nil {
			return store.Session{}, warnings, fmt.Errorf("can't resume session %s: %w", id, err)
		}
	}

	// The mark's heads can take a fetch, so they are read before anything
	// changes.
	var local, pushed string
	if r.prompt != "" {
		local, pushed, err = d.Workspaces.Heads(WorktreeOf(s))
		if err != nil && !errors.Is(err, workspace.ErrStale) {
			return store.Session{}, warnings, fmt.Errorf("can't resume session %s: read the heads for the prompt mark: %w", id, err)
		}
		stored, err := d.Store.EventsSince(ctx, id, s.PromptMark.At)
		if err != nil {
			return store.Session{}, warnings, err
		}
		pushed = markHead(s, decode(stored), pushed)
	}

	if err := d.Host.Stop(host.Target(targetOf(s))); err != nil {
		return store.Session{}, warnings, fmt.Errorf("can't resume session %s: clear its old pane: %w", id, err)
	}

	started, err := d.Store.UpdateSessionWriting(ctx, id, func(w store.Writer, ss *store.Session) error {
		// Read with the write lock held: events sort by time, so an exit of
		// the old agent recorded while this waited for the lock must have an
		// earlier one (Hook.exited reads its time under the lock too).
		at := d.now()
		// Another process may have resumed or archived it meanwhile.
		if err := d.resumable(*ss); err != nil {
			return err
		}
		// Or the poller may have seen its pull request merge.
		if err := r.checkMerged(w.GetPR, *ss); err != nil {
			return err
		}
		if _, err := w.ReleaseHeld(id, store.RequestKindPermission, at); err != nil {
			return err
		}
		if err := w.AppendEvent(FocusEvent(id, rules.KindResume, Details{}, at)); err != nil {
			return err
		}
		if r.prompt != "" {
			ss.PromptMark = store.PromptMark{At: at, PushedHead: pushed, LocalHead: local}
			if err := w.AppendEvent(FocusEvent(id, rules.KindPrompt, Details{Message: r.prompt}, at)); err != nil {
				return err
			}
		}
		ss.Stopped, ss.Done = false, false
		ss.AgentSessionID = r.agentSessionID
		return recompute(w.Reader, transcriptSummary{}, ss, at)
	})
	if err != nil {
		return store.Session{}, warnings, err
	}

	target, err := d.Host.Start(id, s.WorktreePath, r.argv, d.agentEnv(id))
	if err != nil {
		out, err := d.failed(ctx, started, "", fmt.Errorf("start %s: %w", AgentLabel(s.Agent), err))
		return out, warnings, err
	}
	out, err := d.notified(ctx)(d.Store.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.TmuxTarget = string(target)
		return nil
	}))
	if err != nil {
		return started, warnings, err
	}
	if r.unsent {
		return out, warnings, fmt.Errorf("session %s: %w", id, ErrPromptNotSent)
	}
	return out, warnings, nil
}

// resumable refuses a session that can't be resumed as its row stands.
func (d *Dispatcher) resumable(s store.Session) error {
	refuse := func(err error) error { return fmt.Errorf("can't resume session %s: %w", s.ID, err) }
	if err := d.ours(s); err != nil {
		return refuse(err)
	}
	if s.Archived {
		return refuse(ErrArchived)
	}
	st, _ := ParseStatus(s.State, s.Reason)
	switch st.State {
	case rules.Stopped, rules.Failed:
		return nil
	case rules.Done:
		return refuse(fmt.Errorf("%w; dispatch its ticket again", ErrSessionDone))
	}
	return refuse(ErrNotResumable)
}

// resumePlan is what a resume starts.
type resumePlan struct {
	argv []string
	// prompt is the prompt argv carries, or "".
	prompt         string
	agentSessionID string
	// unsent says the developer's prompt is not in argv.
	unsent bool
}

// checkMerged refuses a resume whose command carries no prompt when session
// s's pull request, as getPR reads it from the cache, has merged.
func (r resumePlan) checkMerged(getPR prGetter, s store.Session) error {
	if r.prompt != "" {
		return nil
	}
	pr, err := sessionPR(getPR, s)
	if err != nil {
		return err
	}
	if !merged(pr) {
		return nil
	}
	if r.unsent {
		return fmt.Errorf("can't resume session %s: %w, which its agent doesn't take; dispatch its ticket again", s.ID, ErrMergedNeedsPrompt)
	}
	return fmt.Errorf("can't resume session %s: %w", s.ID, ErrMergedNeedsPrompt)
}

// planResume checks that session s has all a resume needs, and works out its
// command. It changes nothing.
func (d *Dispatcher) planResume(ctx context.Context, s store.Session, opts ResumeOptions) (resumePlan, error) {
	refuse := func(err error) (resumePlan, error) {
		return resumePlan{}, fmt.Errorf("can't resume session %s: %w", s.ID, err)
	}
	// A session that never had a worktree has no conversation either, so
	// only StartOver gets past the checks below.
	if !NeverHadWorktree(s) {
		if err := checkWorktree(s.WorktreePath); err != nil {
			return refuse(err)
		}
	}
	drv := d.Drivers[s.Agent]
	if drv == nil {
		return refuse(fmt.Errorf("this build of Focus can't start %s", AgentLabel(s.Agent)))
	}
	if !filepath.IsAbs(d.FocusBin) {
		return refuse(fmt.Errorf("the focus binary's path %q is not absolute, so the agent couldn't run focus done", d.FocusBin))
	}

	// All its events, not those since the mark: the conversation may be
	// older than the latest prompt.
	stored, err := d.Store.EventsSince(ctx, s.ID, time.Time{})
	if err != nil {
		return resumePlan{}, err
	}
	evs := decode(stored)
	first := ""
	if opts.StartOver {
		if first = firstPrompt(evs); first == "" {
			return refuse(errors.New("Focus has no first prompt stored for it; dispatch its ticket again"))
		}
	} else if s.AgentSessionID == "" || !heardFromAgent(evs) {
		return refuse(ErrNoConversation)
	}

	if err := checkAgent(ctx, drv); err != nil {
		var un *AgentUnavailableError
		if errors.As(err, &un) {
			un.Resuming = true
		}
		return refuse(err)
	}

	prompt := opts.Prompt
	if strings.TrimSpace(prompt) == "" {
		prompt = ""
	}
	if opts.StartOver {
		if prompt != "" {
			first += "\n\n" + prompt
		}
		// The old ID may be in use. An agent that chooses its own gets none
		// here, and sends the new one with its first hook call.
		asid := d.newAgentSessionID(drv)
		argv := drv.LaunchCommand(agent.SessionSpec{ID: s.ID, AgentSessionID: asid, Model: s.Model}, first)
		return resumePlan{argv: argv, prompt: first, agentSessionID: asid}, nil
	}
	as := agent.Session{ID: s.ID, AgentSessionID: s.AgentSessionID, Model: s.Model}
	if pr, ok := drv.(agent.PromptResumer); ok && prompt != "" {
		return resumePlan{argv: pr.ResumePromptCommand(as, prompt), prompt: prompt, agentSessionID: s.AgentSessionID}, nil
	}
	return resumePlan{argv: drv.ResumeCommand(as), agentSessionID: s.AgentSessionID, unsent: prompt != ""}, nil
}

// NeverHadWorktree reports whether session s is one whose dispatch failed
// before its worktree was made. Dispatch stores it with neither a path nor a
// branch.
func NeverHadWorktree(s store.Session) bool {
	return s.Ours() && s.WorktreePath == "" && s.Branch == ""
}

// giveWorktree makes the worktree that session s never had, on a new branch
// from its base, and returns the session as stored with it. A fetch that
// failed doesn't stop it, as in Dispatch, but is in the warnings.
func (d *Dispatcher) giveWorktree(ctx context.Context, s store.Session) (_ store.Session, warnings []string, _ error) {
	wt, warnings, err := d.newWorktree(ctx, sessionWorkspace(s), s.Repo, s.TicketNumber)
	if err != nil {
		return store.Session{}, warnings, err
	}
	ctx, cancel := recording(ctx)
	defer cancel()
	out, err := d.Store.UpdateSession(ctx, s.ID, func(ss *store.Session) error {
		if !NeverHadWorktree(*ss) {
			return errors.New("it got a worktree meanwhile")
		}
		ss.WorktreePath, ss.Branch = wt.Path, wt.Branch
		return nil
	})
	if err != nil {
		return store.Session{}, warnings, fmt.Errorf("store its worktree (%s is kept): %w", wt.Path, err)
	}
	return out, warnings, nil
}

// sessionWorkspace is the repo of session s as workspace.RepoFrom made it
// from the config at dispatch.
func sessionWorkspace(s store.Session) workspace.Repo {
	r := WorktreeOf(s).Repo
	r.Name = filepath.Base(s.RepoPath)
	if _, name, ok := strings.Cut(s.Repo, "/"); ok && name != "" {
		r.Name = name
	}
	return r
}

// checkWorktree refuses a worktree path that is no folder.
func checkWorktree(path string) error {
	if path == "" {
		return ErrWorktreeGone
	}
	fi, err := os.Stat(path)
	switch {
	case errors.Is(err, os.ErrNotExist), err == nil && !fi.IsDir():
		return fmt.Errorf("%w (%s)", ErrWorktreeGone, path)
	case err != nil:
		return fmt.Errorf("look at its worktree: %w", err)
	}
	return nil
}

// firstPrompt is the text of the session's first prompt event, or "".
func firstPrompt(evs []decoded) string {
	for _, e := range evs {
		if e.Read && e.Rules.Kind == rules.KindPrompt {
			return e.Details.Message
		}
	}
	return ""
}

// sessionLocks holds a *sync.Mutex for each session dispatched, resumed,
// stopped, archived, removed, cleaned up, or checked at start-up, by ID.
var sessionLocks sync.Map

// lockSession keeps this process's commands that start or stop the agent of
// session id or delete its worktree, and the poller's start-up check of it,
// apart, and returns the unlock. The store alone can't: they also work on the
// session's pane and folder. Focus runs one TUI
// at a time (FR-033), and no other process does either.
func lockSession(id string) (unlock func()) {
	v, _ := sessionLocks.LoadOrStore(id, new(sync.Mutex))
	mu := v.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}
