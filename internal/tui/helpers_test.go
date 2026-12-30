package tui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

var ctx = context.Background()

// listView is a view with one pane holding one list, whose data comes
// from load.
type listView struct {
	id      ViewID
	list    *List
	panes   []*Pane
	actions []Action
	hints   []string
	load    func(ctx context.Context, st *store.Store) (any, error)
	// loads counts Load's calls; Show appends what it gets to shown.
	shown []any
}

func newListView(id ViewID, n int) *listView {
	l := &List{Empty: "Nothing here"}
	rows := make([]Row, n)
	for i := range rows {
		rows[i] = TextRow{ID: fmt.Sprint(i), Label: fmt.Sprintf("row %d", i)}
	}
	l.SetRows(rows)
	return &listView{id: id, list: l, panes: []*Pane{{Pages: []*Page{{Title: "Rows", List: l}}}},
		hints: []string{"down", "up", "search", "command-line"}}
}

func (v *listView) ID() ViewID        { return v.id }
func (v *listView) Title() string     { return "List " + string(v.id) }
func (v *listView) Panes() []*Pane    { return v.panes }
func (v *listView) Actions() []Action { return v.actions }
func (v *listView) Hints() []string   { return v.hints }
func (v *listView) Load(ctx context.Context, st *store.Store) (any, error) {
	if v.load == nil {
		return nil, nil
	}
	return v.load(ctx, st)
}
func (v *listView) Show(data any) { v.shown = append(v.shown, data) }

// setLabels replaces the list's rows with rows of the given labels.
func (v *listView) setLabels(labels ...string) {
	rows := make([]Row, len(labels))
	for i, s := range labels {
		rows[i] = TextRow{ID: fmt.Sprint(i), Label: s}
	}
	v.list.SetRows(rows)
}

func newModel(t *testing.T, opts Options) *Model {
	t.Helper()
	m, err := New(opts)
	if err != nil {
		t.Fatal(err)
	}
	return m
}

// defaultKeys names the default keys of every action Focus has. A test whose
// router leaves out the Diff view gives them to its own view, whose texts name
// that view's actions too.
func defaultKeys() Keys {
	m, err := New(Options{Views: Views(NewProjectsView(ProjectsOptions{}), NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{}))})
	if err != nil {
		panic(err)
	}
	return m.keys()
}

// byDefault is a text of view with the default keys in it.
func byDefault(view ViewID, text string) string { return defaultKeys().Text(view, text) }

// rowOf finds the row with key in the Project view's tabs, and its tab.
func rowOf(v *ProjectView, key string) (page, i int, ok bool) {
	for page, l := range v.lists {
		if i := slices.IndexFunc(l.Rows(), func(r Row) bool { return r.Key() == key }); i >= 0 {
			return page, i, true
		}
	}
	return 0, 0, false
}

// pick shows the tab with the row that has key, and selects the row, leaving
// the panel as it is. It opens the Done line for a row that is behind it.
func pick(v *ProjectView, key string) bool {
	page, i, ok := rowOf(v, key)
	if _, _, folded := rowOf(v, doneKey); !ok && folded && !v.doneOpen {
		v.setDoneOpen(true)
		if page, i, ok = rowOf(v, key); !ok {
			v.setDoneOpen(false)
		}
	}
	if ok {
		v.panes[0].ShowPage(page)
		v.lists[page].Select(i)
	}
	return ok
}

// harness runs a Model under teatest and lets the test look at it on the
// UI goroutine, between messages, so nothing races.
type harness struct{ m *Model }

type peekMsg struct {
	fn   func(*Model)
	done chan struct{}
}

func (h harness) Init() tea.Cmd { return h.m.Init() }

func (h harness) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if p, ok := msg.(peekMsg); ok {
		p.fn(h.m)
		close(p.done)
		return h, nil
	}
	_, cmd := h.m.Update(msg)
	return h, cmd
}

func (h harness) View() tea.View { return h.m.View() }

// program is a Model running under teatest.
type program struct {
	t  *testing.T
	tm *teatest.TestModel
}

func start(t *testing.T, opts Options, size ...int) *program {
	t.Helper()
	m := newModel(t, opts)
	w, h := 100, 24
	if len(size) == 2 {
		w, h = size[0], size[1]
	}
	p := &program{t: t, tm: teatest.NewTestModel(t, harness{m}, teatest.WithInitialTermSize(w, h))}
	t.Cleanup(func() {
		p.tm.Quit()
		p.tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
	})
	return p
}

// keys sends each key: a single character, or a name such as "enter",
// "esc", "tab", "shift+tab" or "ctrl+w".
func (p *program) keys(keys ...string) {
	for _, k := range keys {
		p.tm.Send(keyMsg(k))
	}
}

// typeText types text one character at a time.
func (p *program) typeText(s string) { p.tm.Type(s) }

func keyMsg(k string) tea.KeyPressMsg {
	codes := map[string]rune{"enter": tea.KeyEnter, "esc": tea.KeyEscape, "tab": tea.KeyTab,
		"backspace": tea.KeyBackspace, "down": tea.KeyDown, "up": tea.KeyUp, "left": tea.KeyLeft, "right": tea.KeyRight,
		"home": tea.KeyHome, "end": tea.KeyEnd}
	switch {
	case k == "shift+tab":
		return tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift}
	case strings.HasPrefix(k, "ctrl+"):
		return tea.KeyPressMsg{Code: rune(k[len("ctrl+")]), Mod: tea.ModCtrl}
	case codes[k] != 0:
		return tea.KeyPressMsg{Code: codes[k]}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

// look runs fn on the UI goroutine, after every message sent before it.
func (p *program) look(fn func(m *Model)) {
	p.t.Helper()
	done := make(chan struct{})
	p.tm.Send(peekMsg{fn: fn, done: done})
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		p.t.Fatal("the program didn't answer")
	}
}

// screen returns the screen as plain text.
func (p *program) screen() string {
	p.t.Helper()
	var s string
	p.look(func(m *Model) { s = ansi.Strip(m.Render()) })
	return s
}

// statusLine returns the screen's last line, as plain text.
func (p *program) statusLine() string {
	lines := strings.Split(p.screen(), "\n")
	return lines[len(lines)-1]
}

// waitFor looks until cond holds, failing after within.
func (p *program) waitFor(within time.Duration, what string, cond func(m *Model) bool) {
	p.t.Helper()
	deadline := time.Now().Add(within)
	for {
		var ok bool
		p.look(func(m *Model) { ok = cond(m) })
		if ok {
			return
		}
		if time.Now().After(deadline) {
			p.t.Fatalf("after %s: %s", within, what)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func newStore(t *testing.T) *store.Store {
	t.Helper()
	st, err := store.Open(ctx, filepath.Join(t.TempDir(), "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })
	return st
}

var seq int

// addSession stores a session of project in state, with reason.
func addSession(t *testing.T, st *store.Store, project string, state rules.State, reason rules.Reason) {
	t.Helper()
	seq++
	s := store.Session{ID: fmt.Sprintf("s%d", seq), Project: project, Repo: "acme/" + project,
		State: core.StateName(state), Reason: core.ReasonName(reason)}
	if _, err := st.InsertSession(ctx, s); err != nil {
		t.Fatal(err)
	}
}
