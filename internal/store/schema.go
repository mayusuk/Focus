package store

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
)

// migrations is the schema's history: migrations[i] takes the database from
// version i to version i+1, and PRAGMA user_version records how many have
// run. Append to it; never edit or reorder a migration that has shipped.
//
// Times are INTEGER Unix nanoseconds, NULL when unset. Flags are INTEGER 0 or
// 1. JSON is stored as TEXT.
var migrations = []string{
	// 1: the Phase 1 schema (plan.md, Data and state).
	`
CREATE TABLE changes (
	id INTEGER PRIMARY KEY CHECK (id = 1),
	n  INTEGER NOT NULL
);
INSERT INTO changes (id, n) VALUES (1, 0);

CREATE TABLE sessions (
	id                 TEXT PRIMARY KEY,
	project            TEXT NOT NULL,
	repo_path          TEXT NOT NULL DEFAULT '',
	repo               TEXT NOT NULL DEFAULT '',
	ticket_number      INTEGER NOT NULL DEFAULT 0,
	ticket_title       TEXT NOT NULL DEFAULT '',
	group_id           TEXT,
	agent              TEXT NOT NULL DEFAULT '',
	model              TEXT NOT NULL DEFAULT '',
	agent_session_id   TEXT NOT NULL DEFAULT '',
	origin             TEXT NOT NULL DEFAULT 'focus',
	host               TEXT NOT NULL DEFAULT '',
	tmux_target        TEXT NOT NULL DEFAULT '',
	worktree_path      TEXT NOT NULL DEFAULT '',
	branch             TEXT NOT NULL DEFAULT '',
	base_branch        TEXT NOT NULL DEFAULT '',
	state              TEXT NOT NULL DEFAULT '',
	reason             TEXT NOT NULL DEFAULT '',
	last_output        TEXT NOT NULL DEFAULT '',
	summary            TEXT NOT NULL DEFAULT '',
	prompt_at          INTEGER,
	prompt_pushed_head TEXT NOT NULL DEFAULT '',
	prompt_local_head  TEXT NOT NULL DEFAULT '',
	pr_number          INTEGER NOT NULL DEFAULT 0,
	pr_url             TEXT NOT NULL DEFAULT '',
	stopped            INTEGER NOT NULL DEFAULT 0,
	done               INTEGER NOT NULL DEFAULT 0,
	archived           INTEGER NOT NULL DEFAULT 0,
	created            INTEGER NOT NULL,
	updated            INTEGER NOT NULL
);
CREATE INDEX sessions_by_project ON sessions (project, archived, created);

CREATE TABLE events (
	id      INTEGER PRIMARY KEY AUTOINCREMENT,
	session TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
	time    INTEGER NOT NULL,
	source  TEXT NOT NULL,
	kind    TEXT NOT NULL,
	details TEXT NOT NULL DEFAULT '{}'
);
CREATE INDEX events_by_session ON events (session, time);

CREATE TABLE tickets (
	project    TEXT NOT NULL,
	repo       TEXT NOT NULL,
	number     INTEGER NOT NULL,
	title      TEXT NOT NULL DEFAULT '',
	body       TEXT NOT NULL DEFAULT '',
	author     TEXT NOT NULL DEFAULT '',
	labels     TEXT NOT NULL DEFAULT '[]',
	assignees  TEXT NOT NULL DEFAULT '[]',
	state      TEXT NOT NULL DEFAULT '',
	url        TEXT NOT NULL DEFAULT '',
	created    INTEGER,
	position   INTEGER NOT NULL,
	fetched_at INTEGER NOT NULL,
	error      TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (project, repo, number)
);

-- One row per project: when its tickets were last fetched, and the last
-- failure since then. It records a failure even for a project with no cached
-- tickets yet, which the tickets table alone could not.
CREATE TABLE ticket_refreshes (
	project    TEXT PRIMARY KEY,
	fetched_at INTEGER,
	failed_at  INTEGER,
	error      TEXT NOT NULL DEFAULT ''
);

CREATE TABLE pull_requests (
	repo         TEXT NOT NULL,
	branch       TEXT NOT NULL,
	number       INTEGER NOT NULL DEFAULT 0,
	url          TEXT NOT NULL DEFAULT '',
	state        TEXT NOT NULL DEFAULT '',
	head_sha     TEXT NOT NULL DEFAULT '',
	merged       INTEGER NOT NULL DEFAULT 0,
	checks       TEXT NOT NULL DEFAULT 'null',
	review_state TEXT NOT NULL DEFAULT '',
	fetched_at   INTEGER,
	failed_at    INTEGER,
	error        TEXT NOT NULL DEFAULT '',
	PRIMARY KEY (repo, branch)
);

CREATE TABLE requests (
	id          TEXT PRIMARY KEY,
	session     TEXT NOT NULL REFERENCES sessions (id) ON DELETE CASCADE,
	kind        TEXT NOT NULL,
	payload     TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	held_at     INTEGER NOT NULL,
	answered_at INTEGER
);
CREATE INDEX requests_by_session ON requests (session, status, held_at);

-- At most one row: the running TUI. Phase 2 adds the fields FINDINGS
-- change 3 lists.
CREATE TABLE ui (
	id        INTEGER PRIMARY KEY CHECK (id = 1),
	pid       INTEGER NOT NULL,
	heartbeat INTEGER NOT NULL,
	front     INTEGER NOT NULL DEFAULT 0
);

-- Empty until Phase 4 (plan.md K13), created now so it needs no reshaping.
CREATE TABLE outside_sessions (
	agent            TEXT NOT NULL,
	agent_session_id TEXT NOT NULL,
	folder           TEXT NOT NULL DEFAULT '',
	terminal         TEXT NOT NULL DEFAULT '',
	pid              INTEGER NOT NULL DEFAULT 0,
	state            TEXT NOT NULL DEFAULT '',
	reason           TEXT NOT NULL DEFAULT '',
	summary          TEXT NOT NULL DEFAULT '',
	ticket_project   TEXT NOT NULL DEFAULT '',
	ticket_repo      TEXT NOT NULL DEFAULT '',
	ticket_number    INTEGER NOT NULL DEFAULT 0,
	created          INTEGER NOT NULL,
	updated          INTEGER NOT NULL,
	PRIMARY KEY (agent, agent_session_id)
);
`,
	// 2: what a Blocked or Failed session waits on, and the session's finish
	// signal, which focus hook checks without reading config.toml.
	`
ALTER TABLE sessions ADD COLUMN waiting TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN finish TEXT NOT NULL DEFAULT '';
`,
	// 3: tickets kept only so a session's row can show its ticket's state,
	// such as one closed after dispatch. They are not in the tracker's open
	// list, so they are never in the backlog.
	`
ALTER TABLE tickets ADD COLUMN off_list INTEGER NOT NULL DEFAULT 0;
`,
	// 4: when a session's state last changed, for the wait time a Blocked
	// or Failed row shows and the order inside a state; and whether a pull
	// request is a draft, which its session's row shows.
	`
ALTER TABLE sessions ADD COLUMN state_since INTEGER;
ALTER TABLE pull_requests ADD COLUMN draft INTEGER NOT NULL DEFAULT 0;
`,
	// 5: the repo of a session's ticket, which differs from repo (where its
	// worktree and pull request are) when the developer picks another repo
	// at dispatch. Empty means repo, as for sessions stored before it.
	`
ALTER TABLE sessions ADD COLUMN ticket_repo TEXT NOT NULL DEFAULT '';
`,
	// 6: the running TUI's terminal, and where its front state came from
	// (FINDINGS change 3): the terminal app and its bundle ID, the TUI's
	// tty, iTerm2's session UUID, whether the terminal reports focus, and
	// the source and time of the last change to front.
	`
ALTER TABLE ui ADD COLUMN term_program TEXT NOT NULL DEFAULT '';
ALTER TABLE ui ADD COLUMN term_bundle_id TEXT NOT NULL DEFAULT '';
ALTER TABLE ui ADD COLUMN tty TEXT NOT NULL DEFAULT '';
ALTER TABLE ui ADD COLUMN iterm_session TEXT NOT NULL DEFAULT '';
ALTER TABLE ui ADD COLUMN focus_reporting TEXT NOT NULL DEFAULT 'unknown';
ALTER TABLE ui ADD COLUMN front_source TEXT NOT NULL DEFAULT '';
ALTER TABLE ui ADD COLUMN front_since INTEGER;
`,
	// 7: requests to the running TUI from focus open, which belong to no
	// session row: the session clicked may be gone, and the request must
	// outlive it to say so. SQLite can't drop a NOT NULL, so the table is
	// made again.
	`
CREATE TABLE requests_7 (
	id          TEXT PRIMARY KEY,
	session     TEXT REFERENCES sessions (id) ON DELETE CASCADE,
	kind        TEXT NOT NULL,
	payload     TEXT NOT NULL DEFAULT '',
	status      TEXT NOT NULL,
	note        TEXT NOT NULL DEFAULT '',
	held_at     INTEGER NOT NULL,
	answered_at INTEGER
);
INSERT INTO requests_7 (id, session, kind, payload, status, note, held_at, answered_at)
	SELECT id, session, kind, payload, status, note, held_at, answered_at FROM requests;
DROP TABLE requests;
ALTER TABLE requests_7 RENAME TO requests;
CREATE INDEX requests_by_session ON requests (session, status, held_at);
`,
	// 8: the running TUI's $TMUX_TMPDIR, the folder its tmux server's socket
	// is under, for focus open, which a click runs without the developer's
	// environment.
	`
ALTER TABLE ui ADD COLUMN tmux_tmpdir TEXT NOT NULL DEFAULT '';
`,
	// 9: notifications (Phase 2 plan decisions 6 and 7): which wait a
	// Blocked or Failed session is in, the last wait of it that was dealt
	// with and when, and the group of sessions the last notification is
	// about, in at most one row. A session that waits already gets a key
	// that counts as dealt with and names the requests it holds, as
	// internal/core's wait does, so the update notifies about none of them
	// but a request held later still notifies. The json() keeps the requests
	// an array: a subquery's result may lose its JSON subtype, and json_object
	// then stores it as a string.
	`
ALTER TABLE sessions ADD COLUMN wait_key TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN notified_key TEXT NOT NULL DEFAULT '';
ALTER TABLE sessions ADD COLUMN notified_at INTEGER;
CREATE TABLE notify_group (
	id      INTEGER PRIMARY KEY CHECK (id = 1),
	started INTEGER NOT NULL,
	posted  INTEGER NOT NULL,
	seq     INTEGER NOT NULL,
	members TEXT NOT NULL
);
UPDATE sessions SET wait_key = json_object('state', state, 'reason', reason, 'at', 0, 'requests',
	json((SELECT json_group_array(id) FROM requests
		WHERE session = sessions.id AND kind = 'permission' AND status = 'held')))
	WHERE state IN ('blocked', 'failed');
UPDATE sessions SET notified_key = wait_key;
`,
	// 10: sessions a workflow starts (Phase 4 plan decisions 13 and 15): the
	// workflow's name, and the tickets that were ever dispatched, which outlive
	// their sessions, starting with the tickets of the sessions there are.
	// GitHub's repo names compare without letter case.
	`
ALTER TABLE sessions ADD COLUMN workflow TEXT NOT NULL DEFAULT '';
CREATE TABLE taken_tickets (
	project  TEXT NOT NULL,
	repo     TEXT NOT NULL COLLATE NOCASE,
	number   INTEGER NOT NULL,
	taken_at INTEGER NOT NULL,
	PRIMARY KEY (project, repo, number)
);
INSERT OR IGNORE INTO taken_tickets (project, repo, number, taken_at)
	SELECT project, COALESCE(NULLIF(ticket_repo, ''), repo), ticket_number, created FROM sessions
	WHERE ticket_number > 0 ORDER BY created;
`,
	// 11: what focus hook records of a session started outside Focus (Phase 4
	// plan decisions 6 and 10): when its agent's process started, which with
	// pid names one process; the terminal, whose app the terminal column names;
	// where in git the folder is; what the session waits on, its latest
	// output, and when its state last changed; and the few events its state is
	// worked out from, which hold no more than the row shows.
	`
ALTER TABLE outside_sessions ADD COLUMN pid_started INTEGER;
ALTER TABLE outside_sessions ADD COLUMN term_bundle_id TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN tty TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN iterm_session TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN worktree_path TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN checkout_path TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN branch TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN waiting TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN last_output TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN state_since INTEGER;
ALTER TABLE outside_sessions ADD COLUMN events TEXT NOT NULL DEFAULT '';
`,
	// 12: the project an outside session is in, which Focus works out from the
	// config while it is open, since neither focus status nor the hook reads
	// that. Empty means none, or not worked out yet.
	`
ALTER TABLE outside_sessions ADD COLUMN project TEXT NOT NULL DEFAULT '';
`,
	// 13: whether git couldn't be read in an outside session's folder, which
	// leaves the same empty paths as a folder outside git (Phase 4 plan
	// decision 26).
	`
ALTER TABLE outside_sessions ADD COLUMN place_unread INTEGER NOT NULL DEFAULT 0;
`,
	// 14: the wait an outside session is in and the last one dealt with, as
	// migration 9 has them for sessions. A wait from before it counts as dealt
	// with, so an update doesn't notify about old ones.
	`
ALTER TABLE outside_sessions ADD COLUMN wait_key TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN notified_key TEXT NOT NULL DEFAULT '';
ALTER TABLE outside_sessions ADD COLUMN notified_at INTEGER;
UPDATE outside_sessions SET wait_key = json_object('state', state, 'reason', reason, 'at', 0, 'requests',
	json(CASE WHEN json_extract(NULLIF(waiting, ''), '$.request_id') IS NULL THEN '[]'
		ELSE json_array(json_extract(waiting, '$.request_id')) END))
	WHERE state = 'blocked';
UPDATE outside_sessions SET notified_key = wait_key;
`,
}

