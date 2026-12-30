//go:build integration

package e2e

import (
	"context"
	"path/filepath"
	"testing"
)

// These tests are User Story 8 from the outside: agents the developer starts
// in a terminal of their own, with Focus's hooks, while Focus runs. The real
// terminals, whose tabs Focus asks for by their tty, are the owner's check
// (docs/release-check-phase-4.md).

// sideBySide runs a subtest at the same time as the test's others, each in a
// world of its own, which saves the suite's time in CI. The test itself still
// ends before the next one starts. While someone watches, they take turns.
func sideBySide(t *testing.T) {
	if !watching() {
		t.Parallel()
	}
}

// TestOutsideSession is US8 for both agents, with the same steps: a session in
// the developer's checkout shows on Outside with no key pressed. It asks,
// which raises the count and notifies; b reaches it, and attach says where it
// runs. Linked, it moves to Running and takes its ticket out
// of the backlog; its diff shows what it
// changed, and e edits a file there. It exits, and is gone, and the ticket is
// back.
func TestOutsideSession(t *testing.T) {
	const question, typed = "Which colour should it be?", "typed in the editor"
	for _, kind := range agentKinds {
		t.Run(kind.command, func(t *testing.T) {
			sideBySide(t)
			w := newWorld(t, shop)
			w.editor("vim", typed)
			appInFront(t, w.lsappinfo, "com.apple.finder", "Finder")
			checkout := w.repos["api"]
			u := w.startFocus()
			u.openProject("shop")
			u.waitBacklog(2)
			u.press("2")
			u.waitText("No outside sessions.")

			a := w.startOutside(kind.command, checkout.path, "prompt", "wait", "commit", "ask "+question, "wait", "exit")
			u.waitText("Working (1)")
			// The mark says that it works in the developer's own checkout.
			u.waitText("Working", "! ", "No summary yet")
			w.waitNotifications(0, 0)

			u.toProjects()
			a.typeLine("Go on.")
			u.waitStatus("Blocked 1")
			n := w.waitNotifications(stateDeadline, 1)[0]
			if want := "shop · " + kind.label + " outside Focus, in Terminal.app"; n.title != want || n.message != question {
				t.Errorf("the notification says %q, %q, want %q, %q", n.title, n.message, want, question)
			}
			// The agent's own commit, and nothing else.
			checkout.own(t, "the commit was…", "the git status was…", "fakeagent.txt is new")

			// From the Projects view, b opens it with its question; Focus only
			// says where to go.
			u.press("b")
			u.waitStatus("Projects › shop")
			u.waitText("Blocked: question", "· "+kind.label)
			u.waitPanel(question)
			u.waitText("It runs in Terminal.app (ttys")
			u.waitText("Not isolated: it works in your own checkout")
			u.press("a")
			u.waitStatus("It runs in Terminal.app (ttys")

			u.press("L")
			u.waitText("Link the " + kind.label + " session to a ticket")
			u.find("#7 Add the store")
			u.press("enter")
			u.waitStatus("Linked the " + kind.label + " session to #7")
			u.waitText("No outside sessions.")
			u.waitBacklog(1)
			u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")

			// The diff has the developer's changes too, and says so. The
			// session waits, so the file opens writable.
			u.press("D")
			u.waitStatus("shop › Diff #7")
			u.waitText("Your checkout · wip")
			u.waitText("It works in your own checkout, so this shows your own changes too.")
			u.waitText("README.md")
			u.find("fakeagent.txt")
			u.press("e")
			waitFile(t, w.editorLog, "+1 -- "+filepath.Join(checkout.path, "fakeagent.txt"), 1)
			u.waitText("› ", "fakeagent.txt")
			u.press("enter")
			u.waitText(typed)
			checkout.own(t, "the git status was…", "fakeagent.txt has other content")
			u.press("q")
			u.waitGone("Diff #7")

			// It ends, with no key pressed in Focus.
			a.typeLine("Blue.")
			a.waitExit()
			u.waitStatus("The " + kind.label + " session ended")
			u.toBacklog()
			u.waitHeading("Backlog (2)")
			u.waitText("○ #7 Add the store")
			u.waitStatus("Blocked 0")
			w.waitNotifications(0, 1)
		})
	}
}

