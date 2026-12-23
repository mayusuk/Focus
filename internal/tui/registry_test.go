package tui

import (
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func noop(*Model) tea.Cmd { return nil }

// TestEveryActionHasADefaultKey lists every registered action, the shell's
// and the views', and checks that each has a hint and a default key that
// reaches it in a view it works in, so every action can be done without
// the mouse (SC-004).
func TestEveryActionHasADefaultKey(t *testing.T) {
	m := newModel(t, Options{})
	views := []ViewID{Projects, Project, Diff, Help}
	actions := m.Registry().Actions()
	if len(actions) == 0 {
		t.Fatal("no actions registered")
	}
	for _, a := range actions {
		t.Logf("%-14s %-12q %s", a.Name, a.Keys, a.Hint)
		if a.Hint == "" {
			t.Errorf("%s has no hint", a.Name)
		}
		if len(a.Keys) == 0 || a.Keys[0] == "" {
			t.Errorf("%s has no default key", a.Name)
			continue
		}
		reached := false
		for _, v := range views {
			if !a.WorksIn(v) {
				continue
			}
			if key, ok := m.Registry().Key(v, a.Name); ok {
				reached = true
				if got, _ := m.Registry().Lookup(v, key); got == nil || got.Name != a.Name {
					t.Errorf("%s: key %q in the %s view runs %v", a.Name, key, v, got)
				}
			}
		}
		if !reached {
			t.Errorf("%s: no key reaches it in any view it works in", a.Name)
		}
	}
}

func TestNewRegistryRejects(t *testing.T) {
	ok := func(name string, keys ...string) Action {
		return Action{Name: name, Keys: keys, Hint: "h", Run: noop}
	}
	for _, tc := range []struct {
		name    string
		actions []Action
		says    string
	}{
		{"bad name", []Action{ok("Bad_Name", "x")}, "lower-case words"},
		{"empty name", []Action{ok("", "x")}, "lower-case words"},
		{"twice", []Action{ok("a", "x"), ok("a", "y")}, "registered twice"},
		{"no hint", []Action{{Name: "a", Keys: []string{"x"}, Run: noop}}, "no hint"},
		{"no handler", []Action{{Name: "a", Keys: []string{"x"}, Hint: "h"}}, "no handler"},
		{"no key", []Action{ok("a")}, "no key"},
		{"blank key", []Action{ok("a", "  ")}, "empty key"},
		{"one key twice", []Action{ok("a", "x"), ok("b", "x")}, `bound to both "a" and "b"`},
		{"prefix after", []Action{ok("a", "g"), ok("b", "g g")}, `starts with "g"`},
		{"prefix before", []Action{ok("a", "g g"), ok("b", "g")}, "starts a longer key"},
		{
			"keys where it doesn't work",
			[]Action{{Name: "a", Views: []ViewID{Project}, KeyViews: []ViewID{Diff}, Keys: []string{"x"}, Hint: "h", Run: noop}},
			"where it doesn't work",
		},
		{
			"an overlay that is a view",
			[]Action{{Name: "a", Overlays: []ViewID{Diff}, Keys: []string{"x"}, Hint: "h", Run: noop}},
			"which it isn't",
		},
		{
			"one key twice in an overlay",
			[]Action{
				{Name: "a", Overlays: []ViewID{Help}, Keys: []string{"x"}, Hint: "h", Run: noop},
				{Name: "b", Views: []ViewID{Help}, Keys: []string{"x"}, Hint: "h", Run: noop},
			},
			"in the help",
		},
		{
			"one key twice in a view",
			[]Action{
				{Name: "a", Views: []ViewID{Project}, Keys: []string{"x"}, Hint: "h", Run: noop},
				{Name: "b", Views: []ViewID{Project, Diff}, Keys: []string{"x"}, Hint: "h", Run: noop},
			},
			"in the project view",
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			_, err := NewRegistry(tc.actions...)
			if err == nil || !strings.Contains(err.Error(), tc.says) {
				t.Fatalf("NewRegistry error = %v, want one saying %q", err, tc.says)
			}
		})
	}
}

