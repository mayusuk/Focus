package tui

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

func selected(p *program, l *List) int {
	var i int
	p.look(func(*Model) { i = l.Index() })
	return i
}

func TestMotions(t *testing.T) {
	v := newListView(Projects, 10)
	p := start(t, Options{Views: []View{v}})
	for _, step := range []struct {
		keys []string
		want int
	}{
		{[]string{"j", "j", "j"}, 3},
		{[]string{"k"}, 2},
		{[]string{"G"}, 9},
		{[]string{"j"}, 9}, // stops at the bottom
		{[]string{"g", "g"}, 0},
		{[]string{"k"}, 0}, // stops at the top
		{[]string{"down", "down"}, 2},
		{[]string{"up"}, 1},
		// A g that no second g follows is dropped, and the next key
		// counts on its own.
		{[]string{"g", "j"}, 2},
	} {
		p.keys(step.keys...)
		if got := selected(p, v.list); got != step.want {
			t.Fatalf("after %q: selected row %d, want %d", step.keys, got, step.want)
		}
	}
}

func TestPendingKeyShowsAndEscDropsIt(t *testing.T) {
	v := newListView(Projects, 5)
	p := start(t, Options{Views: []View{v}})
	p.keys("j", "j", "g")
	if line := p.statusLine(); !strings.Contains(line, "g  Blocked 0") {
		t.Errorf("status line = %q, want the pending g shown", line)
	}
	p.keys("esc", "g")
	if got := selected(p, v.list); got != 2 {
		t.Errorf("selected row %d, want 2: Esc dropped the first g", got)
	}
	p.keys("g")
	if got := selected(p, v.list); got != 0 {
		t.Errorf("selected row %d, want 0", got)
	}
}

func TestSearch(t *testing.T) {
	v := newListView(Projects, 0)
	v.setLabels("alpha one", "beta", "Alpha two", "gamma", "alpha three")
	p := start(t, Options{Views: []View{v}})

	p.keys("/")
	p.typeText("alpha")
	p.keys("enter")
	if got := selected(p, v.list); got != 2 {
		t.Fatalf("after /alpha: selected row %d, want 2 (search starts after the selection, ignoring case)", got)
	}
	for _, step := range []struct {
		key  string
		want int
	}{{"n", 4}, {"n", 0}, {"n", 2}, {"N", 0}, {"N", 4}} {
		p.keys(step.key)
		if got := selected(p, v.list); got != step.want {
			t.Fatalf("after %s: selected row %d, want %d", step.key, got, step.want)
		}
	}

	p.keys("/")
	p.typeText("delta")
	p.keys("enter")
	var msg string
	var failure bool
	p.look(func(m *Model) { msg, failure = m.Message() })
	if msg != "No match for “delta”" || !failure {
		t.Errorf("message = %q (failure %v), want the no-match error", msg, failure)
	}
	if got := selected(p, v.list); got != 4 {
		t.Errorf("selected row %d, want it left at 4", got)
	}
}

func TestSearchNeedsAQueryAndAList(t *testing.T) {
	p := start(t, Options{})
	p.keys("n")
	var msg string
	p.look(func(m *Model) { msg, _ = m.Message() })
	if msg != "Nothing searched yet: press / to search" {
		t.Errorf("n before a search: message = %q", msg)
	}
	p.keys("/")
	p.look(func(m *Model) {
		msg, _ = m.Message()
		if m.Mode() != Normal {
			t.Errorf("/ on a pane without a list: mode = %s, want NORMAL", m.Mode())
		}
	})
	if msg != "There is no list to search in this pane" {
		t.Errorf("/ on a pane without a list: message = %q", msg)
	}
}

func TestInsertModeWhileTyping(t *testing.T) {
	v := newListView(Projects, 5)
	p := start(t, Options{Views: []View{v}})
	mode := func() Mode {
		var md Mode
		p.look(func(m *Model) { md = m.Mode() })
		return md
	}
	if mode() != Normal {
		t.Fatal("Focus doesn't start in Normal mode")
	}
	for _, open := range []string{":", "/"} {
		p.keys(open)
		if mode() != Insert {
			t.Fatalf("after %s: mode %s, want INSERT", open, mode())
		}
		if line := p.statusLine(); !strings.HasPrefix(line, " INSERT ") {
			t.Errorf("status line = %q, want the mode shown", line)
		}
		// Keys type text in Insert mode: j doesn't move the list.
		p.typeText("jjG")
		if got := selected(p, v.list); got != 0 {
			t.Errorf("typing jjG after %s moved the list to %d", open, got)
		}
		if s := p.screen(); !strings.Contains(s, open+"jjG") {
			t.Errorf("the typed line doesn't show %q:\n%s", open+"jjG", s)
		}
		p.keys("esc")
		if mode() != Normal {
			t.Fatalf("after Esc: mode %s, want NORMAL", mode())
		}
		if line := p.statusLine(); !strings.HasPrefix(line, " NORMAL ") {
			t.Errorf("status line = %q, want NORMAL", line)
		}
	}
	// Esc on the search left no query behind.
	p.keys("n")
	var msg string
	p.look(func(m *Model) { msg, _ = m.Message() })
	if !strings.HasPrefix(msg, "Nothing searched yet") {
		t.Errorf("n after a cancelled search: message = %q", msg)
	}
}

