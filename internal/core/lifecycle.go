package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Archiving, removing and cleaning up sessions (US13.2 to US13.6, FR-047 to
// FR-049; Phase 3 plan decisions 4 to 10 and 22). Each command holds the
// session's lock throughout, so of two on one session the second sees what the
// first left. None deletes uncommitted work: workspace.Remove refuses.

// Refusals of the lifecycle commands, each wrapped with the session it
// refuses. Remove and CleanUp also refuse with the workspace package's
// UncommittedError, UnpushedError and NotRemovableError.
var (
	// ErrNotDone refuses to clean up a session that isn't Done.
	ErrNotDone = errors.New("only a Done session can be cleaned up: mark it done first, or remove it")
	// ErrNotDoneStopped is ErrNotDone for a session the developer stopped.
	// Marking it done doesn't help: it stays Stopped, as rule 1 comes before
	// rule 2.
	ErrNotDoneStopped = errors.New("only a Done session can be cleaned up, and a stopped one stays Stopped even when marked done: remove it instead")
	// ErrCleanedUp refuses to clean up a session that has no worktree left.
	ErrCleanedUp = errors.New("it has no worktree left to clean up")
	// ErrRepoGone refuses to remove a worktree whose repository isn't where
	// the session says, so git can't check it or take it away.
	ErrRepoGone = errors.New("its repository is no longer there; archive the session instead")
)

// Archive puts a session out of every list and count (US13.6, FR-047). Its
// worktree and branch stay, and its ticket returns to the backlog when it is
// still open. An agent that still runs is stopped first, since it could
// otherwise wait on the developer unseen: a Done session stays Done, and any
// other shows Stopped. When the agent can't be stopped, the session is not
// archived. Archiving an archived session does nothing.
func (d *Dispatcher) Archive(ctx context.Context, id string) (store.Session, error) {
	defer lockSession(id)()

	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if s.Archived {
		return s, nil
	}
	refuse := func(err error) (store.Session, error) {
		return store.Session{}, fmt.Errorf("can't archive session %s: %w", id, err)
	}
	if err := d.ours(s); err != nil {
		return refuse(err)
	}
	if _, err := d.halt(ctx, s, false); err != nil {
		return refuse(err)
	}
	return d.Store.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.Archived = true
		return nil
	})
}

// AgentRuns reports whether the session's agent still runs, so that archiving
// it would stop it.
func (d *Dispatcher) AgentRuns(ctx context.Context, id string) (bool, error) {
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return false, err
	}
	if err := d.ours(s); err != nil {
		return false, fmt.Errorf("can't check session %s: %w", id, err)
	}
	runs, err := d.running(s)
	if err != nil {
		return false, fmt.Errorf("can't check session %s: %w", id, err)
	}
	return runs, nil
}

// Unarchive brings an archived session back to the lists, in the state its
// facts give now. Its ticket leaves the backlog again. Bringing back a session
// that isn't archived does nothing.
func (d *Dispatcher) Unarchive(ctx context.Context, id string) (store.Session, error) {
	defer lockSession(id)()

	sum := readSummary(ctx, d.Store, d.Drivers, id)
	s, changed, err := d.Store.UpdateSessionReading(ctx, id, func(r store.Reader, ss *store.Session) error {
		if !ss.Archived {
			return nil
		}
		ss.Archived = false
		return recompute(r, sum, ss, d.now())
	})
	if err != nil || !changed {
		return s, err
	}
	return d.notified(ctx)(s, nil)
}

// Removal is what CheckRemoval found: what the developer is asked from before
// a Remove or a CleanUp.
type Removal struct {
	Session store.Session
	// Running says the session's agent still runs, so it will be stopped.
	Running bool
	// HasWorktree says the session has a worktree. Without one, only its row
	// goes, and Work is empty.
	HasWorktree bool
	// Work is what removing the worktree and its branch would lose.
	Work workspace.RemovalCheck
}

// CheckRemoval says what a Remove or a CleanUp of the session would stop and
// lose. It changes nothing. It may ask the remotes, so it can take as long as
// a fetch.
func (d *Dispatcher) CheckRemoval(ctx context.Context, id string) (Removal, error) {
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return Removal{}, err
	}
	refuse := func(err error) (Removal, error) {
		return Removal{}, fmt.Errorf("can't check session %s: %w", id, err)
	}
	if err := d.ours(s); err != nil {
		return refuse(err)
	}
	out := Removal{Session: s, HasWorktree: s.WorktreePath != ""}
	if out.HasWorktree {
		if out.Work, _, err = d.checkWork(ctx, s); err != nil {
			return refuse(err)
		}
	}
	if out.Running, err = d.running(s); err != nil {
		return refuse(err)
	}
	return out, nil
}

