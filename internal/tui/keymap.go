package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mayusuk/focus/internal/config"
)

// helpScope is the scope of keymap.toml's [help], the keys of the help
// overlay. No action works there until that overlay is built.
const helpScope ViewID = "help"

// sectionScopes are the scopes of keymap.toml's sections. The peek panel is a
// pane of the Project view, so its keys live there (Phase 4, decision 3).
var sectionScopes = map[string]ViewID{
	"global": global, "projects": Projects, "project": Project, "peek": Project,
	"diff": Diff, "picker": Picker, "help": helpScope,
}

// keepsKey are the actions that must have a key in every view they work in
// (Phase 4, decision 4): from them the developer finds all the others.
var keepsKey = []string{"command-line", "help"}

// notYet are actions that plan.md's example of keymap.toml names, so a file
// may too, before Focus has them. Until then their keys do nothing.
var notYet = []string{"help"}

// KeymapShower is a view that shows what is wrong with keymap.toml.
type KeymapShower interface {
	ShowKeymapProblems(ps config.Problems)
}

// CheckKeymap says how many of Focus's actions km puts on other keys, or
// everything that is wrong with it, in which case none of it counts.
func CheckKeymap(km *config.Keymap) (changed int, problems config.Problems) {
	m, err := New(Options{Keymap: km, Views: Views(NewProjectsView(ProjectsOptions{}),
		NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{}))})
	if err != nil {
		return 0, config.Problems{{File: km.File, Message: err.Error()}}
	}
	return m.keymapChanged, m.keymapProblems
}

// keyLine is a line of keymap.toml with the scope its section stands for.
type keyLine struct {
	config.KeyLine
	scope ViewID
}

// binding is a key of an action in a scope; line is nil for a default one.
type binding struct {
	key    string
	action *Action
	line   *keyLine
}

// withKeymap returns def, the registry of the default keys, with km's changes
// for the router's views, and how many actions they put on other keys. With
// any problem it returns none of them: Focus never runs on half a file.
//
// The rules (Phase 4, decision 3): an action named in a section has there
// only the keys the file gives it; a key given to an action is taken from the
// one that had it there; and a key given to "" does nothing there. A view's
// section wins over [global], as a view's own default keys do.
func withKeymap(def *Registry, views []ViewID, km *config.Keymap) (*Registry, int, config.Problems) {
	problems := slices.Clone(km.Problems)
	var lines []*keyLine
	for _, l := range km.Lines {
		kl := &keyLine{KeyLine: l, scope: sectionScopes[l.Section]}
		if msg, fix := def.checkLine(kl, views); msg != "" {
			problems = append(problems, l.Problem(km.File, msg, fix))
			continue
		}
		if _, ok := def.byName[kl.Action]; !ok {
			kl.Action = "" // one of notYet
		}
		lines = append(lines, kl)
	}

	named := map[ViewID]map[string]bool{} // the actions each scope's lines name
	given := map[ViewID]map[string]bool{} // the keys they give
	for _, l := range lines {
		if named[l.scope] == nil {
			named[l.scope], given[l.scope] = map[string]bool{}, map[string]bool{}
		}
		named[l.scope][l.Action] = true
		given[l.scope][l.Key] = true
	}

	own := map[ViewID][]binding{}
	for _, a := range def.actions {
		for _, scope := range a.keyScopes() {
			everywhere := !scope.isOverlay() && named[global][a.Name]
			for _, key := range a.Keys {
				if !named[scope][a.Name] && !everywhere && !given[scope][key] {
					own[scope] = append(own[scope], binding{key: key, action: a})
				}
			}
		}
	}
	for _, l := range lines {
		if l.Action != "" {
			own[l.scope] = append(own[l.scope], binding{l.Key, def.byName[l.Action], l})
		}
	}
	// What each view has of the keys of every view: not those of an action its
	// own section names, nor those the section turns off.
	inherited := map[ViewID][]binding{}
	for _, v := range views {
		inherited[v] = []binding{}
		for _, b := range own[global] {
			if !named[v][b.action.Name] && !given[v][b.key] {
				inherited[v] = append(inherited[v], b)
			}
		}
	}

	problems = append(problems, clashes(km.File, own, inherited, views)...)

	r := &Registry{actions: def.actions, byName: def.byName, scopes: map[ViewID]*keyTable{}, inherited: map[ViewID]*keyTable{}}
	for scope, bs := range own {
		r.scopes[scope] = tableOf(bs)
	}
	for v, bs := range inherited {
		r.inherited[v] = tableOf(bs)
	}
	problems = append(problems, r.leftWithoutKey(def, views, lines, km.File)...)
	if len(problems) > 0 {
		return def, 0, problems
	}
	return r, r.changedFrom(def, views), nil
}

func tableOf(bs []binding) *keyTable {
	t := newKeyTable()
	for _, b := range bs {
		t.add(b.key, b.action)
	}
	return t
}

