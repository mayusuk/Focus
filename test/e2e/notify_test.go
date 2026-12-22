//go:build integration

package e2e

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// These tests are User Story 9 and FR-039 from the outside: what reaches
// terminal-notifier, and what a click on it does. The stubs record what the
// Mac would have been asked, so nothing shows on the developer's screen; the
// real Notification Center and terminals are the owner's check
// (docs/release-check-phase-2.md).

// The focus reports a terminal sends when its window comes to the front and
// when it goes behind.
const (
	focusIn  = "\x1b[I"
	focusOut = "\x1b[O"
)

// waitFront sends a focus report and waits until Focus has recorded it.
func (u *focusTUI) waitFront(st *store.Store, front bool) {
	u.t.Helper()
	report := focusOut
	if front {
		report = focusIn
	}
	u.write(report)
	u.waitFor(waitDeadline, "recording the focus report", func() bool {
		ui, err := st.GetUI(context.Background())
		return err == nil && ui.Front == front && ui.FrontSource == store.FrontFocusEvent
	})
}

// waitNotifications waits up to within for the notifications posted so far
// to be n, and returns them.
func (w *world) waitNotifications(within time.Duration, n int) []notification {
	w.t.Helper()
	var got []notification
	w.wait(within, "notifying", func() bool {
		got = w.notifier.notifications(w.t)
		return len(got) >= n
	})
	if len(got) != n {
		w.t.Fatalf("%d notifications, want %d: %+v", len(got), n, got)
	}
	return got
}

// TestNotifiesWithFocusClosed is US9.1 and US9.2 with Focus closed: a Codex
// session that asks is notified within 10 seconds, naming the session and
// its question, and a click on it, run as launchd runs it, opens Focus in
// the main terminal at that session with its question in the peek panel.
func TestNotifiesWithFocusClosed(t *testing.T) {
	const question = "Which index should the store use?"
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "wait", "ask "+question, "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatchTo("Codex", "gpt-6.3-astra", 7, "Add the store")
	u.waitSession(waitDeadline, 7, "Add the store", "Working")
	id := w.session("api", 7)
	w.waitPane(id, "fake agent: session", 1)
	u.quit()
	w.waitNotifications(0, 0)

	// The session asks while Focus is closed.
	start := time.Now()
	w.typeInPane(id, "Go on.")
	n := w.waitNotifications(stateDeadline, 1)[0]
	t.Logf("notified %v after the agent's step", time.Since(start).Round(time.Millisecond))
	if n.title != "shop · #7 Add the store" || n.message != question {
		t.Errorf("the notification says %q, %q, want the session and its question", n.title, n.message)
	}
	if !strings.Contains(n.click, " open ") || !strings.Contains(n.click, id) {
		t.Errorf("a click runs %q, want focus open %s", n.click, id)
	}

	// The click asks the main terminal for a window that runs Focus at the
	// session.
	w.osascript.answers(t, "", "", 0)
	runClick(t, w.bin, n.click)
	var opens []string
	for _, arg := range w.osascript.lastArgs(t) {
		if strings.HasSuffix(arg, " --open "+id) {
			opens = append(opens, arg)
		}
	}
	if len(opens) != 1 {
		t.Fatalf("the click asked osascript to run %q, want one focus --open %s", opens, id)
	}

	// That window's shell runs the command: Focus starts at the session.
	u = w.startTUI("/bin/sh", "-c", "exec "+opens[0])
	u.waitStatus("Projects › shop")
	u.waitText("› ", "Blocked: question", "#7 Add the store")
	u.waitText(peekQuestion)
	u.waitPanel(question)
	w.waitNotifications(0, 1) // the wait was dealt with once
}

// TestNoNotificationInFront is US9.3 with a terminal that reports focus:
// while Focus is in front, a session that asks shows in the status line and
// is not notified about; once Focus is behind, the next one is.
func TestNoNotificationInFront(t *testing.T) {
	const second = "Which page should the redirect go to?"
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "wait", "ask Which index should the store use?", "wait")
	w.script("shop", "web", 3, "prompt", "wait", "ask "+second, "wait")
	// The system would say another app is in front, so only the terminal's
	// own report can hold the notification back.
	appInFront(t, w.lsappinfo, "com.apple.finder", "Finder")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatchTo("Codex", "gpt-6.3-astra", 7, "Add the store")
	u.dispatch(3, "Fix the login redirect")
	u.waitSession(waitDeadline, 7, "Add the store", "Working")
	u.waitSession(waitDeadline, 3, "Fix the login redirect", "Working")
	first, next := w.session("api", 7), w.session("web", 3)
	w.waitPane(first, "fake agent: session", 1)
	w.waitPane(next, "fake agent: session", 1)
	st := w.openStore()

	// In front, the session shows in Focus alone.
	u.waitFront(st, true)
	w.typeInPane(first, "Go on.")
	u.waitSession(stateDeadline, 7, "Add the store", "Blocked: question")
	u.waitStatus("Blocked 1")
	w.wait(waitDeadline, "done with #7's wait", func() bool {
		s, err := st.GetSession(context.Background(), first)
		return err == nil && s.WaitKey != "" && s.WaitKey == s.NotifiedKey
	})
	w.waitLog("session="+first+" event=Stop ", 1) // its hook, which would notify, is over
	if g, err := st.GetNotifyGroup(context.Background()); err != nil || g.Seq != 0 {
		t.Errorf("#7's wait started notification %d (%v), want it only seen", g.Seq, err)
	}
	w.waitNotifications(0, 0)

	// Behind, the next one is notified about, and it alone: #7's wait was
	// seen.
	u.waitFront(st, false)
	w.typeInPane(next, "Go on.")
	n := w.waitNotifications(stateDeadline, 1)[0]
	if n.title != "shop · #3 Fix the login redirect" || n.message != second {
		t.Errorf("the notification says %q, %q, want #3 and its question", n.title, n.message)
	}
}

