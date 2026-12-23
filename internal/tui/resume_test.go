package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// resumableRows are the sessions u works on, by name in messages.
var resumableRows = []struct{ id, name string }{{"failed", "#17"}, {"stopped", "#20"}}

// noConversation is core's refusal of a session with nothing to go back to.
func noConversation(id string) error {
	return fmt.Errorf("can't resume session %s: %w", id, core.ErrNoConversation)
}

// waitState waits for the selected session to be id, in state st.
func waitState(p *program, v *ProjectView, id string, st rules.State) {
	p.t.Helper()
	p.waitFor(5*time.Second, fmt.Sprintf("%s selected and %s", id, core.StateName(st)), func(m *Model) bool {
		r, ok := v.selectedSession()
		got, _ := r.status()
		return ok && r.sd.session.ID == id && got.State == st
	})
}

// waitQuestion waits for the start-over question about name.
func waitQuestion(p *program, name string) {
	p.t.Helper()
	p.waitFor(5*time.Second, "the start-over question", func(m *Model) bool {
		return m.input != nil && m.input.Label == fmt.Sprintf(StartOverQuestion, name)
	})
}

// TestResume: u asks for an optional prompt; Enter resumes with it or with
// none, and Esc resumes nothing. The session stays selected as it moves.
func TestResume(t *testing.T) {
	for _, row := range resumableRows {
		for _, tc := range []struct {
			name, typed, sent, says string
			state                   rules.State
		}{
			{"with text", "go on, please", "go on, please", "Resumed " + row.name + " with your prompt", rules.Working},
			{"with none", "", "", "Resumed " + row.name, rules.Blocked},
			{"with spaces", "  ", "", "Resumed " + row.name, rules.Blocked},
		} {
			t.Run(row.id+" "+tc.name, func(t *testing.T) {
				p, v, f, _ := startPeek(t, peekSetup{})
				selectRow(p, v, "session:"+row.id)
				p.keys("u")
				waitScreen(p, "resume "+row.name+", and tell it (optional): ")
				p.look(func(m *Model) {
					if m.Mode() != Insert {
						t.Error("u didn't open a line to type in")
					}
				})
				p.keys("esc")
				waitMessage(p, "Nothing resumed")
				if calls := f.recorded(); len(calls) != 0 {
					t.Fatalf("Esc called %+v", calls)
				}

				p.keys("u")
				p.typeText(tc.typed)
				p.keys("enter")
				if failure := waitMessage(p, tc.says); failure {
					t.Error("a resume that worked shows as a failure")
				}
				if got, want := f.recorded(), []steerCall{{"Resume", row.id, tc.sent}}; !slices.Equal(got, want) {
					t.Errorf("calls %+v, want %+v", got, want)
				}
				waitState(p, v, row.id, tc.state)
			})
		}
	}
}

// TestResumeStartOver: with no conversation to go back to, Focus asks before
// it starts the agent again. y does, with the text already typed; n, Enter
// alone and Esc don't.
func TestResumeStartOver(t *testing.T) {
	for _, row := range resumableRows {
		t.Run(row.id, func(t *testing.T) {
			p, v, f, _ := startPeek(t, peekSetup{})
			selectRow(p, v, "session:"+row.id)
			calls := 0
			for _, answer := range []string{"n", "", "esc", "y"} {
				f.setErr(noConversation(row.id))
				p.keys("u")
				p.typeText("use v2")
				p.keys("enter")
				waitQuestion(p, row.name)
				calls++
				f.setErr(nil)
				if answer == "esc" {
					p.keys("esc")
				} else {
					p.typeText(answer)
					p.keys("enter")
				}
				if answer == "y" {
					break
				}
				waitMessage(p, "Nothing resumed")
				if got := f.recorded(); len(got) != calls {
					t.Fatalf("%q called %+v", answer, got[calls:])
				}
			}
			waitMessage(p, "Started "+row.name+" again with its first prompt")
			got := f.recorded()
			if want := (steerCall{"StartOver", row.id, "use v2"}); got[len(got)-1] != want || len(got) != calls+1 {
				t.Errorf("calls %+v, want the last to be %+v", got, want)
			}
			waitState(p, v, row.id, rules.Working)
		})
	}
}

// blankOverlay is an open overlay that draws nothing.
type blankOverlay struct{}

func (blankOverlay) Scope() ViewID          { return Picker }
func (blankOverlay) Cancel(*Model)          {}
func (blankOverlay) Render(int, int) string { return "" }
func (blankOverlay) Hints() []KeyHint       { return nil }

