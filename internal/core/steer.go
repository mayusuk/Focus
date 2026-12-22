package core

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Steering a session from the panel (J3, US3.1, US3.2, US3.6, US4.5 to US4.7,
// FR-017, FR-020, FR-041, FR-042, FR-050). Each command changes the store
// and recomputes the session, so its row shows the result at once. Text goes
// into the agent's pane through the host's paste buffer (plan.md K6), and
// after a prompt mark (K15), so the finish signal must come again.

// Refusals of the steering commands. Each is wrapped with the session it
// refuses, so errors.Is tells them apart and the message names the fix.
var (
	// ErrEmptyText refuses a reply or follow-up with nothing in it.
	ErrEmptyText = errors.New("nothing to send: the text is empty")
	// ErrNotRunning refuses a prompt to a Failed or Stopped session, whose
	// agent is no longer running: Resume starts it again.
	ErrNotRunning = errors.New("its agent is not running; resume the session first")
	// ErrSessionDone refuses a prompt to a Done session.
	ErrSessionDone = errors.New("it is done")
	// ErrPermissionWaiting refuses text while a permission prompt waits:
	// pasted text and Enter would answer the agent's dialog.
	ErrPermissionWaiting = errors.New("a permission prompt is waiting; approve or deny it, or attach to answer it")
	// ErrStillWorking refuses a prompt to a Working session: a new mark in
	// the middle of a turn would let that turn's own finish count for the
	// new prompt, before the agent has read it.
	ErrStillWorking = errors.New("its agent is still working; wait until it stops, or attach to type into it")
	// ErrUnreachable refuses a session Focus can't reach: one on another
	// host, one started outside Focus, or one with no tmux target. Outside
	// sessions are Phase 4.
	ErrUnreachable = errors.New("Focus can't reach its agent")
	// ErrNoPR refuses a failed check for a branch with no pull request.
	ErrNoPR = errors.New("its branch has no pull request")
	// ErrNoFailedCheck refuses a check the pull request has no failure for.
	ErrNoFailedCheck = errors.New("its pull request has no failed check by that name")
)

// FailedCheckPrompt is the prompt SendFailedCheck sends: what failed, what to
// do, then the check's log.
func FailedCheckPrompt(check, log string) string {
	return fmt.Sprintf("The pull request check %s failed. Fix it and push again.\n\n%s", check, strings.TrimRight(log, "\n"))
}

// Reply sends text to a session's agent, as the panel does for a Blocked
// session (US3.1, FR-017): a new prompt mark, then the text pasted into its
// pane. The session shows Working at once. It refuses empty text, a session
// whose agent is not running (Failed or Stopped: Resume comes first), a
// Done session, one with a permission prompt waiting, a Working one, and
// one Focus can't reach.
func (d *Dispatcher) Reply(ctx context.Context, id, text string) (store.Session, error) {
	return d.send(ctx, id, text)
}

// FollowUp sends a follow-up prompt to a Ready for review session (US3.2,
// FR-041). It is Reply under the panel's other name: the new mark means the
// workflow's finish signal must come again, so an open pull request alone no
// longer makes the session Ready for review.
func (d *Dispatcher) FollowUp(ctx context.Context, id, text string) (store.Session, error) {
	return d.send(ctx, id, text)
}

// send checks that session id can take text, takes the prompt mark, then
// pastes the text. The mark comes first, so the agent's first event after
// the paste is never before it.
func (d *Dispatcher) send(ctx context.Context, id, text string) (store.Session, error) {
	if strings.TrimSpace(text) == "" {
		return store.Session{}, ErrEmptyText
	}
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	if err := promptable(s); err != nil {
		return store.Session{}, err
	}
	return d.prompt(ctx, s, text)
}

// prompt takes the mark and pastes text into session s's pane. If the paste
// fails, the error says so; the session then falls to Blocked: unclear when
// the mid-turn window closes, so the developer can send again.
func (d *Dispatcher) prompt(ctx context.Context, s store.Session, text string) (store.Session, error) {
	out, err := d.Prompt(ctx, s.ID, text)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.Host.Paste(host.Target(s.TmuxTarget), text); err != nil {
		return out, fmt.Errorf("send to session %s: the text didn't reach its agent: %w", s.ID, err)
	}
	return out, nil
}

// reachable refuses a session this Focus can't send keys to: one on another
// host or started outside Focus, which Phase 4 brings, or one with no tmux
// target.
func (d *Dispatcher) reachable(s store.Session) error {
	if err := d.ours(s); err != nil {
		return err
	}
	if s.TmuxTarget == "" {
		return fmt.Errorf("session %s has no tmux target: %w", s.ID, ErrUnreachable)
	}
	return nil
}

// ours refuses a session on another host or started outside Focus.
func (d *Dispatcher) ours(s store.Session) error {
	switch {
	case s.Host != d.Host.Where():
		return fmt.Errorf("session %s runs on %q, not %s: %w", s.ID, s.Host, d.Host.Where(), ErrUnreachable)
	case s.Origin != store.OriginFocus:
		return fmt.Errorf("session %s was started outside Focus; use the terminal it runs in: %w", s.ID, ErrUnreachable)
	}
	return nil
}

// promptable refuses a prompt to a session that can't take one, by its
// stored state.
func promptable(s store.Session) error {
	st, ok := ParseStatus(s.State, s.Reason)
	if !ok {
		return nil // not yet recomputed: it was just dispatched
	}
	switch {
	case st.State == rules.Failed || st.State == rules.Stopped:
		return fmt.Errorf("can't send to session %s, which is %s: %w", s.ID, st.State, ErrNotRunning)
	case st.State == rules.Done:
		return fmt.Errorf("can't send to session %s: %w", s.ID, ErrSessionDone)
	case st.State == rules.Blocked && st.Reason == rules.Permission:
		return fmt.Errorf("can't send to session %s: %w", s.ID, ErrPermissionWaiting)
	case st.State == rules.Working:
		return fmt.Errorf("can't send to session %s: %w", s.ID, ErrStillWorking)
	}
	return nil
}

// Approve allows a held permission request from the panel (US3.1, FR-017,
// K7). A request that is no longer held gets ErrNotWaiting, which says to
// attach.
func (d *Dispatcher) Approve(ctx context.Context, requestID string) (store.Session, error) {
	return d.answer(ctx, requestID, true, "")
}

// Deny denies a held permission request, with a note the model sees.
func (d *Dispatcher) Deny(ctx context.Context, requestID, note string) (store.Session, error) {
	return d.answer(ctx, requestID, false, note)
}

func (d *Dispatcher) answer(ctx context.Context, requestID string, allow bool, note string) (store.Session, error) {
	r, err := d.Store.GetRequest(ctx, requestID)
	if errors.Is(err, store.ErrNotFound) {
		return store.Session{}, ErrNotWaiting
	}
	if err != nil {
		return store.Session{}, err
	}
	s, err := d.Store.GetSession(ctx, r.Session)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	return d.notified(ctx)(Answer(ctx, d.Store, d.Drivers, requestID, allow, note, d.now()))
}

// Stop stops a session (US3.6, FR-020). It sets the stopped flag first, so
// the session shows Stopped at once (rule 1), releases any permission
// request it holds, then stops its pane on the host. The worktree and branch
// stay. Stopping a session whose agent already exited still sets the flag.
//
// It holds the session's lock throughout. The host names a pane by its
// session, so a stop still waiting for the old agent would otherwise kill the
// one a resume starts meanwhile, and one that came between a resume's record
// and its start would find no pane to stop.
func (d *Dispatcher) Stop(ctx context.Context, id string) (store.Session, error) {
	defer lockSession(id)()

	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	at := d.now()
	if _, err := d.Store.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.Stopped = true
		return nil
	}); err != nil {
		return store.Session{}, err
	}
	if _, err := d.Store.AppendEvent(ctx, FocusEvent(id, rules.KindStop, Details{}, at)); err != nil {
		return store.Session{}, err
	}
	if _, err := Release(ctx, d.Store, d.Drivers, id, at); err != nil {
		return store.Session{}, err
	}
	out, err := d.notified(ctx)(Recompute(ctx, d.Store, d.Drivers, id, at))
	if err != nil {
		return store.Session{}, err
	}
	if err := d.Host.Stop(host.Target(s.TmuxTarget)); err != nil {
		return out, fmt.Errorf("session %s is marked stopped, but stopping its agent failed: %w", id, err)
	}
	return out, nil
}