// RemoveOptions are the developer's answers to what CheckRemoval found.
type RemoveOptions struct {
	// KeepBranch leaves the local branch, with its commits, in the
	// repository.
	KeepBranch bool
	// LoseCommit is the branch's commit whose unpushed commits the developer
	// agreed to lose, as Removal.Work.BranchHead gave it.
	LoseCommit string
}

// Removed says what a Remove or a CleanUp did.
type Removed struct {
	// Session is the session as it was before a Remove, and as stored after a
	// CleanUp.
	Session store.Session
	// Work is what became of the worktree and the branch.
	Work workspace.Removed
}

// Remove deletes a session: its worktree, its local branch unless opts keeps
// it, and its row with its history (US13.3 to US13.5, FR-048). An open ticket
// returns to the backlog.
//
// It refuses before it changes anything when the worktree has uncommitted
// work, or the branch has unpushed commits the developer didn't agree to lose.
// Then it stops the agent, and the worktree is checked again, since the agent
// may have written meanwhile. The row goes last, so whatever fails, the
// session is still there, and another Remove finishes the job. A session with
// no worktree only loses its row.
func (d *Dispatcher) Remove(ctx context.Context, id string, opts RemoveOptions) (Removed, error) {
	defer lockSession(id)()

	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return Removed{}, err
	}
	if err := d.ours(s); err != nil {
		return Removed{Session: s}, fmt.Errorf("can't remove session %s: %w", id, err)
	}
	work, err := d.tearDown(ctx, s, opts, false)
	out := Removed{Session: s, Work: work}
	if err != nil {
		return out, fmt.Errorf("can't remove session %s: %w", id, err)
	}
	if err := d.Store.DeleteSession(ctx, id); err != nil {
		return out, fmt.Errorf("the worktree of session %s is gone, but the session is not; remove it again to finish: %w", id, err)
	}
	return out, nil
}

// CleanUp deletes a Done session's worktree and, unless opts keeps it, its
// local branch, as Remove does and with the same refusals (US4.5, FR-049). The
// session stays in the list as Done, with no worktree and with its branch's
// name, so its pull request still shows. It refuses a session that isn't Done
// or was cleaned up already.
func (d *Dispatcher) CleanUp(ctx context.Context, id string, opts RemoveOptions) (Removed, error) {
	defer lockSession(id)()

	// The stored state may be older than the agent's window after a prompt.
	s, err := Recompute(ctx, d.Store, d.Drivers, id, d.now())
	if err != nil {
		return Removed{}, err
	}
	refuse := func(work workspace.Removed, err error) (Removed, error) {
		return Removed{Session: s, Work: work}, fmt.Errorf("can't clean up session %s: %w", id, err)
	}
	if err := d.ours(s); err != nil {
		return refuse(workspace.Removed{}, err)
	}
	if !isDone(s) {
		return refuse(workspace.Removed{}, notDone(s))
	}
	if s.WorktreePath == "" {
		return refuse(workspace.Removed{}, ErrCleanedUp)
	}
	work, err := d.tearDown(ctx, s, opts, true)
	if err != nil {
		return refuse(work, err)
	}
	out, _, err := d.Store.UpdateSessionReading(ctx, id, func(r store.Reader, ss *store.Session) error {
		ss.WorktreePath = ""
		// One that is Done by its merge stays so whatever a late event says:
		// there is nothing left for it to work on.
		ss.Done = true
		return recompute(r, transcriptSummary{}, ss, d.now())
	})
	if err != nil {
		return Removed{Session: s, Work: work},
			fmt.Errorf("the worktree of session %s is gone, but the session still names it; clean it up again to finish: %w", id, err)
	}
	return Removed{Session: out, Work: work}, nil
}

func isDone(s store.Session) bool { return s.State == StateName(rules.Done) }

// notDone is the refusal to clean up session s, which isn't Done, with advice
// that works for it.
func notDone(s store.Session) error {
	if s.Stopped {
		return ErrNotDoneStopped
	}
	return ErrNotDone
}

// running reports whether session s's agent still runs.
func (d *Dispatcher) running(s store.Session) (bool, error) {
	exit, err := d.Host.Exit(host.Target(targetOf(s)))
	if err != nil {
		return false, fmt.Errorf("read its pane: %w", err)
	}
	return exit == nil, nil
}

