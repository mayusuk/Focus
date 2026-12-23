package config

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BurntSushi/toml"
)

// Agents are the agent CLIs config.toml may name.
var Agents = []string{"claude", "codex"}

// Terminals are the terminals [defaults] terminal may name: where a
// notification click opens Focus when it isn't running (FR-039).
var Terminals = []string{TerminalITerm2, TerminalApp}

// Defaults for what config.toml leaves out.
const (
	DefaultAgent          = "claude"
	DefaultEditor         = "nvim"
	TerminalITerm2        = "iterm2"
	TerminalApp           = "terminal"     // Terminal.app
	DefaultTerminal       = TerminalITerm2 // FR-039: iTerm2 by default
	DefaultDetachWindowMS = 500
	DefaultDetachKey      = "ctrl-]"
	DefaultBase           = "main"
	TrackerGitHub         = "github"
)

// Config is config.toml, with defaults filled in, workflows loaded and each
// repo's GitHub name read from its origin remote.
type Config struct {
	File     string // the config.toml it came from
	Defaults Defaults
	Attached Attached
	Projects []Project
	// Warnings are problems that don't stop Focus, such as a finish = "done"
	// workflow that never tells the agent to run focus done.
	Warnings []Problem
}

// Defaults is [defaults].
type Defaults struct {
	Agent  string
	Model  string // Agent's model, no other agent's; empty: its own default
	Editor string
	// Terminal is where a notification click opens Focus: TerminalITerm2,
	// or TerminalApp. iTerm2 falls back to Terminal.app where it isn't
	// installed (internal/terminal).
	Terminal string
}

// Attached is [attached]: how the developer leaves an attached session. Its
// place is keymap.toml; config.toml's still works, with a warning. In a
// Config it is config.toml's alone: MergeAttached gives the values in force.
type Attached struct {
	DetachWindowMS int
	DetachKey      string
}

// DetachWindow is how soon a second Ctrl-C must follow the first to detach, and
// so how long tmux holds a single one before the agent gets it.
func (a Attached) DetachWindow() time.Duration {
	return time.Duration(a.DetachWindowMS) * time.Millisecond
}

// Project is one [[project]].
type Project struct {
	Name     string
	Agent    string
	Model    string    // empty: the agent's own default
	Workflow *Workflow // the built-in default when config.toml names none
	Tracker  Tracker
	Repos    []Repo
}

// Tracker is a project's ticket source.
type Tracker struct {
	Kind  string // "github"
	Board *Board // nil: no board, newest first
}

// Repo is one of a project's repositories.
type Repo struct {
	Path   string // absolute, with ~ expanded
	Base   string // the branch worktrees start from
	GitHub GitHubRepo
}

// Project returns the project with the given name, or nil.
func (c *Config) Project(name string) *Project {
	for i := range c.Projects {
		if c.Projects[i].Name == name {
			return &c.Projects[i]
		}
	}
	return nil
}

// Problem is one thing wrong with the configuration: where it is, which
// project it concerns, and what to do about it.
type Problem struct {
	File    string
	Project string // empty when the problem is not in a project
	Message string
	Fix     string
}

func (p Problem) Error() string {
	var b strings.Builder
	b.WriteString(p.File)
	if p.Project != "" {
		fmt.Fprintf(&b, ": project %q", p.Project)
	}
	b.WriteString(": ")
	b.WriteString(p.Message)
	if p.Fix != "" {
		b.WriteString("; ")
		b.WriteString(p.Fix)
	}
	return b.String()
}

// Problems is every problem Load found, in the order of the file.
type Problems []Problem

func (ps Problems) Error() string {
	lines := make([]string, len(ps))
	for i, p := range ps {
		lines[i] = p.Error()
	}
	return strings.Join(lines, "\n")
}

// The files' shapes as TOML gives them.
type rawConfig struct {
	Defaults struct {
		Agent    string `toml:"agent"`
		Model    string `toml:"model"`
		Editor   string `toml:"editor"`
		Terminal string `toml:"terminal"`
	} `toml:"defaults"`
	Attached struct {
		DetachWindowMS int    `toml:"detach_window_ms"`
		DetachKey      string `toml:"detach_key"`
	} `toml:"attached"`
	Project []rawProject `toml:"project"`
}

