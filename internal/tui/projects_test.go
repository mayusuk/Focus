package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// tNow is the Projects view's clock in these tests.
var tNow = time.Date(2026, 12, 20, 10, 0, 0, 0, time.UTC)

// goldenDir is a data directory that is never written, so the path the
// snapshots show is the same on every machine.
const goldenDir = "/Users/dev/Library/Application Support/Focus"

// configOf returns a LoadConfig that gives projects with the given numbers
// of repos, by name.
func configOf(projects ...any) func(string) (*config.Config, error) {
	return func(dir string) (*config.Config, error) {
		cfg := &config.Config{File: config.Paths{Dir: dir}.Config(), Defaults: config.Defaults{Editor: "nvim"}}
		for i := 0; i+1 < len(projects); i += 2 {
			p := config.Project{Name: projects[i].(string)}
			for range projects[i+1].(int) {
				p.Repos = append(p.Repos, config.Repo{})
			}
			cfg.Projects = append(cfg.Projects, p)
		}
		return cfg, nil
	}
}

// fakeDoctor returns its results in turn, the last one again once they
// run out, and counts its runs.
type fakeDoctor struct {
	mu      sync.Mutex
	results [][]core.Check
	calls   int
	// cfgs are the configs it was given.
	cfgs []*config.Config
	// notice, when set, is said during each run, which then waits for
	// release.
	notice  string
	release chan struct{}
}

func (d *fakeDoctor) run(ctx context.Context, cfg *config.Config, cfgErr error, notice func(string)) ([]core.Check, error) {
	if d.notice != "" {
		notice(d.notice)
		<-d.release
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	d.calls++
	d.cfgs = append(d.cfgs, cfg)
	return d.results[min(d.calls, len(d.results))-1], nil
}

func (d *fakeDoctor) runs() int {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.calls
}

// allOK are a run's checks when nothing is missing.
var allOK = []core.Check{
	{Name: "git", Status: core.CheckOK, Detail: "git version 2.47.0"},
	{Name: "tmux", Status: core.CheckOK, Detail: "tmux 3.5a"},
	{Name: "GitHub CLI", Status: core.CheckOK, Detail: "logged in to github.com as dev"},
	{Name: "Claude Code", Status: core.CheckOK, Detail: "installed, version 2.1.353"},
	{Name: "Claude Code login", Status: core.CheckOK, Detail: "logged in"},
	{Name: "Claude Code hooks", Status: core.CheckOK, Detail: "Focus's hooks are in place and run this focus"},
	{Name: "Config", Status: core.CheckOK, Detail: "config.toml loads, with 2 projects"},
}

// twoMissing are a run's checks with tmux and the hooks missing, and a
// warning, which the panel lists beside them.
var twoMissing = []core.Check{
	{Name: "git", Status: core.CheckOK, Detail: "git version 2.47.0"},
	{Name: "tmux", Status: core.CheckMissing, Detail: "tmux is not installed", Fix: core.FixTmux},
	{Name: "GitHub CLI", Status: core.CheckOK, Detail: "logged in to github.com as dev"},
	{Name: "Claude Code", Status: core.CheckOK, Detail: "installed, version 2.1.353"},
	{Name: "Claude Code login", Status: core.CheckWarning, Detail: "Focus couldn't tell whether it is logged in", Fix: "update Claude Code"},
	{Name: "Claude Code hooks", Status: core.CheckMissing, Detail: "Focus's hooks are not in ~/.claude/settings.json", Fix: "focus hooks install"},
	{Name: "Config", Status: core.CheckWarning, Detail: "no projects yet", Fix: "add one"},
}

// codexLoggedOut are a run's checks with Claude Code ready and Codex logged
// out.
var codexLoggedOut = append(append([]core.Check(nil), allOK...),
	core.Check{Name: "Codex", Status: core.CheckOK, Detail: "installed, version 0.179.0"},
	core.Check{Name: "Codex login", Status: core.CheckMissing, Detail: "Codex is not logged in", Fix: "Run `codex login`", Notice: true})

// codexMissing are a run's checks with Claude Code ready and Codex not
// installed.
var codexMissing = append(append([]core.Check(nil), allOK...),
	core.Check{Name: "Codex", Status: core.CheckWarning, Detail: "Codex is not installed (no `codex` on PATH); Focus works with Claude Code alone",
		Fix: "Install Codex 0.124 or later: npm install -g @openai/codex", Notice: true})

// seedCounts stores api's sessions (one failed) and fresh backlog, and
// web's sessions and a backlog whose last refresh failed 12 minutes ago.
func seedCounts(t *testing.T, st *store.Store) {
	t.Helper()
	addSession(t, st, "api", rules.Blocked, rules.Question)
	addSession(t, st, "api", rules.Failed, 0)
	addSession(t, st, "api", rules.Working, 0)
	addSession(t, st, "web", rules.ReadyForReview, 0)
	addSession(t, st, "web", rules.ReadyForReview, 0)
	addSession(t, st, "web", rules.Working, 0)
	tickets := func(repo string, numbers ...int) []store.Ticket {
		var out []store.Ticket
		for _, n := range numbers {
			out = append(out, store.Ticket{Repo: repo, Number: n, Title: fmt.Sprint("ticket ", n)})
		}
		return out
	}
	if err := st.ReplaceTickets(ctx, "api", tickets("acme/api", 1, 2, 3), tNow.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := st.ReplaceTickets(ctx, "web", tickets("acme/web", 4, 5), tNow.Add(-time.Hour)); err != nil {
		t.Fatal(err)
	}
	if err := st.RecordTicketError(ctx, "web", "gh: HTTP 502 Bad Gateway", tNow.Add(-12*time.Minute)); err != nil {
		t.Fatal(err)
	}
}

// startProjects runs the Projects view, with the shell's other views,
// until it has read the config, run its checks and read the store.
func startProjects(t *testing.T, st *store.Store, opts ProjectsOptions, size ...int) (*program, *ProjectsView) {
	t.Helper()
	if opts.Now == nil {
		opts.Now = func() time.Time { return tNow }
	}
	if opts.Getenv == nil {
		opts.Getenv = func(string) string { return "" }
	}
	v := NewProjectsView(opts)
	pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }})
	p := start(t, Options{Store: st, Views: Views(v, pv, nil)}, size...)
	p.waitSettled(v)
	return p, v
}

