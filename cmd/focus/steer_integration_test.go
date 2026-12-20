package main

import (
	"context"
	"os"
	"os/exec"
	"slices"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// TestReplyAndStopInTmux dispatches to test/fakeagent in Focus's own tmux
// server, where the agent asks a question. A reply from the panel reaches
// the agent through its pane and the session returns to Working; Stop then
// ends the pane, the session shows Stopped, and its worktree and branch
// stay (US3.1, US3.6).
func TestReplyAndStopInTmux(t *testing.T) {
	// The push signal needs no gh, which the test's empty HOME has no login
	// for; nothing is pushed, so the question leaves the session Blocked.
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	s := r.dispatch("")
	r.waitFor("Blocked: question", rules.Status{State: rules.Blocked, Reason: rules.Question}, nil)

	const reply = "Use SQLite, in WAL mode."
	got, err := r.d.Reply(context.Background(), s.ID, reply)
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if st, _ := core.ParseStatus(got.State, got.Reason); st.State != rules.Working {
		t.Errorf("Reply returned %q %q, want Working at once", got.State, got.Reason)
	}
	r.waitFor("Working with the agent's turn started on the reply", rules.Status{State: rules.Working}, func(evs []store.Event) bool {
		return slices.Contains(agentPrompts(evs), reply)
	})

	got, err = r.d.Stop(context.Background(), s.ID)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !got.Stopped || got.State != "stopped" {
		t.Errorf("Stop returned stopped=%v %q, want Stopped", got.Stopped, got.State)
	}
	if out, err := r.tmux("has-session", "-t", "="+s.ID); err == nil {
		t.Errorf("the session's tmux session is still there after Stop: %s", out)
	}
	// Whatever the dying agent's hooks report, rule 1 keeps it Stopped.
	time.Sleep(500 * time.Millisecond)
	r.waitFor("Stopped", rules.Status{State: rules.Stopped}, nil)

	if _, err := os.Stat(s.WorktreePath); err != nil {
		t.Errorf("the worktree is gone after Stop: %v", err)
	}
	if out, err := exec.Command("git", "-C", r.dev, "rev-parse", "--verify", "--quiet", "refs/heads/"+s.Branch).CombinedOutput(); err != nil {
		t.Errorf("the branch %s is gone after Stop: %v %s", s.Branch, err, out)
	}
}
