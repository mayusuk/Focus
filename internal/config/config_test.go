package config

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

// TestLoadPlanExample loads plan.md's Configuration example as it stands,
// with temporary git repos at the paths it names.
func TestLoadPlanExample(t *testing.T) {
	home := fakeHome(t)
	t.Setenv("EDITOR", "ignored-because-the-file-sets-editor")
	checkout := filepath.Join(home, "code", "acme-checkout")
	api := filepath.Join(home, "code", "acme-api")
	focus := filepath.Join(home, "code", "focus")
	gitRepo(t, checkout, "git@github.com:acme/checkout.git")
	gitRepo(t, api, "https://github.com/acme/api.git")
	gitRepo(t, focus, "ssh://git@github.com/example/focus")

	dir := filepath.Join("testdata", "plan-example")
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.File != filepath.Join(dir, "config.toml") {
		t.Errorf("File = %q", cfg.File)
	}
	if want := (Defaults{Agent: "claude", Model: "opus", Editor: "nvim", Terminal: "iterm2"}); cfg.Defaults != want {
		t.Errorf("Defaults = %+v, want %+v", cfg.Defaults, want)
	}
	if want := (Attached{DetachWindowMS: 500, DetachKey: "ctrl-]"}); cfg.Attached != want {
		t.Errorf("Attached = %+v, want %+v", cfg.Attached, want)
	}
	if got := cfg.Attached.DetachWindow(); got != 500*time.Millisecond {
		t.Errorf("DetachWindow = %v", got)
	}
	// The example's "Fixes #{{ticket.number}}" is warned about in its project
	// with two repos (#132), until plan.md takes {{ticket.closing}}.
	if len(cfg.Warnings) != 1 || cfg.Warnings[0].Project != "acme-checkout" ||
		!strings.Contains(cfg.Warnings[0].Fix, "{{ticket.closing}}") {
		t.Errorf("Warnings = %v, want one, about acme-checkout's closing word", cfg.Warnings)
	}
	if len(cfg.Projects) != 2 {
		t.Fatalf("got %d projects, want 2", len(cfg.Projects))
	}

	tests := []struct {
		name     string
		agent    string
		model    string
		tracker  Tracker
		repos    []Repo
		workflow Workflow
	}{
		{
			name:    "acme-checkout",
			agent:   "claude", // from [defaults]
			model:   "opus",   // from [defaults]
			tracker: Tracker{Kind: "github", Board: &Board{Owner: "acme", Number: 7}},
			repos: []Repo{
				{Path: checkout, Base: "main", GitHub: GitHubRepo{"acme", "checkout"}},
				{Path: api, Base: "master", GitHub: GitHubRepo{"acme", "api"}},
			},
			workflow: Workflow{
				Name: "ship-feature", File: filepath.Join(dir, "workflows", "ship-feature.md"),
				Finish: FinishPR, AutoStart: false, MaxSessions: 1,
			},
		},
		{
			name:    "focus",
			agent:   "codex",
			model:   "", // [defaults] model is claude's
			tracker: Tracker{Kind: "github"},
			repos:   []Repo{{Path: focus, Base: "main", GitHub: GitHubRepo{"example", "focus"}}},
			workflow: Workflow{
				Name: "local-only", File: filepath.Join(dir, "workflows", "local-only.md"),
				Finish: FinishPush, AutoStart: true, MaxSessions: 2,
			},
		},
	}
	for i, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			p := cfg.Projects[i]
			if p.Name != tt.name || p.Agent != tt.agent || p.Model != tt.model {
				t.Errorf("project = %q agent %q model %q, want %q agent %q model %q",
					p.Name, p.Agent, p.Model, tt.name, tt.agent, tt.model)
			}
			if !reflect.DeepEqual(p.Tracker, tt.tracker) {
				t.Errorf("Tracker = %+v (board %+v), want %+v", p.Tracker, p.Tracker.Board, tt.tracker)
			}
			if !reflect.DeepEqual(p.Repos, tt.repos) {
				t.Errorf("Repos = %+v, want %+v", p.Repos, tt.repos)
			}
			if p.Workflow == nil {
				t.Fatal("Workflow is nil")
			}
			got := *p.Workflow
			got.Template = ""
			if got != tt.workflow {
				t.Errorf("Workflow = %+v, want %+v", got, tt.workflow)
			}
			if !strings.Contains(p.Workflow.Template, "Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}") ||
				strings.Contains(p.Workflow.Template, "---") {
				t.Errorf("Template = %q, want the text after the front matter", p.Workflow.Template)
			}
			if cfg.Project(tt.name) != &cfg.Projects[i] {
				t.Errorf("Project(%q) does not return it", tt.name)
			}
		})
	}
	if cfg.Project("nope") != nil {
		t.Error(`Project("nope") is not nil`)
	}
}