func TestCommandLineRunsAnAction(t *testing.T) {
	v := newListView(Projects, 10)
	p := start(t, Options{Views: []View{v}})
	p.keys(":")
	p.typeText("bottom")
	p.keys("enter")
	if got := selected(p, v.list); got != 9 {
		t.Errorf(":bottom: selected row %d, want 9", got)
	}
	p.look(func(m *Model) {
		if m.Mode() != Normal {
			t.Errorf("after the command: mode %s, want NORMAL", m.Mode())
		}
	})
}

// KeyAction hears of each action a key runs, a key of two strokes once it
// is finished, and not of keys typed in Insert mode or of an action the
// command line runs.
func TestKeyActionNamesWhatKeysRun(t *testing.T) {
	var mu sync.Mutex
	var heard []string
	v := newListView(Projects, 10)
	p := start(t, Options{Views: []View{v}, KeyAction: func(name string) {
		mu.Lock()
		defer mu.Unlock()
		heard = append(heard, name)
	}})
	p.keys("j", "g", "g", "G", "/")
	p.typeText("jk")
	p.keys("enter", ":")
	p.typeText("top")
	p.keys("enter")
	if got := selected(p, v.list); got != 0 {
		t.Fatalf(":top: selected row %d, want 0", got)
	}
	mu.Lock()
	defer mu.Unlock()
	want := []string{"down", "top", "bottom", "search", "command-line"}
	if strings.Join(heard, " ") != strings.Join(want, " ") {
		t.Errorf("KeyAction heard %q, want %q", heard, want)
	}
}

func TestCommandLineErrors(t *testing.T) {
	for _, tc := range []struct {
		command, says string
	}{
		{"frobnicate", "No action called “frobnicate”"},
		{"back", "“back” doesn't work in the List projects view"},
	} {
		t.Run(tc.command, func(t *testing.T) {
			p := start(t, Options{Views: []View{newListView(Projects, 3)}}, 120, 24)
			p.keys(":")
			p.typeText(tc.command)
			p.keys("enter")
			var msg string
			var failure bool
			p.look(func(m *Model) { msg, failure = m.Message() })
			if msg != tc.says || !failure {
				t.Errorf("message = %q (failure %v), want error %q", msg, failure, tc.says)
			}
			if line := p.statusLine(); !strings.Contains(line, tc.says) {
				t.Errorf("status line = %q, want the error in it", line)
			}
		})
	}
}

func TestCommandLineCompletesWithTab(t *testing.T) {
	p := start(t, Options{Views: []View{newListView(Projects, 3)}}, 160, 24)
	text := func() string {
		var s string
		p.look(func(m *Model) { s = m.input.ti.Value() })
		return s
	}
	p.keys(":")
	p.typeText("bott")
	p.keys("tab")
	if got := text(); got != "bottom" {
		t.Errorf("bott + Tab = %q, want bottom", got)
	}
	p.keys("ctrl+u")
	p.typeText("se")
	p.keys("tab")
	if got := text(); got != "search" {
		t.Errorf("se + Tab = %q, want search, the shared start", got)
	}
	var msg string
	p.look(func(m *Model) { msg, _ = m.Message() })
	if msg != "search  search-next  search-prev" {
		t.Errorf("message = %q, want the three names", msg)
	}
	p.keys("ctrl+u")
	p.typeText("xyz")
	p.keys("tab")
	if got := text(); got != "xyz" {
		t.Errorf("xyz + Tab = %q, want it unchanged", got)
	}
	// back doesn't work on Projects, so it isn't offered there.
	p.keys("ctrl+u")
	p.typeText("ba")
	p.keys("tab")
	if got := text(); got != "ba" {
		t.Errorf("ba + Tab on Projects = %q, want no completion", got)
	}
}

