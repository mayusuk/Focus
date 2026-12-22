//go:build integration

package e2e

import (
	"path/filepath"
	"testing"
)

// TestRemove is US13.3 to US13.5: X never deletes uncommitted work, asks
// before it deletes commits that are on no remote, and removes a session
// whose work is pushed without a second question.
func TestRemove(t *testing.T) {
	w := newWorld(t, projectSpec{name: "shop", repos: []repoSpec{{name: "api", tickets: []ticketSpec{
		{number: 1, title: "Cache the prices"},
		{number: 2, title: "Move the port"},
		{number: 3, title: "Rename the queue"},
		{number: 4, title: "Trim the logs", pr: 34},
	}}}})
	w.script("shop", "api", 1, "prompt", "ask Which cache should I use?", "wait")
	w.script("shop", "api", 2, "prompt", "commit", "ask Which port should I use?", "wait")
	w.script("shop", "api", 3, "prompt", "commit", "ask Which name should I use?", "wait")
	w.script("shop", "api", 4, "prompt", "commit", "push", "ask I pushed it and opened a pull request.", "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatch(1, "Cache the prices")
	u.waitSession(waitDeadline, 1, "Cache the prices", "Blocked: question")
	u.dispatch(2, "Move the port")
	u.waitSession(waitDeadline, 2, "Move the port", "Blocked: question")
	u.dispatch(3, "Rename the queue")
	u.waitSession(waitDeadline, 3, "Rename the queue", "Blocked: question")
	u.dispatch(4, "Trim the logs")
	u.waitSession(waitDeadline, 4, "Trim the logs", "Ready for review")
	u.waitText("Backlog (0)")

	// An uncommitted file: refused, with nothing asked and nothing gone.
	draft := filepath.Join(w.worktree("shop", "api", 1), "draft.txt")
	w.writeFile(draft, "not committed\n")
	u.find("#1 Cache the prices")
	u.press("X")
	u.waitStatus("Kept #1: A archives it. It has 1 uncommitted file, so nothing was removed")
	if !w.exists(draft) {
		t.Errorf("%s is gone, though the removal was refused", draft)
	}
	if id := w.session("api", 1); !w.paneAlive(id) {
		t.Error("the refused removal stopped the agent")
	}

	// A commit on no remote: n keeps the branch, and removes the rest.
	head := w.branchHead("api", 2)
	if head == "" {
		t.Fatal("#2 has no branch")
	}
	u.find("#2 Move the port")
	u.press("X")
	u.waitText("Remove #2 with its worktree and branch pr-#2? Its agent will stop. [y/N]")
	u.answer("y")
	u.waitText("pr-#2 has 1 commit that is on no remote. Delete the branch too? [y/N]")
	u.answer("n")
	u.waitStatus("Removed #2 with its worktree; branch pr-#2 stays; its ticket is back in the backlog")
	u.waitText("Backlog (1)")
	if dir := w.worktree("shop", "api", 2); w.exists(dir) {
		t.Errorf("the worktree %s is still there", dir)
	}
	if got := w.branchHead("api", 2); got != head {
		t.Errorf("the branch kept is at %q, want its commit %s", got, head)
	}

	// The same, and y deletes the branch with its commit.
	u.find("#3 Rename the queue")
	u.press("X")
	u.waitText("Remove #3 with its worktree and branch pr-#3?")
	u.answer("y")
	u.waitText("pr-#3 has 1 commit that is on no remote. Delete the branch too? [y/N]")
	u.answer("y")
	u.waitStatus("Removed #3 with its worktree and branch; its ticket is back in the backlog")
	u.waitText("Backlog (2)")
	w.checkGone("shop", "api", 3)

	// Everything pushed: one question, and the pushed branch stays on GitHub.
	u.find("#4 Trim the logs")
	u.press("X")
	u.waitText("Remove #4 with its worktree and branch pr-#4?")
	u.answer("y")
	u.waitStatus("Removed #4 with its worktree and branch; its ticket is back in the backlog")
	u.waitText("Backlog (3)")
	w.checkGone("shop", "api", 4)
	w.git(w.bare("api"), "rev-parse", "--verify", "refs/heads/"+branchOf(4))

	// The one kept is still there, waiting.
	u.waitSession(waitDeadline, 1, "Cache the prices", "Blocked: question")
}

// TestArchive is US13.2 and US13.6: an archived session leaves the list and
// its ticket returns to the backlog; the Archived page keeps the session with
// its state and summary; and bringing it back takes the ticket out again.
// The session is Codex's, since the fake Claude Code writes no transcript for
// Focus to read a summary from.
func TestArchive(t *testing.T) {
	w := newWorld(t, shop)
	const title, question = "Add the store", "Should the store keep old prices?"
	w.script("shop", "api", 7, "prompt", "ask "+question, "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatchTo("Codex", "gpt-6.3-astra", 7, title)
	u.waitSession(waitDeadline, 7, title, "Blocked: question")
	u.waitText("Backlog (1)")
	u.press("A")
	u.waitText("Archive #7? This stops its agent; its worktree and branch stay. [y/N]")
	u.answer("y")
	u.waitStatus("Archived #7; its ticket is back in the backlog")
	u.waitText("Backlog (2)")
	u.waitText("Archived (1)")
	u.waitText("No sessions yet.")
	if dir := w.worktree("shop", "api", 7); !w.exists(dir) {
		t.Errorf("archiving deleted the worktree %s", dir)
	}
	if w.branchHead("api", 7) == "" {
		t.Error("archiving deleted the branch")
	}

	// The Projects view counts the ticket too.
	u.toProjects()
	u.waitText("shop", "Backlog 2")
	u.openProject("shop")

	// The Archived page has the session as it was.
	u.press("tab")
	u.waitText("› ", "Stopped", "#7 "+title, question)
	u.press("A")
	u.waitStatus("Brought #7 back to the Sessions page")
	u.waitText("Archived (0)")
	u.press("shift+tab")
	u.waitText("Backlog (1)")
	u.waitSession(waitDeadline, 7, title, "Stopped")
}
