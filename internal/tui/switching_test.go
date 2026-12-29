package tui

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Moving between projects (US6): the Projects view's rows, also of projects
// no longer in the config, the counts in every view, b across projects, and
// the way back.

// loader is a LoadConfig whose answer the test can change.
type loader struct {
	mu   sync.Mutex
	load func(string) (*config.Config, error)
}

func (l *loader) set(load func(string) (*config.Config, error)) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.load = load
}

func (l *loader) Load(dir string) (*config.Config, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.load(dir)
}

// brokenConfig is a config that doesn't load.
func brokenConfig(dir string) (*config.Config, error) {
	return nil, config.Problems{{File: config.Paths{Dir: dir}.Config(), Message: "not valid TOML"}}
}

// switcher is the three real views on a store, with a config the test can
// change.
type switcher struct {
	*program
	t        *testing.T
	st       *store.Store
	cfg      *loader
	projects *ProjectsView
	project  *ProjectView
	diff     *DiffView
	steer    *fakeSteer
}

func startSwitcher(t *testing.T, st *store.Store, load func(string) (*config.Config, error), size ...int) *switcher {
	t.Helper()
	now := func() time.Time { return tNow }
	s := &switcher{t: t, st: st, cfg: &loader{load: load}, steer: &fakeSteer{st: st}}
	s.projects = NewProjectsView(ProjectsOptions{Dir: goldenDir, LoadConfig: s.cfg.Load,
		Getenv: func(string) string { return "" }, Now: now})
	s.project = NewProjectView(ProjectOptions{Now: now, PeekEvery: time.Hour, Steer: s.steer,
		Capture: (&fakeCapture{}).capture, Refresh: func() { t.Error("asked the poller to refresh") }})
	s.diff = NewDiffView(DiffOptions{Workspaces: &fakeSource{raw: worktreeRaw}, CodeHost: &fakeCodeHost{raw: prRaw}, Now: now})
	if len(size) == 0 {
		size = []int{160, 40}
	}
	s.program = start(t, Options{Store: st, Views: Views(s.projects, s.project, s.diff)}, size...)
	s.waitSettled(s.projects)
	return s
}

// reread makes the Projects view read the config again, as it does when the
// editor exits, and waits until it has.
func (s *switcher) reread(load func(string) (*config.Config, error)) {
	s.t.Helper()
	s.cfg.set(load)
	var msg configRead
	s.look(func(*Model) { s.projects.cfgRead = false })
	msg.cfg, msg.err = s.cfg.Load(goldenDir)
	s.tm.Send(msg)
	s.waitFor(5*time.Second, "the config to be read again", func(*Model) bool { return s.projects.cfgRead })
}

// open opens project name from the Projects view with the keyboard.
func (s *switcher) open(name string) {
	s.t.Helper()
	s.waitFor(5*time.Second, "a row for "+name, func(m *Model) bool {
		for i, r := range s.projects.list.Rows() {
			if r.Key() == name && selectable(r) {
				s.projects.list.Select(i)
				return m.Current().ID() == Projects
			}
		}
		return false
	})
	s.keys("enter")
	s.waitFor(5*time.Second, name+" to load", func(m *Model) bool {
		return m.Current().ID() == Project && s.project.Project() == name && s.project.loaded
	})
}

// openDiff opens the diff of session id, in the project shown.
func (s *switcher) openDiff(id string) {
	s.t.Helper()
	selectRow(s.program, s.project, "session:"+id)
	s.keys("D")
	s.waitFor(5*time.Second, "the Diff view", func(m *Model) bool { return m.Current().ID() == Diff && s.diff.SessionID() == id })
}

// wantAt checks that the Projects view shows with project name selected.
func (s *switcher) wantAt(name string) {
	s.t.Helper()
	s.waitFor(5*time.Second, "the Projects view on "+name, func(m *Model) bool {
		r, ok := s.projects.list.Selected()
		return m.Current().ID() == Projects && ok && r.Key() == name
	})
}

// rows are the Projects view's rows' texts, headings too.
func (s *switcher) rows() []string {
	s.t.Helper()
	var out []string
	s.look(func(*Model) {
		for _, r := range s.projects.list.Rows() {
			out = append(out, r.Text())
		}
	})
	return out
}