// waitSettled waits until the view has read the config, finished its
// checks and shown the store's data.
func (p *program) waitSettled(v *ProjectsView) {
	p.t.Helper()
	p.waitFor(5*time.Second, "the Projects view to settle", func(m *Model) bool {
		return v.cfgRead && !v.checking && (m.st == nil || m.read)
	})
}

// nvimDir returns a new folder that holds only an nvim, for PATH.
func nvimDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "nvim"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

// TestProjectsGolden snapshots the Projects view under teatest at 80×24
// and 160×48: two projects with counts, one with a failed session and one
// with a stale backlog; the doctor panel with two problems above them; the
// no-projects screen; and a config that doesn't load. Run with -update to
// rewrite the snapshots.
func TestProjectsGolden(t *testing.T) {
	// With no config to name an editor, config-error shows the default one,
	// which is Neovim only where it is installed.
	t.Setenv("PATH", nvimDir(t)+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tc := range []struct {
		name   string
		config func(string) (*config.Config, error)
		checks []core.Check
		hooks  bool
	}{
		{name: "counts", config: configOf("api", 2, "web", 1), checks: allOK},
		{name: "doctor-panel", config: configOf("api", 2, "web", 1), checks: twoMissing, hooks: true},
		{name: "codex-missing", config: configOf("api", 2, "web", 1), checks: codexMissing},
		{name: "no-projects", config: configOf(), checks: allOK},
		{name: "config-error", config: func(dir string) (*config.Config, error) {
			file := config.Paths{Dir: dir}.Config()
			return nil, config.Problems{
				{File: file, Project: "web", Message: "the project has no tracker", Fix: `add tracker = { kind = "github" }`},
				{File: file, Project: "web", Message: "repo ~/code/web does not exist", Fix: "fix the path, or clone the repository there"},
			}
		}, checks: allOK},
	} {
		for _, size := range [][2]int{{80, 24}, {160, 48}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				st := newStore(t)
				if tc.name != "no-projects" {
					// On first use there are no sessions either, which would
					// show as not in the config.
					seedCounts(t, st)
				}
				d := &fakeDoctor{results: [][]core.Check{tc.checks}}
				opts := ProjectsOptions{Dir: goldenDir, LoadConfig: tc.config, Doctor: d.run}
				if tc.hooks {
					opts.HookOffers = offersOf()
				}
				p, _ := startProjects(t, st, opts, size[0], size[1])
				out := p.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

func TestProjectRowsFollowTheConfigAndCounts(t *testing.T) {
	st := newStore(t)
	seedCounts(t, st)
	// docs has never been fetched, and has no sessions.
	p, v := startProjects(t, st, ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("web", 1, "api", 2, "docs", 1)}, 160, 30)
	screen := p.screen()
	for _, want := range []string{
		"web  1 repo",
		"Working 1 · Blocked 0 · Review 2 · Backlog 2 (stale 12m)",
		"Backlog refresh failed 12m ago: gh: HTTP 502 Bad Gateway",
		"api  2 repos",
		"Working 1 · Blocked 2 (1 failed) · Review 0 · Backlog 3",
		"docs  1 repo",
		"Working 0 · Blocked 0 · Review 0 · Backlog loading",
	} {
		if !strings.Contains(screen, want) {
			t.Errorf("the screen doesn't show %q:\n%s", want, screen)
		}
	}
	// The rows are in the config's order.
	var names []string
	p.look(func(*Model) {
		for _, r := range v.list.Rows() {
			names = append(names, r.Text())
		}
	})
	if got := strings.Join(names, ","); got != "web,api,docs" {
		t.Errorf("rows = %s, want the config's order web,api,docs", got)
	}

	// A count that changes in the store shows without a key.
	addSession(t, st, "docs", rules.Blocked, rules.Question)
	p.waitFor(5*time.Second, "docs's new blocked session", func(m *Model) bool {
		return strings.Contains(stripRender(m), "Working 0 · Blocked 1 · Review 0 · Backlog loading")
	})
}

// TestStaleAgeMovesWithTheClock checks that a stale backlog's age is
// worked out when the row is drawn, so it keeps moving while nothing writes
// to the store.
func TestStaleAgeMovesWithTheClock(t *testing.T) {
	st := newStore(t)
	seedCounts(t, st)
	var mu sync.Mutex
	now := tNow
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	p, _ := startProjects(t, st, ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("web", 1), Now: clock}, 160, 30)
	if screen := p.screen(); !strings.Contains(screen, "Backlog 2 (stale 12m)") {
		t.Fatalf("the screen doesn't show the stale age:\n%s", screen)
	}
	mu.Lock()
	now = tNow.Add(48 * time.Minute)
	mu.Unlock()
	p.waitFor(5*time.Second, "the age to move on with no store change", func(m *Model) bool {
		out := stripRender(m)
		return strings.Contains(out, "Backlog 2 (stale 1h)") && strings.Contains(out, "Backlog refresh failed 1h ago")
	})
}

func TestBacklogText(t *testing.T) {
	row := func(r store.Refresh, fetched bool, backlog int) projectRow {
		return projectRow{name: "p", count: core.ProjectCount{Backlog: backlog}, refresh: r, fetched: fetched, now: func() time.Time { return tNow }}
	}
	for _, tc := range []struct {
		row  projectRow
		want string
	}{
		{row(store.Refresh{}, false, 0), "Backlog loading"},
		{row(store.Refresh{FetchedAt: tNow}, true, 0), "Backlog 0"},
		{row(store.Refresh{FetchedAt: tNow}, true, 7), "Backlog 7"},
		{row(store.Refresh{FetchedAt: tNow.Add(-time.Hour), Error: "x", FailedAt: tNow.Add(-30 * time.Second)}, true, 7), "Backlog 7 (stale <1m)"},
		{row(store.Refresh{FetchedAt: tNow.Add(-time.Hour), Error: "x", FailedAt: tNow.Add(-3 * time.Hour)}, true, 7), "Backlog 7 (stale 3h)"},
		// The first fetch failed: there is no count yet.
		{row(store.Refresh{Error: "x", FailedAt: tNow.Add(-72 * time.Hour)}, true, 0), "Backlog – (stale 3d)"},
	} {
		if got := stripANSI(tc.row.backlogText()); got != tc.want {
			t.Errorf("backlogText = %q, want %q", got, tc.want)
		}
	}
}

func TestOpenProject(t *testing.T) {
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1, "web", 1)})
	p.keys("j", "enter")
	p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Fatalf("Enter opened the %s view, want the Project view", m.Current().ID())
		}
	})
	if line := p.statusLine(); !strings.Contains(line, "Projects › web") {
		t.Errorf("status line = %q, want the path Projects › web", line)
	}
	p.keys("esc")
	p.look(func(m *Model) {
		if m.Current().ID() != Projects {
			t.Errorf("Esc went to the %s view, want Projects", m.Current().ID())
		}
	})
}

