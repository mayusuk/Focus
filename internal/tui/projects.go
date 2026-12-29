package tui

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/editor"
	"github.com/mayusuk/focus/internal/store"
)

// DoctorTimeout bounds one run of the checks from the Projects view.
const DoctorTimeout = time.Minute

// checkingText is the message when the developer asks for the checks.
const checkingText = "Checking what Focus needs…"

// ProjectsOptions configures the Projects view.
type ProjectsOptions struct {
	// Dir is the data directory, which holds config.toml.
	Dir string
	// LoadConfig loads the config from Dir; config.Load when nil.
	LoadConfig func(dir string) (*config.Config, error)
	// Configured is told the projects of each config that loads, as the view
	// takes it in, so that the poller lists their tickets. It runs on the UI
	// goroutine, so it must not wait. Nil tells nobody.
	Configured func(projects []config.Project)
	// Doctor runs focus doctor's checks for the config as it loaded, or
	// for why it didn't (cfgErr); nil runs none. notice takes a line that the
	// developer should see before a check goes on, such as that macOS may ask
	// for a permission.
	Doctor func(ctx context.Context, cfg *config.Config, cfgErr error, notice func(text string)) ([]core.Check, error)
	// HookOffers works out the changes that add Focus's hooks, an agent
	// each, as focus hooks install does; nil offers no install.
	HookOffers func() ([]core.HookOffer, error)
	// Getenv reads $EDITOR when the config doesn't load; os.Getenv when nil.
	Getenv func(string) string
	// Now is the clock, for a stale backlog's age; time.Now when nil.
	Now func() time.Time
}

// ProjectsView is the Projects view (spec.md, Views): every configured
// project with its counts (FR-002), then the projects that are no longer in
// the config but still have sessions; above them, what focus doctor finds
// missing (FR-043); and, with no projects or a config that doesn't load,
// what to do next, with the config file a key away in the editor (FR-045,
// US12.3, US12.4). Below the projects are the Other sessions: those started
// outside Focus in no configured project, each with its folder (FR-036).
type ProjectsView struct {
	opts  ProjectsOptions
	list  *List
	panes []*Pane
	// keys names the keys in the view's texts.
	keys Keys
	// keymapProblems is why keymap.toml doesn't count, as read at the start.
	keymapProblems config.Problems

	// What the view knows, changed only on the UI goroutine.
	cfgRead bool
	cfg     *config.Config
	cfgErr  error
	// checks are the last run's; checking is set while one runs, and
	// asked when the developer asked for it, so its outcome is told.
	checks   []core.Check
	checking bool
	asked    bool
	// showWarnings lists the checks' warnings, and those skipped, even when
	// nothing is missing: the developer asked for the checks, so they see all
	// that came back, such as the step to trust Codex's hooks. It ends when the
	// developer opens a project or installs the hooks again.
	showWarnings bool
	data         projectsData
	// selectName is the project to select once it has a row (SelectProject).
	selectName string
	// selectKey is one of the Other sessions to select once it has a row, and
	// peekOpen whether the panel is open on them. gone is what became of the one
	// that was selected, for Shown to say.
	selectKey string
	peekOpen  bool
	gone      string
	// hooks is the hooks change waiting for the developer's answer.
	hooks *core.HookOffer
	// hookNotes says how the last hooks install went, a line or more for
	// each agent. It stays above the projects, since the status line has no
	// room for it, until the developer opens a project, checks again or
	// installs again.
	hookNotes []string
}

