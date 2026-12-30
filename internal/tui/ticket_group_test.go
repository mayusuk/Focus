package tui

import (
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

var (
	isWorking  = rules.Status{State: rules.Working}
	isReview   = rules.Status{State: rules.ReadyForReview}
	isDone     = rules.Status{State: rules.Done}
	isFailed   = rules.Status{State: rules.Failed}
	isStopped  = rules.Status{State: rules.Stopped}
	isQuestion = rules.Status{State: rules.Blocked, Reason: rules.Question}
	isPerm     = rules.Status{State: rules.Blocked, Reason: rules.Permission}
)

// grouped is a session of ticket #7's group g1, in acme/<repo>.
func grouped(repo string, st rules.Status, since time.Duration) seeded {
	s := seeded{id: repo, ticket: 7, title: "Add rate limits", repo: "acme/" + repo, ticketRepo: "acme/api",
		group: "g1", status: st, since: since, target: "focus-" + repo}
	if st == isQuestion {
		s.waiting = &core.Waiting{Question: "Which limit for " + repo + "?"}
	}
	return s
}

// TestTicketGroupState: a group's state and reason, its place in the list
// and its wait or time come from its sessions' (FR-014, FR-040; Phase 3
// plan decision 16).
func TestTicketGroupState(t *testing.T) {
	const m = time.Minute
	type member struct {
		status rules.Status
		since  time.Duration
		fresh  bool // not yet recomputed
	}
	for _, tc := range []struct {
		name    string
		members []member
		state   string
		place   group
		since   time.Duration
	}{
		{"Blocked with Ready", []member{{isReview, m, false}, {isQuestion, 4 * m, false}}, "Blocked: question 4m", groupNeedsYou, 4 * m},
		{"Failed with Working", []member{{isWorking, 9 * m, false}, {isFailed, 3 * m, false}}, "Failed 3m", groupNeedsYou, 3 * m},
		{"the longest wait counts", []member{{isQuestion, 2 * m, false}, {isPerm, 8 * m, false}}, "Blocked: permission 8m", groupNeedsYou, 8 * m},
		{"Blocked with an older failure", []member{{isQuestion, 2 * m, false}, {isFailed, 8 * m, false}}, "Blocked: question 8m", groupNeedsYou, 8 * m},
		{"both ready", []member{{isReview, 5 * m, false}, {isReview, 2 * m, false}}, "Ready for review", groupReview, 2 * m},
		{"ready with Done", []member{{isReview, 5 * m, false}, {isDone, 7 * m, false}}, "Ready for review", groupReview, 5 * m},
		{"all Done", []member{{isDone, 5 * m, false}, {isDone, 7 * m, false}}, "Done", groupDone, 5 * m},
		{"Stopped with Done", []member{{isStopped, 5 * m, false}, {isDone, 7 * m, false}}, "Working", groupWorking, 5 * m},
		{"one not yet recomputed", []member{{isWorking, 1 * m, true}, {isReview, 7 * m, false}}, "Working", groupWorking, m},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var sessions []sessionData
			for i, mb := range tc.members {
				s := store.Session{ID: fmt.Sprint(i), Repo: fmt.Sprint("acme/", i), GroupID: "g1", TicketNumber: 7,
					State: core.StateName(mb.status.State), Reason: core.ReasonName(mb.status.Reason), StateSince: tNow.Add(-mb.since)}
				if mb.fresh {
					s.State, s.Reason = "", ""
				}
				sessions = append(sessions, sessionData{session: s})
			}
			entries := groupSessions(sessions, nil)
			if len(entries) != 1 || entries[0].group == nil {
				t.Fatalf("entries %+v, want one group", entries)
			}
			e := entries[0]
			r := groupRow{g: *e.group, cols: &sessionColumns{}, now: func() time.Time { return tNow }}
			if r.stateText() != tc.state || e.place() != tc.place || !e.since().Equal(tNow.Add(-tc.since)) {
				t.Errorf("state %q, place %v, since %v ago; want %q, %v, %v",
					r.stateText(), e.place(), tNow.Sub(e.since()), tc.state, tc.place, tc.since)
			}
		})
	}
}

