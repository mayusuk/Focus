//go:build integration

package e2e

import (
	"context"
	"os"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tui"
)

// This file's tests run last: go test runs a package's files in name
// order, and SC-004's check and SC-006 read what the whole suite did.

// TestSC004EveryActionByItsKey is SC-004: every action in the TUI's
// registry runs by its key, with no mouse. This test is a keyboard tour
// that presses each key where it does something, and then checks the
// actions the suite's focus processes ran (FOCUS_ACTION_LOG, which every
// test writes to) against the registry's list. The tour alone covers the
// whole list, so the check holds when it runs on its own too.
func TestSC004EveryActionByItsKey(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "permission Bash", "permission Bash", "ask Should I go on?", "wait",
		"commit", "push", "ask I pushed pr-#7 and opened a pull request.", "wait", "ask Is lint right now?", "wait")
	w.resumeScript("shop", "api", 7, "prompt", "ask Resumed. What next?", "wait")
	w.recordPR("api", 3, 0)
	w.script("shop", "api", 3, "prompt", "wait")
	w.script("shop", "web", 3, "prompt", "wait")
	u := w.startFocus()

	// The Projects view: moving, searching, paging, the command line.
	u.waitText("shop", "repo")
	u.press("j", "k", "G", "g", "g")
	u.press("tab", "shift+tab", "ctrl+w", "z")
	u.find("shop")
	u.press("n", "N")
	u.press(":")
	u.waitStatus("INSERT")
	u.typeText("top")
	u.press("enter")
	u.waitStatus("NORMAL")

	// ? opens help, where the motions work, and q closes it.
	u.press("?")
	u.waitText("Every view")
	u.waitText("edit-config", "edit config")
	u.press("j", "k")
	u.press("q")
	u.waitGone("Every view")

	// e opens the config in $EDITOR, D runs the checks again, which leaves
	// the step to trust Codex's hooks, and H finds the hooks focus hooks
	// install --yes added.
	u.press("e")
	waitFile(t, w.editorLog, "config.toml", 1)
	u.press("D")
	u.waitStatus("Nothing is missing")
	u.waitText("Codex hook trust")
	u.press("H")
	u.waitText("already in")

	// The Project view: its tabs, the filter, refresh, dispatch.
	u.openProject("shop")
	u.press("4")
	u.waitText("No archived sessions.")
	u.toBacklog()
	u.waitHeading("Backlog (2)")
	u.press("f")
	u.waitStatus("INSERT")
	u.typeText("bug")
	u.press("enter")
	u.waitHeading("Backlog (1 of 2)")
	u.press("esc")
	u.waitStatus("Filter cleared")
	u.waitHeading("Backlog (2)")
	u.press("R")
	u.waitStatus("Refreshing the backlog")

	// Enter opens a ticket's page, where ] and [ go to the others, and Esc goes
	// back.
	u.find("#7 Add the store")
	u.press("enter")
	u.waitText("Ticket #7")
	u.waitText("Please add the store.")
	u.press("]", "[", "[", "]")
	u.waitText("Ticket #")
	u.press("esc")
	u.waitHeading("Backlog (2)")
	linkByKey(u)
	u.dispatch(7, "Add the store")
	id := w.session("api", 7)

	// y approves the held request, and n denies the next with a note.
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: permission")
	u.press("enter")
	u.waitText("y approve · n deny")
	u.press("y")
	u.waitStatus("Approved Bash for #7")
	w.waitPane(id, "approved", 1)
	// The second request is held once focus hook logs it; the panel shows
	// it within a reload or two.
	w.waitLog("outcome=held", 2)
	time.Sleep(4 * tui.WatchEvery)
	u.waitText("y approve · n deny")
	u.press("n")
	u.waitText("Deny Bash for #7. Note (optional):")
	u.typeText("Use make test.")
	u.press("enter")
	u.waitStatus("Denied Bash for #7")
	w.waitPane(id, "denied (", 1)

	// b reaches the Blocked session with its question open; Enter closes
	// the panel and opens it again; Ctrl-W and z work its panes; Tab and
	// Shift-Tab go through the tabs; j, k, G and g g move the selection.
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")
	u.press("esc")
	u.waitPanelClosed()
	u.press("esc")
	u.waitProjects()
	u.press("b")
	u.waitStatus("Projects › shop")
	u.waitText(peekQuestion)
	u.waitText("Should I go on?")
	u.press("enter")
	u.waitPanelClosed()
	u.press("enter")
	u.waitText(peekQuestion)
	u.press("ctrl+w", "z")
	u.waitGone("Archived (")
	u.press("z")
	u.waitText("Archived (")
	u.press("ctrl+w", "tab", "shift+tab")
	u.press("j", "k", "G", "g", "g")
	u.find("#7 Add the store")

	// t opens the session's ticket, and Esc goes back to the session.
	u.press("t")
	u.waitText("Ticket #7")
	u.waitText("Please add the store.")
	u.press("esc")
	u.waitGone("Ticket #7")

	// r replies; the agent pushes and opens a pull request.
	u.press("r")
	u.waitText("reply to #7:")
	u.typeText("Go on.")
	u.press("enter")
	u.waitStatus("Sent the reply to #7")
	u.waitSession(waitDeadline, 7, "Add the store", "Ready for review")

	// a attaches in this terminal, and Ctrl-] comes back.
	u.press("a")
	w.waitClients("attached", id)
	u.press("ctrl+]")
	w.waitClients("detached")
	u.waitStatus("Back from #7. It keeps running.")

	// D opens the diff, with every key of the Diff view; S sends the failed
	// check, which goes back to the Project view.
	u.find("#7 Add the store")
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.waitText("PR #31 · open")
	// The header shows from the store at once; the PR's diff, and so its
	// file list, comes in its own command. Enter before it does selects
	// nothing.
	u.waitText("README.md")
	u.waitText("fakeagent.txt")
	u.press("enter")
	u.waitText("# api, with a store")
	u.press("]")
	u.waitText("› ", "@@ -20,3 +20,4 @@")
	u.press("[")
	u.waitText("› ", "@@ -1,4 +1,4 @@")
	// e opens the worktree's file in $EDITOR, and comes back to the same
	// hunk of the same diff.
	u.press("e")
	waitFile(t, w.editorLog, "/README.md", 1)
	u.waitText("PR #31 · open")
	u.waitText("› ", "@@ -1,4 +1,4 @@")
	u.press("w")
	u.waitText("Worktree · pr-#7")
	u.press("w")
	u.waitText("PR #31 · open")
	u.press("R")
	u.waitStatus("Reloading the diff")
	u.press("tab")
	u.waitText("S sends the selected failed check to Claude Code.")
	u.press("shift+tab")
	u.waitGone("S sends the selected failed check to Claude Code.")
	u.press("tab")
	u.waitText("› ", "lint · CI", "failed")
	u.press("S")
	u.waitStatus("Sent check lint to Claude Code")
	u.waitGone("Diff #7")
	w.waitPane(id, "Is lint right now?", 1)

	// D, then q and Esc each leave the Diff view.
	u.find("#7 Add the store")
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.press("q")
	u.waitGone("Diff #7")
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.press("esc")
	u.waitGone("Diff #7")

	// s asks before it stops the session: anything but y stops nothing, and y
	// stops it. u resumes it with a prompt, which the resumed agent's own
	// script takes. Then m marks it done, which a session still stopped would
	// not show (the spec's state rules, 1 before 2), and asks whether to clean
	// it up. Ctrl-D asks before a second session; the picker's keys go through
	// its fields, agents and note, and Esc cancels it.
	u.find("#7 Add the store")
	u.press("s")
	u.waitText("Stop #7? Its worktree and branch stay. [y/N]")
	u.typeText("n")
	u.press("enter")
	u.waitStatus("Nothing stopped")
	u.find("#7 Add the store")
	u.press("s")
	u.waitText("Stop #7? Its worktree and branch stay. [y/N]")
	u.typeText("y")
	u.press("enter")
	u.waitStatus("Stopped #7; its worktree and branch stay")
	u.waitSession(waitDeadline, 7, "Add the store", "Stopped")
	u.find("#7 Add the store")
	u.press("u")
	u.waitText("resume #7, and tell it (optional):")
	u.typeText("Carry on.")
	u.press("enter")
	u.waitStatus("Resumed #7 with your prompt")
	w.waitPane(id, "fake agent: resumed session", 1)
	w.waitPane(id, "prompt: Carry on.", 1)
	w.waitPane(id, "Resumed. What next?", 1)
	u.find("#7 Add the store")
	u.press("m")
	u.waitText("#7 is done. Clean up its worktree and branch pr-#7?")
	u.typeText("n")
	u.press("enter")
	u.waitStatus("Nothing cleaned up")
	u.waitSession(waitDeadline, 7, "Add the store", "Done")

	// Done sessions are behind one line, which h closes and Enter opens. It is
	// closed each time the project is opened from the Projects view, and search
	// finds none of its sessions then.
	u.press("h")
	u.waitText("› ✓ Done (1)")
	u.waitGone("#7 Add the store")
	u.press("c")
	u.waitStatus("open it with Enter first")
	u.press("enter")
	u.waitSession(waitDeadline, 7, "Add the store", "Done")
	u.toProjects()
	u.openProject("shop")
	u.waitText("› ✓ Done (1)")
	u.waitGone("#7 Add the store")
	u.press("/")
	u.waitStatus("INSERT")
	u.typeText("Add the store")
	u.press("enter")
	u.waitStatus("No match")
	u.press("enter")
	u.waitSession(waitDeadline, 7, "Add the store", "Done")

	// c and X ask before they delete anything, and A before it stops the
	// agent. An archived session shows on the Archived tab, where A brings
	// it back.
	u.find("#7 Add the store")
	u.press("c")
	u.waitText("Clean up #7: delete its worktree and branch pr-#7?")
	u.typeText("n")
	u.press("enter")
	u.waitStatus("Nothing cleaned up")
	u.press("X")
	u.waitText("Remove #7 with its worktree and branch pr-#7?")
	u.typeText("n")
	u.press("enter")
	u.waitStatus("Nothing removed")
	u.press("A")
	u.waitText("Archive #7? This stops its agent; its worktree and branch stay. [y/N]")
	u.typeText("y")
	u.press("enter")
	u.waitStatus("Archived #7")
	u.waitText("Archived (1)")
	u.press("4")
	u.waitText("› ", "Done", "#7 Add the store")
	u.press("A")
	u.waitStatus("Brought #7 back")
	u.waitText("Archived (0)")
	u.press("1")
	u.waitSession(waitDeadline, 7, "Add the store", "Done")
	u.find("#7 Add the store")
	u.press("ctrl+d")
	u.waitText(tui.AgainQuestion)
	u.typeText("y")
	u.press("enter")
	u.waitText("Dispatch #7 again")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.press("l")
	u.waitText("Agent", "Codex", "✓ ready")
	u.press("h")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.press("j")
	u.waitText("› Model")
	u.press("k")
	u.waitText("› Agent")
	u.press("i")
	u.waitStatus("INSERT")
	u.typeText("Keep it small.")
	u.press("esc")
	u.waitText("› Note", "Keep it small.")
	u.press("esc")
	u.waitStatus("Dispatch cancelled")

	// A ticket dispatched into both repos is a ticket group: Enter opens its
	// row to the sessions, and h closes it from one of them.
	u.dispatchInto(3, "Fix the login redirect", "web", "api")
	u.waitStatus("Started 2 sessions on #3")
	u.toRunning()
	u.waitGroup(waitDeadline, "#3 Fix the login redirect", "Working", "api Working", "web Working")
	u.find("#3 Fix the login redirect")
	u.press("enter")
	u.waitText("▾ ", "api Working · web Working")
	u.press("j")
	u.waitText("› ", "api #3 Fix the login redirect")
	u.press("h")
	u.waitText("▸ ", "api Working · web Working")

	// Esc goes back to the Projects view, where q quits.
	u.toProjects()
	u.press("q")
	u.waitExit()

	m, err := tui.New(tui.Options{Views: tui.Views(
		tui.NewProjectsView(tui.ProjectsOptions{}),
		tui.NewProjectView(tui.ProjectOptions{}),
		tui.NewDiffView(tui.DiffOptions{}),
	)})
	if err != nil {
		t.Fatal(err)
	}
	b, err := os.ReadFile(actionLog)
	if err != nil {
		t.Fatalf("no action ran by its key: %v", err)
	}
	ran := strings.Fields(string(b))
	var missing []string
	for _, a := range m.Registry().Actions() {
		if !slices.Contains(ran, a.Name) {
			missing = append(missing, a.Name)
		}
	}
	if len(missing) > 0 {
		t.Errorf("no key ran these actions of the registry: %s", strings.Join(missing, ", "))
	}
	t.Logf("%d actions in the registry, every one run by its key", len(m.Registry().Actions()))
}

