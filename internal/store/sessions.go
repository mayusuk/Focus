package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"time"
)

// Session is one agent session Focus started, a row of the sessions table.
type Session struct {
	// ID is Focus's own ID for the session, which the agent also sees as
	// FOCUS_SESSION.
	ID      string
	Project string
	// RepoPath is the main checkout's path; Repo is its "owner/name".
	RepoPath string
	Repo     string
	// TicketRepo is the "owner/name" of the session's ticket, which is not
	// Repo when the developer picked another repo at dispatch. Empty means
	// Repo; TicketRepoName says which.
	TicketRepo   string
	TicketNumber int
	TicketTitle  string
	// GroupID links the sessions one dispatch started in several repos. Empty
	// for a session of its own.
	GroupID string
	Agent   string
	Model   string
	// AgentSessionID is the agent's own ID for the session.
	AgentSessionID string
	// Origin is who started the session: the developer (OriginFocus) or a
	// workflow (OriginWorkflow). Ours tests for either.
	Origin string
	// Workflow is the name of the workflow that started the session, whose
	// limit it counts toward. Empty for any other origin.
	Workflow   string
	Host       string
	TmuxTarget string
	// WorktreePath is empty once the session was cleaned up. Branch then still
	// names the branch, so the session's pull request is found.
	WorktreePath string
	Branch       string
	BaseBranch   string
	// State and Reason are what the rule function last decided (plan.md K14).
	State  string
	Reason string
	// StateSince is when State last changed: the store sets it on any write
	// that changes State, unless the write sets it too. A Blocked or Failed
	// row's wait time counts from it. Zero for a session stored before it
	// was kept.
	StateSince time.Time
	// Waiting is what a Blocked or Failed session waits on, as JSON that
	// internal/core writes and reads; empty for any other state.
	Waiting json.RawMessage
	// WaitKey names the wait a Blocked or Failed session is in, as
	// internal/core made it when the wait began (or migration 9, for a wait
	// from before it); empty for any other state.
	// NotifiedKey is the last wait dealt with, by a notification or because
	// the developer saw it with Focus in front, and NotifiedAt when. A wait
	// whose key is not NotifiedKey still has to be (StartNotification).
	WaitKey     string
	NotifiedKey string
	NotifiedAt  time.Time
	LastOutput  string
	Summary     string
	// Finish is the finish signal of the session's workflow (pr, push or
	// done), copied at dispatch so focus hook needn't read the config. Empty
	// means pr, the default.
	Finish string
	// PromptMark is taken whenever a prompt goes in; finish signals compare
	// against it (plan.md K15).
	PromptMark PromptMark
	PRNumber   int
	PRURL      string
	Stopped    bool
	Done       bool
	// Archived puts the session out of every list and count but
	// ArchivedSessions, until the developer brings it back (US13.6, FR-047).
	Archived bool
	Created  time.Time
	Updated  time.Time
}

// PromptMark is the time of the latest prompt and the branch's heads then.
type PromptMark struct {
	At         time.Time
	PushedHead string
	LocalHead  string
}

// TicketRepoName is the "owner/name" of the session's ticket: TicketRepo,
// or Repo when it is empty. Session and ticket together name the ticket
// (FR-010); Repo alone may name another repo's ticket of that number.
func (ss Session) TicketRepoName() string {
	if ss.TicketRepo != "" {
		return ss.TicketRepo
	}
	return ss.Repo
}

// The origins of the sessions Focus runs.
const (
	// OriginFocus is a session the developer dispatched.
	OriginFocus = "focus"
	// OriginWorkflow is a session a project's workflow started (FR-035).
	OriginWorkflow = "workflow"
)

// Ours reports whether Focus started the session, for the developer or for a
// workflow, and not someone outside Focus. Both kinds are steered, resumed,
// archived, removed and notified about alike (US14.1).
func (ss Session) Ours() bool {
	return ss.Origin == OriginFocus || ss.Origin == OriginWorkflow
}

const sessionColumns = `id, project, repo_path, repo, ticket_number, ticket_title, group_id,
	agent, model, agent_session_id, origin, host, tmux_target, worktree_path, branch, base_branch,
	state, reason, waiting, last_output, summary, finish, prompt_at, prompt_pushed_head, prompt_local_head,
	pr_number, pr_url, stopped, done, archived, created, updated, state_since, ticket_repo,
	wait_key, notified_key, notified_at, workflow`