// TestTicketGroupReposLine: the second line gives every repo's state in the
// config's order; when it is too long, the sessions that need the developer
// come first and the rest are counted. Repos of one name show their owners.
func TestTicketGroupReposLine(t *testing.T) {
	member := func(repo string, st rules.Status, since time.Duration) sessionData {
		return sessionData{session: store.Session{ID: repo, Repo: repo, GroupID: "g1",
			State: core.StateName(st.State), Reason: core.ReasonName(st.Reason), StateSince: tNow.Add(-since)}}
	}
	row := func(sessions ...sessionData) groupRow {
		var repos []config.Repo
		for _, n := range []string{"api", "web", "docs"} {
			repos = append(repos, config.Repo{GitHub: config.GitHubRepo{Owner: "acme", Name: n}})
		}
		return groupRow{g: *newTicketGroup("g1", sessions, repos), cols: &sessionColumns{}, now: func() time.Time { return tNow }}
	}
	three := row(member("acme/docs", isFailed, 9*time.Minute), member("acme/web", isQuestion, 4*time.Minute), member("acme/api", isReview, time.Minute))
	for _, tc := range []struct {
		width int
		want  string
	}{
		{80, "api Ready for review · web Blocked: question 4m · docs Failed 9m"},
		{50, "docs Failed 9m · web Blocked: question 4m · 1 more"},
		{30, "docs Failed 9m · 2 more"},
		{18, "docs Fai… · 2 more"},
	} {
		if got := ansi.Strip(three.reposLine(tc.width)); got != tc.want {
			t.Errorf("at %d columns: %q, want %q", tc.width, got, tc.want)
		}
	}
	for width := 60; width >= 0; width-- {
		for _, l := range strings.Split(three.Render(width, false), "\n") {
			if ansi.StringWidth(l) > width {
				t.Errorf("at %d columns the row is wider: %q", width, ansi.Strip(l))
			}
		}
	}
	same := row(member("acme/api", isDone, 0), member("other/api", isDone, 0))
	if got := ansi.Strip(same.reposLine(80)); got != "acme/api Done · other/api Done" {
		t.Errorf("two repos called api: %q", got)
	}
}

// groupList is a list with a Blocked group between two plain sessions.
func groupList() []seeded {
	return []seeded{
		{id: "older", ticket: 12, title: "Older question", status: isQuestion, since: time.Hour},
		grouped("web", isReview, 2*time.Minute),
		grouped("api", isQuestion, 4*time.Minute),
		{id: "newer", ticket: 13, title: "Newer question", status: isQuestion, since: time.Minute},
	}
}

// startGroups runs the Project view on api with sessions, and the config
// whose repos are acme/api then acme/web.
func startGroups(t *testing.T, opts ProjectOptions, sessions []seeded, size ...int) (*program, *ProjectView, *store.Store) {
	t.Helper()
	st := newStore(t)
	seedSessions(t, st, sessions...)
	seedBacklog(t, st, tNow.Add(-time.Minute))
	if len(size) == 0 {
		size = []int{160, 40}
	}
	opts.PeekEvery = time.Hour
	p, v := startProject(t, st, opts, size...)
	p.look(func(m *Model) { v.SetConfig(apiConfig(), nil) })
	return p, v, st
}

// wantRows checks the sessions' and groups' rows, by key.
func wantRows(p *program, v *ProjectView, what string, want ...string) {
	p.t.Helper()
	got := slices.DeleteFunc(keysOf(p, v), func(k string) bool { return strings.HasPrefix(k, "ticket:") })
	if !slices.Equal(got, want) {
		p.t.Errorf("%s: rows %v, want %v", what, got, want)
	}
}

// wantSelected waits for the row with key to be selected.
func wantSelected(p *program, v *ProjectView, what, key string) {
	p.t.Helper()
	p.waitFor(5*time.Second, what+": "+key+" to be selected", func(m *Model) bool {
		r, ok := v.shown().Selected()
		return ok && r.Key() == key
	})
}

