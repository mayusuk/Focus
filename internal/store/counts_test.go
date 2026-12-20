package store

import (
	"reflect"
	"testing"
)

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
