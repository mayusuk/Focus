package tui

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// reposConfig is project api with the acme repos called names.
func reposConfig(names ...string) *config.Config {
	cfg := apiConfig()
	cfg.Projects[0].Repos = nil
	for _, n := range names {
		cfg.Projects[0].Repos = append(cfg.Projects[0].Repos,
			config.Repo{Path: "/src/" + n, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: n}})
	}
	return cfg
}

// groupMember is the session the n-th dispatch stores for repo, in state. Its
// ID is fs-<n>-<repo's name>.
func groupMember(n int, req core.DispatchRequest, repo config.Repo, state string) store.Session {
	s := dispatchedSession(n, req, state)
	s.ID += "-" + repo.GitHub.Name
	s.Repo, s.TicketRepo, s.GroupID = repo.GitHub.String(), req.Ticket.Repo, fmt.Sprintf("group-%d", n)
	return s
}

// dispatchGroup stores a session for each of the request's repos, Failed for
// those errs names, and returns what core's Dispatch does.
func dispatchGroup(ctx context.Context, st *store.Store, n int, req core.DispatchRequest, errs map[string]error) (core.Dispatched, error) {
	out := core.Dispatched{GroupID: fmt.Sprintf("group-%d", n)}
	var all []error
	for _, r := range req.Repos {
		err, state := errs[r.GitHub.Name], "working"
		if err != nil {
			state = "failed"
			all = append(all, fmt.Errorf("%s: %w", r.GitHub, err))
		}
		s, serr := st.InsertSession(ctx, groupMember(n, req, r, state))
		if serr != nil {
			return out, serr
		}
		if out.Session.ID == "" || (err == nil && out.Session.State == "failed") {
			out.Session = s
		}
		out.Repos = append(out.Repos, core.RepoDispatched{Repo: r, Session: s, Err: err})
	}
	return out, errors.Join(all...)
}

// repoPaths are the request's repos, by path.
func repoPaths(r core.DispatchRequest) string {
	var out []string
	for _, repo := range r.Repos {
		out = append(out, repo.Path)
	}
	return strings.Join(out, " ")
}

// TestDispatchChoosesRepos: Enter at once takes the ticket's own repo; Space
// chooses and drops repos, which go in the config's order; and the last one
// can't be dropped (J2.2, US1.7, US10.1).
func TestDispatchChoosesRepos(t *testing.T) {
	const needed = "At least one repo is needed: choose another before you drop acme/api"
	for _, tc := range []struct {
		name, ticket string
		keys         []string
		want         string
		message      string // shown before Enter
	}{
		{name: "enter at once", ticket: "ticket:acme/api#3", want: "/src/api"},
		{name: "a second one", ticket: "ticket:acme/api#3", keys: []string{"j", "j", "l", " "}, want: "/src/api /src/web"},
		{name: "config order", ticket: "ticket:acme/web#1", keys: []string{"j", "j", "h", " "}, want: "/src/api /src/web"},
		{name: "another instead", ticket: "ticket:acme/api#3", keys: []string{"j", "j", "l", " ", "h", " "}, want: "/src/web"},
		{name: "the last one", ticket: "ticket:acme/api#3", keys: []string{"j", "j", " "}, want: "/src/api", message: needed},
		{name: "chosen and dropped", ticket: "ticket:acme/api#3", keys: []string{"j", "j", "l", " ", " "}, want: "/src/api"},
		{name: "moving chooses nothing", ticket: "ticket:acme/api#3", keys: []string{"j", "j", "l"}, want: "/src/api"},
		{name: "space on other fields", ticket: "ticket:acme/api#3", keys: []string{" ", "j", " ", "j", "l", "j", " "}, want: "/src/api"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, v, f := startDispatch(t, dispatchSetup{status: readyClaude})
			selectRow(p, v, tc.ticket)
			p.keys("d")
			p.keys(tc.keys...)
			if tc.message != "" && !waitMessage(p, tc.message) {
				t.Error("the refusal isn't shown as an error")
			}
			p.keys("enter")
			reqs := waitRequests(p, f, 1)
			if len(reqs) != 1 || repoPaths(reqs[0]) != tc.want {
				t.Errorf("dispatched %+v, want one in %s", reqs, tc.want)
			}
		})
	}
}