func TestNewRejectsAViewKeyThatClashes(t *testing.T) {
	v := newListView(Projects, 3)
	v.actions = []Action{{Name: "other-quit", Views: []ViewID{Projects}, Keys: []string{"q"}, Hint: "h", Run: noop}}
	if _, err := New(Options{Views: []View{v}}); err == nil || !strings.Contains(err.Error(), `"quit" and "other-quit"`) {
		t.Fatalf("New error = %v, want the q clash", err)
	}
}

func TestLookup(t *testing.T) {
	r, err := NewRegistry(
		Action{Name: "down", Keys: []string{"j", "down"}, Hint: "h", Run: noop},
		Action{Name: "top", Keys: []string{"g g"}, Hint: "h", Run: noop},
		Action{Name: "search-next", Keys: []string{"n"}, Hint: "h", Run: noop},
		// A view's own key wins over the same key in every view, as
		// the peek panel's n (deny) will.
		Action{Name: "deny", Views: []ViewID{Project}, Keys: []string{"n"}, Hint: "h", Run: noop},
		Action{Name: "quit", Keys: []string{"q"}, KeyViews: []ViewID{Projects}, Hint: "h", Run: noop},
		// A view's longer key wins over a shorter key in every view that
		// starts it: z z in the Diff view, against z everywhere.
		Action{Name: "zoom", Keys: []string{"z"}, Hint: "h", Run: noop},
		Action{Name: "center", Views: []ViewID{Diff}, Keys: []string{"z z"}, Hint: "h", Run: noop},
	)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		view ViewID
		keys string
		want string
		more bool
	}{
		{Projects, "j", "down", false},
		{Projects, "down", "down", false},
		{Projects, "g", "", true},
		{Projects, "g g", "top", false},
		{Projects, "g j", "", false},
		{Projects, "n", "search-next", false},
		{Project, "n", "deny", false},
		{Projects, "q", "quit", false},
		{Project, "q", "", false},
		{Diff, "x", "", false},
		{Projects, "z", "zoom", false},
		{Diff, "z", "", true},
		{Diff, "z z", "center", false},
		{Diff, "z j", "", false},
		{Projects, "z z", "", false},
	} {
		a, more := r.Lookup(tc.view, tc.keys)
		got := ""
		if a != nil {
			got = a.Name
		}
		if got != tc.want || more != tc.more {
			t.Errorf("Lookup(%s, %q) = %q, %v; want %q, %v", tc.view, tc.keys, got, more, tc.want, tc.more)
		}
	}
	if key, ok := r.Key(Project, "search-next"); ok {
		t.Errorf("Key(project, search-next) = %q, want none: deny takes n there", key)
	}
	if key, ok := r.Key(Project, "quit"); ok {
		t.Errorf("Key(project, quit) = %q, want none: q quits only on Projects", key)
	}
	if key, _ := r.Key(Projects, "quit"); key != "q" {
		t.Errorf("Key(projects, quit) = %q, want q", key)
	}
	if key, ok := r.Key(Diff, "zoom"); ok {
		t.Errorf("Key(diff, zoom) = %q, want none: z starts center's z z there", key)
	}
	if key, _ := r.Key(Projects, "zoom"); key != "z" {
		t.Errorf("Key(projects, zoom) = %q, want z", key)
	}
	if got := strings.Join(r.Names(Projects), " "); got != "down quit search-next top zoom" {
		t.Errorf("Names(projects) = %s", got)
	}
}

func TestKeyLabel(t *testing.T) {
	for key, want := range map[string]string{
		"j":             "j",
		"G":             "G",
		"g g":           "gg",
		"/":             "/",
		":":             ":",
		"enter":         "Enter",
		"esc":           "Esc",
		"tab":           "Tab",
		"shift+tab":     "Shift-Tab",
		"ctrl+w":        "Ctrl-W",
		"ctrl+]":        "Ctrl-]",
		"ctrl+c ctrl+c": "Ctrl-C Ctrl-C",
		"down":          "↓",
		"+":             "+",
	} {
		if got := KeyLabel(key); got != want {
			t.Errorf("KeyLabel(%q) = %q, want %q", key, got, want)
		}
	}
}
