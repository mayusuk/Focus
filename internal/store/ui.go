package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// FocusReporting is whether the TUI's terminal reports focus changes
// (DECRQM for mode 1004; plan decision 2). Where it doesn't, whatever needs
// to know whether Focus is in front asks macOS instead.
type FocusReporting string

const (
	// FocusReportingUnknown: the terminal hasn't answered yet.
	FocusReportingUnknown FocusReporting = "unknown"
	// FocusReportingYes: the terminal reports focus.
	FocusReportingYes FocusReporting = "yes"
	// FocusReportingNo: the terminal said it doesn't, or didn't answer.
	FocusReportingNo FocusReporting = "no"
)

// FrontSource is what last set the TUI's front state.
type FrontSource string

const (
	// FrontNone: nothing has said yet, which never counts as in front.
	FrontNone FrontSource = ""
	// FrontFocusEvent: the terminal's focus report to the TUI.
	FrontFocusEvent FrontSource = "focus-event"
	// FrontTmux: tmux's client-focus-in or -out hook, while the TUI's
	// terminal is attached to a session.
	FrontTmux FrontSource = "tmux"
	// FrontEditor: the TUI handed its terminal to the editor, so it is not
	// in front (US9.4).
	FrontEditor FrontSource = "editor"
)

// UI is the running TUI, the one row of the ui table: whether it is alive,
// where it runs, and whether it is in front (FINDINGS change 3).
type UI struct {
	PID int
	// Heartbeat is when the TUI last said it was alive, so a dead or reused
	// pid is never taken for it.
	Heartbeat time.Time

	// TermProgram is the terminal app as $TERM_PROGRAM names it, such as
	// "iTerm.app" or "Apple_Terminal", and TermBundleID its bundle ID.
	TermProgram  string
	TermBundleID string
	// TTY is the TUI's terminal device, such as /dev/ttys003. tmux names
	// an attached client by the same path.
	TTY string
	// ITermSession is iTerm2's session UUID: the part of $ITERM_SESSION_ID
	// after the colon. Empty outside iTerm2.
	ITermSession string
	// TmuxTmpDir is the TUI's $TMUX_TMPDIR, which decides, with the socket
	// name, which tmux server it reaches. Empty when unset.
	TmuxTmpDir string
	// FocusReporting is whether the terminal reports focus. A zero value
	// is stored as FocusReportingUnknown.
	FocusReporting FocusReporting

	// Front is whether the TUI is the window in front, as FrontSource last
	// said at FrontSince.
	Front       bool
	FrontSource FrontSource
	FrontSince  time.Time
}

// Running reports whether the TUI is running: its heartbeat is within
// twice heartbeatEvery of now (plan decision 8). A TUI with a stale
// heartbeat is taken as gone.
func (u UI) Running(now time.Time, heartbeatEvery time.Duration) bool {
	return u.PID > 0 && !u.Heartbeat.IsZero() && now.Sub(u.Heartbeat) <= 2*heartbeatEvery
}

// InFront reports whether the TUI is running and in front (plan decision
// 8), the one reading the notifier and focus open share. Front with no
// source, which nothing has reported, is never in front.
func (u UI) InFront(now time.Time, heartbeatEvery time.Duration) bool {
	return u.Running(now, heartbeatEvery) && u.Front && u.FrontSource != FrontNone
}