// MarkDone marks a session done (FR-050): it shows Done (rule 2), whatever
// its agent does. CleanUp then takes its worktree and branch away.
func (d *Dispatcher) MarkDone(ctx context.Context, id string) (store.Session, error) {
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	if _, err := d.Store.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.Done = true
		return nil
	}); err != nil {
		return store.Session{}, err
	}
	return d.notified(ctx)(Recompute(ctx, d.Store, d.Drivers, id, d.now()))
}

// SendFailedCheck sends a failed pull request check to the session's agent
// (US4.6, US4.7, FR-042): it asks the code host for the branch's pull
// request, which it stores, and the check's log, then sends
// FailedCheckPrompt as a reply. The session returns to Working, and its
// finish signal must come again. It refuses as Reply does, and a branch
// with no pull request or no failed check named check.
func (d *Dispatcher) SendFailedCheck(ctx context.Context, id, check string) (store.Session, error) {
	if d.CodeHost == nil {
		return store.Session{}, errors.New("can't send a failed check: no code host")
	}
	s, err := d.Store.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	if err := d.reachable(s); err != nil {
		return store.Session{}, err
	}
	if err := promptable(s); err != nil {
		return store.Session{}, err
	}
	repo, err := githubRepo(s.Repo)
	if err != nil {
		return store.Session{}, err
	}
	pr, err := d.CodeHost.PRForBranch(ctx, repo, s.Branch)
	if err != nil {
		return store.Session{}, fmt.Errorf("read the pull request for %s: %w", s.Branch, err)
	}
	if pr == nil {
		return store.Session{}, fmt.Errorf("can't send check %q to session %s: %w", check, s.ID, ErrNoPR)
	}
	if err := savePR(ctx, d.Store, s.Repo, s.Branch, pr, pr.FetchedAt, s.ID); err != nil {
		return store.Session{}, err
	}
	if !hasFailed(pr.Checks, check) {
		return store.Session{}, fmt.Errorf("can't send check %q to session %s: %w", check, s.ID, ErrNoFailedCheck)
	}
	log, err := d.CodeHost.FailedCheckLog(ctx, *pr, check)
	if err != nil {
		return store.Session{}, fmt.Errorf("read the log of check %q: %w", check, err)
	}
	return d.prompt(ctx, s, FailedCheckPrompt(check, log))
}

// hasFailed reports whether a check named name failed.
func hasFailed(checks []codehost.Check, name string) bool {
	for _, c := range checks {
		if c.Name == name && c.Result() == codehost.Failed {
			return true
		}
	}
	return false
}
