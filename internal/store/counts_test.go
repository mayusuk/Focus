package store

import (
	"errors"
	"fmt"
	"reflect"
	"testing"
	"time"
)

func TestBacklog(t *testing.T) {
	s := newStore(t)
	for _, ss := range []Session{
		{ID: "a", Project: "p", Repo: "mayusuk/focus", TicketNumber: 2},
		{ID: "b", Project: "p", Repo: "mayusuk/focus", TicketNumber: 3, Archived: true},
		// Its ticket left the tracker's list: kept off-list for its row.
		{ID: "c", Project: "p", Repo: "mayusuk/focus", TicketNumber: 9},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	set := tickets(4, 2, 3, 1)
	closed := tickets(9)[0]
	closed.State, closed.OffList = "CLOSED", true
	if err := s.ReplaceTickets(ctx, "p", append(set, closed), t0); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordTicketError(ctx, "p", "gh: HTTP 502", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}

	got, err := s.Backlog(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	// 2 is dispatched; 3's session is archived, so 3 is back; 9 is off-list.
	if want := []int{4, 3, 1}; !reflect.DeepEqual(ticketNumbers(got), want) {
		t.Errorf("Backlog = %v, want %v in board order", ticketNumbers(got), want)
	}
	if got.Error != "gh: HTTP 502" || !got.FetchedAt.Equal(t0) {
		t.Errorf("Backlog freshness: error %q, fetched %v", got.Error, got.FetchedAt)
	}
	all, err := s.Tickets(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if want := []int{4, 2, 3, 1, 9}; !reflect.DeepEqual(ticketNumbers(all), want) {
		t.Errorf("Tickets = %v, want every cached ticket %v", ticketNumbers(all), want)
	}

	// The count is the list's length.
	tallies, err := s.Tallies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tallies) != 1 || tallies[0].Backlog != len(got.Tickets) {
		t.Errorf("Tallies = %+v, want a backlog of %d", tallies, len(got.Tickets))
	}

	// An off-list ticket stays out once its session is archived.
	if _, err := s.UpdateSession(ctx, "c", func(ss *Session) error { ss.Archived = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Backlog(ctx, "p"); !reflect.DeepEqual(ticketNumbers(got), []int{4, 3, 1}) {
		t.Errorf("Backlog after archiving c = %v, want [4 3 1]", ticketNumbers(got))
	}

	if got, err := s.Backlog(ctx, "none"); err != nil || len(got.Tickets) != 0 {
		t.Errorf("Backlog of an unknown project = %+v, %v", got, err)
	}
}

// TestBacklogAcrossRepos: a session whose worktree is in another repo than
// its ticket takes its ticket out of the backlog, not the ticket of that
// number in its own repo (#93 F1, #95 F1).
func TestBacklogAcrossRepos(t *testing.T) {
	s := newStore(t)
	for _, ss := range []Session{
		// acme/web#7, worked on in acme/api.
		{ID: "a", Project: "p", Repo: "acme/api", TicketRepo: "acme/web", TicketNumber: 7},
		// Stored before ticket_repo: its repo is its ticket's.
		{ID: "b", Project: "p", Repo: "acme/web", TicketNumber: 8},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	var set []Ticket
	for _, r := range []string{"acme/web", "acme/api"} {
		for _, n := range []int{7, 8} {
			set = append(set, Ticket{Repo: r, Number: n, State: "OPEN"})
		}
	}
	if err := s.ReplaceTickets(ctx, "p", set, t0); err != nil {
		t.Fatal(err)
	}
	got, err := s.Backlog(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	var keys []string
	for _, tk := range got.Tickets {
		keys = append(keys, fmt.Sprintf("%s#%d", tk.Repo, tk.Number))
	}
	if want := []string{"acme/api#7", "acme/api#8"}; !reflect.DeepEqual(keys, want) {
		t.Errorf("Backlog = %v, want %v", keys, want)
	}
	if n := (Session{Repo: "acme/api"}).TicketRepoName(); n != "acme/api" {
		t.Errorf("TicketRepoName with no ticket repo = %q, want the repo", n)
	}
	if n := (Session{Repo: "acme/api", TicketRepo: "acme/web"}).TicketRepoName(); n != "acme/web" {
		t.Errorf("TicketRepoName = %q, want the ticket repo", n)
	}
}

func TestTicket(t *testing.T) {
	s := newStore(t)
	closed := tickets(9)[0]
	closed.State, closed.OffList = "CLOSED", true
	if err := s.ReplaceTickets(ctx, "p", append(tickets(1), closed), t0); err != nil {
		t.Fatal(err)
	}
	got, err := s.Ticket(ctx, "p", "mayusuk/focus", 9)
	if err != nil {
		t.Fatal(err)
	}
	want := closed
	want.Project, want.Position, want.FetchedAt, want.Assignees = "p", 1, t0, []string{}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Ticket =\n%+v\nwant\n%+v", got, want)
	}
	if _, err := s.Ticket(ctx, "p", "mayusuk/focus", 5); !errors.Is(err, ErrNotFound) {
		t.Errorf("Ticket of an uncached number: err = %v, want ErrNotFound", err)
	}
	if _, err := s.Ticket(ctx, "q", "mayusuk/focus", 1); !errors.Is(err, ErrNotFound) {
		t.Errorf("Ticket of another project: err = %v, want ErrNotFound", err)
	}
}

func TestTallies(t *testing.T) {
	s := newStore(t)
	got, err := s.Tallies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 0 {
		t.Errorf("Tallies of an empty store = %+v, want none", got)
	}

	for _, ss := range []Session{
		{ID: "a", Project: "web", Repo: "acme/web", State: "blocked", TicketNumber: 1},
		{ID: "b", Project: "web", Repo: "acme/web", State: "blocked"},
		{ID: "c", Project: "web", Repo: "acme/web", State: "failed", TicketNumber: 2, Archived: true},
		{ID: "d", Project: "web", Repo: "acme/web"}, // not yet recomputed
		// Same number, other repo: ticket acme/web#3 stays in the backlog.
		{ID: "e", Project: "web", Repo: "acme/api", State: "working", TicketNumber: 3},
		// Same repo and number, other project: no effect on web's backlog.
		{ID: "f", Project: "api", Repo: "acme/web", State: "done", TicketNumber: 4},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	var tickets []Ticket
	for n := 1; n <= 4; n++ {
		tickets = append(tickets, Ticket{Repo: "acme/web", Number: n})
	}
	if err := s.ReplaceTickets(ctx, "web", tickets, t0); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceTickets(ctx, "docs", []Ticket{{Repo: "acme/docs", Number: 1}}, t0); err != nil {
		t.Fatal(err)
	}
	before, err := s.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}

	got, err = s.Tallies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Tally{
		{Project: "api", States: map[string]int{"done": 1}},
		{Project: "docs", States: map[string]int{}, Backlog: 1},
		// Ticket 1 has a session; 2's session is archived, so 2 is back.
		{Project: "web", States: map[string]int{"blocked": 2, "": 1, "working": 1}, Backlog: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Tallies =\n%+v\nwant\n%+v", got, want)
	}
	if after, err := s.Changes(ctx); err != nil || after != before {
		t.Errorf("Tallies moved the change counter from %d to %d (%v)", before, after, err)
	}
}

func TestRefreshes(t *testing.T) {
	s := newStore(t)
	if got, err := s.Refreshes(ctx); err != nil || len(got) != 0 {
		t.Fatalf("Refreshes of a new store = %+v, %v; want none", got, err)
	}
	// web was fetched, then failed; docs was fetched; api failed before any
	// fetch, so it has a failure and no tickets.
	if err := s.ReplaceTickets(ctx, "web", tickets(1, 2), t0); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordTicketError(ctx, "web", "gh: HTTP 502", t0.Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceTickets(ctx, "docs", nil, t0.Add(2*time.Minute)); err != nil {
		t.Fatal(err)
	}
	if err := s.RecordTicketError(ctx, "api", "gh: not logged in", t0.Add(3*time.Minute)); err != nil {
		t.Fatal(err)
	}
	got, err := s.Refreshes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := []Refresh{
		{Project: "api", Error: "gh: not logged in", FailedAt: t0.Add(3 * time.Minute)},
		{Project: "docs", FetchedAt: t0.Add(2 * time.Minute)},
		{Project: "web", FetchedAt: t0, Error: "gh: HTTP 502", FailedAt: t0.Add(time.Minute)},
	}
	if len(got) != len(want) {
		t.Fatalf("Refreshes = %+v, want %+v", got, want)
	}
	for i := range want {
		g, w := got[i], want[i]
		if g.Project != w.Project || g.Error != w.Error || !g.FetchedAt.Equal(w.FetchedAt) || !g.FailedAt.Equal(w.FailedAt) {
			t.Errorf("Refreshes[%d] = %+v, want %+v", i, g, w)
		}
	}

	// A good fetch clears the failure.
	if err := s.ReplaceTickets(ctx, "web", tickets(1), t0.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	got, _ = s.Refreshes(ctx)
	if w := got[2]; w.Error != "" || !w.FailedAt.IsZero() || !w.FetchedAt.Equal(t0.Add(time.Hour)) {
		t.Errorf("web after a good fetch = %+v, want fresh with no error", w)
	}
}
