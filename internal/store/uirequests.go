package store

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"time"
)

// The kinds of request focus open leaves for the running TUI. They are rows
// of the requests table with no session of their own, so nothing that reads
// a session's held requests ever sees them.
const (
	// RequestKindOpen asks the TUI to open a session, whose ID is the
	// request's payload.
	RequestKindOpen = "open"
	// RequestKindNotice asks the TUI to show the payload in its status
	// line, as when focus open couldn't raise its window.
	RequestKindNotice = "notice"
)

// RequestDone is a request to the TUI that a TUI took. One that expired, or
// that a newer one replaced, is RequestReleased.
const RequestDone = "done"

// UIRequestTTL is how old a request to the TUI may be when the TUI takes it.
// An older one is ignored: the developer has moved on since the click. Time
// the TUI was Away doesn't count.
const UIRequestTTL = time.Minute

// Away is a time during which the TUI couldn't take requests, as while an
// editor had its terminal. The zero value is none.
type Away struct{ From, Until time.Time }

// age is how long a request held at heldAt has waited at now, less the part
// of the wait the TUI was away for.
func (a Away) age(heldAt, now time.Time) time.Duration {
	// Round drops the monotonic clock, which stops while a Mac sleeps:
	// held times come from the database and have only the wall clock.
	from, until, now := a.From.Round(0), a.Until.Round(0), now.Round(0)
	if from.Before(heldAt) {
		from = heldAt
	}
	if until.After(now) {
		until = now
	}
	age := now.Sub(heldAt)
	if until.After(from) {
		age -= until.Sub(from)
	}
	return age
}

// RequestOpen asks the running TUI to open session, which need not exist: the
// TUI says so when it doesn't. at defaults to now.
func (s *Store) RequestOpen(ctx context.Context, session string, at time.Time) error {
	if session == "" {
		return errors.New("store: an open request needs a session")
	}
	return s.requestUI(ctx, RequestKindOpen, session, at)
}

// RequestNotice asks the running TUI to show text in its status line. at
// defaults to now.
func (s *Store) RequestNotice(ctx context.Context, text string, at time.Time) error {
	if text == "" {
		return errors.New("store: a notice needs its text")
	}
	return s.requestUI(ctx, RequestKindNotice, text, at)
}

func (s *Store) requestUI(ctx context.Context, kind, payload string, at time.Time) error {
	var b [8]byte
	if _, err := rand.Read(b[:]); err != nil {
		return fmt.Errorf("store: make a request's ID: %w", err)
	}
	id := kind + "-" + hex.EncodeToString(b[:])
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO requests (id, session, kind, payload, status, held_at)
			VALUES (?, NULL, ?, ?, ?, ?)`, id, kind, payload, RequestHeld, stamp(s.orNow(at)))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: insert %s request: %w", kind, err)
	}
	return nil
}

// TakeUIRequests claims the requests waiting for the TUI and returns those
// to act on, oldest first. It settles every one it finds in one
// transaction, so of several TUIs only one gets a request. Requests older
// than UIRequestTTL at now, not counting the time in away, are left out, and
// so is every open request but the newest, the last click. With none waiting it writes nothing and takes
// no write lock.
func (s *Store) TakeUIRequests(ctx context.Context, now time.Time, away Away) ([]Request, error) {
	now = s.orNow(now)
	waiting, err := waitingUIRequests(ctx, s.db)
	if err != nil {
		return nil, fmt.Errorf("store: requests to the TUI: %w", err)
	}
	if len(waiting) == 0 {
		return nil, nil
	}
	var out []Request
	err = s.write(ctx, func(tx *sql.Tx) error {
		// Read again under the write lock: another TUI may have taken them.
		waiting, err := waitingUIRequests(ctx, tx)
		if err != nil {
			return err
		}
		if len(waiting) == 0 {
			return errNoChange
		}
		lastOpen := -1
		for i, r := range waiting {
			if r.Kind == RequestKindOpen {
				lastOpen = i
			}
		}
		for i, r := range waiting {
			r.Status, r.AnsweredAt = RequestDone, now
			if away.age(r.HeldAt, now) > UIRequestTTL || (r.Kind == RequestKindOpen && i != lastOpen) {
				r.Status = RequestReleased
			}
			if _, err := tx.ExecContext(ctx, `UPDATE requests SET status = ?, answered_at = ? WHERE id = ?`,
				r.Status, stamp(now), r.ID); err != nil {
				return err
			}
			if r.Status == RequestDone {
				out = append(out, r)
			}
		}
		return nil
	})
	if errors.Is(err, errNoChange) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: take the requests to the TUI: %w", err)
	}
	return out, nil
}

func waitingUIRequests(ctx context.Context, q querier) ([]Request, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+requestColumns+` FROM requests
		WHERE session IS NULL AND status = ? AND kind IN (?, ?) ORDER BY held_at, rowid`,
		RequestHeld, RequestKindOpen, RequestKindNotice)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}