// TestResumeStartOverMovedOn: a refusal that comes back after the developer
// moved on or started typing asks nothing, and leaves what they type alone.
func TestResumeStartOverMovedOn(t *testing.T) {
	for _, tc := range []struct {
		name string
		do   func(p *program, v *ProjectView)
		mode Mode
	}{
		{"another row", func(p *program, v *ProjectView) { selectRow(p, v, "session:working") }, Normal},
		{"typing", func(p *program, v *ProjectView) { p.keys("/"); p.typeText("dark") }, Insert},
		{"an overlay", func(p *program, v *ProjectView) {
			p.look(func(m *Model) { m.OpenOverlay(blankOverlay{}) })
		}, Normal},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, v, f, _ := startPeek(t, peekSetup{})
			f.hold = make(chan struct{})
			f.setErr(noConversation("failed"))
			selectRow(p, v, "session:failed")
			p.keys("u", "enter")
			waitCalls(p, f, 1)
			tc.do(p, v)
			var typed string
			p.look(func(m *Model) {
				if m.input != nil {
					typed = m.input.Label + m.input.ti.Value()
				}
			})
			close(f.hold)
			p.waitFor(5*time.Second, "the refusal", func(m *Model) bool {
				msg, _ := m.Message()
				return strings.HasPrefix(msg, "Nothing resumed: Focus can't continue #17's conversation")
			})
			p.look(func(m *Model) {
				now := ""
				if m.input != nil {
					now = m.input.Label + m.input.ti.Value()
				}
				if m.Mode() != tc.mode || now != typed {
					t.Errorf("mode %v typing %q, want %v typing %q", m.Mode(), now, tc.mode, typed)
				}
			})
			if got := f.recorded(); len(got) != 1 {
				t.Errorf("calls %+v", got)
			}
		})
	}
}