func (s *switcher) waitRows(want ...string) {
	s.t.Helper()
	s.waitFor(5*time.Second, fmt.Sprintf("the rows %q", want), func(*Model) bool {
		var got []string
		for _, r := range s.projects.list.Rows() {
			got = append(got, r.Text())
		}
		return slices.Equal(got, want)
	})
}

// renamed are the sessions of a store whose project "old" is in the config
// as "api" now: old's still run, and gone has only an archived one.
var renamed = []inProject{
	{id: "a-work", project: "api", status: isWorking, since: time.Hour},
	{id: "o-ask", project: "old", status: isQuestion, since: 10 * time.Minute},
	{id: "o-fail", project: "old", status: isFailed, since: 5 * time.Minute},
	{id: "o-review", project: "old", status: isReview, since: time.Hour},
	{id: "g-ask", project: "gone", status: isQuestion, since: time.Hour, archived: true},
	{id: "d-done", project: "docs", status: isDone, since: time.Hour},
}

// TestProjectsOnOpen is US6.1: both projects show with their own counts as
// Focus opens, one with two repos and a failed session, the other with a
// backlog that is still loading, and then stale.
func TestProjectsOnOpen(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st,
		inProject{id: "a1", project: "api", status: isQuestion}, inProject{id: "a2", project: "api", status: isFailed},
		inProject{id: "a3", project: "api", status: isWorking}, inProject{id: "w1", project: "web", status: isReview})
	if err := st.ReplaceTickets(ctx, "api", []store.Ticket{{Repo: "acme/api", Number: 1}, {Repo: "acme/lib", Number: 1}}, tNow); err != nil {
		t.Fatal(err)
	}
	s := startSwitcher(t, st, configOf("api", 2, "web", 1))
	line := func(name string) string {
		for _, l := range strings.Split(s.screen(), "\n") {
			if strings.Contains(l, name+"  ") {
				return strings.Join(strings.Fields(strings.Trim(l, "│ ›")), " ")
			}
		}
		return ""
	}
	if got := line("api"); !strings.HasSuffix(got, "api 2 repos Working 1 · Blocked 2 (1 failed) · Review 0 · Backlog 2") {
		t.Errorf("api's row is %q", got)
	}
	if got := line("web"); !strings.HasSuffix(got, "web 1 repo Working 0 · Blocked 0 · Review 1 · Backlog loading") {
		t.Errorf("web's row is %q", got)
	}
	if err := st.ReplaceTickets(ctx, "web", []store.Ticket{{Repo: "acme/web", Number: 1}}, tNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordTicketError(ctx, "web", "gh: HTTP 502", tNow.Add(-12*time.Minute)); err != nil {
		t.Fatal(err)
	}
	waitScreen(s.program, "Review 1 · Backlog 1 (stale 12m)")
	if got := line("api"); !strings.HasSuffix(got, "Backlog 2") {
		t.Errorf("web's failure changed api's row: %q", got)
	}
}

// TestBlockedElsewhereShowsInEveryView is US6.2: a session that becomes
// Blocked in another project raises the status line's count in the
// Projects, Project and Diff views, without a key.
func TestBlockedElsewhereShowsInEveryView(t *testing.T) {
	for name, enter := range map[string]func(s *switcher){
		"Projects": func(*switcher) {},
		"Project":  func(s *switcher) { s.open("api") },
		"Diff":     func(s *switcher) { s.open("api"); s.openDiff("a-work") },
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, inProject{id: "a-work", project: "api", status: isWorking},
				inProject{id: "w-work", project: "web", status: isWorking})
			s := startSwitcher(t, st, configOf("api", 1, "web", 1))
			enter(s)
			if line := s.statusLine(); !strings.Contains(line, "Blocked 0 · Review 0") {
				t.Fatalf("status line %q before anything is blocked", line)
			}
			var before ViewID
			s.look(func(m *Model) { before = m.Current().ID() })
			setState(t, st, "w-work", isQuestion, 0)
			s.waitFor(5*time.Second, "the blocked count", func(m *Model) bool {
				return m.Current().ID() == before && strings.Contains(stripANSI(m.renderStatus()), "Blocked 1 · Review 0")
			})
			setState(t, st, "w-work", isFailed, 0)
			s.waitFor(5*time.Second, "the failed count", func(m *Model) bool {
				return m.Current().ID() == before && strings.Contains(stripANSI(m.renderStatus()), "Blocked 1 (1 failed) · Review 0")
			})
		})
	}
}