type rawProject struct {
	Name     string      `toml:"name"`
	Agent    string      `toml:"agent"`
	Model    string      `toml:"model"`
	Workflow string      `toml:"workflow"`
	Tracker  *rawTracker `toml:"tracker"`
	Repos    []rawRepo   `toml:"repos"`
}

type rawTracker struct {
	Kind  string `toml:"kind"`
	Board string `toml:"board"`
}

type rawRepo struct {
	Path string `toml:"path"`
	Base string `toml:"base"`
}

// Load reads config.toml and the workflow files it names from the data
// directory dir. A missing config.toml is not an error: it is a Config with
// no projects (FR-045). Otherwise every problem found comes back at once, as
// Problems, and the Config is nil.
func Load(dir string) (*Config, error) {
	paths := Paths{Dir: dir}
	file := paths.Config()
	var raw rawConfig
	raw.Defaults.Agent = DefaultAgent
	raw.Defaults.Editor = os.Getenv("EDITOR")
	if raw.Defaults.Editor == "" {
		raw.Defaults.Editor = DefaultEditor
	}
	raw.Defaults.Terminal = DefaultTerminal
	raw.Attached.DetachWindowMS = DefaultDetachWindowMS
	raw.Attached.DetachKey = DefaultDetachKey

	data, err := os.ReadFile(file)
	var md toml.MetaData
	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, Problems{{File: file, Message: err.Error()}}
	default:
		md, err = toml.Decode(string(data), &raw)
		if err != nil {
			return nil, Problems{{File: file, Message: "not valid TOML: " + tomlError(err, 0),
				Fix: "fix the syntax; plan.md, Configuration, has an example"}}
		}
	}
	l := loader{paths: paths, file: file, workflows: map[string]*workflowResult{}}
	cfg := l.build(raw, md)
	if len(l.problems) > 0 {
		return nil, l.problems
	}
	return cfg, nil
}

type loader struct {
	paths     Paths
	file      string
	workflows map[string]*workflowResult
	problems  Problems
	warnings  []Problem
}

type workflowResult struct {
	wf *Workflow
	// closingWarned is set once the file's closing word was warned about.
	closingWarned bool
}

func (l *loader) add(project, msg, fix string) {
	l.problems = append(l.problems, Problem{File: l.file, Project: project, Message: msg, Fix: fix})
}

func (l *loader) build(raw rawConfig, md toml.MetaData) *Config {
	// A key misspelt in every [[project]] is reported once.
	seen := map[string]bool{}
	for _, k := range md.Undecoded() {
		if key := k.String(); !seen[key] {
			seen[key] = true
			l.add("", fmt.Sprintf("unknown key %q", key), "check its spelling against plan.md, Configuration, or remove it")
		}
	}
	cfg := &Config{
		File: l.file,
		Defaults: Defaults{
			Agent:    raw.Defaults.Agent,
			Model:    raw.Defaults.Model,
			Editor:   raw.Defaults.Editor,
			Terminal: raw.Defaults.Terminal,
		},
		Attached: Attached{
			DetachWindowMS: raw.Attached.DetachWindowMS,
			DetachKey:      raw.Attached.DetachKey,
		},
	}
	if !knownAgent(cfg.Defaults.Agent) {
		l.add("", fmt.Sprintf("[defaults] agent = %q is not an agent Focus knows", cfg.Defaults.Agent), agentFix)
	}
	if !slices.Contains(Terminals, cfg.Defaults.Terminal) {
		l.add("", fmt.Sprintf("[defaults] terminal = %q is not a terminal Focus knows", cfg.Defaults.Terminal),
			`use "iterm2" or "terminal" (Terminal.app), or leave it out for iTerm2`)
	}
	if cfg.Attached.DetachWindowMS <= 0 {
		l.add("", fmt.Sprintf("[attached] detach_window_ms = %d is not a positive number of milliseconds", cfg.Attached.DetachWindowMS),
			"set it to 500, or leave it out")
	}
	if strings.TrimSpace(cfg.Attached.DetachKey) == "" {
		l.add("", "[attached] detach_key is empty", `set it to a key such as "ctrl-]", or leave it out`)
	}

	if md.IsDefined(AttachedSection) {
		l.warnings = append(l.warnings, Problem{File: l.file, Message: "[attached] has moved to keymap.toml, whose values win",
			Fix: "move its lines to [attached] in " + l.paths.Keymap()})
	}

	names := map[string]bool{}
	for i, rp := range raw.Project {
		name := rp.Name
		label := name
		if name == "" {
			label = fmt.Sprintf("#%d", i+1)
			l.add(label, "the project has no name", `give it one: name = "..."`)
		} else if names[name] {
			l.add(name, "another project already has this name", "give each [[project]] its own name")
		}
		names[name] = true
		cfg.Projects = append(cfg.Projects, l.project(label, rp, cfg.Defaults))
	}
	cfg.Warnings = l.warnings
	return cfg
}

