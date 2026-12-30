//go:build integration

package e2e

import (
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/tui"
)

// TestReadTickets is FR-052 at 80 columns: Enter on a ticket shows its details
// over the whole view, with its description rendered and scrolled to its end,
// ] and [ go through the list, d dispatches the ticket shown and goes back to
// Backlog, and b leaves the page for the session that waits. Nothing that
// another person writes in a ticket does anything to the terminal.
func TestReadTickets(t *testing.T) {
	long := "# What is wrong\n\nThe store **loses** rows.\n\n" + strings.Repeat("- [ ] another step\n", 60) + "\nThis is the end."
	hostile := "Before.\x1b[2J\x1b[H &#27;[2J&#27;[H \x1b]2;owned\x07 [link](http://a.example/\x1b[2J) After."
	w := newWorld(t, projectSpec{name: "shop", repos: []repoSpec{{name: "api", tickets: []ticketSpec{
		{number: 7, title: "Add the store", body: long, labels: []string{"backend"}, assignees: []string{"dev1"}},
		{number: 8, title: "Drop \x1b[2Jthe cache", body: hostile},
	}}}})
	w.script("shop", "api", 7, "prompt", "ask Which index?", "wait")
	u := w.startFocusSized(80, 24)
	u.openProject("shop")
	u.waitHeading("Backlog (2)")

	u.find("#7 Add the store")
	u.press("enter")
	u.waitText("Ticket #7")
	u.waitText("Labels", "backend")
	u.waitText("Author", "@ana")
	u.waitText("Assignees", "@dev1")
	u.waitText("# What is wrong")
	u.waitText("The store loses rows.")
	u.waitText(tui.CommentsText)
	if u.shows("Archived (") || u.shows("This is the end.") {
		t.Error("the tabs, or the description's end, show at the top of the page")
	}
	u.press("G")
	u.waitText("This is the end.")
	u.press("g", "g")
	u.waitText("# What is wrong")

	// The other ticket is before or after it.
	u.press("]", "[")
	for _, key := range []string{"]", "["} {
		if u.shows("Ticket #7") {
			u.press(key)
		}
	}
	u.waitText("Ticket #8")
	u.waitText(`Drop \x1b[2Jthe cache`)
	u.waitText("Before.")
	u.waitText("After.")
	u.waitText("&#27;[2J&#27;[H")
	u.waitText("╭─") // the frame is whole: nothing cleared it
	u.waitText(tui.CommentsText)
	u.press("esc")
	u.waitHeading("Backlog (2)")
	u.waitText("› ", "#8 Drop")

	u.find("#7 Add the store")
	u.press("enter")
	u.waitText("Ticket #7")
	u.press("d")
	u.waitText("Dispatch #7 Add the store")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.press("enter")
	u.waitHeading("Backlog (1)")
	u.waitText("› ", "#8 Drop")
	u.press("enter")
	u.waitText("Ticket #8")
	u.waitStatus("Blocked 1")
	u.press("b")
	u.waitGone("Ticket #8")
	u.waitPanel("Which index?")
}
