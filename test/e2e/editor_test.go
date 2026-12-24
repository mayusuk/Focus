//go:build integration

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestEditFromTheDiff is US7: from a line of a hunk, e opens the session's
// file in the developer's editor at that line, and the edit shows in the diff
// on the way back. While the session is Working the file opens read-only: by
// the editor's own flag, or as a copy for an editor Focus doesn't know.
func TestEditFromTheDiff(t *testing.T) {
	const typed = "typed in the editor"
	w := newWorld(t, shop)
	w.editor("vim", typed)
	w.script("shop", "api", 7, "prompt", "ask Shall I go on?", "wait", "wait")
	u := w.startFocus()
	u.openProject("shop")
	u.dispatch(7, "Add the store")
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")

	// The session's work so far: line 20 of the text, the file's line 21.
	readme := filepath.Join(w.worktree("shop", "api", 7), "README.md")
	b, err := os.ReadFile(readme)
	if err != nil {
		t.Fatal(err)
	}
	w.writeFile(readme, strings.Replace(string(b), "line 20\n", "line twenty\n", 1))

	// openHunk opens the diff on the changed line.
	openHunk := func() {
		t.Helper()
		u.find("#7 Add the store")
		u.press("D")
		u.waitStatus("shop › Diff #7")
		u.waitText("Worktree · pr-#7")
		u.waitText("README.md")
		u.press("enter")
		u.waitText("line twenty")
		u.find("line twenty")
	}
	content := func() string {
		t.Helper()
		b, err := os.ReadFile(readme)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Blocked: the editor opens the worktree's own file, and the diff is
	// read again, with the same line selected.
	openHunk()
	u.press("e")
	waitFile(t, w.editorLog, "+21 -- "+readme, 1)
	u.waitText(typed)
	u.waitText("› ", "line twenty")
	edited := content()
	if !strings.Contains(edited, "line twenty\n"+typed+"\nline 21\n") {
		t.Errorf("the editor changed the file to:\n%s\nwant %q under line twenty", edited, typed)
	}
	u.press("q")
	u.waitGone("Diff #7")

	// Working: vim gets its read-only flag.
	u.find("#7 Add the store")
	u.press("r")
	u.waitText("reply to #7:")
	u.answer("Go on.")
	u.waitSession(waitDeadline, 7, "Add the store", "Working")
	openHunk()
	u.press("e")
	waitFile(t, w.editorLog, "-R +21 -- "+readme, 1)
	u.waitStatus("README.md was read-only, since the session was Working")
	u.quit()

	// An editor Focus has no flag for gets a copy, which it can't write
	// either, and which is gone once it exits.
	w.editor("scribe", typed)
	u = w.startFocus()
	u.openProject("shop")
	openHunk()
	u.press("e")
	u.waitStatus("README.md was a read-only copy, since the session was Working")
	waitFile(t, w.editorLog, "refused", 1)
	log, err := os.ReadFile(w.editorLog)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(log)), "\n")
	opened := lines[len(lines)-2] // before "refused"
	if !strings.Contains(opened, "focus-read-only-") || w.exists(opened) {
		t.Errorf("the editor opened %q, want a copy that is gone since", opened)
	}
	if got := content(); got != edited {
		t.Errorf("the session's file changed while it was Working:\n%s", got)
	}
}
