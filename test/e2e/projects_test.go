//go:build integration

package e2e

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/core"
)

// site is a second project beside shop, with one repo.
var site = projectSpec{name: "site", repos: []repoSpec{
	{name: "docs", tickets: []ticketSpec{{number: 12, title: "Write the guide", pr: 51}}},
}}

// TestTwoProjectsOneAcrossTwoRepos is Phase 3's "Done when": two projects,
// one of them with two repos. One ticket goes into both repos and one into
// the other project; the group's question is answered from the other project
// with one key; both pull requests merge; and both sessions are cleaned up
// and archived.
func TestTwoProjectsOneAcrossTwoRepos(t *testing.T) {
	w := newWorld(t, shop, site)
	w.recordPR("web", 7, 41) // the shop ticket is api's; web's branch gets a pull request too
	w.script("shop", "api", 7, "prompt", "ask Should the store use WAL mode?", "wait",
		"commit", "push", "ask I pushed the store and opened a pull request.", "wait")
	w.script("shop", "web", 7, "prompt", "wait",
		"commit", "push", "ask I pushed the page and opened a pull request.", "wait")
	w.script("site", "docs", 12, "prompt",
		"commit", "push", "ask I pushed the guide and opened a pull request.", "wait")
	const ticket = "#7 Add the store"

	// One ticket into both of shop's repos: one row, Blocked by api's
	// question while web works.
	u := w.startFocus()
	u.openProject("shop")
	u.dispatchInto(7, "Add the store", "api", "web")
	u.waitStatus("Started 2 sessions on #7, in acme/api and acme/web")
	u.toRunning()
	u.waitGroup(waitDeadline, ticket, "Blocked: question", "api Blocked: question", "web Working")
	u.waitBacklog(1)
	api, web := w.session("api", 7), w.session("web", 7)

	// One ticket in the other project.
	u.toProjects()
	u.openProject("site")
	u.dispatch(12, "Write the guide")
	u.waitSession(waitDeadline, 12, "Write the guide", "Ready for review")
	docs := w.session("docs", 12)

	// Only the single dispatch's pull request may close its ticket.
	for _, id := range []string{api, web} {
		w.waitPane(id, "Part of acme/api#7", 1)
		for _, closing := range []string{"Fixes #", "Fixes acme/"} {
			if strings.Contains(w.pane(id), closing) {
				t.Errorf("the prompt of a session in a group says %q, which would close the ticket:\n%s", closing, w.pane(id))
			}
		}
	}
	w.waitPane(docs, "Fixes #12", 1)

	// From site's view, b lands on api's session inside its group, and a
	// reply there answers it.
	u.waitStatus("Blocked 1")
	u.press("b")
	u.waitStatus("Projects › shop")
	u.waitText("› ", "Blocked: question", "api "+ticket)
	u.waitText(peekQuestion)
	u.waitText("Should the store use WAL mode?")
	u.press("r")
	u.waitText("reply to #7 in acme/api:")
	u.answer("Yes, WAL.")
	u.waitStatus("Sent the reply to #7 in acme/api")
	w.waitPane(api, "prompt: Yes, WAL.", 1)

	// The group is up for review only once both repos are.
	u.waitGroup(waitDeadline, ticket, "Working", "api Ready for review", "web Working")
	w.typeInPane(web, "Go on.")
	u.waitGroup(waitDeadline, ticket, "Ready for review", "api Ready for review", "web Ready for review")

	// Both merge, and Focus says so and names the key that cleans up.
	w.merge("api", 7, 31)
	w.merge("web", 7, 41)
	u.waitFor(core.PRsEvery+waitDeadline, "offering the cleanup of a merged session", func() bool {
		return strings.Contains(u.status(), "Done: c cleans up")
	})
	// A poll between the two merges sees only api's; the next one sees web's.
	u.waitGroup(core.PRsEvery+waitDeadline, ticket, "Done", "api Done", "web Done")

	// The group's row says what is left to do on GitHub, with the panel closed.
	// Esc on the row closes only the panel.
	u.press("h")
	u.waitText("▸ ", "api Done · web Done")
	u.press("esc")
	u.waitPanelClosed()
	u.waitStatus("Projects › shop")
	u.waitText("acme/api#7 is still open, and no pull request closes it: close it on GitHub.")

	// h again closes the Done line, which goes on saying that a ticket is open.
	u.press("h")
	u.waitText("› ✓ Done (2) · 1 ticket still open")
	u.waitGone("no pull request closes it")
	u.press("enter", "j")
	u.waitText("› ✓ Done", ticket)
	u.press("enter")
	u.waitText("▾ ", "api Done · web Done")

	// Clean up both. GitHub deleted the branches after a squash merge, so
	// their commits are on no branch there, and still nothing asks about them.
	for _, repo := range []string{"api", "web"} {
		u.press("j")
		u.waitText("› ", "Done", repo+" "+ticket)
		u.press("c")
		u.waitText("Clean up #7 in acme/" + repo + ": delete its worktree and branch pr-#7?")
		u.answer("y")
		u.waitStatus("Cleaned up #7 in acme/" + repo + ": its worktree and branch went")
		w.checkGone("shop", repo, 7)
	}
	u.waitGroup(waitDeadline, ticket, "Done", "api Done", "web Done")

	// Archive both, web's first. The ticket is still open, so it returns to
	// the backlog with the last of them. The spaces are the message's end: it
	// doesn't say that web's worktree and branch stay, as both are gone.
	u.press("A")
	u.waitStatus("Archived #7 in acme/web  ")
	u.waitText("Archived (1)")
	u.waitBacklog(1)
	u.waitText("› ", "Done", ticket, "acme/api")
	u.press("A")
	u.waitStatus("Archived #7 in acme/api; its ticket is back in the backlog")
	u.waitText("Archived (2)")
	u.waitBacklog(2)
}

