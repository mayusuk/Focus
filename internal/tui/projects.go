package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/editor"
	"github.com/mayusuk/focus/internal/store"
)

// DoctorTimeout bounds one run of the checks from the Projects view.
const DoctorTimeout = time.Minute

// ProjectsOptions configures the Projects view.
type ProjectsOptions struct {
	// Dir is the data directory, which holds config.toml.
	Dir string
	// LoadConfig loads the config from Dir; config.Load when nil.
	LoadConfig func(dir string) (*config.Config, error)
	// Doctor runs focus doctor's checks for the config as it loaded, or
	// for why it didn't (cfgErr); nil runs none.
	Doctor func(ctx context.Context, cfg *config.Config, cfgErr error) ([]core.Check, error)
	// HooksPatch works out the change that adds Focus's hooks, as focus
	// hooks install does; nil offers no install.
	HooksPatch func() agent.SettingsPatch
	// Getenv reads $EDITOR when the config doesn't load; os.Getenv when nil.
	Getenv func(string) string
	// Now is the clock, for a stale backlog's age; time.Now when nil.
	Now func() time.Time
}

// ProjectsView is the Projects view (spec.md, Views): every configured
// project with its counts (FR-002); above them, what focus doctor finds
// missing (FR-043); and, with no projects or a config that doesn't load,
// what to do next, with the config file a key away in the editor (FR-045,
// US12.3, US12.4). Outside sessions ("Other sessions") are Phase 4's.
type ProjectsView struct {
	opts  ProjectsOptions
	list  *List
	panes []*Pane

	// What the view knows, changed only on the UI goroutine.
	cfgRead bool
	cfg     *config.Config
	cfgErr  error
	// checks are the last run's; checking is set while one runs, and
	// asked when the developer asked for it, so its outcome is told.
	checks   []core.Check
	checking bool
	asked    bool
	data     projectsData
	// hooks is the hooks change waiting for the developer's answer.
	hooks *agent.SettingsPatch
}

// projectsData is what Load reads from the store.
type projectsData struct {
	totals    core.Totals
	refreshes map[string]store.Refresh
}

