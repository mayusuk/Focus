package store

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"
)

// payloads are the requests' kinds and payloads, in order.
func payloads(reqs []Request) []string {
	var out []string
	for _, r := range reqs {
		out = append(out, r.Kind+" "+r.Payload)
	}
	return out
}

func requirePayloads(t *testing.T, got []Request, want ...string) {
	t.Helper()
	g := payloads(got)
	if len(g) != len(want) {
		t.Fatalf("requests = %q, want %q", g, want)
	}
	for i := range want {
		if g[i] != want[i] {
			t.Fatalf("requests = %q, want %q", g, want)
		}
	}
}

func take(t *testing.T, s *Store, now time.Time) []Request {
	t.Helper()
	got, err := s.TakeUIRequests(ctx, now, Away{})
	if err != nil {
		t.Fatal(err)
	}
	return got
}

// TestTakeUIRequests: a request is taken once, for a session Focus has or
// not, and the change counter moves so the TUI looks.
func TestTakeUIRequests(t *testing.T) {
	s := newStore(t)
	n := changes(t, s)
	requirePayloads(t, take(t, s, t0))
	if got := changes(t, s); got != n {
		t.Errorf("taking nothing moved the counter from %d to %d", n, got)
	}

	if err := s.RequestOpen(ctx, "gone", t0); err != nil {
		t.Fatal(err)
	}
	if got := changes(t, s); got != n+1 {
		t.Errorf("a request moved the counter from %d to %d, want one more", n, got)
	}
	if err := s.RequestNotice(ctx, "look here", t0); err != nil {
		t.Fatal(err)
	}
	got := take(t, s, t0.Add(time.Second))
	requirePayloads(t, got, "open gone", "notice look here")
	if got[0].Status != RequestDone || got[0].Session != "" {
		t.Errorf("taken request = %+v, want it done, with no session of its own", got[0])
	}
	if r, err := s.GetRequest(ctx, got[0].ID); err != nil || r.Status != RequestDone {
		t.Errorf("stored request = %+v, %v; want it done", r, err)
	}
	requirePayloads(t, take(t, s, t0.Add(time.Second)))
}

// TestTakeUIRequestsIgnoresOldOnes: a request older than a minute is
// settled and left out; one exactly a minute old still counts.
func TestTakeUIRequestsIgnoresOldOnes(t *testing.T) {
	s := newStore(t)
	if err := s.RequestOpen(ctx, "old", t0.Add(-time.Nanosecond)); err != nil {
		t.Fatal(err)
	}
	requirePayloads(t, take(t, s, t0.Add(UIRequestTTL)))
	if err := s.RequestOpen(ctx, "fresh", t0); err != nil {
		t.Fatal(err)
	}
	requirePayloads(t, take(t, s, t0.Add(UIRequestTTL)), "open fresh")
}

// TestTakeUIRequestsAfterAway: the time the TUI couldn't take requests
// doesn't age them; the rest of their wait does.
func TestTakeUIRequestsAfterAway(t *testing.T) {
	away := Away{From: t0, Until: t0.Add(time.Hour)}
	for name, c := range map[string]struct {
		held, now time.Duration // from t0
		want      bool
	}{
		"clicked while away":              {time.Minute, time.Hour + time.Second, true},
		"clicked just before":             {-time.Second, time.Hour + time.Second, true},
		"a minute's wait after":           {time.Minute, time.Hour + UIRequestTTL, true},
		"too long a wait after":           {time.Minute, time.Hour + UIRequestTTL + 1, false},
		"too long a wait before":          {-UIRequestTTL - 1, time.Hour, false},
		"too long before and after":       {-UIRequestTTL / 2, time.Hour + UIRequestTTL/2 + 1, false},
		"clicked after, and fresh":        {2 * time.Hour, 2*time.Hour + UIRequestTTL, true},
		"clicked after, and too old":      {2 * time.Hour, 2*time.Hour + UIRequestTTL + 1, false},
		"too old before the TUI was away": {-2 * time.Hour, -time.Hour, false},
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			if err := s.RequestOpen(ctx, "s", t0.Add(c.held)); err != nil {
				t.Fatal(err)
			}
			got, err := s.TakeUIRequests(ctx, t0.Add(c.now), away)
			if err != nil || (len(got) == 1) != c.want {
				t.Errorf("took %q, %v; want it taken: %v", payloads(got), err, c.want)
			}
		})
	}
}