func TestOpenProjectWithNone(t *testing.T) {
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf()})
	p.keys("enter")
	var msg string
	p.look(func(m *Model) {
		msg, _ = m.Message()
		if m.Current().ID() != Projects {
			t.Errorf("Enter with no projects opened the %s view", m.Current().ID())
		}
	})
	if !strings.Contains(msg, "press e to add one") {
		t.Errorf("message = %q, want the way to add a project", msg)
	}
}

func TestDoctorActionRunsTheChecksAgain(t *testing.T) {
	d := &fakeDoctor{results: [][]core.Check{twoMissing, allOK}}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run})
	if s := p.screen(); !strings.Contains(s, "Focus is missing something it needs:") || !strings.Contains(s, "fix: brew install tmux") {
		t.Fatalf("the first run's panel is missing:\n%s", s)
	}
	if d.runs() != 1 {
		t.Fatalf("the checks ran %d times at start, want once", d.runs())
	}
	// Asked for, a run still missing something says how many.
	d.mu.Lock()
	d.results = [][]core.Check{twoMissing, twoMissing, allOK}
	d.mu.Unlock()
	p.keys("D")
	p.waitFor(5*time.Second, "the run asked for", func(m *Model) bool {
		msg, failure := m.Message()
		return failure && msg == "Focus is missing 2 things; the fixes are above the projects"
	})
	p.keys("D")
	p.waitFor(5*time.Second, "the third run", func(m *Model) bool {
		msg, _ := m.Message()
		return msg == "Everything Focus needs is in place"
	})
	if d.runs() != 3 {
		t.Errorf("the checks ran %d times, want 3", d.runs())
	}
	if s := p.screen(); strings.Contains(s, "missing something") {
		t.Errorf("the panel still shows once nothing is missing:\n%s", s)
	}
	// The command line runs it too.
	p.keys(":")
	p.typeText("doctor")
	p.keys("enter")
	p.waitFor(5*time.Second, "the fourth run", func(*Model) bool { return d.runs() == 4 })
}

// TestDoctorNoticeShowsWhileChecking: the status line says that macOS may ask
// while the checks wait for its answer, at start as on D, and no longer once
// they are done.
func TestDoctorNoticeShowsWhileChecking(t *testing.T) {
	const notice = "Checking whether Focus may control iTerm2: macOS may ask you to allow it"
	d := &fakeDoctor{results: [][]core.Check{allOK}, notice: notice, release: make(chan struct{})}
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
		Now: func() time.Time { return tNow }, Getenv: func(string) string { return "" }})
	p := start(t, Options{Store: newStore(t), Views: Views(v, NewProjectView(ProjectOptions{}), nil)}, 160, 48)
	says := func(want string) func(*Model) bool {
		return func(m *Model) bool { msg, _ := m.Message(); return msg == want }
	}
	p.waitFor(5*time.Second, "the notice at start", says(notice))
	d.release <- struct{}{}
	p.waitSettled(v)
	p.waitFor(5*time.Second, "the notice to go", says(""))

	p.keys("D")
	p.waitFor(5*time.Second, "the notice on D", says(notice))
	d.release <- struct{}{}
	p.waitFor(5*time.Second, "the outcome", says("Everything Focus needs is in place"))
}

// checkingModel returns a Model whose Projects view is running its checks,
// and a function that moves its clock on and lets the watch tick. Nothing runs
// its commands, so the test sends what the checks find.
func checkingModel(t *testing.T) (*Model, func(time.Duration)) {
	t.Helper()
	now := tNow
	d := &fakeDoctor{results: [][]core.Check{allOK}}
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
		Now: func() time.Time { return tNow }, Getenv: func(string) string { return "" }})
	m := newModel(t, Options{Views: Views(v, NewProjectView(ProjectOptions{}), nil), Now: func() time.Time { return now }})
	m.Update(tea.WindowSizeMsg{Width: 160, Height: 24})
	m.Update(v.loadConfig(true)())
	if !v.checking {
		t.Fatal("the checks aren't running")
	}
	return m, func(d time.Duration) {
		now = now.Add(d)
		m.Update(watchTick{})
	}
}