// checkLine says what is wrong with one line on its own, and the fix; msg is
// empty when nothing is.
func (r *Registry) checkLine(l *keyLine, views []ViewID) (msg, fix string) {
	strokes := strings.Fields(l.Key)
	if !l.scope.isOverlay() && slices.Contains(strokes, "ctrl+c") {
		return "Ctrl-C can't be changed in a view, where it says how to leave Focus", "use another key"
	}
	if slices.Contains(strokes[1:], "esc") {
		return "Esc drops the keys typed before it, so no longer key can have it", "use another key"
	}
	if l.Action == "" || slices.Contains(notYet, l.Action) && r.byName[l.Action] == nil {
		return "", ""
	}
	a, ok := r.byName[l.Action]
	if !ok {
		fix := "check its spelling: the command line completes the names with Tab"
		if near := r.nearest(l.Action); near != "" {
			fix = fmt.Sprintf("did you mean %q?", near)
		}
		return fmt.Sprintf("there is no action called %q", l.Action), fix
	}
	works := a.WorksIn(l.scope)
	if l.scope == global {
		works = !slices.ContainsFunc(views, func(v ViewID) bool { return !a.WorksIn(v) })
	}
	if works {
		return "", ""
	}
	var in []string
	for _, s := range config.KeymapSections {
		if scope := sectionScopes[s]; s != "peek" && scope != global && a.WorksIn(scope) {
			in = append(in, "["+s+"]")
		}
	}
	where := l.scope.where()
	if l.scope == global {
		where = "every view"
	}
	return fmt.Sprintf("%q doesn't work in %s", l.Action, where), "put the line under " + strings.Join(in, " or ")
}

// nearest is the action whose name has name's words, or starts as it does;
// empty when there isn't exactly one.
func (r *Registry) nearest(name string) string {
	name = strings.ToLower(strings.NewReplacer("_", "-", " ", "-").Replace(name))
	var found []string
	for _, a := range r.actions {
		if a.Name == name {
			return name
		}
		if len(name) >= 3 && (strings.HasPrefix(a.Name, name) || strings.HasPrefix(name, a.Name)) {
			found = append(found, a.Name)
		}
	}
	if len(found) != 1 {
		return ""
	}
	return found[0]
}

// clashes finds each key of the file that starts a longer key in the same
// place, or is started by a shorter one: only one of the two could be typed.
func clashes(file string, own, inherited map[ViewID][]binding, views []ViewID) config.Problems {
	var out config.Problems
	type pair struct {
		line  *keyLine
		other string
	}
	told := map[pair]bool{}
	check := func(a, b binding) {
		if len(b.key) < len(a.key) {
			a, b = b, a
		}
		if !strings.HasPrefix(b.key, a.key+" ") || a.line == nil && b.line == nil {
			return
		}
		// a is the shorter one.
		line, other := a.line, b
		msg := fmt.Sprintf("it starts the longer key %q, which is %s, so only one of them could be typed", b.key, b.action.Name)
		if line == nil {
			line, other = b.line, a
			msg = fmt.Sprintf("%q, which is %s, starts it, so only one of them could be typed", a.key, a.action.Name)
		}
		if at := (pair{line, other.key}); !told[at] {
			told[at] = true
			out = append(out, line.Problem(file, msg, fmt.Sprintf("choose another key, or give %s another one", other.action.Name)))
		}
	}
	scopes := make([]ViewID, 0, len(own))
	for s := range own {
		scopes = append(scopes, s)
	}
	slices.Sort(scopes)
	for _, s := range scopes {
		for i, a := range own[s] {
			for _, b := range own[s][i+1:] {
				check(a, b)
			}
		}
	}
	for _, v := range views {
		for _, a := range own[v] {
			for _, b := range inherited[v] {
				check(a, b)
			}
		}
	}
	return out
}

// leftWithoutKey finds the views in which lines leave an action of keepsKey
// with no key, and names the line that did it.
func (r *Registry) leftWithoutKey(def *Registry, views []ViewID, lines []*keyLine, file string) config.Problems {
	var out config.Problems
	for _, name := range keepsKey {
		var order []*keyLine
		in := map[*keyLine][]string{}
		for _, v := range views {
			had := def.KeysIn(v, name)
			if len(had) == 0 || len(r.KeysIn(v, name)) > 0 {
				continue
			}
			l := blame(name, v, had, lines)
			if in[l] == nil {
				order = append(order, l)
			}
			in[l] = append(in[l], v.where())
		}
		for _, l := range order {
			msg := fmt.Sprintf("%q is left with no key in %s", name, strings.Join(in[l], " and "))
			fix := fmt.Sprintf(`give it a key there that nothing else has: "key" = %q`, name)
			if l == nil {
				out = append(out, config.Problem{File: file, Message: msg, Fix: fix})
			} else {
				out = append(out, l.Problem(file, msg, fix))
			}
		}
	}
	return out
}

// blame is the line that left action name with no key in view v: one of the
// view's own that takes one of its keys, one that moves it, or one of every
// view's that takes its default key. had are the keys it had.
func blame(name string, v ViewID, had []string, lines []*keyLine) *keyLine {
	keys := slices.Clone(had)
	for _, l := range lines {
		if l.Action == name {
			keys = append(keys, l.Key)
		}
	}
	for _, is := range []func(l *keyLine) bool{
		func(l *keyLine) bool { return l.scope == v && l.Action != name && slices.Contains(keys, l.Key) },
		func(l *keyLine) bool { return (l.scope == v || l.scope == global) && l.Action == name },
		func(l *keyLine) bool { return l.scope == global && slices.Contains(keys, l.Key) },
	} {
		if i := slices.IndexFunc(lines, is); i >= 0 {
			return lines[i]
		}
	}
	return nil
}

// changedFrom counts the actions that have other keys than in def, in any
// view or overlay.
func (r *Registry) changedFrom(def *Registry, views []ViewID) int {
	scopes := slices.Clone(views)
	for s := range def.scopes {
		if s.isOverlay() {
			scopes = append(scopes, s)
		}
	}
	n := 0
	for _, a := range r.actions {
		if slices.ContainsFunc(scopes, func(s ViewID) bool {
			return !slices.Equal(r.KeysIn(s, a.Name), def.KeysIn(s, a.Name))
		}) {
			n++
		}
	}
	return n
}
