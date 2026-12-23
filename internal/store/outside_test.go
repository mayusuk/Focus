package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"testing"
	"time"
)

// upsert writes an outside Claude Code session with set, failing the test on
// an error.
func upsert(t *testing.T, s *Store, id string, p OutsideProcess, set func(*OutsideSession)) (OutsideSession, bool) {
	t.Helper()
	o, changed, err := s.UpsertOutside(context.Background(), "claude", id, p, func(o *OutsideSession, _ OutsideBefore) error {
		if set != nil {
			set(o)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return o, changed
}

func TestOutsideRoundTrip(t *testing.T) {
	s := newStore(t)
	want := OutsideSession{Agent: "claude", AgentSessionID: "a", PID: 12, PIDStarted: t0.Add(-time.Hour),
		Terminal: "iTerm.app", TerminalBundle: "com.googlecode.iterm2", TTY: "/dev/ttys003", ITermSession: "UUID",
		Folder: "/r/w/sub", WorktreePath: "/r/w", CheckoutPath: "/r", Branch: "side", PlaceUnread: true,
		State: "blocked", Reason: "question", Waiting: json.RawMessage(`{"question":"Which?"}`), Summary: "sum",
		LastOutput: "Which?", Events: json.RawMessage(`[{"kind":"turn-ended"}]`),
		TicketProject: "demo", TicketRepo: "acme/demo", TicketNumber: 7, Created: t0, Updated: t0, StateSince: t0,
		WaitKey: "w2", NotifiedKey: "w1", NotifiedAt: t0.Add(-time.Minute)}
	got, changed := upsert(t, s, "a", OutsideProcess{PID: want.PID, Started: want.PIDStarted}, func(o *OutsideSession) {
		created := want
		created.Created, created.Updated, created.StateSince = time.Time{}, time.Time{}, time.Time{}
		*o = created
	})
	if !changed || !reflect.DeepEqual(got, want) {
		t.Errorf("stored %+v, changed %v\nwant   %+v", got, changed, want)
	}
	read, err := s.GetOutside(ctx, "claude", "a")
	if err != nil || !reflect.DeepEqual(read, want) {
		t.Errorf("read %+v, %v\nwant %+v", read, err, want)
	}
	if list, err := s.OutsideSessions(ctx); err != nil || !reflect.DeepEqual(list, []OutsideSession{want}) {
		t.Errorf("listed %+v, %v", list, err)
	}
	if _, err := s.GetOutside(ctx, "codex", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("another agent's session with that ID: %v, want ErrNotFound", err)
	}

	before := changes(t, s)
	if err := s.DeleteOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	if err := s.DeleteOutside(ctx, "claude", "a"); !errors.Is(err, ErrNotFound) {
		t.Errorf("a second delete: %v, want ErrNotFound", err)
	}
	if got := changes(t, s) - before; got != 1 {
		t.Errorf("two deletes of one row moved the counter by %d, want 1", got)
	}
}

// TestOutsideCounter: the counter moves only for what the developer sees.
func TestOutsideCounter(t *testing.T) {
	s := newStore(t)
	p := OutsideProcess{PID: 12, Started: t0}
	upsert(t, s, "a", p, func(o *OutsideSession) { o.State = "working" })
	for _, tc := range []struct {
		name  string
		p     OutsideProcess
		set   func(*OutsideSession)
		moves int64
	}{
		{"nothing", p, nil, 0},
		{"no process known", OutsideProcess{}, nil, 0},
		{"the events", p, func(o *OutsideSession) { o.Events = json.RawMessage(`[]`) }, 0},
		{"the process", OutsideProcess{PID: 13, Started: t0}, nil, 0},
		{"the summary", p, func(o *OutsideSession) { o.Summary = "new" }, 1},
		{"the state", p, func(o *OutsideSession) { o.State, o.Reason = "blocked", "question" }, 1},
		{"the link", p, func(o *OutsideSession) { o.TicketNumber = 3 }, 1},
		{"git that can't be read", p, func(o *OutsideSession) { o.PlaceUnread = true }, 1},
		{"git read again", p, func(o *OutsideSession) { o.PlaceUnread = false }, 1},
	} {
		before := changes(t, s)
		o, changed := upsert(t, s, "a", tc.p, tc.set)
		if got := changes(t, s) - before; got != tc.moves || changed != (tc.moves > 0) {
			t.Errorf("%s: the counter moved by %d, changed %v; want %d", tc.name, got, changed, tc.moves)
		}
		if read, err := s.GetOutside(ctx, "claude", "a"); err != nil || !reflect.DeepEqual(read, o) {
			t.Errorf("%s: stored %+v, %v; returned %+v", tc.name, read, err, o)
		}
	}
}

func TestOutsideStateSince(t *testing.T) {
	s := newStore(t)
	upsert(t, s, "a", OutsideProcess{}, func(o *OutsideSession) { o.State = "working" })
	s.now = func() time.Time { return t0.Add(time.Minute) }
	if o, _ := upsert(t, s, "a", OutsideProcess{}, func(o *OutsideSession) { o.Summary = "x" }); !o.StateSince.Equal(t0) || !o.Updated.Equal(t0.Add(time.Minute)) {
		t.Errorf("same state: since %v, updated %v", o.StateSince, o.Updated)
	}
	if o, _ := upsert(t, s, "a", OutsideProcess{}, func(o *OutsideSession) { o.State = "blocked" }); !o.StateSince.Equal(t0.Add(time.Minute)) || !o.Created.Equal(t0) {
		t.Errorf("another state: since %v, created %v", o.StateSince, o.Created)
	}
}

// TestOutsideOneRowPerProcess: a process's new session takes the old one's
// place and link; a reused process ID and another agent's process don't count.
func TestOutsideOneRowPerProcess(t *testing.T) {
	s := newStore(t)
	p := OutsideProcess{PID: 12, Started: t0}
	upsert(t, s, "reused", OutsideProcess{PID: 12, Started: t0.Add(-time.Hour)}, nil)
	link := func(n int) func(*OutsideSession) {
		return func(o *OutsideSession) { o.TicketProject, o.TicketRepo, o.TicketNumber = "demo", "acme/demo", n }
	}
	upsert(t, s, "old", p, link(7))
	if _, _, err := s.UpsertOutside(ctx, "codex", "old", p, func(*OutsideSession, OutsideBefore) error { return nil }); err != nil {
		t.Fatal(err)
	}

	// ErrSkip leaves both the row and the one it would replace.
	before := changes(t, s)
	_, changed, err := s.UpsertOutside(ctx, "claude", "new", p, func(_ *OutsideSession, was OutsideBefore) error {
		if was != (OutsideBefore{Replaces: true}) {
			t.Errorf("before the write: %+v, want a row to replace", was)
		}
		return ErrSkip
	})
	if err != nil || changed || changes(t, s) != before {
		t.Errorf("skipped: changed %v, %v", changed, err)
	}

	if o, _ := upsert(t, s, "new", p, nil); o.TicketNumber != 7 || o.TicketRepo != "acme/demo" || o.TicketProject != "demo" {
		t.Errorf("new session %+v, want the old one's link", o)
	}
	if o, _ := upsert(t, s, "newer", p, link(8)); o.TicketNumber != 8 {
		t.Errorf("newer session's ticket %d, want its own link kept", o.TicketNumber)
	}
	list, err := s.OutsideSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, o := range list {
		ids = append(ids, o.Agent+" "+o.AgentSessionID)
	}
	if want := []string{"claude newer", "claude reused", "codex old"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("sessions %q, want %q", ids, want)
	}
}

// TestDeleteOutsideProcess: only the row of that very process goes, and the
// counter moves only when one did.
func TestDeleteOutsideProcess(t *testing.T) {
	s := newStore(t)
	p := OutsideProcess{PID: 12, Started: t0}
	upsert(t, s, "a", p, func(o *OutsideSession) { o.TicketNumber = 7 })
	upsert(t, s, "reused", OutsideProcess{PID: 12, Started: t0.Add(-time.Hour)}, nil)
	if _, _, err := s.UpsertOutside(ctx, "codex", "a", p, func(*OutsideSession, OutsideBefore) error { return nil }); err != nil {
		t.Fatal(err)
	}
	before := changes(t, s)
	if o, err := s.DeleteOutsideProcess(ctx, "claude", p); err != nil || o.AgentSessionID != "a" || o.TicketNumber != 7 {
		t.Errorf("deleted %+v, %v; want session a", o, err)
	}
	if _, err := s.DeleteOutsideProcess(ctx, "claude", p); !errors.Is(err, ErrNotFound) {
		t.Errorf("a second delete: %v, want ErrNotFound", err)
	}
	if got := changes(t, s) - before; got != 1 {
		t.Errorf("two deletes of one row moved the counter by %d, want 1", got)
	}
	if _, err := s.GetOutside(ctx, "claude", "reused"); err != nil {
		t.Errorf("the row of an earlier process with that ID: %v", err)
	}
	if _, err := s.GetOutside(ctx, "codex", "a"); err != nil {
		t.Errorf("the other agent's row: %v", err)
	}
}

func TestOutsideRefusesBadRows(t *testing.T) {
	s := newStore(t)
	none := func(*OutsideSession, OutsideBefore) error { return nil }
	if _, _, err := s.UpsertOutside(ctx, "claude", "", OutsideProcess{}, none); err == nil {
		t.Error("a session with no ID was stored")
	}
	if _, _, err := s.UpsertOutside(ctx, "claude", "a", OutsideProcess{}, func(o *OutsideSession, _ OutsideBefore) error {
		o.Waiting = json.RawMessage(`{`)
		return nil
	}); err == nil {
		t.Error("a broken Waiting was stored")
	}
	if list, _ := s.OutsideSessions(ctx); len(list) != 0 || changes(t, s) != 0 {
		t.Errorf("stored %+v", list)
	}
}

// TestMigrationKeepsOutsideRows: a version 10 database keeps every row, its
// outside sessions too, with the new columns empty.
func TestMigrationKeepsOutsideRows(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	now := strconv.FormatInt(t0.UnixNano(), 10)
	for _, q := range append(append([]string(nil), migrations[:10]...),
		`PRAGMA user_version = 10`,
		`INSERT INTO sessions (id, project, created, updated) VALUES ('s1', 'demo', `+now+`, `+now+`)`,
		`INSERT INTO events (session, time, source, kind) VALUES ('s1', `+now+`, 'agent', 'turn-started')`,
		`INSERT INTO outside_sessions (agent, agent_session_id, folder, terminal, pid, state, ticket_number, created, updated)
			VALUES ('codex', 'x', '/r', 'iTerm.app', 9, 'working', 4, `+now+`, `+now+`)`,
	) {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	s := open(t, path)
	want := OutsideSession{Agent: "codex", AgentSessionID: "x", Folder: "/r", Terminal: "iTerm.app", PID: 9,
		State: "working", TicketNumber: 4, Created: t0, Updated: t0}
	if got, err := s.GetOutside(ctx, "codex", "x"); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("migrated %+v, %v\nwant %+v", got, err, want)
	}
	if _, err := s.GetSession(ctx, "s1"); err != nil {
		t.Error(err)
	}
	if evs, err := s.EventsSince(ctx, "s1", time.Time{}); err != nil || len(evs) != 1 {
		t.Errorf("events %+v, %v", evs, err)
	}
}

// TestOpenWaitingGivesUp: a store opened with a short wait fails soon on a
// lock another connection holds.
func TestOpenWaitingGivesUp(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	holder := open(t, path)
	tx, err := holder.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback() //nolint:errcheck // ends the lock
	s, err := OpenWaiting(ctx, path, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	start := time.Now()
	_, _, err = s.UpsertOutside(ctx, "claude", "a", OutsideProcess{}, func(*OutsideSession, OutsideBefore) error { return nil })
	if took := time.Since(start); !isBusy(err) || took > BusyTimeout/2 {
		t.Errorf("a locked write: %v after %v, want busy at once", err, took)
	}
}