func TestQuit(t *testing.T) {
	for name, keys := range map[string][]string{
		"q":     {"q"},
		":quit": {":", "q", "u", "i", "t", "enter"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t, Options{})
			tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(80, 24))
			for _, k := range keys {
				tm.Send(keyMsg(k))
			}
			tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
		})
	}
}

func TestQOnlyQuitsOnProjects(t *testing.T) {
	p := start(t, Options{})
	p.look(func(m *Model) { m.Open(Project) })
	p.keys("q")
	p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("view = %s, want project", m.Current().ID())
		}
	})
	// :quit works from any view; the cleanup's Quit would hide a hang.
	p.keys(":", "q", "u", "i", "t", "enter")
	p.tm.WaitFinished(t, teatest.WithFinalTimeout(5*time.Second))
}

func TestCtrlCDoesNotQuit(t *testing.T) {
	p := start(t, Options{})
	p.keys("ctrl+c")
	var msg string
	p.look(func(m *Model) { msg, _ = m.Message() })
	if msg != "Type :quit and Enter to leave Focus. Sessions keep running." {
		t.Errorf("Ctrl-C: message = %q", msg)
	}
}

// TestKeyHintsMatchTheRegistry checks each view's hint line against the
// registry: each hinted action with the key that reaches it there, and its
// hint (FR-028).
func TestKeyHintsMatchTheRegistry(t *testing.T) {
	m := newModel(t, Options{})
	m.Update(tea.WindowSizeMsg{Width: 300, Height: 24})
	for _, id := range []ViewID{Projects, Project, Diff} {
		if m.Current().ID() != id {
			m.Open(id)
		}
		v := m.Current()
		if len(v.Hints()) == 0 {
			t.Errorf("the %s view has no hints", id)
		}
		var want []string
		for _, name := range v.Hints() {
			a, ok := m.Registry().Action(name)
			if !ok {
				t.Errorf("%s view hints %q, which isn't registered", id, name)
				continue
			}
			if !a.WorksIn(id) {
				t.Errorf("%s view hints %q, which doesn't work there", id, name)
			}
			key, ok := m.Registry().Key(id, name)
			if !ok {
				t.Errorf("%s view hints %q, which no key reaches there", id, name)
				continue
			}
			want = append(want, KeyLabel(key)+" "+a.Hint)
		}
		want = append(want, "? help")
		if got := ansi.Strip(m.hintLine()); got != strings.Join(want, "  ") {
			t.Errorf("%s view hints:\n got %q\nwant %q", id, got, strings.Join(want, "  "))
		}
	}
}

func TestHintsDropWhatDoesNotFit(t *testing.T) {
	m := newModel(t, Options{})
	for width, want := range map[int]string{
		31: "j down  k up  / search  ? help",
		30: "j down  k up  / search  ? help",
		29: "j down  k up  ? help",
		13: "? help",
		6:  "? help",
		3:  "? h",
	} {
		m.Update(tea.WindowSizeMsg{Width: width, Height: 24})
		if got := ansi.Strip(m.hintLine()); got != want {
			t.Errorf("hints at %d columns = %q, want %q", width, got, want)
		}
	}
}

func TestPagesPanesAndZoom(t *testing.T) {
	p := start(t, Options{}, 120, 24)
	p.look(func(m *Model) { m.Open(Project) })
	state := func() (page, focus int, zoomed bool) {
		p.look(func(m *Model) {
			page = m.Current().Panes()[0].PageIndex()
			focus = m.focus[Project]
			zoomed = m.Zoomed()
		})
		return
	}
	p.keys("tab")
	if page, _, _ := state(); page != 1 {
		t.Errorf("Tab: page %d, want 1", page)
	}
	if s := p.screen(); !strings.Contains(s, "The project's backlog will show here.") {
		t.Errorf("Tab didn't show the Backlog page:\n%s", s)
	}
	p.keys("tab")
	if page, _, _ := state(); page != 0 {
		t.Errorf("Tab again: page %d, want 0 (wrapped)", page)
	}
	p.keys("shift+tab")
	if page, _, _ := state(); page != 1 {
		t.Errorf("Shift-Tab: page %d, want 1 (wrapped back)", page)
	}
	p.keys("ctrl+w")
	if _, focus, _ := state(); focus != 1 {
		t.Errorf("Ctrl-W: focused pane %d, want 1", focus)
	}
	p.keys("tab")
	var msg string
	p.look(func(m *Model) { msg, _ = m.Message() })
	if msg != "This pane has one page" {
		t.Errorf("Tab on the peek pane: message = %q", msg)
	}
	p.keys("z")
	if _, _, zoomed := state(); !zoomed {
		t.Error("z didn't zoom")
	}
	s := p.screen()
	if !strings.Contains(s, "Peek") || strings.Contains(s, "Backlog") {
		t.Errorf("zoomed screen should show only the peek pane:\n%s", s)
	}
	p.keys("z")
	if _, _, zoomed := state(); zoomed {
		t.Error("z again didn't unzoom")
	}
	p.keys("esc")
	p.look(func(m *Model) {
		if m.Current().ID() != Projects {
			t.Errorf("Esc: view %s, want projects", m.Current().ID())
		}
	})
	p.keys("z")
	p.look(func(m *Model) { msg, _ = m.Message() })
	if msg != "This view has one pane" {
		t.Errorf("z on Projects: message = %q", msg)
	}
}

