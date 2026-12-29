//go:build integration

package e2e

import "testing"

// TestSC003OneKeyToTheLongestWaitingQuestion is SC-003: with sessions
// Blocked in two projects and the developer in a third project's view, one
// b lands on the session that has waited longest, in its own project, with
// its question open in the peek panel; r and a typed reply answer it from
// there.
func TestSC003OneKeyToTheLongestWaitingQuestion(t *testing.T) {
	w := newWorld(t,
		projectSpec{name: "alpha", repos: []repoSpec{{name: "alpha", tickets: []ticketSpec{{number: 1, title: "Cache the prices"}}}}},
		projectSpec{name: "beta", repos: []repoSpec{{name: "beta", tickets: []ticketSpec{{number: 2, title: "Move the port"}}}}},
		projectSpec{name: "gamma", repos: []repoSpec{{name: "gamma", tickets: []ticketSpec{{number: 3, title: "Rename the queue"}}}}},
	)
	w.script("alpha", "alpha", 1, "prompt", "ask Which cache should the prices use?", "wait", "ask Should the cache expire hourly?", "wait")
	w.script("beta", "beta", 2, "prompt", "ask Which port should the service move to?", "wait")

	u := w.startFocus()
	// alpha's session asks first, so it waits longest.
	u.openProject("alpha")
	u.dispatch(1, "Cache the prices")
	u.waitSession(waitDeadline, 1, "Cache the prices", "Blocked: question")
	u.press("esc")
	u.waitProjects()
	u.openProject("beta")
	u.dispatch(2, "Move the port")
	u.waitSession(waitDeadline, 2, "Move the port", "Blocked: question")
	u.press("esc")
	u.waitProjects()
	u.openProject("gamma")
	u.toBacklog()
	u.waitText("#3 Rename the queue")

	// One b, from gamma's view.
	u.press("b")
	u.waitStatus("Projects › alpha")
	u.waitText("› ", "Blocked: question", "#1 Cache the prices")
	u.waitText(peekQuestion)
	u.waitText("Which cache should the prices use?")

	// A reply from there reaches the agent, which asks its next question.
	u.press("r")
	u.waitText("reply to #1:")
	u.typeText("Use the shared Redis.")
	u.press("enter")
	u.waitStatus("Sent the reply to #1")
	u.waitText("Should the cache expire hourly?")
	if u.shows("Which port should the service move to?") {
		t.Error("the panel shows beta's question, want alpha's")
	}
}