// TestDispatchKeepsChosenRepos: changing the agent, the model or the note
// keeps the chosen repos, and Esc dispatches nothing.
func TestDispatchKeepsChosenRepos(t *testing.T) {
	open := func(t *testing.T) (*program, *fakeDispatch) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, codex: &readyCodex})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		waitChecked(p, v, "claude")
		waitChecked(p, v, "codex")
		p.keys("j", "j", "l", " ")
		return p, f
	}
	t.Run("changes", func(t *testing.T) {
		p, f := open(t)
		p.keys("k", "k", "l", "j", "l", "i")
		p.keys("esc") // the model line
		p.keys("j", "j", "i")
		p.typeText("Keep it small.")
		p.keys("enter")
		r := waitRequests(p, f, 1)[0]
		if repoPaths(r) != "/src/api /src/web" || r.Agent != "codex" || r.Model != "gpt-6.3-astra" || r.Note != "Keep it small." {
			t.Errorf("request %+v, want both repos on codex with the note", r)
		}
	})
	t.Run("esc", func(t *testing.T) {
		p, f := open(t)
		p.keys("esc")
		waitMessage(p, "Dispatch cancelled")
		time.Sleep(50 * time.Millisecond)
		if reqs := f.requests(); len(reqs) != 0 {
			t.Errorf("dispatched %+v", reqs)
		}
	})
}

// TestDispatchRepoHints: the hints show Space only on the Repo field of a
// project with several repos (SC-004, SC-008). There, at 80 columns, Esc
// cancel gives way to ? help, which lists it (Phase 4 plan, decision 19);
// elsewhere every key fits. With one repo, Space does nothing.
func TestDispatchRepoHints(t *testing.T) {
	const several = "Enter start  Space choose or drop  h/l move  j/k field  i type  ? help"
	const usual = "Enter start  j/k field  h/l change  i type  Esc cancel  ? help"
	for _, tc := range []struct {
		cfg        *config.Config
		agent, rep string
	}{
		{reposConfig("api", "web"), usual, several},
		{reposConfig("api"), usual, usual},
	} {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, cfg: tc.cfg, size: []int{80, 30}})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d")
		if s := p.screen(); !strings.Contains(s, tc.agent) {
			t.Errorf("on the Agent field, no hints %q:\n%s", tc.agent, s)
		}
		p.keys("j", "j")
		if s := p.screen(); !strings.Contains(s, tc.rep) {
			t.Errorf("on the Repo field, no hints %q:\n%s", tc.rep, s)
		}
		if len(tc.cfg.Projects[0].Repos) == 1 {
			p.keys(" ", "enter")
			if r := waitRequests(p, f, 1)[0]; repoPaths(r) != "/src/api" {
				t.Errorf("dispatched in %s", repoPaths(r))
			}
		}
	}
}

// TestDispatchReposResults: when all, some or none of the repos start, the
// message says how many and where, with the first error, and the group's row
// is on Running. When nothing was stored, the ticket is back in the backlog
// and can be dispatched again (US10.1; Phase 3 plan decision 12).
func TestDispatchReposResults(t *testing.T) {
	noServer, noBranch := errors.New("tmux: no server running"), errors.New("fatal: bad base\nhint: fetch it.")
	for _, tc := range []struct {
		name   string
		errs   map[string]error
		msg    string
		failed bool
		row    string // of the group
	}{
		{"all", nil, "Started 3 sessions on #3, in acme/api, acme/web and acme/docs: Claude Code · opus, each in a new worktree.", false,
			"api Working · web Working · docs Working"},
		{"one not", map[string]error{"web": noServer},
			"#3 didn't start in acme/web: tmux: no server running. Started 2 of 3 sessions, in acme/api and acme/docs. The group's row on Running shows them all.", true,
			"api Working · web Failed"},
		{"two not", map[string]error{"api": noBranch, "web": noServer},
			"#3 didn't start in acme/api and acme/web: fatal: bad base hint: fetch it. Started 1 of 3 sessions, in acme/docs. The group's row on Running shows them all.", true,
			"api Failed"},
		{"none", map[string]error{"api": noServer, "web": noServer, "docs": noServer},
			"Couldn't dispatch #3 in acme/api, acme/web and acme/docs: tmux: no server running. The group's row on Running shows them all.", true,
			"api Failed"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, cfg: reposConfig("api", "web", "docs"), size: []int{200, 30},
				do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
					return dispatchGroup(ctx, st, n, req, tc.errs)
				}})
			selectRow(p, v, "ticket:acme/api#3")
			p.keys("d", "j", "j", "l", " ", "l", " ", "enter")
			if failed := waitMessage(p, tc.msg); failed != tc.failed {
				t.Errorf("shown as an error: %v, want %v", failed, tc.failed)
			}
			wantOnRunning(p, v, "group:group-1")
			p.look(func(*Model) {
				if len(v.starting) != 0 || slices.Contains(rowKeys(v), "ticket:acme/api#3") {
					t.Errorf("the ticket is still starting: rows %v", rowKeys(v))
				}
			})
			if s := p.screen(); !strings.Contains(s, tc.row) {
				t.Errorf("the group's row doesn't show %q:\n%s", tc.row, s)
			}
		})
	}
	t.Run("nothing stored", func(t *testing.T) {
		p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, size: []int{200, 30},
			do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
				if n > 1 {
					return dispatchGroup(ctx, st, n, req, nil)
				}
				var out core.Dispatched
				for _, r := range req.Repos {
					out.Repos = append(out.Repos, core.RepoDispatched{Repo: r, Err: noServer})
				}
				return out, errors.Join(noServer, noServer)
			}})
		before := keysOf(p, v)
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "j", "j", "l", " ", "enter")
		if !waitMessage(p, "Couldn't dispatch #3 in acme/api and acme/web: tmux: no server running") {
			t.Error("not shown as an error")
		}
		p.look(func(m *Model) {
			if msg, _ := m.Message(); strings.Contains(msg, "group's row") {
				t.Errorf("the message names a row there isn't: %q", msg)
			}
			if r, _ := v.shown().Selected(); r.Key() != "ticket:acme/api#3" || r.(ticketRow).starting {
				t.Errorf("selected %q, want the ticket, not starting", r.Key())
			}
		})
		if after := keysOf(p, v); !slices.Equal(after, before) {
			t.Errorf("rows %v, want %v again", after, before)
		}
		p.keys("d", "j", "j", "l", " ", "enter")
		waitRequests(p, f, 2)
		wantOnRunning(p, v, "group:group-2")
	})
	t.Run("refused as a whole", func(t *testing.T) {
		p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, size: []int{200, 30},
			do: func(context.Context, *store.Store, int, core.DispatchRequest) (core.Dispatched, error) {
				return core.Dispatched{}, errors.New("read the ticket acme/api#3: gh: HTTP 502")
			}})
		selectRow(p, v, "ticket:acme/api#3")
		p.keys("d", "j", "j", "l", " ", "enter")
		waitMessage(p, "Couldn't dispatch #3: read the ticket acme/api#3: gh: HTTP 502")
	})
}