// halt stops session s's agent for good, when it still runs, and reports
// whether it did. The session is marked stopped first, as Stop does, and the
// permission requests it holds are released. A Done session isn't marked: that
// would turn it into Stopped, as rule 1 comes before rules 2 and 3. onlyDone
// refuses as notDone does when the session is no longer Done.
//
// A session that shows its agent at work, or waiting, though its pane is gone
// is marked stopped too, or it would show so for ever.
func (d *Dispatcher) halt(ctx context.Context, s store.Session, onlyDone bool) (stopped bool, err error) {
	running, err := d.running(s)
	if err != nil {
		return false, err
	}
	if !running {
		if st, ok := ParseStatus(s.State, s.Reason); ok && st.State != rules.Working && st.State != rules.Blocked {
			return false, nil
		}
	}
	_, err = d.Store.UpdateSessionWriting(ctx, s.ID, func(w store.Writer, ss *store.Session) error {
		at := d.now()
		// Its pull request may have merged since it was read.
		if err := recompute(w.Reader, transcriptSummary{}, ss, at); err != nil {
			return err
		}
		if !isDone(*ss) {
			if onlyDone {
				return notDone(*ss)
			}
			ss.Stopped = true
			if err := w.AppendEvent(FocusEvent(s.ID, rules.KindStop, Details{}, at)); err != nil {
				return err
			}
		}
		if _, err := w.ReleaseHeld(s.ID, store.RequestKindPermission, at); err != nil {
			return err
		}
		return recompute(w.Reader, transcriptSummary{}, ss, at)
	})
	if err != nil || !running {
		return false, err
	}
	if err := d.Host.Stop(host.Target(targetOf(s))); err != nil {
		return false, fmt.Errorf("stopping its agent failed: %w", err)
	}
	return true, nil
}

// checkWork is the workspace's check of session s's worktree, with the head of
// its pull request when that merged.
func (d *Dispatcher) checkWork(ctx context.Context, s store.Session) (check workspace.RemovalCheck, mergedHead string, err error) {
	if fi, err := os.Stat(s.RepoPath); errors.Is(err, os.ErrNotExist) || err == nil && !fi.IsDir() {
		return check, "", fmt.Errorf("%w (%s)", ErrRepoGone, s.RepoPath)
	}
	pr, err := sessionPR(func(repo, branch string) (store.PullRequest, error) { return d.Store.GetPR(ctx, repo, branch) }, s)
	if err != nil {
		return check, "", err
	}
	if merged(pr) {
		mergedHead = pr.HeadSHA
	}
	check, err = d.Workspaces.CheckRemoval(WorktreeOf(s), mergedHead)
	var not *workspace.NotRemovableError
	if err != nil && !errors.As(err, &not) {
		if _, serr := os.Stat(filepath.Join(s.RepoPath, ".git")); errors.Is(serr, os.ErrNotExist) {
			err = fmt.Errorf("%w (%s): %v", ErrRepoGone, s.RepoPath, err)
		}
	}
	return check, mergedHead, err
}

// tearDown is what Remove and CleanUp share: it checks the worktree, stops the
// agent, removes the worktree and the branch, and clears the pane, which a
// dead agent leaves behind. The caller holds the session's lock and then
// deletes or changes the row. The error says what is left.
func (d *Dispatcher) tearDown(ctx context.Context, s store.Session, opts RemoveOptions, onlyDone bool) (workspace.Removed, error) {
	var done workspace.Removed
	if s.WorktreePath == "" {
		if _, err := d.halt(ctx, s, onlyDone); err != nil {
			return done, err
		}
		return done, d.clearPane(s)
	}

	w, withBranch := WorktreeOf(s), !opts.KeepBranch
	check, mergedHead, err := d.checkWork(ctx, s)
	if err != nil {
		return done, err
	}
	if err := check.Refusal(w, withBranch, opts.LoseCommit); err != nil {
		return done, err
	}
	stopped, err := d.halt(ctx, s, onlyDone)
	if err != nil {
		return done, err
	}
	// Remove makes the check again itself.
	done, err = d.Workspaces.Remove(w, withBranch, workspace.RemoveOptions{MergedHead: mergedHead, LoseCommit: opts.LoseCommit})
	switch {
	case err == nil:
	case done.Worktree || check.WorktreeGone:
		left := ""
		if withBranch && !done.Branch && check.BranchHead != "" {
			left = ", but its branch " + s.Branch + " is left"
		}
		return done, fmt.Errorf("its worktree is gone%s; do it again to finish: %w", left, err)
	case stopped:
		return done, fmt.Errorf("its agent is stopped, and the session, its worktree and its branch are kept: %w", err)
	default:
		return done, err
	}
	if err := d.clearPane(s); err != nil {
		return done, fmt.Errorf("its worktree is gone; do it again to finish: %w", err)
	}
	return done, nil
}

// clearPane closes the pane of session s, whose agent has ended. One that is
// gone already is no error.
func (d *Dispatcher) clearPane(s store.Session) error {
	if err := d.Host.Stop(host.Target(targetOf(s))); err != nil {
		return fmt.Errorf("closing its pane failed: %w", err)
	}
	return nil
}