// TestJumpFromEveryPlace is US6.3: b opens the blocked session of another
// project with its peek panel open, from each view and with a filter on.
func TestJumpFromEveryPlace(t *testing.T) {
	for name, enter := range map[string]func(s *switcher){
		"the Projects view":      func(*switcher) {},
		"another project's view": func(s *switcher) { s.open("api") },
		"a Diff view":            func(s *switcher) { s.open("api"); s.openDiff("a-work") },
		"a filtered backlog": func(s *switcher) {
			s.open("api")
			s.keys("3", "f")
			s.typeText("bug")
			s.keys("enter")
			s.waitFor(5*time.Second, "the filter", func(m *Model) bool { return m.Mode() == Normal && !s.project.filter.empty() })
		},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, inProject{id: "a-work", project: "api", status: isWorking},
				inProject{id: "w-ask", project: "web", status: isQuestion, since: time.Minute})
			seedBacklog(t, st, tNow)
			s := startSwitcher(t, st, configOf("api", 1, "web", 1))
			enter(s)
			s.keys("b")
			waitJump(s.program, s.project, "web", "w-ask")
			s.look(func(m *Model) {
				if !slices.Equal(m.stack, []ViewID{Projects, Project}) {
					t.Errorf("the router's history is %v, want Projects then Project", m.stack)
				}
				if !s.project.filter.empty() {
					t.Errorf("api's filter %q came along to web", s.project.filter)
				}
			})
		})
	}
}

// TestJumpInAFilteredProject: a filter narrows the backlog, not the
// sessions, so b still reaches one in the same project, and keeps it.
func TestJumpInAFilteredProject(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, inProject{id: "a-work", project: "api", status: isWorking},
		inProject{id: "a-ask", project: "api", status: isQuestion, since: time.Minute})
	seedBacklog(t, st, tNow)
	s := startSwitcher(t, st, configOf("api", 1))
	s.open("api")
	s.keys("3", "f")
	s.typeText("bug")
	s.keys("enter")
	selectRow(s.program, s.project, "session:a-work")
	s.keys("b")
	waitJump(s.program, s.project, "api", "a-ask")
	s.look(func(*Model) {
		if s.project.filter.String() != "bug" {
			t.Errorf("the filter is %q, want bug", s.project.filter)
		}
	})
}

// TestJumpGoesRoundThreeProjects: b visits each project's blocked session,
// the longest waiting first, and then starts over.
func TestJumpGoesRoundThreeProjects(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st,
		inProject{id: "a", project: "api", status: isQuestion, since: 2 * time.Minute},
		inProject{id: "w", project: "web", status: isFailed, since: 3 * time.Minute},
		inProject{id: "d", project: "docs", status: isQuestion, since: time.Minute})
	s := startSwitcher(t, st, configOf("api", 1, "web", 1, "docs", 1))
	for _, want := range [][2]string{{"web", "w"}, {"api", "a"}, {"docs", "d"}, {"web", "w"}} {
		s.keys("b")
		waitJump(s.program, s.project, want[0], want[1])
	}
}

// TestJumpWithNothingBlockedStays: b with nothing blocked leaves a Project
// and a Diff view as they are.
func TestJumpWithNothingBlockedStays(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, inProject{id: "a-work", project: "api", status: isWorking},
		inProject{id: "w-review", project: "web", status: isReview})
	s := startSwitcher(t, st, configOf("api", 1, "web", 1))
	s.open("api")
	for _, view := range []ViewID{Project, Diff} {
		if view == Diff {
			s.openDiff("a-work")
		}
		s.look(func(m *Model) { m.Inform("") })
		s.keys("b")
		waitMessage(s.program, NothingBlockedText)
		s.look(func(m *Model) {
			if m.Current().ID() != view || s.project.Project() != "api" {
				t.Errorf("b moved from the %s view to %s, in %s", view, m.Current().ID(), s.project.Project())
			}
		})
	}
}