// setState changes a stored session's state, as a recompute does.
func setState(t *testing.T, st *store.Store, id string, s rules.Status, since time.Duration) {
	t.Helper()
	if _, err := st.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.State, ss.Reason, ss.StateSince = core.StateName(s.State), core.ReasonName(s.Reason), tNow.Add(-since)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// archive archives a stored session.
func archive(t *testing.T, st *store.Store, id string) {
	t.Helper()
	if _, err := st.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.Archived = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

// TestTicketGroupOpenAndClose: a group is one row, counted once by its
// heading; Enter opens it to its sessions in the config's repo order and
// closes it, and h closes it from one of its sessions, selecting the group.
// It stays open across a reload, until the project changes.
func TestTicketGroupOpenAndClose(t *testing.T) {
	p, v, st := startGroups(t, ProjectOptions{}, groupList())
	closed := []string{"session:older", "group:g1", "session:newer"}
	open := []string{"session:older", "group:g1", "session:api", "session:web", "session:newer"}
	wantRows(p, v, "closed", closed...)
	if s := p.screen(); !strings.Contains(s, "Needs you (3)") || !strings.Contains(s, "▸ api Blocked: question 4m · web Ready for review") {
		t.Errorf("the closed group's row:\n%s", s)
	}
	selectRow(p, v, "group:g1")
	if s := p.screen(); !strings.Contains(s, "Enter open group") {
		t.Errorf("the hints don't offer to open the group:\n%s", s)
	}
	p.keys("enter")
	wantRows(p, v, "opened", open...)
	wantSelected(p, v, "opened", "group:g1")
	if s := p.screen(); !strings.Contains(s, "Needs you (3)") || !strings.Contains(s, "Enter close group") {
		t.Errorf("the open group:\n%s", s)
	}

	setState(t, st, "newer", isWorking, 0)
	p.waitFor(5*time.Second, "the reload", func(m *Model) bool { return strings.Contains(stripped(m), "Working (1)") })
	wantRows(p, v, "after a reload", open...)

	p.keys("enter")
	wantRows(p, v, "closed again", closed...)
	p.keys("enter")
	selectRow(p, v, "session:web")
	p.keys("h")
	wantRows(p, v, "closed from a session", closed...)
	wantSelected(p, v, "closed from a session", "group:g1")

	p.keys("enter")
	p.look(func(m *Model) {
		v.ShowProject("web")
		v.ShowProject("api")
		m.read = false // load at the next tick
	})
	p.waitFor(5*time.Second, "the view to load again", func(*Model) bool { return v.loaded })
	wantRows(p, v, "after another project", closed...)
}

// TestTicketGroupMoves: when one session goes from Working to Blocked, the
// whole group moves, and the selection stays on the same session.
func TestTicketGroupMoves(t *testing.T) {
	p, v, st := startGroups(t, ProjectOptions{}, []seeded{
		{id: "review", ticket: 12, title: "Review me", status: isReview, since: time.Minute},
		grouped("api", isWorking, 2*time.Minute), grouped("web", isWorking, 3*time.Minute),
	})
	selectRow(p, v, "group:g1")
	p.keys("enter")
	wantRows(p, v, "before", "session:review", "group:g1", "session:api", "session:web")
	selectRow(p, v, "session:web")
	setState(t, st, "web", isQuestion, 0)
	p.waitFor(5*time.Second, "the group to move", func(*Model) bool { return rowKeys(v)[0] == "group:g1" })
	wantRows(p, v, "after", "group:g1", "session:api", "session:web", "session:review")
	wantSelected(p, v, "after", "session:web")
}

// TestTicketGroupArchived: archiving one of two leaves a plain row, which is
// selected whichever of the group's rows was.
func TestTicketGroupArchived(t *testing.T) {
	for _, tc := range []struct {
		selected string
		open     bool
	}{{"group:g1", false}, {"group:g1", true}, {"session:api", true}, {"session:web", true}} {
		t.Run(fmt.Sprintf("%s open %v", tc.selected, tc.open), func(t *testing.T) {
			p, v, st := startGroups(t, ProjectOptions{}, groupList())
			if tc.open {
				selectRow(p, v, "group:g1")
				p.keys("enter")
			}
			selectRow(p, v, tc.selected)
			archive(t, st, "api")
			p.waitFor(5*time.Second, "the group to go", func(*Model) bool { return !slices.Contains(rowKeys(v), "group:g1") })
			wantRows(p, v, "after", "session:older", "session:newer", "session:web")
			wantSelected(p, v, "after", "session:web")
			p.look(func(*Model) {
				if r, _ := v.selectedSession(); r.member != "" {
					t.Error("the session left is still indented under a group")
				}
			})
		})
	}
}

// TestTicketGroupsOfOneTicket: a ticket dispatched again makes a group of
// its own.
func TestTicketGroupsOfOneTicket(t *testing.T) {
	sessions := groupList()
	for _, repo := range []string{"api", "web"} {
		s := grouped(repo, isWorking, time.Minute)
		s.id, s.group = repo+"-2", "g2"
		sessions = append(sessions, s)
	}
	p, v, _ := startGroups(t, ProjectOptions{}, sessions)
	wantRows(p, v, "two groups", "session:older", "group:g1", "session:newer", "group:g2")
}

// TestTicketGroupJump: b reaches each Blocked session of a closed group,
// opening the group and the panel, and goes on from one to the next
// (SC-003); focus open lands on a session the same way.
func TestTicketGroupJump(t *testing.T) {
	sessions := groupList()
	sessions[1] = grouped("web", isQuestion, 2*time.Minute)
	t.Run("b", func(t *testing.T) {
		p, v, _ := startGroups(t, ProjectOptions{}, sessions)
		selectRow(p, v, "session:older")
		for _, id := range []string{"api", "web", "newer", "older"} {
			p.keys("b")
			wantSelected(p, v, "b", "session:"+id)
			p.look(func(*Model) {
				if !v.PeekOpen() {
					t.Errorf("the panel isn't open on %s", id)
				}
			})
		}
	})
	t.Run("focus open", func(t *testing.T) {
		p, v, st := startGroups(t, ProjectOptions{}, sessions)
		requestOpen(t, st, "web")
		wantSelected(p, v, "focus open", "session:web")
		if s := p.screen(); !strings.Contains(s, "Which limit for web?") {
			t.Errorf("the panel doesn't show the session:\n%s", s)
		}
	})
	t.Run("from another project", func(t *testing.T) {
		st := newStore(t)
		seedSessions(t, st, sessions...)
		p, v := startRouter(t, st)
		requestOpen(t, st, "web")
		waitJump(p, v, "api", "web")
	})
}

// TestTicketGroupEsc: with the panel open, one Esc closes only the panel, on a
// group's row as on a session's. The next goes back, also with a
// filter, which is the Backlog tab's.
func TestTicketGroupEsc(t *testing.T) {
	for _, tc := range []struct {
		name   string
		key    string // pressed on session api, with the panel open
		row    string // selected then
		filter bool
		view   ViewID // shown after a second Esc
	}{
		{"group closed with h", "h", "group:g1", false, Projects},
		{"moved up to the group", "k", "group:g1", false, Projects},
		{"with a filter", "h", "group:g1", true, Projects},
		{"on a session", "", "session:api", false, Projects},
	} {
		t.Run(tc.name, func(t *testing.T) {
			projects := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1)})
			v := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, PeekEvery: time.Hour})
			v.ShowProject("api")
			v.SetConfig(apiConfig(), nil)
			m := newModel(t, Options{Views: Views(projects, v, nil)})
			m.Open(Project)
			data := projectData{project: "api"}
			for _, s := range groupList() {
				data.sessions = append(data.sessions, sessionData{session: store.Session{
					ID: s.id, Project: "api", Repo: s.repo, TicketNumber: s.ticket, GroupID: s.group,
					State: core.StateName(s.status.State), Reason: core.ReasonName(s.status.Reason), StateSince: tNow.Add(-s.since)}})
			}
			v.Show(data)
			v.setGroupOpen("g1", true)
			pick(v, "session:api")
			m.Update(keyMsg("enter"))
			if tc.key != "" {
				m.Update(keyMsg(tc.key))
			}
			if r, ok := v.shown().Selected(); !ok || r.Key() != tc.row || !v.PeekOpen() {
				t.Fatalf("before Esc: rows %v, selected %v, panel open %v; want %s with the panel open",
					rowKeys(v), ok && r.Key() == tc.row, v.PeekOpen(), tc.row)
			}
			if tc.filter {
				v.filter = parseFilter("bug")
				v.setRows()
			}
			m.Update(keyMsg("esc"))
			if r, _ := v.shown().Selected(); v.PeekOpen() || v.filter.empty() == tc.filter || m.Current().ID() != Project || r.Key() != tc.row {
				t.Errorf("after one Esc: panel open %v, filter %q, view %s, on %s; want only the panel closed, on %s",
					v.PeekOpen(), v.filter.text, m.Current().ID(), r.Key(), tc.row)
			}
			m.Update(keyMsg("esc"))
			if v.PeekOpen() || v.filter.empty() == tc.filter || m.Current().ID() != tc.view {
				t.Errorf("after a second Esc: panel open %v, filter %q, view %s; want it closed, the filter left alone, view %s",
					v.PeekOpen(), v.filter.text, m.Current().ID(), tc.view)
			}
		})
	}
}

