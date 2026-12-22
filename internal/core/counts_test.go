package core

import (
	"flag"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// stateRow is a session of project in state, linked to ticket n of
// acme/<project> when n > 0.
type stateRow struct {
	project  string
	state    rules.State
	reason   rules.Reason
	ticket   int
	archived bool
	// fresh leaves the state empty, as before the first recompute.
	fresh bool
}

func TestCounts(t *testing.T) {
	blocked := func(p string) stateRow { return stateRow{project: p, state: rules.Blocked, reason: rules.Question} }
	failed := func(p string) stateRow { return stateRow{project: p, state: rules.Failed} }
	review := func(p string) stateRow { return stateRow{project: p, state: rules.ReadyForReview} }
	working := func(p string) stateRow { return stateRow{project: p, state: rules.Working} }

	for _, tc := range []struct {
		name     string
		sessions []stateRow
		// tickets are each project's cached ticket numbers, in acme/<project>.
		tickets map[string][]int
		want    Totals
	}{
		{name: "no-sessions", want: Totals{}},
		{
			name:     "blocked-only",
			sessions: []stateRow{blocked("demo"), blocked("demo"), {project: "demo", state: rules.Blocked, reason: rules.Permission}},
			want: Totals{Count: Count{Blocked: 3},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Blocked: 3}, Sessions: 3}}},
		},
		{
			name:     "failed-only",
			sessions: []stateRow{failed("demo")},
			want: Totals{Count: Count{Blocked: 1, Failed: 1},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Blocked: 1, Failed: 1}, Sessions: 1}}},
		},
		{
			name:     "blocked-and-failed",
			sessions: []stateRow{blocked("demo"), {project: "demo", state: rules.Blocked, reason: rules.LimitOrLogin}, failed("demo")},
			want: Totals{Count: Count{Blocked: 3, Failed: 1},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Blocked: 3, Failed: 1}, Sessions: 3}}},
		},
		{
			name:     "ready-for-review",
			sessions: []stateRow{review("demo"), review("demo")},
			want: Totals{Count: Count{Review: 2},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Review: 2}, Sessions: 2}}},
		},
		{
			name: "several-projects",
			sessions: []stateRow{
				blocked("api"), failed("api"), working("api"), review("api"),
				failed("web"), failed("web"), working("web"), working("web"),
				review("docs"),
			},
			want: Totals{Count: Count{Working: 3, Blocked: 4, Failed: 3, Review: 2},
				Projects: []ProjectCount{
					{Project: "api", Count: Count{Working: 1, Blocked: 2, Failed: 1, Review: 1}, Sessions: 4},
					{Project: "docs", Count: Count{Review: 1}, Sessions: 1},
					{Project: "web", Count: Count{Working: 2, Blocked: 2, Failed: 2}, Sessions: 4},
				}},
		},
		{
			name: "archived-ignored",
			sessions: []stateRow{
				blocked("demo"),
				{project: "demo", state: rules.Blocked, reason: rules.Question, archived: true},
				{project: "demo", state: rules.Failed, archived: true},
				{project: "demo", state: rules.ReadyForReview, archived: true},
				{project: "demo", state: rules.Working, archived: true},
				{project: "gone", state: rules.Failed, archived: true},
			},
			want: Totals{Count: Count{Blocked: 1},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Blocked: 1}, Sessions: 1}}},
		},
		{
			name: "stopped-done-and-fresh-not-counted",
			sessions: []stateRow{
				working("demo"),
				{project: "demo", state: rules.Stopped},
				{project: "demo", state: rules.Done},
				{project: "demo", fresh: true},
			},
			want: Totals{Count: Count{Working: 1},
				Projects: []ProjectCount{{Project: "demo", Count: Count{Working: 1}, Sessions: 4}}},
		},
		{
			name: "backlog",
			sessions: []stateRow{
				// Ticket 1 shows under its session, ticket 2 under a Done
				// one; ticket 3's session is archived, so 3 is back in the
				// backlog. Ticket 9 is not cached.
				{project: "api", state: rules.Working, ticket: 1},
				{project: "api", state: rules.Done, ticket: 2},
				{project: "api", state: rules.ReadyForReview, ticket: 3, archived: true},
				{project: "api", state: rules.Blocked, reason: rules.Question, ticket: 9},
			},
			tickets: map[string][]int{"api": {1, 2, 3, 4, 5}, "web": {1, 2}, "empty": {}},
			want: Totals{Count: Count{Working: 1, Blocked: 1},
				Projects: []ProjectCount{
					{Project: "api", Count: Count{Working: 1, Blocked: 1}, Sessions: 3, Backlog: 3},
					{Project: "web", Backlog: 2},
				}},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := newStore(t)
			for i, r := range tc.sessions {
				s := store.Session{ID: tc.name + "-" + string(rune('a'+i)), Project: r.project, Repo: "acme/" + r.project,
					TicketNumber: r.ticket, Archived: r.archived}
				if !r.fresh {
					s.State, s.Reason = StateName(r.state), ReasonName(r.reason)
				}
				insert(t, st, s)
			}
			for project, numbers := range tc.tickets {
				var tickets []store.Ticket
				for _, n := range numbers {
					tickets = append(tickets, store.Ticket{Repo: "acme/" + project, Number: n, Title: "t"})
				}
				if err := st.ReplaceTickets(ctx, project, tickets, t0); err != nil {
					t.Fatal(err)
				}
			}
			got, err := Counts(ctx, st)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Counts =\n%+v\nwant\n%+v", got, tc.want)
			}
			golden(t, filepath.Join("status", tc.name+".golden"), []byte(got.StatusLine()+"\n"))
		})
	}
}

func TestTotalsProject(t *testing.T) {
	tot := Totals{Projects: []ProjectCount{{Project: "api", Count: Count{Review: 2}, Backlog: 4}}}
	if got := tot.Project("api"); got.Review != 2 || got.Backlog != 4 {
		t.Errorf("Project(api) = %+v", got)
	}
	if got, want := tot.Project("web"), (ProjectCount{Project: "web"}); got != want {
		t.Errorf("Project(web) = %+v, want %+v", got, want)
	}
}

func TestBlockedText(t *testing.T) {
	for _, tc := range []struct {
		c    Count
		want string
	}{
		{Count{}, "Blocked 0"},
		{Count{Blocked: 2}, "Blocked 2"},
		{Count{Blocked: 3, Failed: 1}, "Blocked 3 (1 failed)"},
		{Count{Blocked: 12, Failed: 12, Working: 4, Review: 1}, "Blocked 12 (12 failed)"},
	} {
		if got := tc.c.BlockedText(); got != tc.want {
			t.Errorf("%+v: BlockedText() = %q, want %q", tc.c, got, tc.want)
		}
	}
}

func TestCountsStoreClosed(t *testing.T) {
	st := newStore(t)
	st.Close()
	if _, err := Counts(ctx, st); err == nil {
		t.Error("Counts on a closed store succeeded, want an error")
	}
}

// golden compares got with testdata/<name>, or rewrites it with -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test with -update to write it)", err)
	}
	if string(got) != string(want) {
		t.Errorf("%s differs:\ngot:  %q\nwant: %q", name, got, want)
	}
}
