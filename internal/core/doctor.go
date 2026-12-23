package core

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
)

// CheckStatus is how one of focus doctor's checks came out.
type CheckStatus int

const (
	// CheckOK: the check passed.
	CheckOK CheckStatus = iota
	// CheckWarning: Focus couldn't tell, or something works but needs a
	// look, such as a config with no projects yet.
	CheckWarning
	// CheckMissing: something Focus needs is missing or broken.
	CheckMissing
	// CheckSkipped: Focus didn't check, and the detail says why.
	CheckSkipped
)

func (s CheckStatus) String() string {
	switch s {
	case CheckOK:
		return "ok"
	case CheckWarning:
		return "warning"
	case CheckMissing:
		return "missing"
	case CheckSkipped:
		return "skipped"
	}
	return fmt.Sprintf("CheckStatus(%d)", int(s))
}

// Check is one row of focus doctor and of the TUI's first-run screen
// (US12.1, FR-043): what was checked, how it came out, what Focus found and
// the exact fix.
type Check struct {
	Name   string
	Status CheckStatus
	// Detail says what Focus found, such as "tmux 3.2a is older than 3.3".
	Detail string
	// Fix says what to run or do; empty for a check that passed.
	Fix string
	// Notice marks what is wrong with an agent that can't run sessions (it
	// is missing, too old or logged out) while another agent can. Focus
	// works without it, so the TUI says so rather than that something it
	// needs is missing (FR-032).
	Notice bool
}

// AnyMissing reports whether any check is missing, which makes focus doctor
// exit 1.
func AnyMissing(checks []Check) bool {
	return slices.ContainsFunc(checks, func(c Check) bool { return c.Status == CheckMissing })
}

// SumUp sums up checks of which none is missing, such as "Nothing is missing;
// 2 warnings to look at, 1 check skipped", for focus doctor and the TUI.
func SumUp(checks []Check) string {
	count := func(s CheckStatus, one, many string) string {
		n := 0
		for _, c := range checks {
			if c.Status == s {
				n++
			}
		}
		switch n {
		case 0:
			return ""
		case 1:
			return "1 " + one
		}
		return fmt.Sprintf("%d %s", n, many)
	}
	var parts []string
	for _, p := range []string{
		count(CheckWarning, "warning to look at", "warnings to look at"),
		count(CheckSkipped, "check skipped", "checks skipped"),
	} {
		if p != "" {
			parts = append(parts, p)
		}
	}
	if len(parts) == 0 {
		return "Everything Focus needs is in place"
	}
	return "Nothing is missing; " + strings.Join(parts, ", ")
}

// CommandRunner runs a command and returns its standard output. A command
// that exits non-zero returns its output with an *exec.ExitError; one that
// is not installed returns an error that wraps exec.ErrNotFound. Tests pass
// a fake.
type CommandRunner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecCommand runs commands for real.
func ExecCommand(ctx context.Context, name string, args ...string) ([]byte, error) {
	return exec.CommandContext(ctx, name, args...).Output()
}

// DoctorTimeout bounds each command Doctor runs when DoctorConfig sets no
// timeout of its own.
const DoctorTimeout = 15 * time.Second

// DoctorConfig is what Doctor checks, and how it runs commands.
type DoctorConfig struct {
	// ConfigFile is config.toml's path, named in the config rows.
	ConfigFile string
	// Config is the loaded configuration, and ConfigErr why it didn't load
	// (config.Load's error); Config is nil then.
	Config    *config.Config
	ConfigErr error
	// Keymap is how keymap.toml was read; nil leaves its row out.
	Keymap *KeymapCheck
	// Agents are the agent drivers to check.
	Agents []agent.AgentDriver
	// HooksSeen reports whether a session Focus started with the agent has
	// sent a hook event (core.HooksSeen), which shows that the developer
	// trusted Focus's hooks in it. It is asked only for an agent that wants
	// them trusted; nil means none has been seen.
	HooksSeen func(ctx context.Context, agent string) (bool, error)
	// Terminal controls the terminal that [defaults] terminal names, which a
	// notification's click opens Focus in; terminal.New when nil.
	Terminal func(configured string) *terminal.Mac
	// Notice, when not nil, is told what Doctor is about to do that the
	// developer should know of first: that macOS may ask for the Automation
	// permission.
	Notice func(text string)
	// Run runs git, tmux and terminal-notifier; ExecCommand when nil.
	Run CommandRunner
	// GH runs gh; the real gh when nil.
	GH ghcli.Runner
	// Timeout bounds each command, and each agent's whole check;
	// DoctorTimeout when zero.
	Timeout time.Duration
}

