package tui

import (
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// router is a Model with every view, driven one message at a time. The
// commands its keys return are dropped, so nothing runs behind the test.
type router struct {
	t        *testing.T
	m        *Model
	projects *ProjectsView
	project  *ProjectView
	diff     *DiffView
	// heard are the actions KeyAction was told of.
	heard []string
}

// newRouter shows project api over st, with rebind changing the keys.
func newRouter(t *testing.T, st *store.Store, rebind func(*Action)) *router {
	t.Helper()
	now := func() time.Time { return tNow }
	f := &fakeDispatch{st: st}
	r := &router{
		t: t,
		projects: NewProjectsView(ProjectsOptions{Dir: goldenDir, Now: now, Getenv: func(string) string { return "" },
			HookOffers: offersOf()}),
		project: NewProjectView(ProjectOptions{Now: now, Steer: &fakeSteer{st: st}, Capture: (&fakeCapture{}).capture,
			Dispatch: f.dispatch, Attach: &fakeAttach{}, Refresh: func() {},
			Drivers: core.Drivers{"claude": &fakeDriver{name: "claude"}, "codex": &fakeDriver{name: "codex"}}}),
		diff: NewDiffView(DiffOptions{Now: now}),
	}
	r.m = newModel(t, Options{Store: st, Now: now, Views: Views(r.projects, r.project, r.diff), rebind: rebind,
		KeyAction: func(name string) { r.heard = append(r.heard, name) }})
	r.m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
	r.project.ShowProject("api")
	r.project.SetConfig(apiConfig(), nil)
	r.m.Open(Project)
	r.load()
	return r
}

func (r *router) load() { r.m.Update(r.m.reload(false)()) }

func (r *router) press(keys ...string) {
	for _, k := range keys {
		r.m.Update(keyMsg(k))
	}
}

// settle drops what a key left open or under way.
func (r *router) settle() {
	r.m.cancelInput()
	if r.m.overlay != nil {
		r.m.overlay.Cancel(r.m)
	}
	r.m.msg, r.m.query = message{}, ""
	r.project.busy, r.project.resuming, r.project.attaching = nil, nil, ""
	r.project.closeTicket()
}

// said is the message last shown.
func (r *router) said() string {
	text, _ := r.m.Message()
	return text
}

// openPicker opens the dispatch picker on acme/api#3.
func (r *router) openPicker() *picker {
	r.project.openPicker(r.m, dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 3}, title: "Show the board's order"}, "", false)
	return r.project.picker
}

// TestPickerKeys: each of the picker's keys does what it did before its keys
// went into the registry, KeyAction hears of it, and a key of the view or of
// every view does nothing in the picker.
func TestPickerKeys(t *testing.T) {
	st := newStore(t)
	type state struct {
		field        pickField
		agent, repo  int
		chosen       int
		open, typing bool
	}
	at := func(r *router) state {
		pk := r.project.picker
		if pk == nil {
			return state{open: r.m.Overlay() != nil}
		}
		return state{pk.field, pk.agent, pk.repo, len(pk.chosenRepos()), r.m.Overlay() != nil, r.m.Mode() == Insert}
	}
	on := func(f pickField) state { return state{field: f, chosen: 1, open: true} }
	for _, tc := range []struct {
		from pickField
		keys []string
		want state
		name string
	}{
		{fieldAgent, []string{"j", "down", "tab"}, on(fieldModel), "picker-next-field"},
		{fieldNote, []string{"j", "down", "tab"}, on(fieldNote), "picker-next-field"},
		{fieldNote, []string{"k", "up", "shift+tab"}, on(fieldRepo), "picker-prev-field"},
		{fieldAgent, []string{"k", "up", "shift+tab"}, on(fieldAgent), "picker-prev-field"},
		{fieldAgent, []string{"l", "right"}, state{agent: 1, chosen: 1, open: true}, "picker-next-choice"},
		{fieldAgent, []string{"h", "left"}, state{agent: 1, chosen: 1, open: true}, "picker-prev-choice"},
		{fieldRepo, []string{"l", "right"}, state{field: fieldRepo, repo: 1, chosen: 1, open: true}, "picker-next-choice"},
		{fieldRepo, []string{"h", "left"}, state{field: fieldRepo, repo: 1, chosen: 1, open: true}, "picker-prev-choice"},
		{fieldAgent, []string{" "}, on(fieldAgent), "picker-toggle-repo"},
		{fieldModel, []string{"i", "a"}, state{field: fieldModel, chosen: 1, open: true, typing: true}, "picker-type"},
		{fieldAgent, []string{"i", "a"}, state{field: fieldNote, chosen: 1, open: true, typing: true}, "picker-type"},
		{fieldAgent, []string{"esc", "ctrl+c"}, state{}, "picker-cancel"},
		{fieldAgent, []string{"enter"}, state{}, "picker-start"},
		{fieldRepo, []string{"b", "q", ":", "/", "z", "n", "g", "G", "d", "A", "ctrl+w", "home", "x"}, on(fieldRepo), ""},
	} {
		for _, key := range tc.keys {
			r := newRouter(t, st, nil)
			r.openPicker().field = tc.from
			r.press(key)
			if got := at(r); got != tc.want {
				t.Errorf("%q on field %d: %+v, want %+v", key, tc.from, got, tc.want)
			}
			if got := strings.Join(r.heard, " "); got != tc.name {
				t.Errorf("%q on field %d: KeyAction heard %q, want %q", key, tc.from, got, tc.name)
			}
			if len(r.m.pending) != 0 || !slices.Equal(r.m.stack, []ViewID{Projects, Project}) {
				t.Errorf("%q reached the view: pending %q, views %v", key, r.m.pending, r.m.stack)
			}
		}
	}
}

