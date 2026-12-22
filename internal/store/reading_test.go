package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

func wantChanged(_ Session, changed bool, err error) error {
	if err != nil {
		return err
	}
	if !changed {
		return errors.New("changed = false, want true")
	}
	return nil
}

func TestWaitingAndFinishRoundTrip(t *testing.T) {
	s := newStore(t)
	want := fullSession()
	want.Waiting = json.RawMessage(`{"question":"Which database?"}`)
	want.Finish = "push"
	if _, err := s.InsertSession(ctx, want); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetSession(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("GetSession =\n%+v\nwant\n%+v", got, want)
	}

	// Empty Waiting reads back as nil, not as an empty JSON value.
	got, err = s.UpdateSession(ctx, want.ID, func(ss *Session) error { ss.Waiting = nil; return nil })
	if err != nil {
		t.Fatal(err)
	}
	if read, _ := s.GetSession(ctx, want.ID); read.Waiting != nil || got.Waiting != nil {
		t.Errorf("Waiting after clearing: stored %q, returned %q; want nil", read.Waiting, got.Waiting)
	}

	bad := Session{ID: "bad", Project: "p", Waiting: json.RawMessage(`{`)}
	if _, err := s.InsertSession(ctx, bad); err == nil {
		t.Error("InsertSession with Waiting that is not JSON succeeded")
	}
	if _, err := s.UpdateSession(ctx, want.ID, func(ss *Session) error { ss.Waiting = json.RawMessage(`nope`); return nil }); err == nil {
		t.Error("UpdateSession with Waiting that is not JSON succeeded")
	}
}

func TestMigrationFromVersion1KeepsSessions(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{
		migrations[0],
		`PRAGMA user_version = 1`,
		`INSERT INTO sessions (id, project, state, created, updated) VALUES ('old', 'p', 'working', 1, 1)`,
	} {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	s := open(t, path)
	if got := pragma[int](t, s, "user_version"); got != SchemaVersion() {
		t.Errorf("user_version = %d, want %d", got, SchemaVersion())
	}
	got, err := s.GetSession(ctx, "old")
	if err != nil {
		t.Fatal(err)
	}
	if got.State != "working" || got.Waiting != nil || got.Finish != "" {
		t.Errorf("migrated session: state %q, waiting %q, finish %q; want working and the new columns empty", got.State, got.Waiting, got.Finish)
	}
}

// TestMigrationFromPhase1KeepsTheUIRow: a Phase 1 database (version 5)
// with a running TUI's row keeps it, with the new fields empty, unknown
// focus reporting and no front source, which is never in front.
func TestMigrationFromPhase1KeepsTheUIRow(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	db, err := sql.Open("sqlite", path)
	if err != nil {
		t.Fatal(err)
	}
	queries := append([]string(nil), migrations[:5]...)
	queries = append(queries,
		`PRAGMA user_version = 5`,
		`INSERT INTO ui (id, pid, heartbeat, front) VALUES (1, 4242, `+strconv.FormatInt(t0.UnixNano(), 10)+`, 1)`,
	)
	for _, q := range queries {
		if _, err := db.Exec(q); err != nil {
			t.Fatalf("%.40s: %v", q, err)
		}
	}
	db.Close()

	s := open(t, path)
	if got := pragma[int](t, s, "user_version"); got != SchemaVersion() {
		t.Errorf("user_version = %d, want %d", got, SchemaVersion())
	}
	got, err := s.GetUI(ctx)
	if err != nil {
		t.Fatal(err)
	}
	want := UI{PID: 4242, Heartbeat: t0, FocusReporting: FocusReportingUnknown, Front: true}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("migrated ui row = %+v\nwant %+v", got, want)
	}
	if got.InFront(t0, time.Second) {
		t.Error("a migrated row with no front source counts as in front")
	}
	// The TUI's next writes work on the migrated row.
	if ok, err := s.SetFront(ctx, 4242, true, FrontFocusEvent); err != nil || !ok {
		t.Errorf("SetFront on the migrated row = %v, %v", ok, err)
	}
}