// TestResumeFails: a resume that fails says why, and the row shows the
// session as the store has it, such as Failed when its agent didn't start.
func TestResumeFails(t *testing.T) {
	p, v, f, _ := startPeek(t, peekSetup{size: []int{200, 30}})
	f.setErr(errors.New("start Claude Code: no such file"))
	f.hold = make(chan struct{})
	selectRow(p, v, "session:stopped")
	p.keys("u", "enter")
	waitCalls(p, f, 1)
	if _, err := f.st.UpdateSession(ctx, "stopped", func(s *store.Session) error {
		s.State = core.StateName(rules.Failed)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	close(f.hold)
	if !waitMessage(p, "Couldn't resume #20: start Claude Code: no such file") {
		t.Error("the error isn't shown as a failure")
	}
	waitState(p, v, "stopped", rules.Failed)

	// The session was resumed, but its agent took no prompt.
	f.setErr(fmt.Errorf("session failed: %w", core.ErrPromptNotSent))
	selectRow(p, v, "session:failed")
	p.keys("u")
	p.typeText("go on")
	p.keys("enter")
	if !waitMessage(p, "Resumed #17 without your text") {
		t.Error("the unsent text isn't shown as a failure")
	}
}

// TestResumePanelForgetsTheOldAgent: while a resume runs the panel shows none
// of the old agent's output, not even from a read still under way, and then
// the new pane's. A second u meanwhile starts nothing.
func TestResumePanelForgetsTheOldAgent(t *testing.T) {
	p, v, f, c := startPeek(t, peekSetup{every: 20 * time.Millisecond, size: []int{200, 40}})
	f.hold = make(chan struct{})
	selectRow(p, v, "session:stopped")
	p.keys("enter")
	waitScreen(p, "of focus-stopped")
	var gen int
	p.look(func(m *Model) { gen = v.peek.gen })

	p.keys("u")
	p.typeText("go on")
	p.keys("enter")
	waitCalls(p, f, 1)
	waitScreen(p, ResumingText)
	p.tm.Send(peekRead{gen: gen, id: "stopped", text: "late output of the old agent"})
	reads := c.count("focus-stopped")
	time.Sleep(100 * time.Millisecond)
	if text := peekText(p); strings.Contains(text, "old agent") || strings.Contains(text, "focus-stopped") {
		t.Errorf("the panel shows the old agent's output:\n%s", text)
	}
	if n := c.count("focus-stopped"); n != reads {
		t.Errorf("the old pane was read %d more times", n-reads)
	}
	p.keys("u")
	waitMessage(p, "#20 is already being resumed")

	close(f.hold)
	waitScreen(p, "of focus-new-stopped")
	waitState(p, v, "stopped", rules.Working)
	if text := peekText(p); strings.Contains(text, "of focus-stopped") || strings.Contains(text, byDefault(Project, ResumeText)) {
		t.Errorf("the panel still shows the old agent's:\n%s", text)
	}
	if got := f.recorded(); len(got) != 1 {
		t.Errorf("calls %+v, want one", got)
	}
}

// TestResumeGolden snapshots the hints and the open panel of a Failed and of
// a Stopped session. Run with -update to rewrite the snapshots.
func TestResumeGolden(t *testing.T) {
	for _, row := range resumableRows {
		for _, width := range []int{80, 200} {
			t.Run(fmt.Sprintf("%s-%dx30", row.id, width), func(t *testing.T) {
				p, v, _, _ := startPeek(t, peekSetup{size: []int{width, 30}})
				selectRow(p, v, "session:"+row.id)
				p.keys("enter")
				if row.id == "stopped" {
					p.waitFor(5*time.Second, "the pane's first read", func(m *Model) bool {
						_, ok := v.peek.output["stopped"]
						return ok
					})
				}
				out := p.screen()
				checkSize(t, out, width, 30)
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestResumeTextShowsUnderLongOutput: the panel cuts long output at its
// start, so how to resume still shows.
func TestResumeTextShowsUnderLongOutput(t *testing.T) {
	s := peekStates()
	for i := range s {
		if s[i].id == "failed" {
			s[i].output = strings.Repeat("a line\n", 60) + "the last line\n"
		}
	}
	p, v, _, _ := startPeek(t, peekSetup{sessions: s})
	selectRow(p, v, "session:failed")
	p.keys("enter")
	if text := peekText(p); !strings.Contains(text, "the last line") || !strings.Contains(text, byDefault(Project, ResumeText)) {
		t.Errorf("want the end of the output and how to resume:\n%s", text)
	}
}

// TestStartInANewWorktree: a session whose dispatch got no worktree has none
// to start again in, so the question says one is made.
func TestStartInANewWorktree(t *testing.T) {
	p, v, f, _ := startPeek(t, peekSetup{})
	if _, err := f.st.UpdateSession(ctx, "failed", func(s *store.Session) error {
		s.WorktreePath, s.Branch = "", ""
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	selectRow(p, v, "session:failed")
	p.waitFor(5*time.Second, "the session without a branch", func(*Model) bool {
		r, ok := v.selectedSession()
		return ok && core.NeverHadWorktree(r.sd.session)
	})
	f.setErr(noConversation("failed"))
	p.keys("u", "enter")
	p.waitFor(5*time.Second, "the question", func(m *Model) bool {
		return m.input != nil && m.input.Label == fmt.Sprintf(StartInNewWorktreeQuestion, "#17")
	})
	f.setErr(nil)
	p.typeText("y")
	p.keys("enter")
	waitMessage(p, "Started #17 again with its first prompt")
}

// TestResumeShowsWarnings: a resume that made a worktree from a stale base
// worked, and says so with the warning, as a dispatch does.
func TestResumeShowsWarnings(t *testing.T) {
	p, v, f, _ := startPeek(t, peekSetup{size: []int{200, 30}})
	selectRow(p, v, "session:failed")
	f.setErr(noConversation("failed"))
	p.keys("u", "enter")
	waitQuestion(p, "#17")
	f.setErr(&core.ResumeWarning{SessionID: "failed", Warnings: []string{"could not fetch main", "chose the name offline"}})
	p.typeText("y")
	p.keys("enter")
	if waitMessage(p, "Started #17 in a new worktree with its first prompt. could not fetch main; chose the name offline") {
		t.Error("a resume that worked shows as a failure")
	}
}

// TestStartOverQuestionAt80Columns: the question is wider than the line, and
// still shows its [y/N] and the answer typed.
func TestStartOverQuestionAt80Columns(t *testing.T) {
	p, v, f, _ := startPeek(t, peekSetup{size: []int{80, 30}})
	f.setErr(noConversation("failed"))
	selectRow(p, v, "session:failed")
	p.keys("u", "enter")
	waitQuestion(p, "#17")
	p.typeText("y")
	lines := strings.Split(p.screen(), "\n")
	line := strings.TrimRight(lines[len(lines)-2], " ")
	if !strings.HasPrefix(line, "Focus can't continue #17") || !strings.HasSuffix(line, "first prompt? [y/N] y") {
		t.Errorf("the line shows %q", line)
	}
}

func TestFitLabel(t *testing.T) {
	const label = "Focus can't continue it. Start again? [y/N] "
	for _, width := range []int{len(label) + 5, len(label), 30, 11, 10} {
		got := fitLabel(label, width)
		if w := ansi.StringWidth(got); w > width {
			t.Errorf("at %d columns the label is %d wide: %q", width, w, got)
		}
		if width >= len(label) != (got == label) {
			t.Errorf("at %d columns the label is %q", width, got)
		}
		if !strings.HasSuffix(got, "/N] ") {
			t.Errorf("at %d columns the label lost its end: %q", width, got)
		}
	}
	if got := fitLabel(label, 0); got != label {
		t.Errorf("before the size is known the label is %q", got)
	}
}