// TestARepoThatDoesNotStart is a dispatch into two repos of which one can't
// make its worktree: the group is Failed, the other session works on, and
// once the cause is gone, resuming starts the missing one.
func TestARepoThatDoesNotStart(t *testing.T) {
	w := newWorld(t, shop)
	w.recordPR("web", 7, 41)
	w.script("shop", "api", 7, "prompt", "wait",
		"commit", "push", "ask I pushed the store and opened a pull request.", "wait")
	w.script("shop", "web", 7, "prompt", "ask Which page shows the store?", "wait")
	const ticket = "#7 Add the store"

	// Something else has the folder of web's worktree.
	inTheWay := w.worktree("shop", "web", 7)
	if err := os.MkdirAll(inTheWay, 0o755); err != nil {
		t.Fatal(err)
	}
	w.writeFile(filepath.Join(inTheWay, "notes.txt"), "not Focus's\n")

	u := w.startFocus()
	u.openProject("shop")
	u.dispatchInto(7, "Add the store", "api", "web")
	u.waitStatus("#7 didn't start in acme/web:")
	u.toRunning()
	u.waitGroup(waitDeadline, ticket, "Failed", "api Working", "web Failed")

	// api's session works on, up to its pull request.
	w.typeInPane(w.session("api", 7), "Go on.")
	u.waitGroup(waitDeadline, ticket, "Failed", "api Ready for review", "web Failed")
	if !w.exists(filepath.Join(inTheWay, "notes.txt")) {
		t.Error("the dispatch deleted the file that was in the way")
	}

	// With the folder out of the way, u starts web's session.
	if err := os.RemoveAll(inTheWay); err != nil {
		t.Fatal(err)
	}
	u.press("enter")
	u.waitText("▾ ", "web Failed")
	u.press("j", "j")
	u.waitText("› ", "Failed", "web "+ticket)
	u.press("u")
	u.waitText("resume #7 in acme/web, and tell it (optional):")
	u.press("enter")
	u.waitText("#7 in acme/web never got a worktree. Make one and start the agent in it with its first prompt? [y/N]")
	u.answer("y")
	u.waitStatus("Started #7 in acme/web again with its first prompt")
	w.waitPane(w.session("web", 7), "Part of acme/api#7", 1)
	u.waitGroup(waitDeadline, ticket, "Blocked: question", "api Ready for review", "web Blocked: question")
	u.waitText("Asks: Which page shows the store?")
}
