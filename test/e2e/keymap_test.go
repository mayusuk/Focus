//go:build integration

package e2e

import (
	"strings"
	"testing"
)

// openHelp presses ? and waits for the help titled title, with what every help
// ends with, which G shows when it doesn't fit.
func (u *focusTUI) openHelp(title string) {
	u.t.Helper()
	u.press("?")
	u.waitText("│ Help")
	u.waitText(title)
	u.press("G")
	u.waitText("While attached to a session")
	u.press("g", "g")
	u.waitText(title)
	u.waitText("? help")
}

// closeHelp leaves help with q.
func (u *focusTUI) closeHelp() {
	u.t.Helper()
	u.press("q")
	u.waitGone("│ Help")
}

// TestHelpInEveryView is US11.1: in every view, in the dispatch picker and in
// the list of tickets to link, ? lists the keys that work there, each with its
// action, and closing it goes back to what was open.
func TestHelpInEveryView(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "commit", "ask Shall I push it?", "wait")
	u := w.startFocus()
	u.waitText("shop", "repo")
	u.openHelp("Projects view")
	u.waitText("Enter", "open-project")
	u.waitText("Every view")
	u.waitText("b", "jump-next-blocked", "next blocked")
	u.closeHelp()

	u.openProject("shop")
	u.openHelp("Project view")
	u.waitText("d", "dispatch")
	u.waitText("L", "link", "link to a ticket")
	u.waitText("3", "tab-backlog", "the Backlog tab")
	u.press("G") // to the end, which may not fit
	u.waitText("Ctrl-]", "back to Focus")
	u.closeHelp()

	u.toBacklog()
	u.find("#7 Add the store")
	u.press("d")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.openHelp("Dispatch picker")
	u.waitText("Enter", "picker-start")
	u.waitText("Here and in every view")
	u.closeHelp()
	u.waitText("Dispatch #7 Add the store")
	u.press("enter")
	u.waitStatus("on #7 in a new worktree")
	u.toRunning()
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")

	u.find("#7 Add the store")
	u.press("D")
	u.waitStatus("shop › Diff #7")
	u.openHelp("Diff view")
	u.waitText("e", "edit-file")
	u.closeHelp()
	u.press("q")
	u.waitGone("Diff #7")

	a := w.startOutside("claude", w.repos["api"].path, "prompt", "wait", "exit")
	u.press("2")
	u.waitText("Working (1)")
	u.find("No summary yet")
	u.press("L")
	u.waitText("Link the Claude Code session to a ticket")
	u.openHelp("Link list")
	u.waitText("Enter", "link-choose")
	u.closeHelp()
	u.waitText("Link the Claude Code session to a ticket")
	u.press("esc")
	u.waitStatus("Nothing changed")
	a.typeLine("That is all.")
	a.waitExit()
	u.waitText("No outside sessions.")
}

// TestKeymapFile is US11.2: a keymap.toml moves attach, the key that comes
// back from it and a key of the picker. Help and the hints show the new keys,
// which work, and the old ones do nothing.
func TestKeymapFile(t *testing.T) {
	w := newWorld(t, shop)
	w.script("shop", "api", 7, "prompt", "wait", "wait")
	w.keymap(
		`[project]`, `"x" = "attach"`,
		`[picker]`, `"s" = "picker-start"`,
		`[attached]`, `detach_key = "ctrl-o"`,
	)
	u := w.startFocus()
	u.openProject("shop")
	u.openHelp("Project view")
	u.waitText("x", "attach")
	u.press("G") // to the end, which may not fit
	u.waitText("Ctrl-O", "back to Focus")
	if u.shows("Ctrl-]") {
		t.Errorf("help still shows the old detach key:\n%s", u.term.String())
	}
	u.closeHelp()

	// Enter doesn't start the session: the picker is still open, and s does.
	u.toBacklog()
	u.find("#7 Add the store")
	u.press("d")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.waitText("s start")
	u.press("enter")
	u.openHelp("Dispatch picker")
	u.waitText("s", "picker-start")
	u.closeHelp()
	u.waitText("Dispatch #7 Add the store")
	u.press("s")
	u.waitStatus("on #7 in a new worktree")
	u.toRunning()
	u.waitSession(waitDeadline, 7, "Add the store", "Working")
	id := w.session("api", 7)
	w.waitPane(id, "fake agent: session", 1)

	// a doesn't attach: the ? after it is Focus's, not the agent's.
	u.find("#7 Add the store")
	u.waitText("x attach")
	u.press("a")
	u.openHelp("Project view")
	u.closeHelp()
	if c := w.clients(); len(c) != 0 {
		t.Errorf("a attached to %q, want x alone to", c)
	}

	// x does. There the old key goes to the agent, whose terminal takes the
	// line after it, and the new one comes back.
	u.press("x")
	w.waitClients("attached", id)
	u.waitText("fake agent: session")
	u.press("ctrl+]")
	u.typeText("still here")
	u.press("enter")
	w.waitPane(id, "still here", 1)
	if c := w.clients(); strings.Join(c, ",") != id {
		t.Errorf("clients attached after Ctrl-]: %q, want %q", c, id)
	}
	u.press("ctrl+o")
	w.waitClients("detached")
	u.waitStatus("Back from #7. It keeps running.")
}