// TestPickerKeysInInsertMode: while the note is typed, the picker's keys are
// text, Esc goes back to the picker, and Enter dispatches.
func TestPickerKeysInInsertMode(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	pk := r.openPicker()
	r.press("i", "j", "h", " ", "a", "esc")
	if pk.note != "jh a" || r.m.Overlay() == nil || r.m.Mode() != Normal {
		t.Errorf("note %q, overlay %v, mode %v; want the note kept in the open picker", pk.note, r.m.Overlay(), r.m.Mode())
	}
	r.press("i", "x", "enter")
	if pk.note != "jh ax" || r.m.Overlay() != nil || !strings.HasPrefix(r.said(), "Starting Claude Code on #3") {
		t.Errorf("note %q, overlay %v, message %q; want it dispatched", pk.note, r.m.Overlay(), r.said())
	}
}

// TestPickerScope: the picker's actions work in the picker alone, those of
// every view but help don't work there, and the command line doesn't offer
// them.
func TestPickerScope(t *testing.T) {
	r := newRouter(t, newStore(t), nil)
	reg := r.m.Registry()
	n := 0
	for _, a := range reg.Actions() {
		own := strings.HasPrefix(a.Name, "picker-")
		if own {
			n++
		}
		want := own || a.Name == "help"
		if _, ok := reg.Key(Picker, a.Name); a.WorksIn(Picker) != want || ok != want {
			t.Errorf("%s: works in the picker %v, with a key %v; want %v", a.Name, a.WorksIn(Picker), ok, want)
		}
		for _, v := range []ViewID{Projects, Project, Diff} {
			if own && slices.Contains(reg.Names(v), a.Name) {
				t.Errorf("the command line offers %s in the %s view", a.Name, v)
			}
		}
	}
	if n == 0 {
		t.Error("the picker has no actions")
	}
	r.m.runCommand("picker-start")
	if got := r.said(); got != "“picker-start” doesn't work in the api view" {
		t.Errorf("message %q", got)
	}
}

// moved gives every action one key, a Cyrillic letter that no text has.
func moved() (rebind func(*Action), keys map[string]string) {
	keys = map[string]string{}
	return func(a *Action) {
		key := string(rune('А' + len(keys)))
		keys[a.Name], a.Keys = key, []string{key}
	}, keys
}

// sweep checks texts drawn while every action is on another key.
type sweep struct {
	t    *testing.T
	keys map[string]string
	// literal finds a default key named in a text.
	literal *regexp.Regexp
}