// TestDoctorNoticeKeepsOtherMessages: the notice waits behind a message that
// is showing, such as why a click on a notification opened nothing, and the
// end of the checks doesn't take that message away.
func TestDoctorNoticeKeepsOtherMessages(t *testing.T) {
	const notice = "Checking whether Focus may control iTerm2: macOS may ask you to allow it"
	for name, tc := range map[string]struct {
		show    func(m *Model)
		text    string
		failure bool
		lasts   time.Duration
	}{
		"a click on a session that is gone": {func(m *Model) { m.Update(readDone{asked: []asked{{session: "s1"}}}) },
			"Session s1 no longer exists", true, MessageFor},
		"a notice from focus open": {func(m *Model) { m.Update(readDone{asked: []asked{{notice: "Allow Automation"}}}) },
			"Allow Automation", true, NoticeFor},
		"a confirmation": {func(m *Model) { m.Inform("Done") }, "Done", false, MessageFor},
	} {
		// The message comes before the notice, or while it stands.
		for _, first := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, message first %v", name, first), func(t *testing.T) {
				m, advance := checkingModel(t)
				want := func(when, text string, failure bool) {
					t.Helper()
					if got, failed := m.Message(); got != text || failed != failure {
						t.Errorf("%s: message %q (failure %v), want %q (%v)", when, got, failed, text, failure)
					}
				}
				if first {
					tc.show(m)
					m.Update(doctorNotice(notice))
				} else {
					m.Update(doctorNotice(notice))
					tc.show(m)
				}
				want("with the notice", tc.text, tc.failure)
				advance(tc.lasts - time.Second)
				want("just before it expires", tc.text, tc.failure)

				m.Update(doctorDone{checks: allOK})
				want("after the checks", tc.text, tc.failure)
				advance(time.Second)
				want("once it expires", "", false)
			})
		}
	}
}

// TestDoctorNoticeStandsUntilTheChecksEnd: the notice outlasts MessageFor,
// since a check can wait core.DoctorTimeout for the developer's answer, and it
// comes back once a message over it expires.
func TestDoctorNoticeStandsUntilTheChecksEnd(t *testing.T) {
	const notice = "Checking whether Focus may control iTerm2: macOS may ask you to allow it"
	for name, tc := range map[string]struct {
		end  doctorDone
		says string
	}{
		"done":   {doctorDone{checks: allOK}, ""},
		"failed": {doctorDone{err: errors.New("no luck")}, "Couldn't finish the checks: no luck"},
	} {
		t.Run(name, func(t *testing.T) {
			m, advance := checkingModel(t)
			shows := func(when string) {
				t.Helper()
				if line := ansi.Strip(m.renderStatus()); !strings.Contains(line, notice) {
					t.Errorf("%s: the status line is %q, want the notice", when, line)
				}
			}
			m.Update(doctorNotice(notice))
			shows("at first")
			advance(core.DoctorTimeout)
			shows("after the longest check")
			m.Fail("Something else")
			advance(MessageFor)
			shows("after another message")

			m.Update(tc.end)
			if got, _ := m.Message(); got != tc.says {
				t.Errorf("after the checks: message %q, want %q", got, tc.says)
			}
			advance(MessageFor)
			// A notice that arrives after its checks says nothing.
			m.Update(doctorNotice(notice))
			if got, _ := m.Message(); got != "" {
				t.Errorf("the notice shows after the checks: %q", got)
			}
		})
	}
}

// TestSkippedChecksShowOnlyWhenAskedFor: a check that was skipped is no
// problem at start, and D says why it was.
func TestSkippedChecksShowOnlyWhenAskedFor(t *testing.T) {
	skipped := core.Check{Name: "Automation", Status: core.CheckSkipped, Detail: "not checked: there is no GUI session here"}
	d := &fakeDoctor{results: [][]core.Check{append([]core.Check{skipped}, twoMissing...), append([]core.Check{skipped}, allOK...)}}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run}, 160, 48)
	if s := p.screen(); !strings.Contains(s, "tmux is not installed") || strings.Contains(s, "not checked") {
		t.Errorf("at start, want what is missing without the skipped check:\n%s", s)
	}
	p.keys("D")
	p.waitFor(5*time.Second, "the summary", func(m *Model) bool {
		msg, failure := m.Message()
		return !failure && msg == "Nothing is missing; 1 check skipped"
	})
	if s := p.screen(); !strings.Contains(s, "- Automation: not checked: there is no GUI session here") {
		t.Errorf("D doesn't say why the check was skipped:\n%s", s)
	}
}

// TestSkippedCheckBesideANotice: when an agent can't run, a check that was
// skipped still waits for D, which lists both, each with its own mark.
func TestSkippedCheckBesideANotice(t *testing.T) {
	skipped := core.Check{Name: "Automation", Status: core.CheckSkipped, Detail: "not checked: there is no GUI session here"}
	d := &fakeDoctor{results: [][]core.Check{append([]core.Check{skipped}, codexLoggedOut...)}}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run}, 160, 48)
	if s := p.screen(); !strings.Contains(s, "! Codex login: Codex is not logged in") || strings.Contains(s, "not checked") {
		t.Errorf("at start, want the notice without the skipped check:\n%s", s)
	}
	p.keys("D")
	p.waitFor(5*time.Second, "the summary", func(m *Model) bool {
		msg, failure := m.Message()
		return !failure && msg == someAgentsText+"; the fixes are above the projects"
	})
	s := p.screen()
	for _, want := range []string{someAgentsText + ":", "! Codex login: Codex is not logged in", "- Automation: not checked: there is no GUI session here"} {
		if !strings.Contains(s, want) {
			t.Errorf("D doesn't show %q:\n%s", want, s)
		}
	}
}

func TestDoctorGetsTheConfig(t *testing.T) {
	d := &fakeDoctor{results: [][]core.Check{allOK}}
	startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run})
	d.mu.Lock()
	defer d.mu.Unlock()
	if len(d.cfgs) != 1 || d.cfgs[0] == nil || d.cfgs[0].Projects[0].Name != "api" {
		t.Errorf("the checks got configs %v, want the loaded one", d.cfgs)
	}
}