// TestOutsideOtherSessions: a session in a repo of no project shows under
// Other sessions on the Projects view, by its folder, and b opens its panel
// there. Killed, so that it makes no last hook call, it leaves the list all
// the same.
func TestOutsideOtherSessions(t *testing.T) {
	const question = "Which shell do you use?"
	for _, kind := range agentKinds {
		t.Run(kind.command, func(t *testing.T) {
			sideBySide(t)
			w := newWorld(t, shop)
			dir := w.stray("dotfiles")
			u := w.startFocus()
			u.waitText("shop", "repo")

			a := w.startOutside(kind.command, dir, "prompt", "wait", "ask "+question, "wait")
			u.waitText("Other sessions: Working 1 · Blocked 0")
			u.waitText("Working", "~/dotfiles")
			a.typeLine("Go on.")
			u.waitText("Other sessions: Working 0 · Blocked 1")
			u.waitStatus("Blocked 1")
			n := w.waitNotifications(stateDeadline, 1)[0]
			if want := "dotfiles · " + kind.label + " outside Focus, in Terminal.app"; n.title != want || n.message != question {
				t.Errorf("the notification says %q, %q, want %q, %q", n.title, n.message, want, question)
			}

			u.press("b")
			u.waitPanel(question)
			u.waitText("It runs in Terminal.app (ttys", "in ~/dotfiles")
			if !u.onProjects() {
				t.Errorf("b left the Projects view: %q", u.status())
			}

			a.kill()
			u.waitStatus("The " + kind.label + " session ended")
			u.waitGone("Other sessions")
		})
	}
}

// TestOutsideWorktreeAndNoTerminal: an agent with no terminal, such as one a
// script runs, never appears, though its hooks run. One in a worktree the
// developer made does, without the mark of their own checkout, and goes when
// it is killed.
func TestOutsideWorktreeAndNoTerminal(t *testing.T) {
	for _, kind := range agentKinds {
		t.Run(kind.command, func(t *testing.T) {
			sideBySide(t)
			w := newWorld(t, shop)
			side := filepath.Join(w.home, "api-side")
			w.git(w.repos["api"].path, "worktree", "add", "--quiet", "-b", "side", side, "main")
			u := w.startFocus()
			u.openProject("shop")
			u.press("2")
			u.waitText("No outside sessions.")

			// It works on its second prompt once the first turn's hooks are
			// over, and asks again once the second prompt's are.
			hidden := w.startWithoutTerminal(kind.command, side, "prompt", "ask Is anyone there?", "wait", "tool Bash", "ask Still nobody?", "wait")
			hidden.waitScreen("Is anyone there?")
			hidden.typeLine("Go on.")
			hidden.waitScreen("Still nobody?")

			// The next one to start shows alone.
			a := w.startOutside(kind.command, side, "prompt", "commit", "ask Shall I push it?", "wait")
			u.waitText("Needs you (1)")
			u.waitStatus("Blocked 1")
			all, err := w.openStore().OutsideSessions(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if len(all) != 1 || all[0].PID != a.cmd.Process.Pid {
				t.Errorf("Focus recorded %+v, want only the session with a terminal, process %d", all, a.cmd.Process.Pid)
			}

			u.press("b")
			u.waitPanel("Shall I push it?")
			if u.shows("Not isolated") {
				t.Errorf("a session in a worktree shows as not isolated:\n%s", u.term.String())
			}
			u.press("D")
			u.waitText("Worktree · side")
			u.waitText("fakeagent.txt")
			if u.shows("your own changes too") || u.shows("notes.txt") {
				t.Errorf("the worktree's diff shows the developer's checkout:\n%s", u.term.String())
			}
			u.press("q")
			u.waitText("Needs you (1)")

			a.kill()
			u.waitStatus("The " + kind.label + " session ended")
			u.waitText("No outside sessions.")
		})
	}
}