func newSweep(t *testing.T, keys map[string]string) *sweep {
	var labels []string
	for _, a := range defaultKeys().reg.Actions() {
		for _, k := range a.Keys {
			switch l := KeyLabel(k); l {
			case "a", "A", ":", "1", "2", "3", "4": // a word, punctuation and numbers: see below
			default:
				labels = append(labels, regexp.QuoteMeta(l))
			}
		}
	}
	return &sweep{t: t, keys: keys, literal: regexp.MustCompile(
		`(?m)(?:^|[\s(·/│])(?:` + strings.Join(labels, "|") + `)(?:[\s,;:.)/│]|$)` +
			`|(?:attach with|[Pp]ress) [aA:](?:\W|$)|(?:^|[.:;·│] *)[aA] (?:tries|brings|archives?|attach|on the)\b` +
			`|(?:^|[\s:])[1-4] (?:goes|Running|Outside|Backlog|Archived)\b`)}
}

// typed are the keys of Insert mode, which can't be moved, and marks that
// look like keys.
var typed = strings.NewReplacer("[y/N]", "", "[ ]", "", "[x]", "", "and Enter to leave", "", "Tab completes", "")

// check fails when text names a default key, or lacks the key of one of the
// actions in want.
func (s *sweep) check(what, text string, want ...string) {
	s.t.Helper()
	text = typed.Replace(ansi.Strip(text))
	if got := s.literal.FindString(text); got != "" {
		s.t.Errorf("%s names the default key %q:\n%s", what, strings.TrimSpace(got), text)
	}
	for _, name := range want {
		if key := s.keys[name]; key == "" || !strings.Contains(text, key) {
			s.t.Errorf("%s doesn't name %s's key %q:\n%s", what, name, key, text)
		}
	}
}

// TestSweepFindsLiteralKeys: the sweep below would catch each way a text has
// named a key, and nothing else.
func TestSweepFindsLiteralKeys(t *testing.T) {
	s := newSweep(t, nil)
	for text, found := range map[string]bool{
		"u resumes it, with a prompt if you type one.":     true,
		"More choices: attach with a":                      true,
		"Kept #20: A archives it.":                         true,
		"you moved on while Focus checked it. a tries":     true,
		"Archived: A brings it back":                       true,
		"PR #31 · open · w: worktree":                      true,
		"Press h or l for another agent.":                  true,
		"y approve · n deny":                               true,
		"Ctrl-W, then":                                     true,
		"page: Tab goes there":                             true,
		"on the Backlog tab: 3 goes there":                 true,
		"d dispatch  1 Running  4 Archived":                true,
		"press / to search":                                true,
		"Enter peeks at the selected session":              true,
		"A permission request waits":                       false,
		"Wants to use a tool":                              false,
		"it's done: a remote didn't answer":                false,
		":resume resumes it":                               false,
		"Archived (4)":                                     false,
		"Stop #7? Its worktree and branch stay.":           false,
		"Type quit and press Ж. Sessions keep running.":    false,
		"Couldn't read acme/api: gh: HTTP 502 (try later)": false,
	} {
		if got := s.literal.MatchString(text); got != found {
			t.Errorf("%q: found %v, want %v", text, got, found)
		}
	}
}

// sweepSessions are peekStates with what the panel shows otherwise: each
// kind of limit, a permission Focus doesn't hold, archived and cleaned-up
// sessions, and a ticket group.
func sweepSessions() []seeded {
	limit := func(id string, n int, agent, kind string) seeded {
		return seeded{id: id, ticket: n, title: id, agent: agent, since: time.Minute, waiting: &core.Waiting{Limit: kind},
			status: rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}}
	}
	return append(peekStates(),
		limit("login", 51, "claude", rules.LoginExpired.String()), limit("codex-login", 52, "codex", rules.LoginExpired.String()),
		limit("billing", 53, "claude", rules.Billing.String()), limit("some-limit", 54, "claude", ""),
		seeded{id: "not-held", ticket: 55, title: "Not held", status: rules.Status{State: rules.Blocked, Reason: rules.Permission},
			since: time.Minute, waiting: &core.Waiting{Tool: "Bash"}},
		seeded{id: "cleaned", ticket: 56, title: "Cleaned", status: rules.Status{State: rules.Done}, cleaned: true, since: time.Hour,
			pr: &store.PullRequest{Number: 60, State: "MERGED", Merged: true}},
		seeded{id: "g-api", ticket: 57, title: "Group", group: "g", status: rules.Status{State: rules.Stopped}, since: time.Hour},
		seeded{id: "g-web", ticket: 57, title: "Group", group: "g", repo: "acme/web", ticketRepo: "acme/api",
			status: rules.Status{State: rules.Working}, since: time.Hour},
		seeded{id: "old-stopped", ticket: 58, title: "Old", status: rules.Status{State: rules.Stopped}, archived: true},
		seeded{id: "old-done", ticket: 59, title: "Older", status: rules.Status{State: rules.Done}, archived: true},
	)
}

