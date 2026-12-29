package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Archiving, removing and cleaning up sessions (spec.md, J5.6, US4.5, US13.2
// to US13.6, FR-047 to FR-049; Phase 3 plan decisions 4 to 11 and 25). A
// archives the selected session, or brings it back on the Archived tab; X
// removes it; c cleans up a Done one. What each would stop and lose is
// checked off the UI goroutine first, and asked about.

// LifecycleTimeout bounds one check, archive, removal or cleanup. Each may
// ask several remotes, and core checks again before it removes anything.
const LifecycleTimeout = 2 * time.Minute

// ArchiveQuestion is what archiving a session whose agent runs asks first;
// %s is the session.
const ArchiveQuestion = "Archive %s? This stops its agent; its worktree and branch stay. [y/N] "

// The texts of the Archived tab and of the panel; Keys.Text fills in the
// keys.
const (
	// NoArchivedText is what the Archived tab says when it is empty.
	NoArchivedText = "No archived sessions. {archive} on the Running tab archives the selected one, which then shows here: {tab-running} goes there."
	// ArchivedText is under what an archived session shows in the panel.
	ArchivedText = "Archived: {archive} brings it back, {remove} removes it."
	// CleanUpText is under a Done session's output while it has a worktree.
	CleanUpText = "{clean-up} cleans up its worktree and branch; the session stays, as Done."
	// CleanedUpText is what the panel says of a session that was cleaned up.
	CleanedUpText = "Cleaned up: its worktree is gone."
)

// The messages of archiving, removing and cleaning up.
type (
	// archiveChecked says the agent of a session to archive still runs, so
	// the developer is asked first.
	archiveChecked struct{ id, name string }
	// removalChecked is what the check before a removal or a cleanup found.
	removalChecked struct {
		job   removal
		found core.Removal
		err   error
	}
	// lifecycleDone is the end of an archive, a removal or a cleanup.
	lifecycleDone struct {
		id           string
		done, failed string
		err          error
	}
)

// removal is a removal or a cleanup of one session, from its key to its end.
type removal struct {
	id, name string
	// clean cleans the session up, which keeps it; otherwise it is removed.
	clean bool
	// offered says that Focus asks by itself, after m, and no key was pressed.
	offered bool
}

// lifecycleActions are the view's archive, remove and clean up.
func (v *ProjectView) lifecycleActions() []Action {
	in := []ViewID{Project}
	return []Action{
		{Name: "archive", Views: in, Keys: []string{"A"}, Hint: "archive", HintNow: v.archiveHint, Run: v.archive},
		{Name: "remove", Views: in, Keys: []string{"X"}, Hint: "remove", Run: v.remove},
		{Name: "clean-up", Views: in, Keys: []string{"c"}, Hint: "clean up", Run: v.cleanUp},
	}
}

func (v *ProjectView) archiveHint() string {
	if v.onTab(archivedPage) {
		return "bring back"
	}
	return ""
}

// cleanedUp reports whether session r is Done and its worktree was cleaned
// up. Its branch's name stays, and its pull request is found by it.
func cleanedUp(r sessionRow) bool {
	st, ok := r.status()
	s := r.sd.session
	return ok && st.State == rules.Done && s.WorktreePath == "" && s.Branch != ""
}

// occupied says that session id is in the middle of a check, a resume, a
// removal or the like, and reports whether it is.
func (v *ProjectView) occupied(m *Model, id, name string) bool {
	what := v.busy[id]
	if v.resuming[id] {
		what = "resumed"
	}
	if what == "" {
		return false
	}
	m.Inform(fmt.Sprintf("%s is still being %s", name, what))
	return true
}

func (v *ProjectView) setBusy(id, what string) {
	if v.busy == nil {
		v.busy = map[string]string{}
	}
	v.busy[id] = what
}

// lifecycle runs one command on session id off the UI goroutine, with the
// session busy with what until its message comes.
func (v *ProjectView) lifecycle(id, what string, run func(ctx context.Context, s Steer) tea.Msg) tea.Cmd {
	v.setBusy(id, what)
	s := v.opts.Steer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), LifecycleTimeout)
		defer cancel()
		return run(ctx, s)
	}
}

