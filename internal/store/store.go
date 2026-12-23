// Package store keeps Focus's state in one SQLite database, focus.db, in
// write-ahead mode (plan.md, Data and state; Key decision K10).
//
// Processes talk only through this database: short-lived `focus hook`
// processes and the TUI write to it at the same time, and the TUI notices
// their writes by polling the change counter (Changes) four times a second.
// So every write is one short transaction that also bumps the counter, and a
// write that changes nothing rolls back and leaves the counter alone. The one
// exception is an outside session's row, whose writes bump it only when they
// change something the developer sees (UpsertOutside).
//
// The driver is modernc.org/sqlite, which is pure Go: building Focus needs no
// cgo.
package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	_ "modernc.org/sqlite" // registers the "sqlite" driver
)

// BusyTimeout is how long a statement waits for another connection's write
// lock before it fails with SQLITE_BUSY. Writes are short, so a wait this
// long means something is stuck.
const BusyTimeout = 10 * time.Second

// ErrNotFound means the row asked for does not exist.
var ErrNotFound = errors.New("store: not found")

// ErrTooNew means the database was written by a newer Focus, whose schema
// this binary does not know. Open refuses it rather than risk damaging it.
var ErrTooNew = errors.New("store: database is from a newer version of Focus")

// ErrStale means the row already holds something newer than what the caller
// asked to record, so nothing was written.
var ErrStale = errors.New("store: a newer state is recorded")

// errNoChange makes write roll back without bumping the counter. Methods turn
// it into their own result (false, or ErrNotFound) before returning.
var errNoChange = errors.New("store: nothing changed")

// Store is an open focus.db. Its methods are safe for concurrent use, and
// several Stores, in one process or many, may have the same file open.
type Store struct {
	db  *sql.DB
	now func() time.Time
	// busy is how long a statement waits for another connection's lock.
	busy time.Duration
	// betweenReads, when set, runs inside a read transaction between its
	// statements. Only tests set it, to commit a write at that point and
	// show the reader's snapshot does not see it.
	betweenReads func()
}

// Open opens the database at path, creating it and its directory if needed,
// and applies any migrations it lacks. It refuses, with ErrTooNew, a database
// whose schema version is newer than this binary knows.
func Open(ctx context.Context, path string) (*Store, error) {
	return OpenWaiting(ctx, path, BusyTimeout)
}

// OpenWaiting is Open for a caller that can't wait BusyTimeout for a lock:
// each statement waits at most busy.
func OpenWaiting(ctx context.Context, path string, busy time.Duration) (*Store, error) {
	// The driver reads everything after a '?' as connection options.
	if strings.ContainsRune(path, '?') {
		return nil, fmt.Errorf("store: database path %q must not contain '?'", path)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return nil, fmt.Errorf("store: create the database directory: %w", err)
	}
	// busy_timeout and foreign_keys are per connection, so they go in the DSN
	// and apply to every connection in the pool. _txlock=immediate makes every
	// transaction take the write lock when it begins: a deferred transaction
	// that reads and then writes can fail with SQLITE_BUSY at once, without
	// waiting, when another connection wrote in between.
	dsn := fmt.Sprintf("%s?_busy_timeout=%d&_foreign_keys=1&_txlock=immediate", path, busy.Milliseconds())
	db, err := sql.Open("sqlite", dsn)
	if err != nil {
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	s := &Store{db: db, now: time.Now, busy: busy}
	if err := s.migrate(ctx); err != nil {
		db.Close()
		return nil, fmt.Errorf("store: open %s: %w", path, err)
	}
	return s, nil
}

// Close closes the database.
func (s *Store) Close() error {
	return s.db.Close()
}

// Changes returns the change counter, which every write the developer can see
// bumps by exactly one in the same transaction. It is one indexed read, cheap enough to poll four
// times a second; when it differs from the last value seen, something changed.
func (s *Store) Changes(ctx context.Context) (int64, error) {
	var n int64
	err := s.db.QueryRowContext(ctx, `SELECT n FROM changes WHERE id = 1`).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("store: read the change counter: %w", err)
	}
	return n, nil
}

// write runs fn in one transaction, which holds the write lock from its start,
// and bumps the change counter in the same transaction. If fn fails, nothing
// is written and the counter stays; errNoChange is how fn says it found
// nothing to change.
func (s *Store) write(ctx context.Context, fn func(tx *sql.Tx) error) error {
	return s.writeSeen(ctx, func(tx *sql.Tx) (bool, error) { return true, fn(tx) })
}

// writeSeen is write for a change the developer may not see: fn reports
// whether they do, and the change counter is bumped only then.
func (s *Store) writeSeen(ctx context.Context, fn func(tx *sql.Tx) (seen bool, err error)) error {
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("store: begin: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	seen, err := fn(tx)
	if err != nil {
		return err
	}
	if seen {
		if _, err := tx.ExecContext(ctx, `UPDATE changes SET n = n + 1 WHERE id = 1`); err != nil {
			return fmt.Errorf("store: bump the change counter: %w", err)
		}
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: commit: %w", err)
	}
	return nil
}

// read runs fn in one read transaction, so all of fn's statements see one
// snapshot of the database. A write that commits while fn runs is not seen,
// so a reader gets everything from before that write and nothing from after
// it. fn must not write.
//
// The driver begins a read-only transaction with a plain, deferred BEGIN, and
// leaves out the _txlock=immediate that write uses. So read takes no write
// lock and never waits for writers. In WAL mode, writers don't wait for it
// either: they commit to the log while it keeps reading its snapshot.
func (s *Store) read(ctx context.Context, fn func(tx *sql.Tx) error) error {
	tx, err := s.db.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return fmt.Errorf("store: begin a read: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	if err := fn(tx); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("store: end a read: %w", err)
	}
	return nil
}

// stamp is a time as stored: Unix nanoseconds, or NULL for the zero time.
func stamp(t time.Time) any {
	if t.IsZero() {
		return nil
	}
	return t.UnixNano()
}

// unstamp turns a stored time back into a time.Time, in UTC.
func unstamp(n sql.NullInt64) time.Time {
	if !n.Valid {
		return time.Time{}
	}
	return time.Unix(0, n.Int64).UTC()
}

// nullString stores "" as NULL, for nullable text columns.
func nullString(v string) any {
	if v == "" {
		return nil
	}
	return v
}

// orNow returns t, or the store's current time if t is zero.
func (s *Store) orNow(t time.Time) time.Time {
	if t.IsZero() {
		return s.now()
	}
	return t
}