// each selects every row of the Project view, on every tab, with the ticket
// group and the Done line open.
func (r *router) each(fn func(key string)) {
	v := r.project
	v.setGroupOpen("g", true)
	v.setDoneOpen(true)
	for page, l := range v.lists {
		v.panes[0].ShowPage(page)
		for i := range l.Rows() {
			v.setDoneOpen(true) // fn may have closed it
			row := l.Rows()[i]
			if !selectable(row) {
				continue
			}
			l.Select(i)
			fn(row.Key())
		}
	}
	v.panes[0].ShowPage(runningPage)
}

// TestTextsFollowTheKeys moves every action to another key, goes through the
// views' texts, refusals, questions, messages and hints, and fails on one
// that still names a default key (US11.5). Where a text must name a key, it
// also checks that it is the new one.
func TestTextsFollowTheKeys(t *testing.T) {
	st := newStore(t)
	sessions := sweepSessions()
	seedSessions(t, st, sessions...)
	seedBacklog(t, st, tNow.Add(-time.Minute), sessions...)
	holdRequests(t, st)
	rebind, keys := moved()
	r := newRouter(t, st, rebind)
	s, m, v := newSweep(t, keys), r.m, r.project

	t.Run("panel", func(t *testing.T) {
		s.t = t
		want := map[string][]string{
			"session:perm":        {"approve", "deny", "next-pane", "down", "up", "attach"},
			"session:not-held":    {"attach"},
			"session:ask":         {"reply", "attach"},
			"session:unclear":     {"reply", "attach"},
			"session:limit":       {"reply"},
			"session:login":       {"attach", "reply"},
			"session:codex-login": {"reply"},
			"session:billing":     {"reply"},
			"session:some-limit":  {"attach", "reply"},
			"session:failed":      {"resume"},
			"session:stopped":     {"resume"},
			"session:done":        {"clean-up"},
			"session:cleaned":     {"diff"},
			"session:old-stopped": {"archive", "remove"},
			"session:old-done":    {"archive", "remove"},
		}
		for _, open := range []bool{false, true} {
			v.peek.open = open
			r.each(func(key string) {
				what := fmt.Sprintf("the panel on %s, open %v", key, open)
				text := strings.Join([]string{v.peekAbove(200, 60), v.peek.requests.Render(200, 60), m.hintLine()}, "\n")
				switch {
				case strings.HasPrefix(key, "ticket:"): // which has no panel
					s.check(what, m.hintLine(), "dispatch", "tab-running")
				case !open: // only the hints show
					s.check(what, m.hintLine(), "peek")
				default:
					s.check(what, text, want[key]...)
				}
				delete(want, map[bool]string{true: key}[open])
				s.check("the screen on "+key, m.Render())
			})
		}
		if len(want) > 0 {
			t.Errorf("no such rows: %v", want)
		}
		v.setGroupOpen("g", false)
		pick(v, "group:g")
		s.check("a closed group's panel", v.peekAbove(200, 60), "peek")
		s.check("a closed group's advice", func() string { a, _ := v.SelectedGroup(); return a }(), "peek")
		v.setDoneOpen(false)
		pick(v, doneKey)
		s.check("the closed Done line's panel", v.peekAbove(200, 60), "peek")
		s.check("the closed Done line's advice", func() string { a, _ := v.SelectedGroup(); return a }(), "peek")
	})

	t.Run("refusals", func(t *testing.T) {
		s.t = t
		want := map[string][]string{
			"clean-up stopped":   {"remove"},
			"reply perm":         {"approve", "deny", "attach"},
			"reply not-held":     {"attach"},
			"reply failed":       {"resume"},
			"approve not-held":   {"attach"},
			"deny not-held":      {"attach"},
			"attach stopped":     {"resume"},
			"resume old-stopped": {"archive"},
			"dispatch old-done":  {"archive"},
		}
		r.each(func(key string) {
			row, ok := v.selectedSession()
			if !ok {
				return
			}
			for _, name := range []string{"clean-up", "resume", "reply", "approve", "deny", "stop", "mark-done", "attach", "dispatch"} {
				id := name + " " + row.sd.session.ID
				s.check("refusal "+id, v.refusal(name, row), want[id]...)
				delete(want, id)
			}
		})
		if len(want) > 0 {
			t.Errorf("not refused: %v", want)
		}
	})

	// Every key, on every row: what it asks and says, and that it ran.
	t.Run("keys", func(t *testing.T) {
		s.t = t
		r.each(func(row string) {
			for _, a := range m.reg.Actions() {
				if _, ok := m.reg.Key(Project, a.Name); !ok || slices.Contains([]string{"back", "diff", "next-page", "prev-page", "tab-running", "tab-outside", "tab-backlog", "tab-archived", "close-group", "down", "up", "top", "bottom", "zoom", "next-pane"}, a.Name) {
					continue // these move away from the row
				}
				r.heard = nil
				open := v.openGroups["g"]
				r.press(keys[a.Name])
				if !slices.Equal(r.heard, []string{a.Name}) {
					t.Errorf("%s's key ran %v", a.Name, r.heard)
				}
				what := a.Name + " on " + row
				if m.input != nil && a.Name != "search" { // whose line starts with /, as in vim
					s.check("the question of "+what, m.input.Label+" "+m.input.Short)
				}
				s.check("the message of "+what, r.said())
				s.check("the panel after "+what, v.peekAbove(200, 60))
				r.settle()
				if v.openGroups["g"] != open {
					v.setGroupOpen("g", open)
				}
			}
		})
		v.panes[0].ShowPage(archivedPage)
		v.openFilter(m)
		s.check("the filter on the Archived tab", r.said(), "tab-backlog")
		v.panes[0].ShowPage(runningPage)
		m.findNext(true)
		s.check("n before a search", r.said(), "search")
		r.press("ctrl+c")
		s.check("Ctrl-C", r.said(), "command-line")
		if strings.Contains(r.said(), ":") {
			t.Errorf("Ctrl-C says %q, but : no longer opens the command line", r.said())
		}
		r.settle()
	})

	t.Run("messages", func(t *testing.T) {
		s.t = t
		pick(v, "session:working")
		uncommitted := core.Removal{Work: workspace.RemovalCheck{Uncommitted: []string{"a"}}}
		noConv := fmt.Errorf("x: %w", core.ErrNoConversation)
		job := func(id string, clean bool) removal { return removal{id: id, name: "#1", clean: clean} }
		v.attachGen, v.attaching = 7, "stopped"
		for _, tc := range []struct {
			what string
			msg  tea.Msg
			want string
		}{
			{"attach, moved on", attachChecked{gen: 7, id: "stopped", name: "#20"}, "attach"},
			{"archive, moved on", archiveChecked{id: "stopped", name: "#20"}, "archive"},
			{"remove, moved on", removalChecked{job: job("stopped", false)}, "remove"},
			{"clean up, moved on", removalChecked{job: job("stopped", true)}, "clean-up"},
			{"remove, uncommitted work", removalChecked{job: job("working", false), found: uncommitted}, "archive"},
			{"clean up, uncommitted work", removalChecked{job: job("working", true), found: uncommitted}, "clean-up"},
			{"resume, moved on", resumeDone{id: "stopped", name: "#20", err: noConv}, "resume"},
			{"resume, not sent", resumeDone{id: "stopped", name: "#20", err: core.ErrPromptNotSent}, "reply"},
		} {
			v.Receive(m, tc.msg)
			s.check(tc.what, r.said(), tc.want)
			r.settle()
		}
		// The questions of the lifecycle, and their second ones.
		for _, clean := range []bool{false, true} {
			found := core.Removal{Session: store.Session{Branch: "pr-#1"}, HasWorktree: true, Running: true,
				Work: workspace.RemovalCheck{BranchHead: "c1", Unpushed: 2, Ignored: 3}}
			v.Receive(m, removalChecked{job: job("working", clean), found: found})
			s.check("the question", m.input.Label+m.input.Short)
			r.press("y", "enter")
			s.check("the branch's question", m.input.Label)
			r.press("esc")
			s.check("calling it off", r.said())
			r.settle()
		}
		v.cfgErr = errors.New("broken")
		v.openPicker(m, dispatchTicket{}, "", false)
		s.check("dispatching with a broken config", r.said(), "edit-config")
		v.cfgErr = nil
		r.settle()
	})

	t.Run("merges at 80 columns", func(t *testing.T) {
		s.t = t
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		defer m.Update(tea.WindowSizeMsg{Width: 200, Height: 60})
		for n := 1; n <= 2; n++ {
			for i := range n {
				m.merged.waiting = append(m.merged.waiting, store.Session{ID: fmt.Sprint(i), Project: "api", TicketNumber: 18 + i})
			}
			m.announceMerged()
			s.check("the announcement", r.said(), "clean-up")
			s.check("the status line", m.renderStatus(), "clean-up")
			r.settle()
		}
	})

	t.Run("empty states", func(t *testing.T) {
		s.t = t
		data, was := v.data, v.data
		defer func() { v.data = was; v.setRows() }()
		rows := func() string {
			v.setRows()
			var out []string
			for _, l := range v.lists {
				out = append(out, l.Render(200, 60))
			}
			return strings.Join(out, "\n")
		}
		data.sessions, data.archived = nil, nil
		v.data = data
		s.check("no sessions", rows(), "dispatch", "archive")
		v.filter = parseFilter("no-such-label")
		s.check("no match", rows(), "back")
		v.filter = backlogFilter{}
		v.data.backlog.Error = "gh: HTTP 502"
		s.check("a stale backlog", rows(), "refresh")
		v.data.backlog = store.TicketSet{Error: "gh: HTTP 502"}
		s.check("no backlog", rows(), "refresh")
	})

	t.Run("picker", func(t *testing.T) {
		s.t = t
		pk := r.openPicker()
		for f := range numFields {
			pk.field = f
			s.check(fmt.Sprint("the picker on field ", f), pk.Render(78, 40)+"\n"+m.overlayHints(),
				"picker-start", "picker-next-field", "picker-prev-field", "picker-prev-choice", "picker-next-choice", "picker-type", "picker-cancel")
		}
		pk.field = fieldRepo
		s.check("the repo field's hints", m.overlayHints(), "picker-toggle-repo")
		r.press(keys["picker-toggle-repo"])
		s.check("dropping the last repo", r.said())
		drivers := v.opts.Drivers
		v.opts.Drivers = nil
		s.check("an agent Focus can't start", pk.Render(78, 40), "picker-prev-choice", "picker-next-choice")
		v.opts.Drivers = drivers
		r.heard = nil
		r.press("esc", "j", "enter")
		if len(r.heard) != 0 || m.Overlay() == nil {
			t.Errorf("the picker's default keys still ran %v", r.heard)
		}
		r.press(keys["picker-cancel"])
		if m.Overlay() != nil {
			t.Error("the picker's own cancel key didn't close it")
		}
		r.settle()
	})

	t.Run("diff", func(t *testing.T) {
		s.t = t
		d := r.diff
		d.id, d.session = "review", store.Session{ID: "review", Agent: "claude", Repo: "acme/api", Branch: "pr-#18", TicketNumber: 18}
		m.Open(Diff)
		defer m.Back()
		parsed, err := (&fakeSource{raw: worktreeRaw}).Diff(workspace.Worktree{})
		if err != nil {
			t.Fatal(err)
		}
		failed := errors.New("gh: HTTP 502")
		pr := reviewPR()
		loaded := diffState{d: parsed, number: pr.Number, head: pr.HeadSHA, at: tNow.Add(-time.Hour)}
		stale, old, other := loaded, loaded, loaded
		stale.err, old.head, other.number = failed, "0ld", 12
		// The file list's letters look like keys, so it is read by its notes.
		draw := func() string {
			d.setRows()
			text := d.header(200, 40) + "\n" + d.checksHeader(200, 40) + "\n" + m.hintLine()
			for _, l := range []*List{d.files, d.hunks, d.checks} {
				for _, row := range l.Rows() {
					if n, ok := row.(NoteRow); ok {
						text += "\n" + n.Label
					}
				}
			}
			return text
		}
		for _, tc := range []struct {
			what    string
			pr      *store.PullRequest
			wt, prd diffState
			ahead   bool
			want    []string
		}{
			{"the worktree's", nil, loaded, diffState{}, false, []string{"open-file"}},
			{"a worktree that didn't load", nil, diffState{err: failed}, diffState{}, false, []string{"refresh-diff"}},
			{"the PR's", pr, loaded, loaded, false, []string{"switch-diff", "send-check", "open-file"}},
			{"ahead", pr, loaded, loaded, true, []string{"switch-diff"}},
			{"stale", pr, loaded, stale, false, []string{"refresh-diff"}},
			{"an old head", pr, loaded, old, false, []string{"refresh-diff"}},
			{"another PR", pr, loaded, other, false, []string{"refresh-diff"}},
			{"a PR that didn't load", pr, loaded, diffState{err: failed}, false, []string{"refresh-diff", "switch-diff"}},
		} {
			d.pr, d.wt, d.prd, d.ahead, d.chose = tc.pr, tc.wt, tc.prd, tc.ahead, false
			d.shownMode = noMode
			s.check("the Diff view, "+tc.what, draw(), tc.want...)
		}
		r.press(keys["switch-diff"])
		s.check("switching to a PR that didn't load", r.said(), "refresh-diff")
		d.prd = loaded
		r.press(keys["send-check"])
		s.check("sending from the files", r.said(), "send-check", "diff-next-page")
		m.focus[Diff] = hunksPane
		r.press(keys["open-file"])
		s.check("opening from the hunks", r.said(), "open-file")
		d.checkSent(m, checkSent{id: "s", check: "lint", err: codehost.ErrLogNotReady})
		s.check("a log that isn't ready", r.said(), "send-check")
		r.settle()
	})

	t.Run("projects", func(t *testing.T) {
		s.t = t
		p := r.projects
		p.Receive(m, hooksWorked{})
		s.check("the hooks, moved on", r.said(), "hooks-install")
		m.GoTo(Projects)
		p.cfgRead, p.checks = true, twoMissing
		draw := func() string { p.setRows(); return p.above(200, 60) + "\n" + m.hintLine() + "\n" + m.Render() }
		p.cfg = &config.Config{}
		s.check("no projects", draw(), "edit-config", "hooks-install", "quit")
		r.press(keys["open-project"])
		s.check("nothing to open", r.said(), "edit-config")
		p.data.totals.Projects = []core.ProjectCount{{Project: "old", Sessions: 1}}
		s.check("only projects taken out", draw(), "edit-config")
		p.cfgErr = config.Problems{{File: "config.toml", Message: "is broken", Fix: "mend it"}}
		s.check("a broken config", draw(), "edit-config")
		for _, name := range []string{"doctor", "hooks-install"} {
			r.press(keys[name])
			s.check("the message of "+name, r.said())
		}
	})
}

