package store

import (
	"database/sql"
	"path/filepath"
	"testing"
	"time"
)

// waiting inserts a session in the wait key names.
func waiting(t *testing.T, s *Store, id, key string) {
	t.Helper()
	if _, err := s.InsertSession(ctx, Session{ID: id, Project: "p", State: "blocked", WaitKey: key}); err != nil {
		t.Fatal(err)
	}
}

func members(g NotifyGroup) []string {
	var ids []string
	for _, m := range g.Members {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestStartNotification(t *testing.T) {
	s := newStore(t)
	if g, err := s.GetNotifyGroup(ctx); err != nil || g.Seq != 0 || g.Members != nil {
		t.Fatalf("with nothing notified: %+v, %v", g, err)
	}
	waiting(t, s, "b", "w1")
	waiting(t, s, "a", "w1")
	waiting(t, s, "c", "w1")
	waiting(t, s, "idle", "")

	const within = 10 * time.Second
	start := func(id string, after time.Duration, want bool) {
		t.Helper()
		before, _ := s.Changes(ctx)
		got, err := s.StartNotification(ctx, id, t0.Add(after), within)
		if err != nil || got != want {
			t.Fatalf("StartNotification(%s, +%v) = %v, %v; want %v", id, after, got, err, want)
		}
		if after, _ := s.Changes(ctx); (after != before) != want {
			t.Errorf("StartNotification(%s): the change counter went from %d to %d", id, before, after)
		}
	}
	group := func(seq int64, started, posted time.Duration, ids ...string) {
		t.Helper()
		g, err := s.GetNotifyGroup(ctx)
		if err != nil {
			t.Fatal(err)
		}
		got := members(g)
		same := len(got) == len(ids)
		for i := range min(len(got), len(ids)) {
			same = same && got[i] == ids[i]
		}
		if g.Seq != seq || !g.Started.Equal(t0.Add(started)) || !g.Posted.Equal(t0.Add(posted)) || !same {
			t.Errorf("group %d from %v to %v with %v; want %d, +%v, +%v, %v", g.Seq, g.Started, g.Posted, got, seq, started, posted, ids)
		}
	}

	start("idle", 0, false) // doesn't wait
	start("gone", 0, false) // doesn't exist
	start("b", 0, true)
	start("b", time.Second, false) // the same wait again
	group(1, 0, 0, "b")
	start("a", within, true) // just in time
	group(2, 0, within, "b", "a")

	// A second wait of a member joins without listing it twice.
	if _, err := s.UpdateSession(ctx, "b", func(ss *Session) error { ss.WaitKey = "w2"; return nil }); err != nil {
		t.Fatal(err)
	}
	start("b", within-time.Second, true) // stamped before the last
	group(3, 0, within-time.Second, "b", "a")

	start("c", 3*within, true)
	group(4, 3*within, 3*within, "c")

	got, err := s.GetSession(ctx, "c")
	if err != nil || got.NotifiedKey != "w1" || !got.NotifiedAt.Equal(t0.Add(3*within)) {
		t.Errorf("c is notified %q at %v, %v", got.NotifiedKey, got.NotifiedAt, err)
	}

	// A session removed since is left out.
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE id = 'c'`); err != nil {
		t.Fatal(err)
	}
	group(4, 3*within, 3*within)
}

func TestSeeWait(t *testing.T) {
	s := newStore(t)
	waiting(t, s, "a", "w1")
	if ok, err := s.SeeWait(ctx, "a", t0); err != nil || !ok {
		t.Fatalf("SeeWait = %v, %v", ok, err)
	}
	if ok, err := s.SeeWait(ctx, "a", t0); err != nil || ok {
		t.Errorf("SeeWait again = %v, %v; want false", ok, err)
	}
	if ok, err := s.StartNotification(ctx, "a", t0, time.Second); err != nil || ok {
		t.Errorf("StartNotification for a wait seen = %v, %v; want false", ok, err)
	}
	if g, err := s.GetNotifyGroup(ctx); err != nil || g.Seq != 0 {
		t.Errorf("a wait seen started a group: %+v, %v", g, err)
	}
}

// TestMigrationKeepsWaitsQuiet: a version 8 database's Blocked and Failed
// sessions get a wait key that counts as dealt with and names the permission
// requests they hold, so nothing notifies about a wait from before the update.
// internal/core reads the key (TestWaitsFromBeforeTheUpdateStayQuiet).
func TestMigrationKeepsWaitsQuiet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(append([]string(nil), migrations[:8]...),
		`PRAGMA user_version = 8`,
		`INSERT INTO sessions (id, project, state, reason, created, updated) VALUES
			('asks', 'p', 'blocked', 'question', 1, 1), ('holds', 'p', 'blocked', 'permission', 1, 1),
			('failed', 'p', 'failed', '', 1, 1), ('works', 'p', 'working', '', 1, 1)`,
		`INSERT INTO requests (id, session, kind, status, held_at) VALUES ('r1', 'holds', 'permission', 'held', 1),
			('r2', 'holds', 'permission', 'held', 2), ('r0', 'holds', 'permission', 'allowed', 1)`) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()
	s := open(t, path)
	for id, want := range map[string]string{
		"asks":   `{"state":"blocked","reason":"question","at":0,"requests":[]}`,
		"holds":  `{"state":"blocked","reason":"permission","at":0,"requests":["r1","r2"]}`,
		"failed": `{"state":"failed","reason":"","at":0,"requests":[]}`,
		"works":  "",
	} {
		got, err := s.GetSession(ctx, id)
		if err != nil || got.WaitKey != want || got.NotifiedKey != want || !got.NotifiedAt.IsZero() {
			t.Errorf("migrated %s: wait %q, notified %q at %v, %v; want %q for both", id, got.WaitKey, got.NotifiedKey, got.NotifiedAt, err, want)
		}
		if ok, err := s.StartNotification(ctx, id, t0, time.Second); err != nil || ok {
			t.Errorf("StartNotification(%s) = %v, %v; want false", id, ok, err)
		}
	}
}
