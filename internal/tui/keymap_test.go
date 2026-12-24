package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
)

// keymapOf is keymap.toml with the given text, as Focus loads it.
func keymapOf(t *testing.T, text string) *config.Keymap {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "keymap.toml"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	return config.LoadKeymap(dir)
}

// mapped is a Model with Focus's views and the given keymap.toml.
func mapped(t *testing.T, text string) *Model {
	t.Helper()
	return newModel(t, Options{Keymap: keymapOf(t, text), Views: Views(NewProjectsView(ProjectsOptions{}),
		NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{}))})
}

var allScopes = []ViewID{Projects, Project, Diff, Picker, Link, Help}

// bound lists every key of every action, scope by scope.
func bound(r *Registry) []string {
	var out []string
	for _, s := range allScopes {
		for _, a := range r.Actions() {
			out = append(out, fmt.Sprintf("%s %s %q", s, a.Name, r.KeysIn(s, a.Name)))
		}
	}
	return out
}

// runs checks what keys run: "project x" to an action's name, "" for none
// and "…" for the start of a longer key.
func runs(t *testing.T, m *Model, want map[string]string) {
	t.Helper()
	for at, name := range want {
		scope, key, _ := strings.Cut(at, " ")
		got := ""
		if a, more := m.reg.Lookup(ViewID(scope), key); a != nil {
			got = a.Name
		} else if more {
			got = "…"
		}
		if got != name {
			t.Errorf("%s runs %q, want %q", at, got, name)
		}
	}
}

func requireNoProblems(t *testing.T, m *Model) {
	t.Helper()
	if len(m.keymapProblems) > 0 {
		t.Fatalf("problems:\n%v", m.keymapProblems)
	}
}

// TestKeymapMovesAttach is US11.5: with x = attach, x attaches, a does
// nothing, and the hints and texts show x.
func TestKeymapMovesAttach(t *testing.T) {
	st := newStore(t)
	sessions := peekStates()
	seedSessions(t, st, sessions...)
	att := &fakeAttach{}
	var heard []string
	pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, Steer: &fakeSteer{st: st},
		Capture: (&fakeCapture{}).capture, Attach: att})
	m := newModel(t, Options{Store: st, Now: func() time.Time { return tNow },
		Views:     Views(NewProjectsView(ProjectsOptions{Dir: goldenDir}), pv, NewDiffView(DiffOptions{})),
		Keymap:    keymapOf(t, "[project]\n\"x\" = \"attach\"\n"),
		KeyAction: func(name string) { heard = append(heard, name) }})
	requireNoProblems(t, m)
	m.Update(tea.WindowSizeMsg{Width: 250, Height: 60})
	pv.ShowProject("api")
	pv.SetConfig(apiConfig(), nil)
	m.Open(Project)
	m.Update(m.reload(false)())

	m.Update(keyMsg("a"))
	if len(heard) != 0 {
		t.Errorf("a ran %v, want nothing", heard)
	}
	m.Update(keyMsg("x"))
	if !slices.Equal(heard, []string{"attach"}) {
		t.Errorf("x ran %v, want attach", heard)
	}
	if hints := ansi.Strip(m.hintLine()); slices.Contains(pv.Hints(), "attach") && !strings.Contains(hints, "x attach") {
		t.Errorf("the hints don't show x: %q", hints)
	}
	if got := m.keys().Text(Project, "attach with {attach}"); got != "attach with x" {
		t.Errorf("a text says %q", got)
	}
	// A text of the panel that names the key: the permission Focus doesn't hold.
	if got := m.keys().Text(Project, MoreChoicesText); !strings.Contains(got, "x") || strings.Contains(got, "attach with a") {
		t.Errorf("the panel says %q", got)
	}
}

