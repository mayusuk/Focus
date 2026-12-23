package tui

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/store"
)

// requestOpen asks the TUI to open session, as focus open does.
func requestOpen(t *testing.T, st *store.Store, session string) {
	t.Helper()
	if err := st.RequestOpen(ctx, session, time.Now()); err != nil {
		t.Fatal(err)
	}
}

// stuckOverlay is an overlay that ignores every key, and doesn't close when
// it is cancelled.
type stuckOverlay struct{}

func (stuckOverlay) Scope() ViewID          { return Picker }
func (stuckOverlay) Cancel(*Model)          {}
func (stuckOverlay) Render(int, int) string { return "help" }
func (stuckOverlay) Hints() []KeyHint       { return nil }

// TestOpenRequest: a click lands on its session with the peek panel open,
// from any view and mode (US9.2, plan decision 10). a-done shows it works
// on a session b would never reach.
func TestOpenRequest(t *testing.T) {
	inProject := func(name string) func(*program, *ProjectView) {
		return func(p *program, v *ProjectView) {
			p.look(func(m *Model) {
				v.ShowProject(name)
				m.Open(Project)
				m.read = false // load at the next tick: Open's command isn't run here
			})
			p.waitFor(5*time.Second, "the Project view to load", func(*Model) bool { return v.loaded })
		}
	}
	for name, c := range map[string]struct {
		before      func(p *program, v *ProjectView)
		project, id string
	}{
		"from Projects":      {nil, "web", "w-review"},
		"a finished session": {nil, "api", "a-done"},
		"same project":       {inProject("api"), "api", "a-limit"},
		"another project":    {inProject("api"), "web", "w-fail"},
		"peek already open": {func(p *program, v *ProjectView) {
			p.keys("b")
			waitJump(p, v, "web", "w-perm")
		}, "web", "w-review"},
		"from the diff": {func(p *program, v *ProjectView) {
			inProject("api")(p, v)
			p.look(func(m *Model) { m.Open(Diff) })
		}, "web", "w-fail"},
		"a zoomed pane": {func(p *program, v *ProjectView) {
			inProject("api")(p, v)
			p.look(func(m *Model) { m.focus[Project], m.zoom[Project] = 1, true })
		}, "api", "a-ask"},
		"typing a command": {func(p *program, _ *ProjectView) {
			p.keys(":")
			p.typeText("qu")
		}, "web", "w-fail"},
		"typing a filter": {func(p *program, v *ProjectView) {
			inProject("api")(p, v)
			p.keys("f")
			p.typeText("no:assignee")
		}, "api", "a-ask"},
		"a key half pressed": {func(p *program, _ *ProjectView) { p.keys("g") }, "web", "w-fail"},
		"an overlay": {func(p *program, _ *ProjectView) {
			p.look(func(m *Model) { m.OpenOverlay(stuckOverlay{}) })
		}, "web", "w-fail"},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, jumpSessions...)
			p, v := startRouter(t, st)
			if c.before != nil {
				c.before(p, v)
			}
			requestOpen(t, st, c.id)
			waitJump(p, v, c.project, c.id)
			p.look(func(m *Model) {
				if m.Mode() != Normal || m.input != nil || m.Overlay() != nil || len(m.pending) != 0 {
					t.Errorf("mode %v, input %v, overlay %v, pending %q; want Normal with nothing open",
						m.Mode(), m.input, m.Overlay(), m.pending)
				}
				if !slices.Equal(m.stack, []ViewID{Projects, Project}) {
					t.Errorf("the router's history is %v, want Projects then Project", m.stack)
				}
				if m.Zoomed() || m.focus[Project] != 0 {
					t.Error("the list isn't focused beside the panel")
				}
				if !v.filter.empty() || v.choosing {
					t.Errorf("the filter being typed stayed: %q", v.filter)
				}
			})
		})
	}
}

