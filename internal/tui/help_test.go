package tui

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// helpScopes are where help opens: every view, and the picker.
var helpScopes = []ViewID{Projects, Project, Diff, Picker}

// at shows scope: its view, or the picker over the Project view.
func (r *router) at(scope ViewID) {
	if scope == Picker {
		r.m.GoTo(Project)
		r.openPicker()
		return
	}
	r.m.GoTo(scope)
}

// run presses key and handles what its command found, for a command that is
// one read.
func (r *router) run(key string) {
	r.t.Helper()
	_, cmd := r.m.Update(keyMsg(key))
	if cmd == nil {
		r.t.Fatalf("%s started nothing", key)
	}
	r.m.Update(cmd())
}

// openedHelp is the open help overlay, nil when there is none.
func (r *router) openedHelp() *help {
	h, _ := r.m.Overlay().(*help)
	return h
}

// helpRowsOf are help's rows, without the headings.
func helpRowsOf(h *help) []helpRow {
	var out []helpRow
	for _, row := range h.list.Rows() {
		if hr, ok := row.(helpRow); ok {
			out = append(out, hr)
		}
	}
	return out
}

// TestHelpListsTheRegistry: for each view and the picker, help lists exactly
// the actions that work there, each with every key that reaches it and its
// hint, whatever the keys are, and then the keys while attached.
func TestHelpListsTheRegistry(t *testing.T) {
	st := newStore(t)
	for name, rebind := range map[string]func() func(*Action){
		"default keys":       func() func(*Action) { return nil },
		"moved keys":         func() func(*Action) { fn, _ := moved(); return fn },
		"some without a key": func() func(*Action) { return noKey("dispatch", "open-file") },
	} {
		for _, scope := range helpScopes {
			r := newRouter(t, st, rebind())
			r.at(scope)
			key, ok := r.m.reg.Key(scope, "help")
			if !ok {
				t.Fatalf("%s: help has no key in %s", name, scope.where())
			}
			r.press(key)
			h := r.openedHelp()
			if h == nil {
				t.Fatalf("%s: %q opened no help in %s", name, key, scope.where())
			}
			want := map[string]string{}
			for _, a := range r.m.reg.Actions() {
				if !a.WorksIn(scope) {
					continue
				}
				var labels []string
				for _, k := range a.Keys {
					if got, _ := r.m.reg.Lookup(scope, k); got != nil && got.Name == a.Name {
						labels = append(labels, KeyLabel(k))
					}
				}
				if want[a.Name] = strings.Join(labels, "  "); len(labels) == 0 {
					want[a.Name] = ":" + a.Name
				}
			}
			rows := helpRowsOf(h)
			attached := rows[len(rows)-3:]
			for _, row := range rows[:len(rows)-3] {
				a, ok := r.m.reg.Action(row.name)
				if keys, listed := want[row.name]; !ok || !listed || row.keys != keys || row.hint != a.Hint {
					t.Errorf("%s, %s: row %q %q %q, want keys %q", name, scope.where(), row.keys, row.name, row.hint, keys)
				}
				delete(want, row.name)
			}
			if len(want) > 0 {
				t.Errorf("%s: help in %s leaves out %v", name, scope.where(), want)
			}
			for i, keys := range []string{"Ctrl-C", "Ctrl-C twice", "Ctrl-]"} {
				if attached[i].keys != keys || attached[i].name != "" {
					t.Errorf("attached key %d is %+v, want %s", i, attached[i], keys)
				}
			}
		}
	}
}