// values returns the session's fields in sessionColumns order.
func (ss *Session) values() []any {
	return []any{
		ss.ID, ss.Project, ss.RepoPath, ss.Repo, ss.TicketNumber, ss.TicketTitle, nullString(ss.GroupID),
		ss.Agent, ss.Model, ss.AgentSessionID, ss.Origin, ss.Host, ss.TmuxTarget, ss.WorktreePath, ss.Branch, ss.BaseBranch,
		ss.State, ss.Reason, string(ss.Waiting), ss.LastOutput, ss.Summary, ss.Finish, stamp(ss.PromptMark.At), ss.PromptMark.PushedHead, ss.PromptMark.LocalHead,
		ss.PRNumber, ss.PRURL, ss.Stopped, ss.Done, ss.Archived, stamp(ss.Created), stamp(ss.Updated), stamp(ss.StateSince),
		ss.TicketRepo, ss.WaitKey, ss.NotifiedKey, stamp(ss.NotifiedAt), ss.Workflow,
	}
}

type scanner interface{ Scan(dest ...any) error }

func scanSession(row scanner) (Session, error) {
	var (
		ss                       Session
		group                    sql.NullString
		waiting                  string
		promptAt, created, updat sql.NullInt64
		since, notified          sql.NullInt64
	)
	err := row.Scan(
		&ss.ID, &ss.Project, &ss.RepoPath, &ss.Repo, &ss.TicketNumber, &ss.TicketTitle, &group,
		&ss.Agent, &ss.Model, &ss.AgentSessionID, &ss.Origin, &ss.Host, &ss.TmuxTarget, &ss.WorktreePath, &ss.Branch, &ss.BaseBranch,
		&ss.State, &ss.Reason, &waiting, &ss.LastOutput, &ss.Summary, &ss.Finish, &promptAt, &ss.PromptMark.PushedHead, &ss.PromptMark.LocalHead,
		&ss.PRNumber, &ss.PRURL, &ss.Stopped, &ss.Done, &ss.Archived, &created, &updat, &since,
		&ss.TicketRepo, &ss.WaitKey, &ss.NotifiedKey, &notified, &ss.Workflow,
	)
	if err != nil {
		return Session{}, err
	}
	ss.GroupID = group.String
	if waiting != "" {
		ss.Waiting = json.RawMessage(waiting)
	}
	ss.PromptMark.At = unstamp(promptAt)
	ss.Created = unstamp(created)
	ss.Updated = unstamp(updat)
	ss.StateSince = unstamp(since)
	ss.NotifiedAt = unstamp(notified)
	return ss, nil
}

// InsertSession adds a new session and returns it as stored. Origin defaults
// to "focus", Created and Updated to now, and StateSince to Created when the
// session has a state.
func (s *Store) InsertSession(ctx context.Context, ss Session) (Session, error) {
	if ss.ID == "" || ss.Project == "" {
		return Session{}, errors.New("store: a session needs an ID and a project")
	}
	if ss.Origin == "" {
		ss.Origin = OriginFocus
	}
	ss.Created = s.orNow(ss.Created)
	if ss.Updated.IsZero() {
		ss.Updated = ss.Created
	}
	if ss.StateSince.IsZero() && ss.State != "" {
		ss.StateSince = ss.Created
	}
	if err := checkWaiting(ss); err != nil {
		return Session{}, err
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?,?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			ss.values()...)
		return err
	})
	if err != nil {
		return Session{}, fmt.Errorf("store: insert session %s: %w", ss.ID, err)
	}
	return ss, nil
}

// UpdateSession changes session id with change, which gets the stored row and
// edits it in place, and returns the session as stored. The read and the write
// are one transaction holding the write lock, so two processes updating one
// session never lose each other's changes. The ID and Created can't change;
// Updated is set to now, and StateSince too when State changes. If change
// returns an error, nothing is written and UpdateSession returns that error.
func (s *Store) UpdateSession(ctx context.Context, id string, change func(*Session) error) (Session, error) {
	return s.updateSession(ctx, id, func(_ *sql.Tx, ss *Session) error { return change(ss) })
}