// The fixes Doctor shows.
const (
	FixGit           = "Install git: xcode-select --install"
	FixTmux          = "brew install tmux"
	FixTmuxUpgrade   = "brew upgrade tmux"
	FixGHInstall     = "brew install gh, then run gh auth login"
	FixGHLogin       = "gh auth login"
	FixGHRelogin     = "gh auth login -h github.com"
	FixProjectScope  = "gh auth refresh -s read:project"
	FixGHStatus      = "Run gh auth status, and check that it shows a login to github.com"
	FixAddProject    = "Add a [[project]] with its name and repos to %s"
	FixDoctorAgain   = "Check your internet connection, then run focus doctor again"
	projectScope     = "read:project"
	projectScopeFull = "project" // read and write, which includes read:project
)

// CheckHooksSuffix ends the name of an agent's hooks row, such as "Claude
// Code hooks".
const CheckHooksSuffix = " hooks"

// checkTrustSuffix ends the name of the row for whether the developer has
// trusted Focus's hooks in the agent, such as "Codex hook trust".
const checkTrustSuffix = " hook trust"

// CheckConfig is the name of the config file's rows.
const CheckConfig = "Config"

// CheckKeymap is the name of keymap.toml's rows.
const CheckKeymap = "Keymap"

// KeymapCheck is keymap.toml as the TUI reads it: whether there is one, how
// many actions it puts on other keys, and its problems, with which Focus runs
// on the default keys.
type KeymapCheck struct {
	File     string
	Found    bool
	Changed  int
	Problems config.Problems
}

// CheckAutoStart is the name of the row for the workflows with auto_start.
const CheckAutoStart = "Workflow starts"

// Doctor checks what Focus needs on this Mac (plan.md, Commands; US12.1,
// FR-032, FR-043): git; tmux 3.3 or later; gh, its login to github.com, and
// the read:project scope when any project has a board; each agent CLI, its
// login, Focus's hooks and whether they are trusted, through the driver's
// Check; terminal-notifier, the terminal a notification's click opens Focus in,
// and the Automation permission; the config file and the keymap, with each of
// their problems as a row; and the workflows that start sessions. It never
// posts a notification, and never starts a session.
//
// Everything wrong is a row with its fix. Doctor returns an error only when
// ctx ends.
func Doctor(ctx context.Context, cfg DoctorConfig) ([]Check, error) {
	d := doctor{cfg: cfg}
	if d.cfg.Run == nil {
		d.cfg.Run = ExecCommand
	}
	if d.cfg.GH == nil {
		d.cfg.GH = ghcli.Exec{}
	}
	if d.cfg.Timeout <= 0 {
		d.cfg.Timeout = DoctorTimeout
	}
	steps := []func(context.Context) error{d.git, d.tmux, d.gh, d.agents, d.terminalNotifier, d.mainTerminal}
	for _, step := range steps {
		if err := step(ctx); err != nil {
			return nil, err
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
	}
	d.config()
	d.keymap()
	if err := d.autoStart(ctx); err != nil {
		return nil, err
	}
	return d.checks, nil
}

// keymap is a row for keymap.toml, or one for each of its problems. They are
// warnings, since Focus works without the file.
func (d *doctor) keymap() {
	k := d.cfg.Keymap
	switch {
	case k == nil:
	case len(k.Problems) > 0:
		for _, p := range k.Problems {
			d.add(CheckKeymap, CheckWarning, problemDetail(p), p.Fix)
		}
	case !k.Found:
		d.add(CheckKeymap, CheckOK, "no "+k.File+", so every key is the default one", "")
	case k.Changed == 1:
		d.add(CheckKeymap, CheckOK, k.File+" loads, with the keys of 1 action changed", "")
	default:
		d.add(CheckKeymap, CheckOK, fmt.Sprintf("%s loads, with the keys of %d actions changed", k.File, k.Changed), "")
	}
}

type doctor struct {
	cfg    DoctorConfig
	checks []Check
}

func (d *doctor) add(name string, status CheckStatus, detail, fix string) {
	d.checks = append(d.checks, Check{Name: name, Status: status, Detail: detail, Fix: fix})
}

// run runs a command under the per-command timeout.
func (d *doctor) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
	defer cancel()
	return d.cfg.Run(ctx, name, args...)
}

