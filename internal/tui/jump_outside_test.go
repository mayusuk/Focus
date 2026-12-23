package tui

import (
	"fmt"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/store"
)

// TestJumpWithOutsideSessions: b takes Focus's own sessions, which it can
// answer for, before the outside ones, and then goes on to those, in a project
// and under Other sessions, whatever their wait.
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
	lands := func(view ViewID, key, where string) {
		t.Helper()
		p.waitFor(5*time.Second, "b to land on "+key, func(m *Model) bool {
			r, ok := m.FocusedList().Selected()
			return m.Current().ID() == view && ok && r.Key() == key
		})
		if s := p.screen(); !showsUnwrapped(s, where) {
			t.Errorf("the panel doesn't say %q:\n%s", where, s)
		}
	}
	for range 2 {
		p.keys("b")
		waitJump(p, v, "api", "a-ask")
		p.keys("b")
		lands(Project, "session:outside:claude/first", "in iTerm2 (ttys000)")
		p.keys("b")
		lands(Projects, "session:outside:codex/second", "in iTerm2 (ttys001)")
	}

	if _, err := st.UpdateSession(ctx, "a-ask", func(s *store.Session) error {
		s.State, s.Reason = "working", ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	p.keys("b")
	lands(Project, "session:outside:claude/first", "in iTerm2 (ttys000)")
	for agent, id := range map[string]string{"claude": "first", "codex": "second"} {
		if err := st.DeleteOutside(ctx, agent, id); err != nil {
			t.Fatal(err)
		}
	}
	waitMessage(p, "ended")
	p.keys("b")
	waitMessage(p, NothingBlockedText)
}
