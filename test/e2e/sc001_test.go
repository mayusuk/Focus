//go:build integration

package e2e

import "testing"

// TestSC001DispatchAnswerAndReviewInOneTerminal is SC-001: a ticket goes
// from the backlog to a pull request's diff without leaving Focus. The
// developer dispatches it (d, Enter), answers the agent's question from the
// peek panel, the agent commits, pushes and opens a pull request (gh starts
// listing it once the branch is pushed), and the developer opens the diff,
// moves through it, and sends the failed check back to the agent. All of
// it happens in focus's one terminal: after focus starts, the test only
// types keys and reads the screen, and starts no other process.
func TestSC001DispatchAnswerAndReviewInOneTerminal(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7,
		"prompt",
		"ask Should the store use WAL mode?",
		"wait",
		"commit",
		"push",
		"ask I pushed pr-#7 and opened a pull request.",
	)

	u := w.startFocus()
	u.openProject("shop")
	u.waitText("Backlog (2)")

	// d, Enter: the agent starts on the ticket, and asks.
	u.dispatch(7, "Add the store")
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")

	// Enter peeks at its question; r answers it from the panel.
	u.press("enter")
	u.waitText(peekQuestion)
	u.waitText("Should the store use WAL mode?")
	u.press("r")
	u.waitText("reply to #7:")
	u.typeText("Yes, use WAL mode.")
	u.press("enter")
	u.waitStatus("Sent the reply to #7")

	// It commits, pushes and opens the pull request: Ready for review.
	u.waitSession(waitDeadline, 7, "Add the store", "Ready for review")

	// D opens the pull request's diff.
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.waitText("PR #31 · open · review required")
	u.waitText("README.md")
	u.waitText("fakeagent.txt")

	// Enter opens the selected file's hunks; ] and [ move between them.
	u.press("enter")
	u.waitText("# api, with a store")
	u.press("]")
	u.waitText("› ", "@@ -20,3 +20,4 @@")
	u.press("[")
	u.waitText("› ", "@@ -1,4 +1,4 @@")

	// w shows the worktree's own diff, and the PR's again; R reloads it.
	u.press("w")
	u.waitText("Worktree · pr-#7")
	u.press("w")
	u.waitText("PR #31 · open · review required")
	u.press("R")
	u.waitStatus("Reloading the diff")
	u.waitText("PR #31 · open · review required")

	// Tab reaches the checks, Shift-Tab goes back, and S sends the failed
	// check to the agent, which takes the developer back to the session.
	u.press("tab")
	u.waitText("S sends the selected failed check to Claude Code.")
	u.waitText("› ", "lint · CI", "failed")
	u.press("shift+tab")
	u.waitGone("S sends the selected failed check to Claude Code.")
	u.press("tab")
	u.waitText("S sends the selected failed check to Claude Code.")
	u.press("S")
	u.waitStatus("Sent check lint to Claude Code")
	u.waitGone("Diff #7")

	// The diff opens again, and q closes it.
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.press("q")
	u.waitGone("Diff #7")
	u.waitText("#7 Add the store")
}