// TestProjectsKeepApart: two projects on the same repo, with a ticket of the
// same number, never show each other's sessions or tickets.
func TestProjectsKeepApart(t *testing.T) {
	st := newStore(t)
	for _, x := range []struct{ id, project, title string }{{"a7", "api", "Api seven"}, {"w8", "web", "Web eight"}} {
		number := 7
		if x.project == "web" {
			number = 8
		}
		if _, err := st.InsertSession(ctx, store.Session{ID: x.id, Project: x.project, Repo: "acme/shared", TicketNumber: number,
			TicketTitle: x.title, State: core.StateName(rules.Working), StateSince: tNow}); err != nil {
			t.Fatal(err)
		}
	}
	for project, word := range map[string]string{"api": "Api", "web": "Web"} {
		if err := st.ReplaceTickets(ctx, project, []store.Ticket{
			{Repo: "acme/shared", Number: 7, Title: word + " seven"},
			{Repo: "acme/shared", Number: 8, Title: word + " eight"},
			{Repo: "acme/shared", Number: 9, Title: word + " nine"},
		}, tNow); err != nil {
			t.Fatal(err)
		}
	}
	s := startSwitcher(t, st, configOf("api", 1, "web", 1))
	for _, c := range []struct {
		project, other string
		want           []string
	}{
		{"api", "Web", []string{"session:a7", "ticket:acme/shared#8", "ticket:acme/shared#9"}},
		{"web", "Api", []string{"session:w8", "ticket:acme/shared#7", "ticket:acme/shared#9"}},
	} {
		s.open(c.project)
		if got := keysOf(s.program, s.project); !slices.Equal(got, c.want) {
			t.Errorf("%s shows %v, want %v", c.project, got, c.want)
		}
		if screen := s.screen(); strings.Contains(screen, c.other+" ") {
			t.Errorf("%s's view shows the other project's titles:\n%s", c.project, screen)
		}
		s.keys("esc")
		s.wantAt(c.project)
	}
}

// TestProjectNotInTheConfig: a renamed project's sessions show under "Not in
// the config" with their counts, open, and are steered as usual; its backlog
// doesn't show. The row goes with its last session.
func TestProjectNotInTheConfig(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, renamed...)
	// old's last backlog is still cached; tickets alone give nobody a row.
	for _, name := range []string{"old", "tickets-only"} {
		if err := st.ReplaceTickets(ctx, name, []store.Ticket{{Repo: "acme/old", Number: 1, Title: "Left behind"}}, tNow); err != nil {
			t.Fatal(err)
		}
	}
	if err := st.RecordTicketError(ctx, "old", "gh: HTTP 502", tNow); err != nil {
		t.Fatal(err)
	}
	s := startSwitcher(t, st, configOf("api", 1))
	s.waitRows("api", NotInConfigText, "docs", "old")
	screen := s.screen()
	if !strings.Contains(screen, "Working 0 · Blocked 2 (1 failed) · Review 1 ") {
		t.Errorf("old's counts don't show:\n%s", screen)
	}
	if strings.Contains(screen, "HTTP 502") || strings.Contains(screen, "Review 1 · Backlog") {
		t.Errorf("a project not in the config shows a backlog:\n%s", screen)
	}

	s.open("old")
	s.keys("3")
	screen = s.screen()
	if !strings.Contains(screen, NoBacklogText) || strings.Contains(screen, "Left behind") || strings.Contains(screen, "HTTP 502") {
		t.Errorf("old's view doesn't say it isn't in the config, in place of its backlog:\n%s", screen)
	}
	for _, key := range []string{"R", "f"} {
		s.look(func(m *Model) { m.Inform("") })
		s.keys(key)
		waitMessage(s.program, NoBacklogText)
	}
	s.look(func(m *Model) {
		if m.Mode() != Normal {
			t.Error("f opened the filter with no backlog to filter")
		}
		for _, no := range []string{"dispatch", "filter", "refresh"} {
			if slices.Contains(s.project.Hints(), no) {
				t.Errorf("the hints %v offer %s", s.project.Hints(), no)
			}
		}
	})
	selectRow(s.program, s.project, "session:o-ask")
	s.keys("r")
	s.typeText("yes")
	s.keys("enter")
	if got := waitCalls(s.program, s.steer, 1); got[0] != (steerCall{"Reply", "o-ask", "yes"}) {
		t.Errorf("r called %v, want a reply to o-ask", got)
	}

	// Its last sessions go while the developer is in it.
	for _, id := range []string{"o-ask", "o-fail", "o-review"} {
		archive(t, st, id)
	}
	waitScreen(s.program, NoSessionsLeftText)
	s.waitFor(5*time.Second, "to be back in the Projects view", func(m *Model) bool {
		if m.Current().ID() == Projects {
			return true
		}
		m.Back()
		m.read = false // load at the next tick
		return false
	})
	s.waitRows("api", NotInConfigText, "docs")
	archive(t, st, "d-done")
	s.waitRows("api")
}