// NewProjectsView returns the Projects view.
func NewProjectsView(opts ProjectsOptions) *ProjectsView {
	if opts.LoadConfig == nil {
		opts.LoadConfig = config.Load
	}
	if opts.Getenv == nil {
		opts.Getenv = os.Getenv
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	v := &ProjectsView{opts: opts, list: &List{Empty: "Reading the config…"}}
	v.panes = []*Pane{{Pages: []*Page{{Title: "Projects", List: v.list, Above: v.above}}}}
	return v
}

// Views returns the router's views: the Projects view first, then the
// Project view, then the Diff view; a nil Diff view takes the one the
// shell ships.
func Views(projects *ProjectsView, project *ProjectView, diff *DiffView) []View {
	out := []View{projects, project}
	if diff != nil {
		return append(out, diff)
	}
	for _, v := range PlaceholderViews() {
		if v.ID() == Diff {
			out = append(out, v)
		}
	}
	return out
}

func (v *ProjectsView) ID() ViewID     { return Projects }
func (v *ProjectsView) Title() string  { return "Projects" }
func (v *ProjectsView) Panes() []*Pane { return v.panes }

// ConfigFile is config.toml's path.
func (v *ProjectsView) ConfigFile() string { return config.Paths{Dir: v.opts.Dir}.Config() }

// List returns the projects' list.
func (v *ProjectsView) List() *List { return v.list }

// Actions are the view's own: open a project, edit the config, check
// again, and add the hooks.
func (v *ProjectsView) Actions() []Action {
	in := []ViewID{Projects}
	return []Action{
		{Name: "open-project", Views: in, Keys: []string{"enter"}, Hint: "open", Run: v.openProject},
		{Name: "edit-config", Views: in, Keys: []string{"e"}, Hint: "edit config", Run: v.editConfig},
		{Name: "doctor", Views: in, Keys: []string{"D"}, Hint: "check again", Run: v.runDoctor},
		{Name: "hooks-install", Views: in, Keys: []string{"H"}, Hint: "add hooks", Run: v.installHooks},
	}
}

// Hints puts first what the developer most likely needs next.
func (v *ProjectsView) Hints() []string {
	var hints []string
	if v.hooksMissing() {
		hints = append(hints, "hooks-install")
	}
	if v.cfgErr != nil || (v.cfgRead && len(v.projects()) == 0) {
		return append(hints, "edit-config", "doctor", "command-line", "quit")
	}
	return append(hints, "open-project", "jump-next-blocked", "down", "up", "edit-config", "doctor", "search", "command-line", "quit")
}

// Load reads the counts and every project's backlog freshness.
func (v *ProjectsView) Load(ctx context.Context, st *store.Store) (any, error) {
	totals, err := core.Counts(ctx, st)
	if err != nil {
		return nil, err
	}
	refreshes, err := st.Refreshes(ctx)
	if err != nil {
		return nil, err
	}
	d := projectsData{totals: totals, refreshes: map[string]store.Refresh{}}
	for _, r := range refreshes {
		d.refreshes[r.Project] = r
	}
	return d, nil
}

// Show takes in what Load read.
func (v *ProjectsView) Show(data any) {
	if d, ok := data.(projectsData); ok {
		v.data = d
		v.setRows()
	}
}

// Start loads the config, then runs the checks (FR-043: on first run).
func (v *ProjectsView) Start(m *Model) tea.Cmd { return v.loadConfig(true) }

// The view's own messages.
type (
	configRead struct {
		cfg *config.Config
		err error
		// doctor asks for the checks once the config is read.
		doctor bool
	}
	doctorDone struct {
		checks []core.Check
		err    error
	}
	editorDone  struct{ err error }
	hooksWorked struct{ patch agent.SettingsPatch }
	hooksDone   struct {
		patch  agent.SettingsPatch
		backup string
		err    error
	}
)

// Receive takes what the view's commands found.
func (v *ProjectsView) Receive(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case configRead:
		v.cfgRead, v.cfg, v.cfgErr = true, msg.cfg, msg.err
		v.setRows()
		if msg.doctor && v.opts.Doctor != nil {
			v.checking = true
			return v.doctor(msg.cfg, msg.err)
		}
	case doctorDone:
		v.checking = false
		if msg.err != nil {
			m.Fail("Couldn't finish the checks: " + msg.err.Error())
			v.asked = false
			return nil
		}
		v.checks = msg.checks
		if v.asked {
			v.asked = false
			n := 0
			for _, c := range v.problems() {
				if c.Status == core.CheckMissing {
					n++
				}
			}
			if n > 0 {
				m.Fail(fmt.Sprintf("Focus is missing %s; the fixes are above the projects", plural(n, "thing")))
			} else {
				m.Inform("Everything Focus needs is in place")
			}
		}
	case editorDone:
		if msg.err != nil {
			m.Fail("The editor didn't exit cleanly: " + msg.err.Error())
		}
		// Whatever the editor did, show the config as it is now (US12.4).
		return tea.Batch(v.loadConfig(false), m.Reload())
	case hooksWorked:
		return v.askHooks(m, msg.patch)
	case hooksDone:
		if msg.err != nil {
			m.Fail(msg.err.Error())
			return nil
		}
		text := fmt.Sprintf("Added Focus's hooks to %s. focus hooks remove takes them out.", msg.patch.File)
		if msg.backup != "" {
			text += " The file as it was is in " + msg.backup + "."
		}
		m.Inform(text)
		return v.loadConfig(true)
	}
	return nil
}

// loadConfig reads the config off the UI goroutine, then runs the checks
// when doctor is set.
func (v *ProjectsView) loadConfig(doctor bool) tea.Cmd {
	load, dir := v.opts.LoadConfig, v.opts.Dir
	return func() tea.Msg {
		cfg, err := load(dir)
		return configRead{cfg: cfg, err: err, doctor: doctor}
	}
}

func (v *ProjectsView) doctor(cfg *config.Config, cfgErr error) tea.Cmd {
	run := v.opts.Doctor
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), DoctorTimeout)
		defer cancel()
		checks, err := run(ctx, cfg, cfgErr)
		return doctorDone{checks: checks, err: err}
	}
}

// projects are the configured projects, none while the config doesn't
// load.
func (v *ProjectsView) projects() []config.Project {
	if v.cfg == nil || v.cfgErr != nil {
		return nil
	}
	return v.cfg.Projects
}