// TestTicketGroupKeys: on a group's own row, each session key calls nothing
// and says what to do, and the hints leave them out.
func TestTicketGroupKeys(t *testing.T) {
	steer, attach := &fakeSteer{}, &fakeAttach{}
	st := newStore(t)
	seedSessions(t, st, groupList()...)
	pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, Steer: steer, Attach: attach, PeekEvery: time.Hour})
	pv.ShowProject("api")
	p := start(t, Options{Store: st, Views: []View{pv, NewDiffView(DiffOptions{})}}, 200, 30)
	p.waitFor(5*time.Second, "the Project view to load", func(*Model) bool { return pv.loaded })
	for _, state := range []struct {
		open bool
		want string
	}{
		{false, "#7 is a group of 2 sessions: open it with Enter and choose a session"},
		{true, "#7 is a group of 2 sessions: choose one of them below it"},
	} {
		selectRow(p, pv, "group:g1")
		p.look(func(*Model) { pv.setGroupOpen("g1", state.open) })
		for _, key := range []string{"r", "y", "n", "s", "m", "a", "D", "A", "X", "c"} {
			p.look(func(m *Model) { m.msg = message{} })
			p.keys(key)
			waitMessage(p, state.want)
			p.look(func(m *Model) {
				if m.Mode() != Normal || m.Current().ID() != Project {
					t.Errorf("%s left the row: mode %v, view %s", key, m.Mode(), m.Current().ID())
				}
			})
		}
		p.look(func(*Model) {
			for _, h := range []string{"reply", "approve", "deny", "stop", "mark-done", "attach", "diff", "dispatch", "archive", "remove", "clean-up"} {
				if slices.Contains(pv.Hints(), h) {
					t.Errorf("the hints offer %s on a group's row", h)
				}
			}
		})
	}
	if calls := steer.recorded(); len(calls) != 0 {
		t.Errorf("steering calls %v", calls)
	}
	if calls := attach.recorded(); len(calls) != 0 {
		t.Errorf("attach calls %v", calls)
	}
}

