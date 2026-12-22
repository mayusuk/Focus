//go:build integration

package e2e

import (
	"context"
	"testing"
)

// TestResume is US13.1 for both agents: a session goes on with its earlier
// conversation, in the same worktree, after its agent crashed, after the
// developer stopped it, and after the tmux server died while Focus was
// closed, as in a restart of the Mac.
func TestResume(t *testing.T) {
	for _, a := range []struct{ name, label, model string }{
		{"claude", "Claude Code", "opus"},
		{"codex", "Codex", "gpt-6.3-astra"},
	} {
		t.Run(a.name, func(t *testing.T) {
			const title = "Add the store"
			w := newWorld(t, shop)
			w.script("shop", "api", 7, "prompt", "ask Which database should it use?", "wait", "crash 3")
			u := w.startFocus()
			u.openProject("shop")
			u.dispatchTo(a.label, a.model, 7, title)
			u.waitSession(waitDeadline, 7, title, "Blocked: question")
			id := w.session("api", 7)
			s, err := w.openStore().GetSession(context.Background(), id)
			if err != nil {
				t.Fatal(err)
			}
			if s.AgentSessionID == "" {
				t.Fatal("Focus doesn't know the agent's session ID, so it has no conversation to resume")
			}
			// The agent starts again on the same conversation. Each resume
			// opens a new pane, so what it shows is that agent's alone.
			resumed := func() {
				t.Helper()
				w.waitPane(id, "fake agent: resumed session "+s.AgentSessionID, 1)
			}

			// A crash, then a resume with a prompt.
			u.press("r")
			u.waitText("reply to #7:")
			u.answer("Use SQLite.")
			u.waitSession(waitDeadline, 7, title, "Failed")
			w.resumeScript("shop", "api", 7, "prompt", "ask Is the schema right?", "wait")
			u.press("u")
			u.waitText("resume #7, and tell it (optional):")
			u.answer("Carry on with the schema.")
			u.waitStatus("Resumed #7 with your prompt")
			resumed()
			w.waitPane(id, "prompt: Carry on with the schema.", 1)
			u.waitSession(waitDeadline, 7, title, "Blocked: question")
			u.waitText("Asks: Is the schema right?")

			// A stop, then a resume without a prompt: Focus can't tell what the
			// agent is doing until it is told what to do next.
			u.press("s")
			u.waitText("Stop #7? Its worktree and branch stay. [y/N]")
			u.answer("y")
			u.waitStatus("Stopped #7; its worktree and branch stay")
			u.waitSession(waitDeadline, 7, title, "Stopped")
			w.resumeScript("shop", "api", 7, "wait", "ask Should I add an index?", "wait")
			u.press("u")
			u.waitText("resume #7, and tell it (optional):")
			u.press("enter")
			u.waitStatus("Resumed #7")
			resumed()
			u.waitSession(waitDeadline, 7, title, "Blocked: unclear")
			u.waitText("Resumed with its earlier conversation: tell it what to do next")
			u.press("r")
			u.waitText("reply to #7:")
			u.answer("Go on with the queries.")
			u.waitStatus("Sent the reply to #7")
			w.waitPane(id, "prompt: Go on with the queries.", 1)
			u.waitSession(waitDeadline, 7, title, "Blocked: question")
			u.waitText("Asks: Should I add an index?")

			// The tmux server dies while Focus is closed. Opened again, Focus
			// shows the session Stopped, and resumes it.
			u.quit()
			if out, err := w.tmux("kill-server"); err != nil {
				t.Fatalf("tmux kill-server: %v: %s", err, out)
			}
			w.resumeScript("shop", "api", 7, "prompt", "ask Is the index right?", "wait")
			u = w.startFocus()
			u.openProject("shop")
			u.waitSession(waitDeadline, 7, title, "Stopped")
			u.find("#7 " + title)
			u.press("u")
			u.waitText("resume #7, and tell it (optional):")
			u.answer("Add the index.")
			u.waitStatus("Resumed #7 with your prompt")
			resumed()
			w.waitPane(id, "prompt: Add the index.", 1)
			u.waitSession(waitDeadline, 7, title, "Blocked: question")
			u.waitText("Asks: Is the index right?")
		})
	}
}