func TestMouseSelectsAndScrolls(t *testing.T) {
	v := newListView(Projects, 10)
	p := start(t, Options{Views: []View{v}}, 80, 24)
	// The first row is on line 2: below the border and the header.
	p.tm.Send(tea.MouseClickMsg{X: 5, Y: 2 + 4, Button: tea.MouseLeft})
	if got := selected(p, v.list); got != 4 {
		t.Errorf("click on line 6: selected row %d, want 4", got)
	}
	p.tm.Send(tea.MouseWheelMsg{X: 5, Y: 5, Button: tea.MouseWheelDown})
	p.tm.Send(tea.MouseWheelMsg{X: 5, Y: 5, Button: tea.MouseWheelDown})
	if got := selected(p, v.list); got != 6 {
		t.Errorf("two wheel turns down: selected row %d, want 6", got)
	}
	p.tm.Send(tea.MouseWheelMsg{X: 5, Y: 5, Button: tea.MouseWheelUp})
	if got := selected(p, v.list); got != 5 {
		t.Errorf("wheel up: selected row %d, want 5", got)
	}
	// A click below the last row selects nothing new.
	p.tm.Send(tea.MouseClickMsg{X: 5, Y: 20, Button: tea.MouseLeft})
	if got := selected(p, v.list); got != 5 {
		t.Errorf("click below the rows: selected row %d, want 5", got)
	}
}

func TestMouseFocusesAPane(t *testing.T) {
	p := start(t, Options{}, 100, 24)
	p.look(func(m *Model) { m.Open(Project) })
	p.tm.Send(tea.MouseClickMsg{X: 90, Y: 5, Button: tea.MouseLeft})
	p.look(func(m *Model) {
		if m.focus[Project] != 1 {
			t.Errorf("click on the right pane: focused pane %d, want 1", m.focus[Project])
		}
	})
}

func TestListScrollsToTheSelection(t *testing.T) {
	v := newListView(Projects, 50)
	p := start(t, Options{Views: []View{v}}, 80, 12)
	p.keys("G")
	s := p.screen()
	if !strings.Contains(s, "› row 49") || strings.Contains(s, "row 0") {
		t.Errorf("G should scroll to the last row:\n%s", s)
	}
	p.keys("g", "g")
	if s := p.screen(); !strings.Contains(s, "› row 0") {
		t.Errorf("gg should scroll back to the first row:\n%s", s)
	}
}

func TestFocusReportsAreLeftAlone(t *testing.T) {
	v := newListView(Projects, 3)
	p := start(t, Options{Views: []View{v}})
	p.keys("j")
	p.tm.Send(tea.FocusMsg{})
	p.tm.Send(tea.BlurMsg{})
	p.keys("j")
	if got := selected(p, v.list); got != 2 {
		t.Errorf("selected row %d, want 2: focus reports changed something", got)
	}
}

// TestStatusLineCounts seeds a store and checks the status line shows its
// counts, then changes the store and sees the new counts within a second,
// with no key press (FR-013, FR-015, US2.8).
func TestStatusLineCounts(t *testing.T) {
	st := newStore(t)
	addSession(t, st, "api", rules.Blocked, rules.Question)
	addSession(t, st, "api", rules.Failed, 0)
	addSession(t, st, "web", rules.ReadyForReview, 0)
	addSession(t, st, "web", rules.Working, 0)

	v := newListView(Projects, 0)
	v.load = func(ctx context.Context, st *store.Store) (any, error) {
		return st.ActiveSessions(ctx)
	}
	p := start(t, Options{Store: st, Views: []View{v}}, 100, 24)
	p.waitFor(time.Second, "the status line shows the seeded counts", func(m *Model) bool {
		return strings.HasSuffix(ansi.Strip(m.renderStatus()), "Blocked 2 (1 failed) · Review 1")
	})

	changed := time.Now()
	addSession(t, st, "web", rules.Blocked, rules.Permission)
	p.waitFor(time.Second, "the status line updates within a second", func(m *Model) bool {
		return strings.HasSuffix(ansi.Strip(m.renderStatus()), "Blocked 3 (1 failed) · Review 1")
	})
	t.Logf("the status line updated %s after the change", time.Since(changed).Round(time.Millisecond))
	// The view reloaded too, with the new session.
	p.look(func(m *Model) {
		last, _ := v.shown[len(v.shown)-1].([]store.Session)
		if len(last) != 5 {
			t.Errorf("the view's last data has %d sessions, want 5", len(last))
		}
	})
}