// TestDispatchReposFailureInSight: when some repos don't start, the status
// line of a terminal 100 columns wide still shows which one and why, though
// it cuts off the rest of the message.
func TestDispatchReposFailureInSight(t *testing.T) {
	p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, cfg: reposConfig("api", "web", "docs"), size: []int{100, 30},
		do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
			return dispatchGroup(ctx, st, n, req, map[string]error{"web": errors.New("tmux: no server running")})
		}})
	selectRow(p, v, "ticket:acme/api#3")
	p.keys("d", "j", "j", "l", " ", "l", " ", "enter")
	waitMessage(p, "didn't start")
	if s := p.statusLine(); !strings.Contains(s, "#3 didn't start in acme/web: tmux: no server running") {
		t.Errorf("the status line doesn't show what failed: %q", s)
	}
}

// TestDispatchReposStarting: the ticket's row says Starting…, at its place in
// the backlog, until the last session is in the view's data, though the
// store's backlog drops the ticket with the first.
func TestDispatchReposStarting(t *testing.T) {
	first, release := make(chan struct{}), make(chan struct{})
	p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude,
		do: func(ctx context.Context, st *store.Store, n int, req core.DispatchRequest) (core.Dispatched, error) {
			out := core.Dispatched{GroupID: "group-1"}
			for i, r := range req.Repos {
				if i == 1 {
					close(first)
					select {
					case <-release:
					case <-ctx.Done():
					}
				}
				s, err := st.InsertSession(ctx, groupMember(n, req, r, "working"))
				if err != nil {
					return out, err
				}
				out.Repos = append(out.Repos, core.RepoDispatched{Repo: r, Session: s})
			}
			out.Session = out.Repos[0].Session
			return out, nil
		}})
	selectRow(p, v, "ticket:acme/api#2") // not the backlog's first
	backlog := func() (keys []string) {
		return slices.DeleteFunc(keysOf(p, v), func(k string) bool { return !strings.HasPrefix(k, "ticket:") })
	}
	before := backlog()
	p.keys("d", "j", "j", "l", " ", "enter")
	waitMessage(p, "Starting Claude Code on #2 in acme/api and acme/web…")
	<-first
	p.waitFor(5*time.Second, "the first session", func(*Model) bool { return slices.Contains(rowKeys(v), "session:fs-1-api") })
	if after := backlog(); !slices.Equal(after, before) {
		t.Errorf("backlog %v with one session there, want %v", after, before)
	}
	if s := p.screen(); !strings.Contains(s, "◐ #2 Handle a closed board") || !strings.Contains(s, fmt.Sprintf("Backlog (%d)", len(before))) {
		t.Errorf("the row doesn't say Starting…:\n%s", s)
	}
	p.keys("d")
	waitMessage(p, "#2 is already starting")
	close(release)
	wantOnRunning(p, v, "group:group-1")
	if after := backlog(); slices.Contains(after, "ticket:acme/api#2") {
		t.Errorf("the ticket is still in the backlog: %v", after)
	}
}