// TestLoadDefaults checks every default of a config.toml that sets only
// what it must.
func TestLoadDefaults(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "nvim"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, tt := range []struct{ editorEnv, wantEditor string }{
		{"hx", "hx"},
		{"", "nvim"},
	} {
		t.Run("EDITOR="+tt.editorEnv, func(t *testing.T) {
			home := fakeHome(t)
			t.Setenv("EDITOR", tt.editorEnv)
			repo := filepath.Join(home, "src", "app")
			gitRepo(t, repo, "git@github.com:acme/app.git")
			dir := dataDir(t, `
[[project]]
name    = "app"
tracker = { kind = "github" }
repos   = [{ path = "`+repo+`" }]
`, nil)
			cfg, err := Load(dir)
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if want := (Defaults{Agent: "claude", Model: "", Editor: tt.wantEditor, Terminal: "iterm2"}); cfg.Defaults != want {
				t.Errorf("Defaults = %+v, want %+v", cfg.Defaults, want)
			}
			if want := (Attached{DetachWindowMS: 500, DetachKey: "ctrl-]"}); cfg.Attached != want {
				t.Errorf("Attached = %+v, want %+v", cfg.Attached, want)
			}
			p := cfg.Projects[0]
			if p.Agent != "claude" || p.Model != "" {
				t.Errorf("agent %q model %q, want claude and no model", p.Agent, p.Model)
			}
			if p.Tracker.Board != nil {
				t.Errorf("Board = %+v, want none", p.Tracker.Board)
			}
			if want := []Repo{{Path: repo, Base: "main", GitHub: GitHubRepo{"acme", "app"}}}; !reflect.DeepEqual(p.Repos, want) {
				t.Errorf("Repos = %+v, want %+v", p.Repos, want)
			}
			if !reflect.DeepEqual(p.Workflow, DefaultWorkflow()) {
				t.Errorf("Workflow = %+v, want the built-in one", p.Workflow)
			}
		})
	}
}

func TestLoadAttachedAndDefaultsOverrides(t *testing.T) {
	fakeHome(t)
	dir := dataDir(t, `
[defaults]
agent = "codex"
model = "gpt-5"

[attached]
detach_window_ms = 750
detach_key = "ctrl-g"
`, nil)
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.Defaults.Agent != "codex" || cfg.Defaults.Model != "gpt-5" {
		t.Errorf("Defaults = %+v", cfg.Defaults)
	}
	if want := (Attached{DetachWindowMS: 750, DetachKey: "ctrl-g"}); cfg.Attached != want {
		t.Errorf("Attached = %+v, want %+v", cfg.Attached, want)
	}
	if len(cfg.Projects) != 0 {
		t.Errorf("Projects = %+v, want none", cfg.Projects)
	}
}