// archive is A: it archives the selected session, at once when its agent has
// ended and after a question when it runs (plan decision 9). On the Archived
// tab it brings the session back (decision 10).
func (v *ProjectView) archive(m *Model) tea.Cmd {
	verb := "archive"
	if v.onTab(archivedPage) {
		verb = "restore"
	}
	r, ok := v.target(m, "archive", verb)
	if !ok || !v.canSteer(m) {
		return nil
	}
	id, name := r.sd.session.ID, label(r.sd.session)
	if v.occupied(m, id, name) {
		return nil
	}
	if r.sd.session.Archived {
		return v.lifecycle(id, "brought back", func(ctx context.Context, s Steer) tea.Msg {
			_, err := s.Unarchive(ctx, id)
			return lifecycleDone{id: id, done: "Brought " + name + " back to the Running tab", failed: "Couldn't bring " + name + " back", err: err}
		})
	}
	st := m.Store()
	return v.lifecycle(id, "archived", func(ctx context.Context, s Steer) tea.Msg {
		runs, err := s.AgentRuns(ctx, id)
		switch {
		case err != nil:
			return lifecycleDone{id: id, failed: "Couldn't archive " + name, err: err}
		case runs:
			return archiveChecked{id: id, name: name}
		}
		return runArchive(ctx, s, st, id, name)
	})
}

// runArchive archives session id. The message says that the worktree and
// branch stay only for a session that has a worktree: a cleaned-up one
// doesn't.
func runArchive(ctx context.Context, s Steer, st *store.Store, id, name string) tea.Msg {
	out, err := s.Archive(ctx, id)
	done := "Archived " + name
	switch {
	case err != nil: // failed is shown, not done.
	case inBacklog(ctx, st, out):
		done += "; its ticket is back in the backlog"
	case out.WorktreePath != "":
		done += "; its worktree and branch stay"
	}
	return lifecycleDone{id: id, done: done, failed: "Couldn't archive " + name, err: err}
}

// inBacklog reports whether session s's ticket is in the backlog now. It is
// only for the message, so a store that can't be read says no.
func inBacklog(ctx context.Context, st *store.Store, s store.Session) bool {
	if st == nil || s.TicketNumber == 0 {
		return false
	}
	b, err := st.Backlog(ctx, s.Project)
	if err != nil {
		return false
	}
	for _, t := range b.Tickets {
		if t.Number == s.TicketNumber && strings.EqualFold(t.Repo, s.TicketRepoName()) {
			return true
		}
	}
	return false
}

// isYes reports whether the answer to a [y/N] question is a yes: only y or
// yes is.
func isYes(text string) bool {
	switch strings.ToLower(strings.TrimSpace(text)) {
	case "y", "yes":
		return true
	}
	return false
}

// remove is X: it removes the selected session with its worktree and branch
// (US13.3 to US13.5).
func (v *ProjectView) remove(m *Model) tea.Cmd {
	r, ok := v.target(m, "remove", "remove")
	if !ok {
		return nil
	}
	return v.checkRemoval(m, removal{id: r.sd.session.ID, name: label(r.sd.session)})
}

// cleanUp is c: it deletes the worktree and branch of the selected Done
// session, which stays in the list (US4.5, FR-049).
func (v *ProjectView) cleanUp(m *Model) tea.Cmd {
	r, ok := v.target(m, "clean-up", "clean up after")
	if !ok || v.refuse(m, "clean-up", r) {
		return nil
	}
	return v.checkRemoval(m, removal{id: r.sd.session.ID, name: label(r.sd.session), clean: true})
}

// checkRemoval looks at what j would stop and lose, for receiveLifecycle to
// ask about. An offer leaves the message of what led to it.
func (v *ProjectView) checkRemoval(m *Model, j removal) tea.Cmd {
	if !v.canSteer(m) || v.occupied(m, j.id, j.name) {
		return nil
	}
	if !j.offered {
		m.Inform("Checking " + j.name + " for work that would be lost…")
	}
	return v.lifecycle(j.id, "checked", func(ctx context.Context, s Steer) tea.Msg {
		found, err := s.CheckRemoval(ctx, j.id)
		return removalChecked{job: j, found: found, err: err}
	})
}

// receiveLifecycle takes the messages of archiving, removing and cleaning up.
// A check that comes back after the developer moved on asks nothing.
func (v *ProjectView) receiveLifecycle(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case archiveChecked:
		delete(v.busy, msg.id)
		if !v.stillOn(m, msg.id) {
			m.Inform(v.text("Didn't archive %s: you moved on while Focus checked it. {archive} tries again.", msg.name))
			return nil
		}
		return v.askArchive(m, msg.id, msg.name)
	case removalChecked:
		delete(v.busy, msg.job.id)
		return v.removalFound(m, msg)
	case lifecycleDone:
		delete(v.busy, msg.id)
		delete(v.peek.output, msg.id)
		if msg.err != nil {
			m.Fail(msg.failed + ": " + oneLine(msg.err.Error()))
		} else {
			m.Inform(msg.done)
		}
		return m.Reload()
	}
	return nil
}