// TestOpenRequestWithThePickerOpen: a click closes the dispatch picker, also
// while its note is typed, and dispatches nothing.
func TestOpenRequestWithThePickerOpen(t *testing.T) {
	for _, typing := range []bool{false, true} {
		p, v, f := startDispatch(t, dispatchSetup{sessions: peekStates()})
		var st *store.Store
		p.look(func(m *Model) {
			st = m.Store()
			for i, r := range v.list.Rows() {
				if _, ok := r.(ticketRow); ok {
					v.list.Select(i)
				}
			}
		})
		p.keys("d")
		waitChecked(p, v, "claude")
		if typing {
			p.keys("i")
			p.typeText("half a note")
		}
		requestOpen(t, st, "working")
		p.waitFor(5*time.Second, "the click to land on working", func(m *Model) bool {
			s, ok := v.SelectedSession()
			return ok && s.ID == "working" && v.PeekOpen()
		})
		p.look(func(m *Model) {
			if m.Overlay() != nil || v.picker != nil || m.Mode() != Normal {
				t.Errorf("typing %v: overlay %v, picker %v, mode %v; want the picker closed", typing, m.Overlay(), v.picker, m.Mode())
			}
		})
		if got := f.requests(); len(got) != 0 {
			t.Errorf("typing %v: dispatched %v", typing, got)
		}
	}
}

// TestOpenRequestForAMissingSession: the status line says so, and what the
// developer was doing stays. For an archived session it says where that is.
func TestOpenRequestForAMissingSession(t *testing.T) {
	for id, says := range map[string]string{
		"no-such": "Session no-such no longer exists",
		"a-old":   "#107 is archived: it is on the Archived page of api", // named by its ticket, as in other messages
	} {
		st := newStore(t)
		seedProjects(t, st, jumpSessions...)
		p, _ := startRouter(t, st)
		p.keys(":")
		p.typeText("qu")
		requestOpen(t, st, id)
		if !waitMessage(p, says) {
			t.Errorf("%s: the message isn't an error", id)
		}
		p.look(func(m *Model) {
			if m.Current().ID() != Projects || m.Mode() != Insert || m.input.ti.Value() != "qu" {
				t.Errorf("%s: the click disturbed the developer: view %s, mode %v", id, m.Current().ID(), m.Mode())
			}
		})
	}
}

// TestOldOpenRequestIsIgnored: a request older than a minute does nothing.
// The notice after it shows the TUI has read both.
func TestOldOpenRequestIsIgnored(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions...)
	p, _ := startRouter(t, st)
	if err := st.RequestOpen(ctx, "w-fail", time.Now().Add(-store.UIRequestTTL-time.Second)); err != nil {
		t.Fatal(err)
	}
	if err := st.RequestNotice(ctx, "Allow Automation", time.Now()); err != nil {
		t.Fatal(err)
	}
	if !waitMessage(p, "Allow Automation") {
		t.Error("the notice isn't shown as an error")
	}
	p.look(func(m *Model) {
		if m.Current().ID() != Projects {
			t.Errorf("the old request moved to the %s view", m.Current().ID())
		}
		if left := time.Until(m.msg.until); left < NoticeFor/2 {
			t.Errorf("the notice shows for %v more, want about %v", left, NoticeFor)
		}
	})
}

