package store

import (
	"context"
	"database/sql"
	"errors"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// t0 is a fixed time for tests, with nanoseconds, so a round trip that lost
// precision would show.
var t0 = time.Date(2026, 12, 1, 9, 30, 0, 123456789, time.UTC)

// open opens a store at path, failing the test on error, and closes it when
// the test ends.
func open(t *testing.T, path string) *Store {
	t.Helper()
	s, err := Open(context.Background(), path)
	if err != nil {
		t.Fatalf("Open(%s): %v", path, err)
	}
	t.Cleanup(func() { s.Close() })
	return s
}

// newStore opens a fresh store in a temporary directory, with its clock fixed
// at t0.
func newStore(t *testing.T) *Store {
	t.Helper()
	s := open(t, filepath.Join(t.TempDir(), "focus.db"))
	s.now = func() time.Time { return t0 }
	return s
}

func changes(t *testing.T, s *Store) int64 {
	t.Helper()
	n, err := s.Changes(context.Background())
	if err != nil {
		t.Fatalf("Changes: %v", err)
	}
	return n
}

// pragma reads one PRAGMA's value on a connection of s's pool.
func pragma[T any](t *testing.T, s *Store, name string) T {
	t.Helper()
	var v T
	if err := s.db.QueryRow(`PRAGMA ` + name).Scan(&v); err != nil {
		t.Fatalf("PRAGMA %s: %v", name, err)
	}
	return v
}

func TestOpenAppliesMigrations(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "dir", "focus.db")
	s := open(t, path)

	if got := pragma[int](t, s, "user_version"); got != SchemaVersion() || got < 1 {
		t.Errorf("user_version = %d, want %d", got, SchemaVersion())
	}
	if got := pragma[string](t, s, "journal_mode"); got != "wal" {
		t.Errorf("journal_mode = %q, want wal", got)
	}
	if got := pragma[int](t, s, "foreign_keys"); got != 1 {
		t.Errorf("foreign_keys = %d, want 1", got)
	}
	if got := pragma[int](t, s, "busy_timeout"); got < 5000 {
		t.Errorf("busy_timeout = %d ms, want at least 5000", got)
	}
	for _, table := range []string{
		"changes", "sessions", "events", "tickets", "ticket_refreshes", "pull_requests",
		"requests", "ui", "outside_sessions", "taken_tickets",
	} {
		var n int
		if err := s.db.QueryRow(`SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = ?`, table).Scan(&n); err != nil || n != 1 {
			t.Errorf("table %s: count %d, err %v; want it to exist", table, n, err)
		}
	}
	if got := changes(t, s); got != 0 {
		t.Errorf("Changes on a new database = %d, want 0", got)
	}

	// Reopening keeps the data and applies nothing again.
	if _, err := s.InsertSession(context.Background(), Session{ID: "s1", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s2 := open(t, path)
	if got := pragma[int](t, s2, "user_version"); got != SchemaVersion() {
		t.Errorf("user_version after reopening = %d, want %d", got, SchemaVersion())
	}
	if got := changes(t, s2); got != 1 {
		t.Errorf("Changes after reopening = %d, want 1", got)
	}
	if _, err := s2.GetSession(context.Background(), "s1"); err != nil {
		t.Errorf("GetSession after reopening: %v", err)
	}
}

func TestOpenRefusesNewerDatabase(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	s := open(t, path)
	newer := SchemaVersion() + 1
	if _, err := s.db.Exec(`PRAGMA user_version = ` + strconv.Itoa(newer)); err != nil {
		t.Fatal(err)
	}
	s.Close()

	_, err := Open(context.Background(), path)
	if !errors.Is(err, ErrTooNew) {
		t.Fatalf("Open of a newer database: err = %v, want ErrTooNew", err)
	}
	if !strings.Contains(err.Error(), "version "+strconv.Itoa(newer)) || !strings.Contains(err.Error(), "update focus") {
		t.Errorf("error %q should name the version and say to update focus", err)
	}

	// The refused database is left as it was.
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var v int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&v); err != nil {
		t.Fatal(err)
	}
	if v != newer {
		t.Errorf("user_version after the refusal = %d, want %d", v, newer)
	}
}

func TestOpenRejectsQuestionMarkInPath(t *testing.T) {
	_, err := Open(context.Background(), filepath.Join(t.TempDir(), "what?.db"))
	if err == nil {
		t.Fatal("Open of a path with '?' succeeded, want an error")
	}
}

func TestOpenConcurrentlyOnANewFile(t *testing.T) {
	// Several hook processes may be the first to open focus.db at once.
	path := filepath.Join(t.TempDir(), "focus.db")
	const n = 6
	errs := make(chan error, n)
	start := make(chan struct{})
	for i := 0; i < n; i++ {
		go func() {
			<-start
			s, err := Open(context.Background(), path)
			if err == nil {
				err = s.Close()
			}
			errs <- err
		}()
	}
	close(start)
	for i := 0; i < n; i++ {
		if err := <-errs; err != nil {
			t.Errorf("Open: %v", err)
		}
	}
	s := open(t, path)
	if got := pragma[int](t, s, "user_version"); got != SchemaVersion() {
		t.Errorf("user_version = %d, want %d", got, SchemaVersion())
	}
	if got := changes(t, s); got != 0 {
		t.Errorf("Changes = %d, want 0 (the counter row is inserted once)", got)
	}
}