func TestUpdateSessionReading(t *testing.T) {
	s := newStore(t)
	mark := t0.Add(-time.Minute)
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p", Repo: "o/r", Branch: "b",
		PromptMark: PromptMark{At: mark}}); err != nil {
		t.Fatal(err)
	}
	for _, e := range []Event{
		{Session: "s", Time: mark.Add(-time.Second), Source: SourceAgent, Kind: "before"},
		{Session: "s", Time: mark, Source: SourceFocus, Kind: "prompt"},
		{Session: "s", Time: mark.Add(time.Second), Source: SourceAgent, Kind: "turn-ended"},
	} {
		if _, err := s.AppendEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.UpsertPR(ctx, PullRequest{Repo: "o/r", Branch: "b", Number: 7, State: "OPEN"}); err != nil {
		t.Fatal(err)
	}

	later := t0.Add(time.Hour)
	s.now = func() time.Time { return later }
	before := changes(t, s)
	got, changed, err := s.UpdateSessionReading(ctx, "s", func(r Reader, ss *Session) error {
		events, err := r.EventsSince(ss.ID, ss.PromptMark.At)
		if err != nil {
			return err
		}
		var kinds []string
		for _, e := range events {
			kinds = append(kinds, e.Kind)
		}
		pr, err := r.GetPR(ss.Repo, ss.Branch)
		if err != nil {
			return err
		}
		ss.State = strings.Join(kinds, ",")
		ss.Reason = pr.State
		ss.Waiting = json.RawMessage(`{"n":1}`)
		return nil
	})
	if err != nil || !changed {
		t.Fatalf("UpdateSessionReading: changed %v, err %v", changed, err)
	}
	if got.State != "prompt,turn-ended" || got.Reason != "OPEN" || !got.Updated.Equal(later) {
		t.Errorf("returned state %q, reason %q, updated %v; want the events since the mark, the PR's state and now", got.State, got.Reason, got.Updated)
	}
	if read, _ := s.GetSession(ctx, "s"); !reflect.DeepEqual(read, got) {
		t.Errorf("stored\n%+v\nreturned\n%+v", read, got)
	}
	if n := changes(t, s); n != before+1 {
		t.Errorf("counter went from %d to %d, want one bump", before, n)
	}

	// The same result again writes nothing and keeps Updated.
	s.now = func() time.Time { return later.Add(time.Hour) }
	again, changed, err := s.UpdateSessionReading(ctx, "s", func(_ Reader, ss *Session) error {
		ss.Waiting = json.RawMessage(`{"n":1}`)
		return nil
	})
	if err != nil || changed || !reflect.DeepEqual(again, got) {
		t.Errorf("no-op update: changed %v, err %v, session %+v; want unchanged %+v", changed, err, again, got)
	}
	if n := changes(t, s); n != before+1 {
		t.Errorf("a no-op update moved the counter to %d", n)
	}

	if _, _, err := s.UpdateSessionReading(ctx, "ghost", func(Reader, *Session) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing session: err = %v, want ErrNotFound", err)
	}
	boom := errors.New("boom")
	if _, _, err := s.UpdateSessionReading(ctx, "s", func(_ Reader, ss *Session) error { ss.State = "x"; return boom }); !errors.Is(err, boom) {
		t.Errorf("failing change: err = %v, want boom", err)
	}
	if _, _, err := s.UpdateSessionReading(ctx, "s", func(_ Reader, ss *Session) error { ss.Waiting = json.RawMessage(`{`); return nil }); err == nil {
		t.Error("Waiting that is not JSON was written")
	}
	if read, _ := s.GetSession(ctx, "s"); read.State != got.State {
		t.Errorf("a failed change was written: state %q", read.State)
	}
}

// TestUpdateSessionReadingSeesEveryEvent appends events from one goroutine
// while another recomputes a count from them: because the read and the write
// are one transaction, the last count written is the number of events.
func TestUpdateSessionReadingSeesEveryEvent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	a, b := open(t, path), open(t, path)
	if _, err := a.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	count := func(s *Store) error {
		_, _, err := s.UpdateSessionReading(context.Background(), "s", func(r Reader, ss *Session) error {
			events, err := r.EventsSince(ss.ID, time.Time{})
			if err != nil {
				return err
			}
			ss.Summary = strings.Repeat("x", len(events))
			return nil
		})
		return err
	}
	const n = 20
	var wg sync.WaitGroup
	errs := make(chan error, 2*n)
	for i := 0; i < n; i++ {
		wg.Add(2)
		go func() {
			defer wg.Done()
			_, err := a.AppendEvent(context.Background(), Event{Session: "s", Source: SourceAgent, Kind: "k"})
			if err == nil {
				err = count(a)
			}
			errs <- err
		}()
		go func() {
			defer wg.Done()
			errs <- count(b)
		}()
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	got, err := b.GetSession(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Summary) != n {
		t.Errorf("last count written = %d, want %d", len(got.Summary), n)
	}
}