// TestKeymapPlanExample: plan.md's own example changes no key.
func TestKeymapPlanExample(t *testing.T) {
	km := config.LoadKeymap(filepath.Join("..", "config", "testdata", "plan-keymap"))
	changed, problems := CheckKeymap(km)
	if changed != 0 || len(problems) > 0 {
		t.Fatalf("%d changed, problems %v", changed, problems)
	}
	m := newModel(t, Options{Keymap: km, Views: Views(NewProjectsView(ProjectsOptions{}),
		NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{}))})
	if got, want := bound(m.reg), bound(defaultKeys().reg); !slices.Equal(got, want) {
		t.Errorf("the keys are\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// TestKeymapReadmeExample: the README's example loads and does what its
// comments say.
func TestKeymapReadmeExample(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, section, _ := strings.Cut(string(readme), "### Change the keys")
	_, section, _ = strings.Cut(section, "```toml\n")
	text, _, ok := strings.Cut(section, "```")
	if !ok {
		t.Fatal("the README has no example of keymap.toml")
	}
	m := mapped(t, text)
	requireNoProblems(t, m)
	runs(t, m, map[string]string{"project x": "attach", "project a": "", "project g d": "diff", "project g g": "top",
		"project ctrl+r": "refresh", "project X": ""})
}

// TestKeymapMovesEveryAction gives each action of the registry, the picker's
// included, a key of its own through the file, first all at once and then
// one at a time, and checks that this key and no other reaches it.
func TestKeymapMovesEveryAction(t *testing.T) {
	sections := map[ViewID]string{global: "global", Projects: "projects", Project: "project", Diff: "diff", Picker: "picker", Link: "link", Help: "help"}
	check := func(m *Model, a *Action, key string) {
		t.Helper()
		requireNoProblems(t, m)
		reached := false
		for _, s := range allScopes {
			keys := m.reg.KeysIn(s, a.Name)
			if len(keys) > 0 {
				reached = true
			}
			if len(keys) > 0 && !slices.Equal(keys, []string{key}) {
				t.Errorf("%s in %s has the keys %q, want %q alone", a.Name, s, keys, key)
			}
			for _, old := range a.Keys {
				if got, _ := m.reg.Lookup(s, old); got != nil && got.Name == a.Name {
					t.Errorf("%s in %s still runs %s", old, s, a.Name)
				}
			}
		}
		if !reached {
			t.Errorf("no key reaches %s", a.Name)
		}
	}
	var all strings.Builder
	actions := defaultKeys().reg.actions
	key := func(i int) string { return string(rune('А' + i)) }
	line := func(i int) string {
		var b strings.Builder
		for _, s := range actions[i].keyScopes() {
			fmt.Fprintf(&b, "%s.%q = %q\n", sections[s], key(i), actions[i].Name)
		}
		return b.String()
	}
	for i, a := range actions {
		all.WriteString(line(i))
		check(mapped(t, line(i)), a, key(i))
	}
	m := mapped(t, all.String())
	for i, a := range actions {
		check(m, a, key(i))
	}
	if m.keymapChanged != len(actions) {
		t.Errorf("%d actions changed, want all %d", m.keymapChanged, len(actions))
	}
}

// TestKeymapRules: what the lines of a file that has no problem do.
func TestKeymapRules(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		changed    int
		want       map[string]string
	}{
		{"swap", "[project]\n\"a\" = \"diff\"\n\"D\" = \"attach\"\n", 2, map[string]string{"project a": "diff", "project D": "attach"}},
		{"swap, other order", "[project]\n\"D\" = \"attach\"\n\"a\" = \"diff\"\n", 2, map[string]string{"project a": "diff", "project D": "attach"}},
		{"taken from its old action", "[project]\n\"a\" = \"diff\"\n", 2, map[string]string{"project a": "diff", "project D": ""}},
		{"two keys", "[project]\n\"x\" = \"attach\"\n\"a\" = \"attach\"\n", 1, map[string]string{"project a": "attach", "project x": "attach"}},
		{"off", "[project]\n\"a\" = \"\"\n", 1, map[string]string{"project a": ""}},
		{"off in one view", "[project]\n\"z\" = \"\"\n", 1, map[string]string{"project z": "", "diff z": "zoom"}},
		{"off with the key it hid", "[peek]\n\"n\" = \"\"\n", 1, map[string]string{"project n": "", "diff n": "search-next"}},
		{"every view's action in one view", "[project]\n\"t\" = \"top\"\n", 1,
			map[string]string{"project t": "top", "project g": "", "project home": "", "diff g": "…", "diff g g": "top", "diff t": ""}},
		{"every view, freeing the default of one", "[global]\n\"Q\" = \"quit\"\n", 1,
			map[string]string{"projects Q": "quit", "projects q": "", "project Q": "quit", "diff Q": "quit", "diff q": "close-diff"}},
		{"a view's key wins over every view's", "[global]\n\"a\" = \"zoom\"\n", 1, map[string]string{"project a": "attach", "diff a": "zoom", "diff z": ""}},
		{"longer key", "[project]\n\"g d\" = \"diff\"\n", 1,
			map[string]string{"project g": "…", "project g d": "diff", "project g g": "top", "project D": ""}},
		{"shorter key once the longer moves", "[project]\n\"g\" = \"diff\"\n\"t\" = \"top\"\n", 2, map[string]string{"project g": "diff", "project t": "top"}},
		{"picker", "[picker]\n\"ctrl-c\" = \"picker-start\"\n\"q\" = \"picker-cancel\"\n", 2,
			map[string]string{"picker ctrl+c": "picker-start", "picker q": "picker-cancel", "picker esc": "", "picker enter": ""}},
		{"link list", "[link]\n\"x\" = \"link-cancel\"\n\"space\" = \"link-choose\"\n\"n\" = \"down\"\n", 4,
			map[string]string{"link x": "link-cancel", "link esc": "", "link space": "link-choose", "link enter": "", "link n": "down", "link j": "", "help j": "down"}},
		{"help elsewhere", "[global]\n\"f1\" = \"help\"\n[help]\n", 1, map[string]string{"project f1": "help", "project ?": "", "help ?": "help"}},
		{"help closes with its own key alone", "[help]\n\"q\" = \"\"\n\"esc\" = \"\"\n\"ctrl-c\" = \"\"\n", 1,
			map[string]string{"help q": "", "help esc": "", "help ctrl+c": "", "help ?": "help"}},
		{"overlays' keys elsewhere", "[picker]\n\"f1\" = \"help\"\n\"?\" = \"picker-start\"\n[help]\n\"f1\" = \"help\"\n\";\" = \"command-line\"\n", 3,
			map[string]string{"picker f1": "help", "picker ?": "picker-start", "help f1": "help", "help ?": "", "help ;": "command-line", "help :": "", "project ?": "help"}},
		{"every view's line leaves the overlays alone", "[global]\n\"f1\" = \"help\"\n\"?\" = \"\"\n", 1,
			map[string]string{"project f1": "help", "project ?": "", "picker ?": "help", "help ?": "help"}},
		{"command line elsewhere", "[global]\n\";\" = \"command-line\"\n", 1, map[string]string{"project ;": "command-line", "project :": ""}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mapped(t, tc.text)
			requireNoProblems(t, m)
			runs(t, m, tc.want)
			if m.keymapChanged != tc.changed {
				t.Errorf("%d actions changed, want %d", m.keymapChanged, tc.changed)
			}
		})
	}
}