func (d *doctor) git(ctx context.Context) error {
	out, err := d.run(ctx, "git", "--version")
	switch {
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, exec.ErrNotFound):
		d.add("git", CheckMissing, "git is not installed", FixGit)
	case err != nil:
		d.add("git", CheckWarning, "`git --version` failed: "+commandError(err), FixGit)
	default:
		d.add("git", CheckOK, strings.TrimSpace(string(out)), "")
	}
	return nil
}

func (d *doctor) tmux(ctx context.Context) error {
	out, err := d.run(ctx, "tmux", "-V")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case errors.Is(err, exec.ErrNotFound):
		d.add("tmux", CheckMissing, "tmux is not installed", FixTmux)
		return nil
	case err != nil:
		d.add("tmux", CheckWarning, "`tmux -V` failed: "+commandError(err), "brew reinstall tmux")
		return nil
	}
	v, err := tmux.ParseVersion(string(out))
	switch {
	case err != nil:
		d.add("tmux", CheckWarning, err.Error(), fmt.Sprintf("Focus needs tmux %s or later: %s", tmux.MinVersion, FixTmuxUpgrade))
	case !v.Supported():
		d.add("tmux", CheckMissing, fmt.Sprintf("tmux %s is older than %s, which Focus needs", v, tmux.MinVersion), FixTmuxUpgrade)
	default:
		d.add("tmux", CheckOK, "tmux "+v.String(), "")
	}
	return nil
}

// probeQuery needs the read:project scope and nothing else, so Doctor asks
// it when gh auth status shows no scopes, as for a GitHub App's or a
// fine-grained token.
const probeQuery = `query { viewer { projectsV2(first: 1) { totalCount } } }`

func (d *doctor) gh(ctx context.Context) error {
	const name = "GitHub CLI"
	client := &ghcli.Client{Runner: d.cfg.GH, Timeout: d.cfg.Timeout}
	res, err := client.Run(ctx, "auth", "status", "--hostname", "github.com")
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch ghcli.KindOf(err) {
	case ghcli.NotInstalled:
		d.add(name, CheckMissing, "gh is not installed", FixGHInstall)
		return nil
	case ghcli.Timeout:
		d.add(name, CheckWarning, "`gh auth status` did not answer in time", FixDoctorAgain)
		return nil
	}
	// gh auth status exits 1 when a login is missing or broken, and prints
	// on stdout or stderr depending on its version.
	st := ParseAuthStatus(string(res.Stdout) + "\n" + string(res.Stderr))
	switch {
	case st.LoggedIn:
		detail := "logged in to github.com"
		if st.Account != "" {
			detail += " as " + st.Account
		}
		d.add(name, CheckOK, detail, "")
	case st.Failed:
		detail := "gh's login to github.com doesn't work"
		if st.Problem != "" {
			detail += ": " + st.Problem
		}
		d.add(name, CheckMissing, detail, FixGHRelogin)
		return nil
	case st.NotLoggedIn:
		d.add(name, CheckMissing, "gh is not logged in to github.com", FixGHLogin)
		return nil
	default:
		detail := "Focus couldn't read `gh auth status`"
		if err != nil {
			detail += ": " + err.Error()
		}
		d.add(name, CheckWarning, detail, FixGHStatus)
		return nil
	}

	boards := d.boards()
	if len(boards) == 0 {
		return nil
	}
	return d.scope(ctx, client, st, boards)
}

// boards names the projects with a board, as "project (owner/number)".
func (d *doctor) boards() []string {
	if d.cfg.Config == nil {
		return nil
	}
	var bs []string
	for _, p := range d.cfg.Config.Projects {
		if p.Tracker.Board != nil {
			bs = append(bs, fmt.Sprintf("%s (board %s)", p.Name, p.Tracker.Board))
		}
	}
	return bs
}

