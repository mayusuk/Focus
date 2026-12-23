package store

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"reflect"
	"strings"
	"time"
)

// OutsideSession is a Claude Code or Codex session started outside Focus, a
// row of the outside_sessions table (plan.md K13). Agent and AgentSessionID
// name it.
type OutsideSession struct {
	Agent          string
	AgentSessionID string
	// PID and PIDStarted name the agent's process: an ID used again by another
	// process has another start time.
	PID        int
	PIDStarted time.Time
	// The terminal it runs in, as the ui row has the TUI's: $TERM_PROGRAM, the
	// app's bundle ID, the tty's path and iTerm2's session UUID.
	Terminal       string
	TerminalBundle string
	TTY            string
	ITermSession   string
	// Folder is where the agent works. WorktreePath is the top folder of the
	// git worktree that is in, CheckoutPath the main checkout the worktree
	// belongs to, and Branch the branch there; all empty outside git.
	Folder       string
	WorktreePath string
	CheckoutPath string
	Branch       string
	// PlaceUnread says that git couldn't be read in Folder, so the three are
	// empty because nobody knows them.
	PlaceUnread bool
	// Project is the project whose repository the session works in; empty for
	// none, which the views list under Other sessions, and for a new session
	// until Focus has looked (AssignOutside).
	Project string
	// State, Reason and Waiting are as a Session's.
	State   string
	Reason  string
	Waiting json.RawMessage
	Summary string
	// LastOutput is the agent's last message.
	LastOutput string
	// Events are the events State is worked out from, as JSON that only
	// internal/core reads.
	Events json.RawMessage
	// The ticket the developer linked it to; TicketNumber 0 for none.
	// TicketProject is Project, except in a row not yet assigned again.
	TicketProject string
	TicketRepo    string
	TicketNumber  int
	Created       time.Time
	Updated       time.Time
	// StateSince is when State last changed.
	StateSince time.Time
	// WaitKey, NotifiedKey and NotifiedAt are as a Session's: the wait it is
	// in, and the last one dealt with.
	WaitKey     string
	NotifiedKey string
	NotifiedAt  time.Time
}

// outsidePrefix begins every outside session's ID. No ID of Focus's own has a
// colon, nor does an option begin so.
const outsidePrefix = "outside:"

// ID names the session where a Session's ID can stand: in focus open, in an
// open request and in the notification group. It is made of the agent's name
// and the agent's own session ID, each escaped to letters, digits and "-_.~%+",
// so it is one plain word whatever they hold. ParseOutsideID reads it.
func (o OutsideSession) ID() string {
	return outsidePrefix + url.QueryEscape(o.Agent) + ":" + url.QueryEscape(o.AgentSessionID)
}

// ParseOutsideID returns the names in an outside session's ID, and false for
// any other text, such as a Session's ID.
func ParseOutsideID(id string) (agent, agentSessionID string, ok bool) {
	rest, ok := strings.CutPrefix(id, outsidePrefix)
	if !ok {
		return "", "", false
	}
	a, s, ok := strings.Cut(rest, ":")
	if !ok {
		return "", "", false
	}
	agent, aerr := url.QueryUnescape(a)
	agentSessionID, serr := url.QueryUnescape(s)
	if aerr != nil || serr != nil || agent == "" || agentSessionID == "" {
		return "", "", false
	}
	return agent, agentSessionID, true
}

const outsideColumns = `agent, agent_session_id, pid, pid_started, terminal, term_bundle_id, tty, iterm_session,
	folder, worktree_path, checkout_path, branch, state, reason, waiting, summary, last_output, events,
	ticket_project, ticket_repo, ticket_number, created, updated, state_since, project, place_unread,
	wait_key, notified_key, notified_at`

// values returns the session's fields in outsideColumns order.
func (o *OutsideSession) values() []any {
	return []any{
		o.Agent, o.AgentSessionID, o.PID, stamp(o.PIDStarted), o.Terminal, o.TerminalBundle, o.TTY, o.ITermSession,
		o.Folder, o.WorktreePath, o.CheckoutPath, o.Branch, o.State, o.Reason, string(o.Waiting), o.Summary, o.LastOutput, string(o.Events),
		o.TicketProject, o.TicketRepo, o.TicketNumber, stamp(o.Created), stamp(o.Updated), stamp(o.StateSince), o.Project, o.PlaceUnread,
		o.WaitKey, o.NotifiedKey, stamp(o.NotifiedAt),
	}
}

