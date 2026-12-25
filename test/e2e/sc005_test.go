//go:build integration

package e2e

import (
	"fmt"
	"strings"
	"testing"
	"time"
)

// agentRun is one agent's row in SC-005's table: which agent takes which
// ticket. What happens to it is the same for every row (steps).
type agentRun struct {
	agent, model string
	repo         string
	number       int
	title        string
	pr           int
}

// question is what the agent asks first, and second the question it is
// attached to at. Each names its ticket, so one session's is never taken
// for the other's.
func (r agentRun) question() string { return fmt.Sprintf("Which cache should #%d use?", r.number) }
func (r agentRun) second() string   { return fmt.Sprintf("Should #%d ship today?", r.number) }

// TestSC005BothAgentsWorkTheSame is SC-005: in one project, a ticket
// dispatched to Claude Code and one dispatched to Codex, both from the
// picker, go through the same steps with the same keys and the same
// results: the row, the question and its reply, a permission approved and
// one denied from the panel, attach and both ways back, the pull request
// and the diff.
func TestSC005BothAgentsWorkTheSame(t *testing.T) {
	runs := []agentRun{
		{agent: "Claude Code", model: "opus", repo: "api", number: 7, title: "Add the store", pr: 31},
		{agent: "Codex", model: "gpt-6.3-astra", repo: "web", number: 3, title: "Fix the login redirect", pr: 32},
	}
	w := newWorld(t, shop)
	for _, r := range runs {
		w.script("shop", r.repo, r.number,
			"prompt",
			"ask "+r.question(),
			"wait", // the reply from the panel
			"wait",
			"permission Bash",
			"wait",
			"permission Bash",
			"ask "+r.second(),
			"wait",
			"commit",
			"push",
			fmt.Sprintf("ask I pushed pr-#%d and opened a pull request.", r.number),
			"wait", // the failed check
			"ask Is lint right now?",
			"wait",
		)
	}

	u := w.startFocus()
	u.openProject("shop")
	u.waitText("Backlog (2)")
	for _, r := range runs {
		u.dispatchTo(r.agent, r.model, r.number, r.title)
	}
	for _, r := range runs {
		t.Logf("%s on #%d", r.agent, r.number)
		r.steps(w, u)
	}
}