// scope checks the read:project scope that reading a Projects board needs
// (spikes/FINDINGS.md, change 8): from gh auth status's Token scopes line,
// or, when it has none, by asking GitHub a query that needs it.
func (d *doctor) scope(ctx context.Context, client *ghcli.Client, st AuthStatus, boards []string) error {
	const name = "GitHub read:project scope"
	needs := "which " + strings.Join(boards, ", ") + " needs"
	if st.HasScopes {
		if slices.Contains(st.Scopes, projectScope) || slices.Contains(st.Scopes, projectScopeFull) {
			d.add(name, CheckOK, "the gh login has read:project, "+needs, "")
		} else {
			d.add(name, CheckMissing, "the gh login lacks read:project, "+needs, FixProjectScope)
		}
		return nil
	}
	var out struct{}
	err := client.GraphQL(ctx, probeQuery, nil, &out)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	switch {
	case err == nil:
		d.add(name, CheckOK, "a board query works, "+needs+" (gh shows no token scopes, so Focus asked GitHub)", "")
	case ghcli.IsKind(err, ghcli.InsufficientScopes):
		d.add(name, CheckMissing, "the gh login can't read boards, "+needs, FixProjectScope)
	default:
		fix := FixDoctorAgain
		var ge *ghcli.Error
		if errors.As(err, &ge) && ge.Fix != "" {
			fix = ge.Fix
		}
		d.add(name, CheckWarning, "Focus couldn't check the read:project scope: "+err.Error(), fix)
	}
	return nil
}

// agentLabels are the agents' names as the developer knows them.
var agentLabels = map[string]string{"claude": "Claude Code", "codex": "Codex"}

// AgentLabel is an agent's name as the developer knows it: "Claude Code"
// for claude. An agent Focus doesn't know keeps its config name.
func AgentLabel(name string) string {
	if l, ok := agentLabels[name]; ok {
		return l
	}
	return name
}

// agentCheck is what one agent's check found.
type agentCheck struct {
	drv    agent.AgentDriver
	label  string
	status agent.AgentStatus
	// timedOut says the check ran out of time, so status is empty.
	timedOut bool
	byArea   map[agent.Area][]agent.Problem
}

// usable reports whether the agent may be able to run a session: its check
// finished, it is installed, and nothing is known to be wrong with its install or its login. A
// warning about either still counts as usable. A check that timed out doesn't,
// as Focus then knows nothing about the agent. Missing hooks don't count here:
// they have a row of their own, which says how to add them.
func (c agentCheck) usable() bool {
	if c.timedOut || !c.status.Installed {
		return false
	}
	for _, area := range []agent.Area{agent.AreaInstall, agent.AreaLogin} {
		if slices.ContainsFunc(c.byArea[area], func(p agent.Problem) bool { return !p.Warning }) {
			return false
		}
	}
	return true
}

// agents checks each agent through its driver's Check: a row for the CLI,
// and, when it is installed, one for its login, one for Focus's hooks and one
// for whether they are trusted. Each agent's whole check is bounded by the
// timeout, as its commands (such as claude auth status) can stall; one that
// runs out is a warning row.
//
// A developer may use one agent only, so an agent that isn't installed is a
// warning when another is usable, and missing when none is. So are the hooks
// missing from an agent that no project uses (hookProblems).
func (d *doctor) agents(ctx context.Context) error {
	var found []agentCheck
	for _, drv := range d.cfg.Agents {
		c := agentCheck{drv: drv, label: AgentLabel(drv.Name()), byArea: map[agent.Area][]agent.Problem{}}
		cctx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
		st, err := drv.Check(cctx)
		cancel()
		if err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				return err
			}
			c.timedOut = true
		}
		c.status = st
		for _, p := range st.Problems {
			c.byArea[p.Area] = append(c.byArea[p.Area], p)
		}
		found = append(found, c)
	}
	for _, c := range found {
		if err := d.agentRows(ctx, c, found); err != nil {
			return err
		}
	}
	return nil
}