// TestRenameWhileFocusRuns: the rows follow each config the view reads. One
// that doesn't load shows its problems alone.
func TestRenameWhileFocusRuns(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, renamed[1:4]...)
	s := startSwitcher(t, st, configOf("old", 1))
	s.waitRows("old")
	s.reread(configOf("api", 1))
	s.waitRows("api", NotInConfigText, "old")
	s.wantAt("old")
	s.reread(brokenConfig)
	s.waitRows()
	if screen := s.screen(); !strings.Contains(screen, "not valid TOML") || strings.Contains(screen, NotInConfigText) {
		t.Errorf("a config that doesn't load:\n%s", screen)
	}
	// With every project taken out, the sessions still have their row, and
	// Enter opens it.
	s.reread(configOf())
	s.waitRows(NotInConfigText, "old")
	if screen := s.screen(); !showsUnwrapped(screen, "Press e to add one in your editor") {
		t.Errorf("no project is configured, and the view doesn't say so:\n%s", screen)
	}
	s.open("old")
	// Put back while the developer is in it, it has a backlog again.
	s.keys("3")
	s.reread(configOf("old", 1))
	waitScreen(s.program, LoadingBacklogText)
}

// TestRowsAddUpToTheStatusLine: what the rows count is what the status line
// counts, with projects in the config and not.
func TestRowsAddUpToTheStatusLine(t *testing.T) {
	st := newStore(t)
	seedProjects(t, st, append(slices.Clone(renamed), jumpSessions[2:6]...)...)
	s := startSwitcher(t, st, configOf("api", 1, "empty", 1))
	s.waitRows("api", "empty", NotInConfigText, "docs", "old", "web")
	s.look(func(m *Model) {
		var sum core.Count
		for _, r := range s.projects.list.Rows() {
			if p, ok := r.(projectRow); ok {
				sum.Working += p.count.Working
				sum.Blocked += p.count.Blocked
				sum.Failed += p.count.Failed
				sum.Review += p.count.Review
			}
		}
		if sum != m.Counts().Count || sum.Blocked == 0 {
			t.Errorf("the rows add up to %+v, the status line counts %+v", sum, m.Counts().Count)
		}
	})
}

