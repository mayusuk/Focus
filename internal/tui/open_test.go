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
			p.keys("3", "f")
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
			for i, r := range v.lists[backlogPage].Rows() {
				if _, ok := r.(ticketRow); ok {
					v.panes[0].ShowPage(backlogPage)
					v.lists[backlogPage].Select(i)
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
		"a-old":   "#107 is archived: it is on the Archived tab of api", // named by its ticket, as in other messages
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

// TestOpenRequestForAnOutsideSession: a click lands on its session with the
// panel open, in its project or under Other sessions, from any view and mode
// (FR-039, US9.2). For one that ended, the status line says so, and what the
// developer was doing stays. One that was killed ran no hook, so its row is
// still there.
func TestOpenRequestForAnOutsideSession(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	const ended = "That Claude Code session outside Focus has ended"
	alive := processes{running: map[int]time.Time{7: tNow}}
	typing := func(p *program, _ *ProjectView) {
		p.keys(":")
		p.typeText("qu")
	}
	overlay := func(p *program, _ *ProjectView) {
		p.look(func(m *Model) { m.OpenOverlay(stuckOverlay{}) })
	}
	inWeb := func(p *program, v *ProjectView) {
		p.look(func(m *Model) {
			v.ShowProject("web")
			m.Open(Project)
			m.read = false // load at the next tick: Open's command isn't run here
		})
		p.waitFor(5*time.Second, "web to load", func(*Model) bool { return v.loaded })
		p.keys("g")
	}
	for name, c := range map[string]struct {
		state, project string
		// lands is the view the click opens; empty when it only says that the
		// session ended.
		lands  ViewID
		procs  core.ProcessReader
		before func(*program, *ProjectView)
	}{
		"blocked, in a project":         {"blocked", "api", Project, alive, nil},
		"working, in a project":         {"working", "api", Project, alive, nil},
		"blocked, in no project":        {"blocked", "", Projects, alive, nil},
		"working, in no project":        {"working", "", Projects, alive, nil},
		"in a project, typing":          {"blocked", "api", Project, alive, typing},
		"in no project, typing":         {"blocked", "", Projects, alive, typing},
		"in a project, an overlay":      {"blocked", "api", Project, alive, overlay},
		"in no project, an overlay":     {"blocked", "", Projects, alive, overlay},
		"in a project, from another":    {"blocked", "api", Project, alive, inWeb},
		"in no project, from a project": {"blocked", "", Projects, alive, inWeb},
		"processes can't be read":       {"blocked", "api", Project, processes{err: errors.New("operation not permitted")}, nil},
		"nothing to read them with":     {"blocked", "", Projects, nil, nil},
		"ended, typing":                 {"", "", "", alive, typing},
		"ended, from a project":         {"", "", "", alive, inWeb},
		"killed, typing":                {"blocked", "api", "", processes{}, typing},
		"killed, an overlay":            {"blocked", "", "", processes{}, overlay},
		"killed, its pid reused, in a project": {"blocked", "api", "",
			processes{running: map[int]time.Time{7: tNow.Add(time.Second)}}, inWeb},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, jumpSessions...)
			o := store.OutsideSession{Agent: "claude", AgentSessionID: "a b"}
			if c.state != "" {
				if _, _, err := st.UpsertOutside(ctx, o.Agent, o.AgentSessionID, store.OutsideProcess{PID: 7, Started: tNow},
					func(o *store.OutsideSession, _ store.OutsideBefore) error {
						o.Project, o.State, o.Terminal, o.TTY, o.Folder = c.project, c.state, "iTerm.app", "/dev/ttys004", "/Users/dev/shop"
						return nil
					}); err != nil {
					t.Fatal(err)
				}
			}
			p, v := startRouterWith(t, Options{Store: st, Processes: c.procs})
			if c.before != nil {
				c.before(p, v)
			}
			type place struct {
				view    ViewID
				project string
				typed   string
				overlay bool
				pending int
			}
			at := func(m *Model) place {
				out := place{view: m.Current().ID(), project: v.Project(), overlay: m.Overlay() != nil, pending: len(m.pending)}
				if m.input != nil {
					out.typed = m.input.ti.Value()
				}
				return out
			}
			var was place
			p.look(func(m *Model) { was = at(m) })
			requestOpen(t, st, o.ID())
			if c.lands == "" {
				if !waitMessage(p, ended) {
					t.Error("the message isn't an error")
				}
				p.look(func(m *Model) {
					if got := at(m); got != was {
						t.Errorf("the click disturbed the developer: %+v, was %+v", got, was)
					}
				})
				return
			}
			// The row has the very ID that the notification names.
			p.waitFor(5*time.Second, "the click to land on the session", func(m *Model) bool {
				l := m.FocusedList()
				if m.Current().ID() != c.lands || l == nil {
					return false
				}
				r, ok := l.Selected()
				return ok && r.Key() == sessionKey(o.ID())
			})
			if s := p.screen(); !showsUnwrapped(s, "It runs in iTerm2 (ttys004), in ~/shop") {
				t.Errorf("the panel isn't open on it:\n%s", s)
			}
			p.look(func(m *Model) {
				if m.Mode() != Normal || m.input != nil || m.Overlay() != nil || len(m.pending) != 0 {
					t.Errorf("mode %v, overlay %v, pending %q; want Normal with nothing open", m.Mode(), m.Overlay(), m.pending)
				}
				if c.project != "" && v.Project() != c.project {
					t.Errorf("it opened project %s, want %s", v.Project(), c.project)
				}
			})
		})
	}
}