const agentFix = `use "claude" or "codex"`

func knownAgent(a string) bool {
	for _, k := range Agents {
		if a == k {
			return true
		}
	}
	return false
}

func (l *loader) project(label string, rp rawProject, d Defaults) Project {
	p := Project{Name: rp.Name, Agent: rp.Agent, Model: rp.Model}
	if p.Agent == "" {
		p.Agent = d.Agent
	} else if !knownAgent(p.Agent) {
		l.add(label, fmt.Sprintf("agent = %q is not an agent Focus knows", p.Agent), agentFix)
	}
	// The default model is the default agent's: another agent starts on its
	// own default, never on a model it may not have.
	if p.Model == "" && p.Agent == d.Agent {
		p.Model = d.Model
	}
	p.Workflow = l.workflow(label, rp.Workflow)

	switch {
	case rp.Tracker == nil:
		l.add(label, "the project has no tracker", `add tracker = { kind = "github" }, with board = "owner/number" for board order`)
	case rp.Tracker.Kind != TrackerGitHub:
		l.add(label, fmt.Sprintf("tracker kind %q is not one Focus knows", rp.Tracker.Kind), `set tracker = { kind = "github" }`)
	default:
		p.Tracker.Kind = rp.Tracker.Kind
		if rp.Tracker.Board != "" {
			b, err := ParseBoard(rp.Tracker.Board)
			if err != nil {
				l.add(label, err.Error(), BoardFix)
			} else {
				p.Tracker.Board = &b
			}
		}
	}

	if len(rp.Repos) == 0 {
		l.add(label, "the project has no repos", `add repos = [{ path = "~/code/..." }]`)
	}
	for _, rr := range rp.Repos {
		if r, ok := l.repo(label, rr, p.Tracker.Kind == TrackerGitHub); ok {
			p.Repos = append(p.Repos, r)
		}
	}
	if len(p.Repos) > 1 {
		l.warnClosingNumber(label, rp.Workflow)
	}
	return p
}

// warnClosingNumber warns about a workflow file of a project with several
// repos that closes the ticket by its bare number: once a file, for the first
// such project that names it. The built-in workflow doesn't.
func (l *loader) warnClosingNumber(label, name string) {
	res := l.workflows[name]
	if res == nil || res.wf == nil || res.closingWarned {
		return
	}
	if w, ok := res.wf.closingNumberWarning(); ok {
		w.Project = label
		l.warnings = append(l.warnings, w)
		res.closingWarned = true
	}
}