// TestLoadTerminal: [defaults] terminal is iTerm2 unless it names Terminal.app,
// and anything else is a problem with a fix.
func TestLoadTerminal(t *testing.T) {
	fakeHome(t)
	for _, tt := range []struct {
		name, config, want string
	}{
		{"default", "", "iterm2"},
		{"iterm2", "[defaults]\nterminal = \"iterm2\"\n", "iterm2"},
		{"terminal", "[defaults]\nterminal = \"terminal\"\n", "terminal"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(dataDir(t, tt.config, nil))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if cfg.Defaults.Terminal != tt.want {
				t.Errorf("Terminal = %q, want %q", cfg.Defaults.Terminal, tt.want)
			}
		})
	}
	t.Run("unknown", func(t *testing.T) {
		_, err := Load(dataDir(t, "[defaults]\nterminal = \"Terminal.app\"\n", nil))
		var problems Problems
		if !errors.As(err, &problems) || len(problems) != 1 {
			t.Fatalf("Load error = %v, want one problem", err)
		}
		p := problems[0]
		if want := `[defaults] terminal = "Terminal.app" is not a terminal Focus knows`; p.Message != want {
			t.Errorf("Message = %q, want %q", p.Message, want)
		}
		if !strings.Contains(p.Fix, `"iterm2" or "terminal"`) {
			t.Errorf("Fix = %q, want it to name both values", p.Fix)
		}
	})
}

// TestLoadMissingConfig: no config.toml means no projects, not an error (FR-045).
func TestLoadMissingConfig(t *testing.T) {
	fakeHome(t)
	t.Setenv("EDITOR", "")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "vim"), []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin)
	dir := t.TempDir()
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Projects) != 0 {
		t.Errorf("Projects = %+v, want none", cfg.Projects)
	}
	if cfg.File != filepath.Join(dir, "config.toml") {
		t.Errorf("File = %q", cfg.File)
	}
	if cfg.Defaults.Agent != "claude" || cfg.Defaults.Editor != "vim" || cfg.Attached.DetachWindowMS != 500 {
		t.Errorf("defaults not filled in: %+v %+v", cfg.Defaults, cfg.Attached)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("Load wrote %d entries into the data directory", len(entries))
	}
}