// TestReloadsOnlyOnAChange checks that the view's data is read again only
// when the change counter moves.
func TestReloadsOnlyOnAChange(t *testing.T) {
	st := newStore(t)
	v := newListView(Projects, 0)
	loads := 0
	v.load = func(context.Context, *store.Store) (any, error) {
		loads++
		return loads, nil
	}
	p := start(t, Options{Store: st, Views: []View{v}, WatchEvery: 10 * time.Millisecond})
	p.waitFor(time.Second, "the first load", func(*Model) bool { return len(v.shown) == 1 })
	time.Sleep(100 * time.Millisecond)
	p.look(func(*Model) {
		if len(v.shown) != 1 {
			t.Errorf("the view loaded %d times with no change, want once", len(v.shown))
		}
	})
	addSession(t, st, "api", rules.Working, 0)
	p.waitFor(time.Second, "a load after the change", func(*Model) bool { return len(v.shown) == 2 })
}

func TestLoadErrorsShow(t *testing.T) {
	st := newStore(t)
	v := newListView(Projects, 0)
	v.load = func(context.Context, *store.Store) (any, error) { return nil, errors.New("disk on fire") }
	p := start(t, Options{Store: st, Views: []View{v}}, 120, 24)
	p.waitFor(time.Second, "the load error shows", func(m *Model) bool {
		msg, failure := m.Message()
		return failure && msg == "Couldn't load the List projects view: disk on fire"
	})
}

func TestCountsErrorShows(t *testing.T) {
	st := newStore(t)
	st.Close()
	p := start(t, Options{Store: st}, 120, 24)
	p.waitFor(time.Second, "the status line says the counts are unavailable", func(m *Model) bool {
		return strings.HasSuffix(ansi.Strip(m.renderStatus()), core.StatusUnavailable)
	})
	p.look(func(m *Model) {
		if msg, failure := m.Message(); !failure || !strings.HasPrefix(msg, "Couldn't read the counts: ") {
			t.Errorf("message = %q (failure %v)", msg, failure)
		}
	})
}

func TestMessagesClear(t *testing.T) {
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	clock := func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		return now
	}
	advance := func(d time.Duration) {
		mu.Lock()
		defer mu.Unlock()
		now = now.Add(d)
	}
	p := start(t, Options{Now: clock, WatchEvery: 10 * time.Millisecond})
	p.keys("n")
	p.look(func(m *Model) {
		if msg, _ := m.Message(); msg == "" {
			t.Error("no message")
		}
	})
	advance(MessageFor)
	p.waitFor(time.Second, "the message clears after MessageFor", func(m *Model) bool {
		msg, _ := m.Message()
		return msg == ""
	})
}

func TestNewRejectsBadViews(t *testing.T) {
	if _, err := New(Options{Views: []View{}}); err == nil {
		t.Error("New with no views: no error")
	}
	if _, err := New(Options{Views: []View{newListView(Projects, 1), newListView(Projects, 1)}}); err == nil {
		t.Error("New with two projects views: no error")
	}
	empty := newListView(Projects, 1)
	empty.panes = nil
	if _, err := New(Options{Views: []View{empty}}); err == nil {
		t.Error("New with a view without panes: no error")
	}
}

func TestOpenAndBack(t *testing.T) {
	m := newModel(t, Options{})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 24})
	m.Open(Project)
	m.Open(Diff)
	if got := ansi.Strip(m.renderStatus()); !strings.HasPrefix(got, " NORMAL  Projects › Project › Diff") {
		t.Errorf("status line = %q, want the path through the views", got)
	}
	m.Update(keyMsg("esc"))
	if m.Current().ID() != Project {
		t.Errorf("Esc in Diff: view %s, want project", m.Current().ID())
	}
	m.Update(keyMsg("esc"))
	if m.Current().ID() != Projects {
		t.Errorf("Esc in Project: view %s, want projects", m.Current().ID())
	}
	if _, ok := m.Back(); ok {
		t.Error("Back on the first view reported a view to go back to")
	}
	m.Open("help")
	if msg, failure := m.Message(); !failure || msg != "There is no help view" {
		t.Errorf("Open(help): message = %q", msg)
	}
}