// TestOpenRequestBeforeTheConfigIsRead: focus --open leaves its request before
// the TUI runs, which may take it before it has read the config. Only the
// config tells the project of an outside session that has none assigned, so the
// click waits for it.
func TestOpenRequestBeforeTheConfigIsRead(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	early := askOutside // it works in api's repo, and the poller hasn't assigned it
	early.project = ""
	// started is a router that took the clicks on s and then on more, and hasn't
	// read the config.
	started := func(t *testing.T, s outsider, more ...string) (*router, *store.Store) {
		t.Helper()
		st := newStore(t)
		seedSessions(t, st, everyState[0])
		seedOutside(t, st, s, noGitOutside)
		r := newRouter(t, st, nil)
		r.project.cfg, r.project.lastCfg = nil, nil
		r.m.GoTo(Projects)
		for _, id := range append([]string{s.stored().ID()}, more...) {
			if err := st.RequestOpen(ctx, id, tNow); err != nil {
				t.Fatal(err)
			}
		}
		r.load()
		return r, st
	}
	lands := func(t *testing.T, r *router, view ViewID, key string) {
		t.Helper()
		r.load()
		if r.m.Current().ID() != view || r.selectedKey() != key || !strings.Contains(stripped(r.m), "It runs in iTerm2") {
			t.Errorf("landed on %q in %s, want %s in %s with its panel:\n%s", r.selectedKey(), r.m.Current().ID(), key, view, stripped(r.m))
		}
	}

	t.Run("already assigned", func(t *testing.T) {
		r, _ := started(t, askOutside)
		lands(t, r, Project, askKey)
	})
	t.Run("not assigned yet", func(t *testing.T) {
		r, st := started(t, early)
		if r.m.Current().ID() != Projects {
			t.Fatalf("without the config it went to %s", r.m.Current().ID())
		}
		r.press(":", "q") // typed while Focus still reads the config
		r.m.Update(configRead{cfg: apiConfig()})
		if r.m.Current().ID() != Project || r.project.Project() != "api" || r.m.Mode() != Normal {
			t.Fatalf("it went to %s, mode %v", r.m.Current().ID(), r.m.Mode())
		}
		putOutside(t, st, askOutside) // the poller assigns it
		lands(t, r, Project, askKey)

		r.m.GoTo(Projects)
		r.m.Update(configRead{cfg: apiConfig()})
		if r.m.Current().ID() != Projects {
			t.Error("the next read of the config opened it again")
		}
	})
	t.Run("in no project", func(t *testing.T) {
		r, _ := started(t, otherOutside)
		r.m.Update(configRead{cfg: apiConfig()})
		lands(t, r, Projects, otherKey)
	})
	t.Run("the config has a problem", func(t *testing.T) {
		r, _ := started(t, otherOutside)
		r.m.Update(configRead{err: errors.New("config.toml: no closing quote")})
		lands(t, r, Projects, otherKey)
	})
	t.Run("a later click wins", func(t *testing.T) {
		r, _ := started(t, early, everyState[0].id)
		r.m.Update(configRead{cfg: apiConfig()})
		r.load()
		if want := sessionKey(everyState[0].id); r.selectedKey() != want {
			t.Errorf("landed on %s, want %s", r.selectedKey(), want)
		}
	})
}