// projectsData is what Load reads from the store.
type projectsData struct {
	totals    core.Totals
	refreshes map[string]store.Refresh
	// outside are all the sessions started outside Focus.
	outside []store.OutsideSession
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
	v.panes = []*Pane{
		{Weight: 3, Pages: []*Page{{Title: "Projects", List: v.list, Above: v.above}}},
		{Weight: 2, Pages: []*Page{{Title: "Peek", List: &List{}, Above: v.peekAbove}}, Hidden: v.peekHidden},
	}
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

// SetKeys implements KeyNamer.
func (v *ProjectsView) SetKeys(k Keys) { v.keys = k }

// text is a text of the view's, with the keys of the actions it names
// (Keys.Text).
func (v *ProjectsView) text(format string, args ...any) string {
	return v.keys.Text(Projects, format, args...)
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
		{Name: "open-project", Views: in, Keys: []string{"enter"}, Hint: "open", HintNow: v.openHint, Run: v.openProject},
		{Name: "edit-config", Views: in, Keys: []string{"e"}, Hint: "edit config", Run: v.editConfig},
		{Name: "doctor", Views: in, Keys: []string{"D"}, Hint: "check again", HintNow: v.onOther, KeyNow: v.onOther, Run: v.runDoctor},
		{Name: "hooks-install", Views: in, Keys: []string{"H"}, Hint: "add hooks", Run: v.installHooks},
	}
}

// Hints puts first what the developer most likely needs next: the config
// while it has no projects or doesn't load. The keys for panes show only while
// the panel does, since they are refused without it.
func (v *ProjectsView) Hints() []string {
	var hints []string
	if v.hooksMissing() {
		hints = append(hints, "hooks-install")
	}
	move := []string{"down", "up"}
	if !v.peekHidden() {
		move = append(move, "next-pane", "zoom")
	}
	switch noProjects := v.cfgRead && len(v.projects()) == 0; {
	case noProjects && v.list.Len() == 0:
		return append(hints, "edit-config", "doctor", "command-line", "quit")
	case noProjects:
		hints = append(hints, "edit-config", "open-project", "jump-next-blocked", "doctor")
		hints = append(hints, move...)
	default:
		hints = append(hints, "open-project", "jump-next-blocked")
		if v.onOther() != "" {
			// Its key shows the session's diff here.
			hints = append(append(append(hints, "doctor"), move...), "edit-config")
		} else {
			hints = append(append(hints, move...), "edit-config", "doctor")
		}
	}
	return append(hints, "search", "command-line", "quit")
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
	if d.outside, err = st.OutsideSessions(ctx); err != nil {
		return nil, err
	}
	for _, r := range refreshes {
		d.refreshes[r.Project] = r
	}
	return d, nil
}

// Show takes in what Load read.
func (v *ProjectsView) Show(data any) {
	if d, ok := data.(projectsData); ok {
		v.takeIn(func() { v.data = d })
		if v.list.Len() > 0 {
			// A project that has no row by now has none to wait for.
			v.selectName, v.selectKey = "", ""
		}
	}
}

// takeIn rebuilds the list after change, which sets what the view knows, and
// keeps up with the selected one of the Other sessions: a read of the store or
// a new config can take its row away.
func (v *ProjectsView) takeIn(change func()) {
	pending := v.selectKey != ""
	was, isOther := v.selectedOther()
	change()
	v.setRows()
	if isOther && !pending {
		v.followOther(was)
	}
}

// SelectProject selects project name's row, now or once the view has read
// what it needs to show it. Without such a row the selection stays.
func (v *ProjectsView) SelectProject(name string) {
	v.selectName = name
	v.selectWanted()
}