// noKey leaves the action called name without a key in its own view: it is
// bound in another.
func noKey(names ...string) func(*Action) {
	return func(a *Action) {
		if slices.Contains(names, a.Name) {
			a.Views, a.KeyViews = append(slices.Clone(a.Views), "elsewhere"), []ViewID{"elsewhere"}
		}
	}
}

// TestActionWithoutAKey: texts name an action that has no key by its command,
// which runs it, and the hint line leaves it out.
func TestActionWithoutAKey(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, peekStates()...)
	r := newRouter(t, st, noKey("resume", "picker-type", "picker-prev-choice"))
	v := r.project
	v.peek.open = true
	pick(v, "session:stopped")
	if text := ansi.Strip(v.peekAbove(200, 60)); !strings.Contains(text, ":resume resumes it, with a prompt") {
		t.Errorf("the panel:\n%s", text)
	}
	row, _ := v.selectedSession()
	if got, want := v.refusal("attach", row), "nothing to attach to; :resume resumes it"; !strings.HasSuffix(got, want) {
		t.Errorf("the refusal %q, want it to end %q", got, want)
	}
	if hints := ansi.Strip(r.m.hintLine()); strings.Contains(hints, "resume") || !strings.Contains(hints, "m mark done") {
		t.Errorf("the hints are %q, want all but resume", hints)
	}
	r.press(":", "r", "e", "s", "u", "m", "e", "enter")
	if r.m.input == nil || r.m.input.Label != "resume #20, and tell it (optional): " {
		t.Errorf(":resume didn't run: %q", r.said())
	}
	r.settle()

	pk := r.openPicker()
	if text := ansi.Strip(pk.Render(78, 40)); !strings.Contains(text, "none · :picker-type to type one") {
		t.Errorf("the picker:\n%s", text)
	}
	if got, want := ansi.Strip(r.m.overlayHints()), "Enter start  j/k field  l change  Esc cancel  ? help"; got != want {
		t.Errorf("the picker's hints are %q, want %q", got, want)
	}
}

