package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// UI is the running TUI, the one row of the ui table. Phase 2 adds the
// fields FINDINGS change 3 lists (terminal app, tty, iTerm2 session).
type UI struct {
	PID int
	// Heartbeat is when the TUI last said it was alive, so a dead or reused
	// pid is never taken for it.
	Heartbeat time.Time
	// Front is whether the TUI is the window in front.
	Front bool
}

// PutUI records the running TUI, replacing any earlier record. Heartbeat
// defaults to now.
func (s *Store) PutUI(ctx context.Context, u UI) error {
	if u.PID <= 0 {
		return errors.New("store: the TUI's record needs its pid")
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ui (id, pid, heartbeat, front) VALUES (1, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET pid = excluded.pid, heartbeat = excluded.heartbeat, front = excluded.front`,
			u.PID, stamp(s.orNow(u.Heartbeat)), u.Front)
		return err
	})
	if err != nil {
		return fmt.Errorf("store: record the TUI: %w", err)
	}
	return nil
}

// ClearUI removes the TUI's record if it is still pid's, as the TUI does when
// it quits, and reports whether it did. A newer TUI's record is left alone.
func (s *Store) ClearUI(ctx context.Context, pid int) (bool, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM ui WHERE id = 1 AND pid = ?`, pid)
		if err != nil {
			return err
		}
		if n, err := res.RowsAffected(); err != nil {
			return err
		} else if n == 0 {
			return errNoChange
		}
		return nil
	})
	if errors.Is(err, errNoChange) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: clear the TUI's record: %w", err)
	}
	return true, nil
}

// GetUI returns the running TUI's record, or ErrNotFound if none is kept.
func (s *Store) GetUI(ctx context.Context) (UI, error) {
	var (
		u  UI
		hb sql.NullInt64
	)
	err := s.db.QueryRowContext(ctx, `SELECT pid, heartbeat, front FROM ui WHERE id = 1`).Scan(&u.PID, &hb, &u.Front)
	if errors.Is(err, sql.ErrNoRows) {
		return UI{}, fmt.Errorf("store: the TUI's record: %w", ErrNotFound)
	}
	if err != nil {
		return UI{}, fmt.Errorf("store: the TUI's record: %w", err)
	}
	u.Heartbeat = unstamp(hb)
	return u, nil
}