// TestLoadProblems has one case per validation rule. Each config has two
// projects, broken the same way, and every case must report both: problems
// are collected, not returned one at a time.
func TestLoadProblems(t *testing.T) {
	home := fakeHome(t)
	good := filepath.Join(home, "good")
	gitRepo(t, good, "git@github.com:acme/good.git")
	plain := filepath.Join(home, "plain")
	if err := os.MkdirAll(filepath.Join(plain, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	noOrigin := filepath.Join(home, "no-origin")
	gitRepo(t, noOrigin, "")
	localOrigin := filepath.Join(home, "local-origin")
	gitRepo(t, localOrigin, "/srv/git/local.git")
	if err := os.MkdirAll(filepath.Join(good, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, "file.txt")
	writeFile(t, file, "x")

	// project is a [[project]] for name, with good defaults that extra overrides.
	project := func(name, extra string) string {
		fields := map[string]string{
			"tracker": `{ kind = "github" }`,
			"repos":   `[{ path = "` + good + `" }]`,
		}
		var rest []string
		for _, line := range strings.Split(strings.TrimSpace(extra), "\n") {
			if k, v, ok := strings.Cut(line, "="); ok {
				k = strings.TrimSpace(k)
				if _, isDefault := fields[k]; isDefault {
					fields[k] = strings.TrimSpace(v)
					continue
				}
			}
			if line != "" {
				rest = append(rest, line)
			}
		}
		s := "\n[[project]]\nname = \"" + name + "\"\n"
		for _, k := range []string{"tracker", "repos"} {
			if fields[k] != "-" {
				s += k + " = " + fields[k] + "\n"
			}
		}
		return s + strings.Join(rest, "\n") + "\n"
	}
	two := func(extra string) string { return project("one", extra) + project("two", extra) }

	brokenWorkflow := map[string]string{"bad": "---\nfinish = \"merge\"\n---\nWork on {{ticket.title}}\n"}
	tests := []struct {
		name      string
		config    string
		workflows map[string]string
		want      string   // in every problem's message
		projects  []string // the problems' projects, in order
	}{
		{"missing repo path", two(`repos = [{ path = "` + filepath.Join(home, "gone") + `" }]`), nil, "does not exist", []string{"one", "two"}},
		{"not a git repo", two(`repos = [{ path = "` + plain + `" }]`), nil, "is not a git repository", []string{"one", "two"}},
		{"inside a git repo", two(`repos = [{ path = "` + filepath.Join(good, "sub") + `" }]`), nil, "not its top folder", []string{"one", "two"}},
		{"repo path is a file", two(`repos = [{ path = "` + file + `" }]`), nil, "is not a folder", []string{"one", "two"}},
		{"relative repo path", two(`repos = [{ path = "code/app" }]`), nil, "is relative", []string{"one", "two"}},
		{"repo without a path", two(`repos = [{ base = "main" }]`), nil, "has no path", []string{"one", "two"}},
		{"no repos", two(`repos = []`), nil, "has no repos", []string{"one", "two"}},
		{"no origin", two(`repos = [{ path = "` + noOrigin + `" }]`), nil, "has no origin remote", []string{"one", "two"}},
		{"origin not on GitHub", two(`repos = [{ path = "` + localOrigin + `" }]`), nil, "is not a GitHub repository URL", []string{"one", "two"}},
		{"duplicate project name", project("same", "") + project("same", "") + project("same", ""), nil, "already has this name", []string{"same", "same"}},
		{"project without a name", project("", "") + project("", ""), nil, "has no name", []string{"#1", "#2"}},
		{"unknown agent", two(`agent = "gpt"`), nil, `agent = "gpt" is not an agent`, []string{"one", "two"}},
		{"unknown default agent", "[defaults]\nagent = \"gpt\"\n" + project("one", ""), nil, `[defaults] agent = "gpt"`, []string{""}},
		{"unknown workflow", two(`workflow = "nope"`), nil, `workflow "nope" does not exist`, []string{"one", "two"}},
		{"workflow name with a slash", two(`workflow = "../escape"`), nil, "is not a workflow name", []string{"one", "two"}},
		// A broken workflow file is reported once, under the first project that names it.
		{"bad finish", project("one", `workflow = "bad"`) + project("two", `workflow = "bad"`) + project("three", `workflow = "bad"`), brokenWorkflow,
			`finish = "merge" is not a finish signal`, []string{"one"}},
		{"bad board", two(`tracker = { kind = "github", board = "acme" }`), nil, `board "acme" is not a board`, []string{"one", "two"}},
		{"bad board URL", two(`tracker = { kind = "github", board = "https://gitlab.com/orgs/acme/projects/7" }`), nil, "is not a GitHub Projects board URL", []string{"one", "two"}},
		{"no tracker", two(`tracker = -`), nil, "has no tracker", []string{"one", "two"}},
		{"unknown tracker", two(`tracker = { kind = "jira" }`), nil, `tracker kind "jira"`, []string{"one", "two"}},
		{"unknown key", two(`bsae = "master"`), nil, `unknown key "project.bsae"`, []string{""}},
		{"bad detach window", "[attached]\ndetach_window_ms = 0\n", nil, "detach_window_ms = 0", []string{""}},
		{"unknown terminal", "[defaults]\nterminal = \"kitty\"\n", nil, `[defaults] terminal = "kitty" is not a terminal Focus knows`, []string{""}},
		{"empty terminal", "[defaults]\nterminal = \"\"\n", nil, `[defaults] terminal = "" is not a terminal Focus knows`, []string{""}},
		{"empty detach key", "[attached]\ndetach_key = \"\"\n", nil, "detach_key is empty", []string{""}},
		{"invalid TOML", "[[project]\nname = 1\n", nil, "not valid TOML: line ", []string{""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := dataDir(t, tt.config, tt.workflows)
			cfg, err := Load(dir)
			if cfg != nil {
				t.Errorf("Load returned a config with problems")
			}
			var problems Problems
			if !errors.As(err, &problems) {
				t.Fatalf("Load error = %v (%T), want Problems", err, err)
			}
			var got []string
			for _, p := range problems {
				got = append(got, p.Project)
				if !strings.Contains(p.Message, tt.want) {
					t.Errorf("problem %q does not say %q", p.Message, tt.want)
				}
				if p.File == "" || !strings.HasPrefix(p.File, dir) {
					t.Errorf("problem %q names file %q, want one in %s", p.Message, p.File, dir)
				}
			}
			if !reflect.DeepEqual(got, tt.projects) {
				t.Errorf("problems for projects %q, want %q:\n%v", got, tt.projects, err)
			}
			if !strings.Contains(err.Error(), tt.want) {
				t.Errorf("Error() = %q, want it to say %q", err.Error(), tt.want)
			}
		})
	}
}

// TestLoadProblemsTogether puts one of each problem in one file, and checks
// that every one is reported, with its file, project and a fix.
func TestLoadProblemsTogether(t *testing.T) {
	home := fakeHome(t)
	good := filepath.Join(home, "good")
	gitRepo(t, good, "git@github.com:acme/good.git")
	dir := dataDir(t, `
[[project]]
name    = "a"
agent   = "gpt"
tracker = { kind = "github", board = "acme/x" }
repos   = [{ path = "~/missing" }, { path = "`+good+`" }]

[[project]]
name     = "a"
workflow = "finish"
tracker  = { kind = "github" }
repos    = [{ path = "`+good+`" }]

[[project]]
name     = "c"
workflow = "absent"
tracker  = { kind = "github" }
repos    = [{ path = "~" }]
`, map[string]string{"finish": "---\nfinish = \"later\"\n---\nGo.\n"})
	_, err := Load(dir)
	var problems Problems
	if !errors.As(err, &problems) {
		t.Fatalf("Load error = %v, want Problems", err)
	}
	want := []struct{ project, says, file string }{
		{"a", `agent = "gpt"`, "config.toml"},
		{"a", `board "acme/x"`, "config.toml"},
		{"a", "~/missing does not exist", "config.toml"},
		{"a", "already has this name", "config.toml"},
		{"a", `finish = "later"`, "finish.md"},
		{"c", `workflow "absent" does not exist`, "config.toml"},
		{"c", "~ is not a git repository", "config.toml"},
	}
	if len(problems) != len(want) {
		t.Fatalf("got %d problems, want %d:\n%v", len(problems), len(want), err)
	}
	for i, w := range want {
		p := problems[i]
		if p.Project != w.project || !strings.Contains(p.Message, w.says) || filepath.Base(p.File) != w.file {
			t.Errorf("problem %d = %+v, want project %q, file %s, saying %q", i, p, w.project, w.file, w.says)
		}
		if p.Fix == "" {
			t.Errorf("problem %d (%q) has no fix", i, p.Message)
		}
	}
}

func TestLoadWarnsDoneWithoutFocusDone(t *testing.T) {
	home := fakeHome(t)
	good := filepath.Join(home, "good")
	gitRepo(t, good, "git@github.com:acme/good.git")
	cfgText := `
[[project]]
name     = "p"
workflow = "w"
tracker  = { kind = "github" }
repos    = [{ path = "` + good + `" }]
`
	for _, tt := range []struct {
		name, text string
		warn       bool
	}{
		{"without", "---\nfinish = \"done\"\n---\nWork on it.\n", true},
		{"with", "---\nfinish = \"done\"\n---\nWork on it.\n\nWhen finished, run `focus done`.\n", false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(dataDir(t, cfgText, map[string]string{"w": tt.text}))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if got := len(cfg.Warnings) > 0; got != tt.warn {
				t.Fatalf("Warnings = %v, want warning %v", cfg.Warnings, tt.warn)
			}
			if tt.warn {
				w := cfg.Warnings[0]
				if w.Project != "p" || !strings.Contains(w.Message, "focus done") || filepath.Base(w.File) != "w.md" {
					t.Errorf("warning = %+v", w)
				}
			}
			if cfg.Projects[0].Workflow.Finish != FinishDone {
				t.Errorf("Finish = %q", cfg.Projects[0].Workflow.Finish)
			}
		})
	}
}

// TestLoadWarnsClosingWordBeforeNumber: with several repos, a workflow that
// closes the ticket by its bare number is warned about, and still loads (#132).
func TestLoadWarnsClosingWordBeforeNumber(t *testing.T) {
	home := fakeHome(t)
	for _, r := range []string{"web", "api"} {
		gitRepo(t, filepath.Join(home, r), "git@github.com:acme/"+r+".git")
	}
	const web, api = `{ path = "~/web" }`, `{ path = "~/api" }`
	project := func(name, workflow, repos string) string {
		s := "[[project]]\nname = \"" + name + "\"\ntracker = { kind = \"github\" }\nrepos = [" + repos + "]\n"
		if workflow != "" {
			s += "workflow = \"" + workflow + "\"\n"
		}
		return s
	}
	const fixes = "Say Fixes #{{ticket.number}}.\n"
	for _, tt := range []struct {
		name, config, text string
		want               []string // the projects warned about
	}{
		{"two repos", project("p", "w", web+","+api), fixes, []string{"p"}},
		{"one repo", project("p", "w", web), fixes, nil},
		{"the closing field", project("p", "w", web+","+api), "Say {{ticket.closing}}.\n", nil},
		{"the built-in workflow", project("p", "", web+","+api), fixes, nil},
		{"shared, one repo first", project("one", "w", web) + project("two", "w", web+","+api), fixes, []string{"two"}},
		{"shared by two, once a file", project("a", "w", web+","+api) + project("b", "w", web+","+api), fixes, []string{"a"}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(dataDir(t, tt.config, map[string]string{"w": tt.text}))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			var got []string
			for _, w := range cfg.Warnings {
				got = append(got, w.Project)
				if filepath.Base(w.File) != "w.md" || !strings.Contains(w.Message, "Fixes #{{ticket.number}}") ||
					!strings.Contains(w.Fix, "{{ticket.closing}}") {
					t.Errorf("warning = %+v", w)
				}
			}
			if !reflect.DeepEqual(got, tt.want) {
				t.Errorf("warned about %v, want %v", got, tt.want)
			}
		})
	}
}

// TestLoadRepoPathInOtherCase checks that a repo path typed in a different
// letter case from the folder on disk loads, on a case-insensitive
// filesystem such as macOS's default APFS. git reports the top folder in the
// case on disk, and the top-folder check must still see the same folder.
func TestLoadRepoPathInOtherCase(t *testing.T) {
	home := fakeHome(t)
	onDisk := filepath.Join(home, "Code", "Focus")
	gitRepo(t, onDisk, "git@github.com:acme/focus.git")
	typed := filepath.Join(home, "code", "focus")
	if _, err := os.Stat(typed); err != nil {
		t.Skipf("the filesystem under %s is case-sensitive: %v", home, err)
	}
	cfg, err := Load(dataDir(t, `
[[project]]
name    = "p"
tracker = { kind = "github" }
repos   = [{ path = "~/code/focus" }]
`, nil))
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	r := cfg.Projects[0].Repos[0]
	if r.Path != typed {
		t.Errorf("Path = %q, want %q as typed", r.Path, typed)
	}
	if r.GitHub.String() != "acme/focus" {
		t.Errorf("GitHub = %q, want acme/focus", r.GitHub.String())
	}
}

func TestSamePath(t *testing.T) {
	dir := t.TempDir()
	a := filepath.Join(dir, "a")
	b := filepath.Join(dir, "b")
	for _, d := range []string{a, b, filepath.Join(a, "sub")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(dir, "link")
	if err := os.Symlink(a, link); err != nil {
		t.Fatal(err)
	}
	missing := filepath.Join(dir, "missing")
	for _, tt := range []struct {
		name string
		x, y string
		want bool
	}{
		{"same path", a, a, true},
		{"unclean path", a, a + "/./", true},
		{"through a link", link, a, true},
		{"through a parent's link", filepath.Join(link, "sub"), filepath.Join(a, "sub"), true},
		{"other folder", a, b, false},
		{"parent and child", a, filepath.Join(a, "sub"), false},
		{"missing, same text", missing, missing + "/", true},
		{"missing and present", missing, a, false},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if got := SamePath(tt.x, tt.y); got != tt.want {
				t.Errorf("SamePath(%q, %q) = %v, want %v", tt.x, tt.y, got, tt.want)
			}
		})
	}
	// On a case-insensitive filesystem, a path in other case is the same folder.
	upper := filepath.Join(dir, "A")
	if _, err := os.Stat(upper); err == nil {
		if !SamePath(upper, a) {
			t.Errorf("SamePath(%q, %q) = false on a case-insensitive filesystem", upper, a)
		}
	}
}