// agentRows adds the rows for one agent of all the agents checked.
func (d *doctor) agentRows(ctx context.Context, c agentCheck, all []agentCheck) error {
	if c.timedOut {
		d.add(c.label, CheckWarning,
			fmt.Sprintf("Focus's check of %s didn't finish within %s, so it couldn't tell whether it is installed, logged in and has Focus's hooks", c.label, d.cfg.Timeout),
			FixDoctorAgain)
		return nil
	}
	// other is an agent that can run sessions while this one can't.
	other := -1
	if !c.usable() {
		other = slices.IndexFunc(all, agentCheck.usable)
	}
	notice := other >= 0
	if !c.status.Installed {
		ps := slices.Clone(c.byArea[agent.AreaInstall])
		if notice {
			for j := range ps {
				ps[j].Warning = true
				ps[j].Message += "; Focus works with " + all[other].label + " alone"
			}
		}
		// No hooks row: focus hooks install skips an agent that isn't there.
		d.agentRow(c.label, ps, "", notice)
		return nil
	}

	detail := "installed"
	if c.status.Version != "" {
		detail += ", version " + c.status.Version
	}
	d.agentRow(c.label, c.byArea[agent.AreaInstall], detail, notice)
	d.agentRow(c.label+" login", c.byArea[agent.AreaLogin], "logged in", notice)
	d.agentRow(c.label+CheckHooksSuffix, d.hookProblems(c, all), "Focus's hooks are in place and run this focus", notice)
	// Until the hooks are in place, there is nothing to trust.
	if step := trustStep(c.drv); step != "" && c.status.HooksInstalled {
		if err := d.trust(ctx, c, step); err != nil {
			return err
		}
	}
	for _, area := range slices.Sorted(maps.Keys(c.byArea)) {
		if area != agent.AreaInstall && area != agent.AreaLogin && area != agent.AreaHooks {
			d.agentRow(c.label, c.byArea[area], "", notice)
		}
	}
	return nil
}

// hookProblems are what is wrong with Focus's hooks in the agent. They are only
// warnings when no project in the config uses the agent and another one is ready, hooks and
// all: the developer may never want them there, so the TUI doesn't bring them
// up at every start.
func (d *doctor) hookProblems(c agentCheck, all []agentCheck) []agent.Problem {
	ps := c.byArea[agent.AreaHooks]
	ready := slices.ContainsFunc(all, func(o agentCheck) bool {
		return o.drv.Name() != c.drv.Name() && o.usable() && o.status.HooksInstalled
	})
	if !ready || !c.usable() || d.agentUsed(c.drv.Name()) {
		return ps
	}
	ps = slices.Clone(ps)
	for i := range ps {
		ps[i].Warning = true
		ps[i].Message += "; no project in the config uses " + c.label
	}
	return ps
}

// agentUsed reports whether the config's default or any project names the
// agent. Without a config that loaded, Focus can't tell, so it counts as used.
func (d *doctor) agentUsed(name string) bool {
	cfg := d.cfg.Config
	if cfg == nil || d.cfg.ConfigErr != nil {
		return true
	}
	return cfg.Defaults.Agent == name ||
		slices.ContainsFunc(cfg.Projects, func(p config.Project) bool { return p.Agent == name })
}

// trust is the row for whether the developer has trusted Focus's hooks in the
// agent. Focus can't read that from outside the agent, so it goes by whether
// a session it started has ever sent a hook event (plan.md R6).
func (d *doctor) trust(ctx context.Context, c agentCheck, step string) error {
	name := c.label + checkTrustSuffix
	seen := false
	if d.cfg.HooksSeen != nil {
		sctx, cancel := context.WithTimeout(ctx, d.cfg.Timeout)
		defer cancel()
		var err error
		seen, err = d.cfg.HooksSeen(sctx, c.drv.Name())
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err != nil {
			d.add(name, CheckWarning, "unknown: Focus couldn't read its events: "+err.Error(), step)
			return nil
		}
	}
	if seen {
		d.add(name, CheckOK, fmt.Sprintf("seen: a %s session has sent Focus a hook event", c.label), "")
	} else {
		d.add(name, CheckWarning, fmt.Sprintf("unknown until a %s session started by Focus sends a hook event", c.label), step)
	}
	return nil
}

