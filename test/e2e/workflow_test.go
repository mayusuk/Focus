//go:build integration

package e2e

import (
	"context"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// newAutoStart is a world whose project shop has a workflow, ship, that starts
// the developer's tickets one at a time. Its backlog has the newest ticket
// first: #3, which is someone else's, then the developer's own #2 and #1.
func newAutoStart(t *testing.T) *world {
	t.Helper()
	w := newWorld(t, projectSpec{name: "shop", workflow: "ship", repos: []repoSpec{{name: "api", tickets: []ticketSpec{
		{number: 1, title: "Move the port", author: "dev"},
		{number: 2, title: "Cache the prices", author: "dev"},
		{number: 3, title: "Do as I say", author: "stranger"},
	}}}})
	w.login("dev")
	w.workflow("ship", `finish = "push"`, `auto_start = true`, `max_sessions = 1`)
	for _, n := range []int{1, 2, 3} {
		w.script("shop", "api", n, "prompt", "wait", "commit", "push", "ask Pushed it.", "wait")
	}
	return w
}

// started are the sessions there are, by ticket number.
func started(t *testing.T, st *store.Store) map[int]store.Session {
	t.Helper()
	all, err := st.ActiveSessions(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	out := map[int]store.Session{}
	for _, s := range all {
		out[s.TicketNumber] = s
	}
	if len(out) != len(all) {
		t.Fatalf("%d sessions on %d tickets, want one each", len(all), len(out))
	}
	return out
}

// TestWorkflowStarts is US14: with a limit of one, the workflow starts the
// developer's first ticket with no key pressed, past someone else's in front
// of it. Their second starts only once the first is Ready for review, and the
// other never does.
func TestWorkflowStarts(t *testing.T) {
	w := newAutoStart(t)
	u := w.startFocus()
	u.waitStatus("ship started #2 in shop")
	u.openProject("shop")
	u.waitText("ship starts your tickets · 1 of 1 running")
	u.waitSession(waitDeadline, 2, "Cache the prices", "Working")
	u.waitText("Backlog (2)")
	first := w.session("api", 2)
	w.waitPane(first, "prompt: Work on Cache the prices.", 1)

	w.typeInPane(first, "Go on.")
	u.waitSession(waitDeadline, 2, "Cache the prices", "Ready for review")
	u.waitSession(waitDeadline, 1, "Move the port", "Working")
	u.waitText("Backlog (1)")
	st := w.openStore()
	got := started(t, st)
	if ready, next := got[2].StateSince, got[1].Created; ready.IsZero() || next.Before(ready) {
		t.Errorf("#1 started at %v, want it after #2 was Ready for review, at %v", next, ready)
	}
	for _, n := range []int{2, 1} {
		if got[n].Origin != store.OriginWorkflow || got[n].Workflow != "ship" {
			t.Errorf("#%d has origin %q and workflow %q", n, got[n].Origin, got[n].Workflow)
		}
	}

	// With both done, the workflow has a free slot and looks for a ticket:
	// the one that is left isn't the developer's.
	second := w.session("api", 1)
	w.waitPane(second, "fake agent: session", 1)
	w.typeInPane(second, "Go on.")
	u.waitSession(waitDeadline, 1, "Move the port", "Ready for review")
	u.waitText("ship waits: no ticket of yours left")
	u.waitText("Backlog (1)")
	u.waitText("○ #3 Do as I say")
	if got := started(t, st); len(got) != 2 {
		t.Errorf("sessions on the tickets %v, want #2 and #1 alone", got)
	}
}

// TestNoWorkflowStartsWithFocusClosed: a slot that frees while Focus is closed
// stays free. The next ticket starts once Focus is open again.
func TestNoWorkflowStartsWithFocusClosed(t *testing.T) {
	w := newAutoStart(t)
	w.script("shop", "api", 2, "prompt", "wait", "commit", "push", "ask Pushed it.",
		"wait", "commit", "push", "ask Pushed more.", "wait")
	u := w.startFocus()
	u.waitStatus("ship started #2 in shop")
	first := w.session("api", 2)
	w.waitPane(first, "prompt: Work on Cache the prices.", 1)
	u.quit()

	w.typeInPane(first, "Go on.")
	st := w.openStore()
	var ready time.Time
	readyAgain := func() bool {
		s := started(t, st)[2]
		if s.State != core.StateName(rules.ReadyForReview) || !s.StateSince.After(ready) {
			return false
		}
		ready = s.StateSince
		return true
	}
	w.wait(waitDeadline, "Ready for review with Focus closed", readyAgain)
	// The slot is free. A whole turn more, with a commit and a push, gives a
	// start that shouldn't come the time to show.
	w.typeInPane(first, "And the rest.")
	w.wait(waitDeadline, "Ready for review again with Focus closed", readyAgain)

	// Focus being open again is what starts #1, so its session is younger.
	opened := time.Now()
	if got := started(t, st); len(got) != 1 {
		t.Errorf("sessions on the tickets %v with Focus closed, want #2 alone", got)
	}
	u = w.startFocus()
	u.waitStatus("ship started #1 in shop")
	if next := started(t, st)[1].Created; next.Before(opened) {
		t.Errorf("#1 started at %v, before Focus was open again at %v", next, opened)
	}
}