// SchemaVersion is the schema version this binary writes.
func SchemaVersion() int { return len(migrations) }

// tooNew is the error for a database at version v, newer than this binary.
func tooNew(v int) error {
	return fmt.Errorf("%w: its schema is version %d, and this focus knows only up to %d; update focus", ErrTooNew, v, len(migrations))
}

// migrate refuses a database newer than this binary, turns on write-ahead
// mode, and applies the migrations it lacks in one transaction, so a
// half-migrated database is never seen. Several processes may open a new
// database at once: the transaction holds the write lock, so only the first
// applies the migrations and the others find them done.
func (s *Store) migrate(ctx context.Context) error {
	// Check before anything is written, so a newer database is left as it is.
	v, err := s.userVersion(ctx)
	if err != nil {
		return err
	}
	if v > len(migrations) {
		return tooNew(v)
	}

	if err := s.useWAL(ctx); err != nil {
		return err
	}

	if v == len(migrations) {
		return nil
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin migration: %w", err)
	}
	defer tx.Rollback() //nolint:errcheck // a no-op after Commit
	// Read again under the write lock: another process may have migrated.
	if err := tx.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return fmt.Errorf("read the schema version: %w", err)
	}
	if v > len(migrations) {
		return tooNew(v)
	}
	for i := v; i < len(migrations); i++ {
		if _, err := tx.ExecContext(ctx, migrations[i]); err != nil {
			return fmt.Errorf("migration %d: %w", i+1, err)
		}
	}
	// PRAGMA takes no bound parameters; the value is an int we control.
	if _, err := tx.ExecContext(ctx, fmt.Sprintf(`PRAGMA user_version = %d`, len(migrations))); err != nil {
		return fmt.Errorf("record the schema version: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit migration: %w", err)
	}
	return nil
}