// TestDispatchReposSettle: the row leaves the backlog once every session has
// been in the view's data, whenever it was: before the dispatch was done, in
// parts, or in a session archived since. Dispatched again from a
// session, the group's row is selected, or the one session left of it. Another project never shows the row.
func TestDispatchReposSettle(t *testing.T) {
	t2 := dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 2}}
	member := func(name string) store.Session {
		return store.Session{ID: name, Project: "api", Repo: "acme/" + name, TicketRepo: "acme/api", TicketNumber: 2, GroupID: "g", State: "working"}
	}
	done := dispatchDone{ticket: t2, again: true, out: core.Dispatched{Session: member("api"), GroupID: "g"}}
	for _, r := range reposConfig("api", "web").Projects[0].Repos {
		done.out.Repos = append(done.out.Repos, core.RepoDispatched{Repo: r, Session: member(r.GitHub.Name)})
	}
	setup := func(t *testing.T) (m *Model, v *ProjectView, show func(names ...string), starting func() bool) {
		v = NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }})
		m = newModel(t, Options{Views: []View{v}})
		v.ShowProject("api")
		v.SetConfig(apiConfig(), nil)
		show = func(names ...string) {
			d := projectData{project: "api", backlog: store.TicketSet{FetchedAt: tNow}}
			for _, tk := range backlogTickets() {
				if tk.Number != 2 || len(names) == 0 {
					d.backlog.Tickets = append(d.backlog.Tickets, tk)
				}
			}
			for _, n := range names {
				d.sessions = append(d.sessions, sessionData{session: member(n)})
			}
			v.Show(d)
		}
		show()
		v.startDispatch(m, core.DispatchRequest{Project: apiConfig().Projects[0], Ticket: t2.id, Repos: apiConfig().Projects[0].Repos}, t2)
		return m, v, show, func() bool { return slices.Contains(rowKeys(v), "ticket:acme/api#2") }
	}
	selected := func(v *ProjectView) string {
		r, _ := v.shown().Selected()
		return r.Key()
	}
	t.Run("in parts, after", func(t *testing.T) {
		m, v, show, starting := setup(t)
		v.dispatched(m, done)
		show("api")
		if !starting() || v.selectKey != "group:g" {
			t.Errorf("with one session: starting %v, still to select %q", starting(), v.selectKey)
		}
		show("api", "web")
		if starting() || selected(v) != "group:g" {
			t.Errorf("with both: starting %v, selected %s", starting(), selected(v))
		}
	})
	t.Run("all before", func(t *testing.T) {
		m, v, show, starting := setup(t)
		show("api", "web")
		if !starting() {
			t.Error("the row went before the dispatch was done")
		}
		v.dispatched(m, done)
		if starting() || selected(v) != "group:g" {
			t.Errorf("starting %v, selected %s", starting(), selected(v))
		}
	})
	t.Run("one archived meanwhile", func(t *testing.T) {
		m, v, show, starting := setup(t)
		show("api")
		show("web")
		v.dispatched(m, done)
		if starting() || selected(v) != "session:web" || v.selectKey != "" {
			t.Errorf("starting %v, selected %s, still to select %q", starting(), selected(v), v.selectKey)
		}
	})
	t.Run("another project shown", func(t *testing.T) {
		m, v, show, starting := setup(t)
		v.ShowProject("web")
		v.Show(projectData{project: "web", backlog: store.TicketSet{FetchedAt: tNow}})
		if starting() {
			t.Error("another project's backlog has the row")
		}
		v.dispatched(m, done)
		v.ShowProject("api")
		show("api", "web")
		if starting() || len(v.starting) != 0 {
			t.Error("still starting after coming back")
		}
	})
}

