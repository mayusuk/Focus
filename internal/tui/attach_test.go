package tui

import (
	"context"
	"errors"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// inProject is a session of a project for the jump's tests: its state,
// and how long it has waited in it.
type inProject struct {
	id, project string
	status      rules.Status
	since       time.Duration // before tNow
	archived    bool
}

// seedProjects stores the sessions, each in its own project.
func seedProjects(t *testing.T, st *store.Store, sessions ...inProject) {
	t.Helper()
	for i, s := range sessions {
		ss := store.Session{ID: s.id, Project: s.project, Repo: "acme/" + s.project, TicketNumber: 100 + i,
			Origin: store.OriginFocus, State: core.StateName(s.status.State), Reason: core.ReasonName(s.status.Reason),
			StateSince: tNow.Add(-s.since), Created: tNow.Add(-s.since - time.Hour), TmuxTarget: "focus-" + s.id,
			Archived: s.archived}
		if _, err := st.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
}

// startRouter runs the three views on st, with projects api and web, from
// the Projects view.
func startRouter(t *testing.T, st *store.Store) (*program, *ProjectView) {
	t.Helper()
	return startRouterWith(t, Options{Store: st})
}

// startRouterWith is startRouter with opts, whose Views it sets.
func startRouterWith(t *testing.T, opts Options) (*program, *ProjectView) {
	t.Helper()
	projects := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1, "web", 1),
		Getenv: func(string) string { return "" }, Now: func() time.Time { return tNow }})
	pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, PeekEvery: time.Hour})
	opts.Views = Views(projects, pv, nil)
	p := start(t, opts, 160, 30)
	p.waitSettled(projects)
	return p, pv
}

// waitJump waits for b to land on session id in project, in the Project
// view under the Projects view, with the peek panel open.
func waitJump(p *program, v *ProjectView, project, id string) {
	p.t.Helper()
	p.waitFor(5*time.Second, "b to land on "+id+" in "+project, func(m *Model) bool {
		s, ok := v.SelectedSession()
		return m.Current().ID() == Project && v.Project() == project && v.loaded && ok && s.ID == id && v.PeekOpen()
	})
	if line := p.statusLine(); !strings.Contains(line, "Projects › "+project+" ") {
		p.t.Errorf("status line %q, want the path Projects › %s", line, project)
	}
}

// jumpSessions: web's are the longest waiting, then api's. Working, Ready
// for review, Done and archived sessions are not jumped to.
var jumpSessions = []inProject{
	{id: "a-work", project: "api", status: rules.Status{State: rules.Working}, since: 3 * time.Hour},
	{id: "a-ask", project: "api", status: rules.Status{State: rules.Blocked, Reason: rules.Question}, since: 10 * time.Minute},
	{id: "w-fail", project: "web", status: rules.Status{State: rules.Failed}, since: 20 * time.Minute},
	{id: "a-limit", project: "api", status: rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}, since: 5 * time.Minute},
	{id: "w-perm", project: "web", status: rules.Status{State: rules.Blocked, Reason: rules.Permission}, since: 30 * time.Minute},
	{id: "w-review", project: "web", status: rules.Status{State: rules.ReadyForReview}, since: 4 * time.Hour},
	{id: "a-done", project: "api", status: rules.Status{State: rules.Done}, since: 5 * time.Hour},
	{id: "a-old", project: "api", status: rules.Status{State: rules.Blocked, Reason: rules.Question}, since: 9 * time.Hour, archived: true},
}

// TestJumpFromProjects: b from the Projects view lands on the
// longest-waiting Blocked session, in another project than the first, with
// the peek panel open (FR-038, SC-003); b again moves to the next, across
// projects, and wraps around.
func TestJumpFromProjects(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions...)
	p, v := startRouter(t, st)
	p.look(func(m *Model) {
		if r, ok := m.FocusedList().Selected(); !ok || r.Key() != "api" {
			t.Fatalf("the Projects view starts on %v, want api", r)
		}
	})

	p.keys("b")
	waitJump(p, v, "web", "w-perm")
	if s := p.screen(); !strings.Contains(s, "Blocked: permission") {
		t.Errorf("the peek panel doesn't show the session:\n%s", s)
	}
	for _, want := range []struct{ project, id string }{
		{"web", "w-fail"}, {"api", "a-ask"}, {"api", "a-limit"}, {"web", "w-perm"},
	} {
		p.keys("b")
		waitJump(p, v, want.project, want.id)
	}
	p.look(func(m *Model) {
		if len(m.stack) != 2 {
			t.Errorf("the router's history is %v, want Projects then Project", m.stack)
		}
	})
}