func TestWarningsAloneShowNoPanel(t *testing.T) {
	checks := []core.Check{{Name: "Claude Code login", Status: core.CheckWarning, Detail: "couldn't tell"}}
	d := &fakeDoctor{results: [][]core.Check{checks}}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run})
	if s := p.screen(); strings.Contains(s, "missing something") {
		t.Errorf("a warning alone shows the panel:\n%s", s)
	}
}

// TestAgentsThatCantRunShowAtStart: an agent that is missing or logged out
// shows above the projects at start, with its fix, as a notice while another
// agent can run (FR-032); other warnings stay quiet until D asks.
func TestAgentsThatCantRunShowAtStart(t *testing.T) {
	quiet := core.Check{Name: "GitHub CLI", Status: core.CheckWarning, Detail: "did not answer in time"}
	const title = "Focus works, but not with every agent"
	for _, tc := range []struct {
		name   string
		checks []core.Check
		want   []string
	}{
		{"missing", codexMissing, []string{"! Codex: Codex is not installed", "fix: Install Codex 0.124 or later"}},
		{"logged out", codexLoggedOut, []string{"! Codex login: Codex is not logged in", "fix: Run `codex login`"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := &fakeDoctor{results: [][]core.Check{append([]core.Check{quiet}, tc.checks...)}}
			p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run}, 160, 30)
			s := p.screen()
			for _, want := range append(tc.want, title+":", "api  1 repo") {
				if !strings.Contains(s, want) {
					t.Errorf("the start doesn't show %q:\n%s", want, s)
				}
			}
			for _, not := range []string{"missing something", "did not answer in time"} {
				if strings.Contains(s, not) {
					t.Errorf("the start shows %q:\n%s", not, s)
				}
			}
			p.keys("D")
			p.waitFor(5*time.Second, "the checks asked for", func(m *Model) bool {
				msg, failure := m.Message()
				return !failure && strings.HasPrefix(msg, title) && strings.Contains(stripRender(m), "did not answer in time")
			})
		})
	}
	t.Run("no agent ready", func(t *testing.T) {
		checks := []core.Check{
			{Name: "Claude Code login", Status: core.CheckMissing, Detail: "Claude Code is not logged in", Fix: "Run `claude` once and log in"},
			{Name: "Codex", Status: core.CheckMissing, Detail: "Codex is not installed", Fix: "Install Codex"},
		}
		d := &fakeDoctor{results: [][]core.Check{checks}}
		p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run}, 160, 30)
		s := p.screen()
		for _, want := range []string{"Focus is missing something it needs:", "✗ Claude Code login", "✗ Codex: Codex is not installed", "fix: Install Codex"} {
			if !strings.Contains(s, want) {
				t.Errorf("the start doesn't show %q:\n%s", want, s)
			}
		}
	})
}

// TestCheckingAgainKeepsTheTrustStep: after Codex's hooks are added, D shows
// that they still have to be trusted, rather than that everything is in place.
func TestCheckingAgainKeepsTheTrustStep(t *testing.T) {
	const trust = "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries."
	untrusted := append([]core.Check{{Name: "Codex hook trust", Status: core.CheckWarning,
		Detail: "unknown until a Codex session started by Focus sends a hook event", Fix: trust}}, allOK...)
	patch, file := hooksPatch(t)
	d := &fakeDoctor{results: [][]core.Check{untrusted}}
	p, v := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
		HookOffers: offersOf(core.HookOffer{Label: "Codex", Patch: patch, TrustStep: trust})}, 160, 48)
	if s := p.screen(); strings.Contains(s, "Codex hook trust") {
		t.Fatalf("the warning shows though nobody asked for the checks:\n%s", s)
	}
	p.keys("H")
	p.waitFor(5*time.Second, "the question", func(m *Model) bool { return m.Mode() == Insert })
	p.typeText("y")
	p.keys("enter")
	p.waitFor(5*time.Second, "the trust step, and the checks after the install", func(m *Model) bool {
		s := stripRender(m)
		return showsUnwrapped(s, "Added Focus's hooks to "+file) && showsUnwrapped(s, trust) && d.runs() == 2 && !v.checking
	})

	const summary = "Nothing is missing; 1 warning to look at"
	p.keys("D")
	p.waitFor(5*time.Second, "the checks' summary", func(m *Model) bool {
		msg, failure := m.Message()
		return !failure && msg == summary
	})
	s := p.screen()
	for _, want := range []string{summary + ":", "Codex hook trust: unknown until", "fix: " + trust} {
		if !showsUnwrapped(s, want) {
			t.Errorf("the checks asked for don't show %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "missing something") || showsUnwrapped(s, "Added Focus's hooks") {
		t.Errorf("the panel says something is missing, or the install's notes stayed:\n%s", s)
	}

	// Once a hook event is seen, everything is in place.
	d.mu.Lock()
	d.results = [][]core.Check{allOK}
	d.mu.Unlock()
	p.keys("D")
	p.waitFor(5*time.Second, "everything in place", func(m *Model) bool {
		msg, _ := m.Message()
		return msg == "Everything Focus needs is in place" && !strings.Contains(stripRender(m), "Codex hook trust")
	})
}

// TestWarningsAskedForGoAway: opening a project, or adding the hooks again,
// puts away the warnings that D showed.
func TestWarningsAskedForGoAway(t *testing.T) {
	for key, name := range map[string]string{"enter": "opening a project", "H": "adding hooks"} {
		t.Run(name, func(t *testing.T) {
			checks := []core.Check{{Name: "Claude Code login", Status: core.CheckWarning, Detail: "couldn't tell"}}
			d := &fakeDoctor{results: [][]core.Check{checks}}
			patch, _ := hooksPatch(t)
			p, v := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
				HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch})})
			p.keys("D")
			p.waitFor(5*time.Second, "the warning", func(m *Model) bool {
				return strings.Contains(stripRender(m), "Claude Code login: couldn't tell")
			})
			p.keys(key)
			p.waitFor(5*time.Second, "the warning to go", func(*Model) bool { return len(v.problems()) == 0 })
		})
	}
}