func scanOutside(row scanner) (OutsideSession, error) {
	var (
		o                                          OutsideSession
		waiting, events                            string
		started, created, updated, since, notified sql.NullInt64
	)
	err := row.Scan(
		&o.Agent, &o.AgentSessionID, &o.PID, &started, &o.Terminal, &o.TerminalBundle, &o.TTY, &o.ITermSession,
		&o.Folder, &o.WorktreePath, &o.CheckoutPath, &o.Branch, &o.State, &o.Reason, &waiting, &o.Summary, &o.LastOutput, &events,
		&o.TicketProject, &o.TicketRepo, &o.TicketNumber, &created, &updated, &since, &o.Project, &o.PlaceUnread,
		&o.WaitKey, &o.NotifiedKey, &notified,
	)
	if err != nil {
		return OutsideSession{}, err
	}
	if waiting != "" {
		o.Waiting = json.RawMessage(waiting)
	}
	if events != "" {
		o.Events = json.RawMessage(events)
	}
	o.PIDStarted, o.Created, o.Updated, o.StateSince = unstamp(started), unstamp(created), unstamp(updated), unstamp(since)
	o.NotifiedAt = unstamp(notified)
	return o, nil
}

// seen is what the developer sees of the row: all but the process, the events
// the state comes from, what was notified about, and the time of the last
// write.
func (o OutsideSession) seen() OutsideSession {
	o.PID, o.PIDStarted, o.Events, o.Updated = 0, time.Time{}, nil, time.Time{}
	o.WaitKey, o.NotifiedKey, o.NotifiedAt = "", "", time.Time{}
	return o
}

// GetOutside returns the outside session of agent with the agent's own session
// ID, or ErrNotFound.
func (s *Store) GetOutside(ctx context.Context, agent, agentSessionID string) (OutsideSession, error) {
	o, err := getOutside(ctx, s.db, agent, agentSessionID)
	if err != nil {
		return OutsideSession{}, fmt.Errorf("store: outside %s session %s: %w", agent, agentSessionID, err)
	}
	return o, nil
}

func getOutside(ctx context.Context, q querier, agent, id string) (OutsideSession, error) {
	o, err := scanOutside(q.QueryRowContext(ctx,
		`SELECT `+outsideColumns+` FROM outside_sessions WHERE agent = ? AND agent_session_id = ?`, agent, id))
	if errors.Is(err, sql.ErrNoRows) {
		return OutsideSession{}, ErrNotFound
	}
	return o, err
}

// OutsideSessions returns every outside session, oldest first.
func (s *Store) OutsideSessions(ctx context.Context) ([]OutsideSession, error) {
	out, err := outsideWhere(ctx, s.db, ``)
	if err != nil {
		return nil, fmt.Errorf("store: outside sessions: %w", err)
	}
	return out, nil
}

// ProjectOutsideSessions returns the outside sessions in project, oldest
// first; those in no project when it is empty.
func (s *Store) ProjectOutsideSessions(ctx context.Context, project string) ([]OutsideSession, error) {
	out, err := outsideWhere(ctx, s.db, `WHERE project = ?`, project)
	if err != nil {
		return nil, fmt.Errorf("store: outside sessions of %q: %w", project, err)
	}
	return out, nil
}

