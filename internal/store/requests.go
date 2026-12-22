package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// RequestKindPermission is a held permission hook (plan.md K7).
const RequestKindPermission = "permission"

// Request statuses. A request starts held and leaves it exactly once: the
// panel's answer claims it (allowed or denied), or the hook withdraws it
// (released) so the agent shows its own dialog.
const (
	RequestHeld     = "held"
	RequestAllowed  = "allowed"
	RequestDenied   = "denied"
	RequestReleased = "released"
)

// Request is an agent's request that Focus holds for an answer, a row of the
// requests table.
type Request struct {
	// ID is the agent's request or tool-use ID. One session can hold several
	// requests at once, so answers go by request, not by session.
	ID      string
	Session string
	Kind    string
	Payload string
	Status  string
	// Note is the answer's note, such as why a request was denied.
	Note       string
	HeldAt     time.Time
	AnsweredAt time.Time
}

// InsertRequest records a held request. Its status is always held; HeldAt
// defaults to now and Kind to permission. A session that doesn't exist gives
// ErrNotFound.
func (s *Store) InsertRequest(ctx context.Context, r Request) (Request, error) {
	if r.ID == "" || r.Session == "" {
		return Request{}, errors.New("store: a request needs an ID and a session")
	}
	if r.Kind == "" {
		r.Kind = RequestKindPermission
	}
	r.Status, r.Note, r.AnsweredAt = RequestHeld, "", time.Time{}
	r.HeldAt = s.orNow(r.HeldAt)
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO requests (id, session, kind, payload, status, note, held_at, answered_at)
			VALUES (?, ?, ?, ?, ?, '', ?, NULL)`,
			r.ID, r.Session, r.Kind, r.Payload, r.Status, stamp(r.HeldAt))
		if err != nil {
			return orNoSession(ctx, tx, r.Session, err)
		}
		return nil
	})
	if err != nil {
		return Request{}, fmt.Errorf("store: insert request %s: %w", r.ID, err)
	}
	return r, nil
}

// ClaimRequest answers a held request with status allowed or denied and a
// note. It is one conditional update, so of several claims and withdrawals
// racing on one request exactly one succeeds. It reports whether this claim
// won; false means the request was no longer held (or never existed), and
// nothing was written.
func (s *Store) ClaimRequest(ctx context.Context, id, status, note string, at time.Time) (bool, error) {
	if status != RequestAllowed && status != RequestDenied {
		return false, fmt.Errorf("store: claim request %s: status %q is not allowed or denied", id, status)
	}
	return s.settle(ctx, id, status, note, at)
}

// WithdrawRequest releases a held request, so no answer can claim it any
// more. It reports whether it did; false means the request was already
// answered or released (or never existed), and nothing was written.
func (s *Store) WithdrawRequest(ctx context.Context, id string, at time.Time) (bool, error) {
	return s.settle(ctx, id, RequestReleased, "", at)
}

// settle moves request id from held to status, if it is still held.
func (s *Store) settle(ctx context.Context, id, status, note string, at time.Time) (bool, error) {
	at = s.orNow(at)
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `UPDATE requests SET status = ?, note = ?, answered_at = ?
			WHERE id = ? AND status = ?`, status, note, stamp(at), id, RequestHeld)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return errNoChange
		}
		return nil
	})
	if errors.Is(err, errNoChange) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: settle request %s as %s: %w", id, status, err)
	}
	return true, nil
}

// GetRequest returns request id, or ErrNotFound.
func (s *Store) GetRequest(ctx context.Context, id string) (Request, error) {
	r, err := scanRequest(s.db.QueryRowContext(ctx, `SELECT `+requestColumns+` FROM requests WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Request{}, fmt.Errorf("store: request %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Request{}, fmt.Errorf("store: request %s: %w", id, err)
	}
	return r, nil
}

// HeldRequests returns a session's held requests, oldest first.
func (s *Store) HeldRequests(ctx context.Context, session string) ([]Request, error) {
	return heldRequests(ctx, s.db, session)
}

// HeldRequests returns a session's held requests, oldest first, as
// Store.HeldRequests does.
func (r Reader) HeldRequests(session string) ([]Request, error) {
	return heldRequests(r.ctx, r.tx, session)
}

func heldRequests(ctx context.Context, q querier, session string) ([]Request, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+requestColumns+` FROM requests
		WHERE session = ? AND status = ? ORDER BY held_at, id`, session, RequestHeld)
	if err != nil {
		return nil, fmt.Errorf("store: held requests of session %s: %w", session, err)
	}
	defer rows.Close()
	var out []Request
	for rows.Next() {
		r, err := scanRequest(rows)
		if err != nil {
			return nil, fmt.Errorf("store: held requests of session %s: %w", session, err)
		}
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: held requests of session %s: %w", session, err)
	}
	return out, nil
}

// ReleaseHeld releases every request of the kind that session holds, in
// one transaction, as Focus does with permission requests before it
// attaches to the session, so the agent shows its own dialog for each. It
// returns the IDs it released, oldest first; none means nothing was held,
// and nothing was written.
func (s *Store) ReleaseHeld(ctx context.Context, session, kind string, at time.Time) ([]string, error) {
	at = s.orNow(at)
	var ids []string
	err := s.write(ctx, func(tx *sql.Tx) error {
		var err error
		if ids, err = releaseHeld(ctx, tx, session, kind, at); err == nil && len(ids) == 0 {
			return errNoChange
		}
		return err
	})
	if errors.Is(err, errNoChange) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("store: release the held requests of session %s: %w", session, err)
	}
	return ids, nil
}

// releaseHeld is ReleaseHeld in the transaction tx.
func releaseHeld(ctx context.Context, tx *sql.Tx, session, kind string, at time.Time) ([]string, error) {
	held, err := heldRequests(ctx, tx, session)
	if err != nil {
		return nil, err
	}
	var ids []string
	for _, r := range held {
		if r.Kind != kind {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE requests SET status = ?, note = '', answered_at = ?
			WHERE id = ? AND status = ?`, RequestReleased, stamp(at), r.ID, RequestHeld); err != nil {
			return nil, err
		}
		ids = append(ids, r.ID)
	}
	return ids, nil
}

const requestColumns = `id, COALESCE(session, ''), kind, payload, status, note, held_at, answered_at`

func scanRequest(row scanner) (Request, error) {
	var (
		r            Request
		held, answer sql.NullInt64
	)
	if err := row.Scan(&r.ID, &r.Session, &r.Kind, &r.Payload, &r.Status, &r.Note, &held, &answer); err != nil {
		return Request{}, err
	}
	r.HeldAt, r.AnsweredAt = unstamp(held), unstamp(answer)
	return r, nil
}
