package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

func insertAll(t *testing.T, s *Store, sessions ...Session) {
	t.Helper()
	for _, ss := range sessions {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
}

func TestArchivedSessions(t *testing.T) {
	s := newStore(t)
	insertAll(t, s,
		Session{ID: "old", Project: "p", Archived: true, Created: t0, Updated: t0.Add(time.Second)},
		Session{ID: "new", Project: "p", Archived: true, Created: t0, Updated: t0.Add(2 * time.Second)},
		Session{ID: "listed", Project: "p", Created: t0},
		Session{ID: "other", Project: "q", Archived: true, Created: t0})
	got, err := s.ArchivedSessions(ctx, "p")
	if err != nil || len(got) != 2 || got[0].ID != "new" || got[1].ID != "old" {
		t.Errorf("ArchivedSessions(p) = %v, %v; want new, then old", got, err)
	}
}

func TestDeleteSession(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"gone", "stays"} {
		insertAll(t, s, Session{ID: id, Project: "p"})
		if _, err := s.AppendEvent(ctx, Event{Session: id, Source: SourceFocus, Kind: "stop"}); err != nil {
			t.Fatal(err)
		}
		if _, err := s.InsertRequest(ctx, Request{ID: "r-" + id, Session: id}); err != nil {
			t.Fatal(err)
		}
	}
	before := changes(t, s)
	if err := s.DeleteSession(ctx, "gone"); err != nil {
		t.Fatal(err)
	}
	if n := changes(t, s); n != before+1 {
		t.Errorf("the change counter went from %d to %d", before, n)
	}
	for id, want := range map[string]int{"gone": 0, "stays": 1} {
		evs, err := s.EventsSince(ctx, id, time.Time{})
		if err != nil || len(evs) != want {
			t.Errorf("%s has %d events, %v; want %d", id, len(evs), err, want)
		}
		held, err := s.HeldRequests(ctx, id)
		if err != nil || len(held) != want {
			t.Errorf("%s holds %d requests, %v; want %d", id, len(held), err, want)
		}
	}

	// Nothing more is recorded for it, and the caller learns why.
	_, event := s.AppendEvent(ctx, Event{Session: "gone", Source: SourceAgent, Kind: "exit"})
	_, request := s.InsertRequest(ctx, Request{ID: "late", Session: "gone"})
	again := s.DeleteSession(ctx, "gone")
	for name, err := range map[string]error{"DeleteSession": again, "AppendEvent": event, "InsertRequest": request} {
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("%s for a deleted session: %v, want ErrNotFound", name, err)
		}
	}
	if n := changes(t, s); n != before+1 {
		t.Errorf("the refusals moved the change counter to %d", n)
	}
}

func TestUsedBranches(t *testing.T) {
	s := newStore(t)
	insertAll(t, s,
		Session{ID: "a", Project: "p", Repo: "Acme/Web", Branch: "pr-#1", Archived: true},
		Session{ID: "b", Project: "p", Repo: "acme/api", Branch: "pr-#2"},
		Session{ID: "c", Project: "p", Repo: "acme/web"})
	for _, pr := range []PullRequest{
		{Repo: "acme/web", Branch: "pr-#1", Number: 5},
		{Repo: "acme/web", Branch: "pr-#3", Number: 6},
		{Repo: "acme/web", Branch: "pr-#4"}, // read, and it has none
	} {
		if err := s.UpsertPR(ctx, pr); err != nil {
			t.Fatal(err)
		}
	}
	got, err := s.UsedBranches(ctx, "acme/web")
	if want := []string{"pr-#1", "pr-#3"}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("UsedBranches = %v, %v; want %v", got, err, want)
	}
}