func TestProblemError(t *testing.T) {
	p := Problem{File: "/d/config.toml", Project: "acme", Message: "repo ~/x does not exist", Fix: "fix the path"}
	if got, want := p.Error(), `/d/config.toml: project "acme": repo ~/x does not exist; fix the path`; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	p = Problem{File: "/d/config.toml", Message: "bad"}
	if got, want := p.Error(), "/d/config.toml: bad"; got != want {
		t.Errorf("Error() = %q, want %q", got, want)
	}
	ps := Problems{p, p}
	if got := ps.Error(); got != "/d/config.toml: bad\n/d/config.toml: bad" {
		t.Errorf("Problems.Error() = %q", got)
	}
}

// TestLoadModelsArePerAgent: [defaults] model is the default agent's, so a
// project on another agent gets its own model or none (Phase 2 plan
// decision 14).
func TestLoadModelsArePerAgent(t *testing.T) {
	home := fakeHome(t)
	repo := filepath.Join(home, "src", "app")
	gitRepo(t, repo, "git@github.com:acme/app.git")
	for _, tt := range []struct {
		name, defaults, project string
		agent, model            string
	}{
		{"default agent, default model", `model = "opus"`, ``, "claude", "opus"},
		{"default agent named, default model", `model = "opus"`, `agent = "claude"`, "claude", "opus"},
		{"default agent, its own model", `model = "opus"`, `model = "haiku"`, "claude", "haiku"},
		{"another agent, no model", `model = "opus"`, `agent = "codex"`, "codex", ""},
		{"another agent, its own model", `model = "opus"`, "agent = \"codex\"\nmodel = \"gpt-5.5\"", "codex", "gpt-5.5"},
		{"codex by default", "agent = \"codex\"\nmodel = \"gpt-5.5\"", ``, "codex", "gpt-5.5"},
		{"claude beside a codex default", "agent = \"codex\"\nmodel = \"gpt-5.5\"", `agent = "claude"`, "claude", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			cfg, err := Load(dataDir(t, "[defaults]\n"+tt.defaults+"\n\n[[project]]\nname = \"app\"\n"+tt.project+`
tracker = { kind = "github" }
repos   = [{ path = "`+repo+`" }]
`, nil))
			if err != nil {
				t.Fatalf("Load: %v", err)
			}
			if p := cfg.Projects[0]; p.Agent != tt.agent || p.Model != tt.model {
				t.Errorf("agent %q model %q, want %q and %q", p.Agent, p.Model, tt.agent, tt.model)
			}
		})
	}
}