// setRows rebuilds the list from the config and the store's counts: one
// row per configured project, in the config's order.
func (v *ProjectsView) setRows() {
	var rows []Row
	for _, p := range v.projects() {
		r := projectRow{name: p.Name, repos: len(p.Repos), count: v.data.totals.Project(p.Name), now: v.opts.Now}
		r.refresh, r.fetched = v.data.refreshes[p.Name]
		rows = append(rows, r)
	}
	v.list.SetRows(rows)
	switch {
	case !v.cfgRead:
		v.list.Empty = "Reading the config…"
	default:
		// The panel above says what to do.
		v.list.Empty = ""
	}
}

// problems are the checks the panel lists: every one that isn't ok, but
// the config's, which the view shows itself. They show only when one of
// them is missing.
func (v *ProjectsView) problems() []core.Check {
	var out []core.Check
	missing := false
	for _, c := range v.checks {
		if c.Name == core.CheckConfig || c.Status == core.CheckOK {
			continue
		}
		out = append(out, c)
		missing = missing || c.Status == core.CheckMissing
	}
	if !missing {
		return nil
	}
	return out
}

// hooksMissing reports whether the checks found an agent's hooks missing,
// and the view can add them.
func (v *ProjectsView) hooksMissing() bool {
	if v.opts.HooksPatch == nil {
		return false
	}
	for _, c := range v.checks {
		if strings.HasSuffix(c.Name, core.CheckHooksSuffix) && c.Status == core.CheckMissing {
			return true
		}
	}
	return false
}

// openProject opens the selected project's Project view.
func (v *ProjectsView) openProject(m *Model) tea.Cmd {
	r, ok := v.list.Selected()
	if !ok {
		m.Inform("There is no project to open yet: press e to add one")
		return nil
	}
	name := r.(projectRow).name
	if pv, ok := m.ViewNamed(Project); ok {
		if s, ok := pv.(ProjectShower); ok {
			s.ShowProject(name)
		}
	}
	return m.Open(Project)
}

// editConfig opens config.toml in the developer's editor, writing the
// commented example first when there is no file (US12.3). Bubble Tea is
// suspended while the editor runs, and Focus doesn't count as in front
// (Model.RunEditor); the config is read again when it exits.
func (v *ProjectsView) editConfig(m *Model) tea.Cmd {
	file := v.ConfigFile()
	if err := ensureConfig(file); err != nil {
		m.Fail("Couldn't create " + file + ": " + err.Error())
		return nil
	}
	return m.RunEditor(v.editor().Cmd(file, 0, false), func(err error) tea.Msg {
		return editorDone{err: err}
	})
}

// editor is the config's editor, which falls back to $EDITOR and then
// nvim, or those two when the config doesn't load.
func (v *ProjectsView) editor() editor.Editor {
	configured := ""
	if v.cfg != nil {
		configured = v.cfg.Defaults.Editor
	}
	return editor.New(editor.Resolve(configured, v.opts.Getenv))
}

// ensureConfig writes config.Example to file when there is no file yet.
func ensureConfig(file string) error {
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		return err
	}
	f, err := os.OpenFile(file, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if errors.Is(err, fs.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if _, err := f.WriteString(config.Example); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// runDoctor runs the checks again, with the config read afresh.
func (v *ProjectsView) runDoctor(m *Model) tea.Cmd {
	if v.opts.Doctor == nil {
		m.Inform("There are no checks to run")
		return nil
	}
	if v.checking {
		m.Inform("Already checking")
		return nil
	}
	v.checking, v.asked = true, true
	m.Inform("Checking what Focus needs…")
	return v.loadConfig(true)
}

// installHooks works out the hooks change, then shows it and asks, as
// focus hooks install does (FR-044).
func (v *ProjectsView) installHooks(m *Model) tea.Cmd {
	work := v.opts.HooksPatch
	if work == nil {
		m.Inform("Run focus hooks install to add Focus's hooks")
		return nil
	}
	return func() tea.Msg { return hooksWorked{patch: work()} }
}

// askHooks shows the change in the panel and asks on the input line. Only
// y or yes is a yes; anything else, or Esc, declines.
func (v *ProjectsView) askHooks(m *Model, p agent.SettingsPatch) tea.Cmd {
	if p.Err != nil {
		// With no file, as when Focus can't find its own binary, there is
		// no file to name.
		if p.File == "" {
			m.Fail(fmt.Sprintf("%v. Focus changed nothing.", p.Err))
		} else {
			m.Fail(fmt.Sprintf("%v. Focus left %s as it is.", p.Err, p.File))
		}
		return nil
	}
	if !p.Changed() {
		m.Inform(p.Summary)
		return v.loadConfig(true)
	}
	v.hooks = &p
	decline := func(m *Model) {
		v.hooks = nil
		m.Fail(core.HooksDeclined)
	}
	return m.StartInput(Prompt{
		Label: "Add Focus's hooks? [y/N] ",
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "y", "yes":
			default:
				decline(m)
				return nil
			}
			v.hooks = nil
			return func() tea.Msg {
				backup, err := p.Backup()
				if err != nil {
					return hooksDone{patch: p, err: fmt.Errorf("couldn't save a backup of %s, so Focus left it as it is: %w", p.File, err)}
				}
				if err := p.Write(); err != nil {
					return hooksDone{patch: p, err: fmt.Errorf("couldn't write %s: %w", p.File, err)}
				}
				return hooksDone{patch: p, backup: backup}
			}
		},
		OnCancel: decline,
	})
}