// askArchive asks before it stops a running agent.
func (v *ProjectView) askArchive(m *Model, id, name string) tea.Cmd {
	st := m.Store()
	return m.StartInput(Prompt{
		Label: fmt.Sprintf(ArchiveQuestion, name),
		OnSubmit: func(m *Model, text string) tea.Cmd {
			if !isYes(text) {
				m.Inform("Nothing archived")
				return nil
			}
			return v.lifecycle(id, "archived", func(ctx context.Context, s Steer) tea.Msg {
				return runArchive(ctx, s, st, id, name)
			})
		},
		OnCancel: func(m *Model) { m.Inform("Nothing archived") },
	})
}

// action is the action that starts the job.
func (j removal) action() string {
	if j.clean {
		return "clean-up"
	}
	return "remove"
}

// nothing is the message of a job the developer called off.
func (j removal) nothing() string {
	if j.clean {
		return "Nothing cleaned up: " + j.name + " keeps its worktree and branch"
	}
	return "Nothing removed"
}

// removalFound says what stands in the way of the job, or asks its first
// question. An offer to a developer who moved on says nothing.
func (v *ProjectView) removalFound(m *Model, msg removalChecked) tea.Cmd {
	j, on := msg.job, v.stillOn(m, msg.job.id)
	verb := "remove"
	if j.clean {
		verb = "clean up"
	}
	switch {
	case j.offered && !on:
		return nil
	case msg.err != nil:
		m.Fail(fmt.Sprintf("Can't %s %s: %s", verb, j.name, oneLine(msg.err.Error())))
		return nil
	case !on:
		m.Inform(fmt.Sprintf("Didn't %s %s: you moved on while Focus checked it. %s tries again.", verb, j.name, v.keys.Label(Project, j.action())))
		return nil
	case msg.found.Work.HasUncommitted():
		m.Inform(j.uncommitted(v.keys, msg.found))
		return nil
	}
	return m.StartInput(Prompt{
		Label: j.question(msg.found),
		Short: j.shortQuestion(msg.found),
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch {
			case !isYes(text):
				m.Inform(j.nothing())
				return nil
			case branchGoes(msg.found) && !msg.found.Work.Pushed():
				return v.askBranch(m, j, msg.found)
			}
			return v.runRemoval(m, j, core.RemoveOptions{})
		},
		OnCancel: func(m *Model) { m.Inform(j.nothing()) },
	})
}

// uncommitted says that the session has work Focus never deletes, and what
// to do instead (US13.3). A narrow status line cuts the end off, so that the
// session was kept, and the key that archives it, come first.
func (j removal) uncommitted(k Keys, found core.Removal) string {
	why := oneLine(found.Work.UncommittedText()) + ", so nothing was removed"
	switch {
	case j.clean:
		return k.Text(Project, "Kept %s: %s; {clean-up} cleans it up once that is committed or gone", j.name, why)
	case found.Session.Archived:
		return fmt.Sprintf("Kept %s: %s", j.name, why)
	}
	return fmt.Sprintf("Kept %s: %s archives it. It has %s", j.name, k.Tight(Project, "archive"), why)
}

// branchGoes reports whether the job deletes a branch: there is one, and no
// other worktree has it checked out.
func branchGoes(found core.Removal) bool {
	return found.HasWorktree && found.Work.BranchHead != "" && found.Work.CheckedOutAt == ""
}

// question is the job's first question: what goes, and what else the
// developer should know of.
func (j removal) question(found core.Removal) string {
	w := found.Work
	var goes, also []string
	if found.HasWorktree && !w.WorktreeGone {
		goes = append(goes, "worktree")
	}
	if branchGoes(found) {
		goes = append(goes, "branch "+oneLine(found.Session.Branch))
	}
	what := strings.Join(goes, " and ")
	var ask string
	switch {
	case j.clean && what == "":
		ask = fmt.Sprintf("Clean up %s? Its worktree is gone already.", j.name)
	case j.offered:
		ask = fmt.Sprintf("%s is done. Clean up its %s? The session stays.", j.name, what)
	case j.clean:
		ask = fmt.Sprintf("Clean up %s: delete its %s? The session stays.", j.name, what)
	case what == "":
		ask = fmt.Sprintf("Remove %s? It has no worktree.", j.name)
	default:
		ask = fmt.Sprintf("Remove %s with its %s?", j.name, what)
	}
	if found.Running {
		also = append(also, "Its agent will stop.")
	}
	switch {
	case w.Ignored == 1:
		also = append(also, "1 file git ignores goes too.")
	case w.Ignored > 1:
		also = append(also, fmt.Sprintf("%d files git ignores go too.", w.Ignored))
	}
	if w.CheckedOutAt != "" {
		also = append(also, fmt.Sprintf("Its branch stays: %s has it checked out.", oneLine(w.CheckedOutAt)))
	}
	return strings.Join(append(append([]string{ask}, also...), "[y/N] "), " ")
}