// linkByKey has a session started outside Focus show up in the open project
// shop, whose backlog has two tickets, with no key pressed (US8.1). L then
// opens the list of tickets, Esc closes it, Enter links the session, and "No
// ticket" unlinks it (US8.3). It ends before linkByKey returns. No process is
// recorded for it, so Focus can't take it for one that has ended.
func linkByKey(u *focusTUI) {
	t, w := u.t, u.w
	t.Helper()
	st, ctx := w.openStore(), context.Background()
	checkout := w.repos["api"].path
	if _, _, err := st.UpsertOutside(ctx, "claude", "outside-1", store.OutsideProcess{},
		func(o *store.OutsideSession, _ store.OutsideBefore) error {
			o.State, o.Summary, o.Branch = "working", "Tidy the readme", "wip"
			o.Terminal, o.TTY = "iTerm.app", "/dev/ttys042"
			o.Folder, o.WorktreePath, o.CheckoutPath = checkout, checkout, checkout
			return nil
		}); err != nil {
		t.Fatal(err)
	}
	u.press("2")
	u.waitText("Working (1)")
	u.find("Tidy the readme")
	// Its diff, in the developer's own checkout, which SC-006's test then finds
	// as it was.
	u.press("D")
	u.waitText("Your checkout")
	u.waitText("your own changes too")
	u.press("q")
	u.waitText("Working (1)")
	u.press("L")
	u.waitText("Link the Claude Code session to a ticket")
	u.press("esc")
	u.waitStatus("Nothing changed")
	u.press("L", "enter")
	u.waitStatus("Linked the Claude Code session to #")
	u.waitText("No outside sessions.")
	u.waitBacklog(1)
	u.press("L")
	u.waitText("No ticket")
	u.press("g", "g", "enter")
	u.waitStatus("Unlinked the Claude Code session from #")
	u.waitText("No sessions yet.")
	u.waitBacklog(2)
	u.press("2")
	u.waitText("Tidy the readme")
	if err := st.DeleteOutside(ctx, "claude", "outside-1"); err != nil {
		t.Fatal(err)
	}
	u.waitStatus("ended")
	u.waitText("No outside sessions.")
}

// TestSC006CheckoutsUnchanged is SC-006: after the whole suite, each of the
// developer's own checkouts has the branch and commit, git status, files and
// contents it had before Focus ran. Every test that made a world registered
// its checkouts. Where a session started outside Focus or the test's editor
// changed one, the test checked those changes (checkout.own), and here there
// are no others.
func TestSC006CheckoutsUnchanged(t *testing.T) {
	suiteMu.Lock()
	cs := slices.Clone(checkouts)
	suiteMu.Unlock()
	if len(cs) == 0 {
		t.Skip("no test made a checkout")
	}
	for _, c := range cs {
		if changed := c.before.changes(c.snapshot(t)); len(changed) > 0 {
			t.Errorf("%s (from %s) changed:\n%s", c.path, c.test, strings.Join(changed, "\n"))
		}
	}
	t.Logf("%d checkouts as they were", len(cs))
}