// TestJumpTwiceBeforeTheViewLoads: a second b before the first one's view
// has loaded still moves on from the first.
func TestJumpTwiceBeforeTheViewLoads(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions...)
	p, v := startRouter(t, st)
	p.keys("b", "b")
	waitJump(p, v, "web", "w-fail")
}

// TestJumpWithNothingBlocked: with no Blocked or Failed session, b says so
// and stays where it is.
func TestJumpWithNothingBlocked(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions[0], jumpSessions[5], jumpSessions[6], jumpSessions[7])
	p, _ := startRouter(t, st)
	p.keys("b")
	if failure := waitMessage(p, NothingBlockedText); failure {
		t.Error("Nothing is blocked shows as an error")
	}
	p.look(func(m *Model) {
		if m.Current().ID() != Projects {
			t.Errorf("b moved to the %s view", m.Current().ID())
		}
	})
}

// TestJumpLeavesTheDiff: b from the Diff view leaves the diff for the
// Project view, which the path shows as Projects › web.
func TestJumpLeavesTheDiff(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, jumpSessions...)
	p, v := startRouter(t, st)
	p.look(func(m *Model) {
		v.ShowProject("api")
		m.Open(Project)
		m.Open(Diff)
	})
	p.keys("b")
	waitJump(p, v, "web", "w-perm")
	p.look(func(m *Model) {
		if !slices.Equal(m.stack, []ViewID{Projects, Project}) {
			t.Errorf("the router's history is %v, want Projects then Project", m.stack)
		}
	})
}

// fakeAttach stands in for core.Dispatcher's CheckAttach and Attach. It
// records each call; during, when set, runs inside Attach.
type fakeAttach struct {
	mu        sync.Mutex
	calls     []string
	checkErr  error
	attachErr error
	during    func()
	// gate, when set, holds each check until it is closed.
	gate chan struct{}
}

func (f *fakeAttach) record(call string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, call)
}

func (f *fakeAttach) CheckAttach(ctx context.Context, id string) (store.Session, error) {
	f.record("check " + id)
	if f.gate != nil {
		<-f.gate
	}
	return store.Session{}, f.checkErr
}

func (f *fakeAttach) Attach(ctx context.Context, id string) error {
	f.record("attach " + id)
	if f.during != nil {
		f.during()
	}
	return f.attachErr
}

func (f *fakeAttach) recorded() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.calls...)
}

// startAttach runs the Project view on api with peekStates, where ask has
// a pane too, and a fake attach.
func startAttach(t *testing.T, a Attacher) (*program, *ProjectView, *store.Store) {
	t.Helper()
	st := newStore(t)
	sessions := peekStates()
	for i := range sessions {
		if sessions[i].id == "ask" {
			sessions[i].target = "focus-ask"
		}
	}
	seedSessions(t, st, sessions...)
	seedBacklog(t, st, tNow.Add(-time.Minute), sessions...)
	opts := ProjectOptions{Capture: (&fakeCapture{}).capture, PeekEvery: time.Hour}
	if a != nil {
		opts.Attach = a
	}
	p, v := startProject(t, st, opts, 160, 30)
	return p, v, st
}

// TestAttach: a checks the session, then attaches; Focus comes back on the
// same view with the cursor on the same session, its state reloaded.
func TestAttach(t *testing.T) {
	f := &fakeAttach{}
	p, v, st := startAttach(t, f)
	// The developer answers the agent's question while attached.
	f.during = func() {
		if _, err := st.UpdateSession(ctx, "ask", func(s *store.Session) error {
			s.State, s.Reason = core.StateName(rules.Working), ""
			return nil
		}); err != nil {
			t.Error(err)
		}
	}
	selectRow(p, v, "session:ask")
	p.keys("a")
	if failure := waitMessage(p, "Back from #14. It keeps running."); failure {
		t.Error("the message after a detach is an error")
	}
	if got := f.recorded(); !slices.Equal(got, []string{"check ask", "attach ask"}) {
		t.Errorf("calls %v, want the check then the attach", got)
	}
	p.waitFor(5*time.Second, "the session's new state", func(m *Model) bool {
		r, ok := v.selectedSession()
		st, _ := r.status()
		return ok && r.sd.session.ID == "ask" && st.State == rules.Working
	})
	p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("back on the %s view, want the Project view", m.Current().ID())
		}
	})
}