// selectWanted selects the row SelectProject or openOther asked for, when there
// is one.
func (v *ProjectsView) selectWanted() {
	if v.selectName == "" && v.selectKey == "" {
		return
	}
	for i, r := range v.list.Rows() {
		if r.Key() == v.selectKey {
			v.list.Select(i)
			v.selectName, v.selectKey = "", ""
			return
		}
		if p, ok := r.(projectRow); ok && v.selectKey == "" && p.name == v.selectName {
			v.list.Select(i)
			v.selectName = ""
			return
		}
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
	// doctorNotice is a line from the checks while they run.
	doctorNotice string
	editorDone   struct{ err error }
	hooksWorked  struct {
		offers []core.HookOffer
		err    error
	}
	hooksDone struct {
		notes  []string
		failed bool
		// declined says the developer declined every change, so there is
		// nothing new to check.
		declined bool
	}
)

// Receive takes what the view's commands found.
func (v *ProjectsView) Receive(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case configRead:
		v.takeIn(func() { v.cfgRead, v.cfg, v.cfgErr = true, msg.cfg, msg.err })
		if m.Current().ID() == Projects {
			// In another view, what became of the session waits until this one
			// shows again.
			v.Shown(m)
		}
		if msg.err == nil && msg.cfg != nil && v.opts.Configured != nil {
			v.opts.Configured(msg.cfg.Projects)
		}
		if msg.doctor && v.opts.Doctor != nil {
			v.checking = true
			return v.doctor(msg.cfg, msg.err)
		}
	case doctorNotice:
		if v.checking {
			if text, _ := m.Message(); text == checkingText {
				// The notice says more. Any other message keeps its time.
				m.Inform("")
			}
			m.Stand(string(msg))
		}
	case doctorDone:
		v.checking = false
		// The notice has been answered, or macOS had nothing to ask.
		m.Stand("")
		if msg.err != nil {
			m.Fail("Couldn't finish the checks: " + msg.err.Error())
			v.asked = false
			return nil
		}
		v.checks = msg.checks
		if v.asked {
			v.asked, v.showWarnings = false, true
			ps := v.problems()
			if n := countMissing(ps); n > 0 {
				m.Fail(fmt.Sprintf("Focus is missing %s; the fixes are above the projects", plural(n, "thing")))
			} else if hasNotice(ps) {
				m.Inform(someAgentsText + "; the fixes are above the projects")
			} else {
				m.Inform(core.SumUp(ps))
			}
		}
	case editorDone:
		if msg.err != nil {
			m.Fail("The editor didn't exit cleanly: " + msg.err.Error())
		}
		// Whatever the editor did, show the config as it is now (US12.4).
		return tea.Batch(v.loadConfig(false), m.Reload())
	case hooksWorked:
		if msg.err != nil {
			m.Fail(fmt.Sprintf("%v. Focus changed nothing.", msg.err))
			return nil
		}
		if m.Mode() != Normal || m.Overlay() != nil || m.Current().ID() != Projects {
			// Finding the agents took a moment, and the developer went on to
			// something else: a question now would take their typing.
			m.Inform(v.text("Press {hooks-install} in the Projects view to add Focus's hooks"))
			return nil
		}
		return v.askHooks(m, msg.offers, make([]bool, len(msg.offers)), 0)
	case hooksDone:
		v.hookNotes = msg.notes
		if text := strings.Join(msg.notes, " "); msg.failed {
			m.Fail(text)
		} else {
			m.Inform(text)
		}
		if msg.declined {
			return nil
		}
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
	said := make(chan string, 1)
	return tea.Batch(func() tea.Msg {
		defer close(said)
		ctx, cancel := context.WithTimeout(context.Background(), DoctorTimeout)
		defer cancel()
		checks, err := run(ctx, cfg, cfgErr, func(text string) {
			select {
			case said <- text:
			default: // the checks never wait for the screen
			}
		})
		return doctorDone{checks: checks, err: err}
	}, func() tea.Msg {
		if text, ok := <-said; ok {
			return doctorNotice(text)
		}
		return nil
	})
}

// projects are the configured projects, none while the config doesn't
// load.
func (v *ProjectsView) projects() []config.Project {
	if v.cfg == nil || v.cfgErr != nil {
		return nil
	}
	return v.cfg.Projects
}

// NotInConfigText heads the projects that are no longer in the config.
const NotInConfigText = "Not in the config"

// setRows rebuilds the list from the config and the store's counts: one
// row per configured project, in the config's order, then one for each other
// project that has unarchived sessions, by name. Those need a config that
// loaded: without one, Focus can't tell which they are. The Other sessions come
// last.
func (v *ProjectsView) setRows() {
	var rows []Row
	configured := map[string]bool{}
	for _, p := range v.projects() {
		configured[p.Name] = true
		r := projectRow{name: p.Name, repos: len(p.Repos), count: v.data.totals.Project(p.Name), now: v.opts.Now}
		r.refresh, r.fetched = v.data.refreshes[p.Name]
		rows = append(rows, r)
	}
	if v.cfg != nil && v.cfgErr == nil {
		headed := false
		for _, c := range v.data.totals.Projects {
			if configured[c.Project] || c.Sessions == 0 {
				continue
			}
			if !headed {
				rows = append(rows, NoteRow{ID: "heading:not-in-config", Label: NotInConfigText})
				headed = true
			}
			rows = append(rows, projectRow{name: c.Project, notInConfig: true, count: c, now: v.opts.Now})
		}
	}
	if v.cfgRead {
		rows = append(rows, v.otherRows()...)
	}
	v.list.SetRows(rows)
	v.selectWanted()
	switch {
	case !v.cfgRead:
		v.list.Empty = "Reading the config…"
	default:
		// The panel above says what to do.
		v.list.Empty = ""
	}
}

// problems are the checks the panel lists: every one that isn't ok, but
// the config's and the keymap's, which the view shows itself. When Focus has all it needs,
// only the notices show, which name the agents that can't run (FR-032). The
// other warnings then show only when the developer asked for the checks
// (showWarnings), and so do, at any time, the checks that were skipped.
func (v *ProjectsView) problems() []core.Check {
	var out, notices []core.Check
	for _, c := range v.checks {
		if c.Name == core.CheckConfig || c.Name == core.CheckKeymap || c.Status == core.CheckOK || (c.Status == core.CheckSkipped && !v.showWarnings) {
			continue
		}
		out = append(out, c)
		if c.Notice {
			notices = append(notices, c)
		}
	}
	if countMissing(out) == 0 && !v.showWarnings {
		return notices
	}
	return out
}

// countMissing is how many of the checks are missing something Focus needs.
// It leaves out the notices: an agent that can't run while another can.
func countMissing(checks []core.Check) int {
	n := 0
	for _, c := range checks {
		if c.Status == core.CheckMissing && !c.Notice {
			n++
		}
	}
	return n
}

// someAgentsText says that only some of the agents can run.
const someAgentsText = "Focus works, but not with every agent"

// hasNotice reports whether any of the checks is a notice.
func hasNotice(checks []core.Check) bool {
	return slices.ContainsFunc(checks, func(c core.Check) bool { return c.Notice })
}

// hooksMissing reports whether the checks found an agent's hooks missing,
// and the view can add them.
func (v *ProjectsView) hooksMissing() bool {
	if v.opts.HookOffers == nil {
		return false
	}
	for _, c := range v.checks {
		if strings.HasSuffix(c.Name, core.CheckHooksSuffix) && c.Status == core.CheckMissing {
			return true
		}
	}
	return false
}

// openProject opens the selected project's Project view. On one of the Other
// sessions it opens the panel instead, or closes it.
func (v *ProjectsView) openProject(m *Model) tea.Cmd {
	r, ok := v.list.Selected()
	if !ok {
		m.Inform(v.text("There is no project to open yet: press {edit-config} to add one"))
		return nil
	}
	if _, ok := r.(outsideRow); ok {
		v.peekOpen = !v.peekOpen
		resetPanes(m, Projects)
		return nil
	}
	v.hookNotes, v.showWarnings = nil, false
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
// editor.Default, or those two when the config doesn't load.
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
	v.hookNotes = nil
	m.Inform(checkingText)
	return v.loadConfig(true)
}

// installHooks works out the hooks changes, then shows and asks for each
// agent's in turn, as focus hooks install does (FR-044).
func (v *ProjectsView) installHooks(m *Model) tea.Cmd {
	work := v.opts.HookOffers
	if work == nil {
		m.Inform("Run focus hooks install to add Focus's hooks")
		return nil
	}
	v.hookNotes, v.showWarnings = nil, false
	m.Inform("Finding the agents on this Mac…")
	return func() tea.Msg {
		offers, err := work()
		return hooksWorked{offers: offers, err: err}
	}
}

// askHooks shows the next change at or after offers[i] in the panel and asks
// for it on the input line. accepted holds the answers so far. Only y or yes
// is a yes. Nothing is written until every agent's change has its answer, so
// Esc, which stops the install, leaves every file as it is.
func (v *ProjectsView) askHooks(m *Model, offers []core.HookOffer, accepted []bool, i int) tea.Cmd {
	v.hooks = nil
	for i < len(offers) && !offers[i].Asks() {
		i++
	}
	if i == len(offers) {
		return func() tea.Msg { return applyHooks(offers, accepted) }
	}
	v.hooks = &offers[i]
	return m.StartInput(Prompt{
		Label: offers[i].Question() + " [y/N] ",
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "y", "yes":
				accepted[i] = true
			}
			return v.askHooks(m, offers, accepted, i+1)
		},
		OnCancel: func(m *Model) {
			v.hooks = nil
			var notes []string
			for _, o := range offers {
				if o.Asks() {
					notes = append(notes, o.Declined())
				}
			}
			v.hookNotes = notes
			m.Fail(strings.Join(notes, " "))
		},
	})
}