func outsideWhere(ctx context.Context, q querier, where string, args ...any) ([]OutsideSession, error) {
	rows, err := q.QueryContext(ctx,
		`SELECT `+outsideColumns+` FROM outside_sessions `+where+` ORDER BY created, agent, agent_session_id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []OutsideSession
	for rows.Next() {
		o, err := scanOutside(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, o)
	}
	return out, rows.Err()
}

// ErrSkip, returned by UpsertOutside's change, writes nothing.
var ErrSkip = errors.New("store: nothing to record")

// OutsideProcess names an agent's process; zero when it isn't known.
type OutsideProcess struct {
	PID     int
	Started time.Time
}

// ofProcess selects the rows of an agent's process, by its ID and start time.
const ofProcess = `WHERE agent = ? AND pid = ? AND pid_started IS ?`

// OutsideBefore is what UpsertOutside found before its change.
type OutsideBefore struct {
	// Found says the session has a row already.
	Found bool
	// Replaces says that process p has a row under another session ID, which
	// this write takes the place of.
	Replaces bool
}

// UpsertOutside writes the outside session of agent with the agent's own
// session ID. change edits the row in place: the stored one, or a new one
// with only its two names set. p is the agent's process, stored with the row
// unless it is zero. The read and the write are one transaction holding the
// write lock, so two hooks at once never lose each other's changes.
//
// A process has one session at a time, so a row of the same agent and process
// under another ID, as after /clear, is deleted; its project, and the ticket it
// was linked to, pass to this session, unless this one has its own.
//
// changed reports whether the developer sees a difference. Only then does the
// change counter move: a write that changes only the process or the events
// leaves it, and one that changes nothing isn't made. Created and StateSince
// are kept by the store. ErrSkip from change writes nothing and is no error.
func (s *Store) UpsertOutside(ctx context.Context, agent, agentSessionID string, p OutsideProcess,
	change func(o *OutsideSession, was OutsideBefore) error) (out OutsideSession, changed bool, err error) {
	if agent == "" || agentSessionID == "" {
		return OutsideSession{}, false, errors.New("store: an outside session needs an agent and its session ID")
	}
	err = s.writeSeen(ctx, func(tx *sql.Tx) (bool, error) {
		before, err := getOutside(ctx, tx, agent, agentSessionID)
		found := err == nil
		if err != nil && !errors.Is(err, ErrNotFound) {
			return false, err
		}
		o := before
		o.Waiting, o.Events = bytes.Clone(before.Waiting), bytes.Clone(before.Events)
		var others []OutsideSession
		if p.PID != 0 {
			others, err = outsideWhere(ctx, tx, ofProcess+` AND agent_session_id <> ?`,
				agent, p.PID, stamp(p.Started), agentSessionID)
			if err != nil {
				return false, err
			}
			o.PID, o.PIDStarted = p.PID, p.Started.UTC()
		}
		o.Agent, o.AgentSessionID = agent, agentSessionID
		if err := change(&o, OutsideBefore{Found: found, Replaces: len(others) > 0}); err != nil {
			return false, err
		}
		for _, other := range others {
			if o.Project == "" {
				o.Project = other.Project
			}
			if o.TicketNumber == 0 && o.Project == other.Project {
				o.TicketProject, o.TicketRepo, o.TicketNumber = other.TicketProject, other.TicketRepo, other.TicketNumber
			}
			if err := deleteOutside(ctx, tx, agent, other.AgentSessionID); err != nil {
				return false, err
			}
		}
		now := s.now()
		o.Created, o.Updated, o.StateSince = before.Created, before.Updated, before.StateSince
		if !found {
			o.Created = now
		}
		if o.State != before.State {
			o.StateSince = now
		}
		if len(o.Waiting) > 0 && !json.Valid(o.Waiting) || len(o.Events) > 0 && !json.Valid(o.Events) {
			return false, errors.New("what it waits on, or its events, are not valid JSON")
		}
		if found && len(others) == 0 && reflect.DeepEqual(o, before) {
			out = before
			return false, errNoChange
		}
		o.Updated = now
		changed = !found || len(others) > 0 || !reflect.DeepEqual(o.seen(), before.seen())
		out = o
		_, err = tx.ExecContext(ctx, `INSERT OR REPLACE INTO outside_sessions (`+outsideColumns+`)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`, o.values()...)
		return changed, err
	})
	switch {
	case errors.Is(err, errNoChange):
		return out, false, nil
	case errors.Is(err, ErrSkip):
		return OutsideSession{}, false, nil
	case err != nil:
		return OutsideSession{}, false, fmt.Errorf("store: record outside %s session %s: %w", agent, agentSessionID, err)
	}
	return out, changed, nil
}

// DeleteOutside deletes the outside session of agent with the agent's own
// session ID, or returns ErrNotFound and leaves the change counter.
func (s *Store) DeleteOutside(ctx context.Context, agent, agentSessionID string) error {
	err := s.write(ctx, func(tx *sql.Tx) error { return deleteOutside(ctx, tx, agent, agentSessionID) })
	if err != nil {
		return fmt.Errorf("store: delete outside %s session %s: %w", agent, agentSessionID, err)
	}
	return nil
}

// DeleteOutsideProcess deletes the outside session that agent's process p
// runs, whatever its session ID, and returns it as it was. When there is none
// it returns ErrNotFound and leaves the change counter.
func (s *Store) DeleteOutsideProcess(ctx context.Context, agent string, p OutsideProcess) (OutsideSession, error) {
	var gone OutsideSession
	err := s.write(ctx, func(tx *sql.Tx) error {
		rows, err := outsideWhere(ctx, tx, ofProcess, agent, p.PID, stamp(p.Started))
		if err != nil {
			return err
		}
		if len(rows) == 0 {
			return ErrNotFound
		}
		gone = rows[0] // the only one: UpsertOutside keeps one row per process
		return deleteOutside(ctx, tx, agent, gone.AgentSessionID)
	})
	if err != nil {
		return OutsideSession{}, fmt.Errorf("store: delete the outside %s session of process %d: %w", agent, p.PID, err)
	}
	return gone, nil
}

func deleteOutside(ctx context.Context, tx *sql.Tx, agent, id string) error {
	res, err := tx.ExecContext(ctx, `DELETE FROM outside_sessions WHERE agent = ? AND agent_session_id = ?`, agent, id)
	if err != nil {
		return err
	}
	n, err := res.RowsAffected()
	if err == nil && n == 0 {
		return ErrNotFound
	}
	return err
}
