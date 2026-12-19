package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"time"
)

// Session is one agent session Focus started, a row of the sessions table.
type Session struct {
	// ID is Focus's own ID for the session, which the agent also sees as
	// FOCUS_SESSION.
	ID      string
	Project string
	// RepoPath is the main checkout's path; Repo is its "owner/name".
	RepoPath     string
	Repo         string
	TicketNumber int
	TicketTitle  string
	// GroupID links the sessions working one ticket together. Empty until
	// Phase 3.
	GroupID string
	Agent   string
	Model   string
	// AgentSessionID is the agent's own ID for the session.
	AgentSessionID string
	// Origin is who started the session: "focus" in Phase 1.
	Origin       string
	Host         string
	TmuxTarget   string
	WorktreePath string
	Branch       string
	BaseBranch   string
	// State and Reason are what the rule function last decided (plan.md K14).
	State      string
	Reason     string
	LastOutput string
	Summary    string
	// PromptMark is taken whenever a prompt goes in; finish signals compare
	// against it (plan.md K15).
	PromptMark PromptMark
	PRNumber   int
	PRURL      string
	Stopped    bool
	Done       bool
	// Archived hides the session. Phase 3.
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

// OriginFocus is the origin of a session Focus started.
const OriginFocus = "focus"

const sessionColumns = `id, project, repo_path, repo, ticket_number, ticket_title, group_id,
	agent, model, agent_session_id, origin, host, tmux_target, worktree_path, branch, base_branch,
	state, reason, last_output, summary, prompt_at, prompt_pushed_head, prompt_local_head,
	pr_number, pr_url, stopped, done, archived, created, updated`

// values returns the session's fields in sessionColumns order.
func (ss *Session) values() []any {
	return []any{
		ss.ID, ss.Project, ss.RepoPath, ss.Repo, ss.TicketNumber, ss.TicketTitle, nullString(ss.GroupID),
		ss.Agent, ss.Model, ss.AgentSessionID, ss.Origin, ss.Host, ss.TmuxTarget, ss.WorktreePath, ss.Branch, ss.BaseBranch,
		ss.State, ss.Reason, ss.LastOutput, ss.Summary, stamp(ss.PromptMark.At), ss.PromptMark.PushedHead, ss.PromptMark.LocalHead,
		ss.PRNumber, ss.PRURL, ss.Stopped, ss.Done, ss.Archived, stamp(ss.Created), stamp(ss.Updated),
	}
}

type scanner interface{ Scan(dest ...any) error }

func scanSession(row scanner) (Session, error) {
	var (
		ss                       Session
		group                    sql.NullString
		promptAt, created, updat sql.NullInt64
	)
	err := row.Scan(
		&ss.ID, &ss.Project, &ss.RepoPath, &ss.Repo, &ss.TicketNumber, &ss.TicketTitle, &group,
		&ss.Agent, &ss.Model, &ss.AgentSessionID, &ss.Origin, &ss.Host, &ss.TmuxTarget, &ss.WorktreePath, &ss.Branch, &ss.BaseBranch,
		&ss.State, &ss.Reason, &ss.LastOutput, &ss.Summary, &promptAt, &ss.PromptMark.PushedHead, &ss.PromptMark.LocalHead,
		&ss.PRNumber, &ss.PRURL, &ss.Stopped, &ss.Done, &ss.Archived, &created, &updat,
	)
	if err != nil {
		return Session{}, err
	}
	ss.GroupID = group.String
	ss.PromptMark.At = unstamp(promptAt)
	ss.Created = unstamp(created)
	ss.Updated = unstamp(updat)
	return ss, nil
}

// InsertSession adds a new session and returns it as stored. Origin defaults
// to "focus", and Created and Updated to now.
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
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx,
			`INSERT INTO sessions (`+sessionColumns+`) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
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
// Updated is set to now. If change returns an error, nothing is written and
// UpdateSession returns that error.
func (s *Store) UpdateSession(ctx context.Context, id string, change func(*Session) error) (Session, error) {
	var out Session
	err := s.write(ctx, func(tx *sql.Tx) error {
		ss, err := scanSession(tx.QueryRowContext(ctx, `SELECT `+sessionColumns+` FROM sessions WHERE id = ?`, id))
		if errors.Is(err, sql.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		created := ss.Created
		if err := change(&ss); err != nil {
			return err
		}
		ss.ID, ss.Created, ss.Updated = id, created, s.now()
		vals := ss.values()
		_, err = tx.ExecContext(ctx, `UPDATE sessions SET
			project = ?, repo_path = ?, repo = ?, ticket_number = ?, ticket_title = ?, group_id = ?,
			agent = ?, model = ?, agent_session_id = ?, origin = ?, host = ?, tmux_target = ?, worktree_path = ?, branch = ?, base_branch = ?,
			state = ?, reason = ?, last_output = ?, summary = ?, prompt_at = ?, prompt_pushed_head = ?, prompt_local_head = ?,
			pr_number = ?, pr_url = ?, stopped = ?, done = ?, archived = ?, created = ?, updated = ?
			WHERE id = ?`, append(vals[1:], id)...)
		out = ss
		return err
	})
	if err != nil {
		return Session{}, fmt.Errorf("store: update session %s: %w", id, err)
	}
	return out, nil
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
	rows, err := s.db.QueryContext(ctx,
		`SELECT `+sessionColumns+` FROM sessions WHERE project = ? AND archived = 0 ORDER BY created, id`, project)
	if err != nil {
		return nil, fmt.Errorf("store: sessions of %s: %w", project, err)
	}
	defer rows.Close()
	var out []Session
	for rows.Next() {
		ss, err := scanSession(rows)
		if err != nil {
			return nil, fmt.Errorf("store: sessions of %s: %w", project, err)
		}
		out = append(out, ss)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: sessions of %s: %w", project, err)
	}
	return out, nil
}