// shortQuestion is question for a line it doesn't fit, such as one of 80
// columns. That the agent stops comes last, where fitLabel never cuts.
func (j removal) shortQuestion(found core.Removal) string {
	w := found.Work
	var goes, also []string
	if found.HasWorktree && !w.WorktreeGone {
		goes = append(goes, "worktree")
	}
	if branchGoes(found) {
		goes = append(goes, "branch")
	}
	ask := "Remove " + j.name
	if j.clean {
		ask = "Clean up " + j.name
	}
	if len(goes) > 0 {
		ask += ": " + strings.Join(goes, ", ")
	}
	if w.CheckedOutAt != "" {
		also = append(also, "branch stays")
	}
	switch {
	case w.Ignored == 1:
		also = append(also, "1 ignored file goes")
	case w.Ignored > 1:
		also = append(also, fmt.Sprintf("%d ignored files go", w.Ignored))
	}
	if found.Running {
		also = append(also, "agent stops")
	}
	if j.clean && len(also) == 0 {
		also = append(also, "session stays")
	}
	if len(also) == 0 {
		return ask + "? [y/N] "
	}
	return ask + "? " + strings.Join(also, ", ") + ". [y/N] "
}

// branchQuestion asks about a branch whose commits are, or may be, nowhere
// else (US13.4).
func branchQuestion(found core.Removal) string {
	branch, w := oneLine(found.Session.Branch), found.Work
	const ask = " Delete the branch too? [y/N] "
	switch {
	case errors.Is(w.CantTell, workspace.ErrStale):
		return "Focus couldn't check whether " + branch + " has commits that are on no remote: a remote didn't answer." + ask
	case w.CantTell != nil:
		return "Focus couldn't check whether " + branch + " has commits that are on no remote: " + oneLine(w.CantTell.Error()) + "." + ask
	case w.Unpushed == 1:
		return branch + " has 1 commit that is on no remote." + ask
	}
	return fmt.Sprintf("%s has %d commits that are on no remote.%s", branch, w.Unpushed, ask)
}

// askBranch asks the job's second question. Anything but a yes keeps the
// branch and does the rest; Esc calls everything off. A yes covers the
// commit just checked, so core refuses when the branch has moved since.
func (v *ProjectView) askBranch(m *Model, j removal, found core.Removal) tea.Cmd {
	return m.StartInput(Prompt{
		Label: branchQuestion(found),
		OnSubmit: func(m *Model, text string) tea.Cmd {
			if isYes(text) {
				return v.runRemoval(m, j, core.RemoveOptions{LoseCommit: found.Work.BranchHead})
			}
			return v.runRemoval(m, j, core.RemoveOptions{KeepBranch: true})
		},
		OnCancel: func(m *Model) { m.Inform(j.nothing()) },
	})
}

// runRemoval removes the session or cleans it up.
func (v *ProjectView) runRemoval(m *Model, j removal, opts core.RemoveOptions) tea.Cmd {
	what, failed := "removed", "Couldn't remove "+j.name
	m.Inform("Removing " + j.name + "…")
	if j.clean {
		what, failed = "cleaned up", "Couldn't clean up "+j.name
		m.Inform("Cleaning up " + j.name + "…")
	}
	st := m.Store()
	return v.lifecycle(j.id, what, func(ctx context.Context, s Steer) tea.Msg {
		run := s.Remove
		if j.clean {
			run = s.CleanUp
		}
		out, err := run(ctx, j.id, opts)
		done := j.did(out, opts.KeepBranch)
		if err == nil && !j.clean && inBacklog(ctx, st, out.Session) {
			done += "; its ticket is back in the backlog"
		}
		return lifecycleDone{id: j.id, done: done, failed: failed, err: err}
	})
}

// did says what the job removed, and the branches that stay.
func (j removal) did(out core.Removed, keptBranch bool) string {
	var gone []string
	if out.Work.Worktree {
		gone = append(gone, "worktree")
	}
	if out.Work.Branch {
		gone = append(gone, "branch")
	}
	text := "Removed " + j.name
	if j.clean {
		text = "Cleaned up " + j.name
	}
	if len(gone) > 0 {
		text += " with its " + strings.Join(gone, " and ")
		if j.clean {
			text = "Cleaned up " + j.name + ": its " + strings.Join(gone, " and ") + " went"
		}
	}
	var stay []string
	if b := out.Session.Branch; b != "" && (keptBranch || out.Work.BranchKept != "") {
		stay = append(stay, oneLine(b))
	}
	for _, b := range out.Work.OtherBranches {
		stay = append(stay, oneLine(b))
	}
	switch len(stay) {
	case 0:
		return text
	case 1:
		return text + "; branch " + stay[0] + " stays"
	}
	return text + "; branches " + strings.Join(stay, ", ") + " stay"
}