// updateSession is UpdateSession, with the transaction passed to change.
func (s *Store) updateSession(ctx context.Context, id string, change func(tx *sql.Tx, ss *Session) error) (Session, error) {
	var out Session
	err := s.write(ctx, func(tx *sql.Tx) error {
		ss, err := scanSession(tx.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		before := ss
		if err := change(tx, &ss); err != nil {
			return err
		}
		ss.ID, ss.Created, ss.Updated = id, before.Created, s.now()
		ss.StateSince = s.stateSince(before, ss, ss.Updated)
		if err := checkWaiting(ss); err != nil {
			return err
		}
		out = ss
		return updateRow(ctx, tx, ss)
	})
	if err != nil {
		return Session{}, fmt.Errorf("store: update session %s: %w", id, err)
	}
	return out, nil
}

// updateRow writes every column of ss but its ID over the row with its ID.
func updateRow(ctx context.Context, tx *sql.Tx, ss Session) error {
	vals := ss.values()
	_, err := tx.ExecContext(ctx, `UPDATE sessions SET
		project = ?, repo_path = ?, repo = ?, ticket_number = ?, ticket_title = ?, group_id = ?,
		agent = ?, model = ?, agent_session_id = ?, origin = ?, host = ?, tmux_target = ?, worktree_path = ?, branch = ?, base_branch = ?,
		state = ?, reason = ?, waiting = ?, last_output = ?, summary = ?, finish = ?, prompt_at = ?, prompt_pushed_head = ?, prompt_local_head = ?,
		pr_number = ?, pr_url = ?, stopped = ?, done = ?, archived = ?, created = ?, updated = ?, state_since = ?,
		ticket_repo = ?, wait_key = ?, notified_key = ?, notified_at = ?, workflow = ?
		WHERE id = ?`, append(vals[1:], ss.ID)...)
	return err
}

// Reader reads inside UpdateSessionReading's transaction, so what a change
// is worked out from is what it is written over.
type Reader struct {
	ctx context.Context
	tx  *sql.Tx
}

// EventsSince is Store.EventsSince, read in the transaction.
func (r Reader) EventsSince(session string, since time.Time) ([]Event, error) {
	return eventsSince(r.ctx, r.tx, session, since)
}

// GetPR is Store.GetPR, read in the transaction.
func (r Reader) GetPR(repo, branch string) (PullRequest, error) {
	return getPR(r.ctx, r.tx, repo, branch)
}

// UpdateSessionReading is UpdateSession for a change worked out from other
// rows, such as a session's state from its events: change gets a Reader on
// the same transaction, which holds the write lock, so no event appended
// between the read and the write is lost under an older state. When change
// leaves the session as it was, nothing is written, the change counter stays
// and changed is false.
func (s *Store) UpdateSessionReading(ctx context.Context, id string, change func(r Reader, ss *Session) error) (out Session, changed bool, err error) {
	err = s.write(ctx, func(tx *sql.Tx) error {
		ss, err := scanSession(tx.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		before := ss
		before.Waiting = bytes.Clone(ss.Waiting)
		if err := change(Reader{ctx: ctx, tx: tx}, &ss); err != nil {
			return err
		}
		ss.ID, ss.Created, ss.Updated = id, before.Created, before.Updated
		if reflect.DeepEqual(ss, before) {
			out = before
			return errNoChange
		}
		if err := checkWaiting(ss); err != nil {
			return err
		}
		ss.Updated = s.now()
		ss.StateSince = s.stateSince(before, ss, ss.Updated)
		if err := updateRow(ctx, tx, ss); err != nil {
			return err
		}
		out, changed = ss, true
		return nil
	})
	if errors.Is(err, errNoChange) {
		return out, false, nil
	}
	if err != nil {
		return Session{}, false, fmt.Errorf("store: update session %s: %w", id, err)
	}
	return out, true, nil
}

// Writer is a Reader that also writes, for UpdateSessionWriting. Its reads
// see what it wrote.
type Writer struct {
	Reader
	now func() time.Time
}

// AppendEvent is Store.AppendEvent in the transaction.
func (w Writer) AppendEvent(e Event) error {
	if err := checkEvent(e); err != nil {
		return err
	}
	if e.Time.IsZero() {
		e.Time = w.now()
	}
	if _, err := insertEvent(w.ctx, w.tx, e); err != nil {
		return fmt.Errorf("store: append %s event to session %s: %w", e.Kind, e.Session, err)
	}
	return nil
}

// ReleaseHeld is Store.ReleaseHeld in the transaction.
func (w Writer) ReleaseHeld(session, kind string, at time.Time) ([]string, error) {
	if at.IsZero() {
		at = w.now()
	}
	return releaseHeld(w.ctx, w.tx, session, kind, at)
}

// UpdateSessionWriting is UpdateSession for a change that also appends
// events or releases requests, and depends on what the session is now: all of
// it is one transaction holding the write lock. So of two processes that
// both try a change only one state allows, such as a resume, the second sees
// what the first wrote. If change returns an error, nothing is written, its
// events included, and UpdateSessionWriting returns that error.
func (s *Store) UpdateSessionWriting(ctx context.Context, id string, change func(w Writer, ss *Session) error) (Session, error) {
	return s.updateSession(ctx, id, func(tx *sql.Tx, ss *Session) error {
		return change(Writer{Reader: Reader{ctx: ctx, tx: tx}, now: s.now}, ss)
	})
}

// stateSince is StateSince for a row written over before: at, when the
// write changes the state and doesn't set StateSince itself.
func (s *Store) stateSince(before, after Session, at time.Time) time.Time {
	if after.State != before.State && after.StateSince.Equal(before.StateSince) {
		return at
	}
	return after.StateSince
}

// checkWaiting refuses a Waiting that is not valid JSON.
func checkWaiting(ss Session) error {
	if len(ss.Waiting) > 0 && !json.Valid(ss.Waiting) {
		return fmt.Errorf("store: what session %s waits on is not valid JSON", ss.ID)
	}
	return nil
}

// GetSession returns session id, or ErrNotFound.
func (s *Store) GetSession(ctx context.Context, id string) (Session, error) {
	ss, err := scanSession(s.db.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return Session{}, fmt.Errorf("store: session %s: %w", id, ErrNotFound)
	}
	if err != nil {
		return Session{}, fmt.Errorf("store: session %s: %w", id, err)
	}
	return ss, nil
}

// ProjectSessions returns a project's sessions that are not archived, oldest
// first.
func (s *Store) ProjectSessions(ctx context.Context, project string) ([]Session, error) {
	out, err := sessionsWhere(ctx, s.db, `WHERE project = ? AND archived = 0`, project)
	if err != nil {
		return nil, fmt.Errorf("store: sessions of %s: %w", project, err)
	}
	return out, nil
}

// ActiveSessions returns every project's sessions that are not archived,
// oldest first, for the TUI's polling.
func (s *Store) ActiveSessions(ctx context.Context) ([]Session, error) {
	out, err := sessionsWhere(ctx, s.db, `WHERE archived = 0`)
	if err != nil {
		return nil, fmt.Errorf("store: sessions: %w", err)
	}
	return out, nil
}

// ArchivedSessions returns a project's archived sessions, the latest updated
// first.
func (s *Store) ArchivedSessions(ctx context.Context, project string) ([]Session, error) {
	out, err := sessionsBy(ctx, s.db, `updated DESC, id`, `WHERE project = ? AND archived = 1`, project)
	if err != nil {
		return nil, fmt.Errorf("store: archived sessions of %s: %w", project, err)
	}
	return out, nil
}

// DeleteSession deletes session id with its events and requests, or returns
// ErrNotFound. The cached state of its branch's pull request stays, so that
// UsedBranches still knows the branch.
func (s *Store) DeleteSession(ctx context.Context, id string) error {
	err := s.write(ctx, func(tx *sql.Tx) error {
		res, err := tx.ExecContext(ctx, `DELETE FROM sessions WHERE id = ?`, id)
		if err != nil {
			return err
		}
		n, err := res.RowsAffected()
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("store: delete session %s: %w", id, err)
	}
	return nil
}

// UsedBranches returns the branches of repo that a session has, or that a
// pull request was opened from, whether or not git still has them.
func (s *Store) UsedBranches(ctx context.Context, repo string) ([]string, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT branch FROM sessions WHERE repo = ? COLLATE NOCASE AND branch <> ''
		UNION
		SELECT branch FROM pull_requests WHERE repo = ? COLLATE NOCASE AND number > 0
		ORDER BY branch`, repo, repo)
	if err != nil {
		return nil, fmt.Errorf("store: used branches of %s: %w", repo, err)
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var b string
		if err := rows.Scan(&b); err != nil {
			return nil, fmt.Errorf("store: used branches of %s: %w", repo, err)
		}
		out = append(out, b)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: used branches of %s: %w", repo, err)
	}
	return out, nil
}

// sessionsWhere reads the sessions that where selects, oldest first.
func sessionsWhere(ctx context.Context, q querier, where string, args ...any) ([]Session, error) {
	return sessionsBy(ctx, q, `created, id`, where, args...)
}

// sessionsBy reads the sessions that where selects, in the given order.
func sessionsBy(ctx context.Context, q querier, order, where string, args ...any) ([]Session, error) {
	rows, err := q.QueryContext(ctx, `SELECT `+sessionColumns+` FROM sessions `+where+` ORDER BY `+order, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		ss, err := scanSession(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, ss)
	}
	return out, rows.Err()
}
