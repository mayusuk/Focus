package store

import (
	"database/sql"
	"path/filepath"
	"regexp"
	"testing"
	"time"
)

func TestOutsideID(t *testing.T) {
	plain := regexp.MustCompile(`^outside:[A-Za-z0-9_.~%+-]+:[A-Za-z0-9_.~%+-]+$`)
	seen := map[string]bool{}
	for _, id := range []string{"8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d11", "--open", "a:b", "a b", "a+b", "a%20b", "outside:claude:x",
		`x'; touch /tmp/x; echo "$(id)" & #`, "line\nbreak", "nul\x00", "é\xff"} {
		got := OutsideSession{Agent: "claude", AgentSessionID: id}.ID()
		if !plain.MatchString(got) || seen[got] {
			t.Errorf("%q gives %q, want a plain word of its own", id, got)
		}
		seen[got] = true
		if agent, back, ok := ParseOutsideID(got); !ok || agent != "claude" || back != id {
			t.Errorf("%q reads back as %q, %q, %v", got, agent, back, ok)
		}
	}
	for _, id := range []string{"", "fs-0123456789ab", "claude:x", "outside:", "outside:claude", "outside:claude:", "outside::x", "outside:claude:%zz", "--outside:claude:x"} {
		if agent, back, ok := ParseOutsideID(id); ok {
			t.Errorf("%q reads as %q, %q; want no outside session", id, agent, back)
		}
	}
}

func TestStartNotificationOutside(t *testing.T) {
	s := newStore(t)
	wait := func(id, key string) string {
		t.Helper()
		o, _ := upsert(t, s, id, OutsideProcess{}, func(o *OutsideSession) { o.State, o.WaitKey = "blocked", key })
		return o.ID()
	}
	a, b, seen := wait("a", "w1"), wait("b", "w1"), wait("seen", "w1")
	waiting(t, s, "fs-1", "w1")
	before := changes(t, s)
	take := func(id string, want bool) {
		t.Helper()
		if got, err := s.StartNotification(ctx, id, t0, time.Second); err != nil || got != want {
			t.Errorf("StartNotification(%s) = %v, %v; want %v", id, got, err, want)
		}
	}
	take(a, true)
	take(a, false)
	take(b, true)
	take("outside:claude:gone", false)
	take("outside:codex:a", false)
	if ok, err := s.SeeWait(ctx, seen, t0); err != nil || !ok {
		t.Errorf("SeeWait = %v, %v", ok, err)
	}
	take(seen, false)
	if now := changes(t, s); now != before {
		t.Errorf("the change counter went from %d to %d, for nothing the developer sees", before, now)
	}
	take("fs-1", true)

	group := func(seq int64, own, outside int) {
		t.Helper()
		g, err := s.GetNotifyGroup(ctx)
		if err != nil || g.Seq != seq || len(g.Members) != own || len(g.Outside) != outside {
			t.Errorf("group %+v, %v; want number %d with %d sessions and %d outside", g, err, seq, own, outside)
		}
	}
	group(3, 1, 2)
	if err := s.DeleteOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	group(3, 1, 1)

	// What was dealt with stays so through the row's next write.
	if o, _ := upsert(t, s, "b", OutsideProcess{}, func(o *OutsideSession) { o.Summary = "more" }); o.NotifiedKey != "w1" || !o.NotifiedAt.Equal(t0) {
		t.Errorf("after another write: notified %q at %v", o.NotifiedKey, o.NotifiedAt)
	}
	wait("b", "w2")
	take(b, true)
}

// TestMigrationKeepsOutsideWaitsQuiet: outside sessions Blocked before the
// update have a wait that counts as dealt with, naming the permission request.
func TestMigrationKeepsOutsideWaitsQuiet(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range append(append([]string(nil), migrations[:13]...),
		`PRAGMA user_version = 13`,
		`INSERT INTO outside_sessions (agent, agent_session_id, state, reason, waiting, created, updated) VALUES
			('claude', 'asks', 'blocked', 'question', '{"question":"Which?"}', 1, 1),
			('claude', 'bare', 'blocked', 'question', '', 1, 1),
			('claude', 'wants', 'blocked', 'permission', '{"request_id":"r1","tool":"Bash"}', 1, 1),
			('claude', 'works', 'working', '', '', 1, 1)`) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()
	s := open(t, path)
	for id, want := range map[string]string{
		"asks":  `{"state":"blocked","reason":"question","at":0,"requests":[]}`,
		"bare":  `{"state":"blocked","reason":"question","at":0,"requests":[]}`,
		"wants": `{"state":"blocked","reason":"permission","at":0,"requests":["r1"]}`,
		"works": "",
	} {
		o, err := s.GetOutside(ctx, "claude", id)
		if err != nil || o.WaitKey != want || o.NotifiedKey != want || !o.NotifiedAt.IsZero() {
			t.Errorf("migrated %s: wait %q, notified %q at %v, %v; want %q for both", id, o.WaitKey, o.NotifiedKey, o.NotifiedAt, err, want)
		}
	}
}