// TestLongKeysAt80Columns: with every key on a label as long as a terminal
// sends, the status line still names the session and how to go on beside long
// counts, and a question keeps its start and its end.
func TestLongKeysAt80Columns(t *testing.T) {
	kept := core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{Uncommitted: []string{"a", "b", "c"}}}
	for key, want := range map[string][3]string{
		"ctrl+shift+up":     {"#18 Done: Ctrl-Shift-↑", "2 Done: Ctrl-Shift-↑", "Kept #20: Ctrl-Shift-↑"},
		"ctrl+shift+pgdown": {"#18 Done: :clean-up on", "2 Done: :clean-up", "Kept #20: :archive arc"},
	} {
		// Each action gets the key in its turn: two can't share it.
		only := func(name string) *router {
			r := newRouter(t, newStore(t), func(a *Action) {
				if a.Name == name {
					a.Keys = []string{key}
				}
			})
			r.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			r.m.counts.Count = core.Count{Blocked: 5, Failed: 1, Review: 1}
			r.m.msg = message{}
			return r
		}
		status := func(r *router, want string) {
			t.Helper()
			line := ansi.Strip(r.m.renderStatus())
			if !strings.Contains(line, "Projects › api  "+want) || !strings.HasSuffix(line, "Blocked 5 (1 failed) · Review 1") {
				t.Errorf("%s: the status line is %q, want %q in it", key, line, want)
			}
		}
		for n := 1; n <= 2; n++ {
			r := only("clean-up")
			for i := range n {
				r.m.merged.waiting = append(r.m.merged.waiting, store.Session{ID: fmt.Sprint(i), Project: "api", TicketNumber: 18 + i})
			}
			r.m.announceMerged()
			status(r, want[n-1])
		}
		r := only("archive")
		r.m.Inform(removal{name: "#20"}.uncommitted(r.m.keys(), kept))
		status(r, want[2])

		found := core.Removal{Session: store.Session{Branch: "pr-#20-with-a-long-name"}, HasWorktree: true, Running: true,
			Work: workspace.RemovalCheck{BranchHead: "c1", Ignored: 12}}
		r = only("remove")
		j := removal{name: "#20"}
		r.m.StartInput(Prompt{Label: j.question(found), Short: j.shortQuestion(found)})
		if line := ansi.Strip(r.m.renderLine()); !strings.HasPrefix(line, "Remove #20: worktree, branch?") || !strings.Contains(line, "agent stops. [y/N]") {
			t.Errorf("%s: the question is %q", key, line)
		}
	}
}