// HooksSeen reports whether a session Focus started with the agent has ever
// sent a hook event. Its focus done doesn't count: the agent runs that itself,
// through no hook, so it says nothing about trust.
func HooksSeen(ctx context.Context, st *store.Store, agent string) (bool, error) {
	return st.AgentEventSeen(ctx, agent, kindNames[rules.KindAgentDone])
}

// agentRow is one row from an area's problems: ok with okDetail when there
// are none, a warning when each is one, and missing otherwise. notice marks
// a row with problems as Check.Notice.
func (d *doctor) agentRow(name string, ps []agent.Problem, okDetail string, notice bool) {
	if len(ps) == 0 {
		d.add(name, CheckOK, okDetail, "")
		return
	}
	status := CheckWarning
	var msgs, fixes []string
	for _, p := range ps {
		if !p.Warning {
			status = CheckMissing
		}
		msgs = append(msgs, p.Message)
		if p.Fix != "" && !slices.Contains(fixes, p.Fix) {
			fixes = append(fixes, p.Fix)
		}
	}
	d.checks = append(d.checks, Check{Name: name, Status: status, Detail: strings.Join(msgs, "; "),
		Fix: strings.Join(fixes, "; "), Notice: notice})
}

// configFile is config.toml's path.
func (d *doctor) configFile() string {
	if d.cfg.Config != nil && d.cfg.Config.File != "" {
		return d.cfg.Config.File
	}
	return d.cfg.ConfigFile
}

// config is a row for the config file, or a row for each problem that kept
// it from loading, then a row for each of its warnings.
func (d *doctor) config() {
	const name = CheckConfig
	file := d.configFile()
	if d.cfg.ConfigErr != nil {
		var ps config.Problems
		if !errors.As(d.cfg.ConfigErr, &ps) {
			d.add(name, CheckMissing, fmt.Sprintf("%s doesn't load: %v", file, d.cfg.ConfigErr), "Fix "+file)
			return
		}
		for _, p := range ps {
			d.add(name, CheckMissing, problemDetail(p), p.Fix)
		}
		return
	}
	if d.cfg.Config == nil {
		return
	}
	switch n := len(d.cfg.Config.Projects); n {
	case 0:
		d.add(name, CheckWarning, "no projects yet in "+file, fmt.Sprintf(FixAddProject, file))
	case 1:
		d.add(name, CheckOK, file+" loads, with 1 project", "")
	default:
		d.add(name, CheckOK, fmt.Sprintf("%s loads, with %d projects", file, n), "")
	}
	for _, w := range d.cfg.Config.Warnings {
		d.add(name, CheckWarning, problemDetail(w), w.Fix)
	}
}

// autoStart is a row that names the workflows with auto_start and their
// projects (US14), a warning when the login that says whose tickets they may
// take can't be read. Without such a workflow there is no row.
func (d *doctor) autoStart(ctx context.Context) error {
	if d.cfg.Config == nil || d.cfg.ConfigErr != nil {
		return nil
	}
	var names []string
	limits, projects := map[string]int{}, map[string][]string{}
	for _, p := range d.cfg.Config.Projects {
		if !autoStarts(p) {
			continue
		}
		name := p.Workflow.Name
		if projects[name] == nil {
			names = append(names, name)
		}
		limits[name] = p.Workflow.MaxSessions
		projects[name] = append(projects[name], p.Name)
	}
	if len(names) == 0 {
		return nil
	}
	for i, name := range names {
		names[i] = fmt.Sprintf("%s in %s, %d at once", name, strings.Join(projects[name], ", "), limits[name])
	}
	what := strings.Join(names, "; ")

	client := &ghcli.Client{Runner: d.cfg.GH, Timeout: d.cfg.Timeout}
	login, err := client.Login(ctx)
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err != nil {
		reason, fix := err.Error(), FixGHStatus
		var ge *ghcli.Error
		if errors.As(err, &ge) {
			reason = ge.Message
			if ge.Fix != "" {
				fix = ge.Fix
			}
		}
		d.add(CheckAutoStart, CheckWarning,
			"Focus can't read your GitHub login ("+reason+"), so these workflows start nothing: "+what, fix)
		return nil
	}
	d.add(CheckAutoStart, CheckOK, "while Focus is open, these workflows start the tickets "+login+" created: "+what, "")
	return nil
}

