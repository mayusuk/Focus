package store

import (
	"database/sql"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTakeTicket(t *testing.T) {
	s := newStore(t)
	for _, c := range []struct {
		name  string
		take  TakenTicket
		first bool
		bumps int64
	}{
		{"new", TakenTicket{"p", "acme/web", 7}, true, 1},
		{"again", TakenTicket{"p", "acme/web", 7}, false, 0},
		{"again in another case", TakenTicket{"p", "Acme/Web", 7}, false, 0},
		{"in another project", TakenTicket{"q", "ACME/web", 7}, false, 1},
		{"the same number in another repo", TakenTicket{"p", "acme/api", 7}, true, 1},
		{"another number", TakenTicket{"p", "acme/web", 8}, true, 1},
	} {
		before := changes(t, s)
		first, err := s.TakeTicket(ctx, c.take)
		if err != nil || first != c.first {
			t.Errorf("%s: first = %v, %v; want %v", c.name, first, err, c.first)
		}
		if n := changes(t, s) - before; n != c.bumps {
			t.Errorf("%s bumped the counter by %d, want %d", c.name, n, c.bumps)
		}
	}
	for _, bad := range []TakenTicket{{"", "acme/web", 7}, {"p", "", 7}, {"p", "acme/web", 0}} {
		if _, err := s.TakeTicket(ctx, bad); err == nil {
			t.Errorf("TakeTicket(%+v) succeeded", bad)
		}
	}
	got, err := s.TakenTickets(ctx)
	want := []TakenTicket{{"p", "acme/api", 7}, {"p", "acme/web", 7}, {"p", "acme/web", 8}, {"q", "ACME/web", 7}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("TakenTickets = %v, %v; want %v", got, err, want)
	}
}

// TestMigrationTakesTheTicketsOfSessions: a database from before workflow
// starts keeps every session, with origin focus and no workflow, and has the
// tickets of all of them, archived ones included, as taken.
func TestMigrationTakesTheTicketsOfSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	queries := append([]string(nil), migrations[:9]...)
	queries = append(queries, `PRAGMA user_version = 9`,
		`INSERT INTO sessions (id, project, repo, ticket_repo, ticket_number, archived, created, updated) VALUES
			('own', 'p', 'acme/web', '', 7, 0, 1, 1),
			('again', 'p', 'Acme/Web', '', 7, 0, 2, 2),
			('elsewhere', 'p', 'acme/api', 'acme/web', 8, 0, 3, 3),
			('archived', 'q', 'acme/web', 'acme/web', 7, 1, 4, 4),
			('no-ticket', 'q', 'acme/web', '', 0, 0, 5, 5)`)
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	s := open(t, path)
	for _, id := range []string{"own", "again", "elsewhere", "archived", "no-ticket"} {
		if got, err := s.GetSession(ctx, id); err != nil || got.Origin != OriginFocus || got.Workflow != "" {
			t.Errorf("%s: origin %q, workflow %q, %v; want focus and none", id, got.Origin, got.Workflow, err)
		}
	}
	got, err := s.TakenTickets(ctx)
	want := []TakenTicket{{"p", "acme/web", 7}, {"p", "acme/web", 8}, {"q", "acme/web", 7}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("TakenTickets = %v, %v; want %v", got, err, want)
	}
}

func TestOurs(t *testing.T) {
	for origin, want := range map[string]bool{OriginFocus: true, OriginWorkflow: true, "outside": false, "": false} {
		if got := (Session{Origin: origin}).Ours(); got != want {
			t.Errorf("origin %q: Ours = %v, want %v", origin, got, want)
		}
	}
}
