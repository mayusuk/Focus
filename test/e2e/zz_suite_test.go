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

	// The Project view: the filter, refresh, dispatch.
	u.openProject("shop")
	u.waitText("Backlog (2)")
	u.press("f")
	u.waitStatus("INSERT")
	u.typeText("bug")
	u.press("enter")
	u.waitText("Backlog (1 of 2)")
	u.press("esc")
	u.waitStatus("Filter cleared")
	u.waitText("Backlog (2)")
	u.press("R")
	u.waitStatus("Refreshing the backlog")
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
	// the panel and opens it again; Ctrl-W, z, Tab and Shift-Tab work its
	// panes; j, k, G and g g move the selection.
	u.waitSession(waitDeadline, 7, "Add the store", "Blocked: question")
	u.press("esc")
	u.waitText("Enter peeks at")
	u.press("esc")
	u.waitProjects()
	u.press("b")
	u.waitStatus("Projects › shop")
	u.waitText(peekQuestion)
	u.waitText("Should I go on?")
	u.press("enter")
	u.waitText("Enter peeks at")
	u.press("enter")
	u.waitText(peekQuestion)
	u.press("ctrl+w", "z")
	u.waitGone("Backlog (")
	u.press("z")
	u.waitText("Backlog (")
	u.press("ctrl+w", "tab", "shift+tab")
	u.press("j", "k", "G", "g", "g")
	u.find("#7 Add the store")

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
	// it up. Ctrl-D asks before a second session; Esc cancels the picker.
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

	// c and X ask before they delete anything, and A before it stops the
	// agent. An archived session shows on the Archived page, where A brings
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
	u.press("tab")
	u.waitText("› ", "Done", "#7 Add the store")
	u.press("A")
	u.waitStatus("Brought #7 back")
	u.waitText("Archived (0)")
	u.press("shift+tab")
	u.waitText("Backlog (")
	u.waitSession(waitDeadline, 7, "Add the store", "Done")
	u.find("#7 Add the store")
	u.press("ctrl+d")
	u.waitText(tui.AgainQuestion)
	u.typeText("y")
	u.press("enter")
	u.waitText("Dispatch #7 again")
	u.press("esc")
	u.waitStatus("Dispatch cancelled")

	// With a second session, in web, #7 is a ticket group: Enter opens its
	// row to the sessions, and h closes it from one of them.
	w.groupWith(id, "web")
	u.waitText("▸ ", "api Done · web Done")
	u.find("#7 Add the store")
	u.press("enter")
	u.waitText("▾ ", "api Done · web Done")
	u.press("j")
	u.waitText("› ", "api #7 Add the store")
	u.press("h")
	u.waitText("▸ ", "api Done · web Done")
	// Off the group's row, where the panel's pane lists the sessions even
	// while the panel is closed.
	u.find("#3 Fix the login redirect")

	// Esc closes the peek panel when it is open, then goes back to the
	// Projects view, where q quits.
	u.press("esc")
	if !u.onProjects() {
		u.waitText("Enter peeks at")
		u.press("esc")
	}
	u.waitProjects()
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

// groupWith puts session id, which is done, in a ticket group of two: it
// stores a second done session of the same ticket, in repo. Nothing
// dispatches a ticket into several repos yet, so the store is the only way
// to a group.
func (w *world) groupWith(id, repo string) {
	w.t.Helper()
	ctx, st := context.Background(), w.openStore()
	first, err := st.UpdateSession(ctx, id, func(s *store.Session) error {
		s.GroupID = "group-" + id
		return nil
	})
	if err != nil {
		w.t.Fatal(err)
	}
	if _, err := st.InsertSession(ctx, store.Session{
		ID: id + "-" + repo, Project: first.Project, RepoPath: w.repos[repo].path, Repo: "acme/" + repo,
		TicketRepo: first.TicketRepoName(), TicketNumber: first.TicketNumber, TicketTitle: first.TicketTitle,
		GroupID: first.GroupID, Agent: first.Agent, Model: first.Model, Host: first.Host,
		State: first.State, Done: true,
	}); err != nil {
		w.t.Fatal(err)
	}
}

// TestSC006CheckoutsUnchanged is SC-006: after the whole suite, each of the
// developer's own checkouts has the branch, git status and files it had
// before Focus ran. Every test that made a world registered its checkouts.
func TestSC006CheckoutsUnchanged(t *testing.T) {
	suiteMu.Lock()
	cs := slices.Clone(checkouts)
	suiteMu.Unlock()
	if len(cs) == 0 {
		t.Skip("no test made a checkout")
	}
	for _, c := range cs {
		after := c.snapshot(t)
		if after.branch != c.before.branch {
			t.Errorf("%s (from %s) is on %q, was on %q", c.path, c.test, after.branch, c.before.branch)
		}
		if after.status != c.before.status {
			t.Errorf("git status of %s (from %s) changed:\nbefore:\n%s\nafter:\n%s", c.path, c.test, c.before.status, after.status)
		}
		if !slices.Equal(after.files, c.before.files) {
			t.Errorf("the files of %s (from %s) changed:\nbefore: %q\nafter:  %q", c.path, c.test, c.before.files, after.files)
		}
	}
	t.Logf("%d checkouts as they were", len(cs))
}
