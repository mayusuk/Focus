package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// TestEveryWriteBumpsTheCounterOnce runs each write and each read in turn on
// one store and checks the counter after each: +1 for a write that changed
// something, +0 for a read or a write that changed nothing.
func TestEveryWriteBumpsTheCounterOnce(t *testing.T) {
	s := newStore(t)
	steps := []struct {
		name  string
		bumps int64
		run   func() error
	}{
		{"InsertSession", 1, func() error { _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); return err }},
		{"UpdateSession", 1, func() error {
			_, err := s.UpdateSession(ctx, "s", func(ss *Session) error { ss.State = "working"; return nil })
			return err
		}},
		{"AppendEvent", 1, func() error {
			_, err := s.AppendEvent(ctx, Event{Session: "s", Source: SourceAgent, Kind: "Stop"})
			return err
		}},
		{"UpdateSessionReading", 1, func() error {
			return wantChanged(s.UpdateSessionReading(ctx, "s", func(_ Reader, ss *Session) error { ss.State = "blocked"; return nil }))
		}},
		{"ReplaceTickets", 1, func() error { return s.ReplaceTickets(ctx, "p", tickets(1, 2, 3), t0) }},
		{"ReplaceTickets with no tickets", 1, func() error { return s.ReplaceTickets(ctx, "q", nil, t0) }},
		{"RecordTicketError", 1, func() error { return s.RecordTicketError(ctx, "p", "boom", t0) }},
		{"UpsertPR", 1, func() error { return s.UpsertPR(ctx, PullRequest{Repo: "o/r", Branch: "b"}) }},
		{"RecordPRError", 1, func() error { return s.RecordPRError(ctx, "o/r", "b", "boom", t0) }},
		{"InsertRequest", 1, func() error { _, err := s.InsertRequest(ctx, Request{ID: "r1", Session: "s"}); return err }},
		{"InsertRequest 2", 1, func() error { _, err := s.InsertRequest(ctx, Request{ID: "r2", Session: "s"}); return err }},
		{"ClaimRequest", 1, func() error { return wantOK(s.ClaimRequest(ctx, "r1", RequestAllowed, "", t0)) }},
		{"WithdrawRequest", 1, func() error { return wantOK(s.WithdrawRequest(ctx, "r2", t0)) }},
		{"InsertRequest 3 and 4", 2, func() error {
			for _, id := range []string{"r3", "r4"} {
				if _, err := s.InsertRequest(ctx, Request{ID: id, Session: "s"}); err != nil {
					return err
				}
			}
			return nil
		}},
		{"ReleaseHeld, two held", 1, func() error {
			ids, err := s.ReleaseHeld(ctx, "s", RequestKindPermission, t0)
			if err == nil && len(ids) != 2 {
				err = fmt.Errorf("released %v, want r3 and r4", ids)
			}
			return err
		}},
		{"PutUI", 1, func() error { return s.PutUI(ctx, UI{PID: 1}) }},
		{"Beat", 1, func() error { return wantOK(s.Beat(ctx, 1, t0.Add(time.Second))) }},
		{"SetFront", 1, func() error { return wantOK(s.SetFront(ctx, 1, true, FrontFocusEvent)) }},
		{"SetFront, new source", 1, func() error { return wantOK(s.SetFront(ctx, 1, true, FrontTmux)) }},
		{"SetFocusReporting", 1, func() error { return wantOK(s.SetFocusReporting(ctx, 1, FocusReportingYes)) }},
		{"SetFront, same state", 0, func() error { return wantNotOK(s.SetFront(ctx, 1, true, FrontTmux)) }},
		{"SetFocusReporting, same", 0, func() error { return wantNotOK(s.SetFocusReporting(ctx, 1, FocusReportingYes)) }},
		{"SetFront, another pid", 0, func() error { _, err := s.SetFront(ctx, 2, false, FrontEditor); return wantNotFound(err) }},
		{"Beat, another pid", 0, func() error { return wantNotOK(s.Beat(ctx, 2, t0)) }},
		{"ClearUI", 1, func() error { return wantOK(s.ClearUI(ctx, 1)) }},

		// Reads.
		{"Changes", 0, func() error { _, err := s.Changes(ctx); return err }},
		{"GetSession", 0, func() error { _, err := s.GetSession(ctx, "s"); return err }},
		{"ProjectSessions", 0, func() error { _, err := s.ProjectSessions(ctx, "p"); return err }},
		{"EventsSince", 0, func() error { _, err := s.EventsSince(ctx, "s", time.Time{}); return err }},
		{"Tickets", 0, func() error { _, err := s.Tickets(ctx, "p"); return err }},
		{"GetPR", 0, func() error { _, err := s.GetPR(ctx, "o/r", "b"); return err }},
		{"GetRequest", 0, func() error { _, err := s.GetRequest(ctx, "r1"); return err }},
		{"HeldRequests", 0, func() error { _, err := s.HeldRequests(ctx, "s"); return err }},
		{"GetUI (none)", 0, func() error { _, err := s.GetUI(ctx); return wantNotFound(err) }},

		// Writes that change nothing.
		{"ClaimRequest, already answered", 0, func() error { return wantNotOK(s.ClaimRequest(ctx, "r1", RequestDenied, "", t0)) }},
		{"WithdrawRequest, already answered", 0, func() error { return wantNotOK(s.WithdrawRequest(ctx, "r1", t0)) }},
		{"ReleaseHeld, nothing held", 0, func() error {
			ids, err := s.ReleaseHeld(ctx, "s", RequestKindPermission, t0)
			if err == nil && len(ids) != 0 {
				err = fmt.Errorf("released %v, want none", ids)
			}
			return err
		}},
		{"ClearUI, no record", 0, func() error { return wantNotOK(s.ClearUI(ctx, 1)) }},
		{"UpdateSessionReading, same state", 0, func() error {
			_, changed, err := s.UpdateSessionReading(ctx, "s", func(_ Reader, ss *Session) error { ss.State = "blocked"; return nil })
			if err == nil && changed {
				err = errors.New("changed = true, want false")
			}
			return err
		}},
		{"UpdateSession, missing", 0, func() error {
			_, err := s.UpdateSession(ctx, "ghost", func(*Session) error { return nil })
			return wantNotFound(err)
		}},
		{"InsertSession, duplicate", 0, func() error {
			_, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"})
			return wantErr(err)
		}},
		{"AppendEvent, unknown session", 0, func() error {
			_, err := s.AppendEvent(ctx, Event{Session: "ghost", Source: SourceAgent, Kind: "Stop"})
			return wantErr(err)
		}},
	}
	for _, step := range steps {
		before := changes(t, s)
		if err := step.run(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if got := changes(t, s) - before; got != step.bumps {
			t.Errorf("%s bumped the counter by %d, want %d", step.name, got, step.bumps)
		}
	}
}