func TestStatusLineFitsANarrowTerminal(t *testing.T) {
	m := newModel(t, Options{})
	m.counts = core.Totals{Count: core.Count{Blocked: 3, Failed: 1, Review: 2}}
	m.Update(tea.WindowSizeMsg{Width: 50, Height: 10})
	m.Fail("Something went wrong in a long and winding way")
	got := ansi.Strip(m.renderStatus())
	if w := ansi.StringWidth(got); w != 50 {
		t.Errorf("status line is %d columns, want 50: %q", w, got)
	}
	if !strings.HasSuffix(got, "Blocked 3 (1 failed) · Review 2") || !strings.Contains(got, "…") {
		t.Errorf("status line = %q, want the message cut and the counts whole", got)
	}
}

// TestAFailedReadIsRetriedWithoutAChange checks that after a failed read
// the next tick reads the counts and the view again, although the change
// counter has not moved.
func TestAFailedReadIsRetriedWithoutAChange(t *testing.T) {
	st := newStore(t)
	v := newListView(Projects, 0)
	m := newModel(t, Options{Store: st, Views: []View{v}})
	m.width, m.height = 120, 24
	m.applyRead(m.reload(false)().(readDone))
	if len(v.shown) != 1 || m.countsErr != nil {
		t.Fatalf("first read: shown %d, countsErr %v", len(v.shown), m.countsErr)
	}

	// With no failure, an unchanged counter reads nothing more.
	if r := m.readStore(false, false)().(readDone); !r.unchanged {
		t.Errorf("a read with no change and no failure was not marked unchanged")
	}

	m.applyRead(readDone{countsErr: errors.New("database is locked")})
	if !strings.HasSuffix(ansi.Strip(m.renderStatus()), core.StatusUnavailable) {
		t.Fatalf("status line = %q, want it to say the counts are unavailable", ansi.Strip(m.renderStatus()))
	}
	r := m.readStore(false, true)().(readDone)
	if r.unchanged {
		t.Fatal("the read after a failure was skipped because the counter had not moved")
	}
	m.applyRead(r)
	if m.countsErr != nil || strings.HasSuffix(ansi.Strip(m.renderStatus()), core.StatusUnavailable) {
		t.Errorf("the failure was not cleared: countsErr %v", m.countsErr)
	}
	if len(v.shown) != 2 {
		t.Errorf("the view was shown %d times, want it loaded again after the failure", len(v.shown))
	}

	// A failure to read the counter itself is retried the same way.
	m.applyRead(readDone{countsErr: errors.New("context deadline exceeded")})
	if r := m.readStore(false, false)().(readDone); r.unchanged {
		t.Error("the read after a failed counter read was skipped")
	}
}

// TestAFailedViewLoadIsRetriedWithoutAChange checks that when the counts
// read succeeds but the view's Load fails, the next tick loads the view
// again although the change counter has not moved, and shows it once the
// load succeeds.
func TestAFailedViewLoadIsRetriedWithoutAChange(t *testing.T) {
	st := newStore(t)
	v := newListView(Projects, 0)
	fail := true
	v.load = func(context.Context, *store.Store) (any, error) {
		if fail {
			return nil, errors.New("database is locked")
		}
		return "fresh", nil
	}
	m := newModel(t, Options{Store: st, Views: []View{v}})
	m.width, m.height = 120, 24
	m.applyRead(m.reload(false)().(readDone))
	if msg, failure := m.Message(); !failure || !strings.Contains(msg, "database is locked") {
		t.Fatalf("message = %q (failure %v), want the failed load shown", msg, failure)
	}
	if len(v.shown) != 0 {
		t.Fatalf("a failed load showed %v", v.shown)
	}

	// The counter has not moved; the read must not be skipped.
	r := m.readStore(false, true)().(readDone)
	if r.unchanged {
		t.Fatal("the read after a failed view load was skipped because the counter had not moved")
	}
	m.applyRead(r)
	if len(v.shown) != 0 {
		t.Fatalf("a second failed load showed %v", v.shown)
	}

	fail = false
	m.applyRead(m.readStore(false, true)().(readDone))
	if len(v.shown) != 1 || v.shown[0] != "fresh" {
		t.Fatalf("shown %v, want the view loaded again once the load succeeds", v.shown)
	}
	// Once the load succeeds, an unchanged counter reads nothing more.
	if r := m.readStore(false, false)().(readDone); !r.unchanged {
		t.Error("a read with no change after a successful load was not marked unchanged")
	}
}