// TestTakeUIRequestsOpensTheLastClick: of several clicks, only the last
// opens its session.
func TestTakeUIRequestsOpensTheLastClick(t *testing.T) {
	s := newStore(t)
	for i, id := range []string{"a", "b", "c"} {
		if err := s.RequestOpen(ctx, id, t0.Add(time.Duration(i)*time.Second)); err != nil {
			t.Fatal(err)
		}
	}
	requirePayloads(t, take(t, s, t0.Add(3*time.Second)), "open c")
	requirePayloads(t, take(t, s, t0.Add(3*time.Second)))
}

// TestTakeUIRequestsOnce: of several TUIs taking at once, one gets it.
func TestTakeUIRequestsOnce(t *testing.T) {
	s := newStore(t)
	if err := s.RequestOpen(ctx, "a", t0); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	var mu sync.Mutex
	total := 0
	for i := 0; i < 8; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := s.TakeUIRequests(ctx, t0, Away{})
			if err != nil {
				t.Error(err)
			}
			mu.Lock()
			defer mu.Unlock()
			total += len(got)
		}()
	}
	wg.Wait()
	if total != 1 {
		t.Errorf("the request was taken %d times, want once", total)
	}
}

func TestUIRequestsRefuseEmpty(t *testing.T) {
	s := newStore(t)
	if s.RequestOpen(ctx, "", t0) == nil {
		t.Error("an open request with no session: no error")
	}
	if s.RequestNotice(ctx, "", t0) == nil {
		t.Error("a notice with no text: no error")
	}
}

// TestUIRequestsStayOutOfHeldRequests: an open request for a session never
// counts among the permission requests it holds, nor the other way round.
func TestUIRequestsStayOutOfHeldRequests(t *testing.T) {
	s := newStore(t)
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertRequest(ctx, Request{ID: "toolu", Session: "s", HeldAt: t0}); err != nil {
		t.Fatal(err)
	}
	if err := s.RequestOpen(ctx, "s", t0); err != nil {
		t.Fatal(err)
	}
	held, err := s.HeldRequests(ctx, "s")
	if err != nil || len(held) != 1 || held[0].ID != "toolu" {
		t.Errorf("HeldRequests = %+v, %v; want only toolu", held, err)
	}
	requirePayloads(t, take(t, s, t0), "open s")
	if r, err := s.GetRequest(ctx, "toolu"); err != nil || r.Status != RequestHeld {
		t.Errorf("the permission request = %+v, %v; want it still held", r, err)
	}
}

// TestMigrationKeepsHeldRequests: a version 6 database keeps its requests,
// which still go when their session does.
func TestMigrationKeepsHeldRequests(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	at := strconv.FormatInt(t0.UnixNano(), 10)
	queries := append([]string(nil), migrations[:6]...)
	queries = append(queries,
		`PRAGMA user_version = 6`,
		`INSERT INTO sessions (id, project, created, updated) VALUES ('s', 'p', `+at+`, `+at+`)`,
		`INSERT INTO requests (id, session, kind, payload, status, note, held_at)
			VALUES ('toolu', 's', 'permission', '{"tool":"Bash"}', 'held', 'n', `+at+`)`,
	)
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	s := open(t, path)
	want := Request{ID: "toolu", Session: "s", Kind: RequestKindPermission, Payload: `{"tool":"Bash"}`,
		Status: RequestHeld, Note: "n", HeldAt: t0}
	if got, err := s.GetRequest(ctx, "toolu"); err != nil || got != want {
		t.Errorf("migrated request = %+v, %v\nwant %+v", got, err, want)
	}
	if _, err := s.db.Exec(`DELETE FROM sessions WHERE id = 's'`); err != nil {
		t.Fatal(err)
	}
	if held, err := s.HeldRequests(ctx, "s"); err != nil || len(held) != 0 {
		t.Errorf("after its session went, HeldRequests = %+v, %v; want none", held, err)
	}
}