// applyHooks makes the accepted changes, and says how each offer went.
func applyHooks(offers []core.HookOffer, accepted []bool) hooksDone {
	var done hooksDone
	asked, yes := 0, 0
	for i, o := range offers {
		if o.Asks() {
			asked++
		}
		switch {
		case !o.Asks():
			text, failed := o.Note()
			done.notes = append(done.notes, text)
			done.failed = done.failed || failed
		case !accepted[i]:
			done.notes = append(done.notes, o.Declined())
			done.failed = true
		default:
			yes++
			did, err := o.Apply()
			if err != nil {
				did, done.failed = []string{err.Error()}, true
			}
			done.notes = append(done.notes, did...)
		}
	}
	done.declined = asked > 0 && yes == 0
	return done
}

// above draws what sits over the projects: the change waiting for an
// answer, how the last hooks install went, the checks' problems, and the
// config's state when it has no projects to show.
func (v *ProjectsView) above(width, _ int) string {
	var blocks [][]string
	if v.hooks != nil {
		blocks = append(blocks, strings.Split(v.hooks.Patch.Summary, "\n"))
	}
	if len(v.hookNotes) > 0 {
		var lines []string
		for _, n := range v.hookNotes {
			lines = append(lines, wrapItem(styles.muted.Render("•")+" ", n, width)...)
		}
		blocks = append(blocks, lines)
	}
	if ps := v.problems(); len(ps) > 0 {
		blocks = append(blocks, v.problemLines(ps, width))
	}
	if len(v.keymapProblems) > 0 {
		blocks = append(blocks, v.keymapLines(width))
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
	if v.list.Len() == 0 {
		// Nothing follows: drop the gap the list would have had.
		out = out[:len(out)-1]
	}
	return strings.Join(out, "\n")
}

func (v *ProjectsView) problemLines(ps []core.Check, width int) []string {
	title := "Focus is missing something it needs:"
	if countMissing(ps) == 0 {
		title = core.SumUp(ps) + ":"
		if hasNotice(ps) {
			title = someAgentsText + ":"
		}
	}
	lines := []string{styles.blocked.Render(title)}
	for _, c := range ps {
		mark := styles.failure.Render("✗")
		switch {
		case c.Status == core.CheckWarning || c.Notice:
			mark = styles.blocked.Render("!")
		case c.Status == core.CheckSkipped:
			mark = styles.muted.Render("-")
		}
		text := c.Name
		if c.Detail != "" {
			text += ": " + c.Detail
		}
		lines = append(lines, wrapItem(mark+" ", text, width)...)
		if c.Fix != "" {
			lines = append(lines, wrapItem("  ", styles.muted.Render("fix: ")+c.Fix, width)...)
		}
		if strings.HasSuffix(c.Name, core.CheckHooksSuffix) && c.Status == core.CheckMissing && v.opts.HookOffers != nil {
			lines = append(lines, wrapItem("  ", styles.muted.Render("or press ")+v.keys.Label(Projects, "hooks-install")+styles.muted.Render(" to add them now"), width)...)
		}
	}
	return lines
}

func (v *ProjectsView) configErrorLines(width int) []string {
	file := v.ConfigFile()
	lines := wrapItem("", styles.failure.Render("Focus can't show your projects: "+file+" has problems."), width)
	var ps config.Problems
	if errors.As(v.cfgErr, &ps) {
		lines = append(lines, fileProblemLines(ps, width)...)
	} else {
		lines = append(lines, wrapItem(styles.failure.Render("✗")+" ", v.cfgErr.Error(), width)...)
	}
	lines = append(lines, "")
	lines = append(lines, wrapItem("", v.text("Press {edit-config} to fix it in your editor (%s). Focus reads it again when you quit the editor.", v.editorName()), width)...)
	return lines
}

// fileProblemLines lists a file's problems, each with its fix, under a line
// that has named the file.
func fileProblemLines(ps config.Problems, width int) []string {
	var lines []string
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
	return lines
}

// ShowKeymapProblems implements KeymapShower.
func (v *ProjectsView) ShowKeymapProblems(ps config.Problems) { v.keymapProblems = ps }

// keymapLines say why Focus runs on the default keys. The file is read only
// when Focus starts, so they stay until then.
func (v *ProjectsView) keymapLines(width int) []string {
	lines := wrapItem("", styles.failure.Render("Every key is the default one: "+v.keymapProblems[0].File+" has problems."), width)
	lines = append(lines, fileProblemLines(v.keymapProblems, width)...)
	return append(lines, wrapItem("", "Once it is fixed, leave Focus and open it again. Sessions keep running.", width)...)
}

func (v *ProjectsView) noProjectLines(width int) []string {
	if slices.ContainsFunc(v.list.Rows(), func(r Row) bool { _, ok := r.(projectRow); return ok }) {
		// Leave the room to the sessions of the projects taken out. The Other
		// sessions don't count: on a first run the example matters more.
		return wrapItem("", v.text("No projects in %s. Press {edit-config} to add one in your editor (%s).", v.ConfigFile(), v.editorName()), width)
	}
	lines := wrapItem("", "No projects yet. Add one to "+v.ConfigFile()+", such as:", width)
	lines = append(lines, "")
	for _, l := range strings.Split(config.ExampleProject, "\n") {
		lines = append(lines, "  "+l)
	}
	lines = append(lines, "")
	lines = append(lines, wrapItem("", v.text("Press {edit-config} to open it in your editor (%s). Once you save and quit, the project shows here with its counts.", v.editorName()), width)...)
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
// (FR-002). A project that isn't in the config has only its sessions' counts:
// Focus knows neither its repos nor its backlog.
type projectRow struct {
	name        string
	repos       int
	notInConfig bool
	count       core.ProjectCount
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
	left := r.name
	if !r.notInConfig {
		left += "  " + styles.muted.Render(plural(r.repos, "repo"))
	}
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
	text := working.Render(fmt.Sprintf("Working %d", c.Working)) + sep +
		blocked.Render(c.BlockedText()) + sep +
		review.Render(fmt.Sprintf("Review %d", c.Review))
	if r.notInConfig {
		return text
	}
	return text + sep + r.backlogText()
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
