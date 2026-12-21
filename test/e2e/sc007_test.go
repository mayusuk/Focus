//go:build integration

package e2e

import "testing"

// TestSC007SessionsOutliveFocus is SC-007 and US2.9: quitting Focus with
// :quit leaves its two running sessions alive in their tmux panes. One of
// them moves on while Focus is closed; reopened, Focus shows both with the
// state they are in now.
func TestSC007SessionsOutliveFocus(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "ask Should the store use WAL mode?", "wait", "ask Should it vacuum every night?", "wait")
	w.script("shop", "web", 3, "prompt", "permission Bash", "ask Is the redirect right now?", "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatch(7, "Add the store")
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")
	u.dispatch(3, "Fix the login redirect")
	u.waitSession(waitDeadline, 3, "Fix the login redirect", "Blocked: permission")
	u.waitText("Wants to use Bash")
	asks, holds := w.session("api", 7), w.session("web", 3)

	// :quit leaves Focus; the sessions keep running.
	u.press(":")
	u.waitStatus("INSERT")
	u.typeText("quit")
	u.press("enter")
	u.waitExit()
	for _, id := range []string{asks, holds} {
		if !w.paneAlive(id) {
			t.Fatalf("session %s's pane is gone after :quit, want it running:\n%s", id, w.pane(id))
		}
	}

	// While Focus is closed, the developer answers #7 in its own screen,
	// and the agent asks its next question.
	w.typeInPane(asks, "Yes, WAL.")
	w.waitPane(asks, "Should it vacuum every night?", 1)

	// Reopened, Focus shows both sessions as they are now.
	u = w.startFocus()
	u.openProject("shop")
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")
	u.waitText("Asks: Should it vacuum every night?")
	u.waitSession(waitDeadline, 3, "Fix the login redirect", "Blocked: permission")
	u.waitText("Wants to use Bash")
	for _, id := range []string{asks, holds} {
		if !w.paneAlive(id) {
			t.Errorf("session %s's pane is gone, want it running", id)
		}
	}

	// q, on the Projects view, quits too.
	u.press("esc")
	u.waitProjects()
	u.press("q")
	u.waitExit()
}