// TestNotInConfigGolden snapshots the Projects view and a Project view with
// a project that isn't in the config.
func TestNotInConfigGolden(t *testing.T) {
	for _, size := range [][2]int{{80, 24}, {160, 30}} {
		for _, view := range []string{"projects", "project", "project-outside", "project-backlog", "none-left"} {
			t.Run(fmt.Sprintf("%s-%dx%d", view, size[0], size[1]), func(t *testing.T) {
				st := newStore(t)
				seedProjects(t, st, renamed...)
				load := configOf("api", 2)
				if view == "none-left" {
					load = configOf()
				}
				s := startSwitcher(t, st, load, size[0], size[1])
				if view != "projects" && view != "none-left" {
					s.open("old")
				}
				switch view {
				case "project-outside":
					s.keys("2")
				case "project-backlog":
					s.keys("3")
				}
				out := s.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestBackSelectsTheProject: Esc from a Project view selects its project in
// the Projects view, however the developer got there.
func TestBackSelectsTheProject(t *testing.T) {
	// closePeek is the Esc that closes the panel a jump opened.
	closePeek := func(s *switcher) {
		s.keys("esc")
		s.waitFor(5*time.Second, "the peek panel to close", func(*Model) bool { return !s.project.PeekOpen() })
	}
	jump := func(s *switcher) {
		s.keys("b")
		waitJump(s.program, s.project, "web", "w-perm")
		closePeek(s)
	}
	for name, c := range map[string]struct {
		enter func(s *switcher)
		want  string
	}{
		"an ordinary open":            {func(s *switcher) { s.open("docs") }, "docs"},
		"a jump from Projects":        {jump, "web"},
		"a jump from a project":       {func(s *switcher) { s.open("api"); selectRow(s.program, s.project, "session:a-work"); jump(s) }, "web"},
		"a jump from a diff":          {func(s *switcher) { s.open("api"); s.openDiff("a-work"); jump(s) }, "web"},
		"a project not in the config": {func(s *switcher) { s.open("old") }, "old"},
		"a notification click": {func(s *switcher) {
			s.open("api")
			requestOpen(s.t, s.st, "o-review")
			waitJump(s.program, s.project, "old", "o-review")
			closePeek(s)
		}, "old"},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, append(slices.Clone(jumpSessions),
				inProject{id: "o-review", project: "old", status: isReview, since: time.Hour})...)
			s := startSwitcher(t, st, configOf("api", 1, "web", 1, "docs", 1))
			c.enter(s)
			s.keys("esc")
			s.wantAt(c.want)
			// Once there, the developer moves on, and the next read of the store
			// doesn't take them back.
			s.keys("k")
			var at string
			s.look(func(*Model) { r, _ := s.projects.list.Selected(); at = r.Key() })
			addSession(t, st, "api", rules.Failed, 0)
			s.waitFor(5*time.Second, "the new session's count", func(m *Model) bool { return m.Counts().Failed == 2 })
			s.wantAt(at)
		})
	}
}

// TestSelectProjectWaitsForItsRow: going back before the view has read the
// config or the store still selects the project once it shows; a project
// with no row leaves the selection alone, and isn't waited for.
func TestSelectProjectWaitsForItsRow(t *testing.T) {
	at := func(v *ProjectsView) string {
		if r, ok := v.list.Selected(); ok {
			return r.Key()
		}
		return ""
	}
	cfg, _ := configOf("api", 1, "web", 1)(goldenDir)
	m := newModel(t, Options{})
	old := projectsData{totals: core.Totals{Projects: []core.ProjectCount{{Project: "old", Sessions: 1}}}}

	v := NewProjectsView(ProjectsOptions{Dir: goldenDir})
	v.SelectProject("web")
	v.Show(projectsData{})
	v.Receive(m, configRead{cfg: cfg})
	if got := at(v); got != "web" {
		t.Errorf("once the config is read, %q is selected, want web", got)
	}
	v.SelectProject("old")
	if got := at(v); got != "web" {
		t.Errorf("before old has a row, %q is selected, want web", got)
	}
	v.Show(old)
	if got := at(v); got != "old" {
		t.Errorf("once the store is read, %q is selected, want old", got)
	}
	v.Show(projectsData{})
	v.SelectProject("old")
	v.Show(projectsData{})
	before := at(v)
	v.Show(old)
	if got := at(v); got != before {
		t.Errorf("a row that came later took the selection from %s to %s", before, got)
	}
}

// TestConfiguredGetsEachGoodConfig: a project added with e shows its backlog
// count without a restart, since what polls hears of each config that loads,
// and only of those.
func TestConfiguredGetsEachGoodConfig(t *testing.T) {
	repo := gitRepo(t)
	t.Setenv("EDITOR", editorScript(t, "\n[[project]]\nname = \"app\"\ntracker = { kind = \"github\" }\nrepos = [{ path = \""+repo+"\" }]\n"))
	st := newStore(t)
	var mu sync.Mutex
	var told [][]string
	dir := t.TempDir()
	p, v := startProjects(t, st, ProjectsOptions{Dir: dir, Getenv: os.Getenv, Configured: func(projects []config.Project) {
		names := []string{}
		for _, p := range projects {
			names = append(names, p.Name)
			// The poller lists the tickets, off the UI goroutine.
			go func() {
				if err := st.ReplaceTickets(ctx, p.Name, []store.Ticket{{Repo: "acme/app", Number: 1}, {Repo: "acme/app", Number: 2}}, tNow); err != nil {
					t.Error(err)
				}
			}()
		}
		mu.Lock()
		defer mu.Unlock()
		told = append(told, names)
	}}, 120, 30)
	p.keys("e")
	p.waitFor(10*time.Second, "app's backlog count", func(m *Model) bool { return strings.Contains(stripRender(m), "Backlog 2") })

	// A second e adds app again, which doesn't load.
	p.keys("e")
	p.waitFor(10*time.Second, "the config's problems", func(*Model) bool { return v.cfgErr != nil })
	var problems config.Problems
	p.look(func(*Model) {
		if !errors.As(v.cfgErr, &problems) {
			t.Errorf("the config's error is %v", v.cfgErr)
		}
	})
	mu.Lock()
	defer mu.Unlock()
	if len(told) != 2 || len(told[0]) != 0 || !slices.Equal(told[1], []string{"app"}) {
		t.Errorf("told of %v, want no projects, then app, and nothing of %s once broken", told, filepath.Join(dir, "config.toml"))
	}
}
