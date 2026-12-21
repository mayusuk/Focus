//go:build integration

package e2e

import (
	"testing"
	"time"
)

// TestSC002BlockedAndFailedShowWithinTenSeconds is SC-002: a session whose
// agent asks shows Blocked, and one whose agent crashes shows Failed, on
// Focus's screen within 10 seconds of the agent's step. Each agent waits
// at a step until the test types a line into its pane, so the clock starts
// when the step does, and stops when the session's row shows its new state.
func TestSC002BlockedAndFailedShowWithinTenSeconds(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "wait", "ask Which index should the store use?", "wait")
	w.script("shop", "web", 3, "prompt", "wait", "crash 3")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatch(7, "Add the store")
	u.waitSession(waitDeadline, 7, "Add the store", "Working")
	u.dispatch(3, "Fix the login redirect")
	u.waitSession(waitDeadline, 3, "Fix the login redirect", "Working")
	asks, crashes := w.session("api", 7), w.session("web", 3)
	w.waitPane(asks, "fake agent: session", 1)
	w.waitPane(crashes, "fake agent: session", 1)

	// The agent asks.
	w.typeInPane(asks, "Go on.")
	took := u.waitSession(stateDeadline, 7, "Add the store", "Blocked: question")
	t.Logf("Blocked: question showed %v after the agent's step", took.Round(time.Millisecond))
	u.waitText("Asks: Which index should the store use?")

	// The agent crashes.
	w.typeInPane(crashes, "Go on.")
	took = u.waitSession(stateDeadline, 3, "Fix the login redirect", "Failed")
	t.Logf("Failed showed %v after the agent's step", took.Round(time.Millisecond))
	u.waitText("exit status 3")
}