// offersOf returns a HookOffers that gives these.
func offersOf(offers ...core.HookOffer) func() ([]core.HookOffer, error) {
	return func() ([]core.HookOffer, error) { return offers, nil }
}

// hooksPatch is a patch that writes a new settings file.
func hooksPatch(t *testing.T) (agent.SettingsPatch, string) {
	file := filepath.Join(t.TempDir(), "settings.json")
	return agent.SettingsPatch{File: file, After: []byte("{\"hooks\": {}}\n"),
		Summary: "Focus adds its hooks to " + file + ":\n  - Stop: run focus hook claude"}, file
}

func TestHooksInstallAsksThenWrites(t *testing.T) {
	patch, file := hooksPatch(t)
	d := &fakeDoctor{results: [][]core.Check{twoMissing, allOK}}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
		HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch})})
	s := p.screen()
	if !strings.Contains(s, "or press H to add them now") || !strings.Contains(s, "H add hooks") {
		t.Fatalf("the missing hooks don't offer H:\n%s", s)
	}
	p.keys("H")
	p.waitFor(5*time.Second, "the question", func(m *Model) bool { return m.Mode() == Insert })
	s = p.screen()
	for _, want := range []string{"Focus adds its hooks to", "- Stop: run focus hook claude", "Add Focus's hooks to Claude Code? [y/N]"} {
		if !strings.Contains(s, want) {
			t.Errorf("the question's screen doesn't show %q:\n%s", want, s)
		}
	}
	p.typeText("yes")
	p.keys("enter")
	p.waitFor(5*time.Second, "the hooks written and checked again", func(m *Model) bool {
		msg, _ := m.Message()
		return d.runs() == 2 && strings.HasPrefix(msg, "Added Focus's hooks to "+file)
	})
	if got, err := os.ReadFile(file); err != nil || string(got) != string(patch.After) {
		t.Errorf("settings file = %q, %v; want the patch's", got, err)
	}
	if s := p.screen(); strings.Contains(s, "Focus adds its hooks") {
		t.Errorf("the change still shows after the answer:\n%s", s)
	}
}

func TestHooksInstallDeclined(t *testing.T) {
	for _, answer := range [][]string{{"n", "enter"}, {"enter"}, {"esc"}} {
		t.Run(strings.Join(answer, "+"), func(t *testing.T) {
			patch, file := hooksPatch(t)
			d := &fakeDoctor{results: [][]core.Check{twoMissing}}
			p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
				HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch})})
			p.keys("H")
			p.waitFor(5*time.Second, "the question", func(m *Model) bool { return m.Mode() == Insert })
			p.keys(answer...)
			want := core.HookOffer{Label: "Claude Code"}.Declined()
			p.waitFor(5*time.Second, "the decline's message", func(m *Model) bool {
				msg, _ := m.Message()
				return msg == want
			})
			if _, err := os.Stat(file); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("a decline wrote the settings file: %v", err)
			}
			if d.runs() != 1 {
				t.Errorf("a decline ran the checks again")
			}
		})
	}
}

func TestHooksInstallBadSettings(t *testing.T) {
	patch := agent.SettingsPatch{File: "/x/settings.json", Err: errors.New("/x/settings.json is not valid JSON")}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1),
		HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch})})
	p.keys("H")
	p.waitFor(5*time.Second, "the error", func(m *Model) bool {
		msg, failure := m.Message()
		return failure && msg == "/x/settings.json is not valid JSON. Focus left /x/settings.json as it is. Fix it, then run focus hooks install again."
	})
	p.look(func(m *Model) {
		if m.Mode() != Normal {
			t.Error("Focus asked about a patch it couldn't work out")
		}
	})
}

// TestHooksInstallErrorWithNoFile checks the message when no change could be
// worked out for any agent, as when Focus can't find its own binary: it names
// no file.
func TestHooksInstallErrorWithNoFile(t *testing.T) {
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1),
		HookOffers: func() ([]core.HookOffer, error) { return nil, errors.New("can't tell where this focus binary is") }})
	p.keys("H")
	p.waitFor(5*time.Second, "the error", func(m *Model) bool {
		msg, failure := m.Message()
		return failure && msg == "can't tell where this focus binary is. Focus changed nothing."
	})
}

func TestHooksAlreadyInstalled(t *testing.T) {
	patch := agent.SettingsPatch{File: "/x/settings.json", Before: []byte("{}"), After: []byte("{}"),
		Summary: "Focus's hooks are already in /x/settings.json. Nothing to change."}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1),
		HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch})})
	p.keys("H")
	p.waitFor(5*time.Second, "the message", func(m *Model) bool {
		msg, _ := m.Message()
		return msg == patch.Summary
	})
}