// TestTicketGroupSessionKeys: a session's row in an open group works as any
// other, and its messages name its repo.
func TestTicketGroupSessionKeys(t *testing.T) {
	f := &fakeSteer{}
	p, v, _ := startGroups(t, ProjectOptions{Steer: f}, groupList())
	selectRow(p, v, "group:g1")
	p.keys("enter")
	selectRow(p, v, "session:web")
	p.keys("s")
	if s := p.screen(); !strings.Contains(s, "Stop #7 in acme/web?") {
		t.Errorf("the question doesn't name the repo:\n%s", s)
	}
	p.keys("y", "enter")
	waitMessage(p, "Stopped #7 in acme/web; its worktree and branch stay")
	if calls := waitCalls(p, f, 1); calls[0] != (steerCall{"Stop", "web", ""}) {
		t.Errorf("calls %v", calls)
	}
	p.keys("d")
	waitMessage(p, "#7 in acme/web already has a session, which is Ready for review")
}

// TestTicketGroupDispatchAgain: d on a group's row dispatches its ticket
// again once every session is Stopped or Done, and not before.
func TestTicketGroupDispatchAgain(t *testing.T) {
	p, v, f := startDispatch(t, dispatchSetup{status: readyClaude, size: []int{200, 30},
		sessions: []seeded{grouped("api", isDone, time.Minute), grouped("web", isWorking, time.Minute)}})
	selectRow(p, v, "group:g1")
	p.keys("d")
	waitMessage(p, "Dispatch again works once every session of #7 is Stopped or Done: api Done · web Working")
	p.look(func(m *Model) {
		setState(t, m.Store(), "web", isStopped, 0)
	})
	p.waitFor(5*time.Second, "web to stop", func(*Model) bool {
		g, ok := v.selectedGroup()
		return ok && g.g.finished()
	})
	p.look(func(*Model) {
		if !slices.Contains(v.Hints(), "dispatch") {
			t.Error("the hints don't offer to dispatch a finished group's ticket")
		}
	})
	p.keys("d", "y", "enter")
	waitChecked(p, v, "claude")
	p.keys("enter")
	if r := waitRequests(p, f, 1)[0]; r.Ticket.Repo != "acme/api" || r.Ticket.Number != 7 || !r.Again {
		t.Errorf("request %+v, want acme/api#7 again", r)
	}
}