// TestALateReadForAnotherViewHidesNoChange: a read that started before the
// developer switched views, and finds a change after the switch, doesn't show in
// the view they are in now. That view loads the change at the next tick.
func TestALateReadForAnotherViewHidesNoChange(t *testing.T) {
	for name, tc := range map[string]struct {
		// failing is whether the load that the switch starts fails.
		failing bool
	}{
		"the view loaded before the change": {},
		"the view's own load failed":        {failing: true},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			changes := func() int64 {
				n, err := st.Changes(ctx)
				if err != nil {
					t.Fatal(err)
				}
				return n
			}
			projects, project := newListView(Projects, 0), newListView(Project, 0)
			failing := false
			projects.load = func(context.Context, *store.Store) (any, error) {
				if failing {
					return nil, errors.New("database is locked")
				}
				return changes(), nil
			}
			m := newModel(t, Options{Store: st, Views: []View{projects, project}})
			// read runs a read of the store to its end, and takes in what it found.
			read := func(cmd tea.Cmd) readDone {
				t.Helper()
				r := cmd().(readDone)
				m.applyRead(r)
				return r
			}
			read(m.reload(false))
			read(m.Open(Project))

			late := m.readStore(false, true) // a tick's read, which hasn't run yet
			back, _ := m.Back()
			failing = tc.failing
			read(back)
			failing = false
			addSession(t, st, "api", rules.Working, 0)
			before := len(projects.shown)
			if r := read(late); r.view != Project || r.unchanged {
				t.Fatalf("the late read is of %q (unchanged %v), want a change found for the Project view", r.view, r.unchanged)
			}
			if len(projects.shown) != before {
				t.Fatal("the Projects view shows what was read for the Project view")
			}

			read(m.readStore(false, true))
			if got, want := projects.shown[len(projects.shown)-1], changes(); got != want {
				t.Errorf("after the next tick the Projects view shows change %v, want %v", got, want)
			}
			if r := read(m.readStore(false, true)); !r.unchanged {
				t.Error("the view loaded again with no change since")
			}
		})
	}
}

// TestALateReadForAnotherSubjectKeepsTheRetry: a view can go from one project or
// session to another and stay the current view. When the load for the new one
// failed, a read still on its way for the last one doesn't cancel the load at
// the next tick.
func TestALateReadForAnotherSubjectKeepsTheRetry(t *testing.T) {
	for name, tc := range map[string]struct {
		view ViewID
		// open shows session s's project, or its diff.
		open func(m *Model, s store.Session)
		// loaded is whether the view shows what the store has of session w-ask.
		loaded func(m *Model) bool
	}{
		"another project": {Project,
			func(m *Model, s store.Session) { m.views[Project].(*ProjectView).OpenSession(m, s) },
			func(m *Model) bool {
				v := m.views[Project].(*ProjectView)
				_, _, ok := rowOf(v, "session:w-ask")
				return v.loaded && ok
			}},
		"another session's diff": {Diff,
			func(m *Model, s store.Session) {
				if m.Current().ID() == Diff {
					m.Back()
				}
				m.views[Diff].(*DiffView).Open(m, store.Session{ID: s.ID})
			},
			func(m *Model) bool { return m.views[Diff].(*DiffView).session.Project == "web" }},
	} {
		t.Run(name, func(t *testing.T) {
			st := newStore(t)
			seedProjects(t, st, inProject{id: "a-ask", project: "api", status: isQuestion},
				inProject{id: "w-ask", project: "web", status: isQuestion})
			m := newModel(t, Options{Store: st, Views: Views(NewProjectsView(ProjectsOptions{Dir: goldenDir}),
				NewProjectView(ProjectOptions{}), NewDiffView(DiffOptions{}))})
			tc.open(m, store.Session{ID: "a-ask", Project: "api"})
			late := m.reload(false)().(readDone)

			tc.open(m, store.Session{ID: "w-ask", Project: "web"})
			failed := m.reload(false)().(readDone)
			failed.data, failed.viewErr = nil, errors.New("database is locked")
			m.applyRead(failed)
			if late.view != tc.view || m.Current().ID() != tc.view || late.changes != failed.changes {
				t.Fatalf("the late read is of %q at change %d, want %q, the current view, at change %d", late.view, late.changes, tc.view, failed.changes)
			}
			m.applyRead(late)
			if tc.loaded(m) {
				t.Fatal("the view shows web's session before any load of it succeeded")
			}

			m.applyRead(m.readStore(false, true)().(readDone))
			if !tc.loaded(m) {
				t.Error("the next tick didn't load what the view shows now")
			}
			if r := m.readStore(false, true)().(readDone); !r.unchanged {
				t.Error("the view loads again with no change since")
			}
		})
	}
}

