package tui

import (
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ViewID names a view. It is also the scope of the key bindings that hold
// only in that view, as a section of keymap.toml is (sectionScopes; plan.md,
// Configuration).
type ViewID string

// The views of one router (spec.md, Views). The peek panel is a pane of the
// Project view, and help is an overlay.
const (
	Projects ViewID = "projects"
	Project  ViewID = "project"
	Diff     ViewID = "diff"
)

// The scopes of the overlays' keys: the dispatch picker's, those of the list of
// tickets to link a session to, and the help overlay's. They are not views of
// the router.
const (
	Picker ViewID = "picker"
	Link   ViewID = "link"
	Help   ViewID = "help"
)

// global is the scope of the keys bound in every view.
const global ViewID = ""

// isOverlay reports whether v is the scope of an overlay. An overlay takes
// every key while it is open, so only the actions that name its scope work
// there: those of every view don't.
func (v ViewID) isOverlay() bool { return v == Picker || v == Link || v == Help }

// where names scope v in an error.
func (v ViewID) where() string {
	switch {
	case v == global:
		return "every view"
	case v == Link:
		return "the link list"
	case v.isOverlay():
		return "the " + string(v)
	}
	return "the " + string(v) + " view"
}

// Action is one thing the developer can do, reached by its keys and by its
// name on the command line (FR-025, FR-026). Keys are data, so
// keymap.toml can rebind them (withKeymap), and the help overlay lists them.
type Action struct {
	// Name is what the command line runs, in lower case with hyphens, as in
	// plan.md's keymap: "jump-next-blocked", "mark-done".
	Name string
	// Views are the views the action works in; none means every view, but no
	// overlay.
	Views []ViewID
	// Overlays are the overlays the action works in, with its keys, beside
	// its views: the motions work in help too, as in any list.
	Overlays []ViewID
	// Keys are the action's default keys. The first is the one hints show;
	// any others are alternatives, such as the arrow keys. A key is one or
	// more keystrokes in Bubble Tea's names, separated by spaces: "j", "G",
	// "g g", "shift+tab", "ctrl+w".
	Keys []string
	// KeyViews are the views the keys are bound in, when that is fewer than
	// the views the action works in: quit works everywhere from the command
	// line, but q quits only on the Projects view. None means Views.
	KeyViews []ViewID
	// Hint is a short line saying what the action does, for the key hints
	// and the command line.
	Hint string
	// HintNow, when set, gives the key hint for what the key does right now,
	// or empty for Hint.
	HintNow func() string
	// KeyNow, when set, names the action that the keys run right now in this
	// one's place, or is empty for this one. The command line still runs this
	// one.
	KeyNow func() string
	// Run does the action. It runs on the UI goroutine and may change the
	// model; anything slow goes in the command it returns.
	Run func(m *Model) tea.Cmd
}

// WorksIn reports whether the action works in view v.
func (a *Action) WorksIn(v ViewID) bool {
	if v.isOverlay() && slices.Contains(a.Overlays, v) {
		return true
	}
	if len(a.Views) == 0 {
		return !v.isOverlay()
	}
	return slices.Contains(a.Views, v)
}

// hintNow is the action's key hint as things stand.
func (a *Action) hintNow() string {
	if a.HintNow != nil {
		if h := a.HintNow(); h != "" {
			return h
		}
	}
	return a.Hint
}

// keyScopes returns the scopes the action's keys are bound in.
func (a *Action) keyScopes() []ViewID {
	scopes := []ViewID{global}
	switch {
	case len(a.KeyViews) > 0:
		scopes = a.KeyViews
	case len(a.Views) > 0:
		scopes = a.Views
	}
	return slices.Concat(scopes, a.Overlays)
}

// Registry holds every action, and the key bindings their keys make. A key
// bound in a view's scope wins over the same key bound in every view, so a
// view can give a key its own meaning.
type Registry struct {
	actions []*Action
	byName  map[string]*Action
	// scopes are the keys bound in each scope.
	scopes map[ViewID]*keyTable
	// inherited are the keys of every view as they hold in one view, where
	// keymap.toml may have changed some; a view not in it has them all.
	inherited map[ViewID]*keyTable
}

// keyTable is the keys bound in one place.
type keyTable struct {
	// actions maps the key sequences to their actions, and prefixes holds
	// every sequence that starts a longer one ("g" for "g g").
	actions  map[string]*Action
	prefixes map[string]bool
	// keys are each action's keys by its name, in the order they were bound.
	keys map[string][]string
}

func newKeyTable() *keyTable {
	return &keyTable{actions: map[string]*Action{}, prefixes: map[string]bool{}, keys: map[string][]string{}}
}

func (t *keyTable) add(key string, a *Action) {
	t.actions[key] = a
	t.keys[a.Name] = append(t.keys[a.Name], key)
	strokes := strings.Fields(key)
	for i := 1; i < len(strokes); i++ {
		t.prefixes[strings.Join(strokes[:i], " ")] = true
	}
}

// lookup is Registry.Lookup in this table alone; a nil one has no keys.
func (t *keyTable) lookup(keys string) (a *Action, more bool) {
	if t == nil {
		return nil, false
	}
	if a, ok := t.actions[keys]; ok {
		return a, false
	}
	return nil, t.prefixes[keys]
}

// everyView is the table of the keys of every view, as they hold in view v.
func (r *Registry) everyView(v ViewID) *keyTable {
	if t, ok := r.inherited[v]; ok {
		return t
	}
	return r.scopes[global]
}

var actionName = regexp.MustCompile(`^[a-z][a-z0-9]*(-[a-z0-9]+)*$`)

// NewRegistry checks the actions and binds their keys. It fails on an
// action without a name, a hint, a key or a handler; on two actions with
// one name; and on two bindings of one key in one scope, or a key that
// starts another in its scope, since the longer one could never be typed.
func NewRegistry(actions ...Action) (*Registry, error) {
	r := &Registry{
		byName: map[string]*Action{},
		scopes: map[ViewID]*keyTable{},
	}
	for i := range actions {
		a := actions[i]
		if !actionName.MatchString(a.Name) {
			return nil, fmt.Errorf("tui: action %q: a name is lower-case words joined by hyphens", a.Name)
		}
		if _, dup := r.byName[a.Name]; dup {
			return nil, fmt.Errorf("tui: action %q is registered twice", a.Name)
		}
		if a.Hint == "" {
			return nil, fmt.Errorf("tui: action %q has no hint", a.Name)
		}
		if a.Run == nil {
			return nil, fmt.Errorf("tui: action %q has no handler", a.Name)
		}
		if len(a.Keys) == 0 {
			return nil, fmt.Errorf("tui: action %q has no key", a.Name)
		}
		for _, v := range a.Overlays {
			if !v.isOverlay() {
				return nil, fmt.Errorf("tui: action %q names %s as an overlay, which it isn't", a.Name, v.where())
			}
		}
		for _, v := range a.KeyViews {
			if !a.WorksIn(v) {
				return nil, fmt.Errorf("tui: action %q binds its keys in %s, where it doesn't work", a.Name, v.where())
			}
		}
		a.Keys = slices.Clone(a.Keys)
		for k, key := range a.Keys {
			norm := normalizeKey(key)
			if norm == "" {
				return nil, fmt.Errorf("tui: action %q has an empty key", a.Name)
			}
			a.Keys[k] = norm
		}
		p := &a
		r.actions = append(r.actions, p)
		r.byName[a.Name] = p
	}
	// Bind in a second pass, so a conflict names both actions.
	for _, a := range r.actions {
		for _, scope := range a.keyScopes() {
			for _, key := range a.Keys {
				if err := r.bind(scope, key, a); err != nil {
					return nil, err
				}
			}
		}
	}
	return r, nil
}

func (r *Registry) bind(scope ViewID, key string, a *Action) error {
	where := scope.where()
	t := r.scopes[scope]
	if t == nil {
		t = newKeyTable()
		r.scopes[scope] = t
	}
	if other, ok := t.actions[key]; ok {
		return fmt.Errorf("tui: key %q in %s is bound to both %q and %q", key, where, other.Name, a.Name)
	}
	if t.prefixes[key] {
		return fmt.Errorf("tui: key %q of %q in %s starts a longer key there", key, a.Name, where)
	}
	strokes := strings.Fields(key)
	for i := 1; i < len(strokes); i++ {
		prefix := strings.Join(strokes[:i], " ")
		if other, ok := t.actions[prefix]; ok {
			return fmt.Errorf("tui: key %q of %q in %s starts with %q, bound to %q", key, a.Name, where, prefix, other.Name)
		}
	}
	t.add(key, a)
	return nil
}

// normalizeKey joins a key's keystrokes with single spaces.
func normalizeKey(key string) string {
	return strings.Join(strings.Fields(key), " ")
}

// Actions returns every action, in the order they were registered.
func (r *Registry) Actions() []Action {
	out := make([]Action, len(r.actions))
	for i, a := range r.actions {
		out[i] = *a
	}
	return out
}

// Action returns the action called name.
func (r *Registry) Action(name string) (*Action, bool) {
	a, ok := r.byName[name]
	return a, ok
}

// Lookup finds what the keystrokes typed so far do in view v: the action
// they are bound to, or more, when they start a longer key, or neither. A
// binding in the view's scope wins over one in every view, and that holds
// for a longer key too: keys that start one of the view's own keys wait for
// more, even when they are a whole key in every view.
//
// An overlay's scope stands alone: a key it doesn't bind does nothing there.
func (r *Registry) Lookup(v ViewID, keys string) (a *Action, more bool) {
	if a, more := r.scopes[v].lookup(keys); a != nil || more || v.isOverlay() {
		return a, more
	}
	return r.everyView(v).lookup(keys)
}

// Key returns the key that reaches the named action in v, a view or an
// overlay's scope: the first of KeysIn. It returns false when none does.
func (r *Registry) Key(v ViewID, name string) (string, bool) {
	keys := r.KeysIn(v, name)
	if len(keys) == 0 {
		return "", false
	}
	return keys[0], true
}

// KeysIn returns every key that reaches the named action in v, a view or an
// overlay's scope, leaving out those that a view's own binding takes there;
// none when only the command line does.
func (r *Registry) KeysIn(v ViewID, name string) []string {
	a, ok := r.byName[name]
	if !ok || !a.WorksIn(v) {
		return nil
	}
	var out []string
	for _, t := range []*keyTable{r.scopes[v], r.everyView(v)} {
		if t == nil {
			continue
		}
		for _, key := range t.keys[name] {
			if got, _ := r.Lookup(v, key); got == a && !slices.Contains(out, key) {
				out = append(out, key)
			}
		}
	}
	return out
}

// Names returns the names of the actions that work in view v, sorted, for
// the command line's completion.
func (r *Registry) Names(v ViewID) []string {
	var out []string
	for _, a := range r.actions {
		if a.WorksIn(v) {
			out = append(out, a.Name)
		}
	}
	sort.Strings(out)
	return out
}

// KeyLabel is how a key is shown in hints: "gg", "G", "Enter", "Shift-Tab",
// "Ctrl-W".
func KeyLabel(key string) string {
	strokes := strings.Fields(key)
	sep := ""
	for i, s := range strokes {
		strokes[i] = strokeLabel(s)
		if len([]rune(strokes[i])) > 1 {
			sep = " "
		}
	}
	return strings.Join(strokes, sep)
}

var keyNames = map[string]string{
	"enter": "Enter", "esc": "Esc", "tab": "Tab", "space": "Space", "backspace": "Backspace",
	"up": "↑", "down": "↓", "left": "←", "right": "→", "home": "Home", "end": "End",
	"pgup": "PgUp", "pgdown": "PgDn", "delete": "Delete",
}

// functionKey is a key such as f1.
var functionKey = regexp.MustCompile(`^f[0-9]+$`)

func strokeLabel(s string) string {
	if s == "+" {
		return s
	}
	parts := strings.Split(s, "+")
	key := parts[len(parts)-1]
	if name, ok := keyNames[key]; ok {
		key = name
	} else if functionKey.MatchString(key) {
		key = strings.ToUpper(key)
	} else if len(parts) > 1 && len([]rune(key)) == 1 {
		key = strings.ToUpper(key)
	}
	mods := parts[:len(parts)-1]
	for i, m := range mods {
		if m != "" {
			mods[i] = strings.ToUpper(m[:1]) + m[1:]
		}
	}
	return strings.Join(append(mods, key), "-")
}