// TestTicketGroupSearch finds a closed group by its sessions' repos and
// branches.
func TestTicketGroupSearch(t *testing.T) {
	sessions := groupList()
	sessions[1].branch = "limits-web"
	p, v, _ := startGroups(t, ProjectOptions{}, sessions)
	for _, query := range []string{"acme/web", "limits-web"} {
		selectRow(p, v, "session:older")
		p.keys("/")
		p.typeText(query)
		p.keys("enter")
		wantSelected(p, v, "searching "+query, "group:g1")
	}
}

// TestTicketGroupCounts: counts stay counts of sessions (FR-015).
func TestTicketGroupCounts(t *testing.T) {
	p, _, _ := startGroups(t, ProjectOptions{}, []seeded{grouped("api", isQuestion, time.Minute), grouped("web", isPerm, time.Minute)})
	if s := p.screen(); !strings.Contains(s, "Needs you (1)") {
		t.Errorf("the heading doesn't count the group once:\n%s", s)
	}
	if line := p.statusLine(); !strings.Contains(line, "Blocked 2") {
		t.Errorf("status line %q, want Blocked 2", line)
	}
}

// TestTicketGroupStillOpen: under a Done group's row, a line says that the
// ticket is still open and that no pull request closes it, with the panel
// closed and the group closed or open. It goes once the ticket is closed, and a
// group that isn't Done, or whose ticket Focus doesn't have, has none.
func TestTicketGroupStillOpen(t *testing.T) {
	const note = "acme/api#7 is still open, and no pull request closes it: close it on GitHub."
	for _, tc := range []struct {
		name   string
		web    rules.Status
		ticket string // its state, empty when Focus doesn't have it
		want   bool
	}{
		{"done, open ticket", isDone, "OPEN", true},
		{"done, closed ticket", isDone, "CLOSED", false},
		{"done, unknown ticket", isDone, "", false},
		{"one stopped", isStopped, "OPEN", false},
		{"one working", isWorking, "OPEN", false},
	} {
		for _, width := range []int{80, 200} {
			t.Run(fmt.Sprint(tc.name, " ", width), func(t *testing.T) {
				st := newStore(t)
				seedSessions(t, st, grouped("api", isDone, time.Minute), grouped("web", tc.web, time.Minute))
				if tc.ticket != "" {
					ticket := store.Ticket{Repo: "acme/api", Number: 7, Title: "Add rate limits", State: tc.ticket, OffList: tc.ticket == "CLOSED"}
					if err := st.ReplaceTickets(ctx, "api", []store.Ticket{ticket}, tNow); err != nil {
						t.Fatal(err)
					}
				}
				p, v := startProject(t, st, ProjectOptions{}, width, 30)
				selectRow(p, v, "group:g1")
				for _, open := range []bool{false, true} {
					// The note may wrap, so the border goes before the lines join.
					text := strings.Join(strings.Fields(strings.ReplaceAll(p.screen(), "│", " ")), " ")
					if got := strings.Contains(text, note); got != tc.want {
						t.Errorf("group open %v: the row says to close the ticket: %v, want %v:\n%s", open, got, tc.want, p.screen())
					}
					p.look(func(*Model) {
						if g, _ := v.selectedGroup(); strings.Contains(g.Text(), note) != tc.want {
							t.Errorf("group open %v: search finds the note: %v, want %v", open, !tc.want, tc.want)
						}
						if v.PeekOpen() {
							t.Error("the panel is open")
						}
					})
					p.keys("enter")
				}
			})
		}
	}
}