// useWAL puts the database in write-ahead mode. The mode is kept in the
// file, so once set it covers every connection, in this process and others.
//
// Switching a new database's mode needs an exclusive lock, and SQLite fails
// that at once with SQLITE_BUSY, without waiting out the busy timeout, when
// another process is opening the same new file. So useWAL retries until the
// busy timeout has passed.
func (s *Store) useWAL(ctx context.Context) error {
	deadline := time.Now().Add(s.busy)
	for {
		var mode string
		err := s.db.QueryRowContext(ctx, `PRAGMA journal_mode = WAL`).Scan(&mode)
		if err == nil {
			if !strings.EqualFold(mode, "wal") {
				return fmt.Errorf("turn on write-ahead mode: journal mode is still %q", mode)
			}
			return nil
		}
		if !isBusy(err) || time.Now().After(deadline) {
			return fmt.Errorf("turn on write-ahead mode: %w", err)
		}
		select {
		case <-ctx.Done():
			return fmt.Errorf("turn on write-ahead mode: %w", ctx.Err())
		case <-time.After(5 * time.Millisecond):
		}
	}
}

// isBusy reports whether err is SQLite's SQLITE_BUSY or SQLITE_LOCKED, with
// any extended code.
func isBusy(err error) bool {
	var e *sqlite.Error
	if !errors.As(err, &e) {
		return false
	}
	switch e.Code() & 0xff {
	case sqlite3.SQLITE_BUSY, sqlite3.SQLITE_LOCKED:
		return true
	}
	return false
}

// userVersion reads PRAGMA user_version, the number of migrations applied.
func (s *Store) userVersion(ctx context.Context) (int, error) {
	var v int
	if err := s.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&v); err != nil {
		return 0, fmt.Errorf("read the schema version: %w", err)
	}
	return v, nil
}
