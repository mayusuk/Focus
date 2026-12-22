package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// lifecycleInTmux dispatches to a fake agent in Focus's own tmux server, which
// asks a question and still runs.
func lifecycleInTmux(t *testing.T) (*tmuxDispatch, store.Session) {
	t.Helper()
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush // needs no gh
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	s := r.dispatch("")
	r.waitFor("Blocked: question", itQuestion, nil)
	return r, s
}

// wantAfter checks that session s's pane is gone, and whether its worktree and
// branch are kept, once the agent's last hooks have run.
func (r *tmuxDispatch) wantAfter(s store.Session, kept bool) {
	r.t.Helper()
	if out, err := r.tmux("has-session", "-t", "="+s.ID); err == nil {
		r.t.Errorf("the session's tmux session is still there: %s", out)
	}
	time.Sleep(500 * time.Millisecond)
	if _, err := os.Stat(s.WorktreePath); (err == nil) != kept {
		r.t.Errorf("the worktree: %v; want it kept: %v", err, kept)
	}
	err := exec.Command("git", "-C", r.dev, "rev-parse", "--verify", "--quiet", "refs/heads/"+s.Branch).Run()
	if (err == nil) != kept {
		r.t.Errorf("the branch %s: %v; want it kept: %v", s.Branch, err, kept)
	}
}

func TestArchiveInTmux(t *testing.T) {
	r, s := lifecycleInTmux(t)
	if _, err := r.d.Archive(context.Background(), s.ID); err != nil {
		t.Fatalf("Archive: %v", err)
	}
	r.wantAfter(s, true)
	if got, _ := r.waitFor("Stopped", rules.Status{State: rules.Stopped}, nil); !got.Archived {
		t.Error("not archived")
	}
}

func TestRemoveInTmux(t *testing.T) {
	r, s := lifecycleInTmux(t)
	if _, err := r.d.Remove(context.Background(), s.ID, core.RemoveOptions{}); err != nil {
		t.Fatalf("Remove: %v", err)
	}
	r.wantAfter(s, false)
	if got, err := r.st.GetSession(context.Background(), s.ID); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("the session is still there: %+v, %v", got, err)
	}
}

func TestCleanUpInTmux(t *testing.T) {
	r, s := lifecycleInTmux(t)
	if _, err := r.d.MarkDone(context.Background(), s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.d.CleanUp(context.Background(), s.ID, core.RemoveOptions{}); err != nil {
		t.Fatalf("CleanUp: %v", err)
	}
	r.wantAfter(s, false)
	got, _ := r.waitFor("Done", rules.Status{State: rules.Done}, nil)
	if got.WorktreePath != "" || got.Branch != s.Branch {
		t.Errorf("worktree %q and branch %q after the clean-up", got.WorktreePath, got.Branch)
	}
}