// TestOpenRequestWhileTheEditorRuns: a click made while the editor has the
// terminal opens its session when the editor exits, however long the edit
// took (US9.4, FR-039).
func TestOpenRequestWhileTheEditorRuns(t *testing.T) {
	for name, pid := range map[string]int{"with a ui row": testPID, "without one": 0} {
		t.Run(name, func(t *testing.T) {
			editDir := t.TempDir()
			load := configOf("api", 1, "web", 1)
			script := blockingEditor(t, editDir)
			st := uiStore(t)
			seedProjects(t, st, jumpSessions...)
			// ahead moves the TUI's clock on, as a long edit would.
			var ahead atomic.Int64
			now := func() time.Time { return time.Now().Add(time.Duration(ahead.Load())) }
			v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: func(dir string) (*config.Config, error) {
				cfg, err := load(dir)
				cfg.Defaults.Editor = script
				return cfg, err
			}, Now: func() time.Time { return tNow }})
			pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, PeekEvery: time.Hour})
			p := start(t, Options{Store: st, Views: Views(v, pv, nil), PID: pid, Now: now, FocusReportWait: time.Hour}, 160, 30)
			p.waitSettled(v)

			p.keys("e")
			waitFile(t, filepath.Join(editDir, "started"))
			if err := st.RequestOpen(ctx, "w-fail", now()); err != nil {
				t.Fatal(err)
			}
			ahead.Store(int64(10 * store.UIRequestTTL))
			if err := os.WriteFile(filepath.Join(editDir, "release"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitJump(p, pv, "web", "w-fail")
		})
	}
}

// TestOpenRequestWaitingAtStart: focus --open leaves its request before the
// TUI runs, which starts at the session.
func TestOpenRequestWaitingAtStart(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions...)
	requestOpen(t, st, "a-limit")
	p, v := startRouter(t, st)
	waitJump(p, v, "api", "a-limit")
	if s := p.screen(); !strings.Contains(s, "Blocked: limit") {
		t.Errorf("the peek panel doesn't show the session:\n%s", s)
	}
}

// processes holds when each running process started; err fails every look-up.
type processes struct {
	running map[int]time.Time
	err     error
}

func (p processes) Process(pid int) (process.Process, error) {
	if p.err != nil {
		return process.Process{}, p.err
	}
	started, ok := p.running[pid]
	if !ok {
		return process.Process{}, process.ErrGone
	}
	return process.Process{PID: pid, Started: started}, nil
}

// TestOpenRequestForAnOutsideSession: until a view lists them, the status line
// says where it runs, or that it ended, and what the developer was doing stays.
// One that was killed ran no hook, so its row is still there.
func TestOpenRequestForAnOutsideSession(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	const (
		waits = "Claude Code waits for you in iTerm2 (ttys004), in ~/shop"
		runs  = "Claude Code runs in iTerm2 (ttys004), in ~/shop"
		ended = "That Claude Code session outside Focus has ended"
	)
	alive := processes{running: map[int]time.Time{7: tNow}}
	for name, c := range map[string]struct {
		state, says string
		failure     bool
		procs       core.ProcessReader
	}{
		"blocked":                   {"blocked", waits, false, alive},
		"working":                   {"working", runs, false, alive},
		"ended":                     {"", ended, true, alive},
		"killed":                    {"blocked", ended, true, processes{}},
		"killed, its pid reused":    {"blocked", ended, true, processes{running: map[int]time.Time{7: tNow.Add(time.Second)}}},
		"processes can't be read":   {"blocked", waits, false, processes{err: errors.New("operation not permitted")}},
		"nothing to read them with": {"blocked", waits, false, nil},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, jumpSessions...)
			o := store.OutsideSession{Agent: "claude", AgentSessionID: "a b"}
			if c.state != "" {
				if _, _, err := st.UpsertOutside(ctx, o.Agent, o.AgentSessionID, store.OutsideProcess{PID: 7, Started: tNow},
					func(o *store.OutsideSession, _ store.OutsideBefore) error {
						o.State, o.Terminal, o.TTY, o.Folder = c.state, "iTerm.app", "/dev/ttys004", "/Users/dev/shop"
						return nil
					}); err != nil {
					t.Fatal(err)
				}
			}
			p, _ := startRouterWith(t, Options{Store: st, Processes: c.procs})
			requestOpen(t, st, o.ID())
			if failure := waitMessage(p, c.says); failure != c.failure {
				t.Errorf("shown as an error: %v, want %v", failure, c.failure)
			}
			p.look(func(m *Model) {
				if m.Current().ID() != Projects {
					t.Errorf("moved to the %s view", m.Current().ID())
				}
			})
		})
	}
}