// TestAttachRefusals: a session with no pane, or one Stopped or Done, is
// refused with the reason before anything is called; so is one the check
// refuses, which is never attached to.
func TestAttachRefusals(t *testing.T) {
	f := &fakeAttach{}
	p, v, _ := startAttach(t, f)
	for _, c := range []struct{ row, want string }{
		{"perm", "#12 has no tmux pane, so there is nothing to attach to"},
		{"stopped", "#20 is Stopped: its agent has ended, so there is nothing to attach to; u resumes it"},
		{"failed", "#17 is Failed: its agent has ended, so there is nothing to attach to; u resumes it"},
		{"done", "#21 is Done: its pane has closed, so there is nothing to attach to"},
	} {
		selectRow(p, v, "session:"+c.row)
		p.keys("a")
		waitMessage(p, c.want)
	}
	if got := f.recorded(); len(got) != 0 {
		t.Errorf("calls %v after refusals", got)
	}

	f.checkErr = errors.New("session working: its agent exit status 1: " + core.ErrPaneGone.Error())
	selectRow(p, v, "session:working")
	p.keys("a")
	if !waitMessage(p, "Can't attach to #19: session working: its agent exit status 1: its pane has closed") {
		t.Error("a refused check isn't shown as an error")
	}
	if got := f.recorded(); !slices.Equal(got, []string{"check working"}) {
		t.Errorf("calls %v, want only the check", got)
	}
}

// TestAttachEndsWithAnError shows what ended the attach.
func TestAttachEndsWithAnError(t *testing.T) {
	f := &fakeAttach{attachErr: errors.New("tmux attach -t working: exit status 1")}
	p, v, _ := startAttach(t, f)
	selectRow(p, v, "session:working")
	p.keys("a")
	if !waitMessage(p, "The attach to #19 ended with an error: tmux attach -t working: exit status 1") {
		t.Error("the attach's error isn't shown as an error")
	}
}

// TestAttachWithoutAnAttacher says this Focus can't.
func TestAttachWithoutAnAttacher(t *testing.T) {
	p, v, _ := startAttach(t, nil)
	selectRow(p, v, "session:working")
	p.keys("a")
	waitMessage(p, "This Focus can't attach to sessions")
}

// TestAttachLateCheck: a check that comes back after the developer moved
// to another session, or started typing a command, attaches nothing; a
// second a while a check runs starts no second attach.
func TestAttachLateCheck(t *testing.T) {
	for _, tc := range []struct {
		name  string
		after func(p *program, v *ProjectView)
		calls []string
		says  string
	}{
		{"double tap", func(p *program, v *ProjectView) { p.keys("a") },
			[]string{"check ask", "attach ask"}, "Back from #14. It keeps running."},
		{"moved on", func(p *program, v *ProjectView) { selectRow(p, v, "session:review") },
			[]string{"check ask"}, "Didn't attach to #14: you moved on while Focus checked it. a tries again."},
		{"typing a command", func(p *program, v *ProjectView) {
			p.keys(":")
			p.waitFor(5*time.Second, "Insert mode", func(m *Model) bool { return m.Mode() == Insert })
		}, []string{"check ask"}, "Didn't attach to #14: you moved on while Focus checked it. a tries again."},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAttach{gate: make(chan struct{})}
			var once sync.Once
			release := func() { once.Do(func() { close(f.gate) }) }
			t.Cleanup(release)
			p, v, _ := startAttach(t, f)
			selectRow(p, v, "session:ask")
			p.keys("a")
			p.waitFor(5*time.Second, "the check to start", func(*Model) bool { return len(f.recorded()) == 1 })
			tc.after(p, v)
			release()
			waitMessage(p, tc.says)
			// Give a wrongly queued second attach time to run.
			time.Sleep(100 * time.Millisecond)
			if got := f.recorded(); !slices.Equal(got, tc.calls) {
				t.Errorf("calls %v, want %v", got, tc.calls)
			}
		})
	}
}