// TestKeymapProblems: with any problem, every key is the default one, and the
// problem names the file, the line and a fix.
func TestKeymapProblems(t *testing.T) {
	defaults := bound(defaultKeys().reg)
	const good = "[diff]\n\"x\" = \"refresh-diff\"\n" // which must not count either
	for _, tc := range []struct {
		name, text string
		says       []string
	}{
		{"unknown action", "[project]\n\"x\" = \"atach\"\n", []string{`[project] "x": there is no action called "atach"`}},
		{"action of another view", "[projects]\n\"x\" = \"attach\"\n", []string{`[projects] "x": "attach" doesn't work in the projects view`}},
		{"not in every view", "[global]\n\"x\" = \"attach\"\n", []string{`[global] "x": "attach" doesn't work in every view`}},
		{"not in the picker", "[picker]\n\"x\" = \"down\"\n", []string{`[picker] "x": "down" doesn't work in the picker`}},
		{"not in help", "[help]\n\"x\" = \"attach\"\n", []string{`[help] "x": "attach" doesn't work in the help`}},
		{"starts a default key", "[project]\n\"g\" = \"diff\"\n", []string{`[project] "g": it starts the longer key "g g", which is top`}},
		{"starts a default key everywhere", "[global]\n\"g\" = \"zoom\"\n", []string{`[global] "g": it starts the longer key "g g"`}},
		{"started by a default key", "[project]\n\"a b\" = \"diff\"\n", []string{`[project] "a b": "a", which is attach, starts it`}},
		{"started by every view's key", "[project]\n\"z z\" = \"diff\"\n", []string{`[project] "z z": "z", which is zoom, starts it`}},
		{"both from the file", "[picker]\n\"x\" = \"picker-start\"\n\"x y\" = \"picker-cancel\"\n", []string{`[picker] "x": it starts the longer key "x y"`}},
		{"ctrl-c", "[project]\n\"ctrl-c\" = \"stop\"\n", []string{`[project] "ctrl-c": Ctrl-C can't be changed`}},
		{"esc in a longer key", "[project]\n\"x esc\" = \"stop\"\n", []string{`[project] "x esc": Esc drops the keys`}},
		{"command line off", "[global]\n\":\" = \"\"\n",
			[]string{`[global] ":": "command-line" is left with no key in the projects view and the project view and the diff view`}},
		{"command line taken", "[project]\n\":\" = \"peek\"\n", []string{`[project] ":": "command-line" is left with no key in the project view`}},
		{"command line hidden", "[global]\n\"d\" = \"command-line\"\n", []string{`[global] "d": "command-line" is left with no key in the project view`}},
		{"help hidden", "[global]\n\"d\" = \"help\"\n", []string{`[global] "d": "help" is left with no key in the project view`}},
		{"help off in the picker", "[picker]\n\"?\" = \"\"\n", []string{`[picker] "?": "help" is left with no key in the picker`}},
		{"help taken in the picker", "[picker]\n\"?\" = \"picker-start\"\n", []string{`[picker] "?": "help" is left with no key in the picker`}},
		{"help off in help", "[help]\n\"?\" = \"\"\n", []string{`[help] "?": "help" is left with no key in the help`}},
		{"command line off in help", "[help]\n\":\" = \"\"\n", []string{`[help] ":": "command-line" is left with no key in the help`}},
		{"off in help, moved in every view", "[global]\n\";\" = \"command-line\"\n[help]\n\":\" = \"\"\n",
			[]string{`[help] ":": "command-line" is left with no key in the help`}},
		{"nothing cancels the picker", "[picker]\n\"esc\" = \"\"\n\"ctrl-c\" = \"\"\n", []string{`[picker] "esc": "picker-cancel" is left with no key in the picker`}},
		{"nothing cancels the link list", "[link]\n\"esc\" = \"\"\n\"ctrl-c\" = \"\"\n", []string{`[link] "esc": "link-cancel" is left with no key in the link list`}},
		{"nothing closes help", "[help]\n\"q\" = \"\"\n\"esc\" = \"\"\n\"ctrl-c\" = \"\"\n\"?\" = \"\"\n",
			[]string{`[help] "?": "help" is left with no key in the help`}},
		{"not TOML", "[project\n", []string{"not valid TOML"}},
		{"loader's", "[project]\n\"cmd-x\" = \"attach\"\n", []string{`[project] "cmd-x": a terminal can't send`}},
		{"several", "[nope]\n[project]\n\"cmd-x\" = \"attach\"\n\"x\" = \"atach\"\n\"g\" = \"diff\"\n[global]\n\":\" = \"\"\n",
			[]string{"[nope]", `[project] "cmd-x"`, `[project] "x"`, `[project] "g"`, `[global] ":"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			text := tc.text
			if tc.name != "not TOML" {
				text = good + text
			}
			m := mapped(t, text)
			if len(m.keymapProblems) != len(tc.says) {
				t.Fatalf("problems:\n%v\nwant %d", m.keymapProblems, len(tc.says))
			}
			for i, p := range m.keymapProblems {
				if !strings.Contains(p.Message, tc.says[i]) || p.Fix == "" || filepath.Base(p.File) != "keymap.toml" {
					t.Errorf("problem %+v, want one saying %q, with the file and a fix", p, tc.says[i])
				}
			}
			if got := bound(m.reg); !slices.Equal(got, defaults) || m.keymapChanged != 0 {
				t.Errorf("the keys aren't the default ones, whole; %d changed", m.keymapChanged)
			}
		})
	}
}

// TestKeymapSuggests: a slip in an action's name gets the name it is near.
func TestKeymapSuggests(t *testing.T) {
	for name, want := range map[string]string{"mark_done": "mark-done", "Attach": "attach", "jump": "jump-next-blocked", "xyzzy": ""} {
		if got := defaultKeys().reg.nearest(name); got != want {
			t.Errorf("nearest(%q) = %q, want %q", name, got, want)
		}
	}
}

// TestKeymapProblemsOnProjects: the Projects view shows the problems above
// the projects, and the checks don't list them again.
func TestKeymapProblemsOnProjects(t *testing.T) {
	km := keymapOf(t, "[project]\n\"x\" = \"atach\"\n\"g\" = \"diff\"\n")
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1), Now: func() time.Time { return tNow }})
	p := start(t, Options{Store: newStore(t), Views: Views(v, NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{})), Keymap: km}, 120, 30)
	p.waitSettled(v)
	s := p.screen()
	for _, want := range []string{
		"Every key is the default one: " + km.File + " has problems.",
		`✗ [project] "x": there is no action called "atach"`,
		`✗ [project] "g": it starts the longer key "g g", which is top`,
		"fix: check its spelling",
		"leave Focus and open it again",
		"api",
	} {
		if !showsUnwrapped(s, want) {
			t.Errorf("the screen doesn't show %q:\n%s", want, s)
		}
	}
	// The program still renders the view, so only its goroutine may change it.
	var ps []core.Check
	p.look(func(*Model) {
		v.checks, v.showWarnings = []core.Check{{Name: core.CheckKeymap, Status: core.CheckWarning}}, true
		ps = v.problems()
	})
	if len(ps) != 0 {
		t.Errorf("the checks list the keymap too: %v", ps)
	}
}