// TestHooksInstallOffersBothAgents: H shows and asks for each agent's change
// in turn, and writes only what the developer accepts.
func TestHooksInstallOffersBothAgents(t *testing.T) {
	const trust = "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries."
	for _, tc := range []struct {
		name          string
		claude, codex string // the answers; "esc" stops the install
		wrote         [2]bool
	}{
		{"both", "y", "y", [2]bool{true, true}},
		{"Claude Code only", "y", "n", [2]bool{true, false}},
		{"Codex only", "n", "y", [2]bool{false, true}},
		{"stopped at the second", "y", "esc", [2]bool{false, false}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var files [2]string
			var offers []core.HookOffer
			for i, o := range []core.HookOffer{{Label: "Claude Code"}, {Label: "Codex", TrustStep: trust}} {
				o.Patch, files[i] = hooksPatch(t)
				o.Patch.Summary = "The change to " + o.Label
				offers = append(offers, o)
			}
			d := &fakeDoctor{results: [][]core.Check{twoMissing}}
			p, v := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Doctor: d.run,
				HookOffers: offersOf(offers...)}, 160, 48)
			p.keys("H")
			for i, answer := range []string{tc.claude, tc.codex} {
				o := offers[i]
				p.waitFor(5*time.Second, "the question about "+o.Label, func(m *Model) bool {
					s := stripRender(m)
					return m.Mode() == Insert && strings.Contains(s, o.Patch.Summary) && strings.Contains(s, "Add Focus's hooks to "+o.Label+"? [y/N]")
				})
				if answer == "esc" {
					p.keys("esc")
				} else {
					p.typeText(answer)
					p.keys("enter")
				}
			}
			p.waitFor(5*time.Second, "how it went", func(m *Model) bool {
				s := stripRender(m)
				for i, o := range offers {
					want := "Focus's hooks were not added to " + o.Label
					if tc.wrote[i] {
						want = "Added Focus's hooks to " + files[i]
					}
					if !showsUnwrapped(s, want) {
						return false
					}
				}
				return m.Mode() == Normal
			})
			if got := showsUnwrapped(p.screen(), trust); got != tc.wrote[1] {
				t.Errorf("the trust step shows = %v, want %v:\n%s", got, tc.wrote[1], p.screen())
			}
			for i, file := range files {
				if _, err := os.Stat(file); (err == nil) != tc.wrote[i] {
					t.Errorf("%s: written = %v, want %v", offers[i].Label, err == nil, tc.wrote[i])
				}
			}
			// Checking again clears how it went, once the checks that follow an
			// install are done: D does nothing while they run.
			runs := 1
			if tc.wrote[0] || tc.wrote[1] {
				runs = 2
			}
			p.waitFor(5*time.Second, "the checks after the install", func(*Model) bool { return d.runs() == runs && !v.checking })
			p.keys("D")
			p.waitFor(5*time.Second, "the notes to go", func(m *Model) bool {
				return !showsUnwrapped(stripRender(m), "Focus's hooks to "+files[0]) && !showsUnwrapped(stripRender(m), "were not added to Claude Code")
			})
		})
	}
}

// TestHooksInstallNamesAnAgentNotInstalled: an agent that isn't there is
// named, and not asked about.
func TestHooksInstallNamesAnAgentNotInstalled(t *testing.T) {
	patch, file := hooksPatch(t)
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1),
		HookOffers: offersOf(core.HookOffer{Label: "Claude Code", Patch: patch}, core.HookOffer{Label: "Codex", NotInstalled: true})}, 160, 48)
	p.keys("H")
	p.waitFor(5*time.Second, "the question", func(m *Model) bool { return m.Mode() == Insert })
	p.typeText("y")
	p.keys("enter")
	p.waitFor(5*time.Second, "how it went", func(m *Model) bool {
		s := stripRender(m)
		return showsUnwrapped(s, "Added Focus's hooks to "+file) && showsUnwrapped(s, "Codex isn't installed, so Focus skipped its hooks.")
	})
}

// TestHooksInstallKeepsOffTyping: the agents are found while the developer
// starts a search, which the question doesn't take over.
func TestHooksInstallKeepsOffTyping(t *testing.T) {
	patch, _ := hooksPatch(t)
	found := make(chan struct{})
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1),
		HookOffers: func() ([]core.HookOffer, error) {
			<-found
			return []core.HookOffer{{Label: "Claude Code", Patch: patch}}, nil
		}})
	p.keys("H", "/")
	p.typeText("ap")
	close(found)
	p.waitFor(5*time.Second, "the hint to press H again", func(m *Model) bool {
		msg, _ := m.Message()
		return strings.HasPrefix(msg, "Press H in the Projects view")
	})
	p.look(func(m *Model) {
		if m.Mode() != Insert || m.input.ti.Value() != "ap" {
			t.Error("the hooks question took over the search")
		}
	})
}

// gitRepo makes a git repository with an origin on GitHub, for a project
// that loads.
func gitRepo(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "app")
	for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", "git@github.com:acme/app.git"}} {
		if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	return dir
}

// unwrapped is the screen's text with the pane borders and all whitespace
// taken out, so a sentence holding a temporary path can be found however
// the path's length made the view wrap it.
func unwrapped(screen string) string {
	return strings.Map(func(r rune) rune {
		if strings.ContainsRune("│ \t\n", r) {
			return -1
		}
		return r
	}, screen)
}

// showsUnwrapped reports whether screen shows want, wrapped or not.
func showsUnwrapped(screen, want string) bool {
	return strings.Contains(unwrapped(screen), unwrapped(want))
}