// TestHelpGroups: the view's own keys come first, then those of every view,
// then the attached ones.
func TestHelpGroups(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	for scope, want := range map[ViewID][]string{
		Projects: {"Projects view", "open-project", "Every view", "down", "While attached to a session", ""},
		Project:  {"Project view", "back", "Every view", "down", "While attached to a session", ""},
		Diff:     {"Diff view", "back", "Every view", "down", "While attached to a session", ""},
		Picker:   {"Dispatch picker", "picker-start", "Here and in every view", "help", "While attached to a session", ""},
	} {
		r.at(scope)
		r.press("?")
		var got []string
		for _, row := range r.openedHelp().list.Rows() {
			switch row := row.(type) {
			case NoteRow:
				if row.Label != "" {
					got = append(got, row.Label)
				}
			case helpRow:
				if len(got)%2 == 1 {
					got = append(got, row.name)
				}
			}
		}
		if !slices.Equal(got, want) {
			t.Errorf("%s: groups and their first actions %q, want %q", scope.where(), got, want)
		}
		r.settle()
		r.settle()
	}
}

// TestHelpKeyNow: on the Projects view help gives D to the action it runs on
// the row selected: diff on one of the Other sessions, and doctor on a project.
func TestHelpKeyNow(t *testing.T) {
	r, _ := outsideRouter(t, nil, otherOutside)
	r.m.GoTo(Projects)
	r.load()
	for _, tc := range []struct {
		on           string
		diff, doctor string
	}{
		{otherKey, "D", ":doctor"},
		{"", ":diff", "D"},
	} {
		if tc.on != "" {
			r.on(tc.on)
		} else {
			r.press("g", "g")
		}
		r.press("?")
		got := map[string]string{}
		for _, row := range helpRowsOf(r.openedHelp()) {
			got[row.name] = row.keys
		}
		if got["diff"] != tc.diff || got["doctor"] != tc.doctor {
			t.Errorf("on %q help has %q for diff and %q for doctor, want %q and %q", tc.on, got["diff"], got["doctor"], tc.diff, tc.doctor)
		}
		r.press("?")
	}
}