var workflowNameRE = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// workflow loads a project's workflow, each file once however many projects
// name it, and reports a broken file's problems once.
func (l *loader) workflow(label, name string) *Workflow {
	if name == "" {
		return DefaultWorkflow()
	}
	if !workflowNameRE.MatchString(name) {
		l.add(label, fmt.Sprintf("workflow = %q is not a workflow name", name),
			"name a file in the workflows folder without its .md, such as ship-feature")
		return nil
	}
	path := l.paths.Workflow(name)
	if _, err := os.Stat(path); errors.Is(err, fs.ErrNotExist) {
		l.add(label, fmt.Sprintf("workflow %q does not exist: there is no %s", name, path),
			"create that file, or remove the project's workflow line to use the built-in one")
		return nil
	}
	if res, ok := l.workflows[name]; ok {
		return res.wf
	}
	wf, warnings, problems := LoadWorkflow(path, name)
	for _, p := range problems {
		p.Project = label
		l.problems = append(l.problems, p)
	}
	for _, w := range warnings {
		w.Project = label
		l.warnings = append(l.warnings, w)
	}
	l.workflows[name] = &workflowResult{wf: wf}
	return wf
}

func (l *loader) repo(label string, rr rawRepo, needGitHub bool) (Repo, bool) {
	r := Repo{Base: rr.Base}
	if r.Base == "" {
		r.Base = DefaultBase
	}
	if rr.Path == "" {
		l.add(label, "a repo has no path", `give it one: { path = "~/code/..." }`)
		return r, false
	}
	path, err := expandHome(rr.Path)
	if err != nil {
		l.add(label, fmt.Sprintf("repo %s: %v", rr.Path, err), "")
		return r, false
	}
	if !filepath.IsAbs(path) {
		l.add(label, fmt.Sprintf("repo path %q is relative", rr.Path), "give the full path, or one that starts with ~/")
		return r, false
	}
	r.Path = filepath.Clean(path)
	info, err := os.Stat(r.Path)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		l.add(label, fmt.Sprintf("repo %s does not exist", rr.Path), "fix the path, or clone the repository there")
		return r, false
	case err != nil:
		l.add(label, fmt.Sprintf("repo %s: %v", rr.Path, err), "")
		return r, false
	case !info.IsDir():
		l.add(label, fmt.Sprintf("repo %s is not a folder", rr.Path), "point path at the repository's folder")
		return r, false
	}
	top, err := git(r.Path, "rev-parse", "--show-toplevel")
	if err != nil {
		l.add(label, fmt.Sprintf("repo %s is not a git repository", rr.Path), "point path at a git checkout's top folder")
		return r, false
	}
	if !samePath(top, r.Path) {
		l.add(label, fmt.Sprintf("repo %s is inside the git repository %s, not its top folder", rr.Path, top),
			fmt.Sprintf("set path to %s", top))
		return r, false
	}
	if needGitHub {
		remote, err := git(r.Path, "remote", "get-url", "origin")
		if err != nil {
			l.add(label, fmt.Sprintf("repo %s has no origin remote, so Focus can't tell its GitHub repository", rr.Path),
				"add one: git remote add origin git@github.com:<owner>/<name>.git")
			return r, false
		}
		gh, err := ParseRemote(remote)
		if err != nil {
			l.add(label, fmt.Sprintf("repo %s: origin %v", rr.Path, err), "point origin at the repository on GitHub")
			return r, false
		}
		r.GitHub = gh
	}
	return r, true
}

// git runs git in dir and returns its trimmed output.
func git(dir string, args ...string) (string, error) {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = GitEnv()
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		return "", fmt.Errorf("git %s: %w: %s", strings.Join(args, " "), err, strings.TrimSpace(errOut.String()))
	}
	return strings.TrimSpace(out.String()), nil
}

// samePath reports whether two paths name the same file or folder on disk.
// It compares the files themselves, not the strings, so it sees through
// symbolic links (a temporary folder on macOS lives under /var, a link to
// /private/var) and through letter case on a case-insensitive filesystem,
// such as macOS's default APFS, where git reports the folder's case on disk
// rather than the case the user typed. When either path can't be read, it
// compares the cleaned paths.
func samePath(a, b string) bool {
	ia, errA := os.Stat(a)
	ib, errB := os.Stat(b)
	if errA != nil || errB != nil {
		return filepath.Clean(a) == filepath.Clean(b)
	}
	return os.SameFile(ia, ib)
}