// PutUI records the running TUI, replacing any earlier record. Heartbeat
// defaults to now; FrontSince defaults to now when there is a front state
// to date.
func (s *Store) PutUI(ctx context.Context, u UI) error {
	if u.PID <= 0 {
		return errors.New("store: the TUI's record needs its pid")
	}
	if u.FocusReporting == "" {
		u.FocusReporting = FocusReportingUnknown
	}
	if u.FrontSince.IsZero() && (u.Front || u.FrontSource != FrontNone) {
		u.FrontSince = s.now()
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO ui (id, pid, heartbeat, term_program, term_bundle_id, tty,
				iterm_session, tmux_tmpdir, focus_reporting, front, front_source, front_since)
			VALUES (1, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET pid = excluded.pid, heartbeat = excluded.heartbeat,
				term_program = excluded.term_program, term_bundle_id = excluded.term_bundle_id,
				tty = excluded.tty, iterm_session = excluded.iterm_session,
				tmux_tmpdir = excluded.tmux_tmpdir,
				focus_reporting = excluded.focus_reporting, front = excluded.front,
				front_source = excluded.front_source, front_since = excluded.front_since`,
			u.PID, stamp(s.orNow(u.Heartbeat)), u.TermProgram, u.TermBundleID, u.TTY,
			u.ITermSession, u.TmuxTmpDir, string(u.FocusReporting), u.Front, string(u.FrontSource), stamp(u.FrontSince))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: record the TUI: %w", err)
	}
	return nil
}

// Beat renews the heartbeat of pid's record, leaving the rest as it is. It
// reports false when the record is not pid's, or there is none.
func (s *Store) Beat(ctx context.Context, pid int, at time.Time) (bool, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return changedOne(tx.ExecContext(ctx, `UPDATE ui SET heartbeat = ? WHERE id = 1 AND pid = ?`,
			stamp(s.orNow(at)), pid))
	})
	if errors.Is(err, errNoChange) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: renew the TUI's heartbeat: %w", err)
	}
	return true, nil
}

// SetFront records whether pid's TUI is in front, and what said so,
// changing nothing else in its record. It reports whether anything
// changed: setting the state the record already holds writes nothing and
// leaves the change counter alone. It fails with ErrNotFound when the
// record is not pid's, or there is none.
//
// The state is dated when SetFront is called, not when it gets the write
// lock, so a wait for the lock doesn't make it look newer than it is.
func (s *Store) SetFront(ctx context.Context, pid int, front bool, source FrontSource) (bool, error) {
	return s.setFront(ctx, pid, front, source, s.now(), false)
}

// SetFrontAt is SetFront for a report made at at, which may reach the store
// late: it fails with ErrStale, writing nothing, when the record's front
// state is newer than at.
func (s *Store) SetFrontAt(ctx context.Context, pid int, front bool, source FrontSource, at time.Time) (bool, error) {
	return s.setFront(ctx, pid, front, source, at, true)
}

// setFront records a front state reported at at. With keepNewer, it leaves a
// record with a newer front state alone and fails with ErrStale.
func (s *Store) setFront(ctx context.Context, pid int, front bool, source FrontSource, at time.Time, keepNewer bool) (bool, error) {
	switch source {
	case FrontNone, FrontFocusEvent, FrontTmux, FrontEditor:
	default:
		return false, fmt.Errorf("store: front state source %q is not focus-event, tmux or editor", source)
	}
	var mine bool
	err := s.write(ctx, func(tx *sql.Tx) error {
		var (
			was    bool
			wasSrc string
			since  sql.NullInt64
		)
		err := tx.QueryRowContext(ctx, `SELECT front, front_source, front_since FROM ui WHERE id = 1 AND pid = ?`, pid).
			Scan(&was, &wasSrc, &since)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoChange
		}
		if err != nil {
			return err
		}
		mine = true
		if keepNewer && unstamp(since).After(at) {
			return ErrStale
		}
		if was == front && FrontSource(wasSrc) == source {
			return errNoChange
		}
		_, err = tx.ExecContext(ctx, `UPDATE ui SET front = ?, front_source = ?, front_since = ? WHERE id = 1`,
			front, string(source), stamp(at))
		return err
	})
	switch {
	case errors.Is(err, errNoChange) && !mine:
		return false, fmt.Errorf("store: set the TUI's front state: pid %d: %w", pid, ErrNotFound)
	case errors.Is(err, errNoChange):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: set the TUI's front state: %w", err)
	}
	return true, nil
}

// SetFocusReporting records whether pid's TUI's terminal reports focus,
// and reports whether that changed the record. It fails with ErrNotFound
// when the record is not pid's, or there is none.
func (s *Store) SetFocusReporting(ctx context.Context, pid int, r FocusReporting) (bool, error) {
	switch r {
	case FocusReportingUnknown, FocusReportingYes, FocusReportingNo:
	default:
		return false, fmt.Errorf("store: focus reporting %q is not unknown, yes or no", r)
	}
	var mine bool
	err := s.write(ctx, func(tx *sql.Tx) error {
		var was string
		err := tx.QueryRowContext(ctx, `SELECT focus_reporting FROM ui WHERE id = 1 AND pid = ?`, pid).Scan(&was)
		if errors.Is(err, sql.ErrNoRows) {
			return errNoChange
		}
		if err != nil {
			return err
		}
		mine = true
		if FocusReporting(was) == r {
			return errNoChange
		}
		_, err = tx.ExecContext(ctx, `UPDATE ui SET focus_reporting = ? WHERE id = 1`, string(r))
		return err
	})
	switch {
	case errors.Is(err, errNoChange) && !mine:
		return false, fmt.Errorf("store: record the TUI's focus reporting: pid %d: %w", pid, ErrNotFound)
	case errors.Is(err, errNoChange):
		return false, nil
	case err != nil:
		return false, fmt.Errorf("store: record the TUI's focus reporting: %w", err)
	}
	return true, nil
}

// changedOne turns an update's result into errNoChange when it touched no
// row.
func changedOne(res sql.Result, err error) error {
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
}

// ClearUI removes the TUI's record if it is still pid's, as the TUI does when
// it quits, and reports whether it did. A newer TUI's record is left alone.
func (s *Store) ClearUI(ctx context.Context, pid int) (bool, error) {
	err := s.write(ctx, func(tx *sql.Tx) error {
		return changedOne(tx.ExecContext(ctx, `DELETE FROM ui WHERE id = 1 AND pid = ?`, pid))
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
		u           UI
		hb, since   sql.NullInt64
		rep, source string
	)
	err := s.db.QueryRowContext(ctx, `SELECT pid, heartbeat, term_program, term_bundle_id, tty, iterm_session,
			tmux_tmpdir, focus_reporting, front, front_source, front_since FROM ui WHERE id = 1`).
		Scan(&u.PID, &hb, &u.TermProgram, &u.TermBundleID, &u.TTY, &u.ITermSession, &u.TmuxTmpDir, &rep, &u.Front, &source, &since)
	if errors.Is(err, sql.ErrNoRows) {
		return UI{}, fmt.Errorf("store: the TUI's record: %w", ErrNotFound)
	}
	if err != nil {
		return UI{}, fmt.Errorf("store: the TUI's record: %w", err)
	}
	u.Heartbeat, u.FrontSince = unstamp(hb), unstamp(since)
	u.FocusReporting, u.FrontSource = FocusReporting(rep), FrontSource(source)
	return u, nil
}