// TestHelpAttachedKey: the detach key is the config's, and stays the last good
// one while the config is broken, as for an attach.
func TestHelpAttachedKey(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	detach := func() string {
		r.press("?")
		defer r.press("?")
		rows := helpRowsOf(r.openedHelp())
		return rows[len(rows)-1].keys
	}
	cfg := apiConfig()
	cfg.Attached = config.Attached{DetachKey: "alt-x"}
	r.project.SetConfig(cfg, nil)
	if got := detach(); got != "Alt-X" {
		t.Errorf("the detach key is %q, want the config's Alt-X", got)
	}
	r.project.SetConfig(nil, fmt.Errorf("broken"))
	if got := detach(); got != "Alt-X" {
		t.Errorf("with a broken config the detach key is %q, want Alt-X still", got)
	}
	for key, want := range map[string]string{"ctrl-]": "Ctrl-]", " Ctrl-A ": "Ctrl-A", "f12": "F12", `ctrl-\`: `Ctrl-\`, "alt-1": "Alt-1"} {
		if got := configKeyLabel(key); got != want {
			t.Errorf("configKeyLabel(%q) = %q, want %q", key, got, want)
		}
	}
	// A router with no view that reads the config names the default.
	if got := newModel(t, Options{}).attachedKeys().DetachKey; got != config.DefaultDetachKey {
		t.Errorf("without a config the detach key is %q", got)
	}
}

// TestHelpAttachedKeyFromKeymap: help names the detach key an attach binds,
// with keymap.toml's over the config's, before a config has loaded too. A file
// with a problem doesn't count.
func TestHelpAttachedKeyFromKeymap(t *testing.T) {
	const inKeymap = "[attached]\ndetach_key = \"ctrl-o\"\n"
	const problem = "[project]\n\"x\" = \"atach\"\n"
	for _, tc := range []struct{ name, keymap, inConfig, want string }{
		{"neither", "", "", "Ctrl-]"},
		{"config alone", "", "ctrl-g", "Ctrl-G"},
		{"keymap, no config yet", inKeymap, "", "Ctrl-O"},
		{"both", inKeymap, "ctrl-g", "Ctrl-O"},
		{"keymap with a problem", inKeymap + problem, "ctrl-g", "Ctrl-G"},
		{"keymap with a problem, no config yet", inKeymap + problem, "", "Ctrl-]"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mapped(t, tc.keymap)
			if tc.inConfig != "" {
				cfg := apiConfig()
				cfg.Attached.DetachKey = tc.inConfig
				m.views[Project].(*ProjectView).SetConfig(cfg, nil)
			}
			m.Update(keyMsg("?"))
			h, ok := m.Overlay().(*help)
			if !ok {
				t.Fatal("? opened no help")
			}
			rows := helpRowsOf(h)
			if got := rows[len(rows)-1].keys; got != tc.want {
				t.Errorf("help says %q comes back to Focus, want %q", got, tc.want)
			}
		})
	}
}

// TestHelpNamesRunFromTheCommandLine: every name help shows runs from the
// command line, opened in the view or in help itself, which it closes
// (US11.3).
func TestHelpNamesRunFromTheCommandLine(t *testing.T) {
	var ran []string
	st := newStore(t)
	r := newRouter(t, st, func(a *Action) {
		name, run := a.Name, a.Run
		a.Run = func(m *Model) tea.Cmd {
			ran = append(ran, name)
			if name == "help" || name == "command-line" || name == "close-help" {
				return run(m)
			}
			return nil
		}
	})
	command := func(name string) {
		r.press(":")
		r.press(strings.Split(name, "")...)
		ran = nil
		r.press("enter")
	}
	for _, scope := range helpScopes {
		r.at(scope)
		r.press("?")
		for _, row := range helpRowsOf(r.openedHelp()) {
			if row.name == "" {
				continue
			}
			for _, fromHelp := range []bool{false, true} {
				if scope == Picker && !fromHelp {
					continue // the picker has no command line of its own
				}
				r.settle()
				r.settle()
				r.at(scope)
				if fromHelp {
					r.press("?")
				}
				command(row.name)
				if !slices.Equal(ran, []string{row.name}) {
					t.Errorf("%s, from help %v: :%s ran %v, and said %q", scope.where(), fromHelp, row.name, ran, r.said())
				}
				if open := r.openedHelp() != nil; open != (row.name == "help") {
					t.Errorf("%s: after :%s help is open: %v", scope.where(), row.name, open)
				}
				if (r.project.picker != nil) != (scope == Picker) {
					t.Errorf("%s: after :%s the picker is %v", scope.where(), row.name, r.project.picker)
				}
			}
		}
		r.settle()
		r.settle()
	}

	// A name that doesn't run leaves help open, and says why.
	for scope, says := range map[ViewID]string{Diff: "“attach” doesn't work in the Diff view", Picker: "“attach” doesn't work in the picker"} {
		r.at(scope)
		r.press("?")
		command("attach")
		if r.said() != says || r.openedHelp() == nil {
			t.Errorf("message %q, help %v; want %q in the open help", r.said(), r.openedHelp(), says)
		}
		r.settle()
		r.settle()
	}
	// Tab completes the names of what help was opened over.
	r.at(Picker)
	r.press("?", ":", "p", "i", "c", "k", "e", "r", "-", "s", "tab")
	if got := r.m.input.ti.Value(); got != "picker-start" {
		t.Errorf("Tab completed %q, want picker-start", got)
	}
}

// TestHelpOpensAndCloses: ? opens help in every view, and ?, q, Esc and Ctrl-C
// close it on the view as it was. The picker's keeps its field and note.
func TestHelpOpensAndCloses(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	for _, key := range []string{"?", "q", "esc", "ctrl+c"} {
		for _, scope := range []ViewID{Projects, Project, Diff} {
			r.at(scope)
			stack := slices.Clone(r.m.stack)
			r.press("?")
			if r.openedHelp() == nil {
				t.Fatalf("? opened no help in %s", scope.where())
			}
			// Keys that help doesn't have do nothing, the view's among them.
			r.press("d", "e", "enter", "tab", "z")
			if r.openedHelp() == nil || r.m.Mode() != Normal {
				t.Fatalf("a key of %s reached it from help", scope.where())
			}
			r.press("g", "esc") // Esc drops the g first
			if r.openedHelp() == nil {
				t.Errorf("Esc after g closed help")
			}
			r.press(key)
			if r.m.Overlay() != nil || !slices.Equal(r.m.stack, stack) {
				t.Errorf("%s in %s: overlay %v, views %v, want %v", key, scope.where(), r.m.Overlay(), r.m.stack, stack)
			}
		}
		r.m.GoTo(Project)
		pk := r.openPicker()
		r.press("l", "i", "h", "i", "?", "esc", "?")
		if r.openedHelp() == nil {
			t.Fatal("? opened no help in the picker")
		}
		r.press("j", "j", key)
		if r.m.Overlay() != Overlay(pk) || r.project.picker != pk || pk.note != "hi?" || pk.field != fieldNote || pk.agent != 1 {
			t.Errorf("%s: the picker came back as %+v", key, pk)
		}
		r.settle()
	}
}

// TestHelpGivesWay: a session opened from outside closes help, and the picker
// under it, which cancels.
func TestHelpGivesWay(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, peekStates()...)
	r := newRouter(t, st, nil)
	r.openPicker()
	r.press("?")
	s, err := st.GetSession(ctx, "ask")
	if err != nil {
		t.Fatal(err)
	}
	r.m.Update(readDone{asked: []asked{{session: s.ID, found: &s}}})
	if r.m.Overlay() != nil || r.project.picker != nil {
		t.Errorf("overlay %v, picker %v; want both closed", r.m.Overlay(), r.project.picker)
	}
}

// TestQuestionMarkInInsertMode: on each line the developer types, ? is a
// question mark, and Esc returns to Normal mode (US11.4).
func TestQuestionMarkInInsertMode(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, peekStates()...)
	seedBacklog(t, st, tNow)
	r := newRouter(t, st, nil)
	for what, open := range map[string]func(){
		"reply": func() {
			r.on("session:ask")
			r.press("r")
		},
		"search":  func() { r.press("/") },
		"filter":  func() { r.press("3", "f") },
		"command": func() { r.press(":") },
		"note":    func() { r.openPicker(); r.press("i") },
		"search in help": func() {
			r.press("?", "/")
		},
	} {
		open()
		if r.m.Mode() != Insert {
			t.Errorf("%s: no line opened: %q", what, r.said())
			continue
		}
		over := r.m.Overlay()
		r.press("a", "?")
		if got := r.m.input.ti.Value(); got != "a?" || r.m.Overlay() != over {
			t.Errorf("%s: typed %q, overlay %v; want the question mark in the line", what, got, r.m.Overlay())
		}
		r.press("esc")
		if r.m.Mode() != Normal || r.m.input != nil || r.m.Overlay() != over {
			t.Errorf("%s: after Esc the mode is %v and the overlay %v", what, r.m.Mode(), r.m.Overlay())
		}
		r.settle()
	}
}

// TestMotionsInEveryList: j, k, gg, G, the arrow keys and / work in every list
// of every view, the Archived tab, Checks and help included (US11.2).
func TestMotionsInEveryList(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	m := r.m
	try := func(what string, l *List) {
		t.Helper()
		var rows []Row
		for i, s := range []string{"alpha", "beta", "gamma", "beta two", "omega"} {
			rows = append(rows, TextRow{ID: fmt.Sprint(i), Label: s})
		}
		l.SetRows(rows)
		l.Select(0)
		m.query = ""
		for _, step := range []struct {
			keys string
			want int
		}{
			{"j j", 2}, {"k", 1}, {"G", 4}, {"g g", 0}, {"down down down", 3}, {"up", 2}, {"end", 4}, {"home", 0},
			{"/ b e t a enter", 1}, {"/ o m e g enter", 4}, {"/ b e t a enter", 1},
		} {
			r.press(strings.Fields(step.keys)...)
			if l.Index() != step.want {
				t.Errorf("%s: %q went to row %d, want %d", what, step.keys, l.Index(), step.want)
				l.Select(step.want)
			}
		}
	}
	var lists []string
	for _, id := range m.order {
		m.GoTo(id)
		if v, ok := m.views[id].(*ProjectView); ok {
			v.peek.open = true
		}
		for i, p := range m.views[id].Panes() {
			if p.hidden() {
				continue // the Projects view's panel, which has no list to move in
			}
			for j, pg := range p.Pages {
				if pg.List == nil {
					t.Errorf("the %s page has no list", pg.Title)
					continue
				}
				m.focus[id] = i
				p.ShowPage(j)
				title, _, _ := strings.Cut(pg.Title, " (") // the Archived tab's has its count
				lists = append(lists, title)
				try(pg.Title, pg.List)
			}
			p.ShowPage(0)
		}
	}
	if want := []string{"Projects", "Running", "Outside", "Backlog", "Archived", "Peek", "Files", "Hunks", "Checks"}; !slices.Equal(lists, want) {
		t.Errorf("tried the lists %v, want %v", lists, want)
	}
	for _, scope := range helpScopes {
		r.at(scope)
		r.press("?")
		try("help in "+scope.where(), r.openedHelp().list)
		// n and N repeat the search in help, whatever they are in the view.
		r.press("n")
		if got := r.openedHelp().list.Index(); got != 3 {
			t.Errorf("n in help went to row %d, want 3", got)
		}
		r.press("N")
		if got := r.openedHelp().list.Index(); got != 1 {
			t.Errorf("N in help went to row %d, want 1", got)
		}
		r.settle()
		r.settle()
	}
}

// TestBlockedWhileHelpIsOpen: a session that blocks while help is open raises
// the count in the status line, and b goes to it, from every view and the
// picker (FR-015, FR-038).
func TestBlockedWhileHelpIsOpen(t *testing.T) {
	for _, scope := range helpScopes {
		st := newStore(t)
		seedSessions(t, st, seeded{id: "s", ticket: 7, status: rules.Status{State: rules.Working}})
		r := newRouter(t, st, nil)
		r.at(scope)
		r.m.Update(r.m.readStore(false, false)())
		r.press("?")

		// With nothing blocked, b says so and help stays.
		r.run("b")
		if r.said() != NothingBlockedText || r.openedHelp() == nil {
			t.Errorf("%s: message %q, help %v", scope.where(), r.said(), r.openedHelp())
		}
		if line := ansi.Strip(r.m.renderStatus()); !strings.Contains(line, "Blocked 0") {
			t.Errorf("%s: the status line is %q", scope.where(), line)
		}
		if _, err := st.UpdateSession(ctx, "s", func(ss *store.Session) error {
			ss.State, ss.Reason = core.StateName(rules.Blocked), core.ReasonName(rules.Question)
			ss.Waiting = json.RawMessage(`{"question":"Which one?"}`)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		r.m.Update(r.m.readStore(false, false)())
		lines := strings.Split(stripped(r.m), "\n")
		if line := lines[len(lines)-1]; r.openedHelp() == nil || !strings.Contains(line, "Blocked 1") {
			t.Errorf("%s: under help the status line is %q, want Blocked 1", scope.where(), line)
		}
		r.run("b")
		r.load()
		s, ok := r.project.SelectedSession()
		if r.m.Overlay() != nil || r.project.picker != nil || r.m.Current().ID() != Project || !ok || s.ID != "s" || !r.project.PeekOpen() {
			t.Errorf("%s: b left overlay %v in %s on %q, the panel open: %v", scope.where(), r.m.Overlay(), r.m.Current().ID(), s.ID, r.project.PeekOpen())
		}
	}
}

// TestJumpClosesWhatIsOpenWhenItLands: b reads the sessions off the UI
// goroutine, so what is open when they come may not be what b was pressed in.
// The jump closes it all the same, with the line being typed in it; with
// nothing to jump to, it stays.
func TestJumpClosesWhatIsOpenWhenItLands(t *testing.T) {
	for _, tc := range []struct {
		name string
		// before runs before b, and after between b and its result.
		before, after func(r *router)
	}{
		{"help closed over the picker",
			func(r *router) { r.openPicker(); r.press("?") },
			func(r *router) { r.press("q") }},
		{"a note begun in the picker",
			func(r *router) { r.openPicker(); r.press("?") },
			func(r *router) { r.press("q", "i") }},
		{"a picker opened from the view",
			func(*router) {},
			func(r *router) { r.openPicker() }},
	} {
		for _, blocked := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, blocked %v", tc.name, blocked), func(t *testing.T) {
				st := newStore(t)
				if blocked {
					seedProjects(t, st, inProject{id: "w-ask", project: "web",
						status: rules.Status{State: rules.Blocked, Reason: rules.Question}, since: time.Minute})
				}
				r := newRouter(t, st, nil)
				tc.before(r)
				_, cmd := r.m.Update(keyMsg("b"))
				if cmd == nil {
					t.Fatal("b started nothing")
				}
				tc.after(r)
				pk, mode := r.project.picker, r.m.Mode()
				if pk == nil || r.m.Overlay() != Overlay(pk) {
					t.Fatalf("before the jump lands, overlay %v; want the picker", r.m.Overlay())
				}
				r.m.Update(cmd())
				if !blocked {
					if r.said() != NothingBlockedText || r.m.Overlay() != Overlay(pk) || r.m.Mode() != mode {
						t.Errorf("message %q, overlay %v, mode %v; want the picker as it was", r.said(), r.m.Overlay(), r.m.Mode())
					}
					return
				}
				r.load()
				if r.m.Overlay() != nil || r.project.picker != nil || r.m.Mode() != Normal {
					t.Errorf("overlay %v, picker %v, mode %v; want all closed", r.m.Overlay(), r.project.picker, r.m.Mode())
				}
				if s, ok := r.project.SelectedSession(); !ok || s.ID != "w-ask" || r.project.Project() != "web" || !r.project.PeekOpen() {
					t.Errorf("b landed on %q in %s, the panel open: %v", s.ID, r.project.Project(), r.project.PeekOpen())
				}
			})
		}
	}
}

// TestHelpGolden snapshots help over the Project view and the picker.
func TestHelpGolden(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, peekStates()...)
	seedBacklog(t, st, tNow)
	for _, scope := range []ViewID{Project, Picker} {
		for _, size := range [][2]int{{80, 24}, {200, 50}} {
			t.Run(fmt.Sprintf("%s-%dx%d", scope, size[0], size[1]), func(t *testing.T) {
				r := newRouter(t, st, nil)
				r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				r.at(scope)
				r.press("?")
				out := stripped(r.m)
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestHelpScrolls: at 80 by 24 help doesn't fit, and G shows its end; at any
// size it draws nothing wider or higher than the screen.
func TestHelpScrolls(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	r.press("?")
	r.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	if s := stripped(r.m); !strings.Contains(s, "Project view") || strings.Contains(s, "Ctrl-]") {
		t.Errorf("help doesn't start at the top, or all fits:\n%s", s)
	}
	r.press("G")
	if s := stripped(r.m); !strings.Contains(s, "Ctrl-]") {
		t.Errorf("G doesn't show the end:\n%s", s)
	}
	r.press("g", "g")
	if s := stripped(r.m); !strings.Contains(s, "Project view") {
		t.Errorf("gg doesn't show the first heading:\n%s", s)
	}
	for _, w := range []int{1, 5, 20, 40, 60, 300} {
		for _, h := range []int{1, 2, 3, 6, 24, 100} {
			r.m.Update(tea.WindowSizeMsg{Width: w, Height: h})
			for _, line := range strings.Split(stripped(r.m), "\n") {
				if h >= 6 && w >= 20 && ansi.StringWidth(line) > w {
					t.Errorf("%dx%d: %q is too wide", w, h, line)
				}
			}
			if got := len(strings.Split(stripped(r.m), "\n")); h >= 6 && got != h {
				t.Errorf("%dx%d: %d lines", w, h, got)
			}
		}
	}
}

// TestHintLinesGolden snapshots the hint line of every view, the picker and
// help at 80 and at 40 columns. Each fits, and ends with ? help.
func TestHintLinesGolden(t *testing.T) {
	st := newStore(t)
	sessions := sweepSessions()
	seedSessions(t, st, sessions...)
	seedBacklog(t, st, tNow, sessions...)
	holdRequests(t, st)
	var out strings.Builder
	for _, width := range []int{80, 40} {
		r := newRouter(t, st, nil)
		r.m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		add := func(what string) {
			t.Helper()
			line := ansi.Strip(r.m.renderLine())
			if w := ansi.StringWidth(line); w > width || !strings.HasSuffix(line, "? help") {
				t.Errorf("%s at %d columns: %q is %d wide, want it to end with ? help", what, width, line, w)
			}
			fmt.Fprintf(&out, "%d %-28s %s\n", width, what, line)
		}
		r.at(Projects)
		add("projects")
		r.at(Diff)
		add("diff")
		r.at(Project)
		r.each(func(key string) {
			add(key)
			// SC-008: the way to a Blocked session shows on every row.
			if line := ansi.Strip(r.m.renderLine()); width == 80 && !strings.Contains(line, "b next blocked") {
				t.Errorf("%s: %q leaves out b", key, line)
			}
		})
		r.on("ticket:acme/web#4")
		r.press("enter")
		add("a ticket's page")
		r.project.closeTicket()
		r.on("session:stopped")
		r.press("t")
		add("a session's ticket's page")
		r.project.closeTicket()
		pk := r.openPicker()
		add("picker")
		pk.field = fieldRepo
		add("picker, on the repos")
		r.press("?")
		add("help")
	}
	golden.RequireEqual(t, out.String())
}

// TestHelpHintsSayHowToClose: help's hints name a key that closes it, that of
// help itself when keymap.toml leaves close-help none.
func TestHelpHintsSayHowToClose(t *testing.T) {
	const off = "[help]\n\"q\" = \"\"\n\"esc\" = \"\"\n\"ctrl-c\" = \"\"\n"
	for _, tc := range []struct{ name, keymap, key, label string }{
		{"default", "", "q", "q"},
		{"moved", "[help]\n\"x\" = \"close-help\"\n", "x", "x"},
		{"one left", "[help]\n\"q\" = \"\"\n\"ctrl-c\" = \"\"\n", "esc", "Esc"},
		{"none", off, "?", "?"},
		{"none, help moved", off + "\";\" = \"help\"\n", ";", ";"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			m := mapped(t, tc.keymap)
			requireNoProblems(t, m)
			for _, width := range []int{80, 40} {
				m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
				m.Update(keyMsg("?"))
				if _, ok := m.Overlay().(*help); !ok {
					t.Fatal("? opened no help")
				}
				if line := ansi.Strip(m.renderLine()); !strings.HasPrefix(line, tc.label+" close  ") {
					t.Errorf("at %d columns the hints are %q, want them to start with %q", width, line, tc.label+" close")
				}
				m.Update(keyMsg(tc.key))
				if m.Overlay() != nil {
					t.Fatalf("%s didn't close help", tc.key)
				}
			}
		})
	}
}

// TestFirstUseByTheHints walks SC-008's path at 80 by 24: each key a
// first-time user needs is in the hints on the screen before it is pressed.
func TestFirstUseByTheHints(t *testing.T) {
	st := newStore(t)
	seedBacklog(t, st, tNow)
	now := func() time.Time { return tNow }
	f, steer := &fakeDispatch{st: st}, &fakeSteer{st: st}
	cfg := apiConfig()
	projects := NewProjectsView(ProjectsOptions{Dir: goldenDir, Now: now, Getenv: func(string) string { return "" },
		LoadConfig: func(string) (*config.Config, error) { return cfg, nil }})
	v := NewProjectView(ProjectOptions{Now: now, PeekEvery: time.Hour, Dispatch: f.dispatch, Steer: steer, Capture: (&fakeCapture{}).capture,
		Drivers: core.Drivers{"claude": &fakeDriver{name: "claude", status: readyClaude}}})
	p := start(t, Options{Store: st, Now: now, Views: Views(projects, v, nil)}, 80, 24)
	p.waitSettled(projects)

	// follow presses key once the hints show it with what it does.
	follow := func(key, does string) {
		t.Helper()
		lines := strings.Split(p.screen(), "\n")
		if hint := KeyLabel(key) + " " + does; !strings.Contains("  "+lines[len(lines)-2]+"  ", "  "+hint+"  ") {
			t.Errorf("the hints don't show %q:\n%s", hint, strings.Join(lines, "\n"))
		}
		p.keys(key)
	}
	block := func(id string, reason rules.Reason, waiting string) {
		t.Helper()
		if _, err := st.UpdateSession(ctx, id, func(ss *store.Session) error {
			ss.State, ss.Reason, ss.Waiting = core.StateName(rules.Blocked), core.ReasonName(reason), json.RawMessage(waiting)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	hold := func(req string) {
		t.Helper()
		if _, err := st.InsertRequest(ctx, store.Request{ID: req, Session: "fs-1", Kind: store.RequestKindPermission,
			Payload: `{"tool":"Bash","tool_input":{"command":"make test"}}`, HeldAt: tNow}); err != nil {
			t.Fatal(err)
		}
	}
	onSession := func(what string, cond func(s sessionRow) bool) {
		t.Helper()
		p.waitFor(5*time.Second, what, func(m *Model) bool {
			s, ok := v.selectedSession()
			return ok && s.sd.session.ID == "fs-1" && cond(s)
		})
	}
	is := func(state rules.State, held int) func(sessionRow) bool {
		return func(s sessionRow) bool {
			st, ok := s.status()
			return ok && st.State == state && len(s.sd.held) == held
		}
	}

	follow("enter", "open")
	p.waitFor(5*time.Second, "the project to load", func(m *Model) bool { return m.Current().ID() == Project && v.loaded })
	follow("d", "dispatch")
	waitChecked(p, v, "claude")
	follow("enter", "start")
	waitRequests(p, f, 1)
	p.waitFor(5*time.Second, "the session on Running", func(*Model) bool { _, _, ok := rowOf(v, "session:fs-1"); return ok })
	follow("1", "Running")
	onSession("the session to show Working", is(rules.Working, 0))
	follow("enter", "peek")
	follow("enter", "peek")

	hold("r1")
	block("fs-1", rules.Permission, `{"tool":"Bash"}`)
	onSession("the first request", is(rules.Blocked, 1))
	follow("b", "next blocked")
	p.waitFor(5*time.Second, "b to open the panel", func(m *Model) bool { return v.PeekOpen() })
	follow("y", "approve")
	waitCalls(p, steer, 1)
	hold("r2")
	block("fs-1", rules.Permission, `{"tool":"Bash"}`)
	onSession("the second request", func(s sessionRow) bool { return is(rules.Blocked, 1)(s) && s.sd.held[0].RequestID == "r2" })
	follow("n", "deny")
	p.keys("enter") // no note
	waitCalls(p, steer, 2)
	block("fs-1", rules.Question, `{"question":"Which one?"}`)
	onSession("the question", func(s sessionRow) bool {
		st, _ := s.status()
		return st.Reason == rules.Question
	})
	follow("r", "reply")
	p.typeText("The first.")
	p.keys("enter")
	var got []string
	for _, c := range waitCalls(p, steer, 3) {
		got = append(got, c.method+" "+c.id)
	}
	if want := []string{"Approve r1", "Deny r2", "Reply fs-1"}; !slices.Equal(got, want) {
		t.Errorf("the steering calls are %v, want %v", got, want)
	}
}