// steps takes the run's session, already dispatched, from its first question
// to its pull request's diff. Nothing here depends on the agent but the
// names it shows.
func (r agentRun) steps(w *world, u *focusTUI) {
	w.t.Helper()
	ticket := fmt.Sprintf("#%d %s", r.number, r.title)
	branch := fmt.Sprintf("pr-#%d", r.number)
	id := w.session(r.repo, r.number)

	// The question shows Blocked, and the row, with the list zoomed to the
	// full width, its agent, model and branch.
	u.waitSession(waitDeadline, r.number, r.title, "Blocked: question")
	u.find(ticket)
	u.press("z")
	u.waitText("› ", "Blocked: question", ticket, r.agent, r.model, branch)
	u.press("z")
	u.waitText("Enter peeks at")

	// Peek shows the question, and a reply sends it back to Working.
	u.press("enter")
	u.waitText(peekQuestion)
	u.waitText("Blocked: question", "· "+r.agent)
	u.waitPanel(r.question())
	u.press("r")
	u.waitText(fmt.Sprintf("reply to #%d:", r.number))
	u.typeText("Use the shared one.")
	u.press("enter")
	u.waitStatus(fmt.Sprintf("Sent the reply to #%d", r.number))
	u.waitSession(waitDeadline, r.number, r.title, "Working")
	w.waitPane(id, "prompt: Use the shared one.", 1)

	// One permission is approved from the panel, and the next denied with a
	// note.
	w.typeInPane(id, "Run the tests.")
	u.waitSession(waitDeadline, r.number, r.title, "Blocked: permission")
	u.waitText("y approve · n deny")
	u.press("y")
	u.waitStatus(fmt.Sprintf("Approved Bash for #%d", r.number))
	w.waitPane(id, "approved", 1)
	u.waitSession(waitDeadline, r.number, r.title, "Working")
	w.typeInPane(id, "Run them again.")
	u.waitSession(waitDeadline, r.number, r.title, "Blocked: permission")
	u.waitText("y approve · n deny")
	u.press("n")
	u.waitText(fmt.Sprintf("Deny Bash for #%d. Note (optional):", r.number))
	u.typeText("Use make test.")
	u.press("enter")
	u.waitStatus(fmt.Sprintf("Denied Bash for #%d", r.number))
	w.waitPane(id, "denied (Use make test.)", 1)
	u.waitSession(waitDeadline, r.number, r.title, "Blocked: question")
	u.waitPanel(r.second())

	// Attach, and Ctrl-C twice comes back: the agent gets neither, and keeps
	// running.
	r.attach(w, u, id)
	u.write("\x03")
	time.Sleep(60 * time.Millisecond)
	u.write("\x03")
	r.back(w, u)
	time.Sleep(800 * time.Millisecond) // a held Ctrl-C would arrive by now
	if pane := w.pane(id); strings.Contains(pane, "SIGINT") {
		w.t.Fatalf("%s's agent was interrupted by the two Ctrl-C that detached:\n%s", ticket, pane)
	}
	// Then Ctrl-], which the agent never sees.
	r.attach(w, u, id)
	u.write("\x1d")
	r.back(w, u)
	if !w.paneAlive(id) {
		w.t.Fatalf("%s's agent stopped after the two attaches, want it running:\n%s", ticket, w.pane(id))
	}

	// It pushes and opens a pull request: Ready for review.
	u.press("r")
	u.waitText(fmt.Sprintf("reply to #%d:", r.number))
	u.typeText("Ship it.")
	u.press("enter")
	u.waitStatus(fmt.Sprintf("Sent the reply to #%d", r.number))
	u.waitSession(waitDeadline, r.number, r.title, "Ready for review")

	// D shows the pull request's diff, and w the worktree's.
	header := fmt.Sprintf("PR #%d · open · review required", r.pr)
	u.press("D")
	u.waitStatus(fmt.Sprintf("shop › Diff #%d", r.number))
	u.waitText(header)
	u.waitText("README.md")
	u.waitText("fakeagent.txt")
	u.press("enter")
	u.waitText("# " + r.repo + ", with a store")
	u.press("w")
	u.waitText("Worktree · " + branch)
	u.waitGone("README.md") // the agent changed only its own file
	u.waitText("fakeagent.txt")
	u.press("w")
	u.waitText(header)
	u.waitText("README.md")

	// The failed check goes to the agent whose session it is.
	u.press("tab")
	u.waitText("S sends the selected failed check to " + r.agent + ".")
	u.waitText("› ", "lint · CI", "failed")
	u.press("S")
	u.waitStatus("Sent check lint to " + r.agent)
	u.waitGone(fmt.Sprintf("Diff #%d", r.number))
	w.waitPane(id, "Is lint right now?", 1)

	// Close the panel, so the next session starts as this one did.
	u.press("esc")
	u.waitText("Enter peeks at")
}

// attach attaches to the selected session, and waits until its screen has
// taken over Focus's.
func (r agentRun) attach(w *world, u *focusTUI, id string) {
	w.t.Helper()
	u.press("a")
	w.waitClients("attached to #"+fmt.Sprint(r.number), id)
	u.waitGone("Backlog (")
	u.waitGone("Back from")
}

// back waits until Focus is back from the attach, and says so.
func (r agentRun) back(w *world, u *focusTUI) {
	w.t.Helper()
	w.waitClients("detached")
	u.waitStatus(fmt.Sprintf("Back from #%d. It keeps running.", r.number))
	u.waitText("Backlog (")
}