// TestNotificationsGroupAndAClickOpensTheLongestWaiting is US9.5, and US9.2
// with Focus running: three sessions that ask within a few seconds leave one
// notification that counts them, and a click on it takes the running Focus
// to the one that has waited longest, with its question open.
func TestNotificationsGroupAndAClickOpensTheLongestWaiting(t *testing.T) {
	const question = "Which index should the store use?"
	w := newWorld(t, projectSpec{name: "shop", repos: []repoSpec{
		{name: "api", tickets: []ticketSpec{{number: 7, title: "Add the store"}}},
		{name: "web", tickets: []ticketSpec{{number: 3, title: "Fix the login redirect"}, {number: 5, title: "Rename the queue"}}},
	}})
	w.script("shop", "api", 7, "prompt", "wait", "ask "+question, "wait")
	w.script("shop", "web", 3, "prompt", "wait", "ask Which page should the redirect go to?", "wait")
	w.script("shop", "web", 5, "prompt", "wait", "ask What should the queue be called?", "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatch(7, "Add the store")
	u.dispatchTo("Codex", "gpt-6.3-astra", 3, "Fix the login redirect")
	u.dispatchTo("Codex", "gpt-6.3-astra", 5, "Rename the queue")
	longest, second, third := w.session("api", 7), w.session("web", 3), w.session("web", 5)
	for _, s := range []struct {
		id, title string
		number    int
	}{{longest, "Add the store", 7}, {second, "Fix the login redirect", 3}, {third, "Rename the queue", 5}} {
		u.waitSession(waitDeadline, s.number, s.title, "Working")
		w.waitPane(s.id, "fake agent: session", 1)
	}
	st := w.openStore()
	u.waitFront(st, false)

	// #7 asks first, and the two others right after it.
	w.typeInPane(longest, "Go on.")
	u.waitSession(stateDeadline, 7, "Add the store", "Blocked: question")
	w.typeInPane(second, "Go on.")
	w.typeInPane(third, "Go on.")
	const counts = "Focus: 3 sessions need you"
	var got []notification
	w.wait(stateDeadline, "counting the three sessions in the last notification", func() bool {
		got = w.notifier.notifications(t)
		return len(got) > 0 && got[len(got)-1].title == counts
	})
	last := got[len(got)-1]
	if want := "shop · #7 Add the store, and 2 more"; last.message != want {
		t.Errorf("the last notification says %q, want %q", last.message, want)
	}
	for _, n := range got {
		if n.group == "" || n.group != last.group {
			t.Errorf("the notifications are in the groups %q and %q, want one, so each replaces the last", n.group, last.group)
		}
	}

	// A click, with the running Focus on another view, brings its window up
	// at the longest-waiting session.
	u.press("esc")
	u.waitProjects()
	w.osascript.answers(t, "", "raised\n", 0)
	runClick(t, w.bin, last.click)
	u.waitStatus("Projects › shop")
	u.waitText("› ", "Blocked: question", "#7 Add the store")
	u.waitText(peekQuestion)
	u.waitPanel(question)
	ui, err := st.GetUI(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	args := w.osascript.lastArgs(t)
	if ui.TTY == "" || !slices.Contains(args, ui.TTY) {
		t.Errorf("the click asked osascript for %q, want Focus's own tab, %q", args, ui.TTY)
	}
	for _, arg := range args {
		if strings.Contains(arg, " --open ") {
			t.Errorf("the click opened another window with %q, want the running Focus raised", arg)
		}
	}
}

// TestUntrustedCodexHooksShowBlockedUnclear is risk R6 of the plan: a Codex session whose
// hooks Codex doesn't run, because the developer hasn't trusted them, shows
// Blocked: unclear with what to do about it.
func TestUntrustedCodexHooksShowBlockedUnclear(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "web", 3, "nohooks", "prompt", "ask Is the redirect right now?", "wait")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatchTo("Codex", "gpt-6.3-astra", 3, "Fix the login redirect")
	// The first prompt counts as a turn for a while, in case the hooks are
	// only slow.
	u.waitSession(rules.PromptWindow+waitDeadline, 3, "Fix the login redirect", "Blocked: unclear")
	u.find("#3 Fix the login redirect")
	u.press("enter")
	u.waitText("Focus can't tell what the agent is doing")
	u.waitText("Codex hasn't run Focus's hooks")
	u.waitText("/hooks")
}