// above draws what sits over the projects: the change waiting for an
// answer, the checks' problems, and the config's state when it has no
// projects to show.
func (v *ProjectsView) above(width, _ int) string {
	var blocks [][]string
	if v.hooks != nil {
		blocks = append(blocks, strings.Split(v.hooks.Summary, "\n"))
	}
	if ps := v.problems(); len(ps) > 0 {
		blocks = append(blocks, v.problemLines(ps, width))
	}
	switch {
	case v.cfgErr != nil:
		blocks = append(blocks, v.configErrorLines(width))
	case v.cfgRead && len(v.projects()) == 0:
		blocks = append(blocks, v.noProjectLines(width))
	}
	if len(blocks) == 0 {
		return ""
	}
	var out []string
	for _, b := range blocks {
		out = append(out, b...)
		out = append(out, "")
	}
	if len(v.projects()) == 0 {
		// Nothing follows: drop the gap the list would have had.
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func (v *ProjectsView) problemLines(ps []core.Check, width int) []string {
	lines := []string{styles.blocked.Render("Focus is missing something it needs:")}
	for _, c := range ps {
		mark := styles.failure.Render("✗")
		if c.Status == core.CheckWarning {
			mark = styles.blocked.Render("!")
		}
		text := c.Name
		if c.Detail != "" {
			text += ": " + c.Detail
		}
		lines = append(lines, wrapItem(mark+" ", text, width)...)
		if c.Fix != "" {
			lines = append(lines, wrapItem("  ", styles.muted.Render("fix: ")+c.Fix, width)...)
		}
		if strings.HasSuffix(c.Name, core.CheckHooksSuffix) && c.Status == core.CheckMissing && v.opts.HooksPatch != nil {
			lines = append(lines, wrapItem("  ", styles.muted.Render("or press ")+"H"+styles.muted.Render(" to add them now"), width)...)
		}
	}
	return lines
}

func (v *ProjectsView) configErrorLines(width int) []string {
	file := v.ConfigFile()
	lines := wrapItem("", styles.failure.Render("Focus can't show your projects: "+file+" has problems."), width)
	var ps config.Problems
	if errors.As(v.cfgErr, &ps) {
		for _, p := range ps {
			fix := p.Fix
			p.Fix, p.File = "", ""
			// Without its file, the problem reads "project "x": message".
			text := strings.TrimPrefix(p.Error(), ": ")
			lines = append(lines, wrapItem(styles.failure.Render("✗")+" ", text, width)...)
			if fix != "" {
				lines = append(lines, wrapItem("  ", styles.muted.Render("fix: ")+fix, width)...)
			}
		}
	} else {
		lines = append(lines, wrapItem(styles.failure.Render("✗")+" ", v.cfgErr.Error(), width)...)
	}
	lines = append(lines, "")
	lines = append(lines, wrapItem("", "Press e to fix it in your editor ("+v.editorName()+"). Focus reads it again when you quit the editor.", width)...)
	return lines
}

func (v *ProjectsView) noProjectLines(width int) []string {
	lines := wrapItem("", "No projects yet. Add one to "+v.ConfigFile()+", such as:", width)
	lines = append(lines, "")
	for _, l := range strings.Split(config.ExampleProject, "\n") {
		lines = append(lines, "  "+l)
	}
	lines = append(lines, "")
	lines = append(lines, wrapItem("", "Press e to open it in your editor ("+v.editorName()+"). Once you save and quit, the project shows here with its counts.", width)...)
	return lines
}

// editorName is the editor's first word, as the developer knows it.
func (v *ProjectsView) editorName() string {
	argv := v.editor().Argv("", 0, false)
	return filepath.Base(argv[0])
}

// wrapItem wraps text in width columns after lead, with the lines after
// the first indented as far as lead.
func wrapItem(lead, text string, width int) []string {
	indent := lipgloss.Width(lead)
	wrapped := lipgloss.Wrap(text, max(width-indent, 10), " ")
	lines := strings.Split(wrapped, "\n")
	for i := range lines {
		if i == 0 {
			lines[i] = lead + lines[i]
		} else {
			lines[i] = strings.Repeat(" ", indent) + lines[i]
		}
	}
	return lines
}

// projectRow is one project in the list: its name and repos, and its
// counts of working, blocked (with failed), ready for review and backlog
// (FR-002).
type projectRow struct {
	name  string
	repos int
	count core.ProjectCount
	// refresh is the backlog's freshness; fetched is false while no fetch
	// has been recorded, so the backlog is still loading.
	refresh store.Refresh
	fetched bool
	// now is the clock, read when the row is drawn, so a stale age keeps
	// moving while the store does not change.
	now func() time.Time
}

func (r projectRow) Key() string  { return r.name }
func (r projectRow) Text() string { return r.name }

// Render draws the name and the counts on one line when they fit, and the
// counts on a second line otherwise; a stale backlog adds a line with its
// error.
func (r projectRow) Render(width int, selected bool) string {
	left := r.name + "  " + styles.muted.Render(plural(r.repos, "repo"))
	right := r.countsText()
	var lines []string
	if gap := width - lipgloss.Width(left) - lipgloss.Width(right); gap >= 2 {
		lines = []string{left + strings.Repeat(" ", gap) + right}
	} else {
		lines = []string{ansi.Truncate(left, width, "…"), "  " + right}
	}
	if r.stale() {
		text := fmt.Sprintf("Backlog refresh failed %s ago: %s", age(r.now().Sub(r.refresh.FailedAt)), r.refresh.Error)
		lines = append(lines, "  "+styles.muted.Render(ansi.Truncate(text, max(width-2, 0), "…")))
	}
	return strings.Join(lines, "\n")
}

func (r projectRow) stale() bool { return r.fetched && r.refresh.Error != "" }

// countsText is "Working 1 · Blocked 3 (1 failed) · Review 2 · Backlog 4",
// each count lit when it needs the developer.
func (r projectRow) countsText() string {
	c := r.count
	working := styles.muted
	if c.Working > 0 {
		working = styles.working
	}
	blocked := styles.muted
	if c.Blocked > 0 {
		blocked = styles.blocked
	}
	review := styles.muted
	if c.Review > 0 {
		review = styles.review
	}
	sep := styles.muted.Render(" · ")
	return working.Render(fmt.Sprintf("Working %d", c.Working)) + sep +
		blocked.Render(c.BlockedText()) + sep +
		review.Render(fmt.Sprintf("Review %d", c.Review)) + sep +
		r.backlogText()
}

// backlogText is the backlog count, "loading" before the first fetch, and
// "stale" with the failure's age when the last refresh failed.
func (r projectRow) backlogText() string {
	switch {
	case !r.fetched:
		return styles.muted.Render("Backlog loading")
	case r.stale():
		n := fmt.Sprint(r.count.Backlog)
		if r.refresh.FetchedAt.IsZero() {
			// No fetch has ever worked, so there is no count to show.
			n = "–"
		}
		return styles.blocked.Render(fmt.Sprintf("Backlog %s (stale %s)", n, age(r.now().Sub(r.refresh.FailedAt))))
	}
	return styles.muted.Render(fmt.Sprintf("Backlog %d", r.count.Backlog))
}

// age is a duration as the views show it: "<1m", "12m", "3h", "2d".
func age(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d/time.Minute))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d/time.Hour))
	}
	return fmt.Sprintf("%dd", int(d/(24*time.Hour)))
}

func plural(n int, word string) string {
	if n == 1 {
		return "1 " + word
	}
	return fmt.Sprintf("%d %ss", n, word)
}