// TestDispatchReposTime: a dispatch has more time the more repos it goes to.
func TestDispatchReposTime(t *testing.T) {
	left := make(chan time.Duration, 2)
	p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude,
		do: func(ctx context.Context, _ *store.Store, _ int, _ core.DispatchRequest) (core.Dispatched, error) {
			at, _ := ctx.Deadline()
			left <- time.Until(at)
			return core.Dispatched{}, errors.New("no")
		}})
	for i, keys := range [][]string{{"d", "enter"}, {"d", "j", "j", "l", " ", "enter"}} {
		selectRow(p, v, "ticket:acme/api#3")
		p.keys(keys...)
		want := DispatchTimeout + time.Duration(i)*DispatchRepoTimeout
		if got := <-left; got > want || got < want-10*time.Second {
			t.Errorf("%d repos have %v, want about %v", i+1, got, want)
		}
		p.waitFor(5*time.Second, "the dispatch to end", func(*Model) bool { return len(v.starting) == 0 })
	}
}

// TestPickerReposLine: whatever the width, the repo under the cursor is in
// sight, and the line fits.
func TestPickerReposLine(t *testing.T) {
	cfg := reposConfig("api", "web", "mobile-app", "docs", "infrastructure", "design")
	pk := newPicker(NewProjectView(ProjectOptions{}), 1, cfg.Projects[0], dispatchTicket{id: tracker.TicketID{Repo: "acme/api", Number: 3}}, "", false)
	pk.field = fieldRepo
	for width := 30; width <= 200; width++ {
		for i, r := range pk.repos {
			pk.repo = i
			line := pk.reposLine(width)
			mark := "[ ]"
			if i == 0 {
				mark = "[x]"
			}
			if !strings.Contains(line, "‹"+mark+" "+r.GitHub.String()+"›") || ansi.StringWidth(line) > width {
				t.Errorf("at %d columns on %s: %q", width, r.GitHub, line)
			}
		}
	}
}

// TestPickerFooterRepo: with one repo chosen, the footer names it when the
// project has several, wherever the cursor is, with that repo's base. A
// project's only repo isn't named.
func TestPickerFooterRepo(t *testing.T) {
	cfg := reposConfig("api", "web", "mobile-app", "docs", "infrastructure", "design")
	cfg.Projects[0].Repos[1].Base = "develop"
	for _, tc := range []struct {
		name   string
		repos  int
		number int
		repo   string
		again  bool
		want   string
	}{
		{"several", 6, 3, "acme/api", false, "Starts in acme/api, in a new worktree from main, on branch pr-#3, with"},
		{"its own base", 6, 1, "acme/web", false, "Starts in acme/web, in a new worktree from develop, on branch pr-#1, with"},
		{"again", 6, 3, "acme/api", true, "Starts in acme/api, in a new worktree from main, on a new branch such as pr-#3-2, with"},
		{"only one", 1, 3, "acme/api", false, "Starts in a new worktree from main, on branch pr-#3, with"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := cfg.Projects[0]
			p.Repos = p.Repos[:tc.repos]
			pk := newPicker(NewProjectView(ProjectOptions{}), 1, p, dispatchTicket{id: tracker.TicketID{Repo: tc.repo, Number: tc.number}}, "", tc.again)
			for i := range pk.repos {
				pk.repo = i
				if got := pk.footer(); !strings.HasPrefix(got, tc.want) {
					t.Errorf("with the cursor on %s: %q, want %q", pk.repos[i].GitHub, got, tc.want)
				}
			}
		})
	}
}

// TestDispatchReposGolden snapshots the Repo field: with two repos, one and
// both chosen; with one; and with six, where the one under the cursor is in
// sight at 80 columns, and the footer names a chosen one that isn't. Run with -update to rewrite the snapshots.
func TestDispatchReposGolden(t *testing.T) {
	six := reposConfig("api", "web", "mobile-app", "docs", "infrastructure", "design")
	for _, tc := range []struct {
		name   string
		cfg    *config.Config
		keys   []string
		widths []int
	}{
		{"one-chosen", nil, []string{"j", "j", "l"}, []int{80, 200}},
		{"both-chosen", nil, []string{"j", "j", "l", " "}, []int{80, 200}},
		{"one-repo", reposConfig("api"), []string{"j", "j"}, []int{80, 200}},
		{"six-repos", six, []string{"j", "j", "l", "l", "l", "l", " "}, []int{80}},
		{"six-repos-moved", six, []string{"j", "j", "l", "l", "l", "l"}, []int{80}},
	} {
		for _, w := range tc.widths {
			t.Run(fmt.Sprintf("%s-%dx30", tc.name, w), func(t *testing.T) {
				p, v, _ := startDispatch(t, dispatchSetup{status: readyClaude, cfg: tc.cfg, size: []int{w, 30}})
				selectRow(p, v, "ticket:acme/api#3")
				p.keys("d")
				waitChecked(p, v, "claude")
				p.keys(tc.keys...)
				out := p.screen()
				checkSize(t, out, w, 30)
				golden.RequireEqual(t, out)
			})
		}
	}
}