func wantOK(ok bool, err error) error {
	if err != nil {
		return err
	}
	if !ok {
		return errors.New("got false, want true")
	}
	return nil
}

func wantNotOK(ok bool, err error) error {
	if err != nil {
		return err
	}
	if ok {
		return errors.New("got true, want false")
	}
	return nil
}

func wantNotFound(err error) error {
	if !errors.Is(err, ErrNotFound) {
		return fmt.Errorf("err = %v, want ErrNotFound", err)
	}
	return nil
}

func wantErr(err error) error {
	if err == nil {
		return errors.New("succeeded, want an error")
	}
	return nil
}

// TestConcurrentWritersLoseNothing writes from several goroutines, each with
// its own Store on one file, as separate `focus hook` processes and the TUI
// would. No event, no read-modify-write update and no counter bump is lost.
func TestConcurrentWritersLoseNothing(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	tui := open(t, path)
	if _, err := tui.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	start := changes(t, tui)

	const writers, rounds = 6, 15
	stores := make([]*Store, writers)
	for i := range stores {
		stores[i] = open(t, path)
	}
	var wg sync.WaitGroup
	errs := make(chan error, writers*rounds*2)
	for w, s := range stores {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for r := 0; r < rounds; r++ {
				details := json.RawMessage(fmt.Sprintf(`{"writer":%d,"round":%d}`, w, r))
				if _, err := s.AppendEvent(ctx, Event{Session: "s", Source: SourceAgent, Kind: "PostToolUse", Details: details}); err != nil {
					errs <- fmt.Errorf("writer %d round %d: AppendEvent: %w", w, r, err)
				}
				// A read-modify-write: the count would come out short if two
				// writers read the same value.
				if _, err := s.UpdateSession(ctx, "s", func(ss *Session) error { ss.TicketNumber++; return nil }); err != nil {
					errs <- fmt.Errorf("writer %d round %d: UpdateSession: %w", w, r, err)
				}
			}
		}()
	}
	// Read the counter while the writers run, as the TUI does.
	done := make(chan struct{})
	go func() { wg.Wait(); close(done) }()
	last := start
	for polling := true; polling; {
		select {
		case <-done:
			polling = false
		case <-time.After(5 * time.Millisecond):
			n := changes(t, tui)
			if n < last {
				t.Errorf("the counter went back from %d to %d", last, n)
			}
			last = n
		}
	}
	close(errs)
	for err := range errs {
		t.Error(err)
	}

	events, err := tui.EventsSince(ctx, "s", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != writers*rounds {
		t.Errorf("%d events stored, want %d", len(events), writers*rounds)
	}
	seen := map[string]bool{}
	for _, e := range events {
		seen[string(e.Details)] = true
	}
	if len(seen) != writers*rounds {
		t.Errorf("%d distinct events, want %d", len(seen), writers*rounds)
	}
	ss, err := tui.GetSession(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if ss.TicketNumber != writers*rounds {
		t.Errorf("the session was updated %d times, want %d: updates were lost", ss.TicketNumber, writers*rounds)
	}
	if got, want := changes(t, tui)-start, int64(writers*rounds*2); got != want {
		t.Errorf("the counter rose by %d, want %d (one per write)", got, want)
	}
}

// TestClaimRace races two claims, and a claim against a withdrawal, on each
// of several held requests, from two Stores: exactly one wins every time.
func TestClaimRace(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	a, b := open(t, path), open(t, path)
	if _, err := a.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	type racer func(id string) (bool, error)
	pairs := map[string][2]racer{
		"allow vs deny": {
			func(id string) (bool, error) { return a.ClaimRequest(ctx, id, RequestAllowed, "", time.Time{}) },
			func(id string) (bool, error) { return b.ClaimRequest(ctx, id, RequestDenied, "no", time.Time{}) },
		},
		"answer vs withdraw": {
			func(id string) (bool, error) { return a.ClaimRequest(ctx, id, RequestAllowed, "", time.Time{}) },
			func(id string) (bool, error) { return b.WithdrawRequest(ctx, id, time.Time{}) },
		},
	}
	for name, pair := range pairs {
		t.Run(name, func(t *testing.T) {
			wins := [2]int{}
			for i := 0; i < 20; i++ {
				id := fmt.Sprintf("%s-%d", name, i)
				if _, err := a.InsertRequest(ctx, Request{ID: id, Session: "s"}); err != nil {
					t.Fatal(err)
				}
				before := changes(t, a)
				var won [2]bool
				var errs [2]error
				var wg sync.WaitGroup
				ready := make(chan struct{})
				for k := range 2 {
					wg.Add(1)
					go func() {
						defer wg.Done()
						<-ready
						won[k], errs[k] = pair[k](id)
					}()
				}
				close(ready)
				wg.Wait()
				if errs[0] != nil || errs[1] != nil {
					t.Fatalf("request %s: errors %v, %v", id, errs[0], errs[1])
				}
				if won[0] == won[1] {
					t.Fatalf("request %s: wins %v, want exactly one", id, won)
				}
				if got := changes(t, a) - before; got != 1 {
					t.Errorf("request %s: the counter rose by %d, want 1", id, got)
				}
				r, err := a.GetRequest(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				if r.Status == RequestHeld {
					t.Errorf("request %s is still held", id)
				}
				for k := range 2 {
					if won[k] {
						wins[k]++
					}
				}
			}
			t.Logf("wins: %v", wins)
		})
	}
}
