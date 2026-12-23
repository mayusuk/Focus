package tui

import (
	"fmt"
	"testing"

	"github.com/mayusuk/focus/internal/store"
)

// TestJumpWithOutsideSessions: b takes Focus's own sessions, which it can
// answer for, and passes over the outside ones. With only outside ones
// Blocked, it says where the longest waiting runs, and stays.
func TestJumpWithOutsideSessions(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	st := newStore(t)
	seedProjects(t, st, jumpSessions[0], jumpSessions[1])
	for i, o := range []struct{ id, agent, project, state string }{
		{"first", "claude", "api", "blocked"},
		{"second", "codex", "", "blocked"},
		{"busy", "claude", "api", "working"},
	} {
		if _, _, err := st.UpsertOutside(ctx, o.agent, o.id, store.OutsideProcess{PID: i + 1, Started: tNow},
			func(s *store.OutsideSession, _ store.OutsideBefore) error {
				s.Project, s.State, s.Terminal = o.project, o.state, "iTerm.app"
				s.TTY, s.Folder = fmt.Sprintf("/dev/ttys00%d", i), "/Users/dev/"+o.id
				return nil
			}); err != nil {
			t.Fatal(err)
		}
	}
	p, v := startRouter(t, st)
	for range 2 {
		p.keys("b")
		waitJump(p, v, "api", "a-ask")
	}

	if _, err := st.UpdateSession(ctx, "a-ask", func(s *store.Session) error {
		s.State, s.Reason = "working", ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.keys("b")
	if failure := waitMessage(p, "Claude Code waits for you in iTerm2 (ttys000), in ~/first"); failure {
		t.Error("where the session runs shows as an error")
	}
	if err := st.DeleteOutside(ctx, "claude", "first"); err != nil {
		t.Fatal(err)
	}
	p.keys("b")
	waitMessage(p, "Codex waits for you in iTerm2 (ttys001), in ~/second")
	if err := st.DeleteOutside(ctx, "codex", "second"); err != nil {
		t.Fatal(err)
	}
	p.keys("b")
	waitMessage(p, NothingBlockedText)
}