// TestEverySwitchOutdatesTheReadsBeforeIt: whichever way the developer moves, a
// read asked for before doesn't count as one of what they see now, and the read
// that the move starts does. A move that goes nowhere outdates nothing.
func TestEverySwitchOutdatesTheReadsBeforeIt(t *testing.T) {
	for name, tc := range map[string]struct {
		move  func(m *Model) tea.Cmd
		stays bool
	}{
		"open":                 {move: func(m *Model) tea.Cmd { return m.Open(Diff) }},
		"back":                 {move: func(m *Model) tea.Cmd { cmd, _ := m.Back(); return cmd }},
		"go to a view behind":  {move: func(m *Model) tea.Cmd { return m.GoTo(Projects) }},
		"go to the same view":  {move: func(m *Model) tea.Cmd { return m.GoTo(Project) }},
		"go to a new view":     {move: func(m *Model) tea.Cmd { return m.GoTo(Diff) }},
		"open a missing view":  {move: func(m *Model) tea.Cmd { return m.Open("none") }, stays: true},
		"go to a missing view": {move: func(m *Model) tea.Cmd { return m.GoTo("none") }, stays: true},
	} {
		t.Run(name, func(t *testing.T) {
			m := newModel(t, Options{Store: newStore(t),
				Views: []View{newListView(Projects, 0), newListView(Project, 0), newListView(Diff, 0)}})
			m.applyRead(m.Open(Project)().(readDone))
			late := m.reload(false)().(readDone)
			cmd := tc.move(m)
			m.applyRead(late)
			if m.read != tc.stays {
				t.Errorf("after a read from before the move, the store counts as read: %v, want %v", m.read, tc.stays)
			}
			if cmd == nil {
				return
			}
			m.applyRead(cmd().(readDone))
			if !m.read {
				t.Error("after the move's own read, the store doesn't count as read")
			}
		})
	}
}

// TestTypedLineHints: beside a text for an agent, the line names the keys that
// send and cancel it (SC-008), also once the text is longer than its room.
// Short of room Esc goes first, then Enter.
func TestTypedLineHints(t *testing.T) {
	const reply = "reply to #7: "
	for _, tc := range []struct {
		label, enter string
		width        int
		hint         string
	}{
		{reply, "send", 80, "Enter send  Esc cancel"},
		{reply, "send", 160, "Enter send  Esc cancel"},
		{reply, "send", 53, "Enter send  Esc cancel"},
		{reply, "send", 52, "Enter send"},
		{reply, "send", 41, "Enter send"},
		{reply, "send", 40, ""},
		{"Deny Bash for #7. Note (optional): ", "deny", 80, "Enter deny  Esc cancel"},
		{"resume #7, and tell it (optional): ", "resume", 80, "Enter resume  Esc cancel"},
		{"/", "", 80, ""},
	} {
		// It opens at one size and is resized to the other, which fits it anew.
		m := newModel(t, Options{Views: []View{newListView(Projects, 3)}})
		m.Update(tea.WindowSizeMsg{Width: 200, Height: 24})
		m.StartInput(Prompt{Label: tc.label, Enter: tc.enter})
		m.Update(tea.WindowSizeMsg{Width: tc.width, Height: 24})
		for _, text := range []string{"", "short", strings.Repeat("long ", 60) + "end"} {
			m.input.ti.SetValue(text)
			m.input.ti.CursorEnd()
			line := ansi.Strip(m.renderLine())
			if w := ansi.StringWidth(line); w > tc.width {
				t.Errorf("%q at %d: %q is %d wide", tc.label, tc.width, line, w)
			}
			if !strings.HasPrefix(line, tc.label) || !strings.HasSuffix(line, tc.hint) || tc.hint == "" && strings.Contains(line, "Enter") {
				t.Errorf("%q at %d: the line is %q, want the hint %q", tc.label, tc.width, line, tc.hint)
			}
			typed := strings.TrimRight(strings.TrimSuffix(line, tc.hint), " ")
			if last := text[max(len(text)-5, 0):]; !strings.HasSuffix(typed, strings.TrimSpace(last)) {
				t.Errorf("%q at %d: the line %q doesn't show the end of the text", tc.label, tc.width, line)
			}
			if c := m.View().Cursor; c == nil || tc.hint != "" && c.X > tc.width-len(tc.hint)-inputHintGap {
				t.Errorf("%q at %d: the cursor %+v is on the hint", tc.label, tc.width, c)
			}
		}
	}
}