// TestKeysText fills in keys, and leaves the arguments' own braces and signs
// alone.
func TestKeysText(t *testing.T) {
	reg, err := NewRegistry(
		Action{Name: "go", Keys: []string{"%"}, Hint: "h", Run: noop},
		Action{Name: "stop-it", Views: []ViewID{Diff}, Keys: []string{"x"}, Hint: "h", Run: noop})
	if err != nil {
		t.Fatal(err)
	}
	k := Keys{reg}
	if got, want := k.Text(Project, "{go} goes on with %s, {stop-it} ends it", "{go} 100%d"), "% goes on with {go} 100%d, :stop-it ends it"; got != want {
		t.Errorf("Text = %q, want %q", got, want)
	}
	if got := (Keys{}).Label(Project, "go"); got != ":go" {
		t.Errorf("without a registry the label is %q, want :go", got)
	}
}

// TestTextsNameRealActions: each action in braces in a text of this package
// is in the registry, so a slip in its name can't show as a command that
// doesn't exist.
func TestTextsNameRealActions(t *testing.T) {
	pkgs, err := parser.ParseDir(token.NewFileSet(), ".", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	reg, n := defaultKeys().reg, 0
	for file, f := range pkgs["tui"].Files {
		if strings.HasSuffix(file, "_test.go") {
			continue
		}
		ast.Inspect(f, func(node ast.Node) bool {
			lit, ok := node.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			text, err := strconv.Unquote(lit.Value)
			if err != nil {
				t.Fatal(err)
			}
			for _, ref := range actionRef.FindAllString(text, -1) {
				n++
				if _, ok := reg.Action(strings.Trim(ref, "{}")); !ok {
					t.Errorf("%s: %q names %s, which is no action", file, text, ref)
				}
			}
			return true
		})
	}
	if n == 0 {
		t.Error("no text names an action")
	}
}