// editorScript writes a script that appends text to the file it is given,
// for $EDITOR.
func editorScript(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	block := filepath.Join(dir, "block.toml")
	if err := os.WriteFile(block, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(dir, "editor")
	body := "#!/bin/sh\ncat '" + block + "' >> \"$1\"\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

// TestEditConfigAddsAProject: with no projects, e creates config.toml with
// the commented example, opens it in $EDITOR, and the project the editor
// added shows once it exits (US12.3, US12.4).
func TestEditConfigAddsAProject(t *testing.T) {
	repo := gitRepo(t)
	t.Setenv("EDITOR", editorScript(t, "\n[[project]]\nname = \"app\"\ntracker = { kind = \"github\" }\nrepos = [{ path = \""+repo+"\" }]\n"))
	dir := filepath.Join(t.TempDir(), "Focus")
	st := newStore(t)
	if err := st.ReplaceTickets(ctx, "app", []store.Ticket{{Repo: "acme/app", Number: 1}, {Repo: "acme/app", Number: 2}}, tNow); err != nil {
		t.Fatal(err)
	}
	p, v := startProjects(t, st, ProjectsOptions{Dir: dir, Getenv: os.Getenv}, 120, 30)
	if s := p.screen(); !showsUnwrapped(s, "No projects yet. Add one to "+filepath.Join(dir, "config.toml")) {
		t.Fatalf("the no-projects screen is missing:\n%s", s)
	}
	p.keys("e")
	p.waitFor(10*time.Second, "the project the editor added", func(*Model) bool { return v.list.Len() == 1 })
	s := p.screen()
	if !strings.Contains(s, "app  1 repo") || !strings.Contains(s, "Backlog 2") {
		t.Errorf("the new project doesn't show with its counts:\n%s", s)
	}
	if strings.Contains(s, "No projects yet") {
		t.Errorf("the no-projects screen still shows:\n%s", s)
	}
	got, err := os.ReadFile(filepath.Join(dir, "config.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(got), config.Example) {
		t.Errorf("config.toml doesn't start with the commented example:\n%s", got)
	}
}

// TestEditConfigKeepsAFile: an existing config.toml is opened as it is.
func TestEditConfigKeepsAFile(t *testing.T) {
	t.Setenv("EDITOR", editorScript(t, "# edited\n"))
	dir := t.TempDir()
	file := filepath.Join(dir, "config.toml")
	if err := os.WriteFile(file, []byte("# mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: dir, Getenv: os.Getenv})
	p.keys("e")
	p.waitFor(10*time.Second, "the editor to run", func(*Model) bool {
		got, _ := os.ReadFile(file)
		return string(got) == "# mine\n# edited\n"
	})
}

// TestEditConfigError: a config the editor broke shows its problems, not a
// blank view.
func TestEditConfigError(t *testing.T) {
	t.Setenv("EDITOR", editorScript(t, "\n[[project]]\nname = \"app\"\nrepos = [{ path = \"/nowhere/app\" }]\n"))
	dir := t.TempDir()
	p, v := startProjects(t, newStore(t), ProjectsOptions{Dir: dir, Getenv: os.Getenv}, 120, 30)
	p.keys("e")
	p.waitFor(10*time.Second, "the config's problems", func(*Model) bool { return v.cfgErr != nil })
	s := p.screen()
	for _, want := range []string{
		"Focus can't show your projects: " + filepath.Join(dir, "config.toml") + " has problems.",
		`✗ project "app": the project has no tracker`,
		`✗ project "app": repo /nowhere/app does not exist`,
		"fix: fix the path, or clone the repository there",
		"Press e to fix it in your editor",
	} {
		if !showsUnwrapped(s, want) {
			t.Errorf("the screen doesn't show %q:\n%s", want, s)
		}
	}
	if !strings.Contains(p.screen(), "e edit config") {
		t.Errorf("the hints don't offer e")
	}
}

// TestEditorFailure: an editor that fails says so, and the config is read
// again anyway.
func TestEditorFailure(t *testing.T) {
	dir := t.TempDir()
	script := filepath.Join(dir, "editor")
	if err := os.WriteFile(script, []byte("#!/bin/sh\nexit 3\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("EDITOR", script)
	p, _ := startProjects(t, newStore(t), ProjectsOptions{Dir: dir, Getenv: os.Getenv})
	p.keys("e")
	p.waitFor(10*time.Second, "the failure", func(m *Model) bool {
		msg, failure := m.Message()
		return failure && msg == "The editor didn't exit cleanly: exit status 3"
	})
}

func TestEnsureConfig(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", "config.toml")
	if err := ensureConfig(file); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != config.Example {
		t.Errorf("a new config.toml = %q, want the example", got)
	}
	if err := os.WriteFile(file, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := ensureConfig(file); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "x" {
		t.Errorf("ensureConfig wrote over a file: %q", got)
	}
}

func TestEditorChoice(t *testing.T) {
	bin := nvimDir(t)
	t.Setenv("PATH", bin)
	env := func(k string) string {
		if k == "EDITOR" {
			return "vim"
		}
		return ""
	}
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), Getenv: env})
	if got := v.editorName(); got != "vim" {
		t.Errorf("with no config: editor %q, want $EDITOR, vim", got)
	}
	v.cfg = &config.Config{Defaults: config.Defaults{Editor: "/usr/local/bin/hx"}}
	if got := v.editorName(); got != "hx" {
		t.Errorf("with the config's editor: %q, want hx", got)
	}
	v = NewProjectsView(ProjectsOptions{Dir: t.TempDir(), Getenv: func(string) string { return "" }})
	if got := v.editorName(); got != "nvim" {
		t.Errorf("with nothing set: %q, want nvim", got)
	}
	// On a Mac without Neovim, e opens the vim it comes with.
	if err := os.Rename(filepath.Join(bin, "nvim"), filepath.Join(bin, "vim")); err != nil {
		t.Fatal(err)
	}
	if got := v.editorName(); got != "vim" {
		t.Errorf("with nothing set and no nvim: %q, want vim", got)
	}
}

// TestClickBelowThePanel: a click selects the row under it, below the
// doctor panel.
func TestClickBelowThePanel(t *testing.T) {
	d := &fakeDoctor{results: [][]core.Check{twoMissing}}
	p, v := startProjects(t, newStore(t), ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1, "web", 1, "docs", 1), Doctor: d.run}, 160, 40)
	lines := strings.Split(p.screen(), "\n")
	y := -1
	for i, l := range lines {
		if strings.Contains(l, "web  1 repo") {
			y = i
		}
	}
	if y < 0 {
		t.Fatalf("no web row:\n%s", strings.Join(lines, "\n"))
	}
	p.tm.Send(tea.MouseClickMsg{X: 5, Y: y, Button: tea.MouseLeft})
	if got := selected(p, v.list); got != 1 {
		t.Errorf("click on web's line %d: selected row %d, want 1", y, got)
	}
}

func stripRender(m *Model) string { return stripANSI(m.Render()) }

func stripANSI(s string) string { return ansi.Strip(s) }