// TestTicketGroupStillOpenNotInPanel: with the panel open on a Done group whose
// ticket is still open, only the row says so, not the panel beside it (#225,
// D4).
func TestTicketGroupStillOpenNotInPanel(t *testing.T) {
	st := newStore(t)
	seedSessions(t, st, grouped("api", isDone, time.Minute), grouped("web", isDone, time.Minute))
	if err := st.ReplaceTickets(ctx, "api", []store.Ticket{{Repo: "acme/api", Number: 7, Title: "Add rate limits", State: "OPEN"}}, tNow); err != nil {
		t.Fatal(err)
	}
	p, v := startProject(t, st, ProjectOptions{PeekEvery: time.Hour}, 200, 30)
	// Enter on the group's own row opens the group, so the panel opens on one
	// of its sessions and follows the cursor to the row.
	selectRow(p, v, "group:g1")
	p.keys("enter")
	selectRow(p, v, "session:api")
	p.keys("enter")
	selectRow(p, v, "group:g1")
	screen := p.screen()
	if list := listText(screen); !strings.Contains(list, "acme/api#7 is still open, and no pull request closes it") {
		t.Errorf("the row doesn't say that the ticket is still open:\n%s", screen)
	}
	panel := strings.Join(strings.Fields(peekOf(screen)), " ")
	if !strings.Contains(panel, "Choose a session below the group to work on it.") {
		t.Fatalf("the panel doesn't show the group:\n%s", screen)
	}
	for _, not := range []string{"still open", "no pull request closes", "close it on GitHub"} {
		if strings.Contains(panel, not) {
			t.Errorf("the panel says %q too:\n%s", not, screen)
		}
	}
}

// TestTicketGroupGolden snapshots a closed and an open group, a group with the
// panel open, a session of it with the panel open, and a Done group, whose
// ticket is still open, below the Done line and behind it. Run with -update to rewrite the snapshots.
func TestTicketGroupGolden(t *testing.T) {
	done := []seeded{grouped("api", isDone, time.Hour), grouped("web", isDone, 2*time.Hour)}
	for _, tc := range []struct {
		name     string
		sessions []seeded
		keys     func(p *program, v *ProjectView)
	}{
		{"closed", groupList(), nil},
		{"open", groupList(), func(p *program, v *ProjectView) { p.keys("enter") }},
		{"session", groupList(), func(p *program, v *ProjectView) {
			p.keys("enter")
			selectRow(p, v, "session:api")
			p.keys("enter")
		}},
		{"panel", groupList(), func(p *program, v *ProjectView) {
			selectRow(p, v, "session:older")
			p.keys("enter")
			selectRow(p, v, "group:g1")
		}},
		{"done", done, nil},
		{"done-closed", done, func(p *program, v *ProjectView) { p.keys("h") }},
	} {
		for _, size := range [][2]int{{80, 30}, {200, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				p, v, st := startGroups(t, ProjectOptions{}, tc.sessions, size[0], size[1])
				tickets := append(backlogTickets(), store.Ticket{Repo: "acme/api", Number: 7, Title: "Add rate limits", State: "OPEN"})
				if err := st.ReplaceTickets(ctx, "api", tickets, tNow.Add(-time.Minute)); err != nil {
					t.Fatal(err)
				}
				p.waitFor(5*time.Second, "the group's ticket", func(*Model) bool {
					return slices.ContainsFunc(v.data.sessions, func(sd sessionData) bool { return sd.session.GroupID != "" && sd.ticket != nil })
				})
				selectRow(p, v, "group:g1")
				if tc.keys != nil {
					tc.keys(p, v)
				}
				out := p.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}