// problemDetail is a config problem without its fix, which has its own
// column.
func problemDetail(p config.Problem) string {
	p.Fix = ""
	return p.Error()
}

// commandError is a command's error with its standard error, when it has
// one.
func commandError(err error) string {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if s := strings.TrimSpace(string(exit.Stderr)); s != "" {
			return fmt.Sprintf("%v: %s", err, s)
		}
	}
	return err.Error()
}

// AuthStatus is what gh auth status says about the login to github.com.
type AuthStatus struct {
	// LoggedIn: the active account's login works.
	LoggedIn bool
	// Failed: there is a login, but it doesn't work, such as a revoked
	// token; Problem is gh's own words for why.
	Failed  bool
	Problem string
	// NotLoggedIn: gh has no login to github.com.
	NotLoggedIn bool
	// Account is the active account's name.
	Account string
	// HasScopes says gh printed a Token scopes line for the account, and
	// Scopes are the scopes on it. A GitHub App's or a fine-grained token
	// has no such line.
	HasScopes bool
	Scopes    []string
}

var (
	accountRE = regexp.MustCompile(`(?:account|as) (\S+)`)
	scopesRE  = regexp.MustCompile(`Token scopes:\s*(.*)$`)
)

// ParseAuthStatus reads gh auth status's output, in the form gh 2.40 and
// later print, with an account block per login:
//
//	github.com
//	  ✓ Logged in to github.com account octocat (keyring)
//	  - Active account: true
//	  - Token scopes: 'gist', 'read:org', 'repo'
//
// and in the older form, "✓ Logged in to github.com as octocat" with
// "✓ Token scopes: gist, read:org, repo". It reads the active account, or
// the first when none is marked active.
func ParseAuthStatus(out string) AuthStatus {
	type account struct {
		ok, active bool
		name       string
		problem    string
		hasScopes  bool
		scopes     []string
	}
	var accounts []*account
	var cur *account
	notLoggedIn := false
	for _, raw := range strings.Split(out, "\n") {
		line := strings.TrimSpace(raw)
		switch {
		case strings.Contains(line, "Logged in to"):
			cur = &account{ok: true}
			accounts = append(accounts, cur)
			if m := accountRE.FindStringSubmatch(line); m != nil {
				cur.name = m[1]
			}
		case strings.Contains(line, "Failed to log in to"), strings.Contains(line, "authentication failed"):
			cur = &account{}
			accounts = append(accounts, cur)
			if m := accountRE.FindStringSubmatch(line); m != nil {
				cur.name = m[1]
			}
		case strings.Contains(line, "not logged in"), strings.Contains(line, "not logged into"),
			strings.Contains(line, "gh auth login") && cur == nil:
			notLoggedIn = true
		case cur == nil:
		case strings.Contains(line, "Active account: true"):
			cur.active = true
		case scopesRE.MatchString(line):
			cur.hasScopes = true
			for _, s := range strings.Split(scopesRE.FindStringSubmatch(line)[1], ",") {
				s = strings.Trim(strings.TrimSpace(s), `'"`)
				if s != "" && s != "none" {
					cur.scopes = append(cur.scopes, s)
				}
			}
		case !cur.ok && cur.problem == "" && strings.HasPrefix(line, "- ") &&
			!strings.Contains(line, ": ") && !strings.Contains(line, "run:"):
			// The first plain line after a failed login is gh's reason,
			// such as "- The token in keyring is invalid."
			cur.problem = strings.TrimPrefix(line, "- ")
		}
	}
	if len(accounts) == 0 {
		return AuthStatus{NotLoggedIn: notLoggedIn}
	}
	a := accounts[0]
	for _, c := range accounts {
		if c.active {
			a = c
			break
		}
	}
	return AuthStatus{LoggedIn: a.ok, Failed: !a.ok, Problem: a.problem, Account: a.name,
		HasScopes: a.hasScopes, Scopes: a.scopes}
}
