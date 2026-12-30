//go:build integration

package e2e

import (
	"fmt"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/tui"
)

// follow presses key, by Bubble Tea's name, once the hint line shows it with
// what it does.
func (u *focusTUI) follow(key, does string) {
	u.t.Helper()
	hint := tui.KeyLabel(key) + " " + does
	u.waitFor(waitDeadline, fmt.Sprintf("hinting %q", hint), func() bool {
		l := u.lines()
		return strings.Contains("  "+l[len(l)-2]+"  ", "  "+hint+"  ")
	})
	u.press(key)
}

// TestSC008FirstUseByTheHints is SC-008 as far as a test can take it: in a
// terminal of 80×24, with one project, a ticket is dispatched, its question
// answered and its permission approved, and every key pressed is one the hint
// line shows at that moment with what it does, the Enter that sends the answer
// included. Whether a person sees them too is the owner's check on a fresh Mac
// (docs/release-check-phase-4.md).
func TestSC008FirstUseByTheHints(t *testing.T) {
	const question = "Which index should I use?"
	w := newWorld(t, projectSpec{name: "shop", repos: []repoSpec{{name: "api", tickets: []ticketSpec{
		{number: 7, title: "Add the store"},
	}}}})
	w.script("shop", "api", 7, "prompt", "ask "+question, "wait", "permission Bash", "ask All done?", "wait")
	u := w.startFocusSized(80, 24)

	u.waitText("› ", "shop")
	u.follow("enter", "open")
	u.waitStatus("Projects › shop")
	// With nothing in Running, the project opens on its backlog.
	u.waitText("› ", "#7 Add the store")
	u.follow("d", "dispatch")
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.follow("enter", "start")
	id := w.session("api", 7)
	u.follow("1", "Running")

	u.waitText("› ", "Blocked: question", "#7 Add")
	u.follow("enter", "peek")
	u.waitPanel("Which index should")
	u.follow("r", "reply")
	u.waitText("reply to #7:")
	u.typeText("The first one.")
	u.follow("enter", "send")
	w.waitPane(id, "prompt: The first one.", 1)

	u.waitText("› ", "Blocked: permission", "#7 Add")
	u.follow("y", "approve")
	w.waitPane(id, "approved", 1)
	w.waitPane(id, "All done?", 1)
	u.waitText("› ", "Blocked: question", "#7 Add")
}
