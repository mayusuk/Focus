package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"time"
)

// Event sources: who reported an event.
const (
	SourceAgent = "agent" // the agent's hooks
	SourceTmux  = "tmux"  // tmux's hooks, such as pane-died
	SourceFocus = "focus" // Focus itself: prompts, stop, done
)

// Event is one thing that happened to a session, a row of the events table.
type Event struct {
	ID      int64
	Session string
	Time    time.Time
	Source  string
	Kind    string
	// Details is a JSON value; empty means {}.
	Details json.RawMessage
}

// AppendEvent records an event and returns its ID. Time defaults to now. A
// session that doesn't exist, such as one just removed, gives ErrNotFound.
func (s *Store) AppendEvent(ctx context.Context, e Event) (int64, error) {
	return s.appendEvent(ctx, e, nil)
}

// AppendAgentEvent is AppendEvent for an event that carries the agent's own
// session ID. When the session has none yet, the same transaction stores it;
// one it has never changes, whatever a later event carries.
func (s *Store) AppendAgentEvent(ctx context.Context, e Event, agentSessionID string) (int64, error) {
	return s.appendEvent(ctx, e, func(tx *sql.Tx) error {
		if agentSessionID == "" {
			return nil
		}
		_, err := tx.ExecContext(ctx,
			`UPDATE sessions SET agent_session_id = ?, updated = ? WHERE id = ? AND agent_session_id = ''`,
			agentSessionID, stamp(s.now()), e.Session)
		return err
	})
}

// appendEvent records an event, and runs also, when set, in its transaction.
func (s *Store) appendEvent(ctx context.Context, e Event, also func(tx *sql.Tx) error) (int64, error) {
	if err := checkEvent(e); err != nil {
		return 0, err
	}
	var id int64
	err := s.write(ctx, func(tx *sql.Tx) error {
		e.Time = s.orNow(e.Time)
		var err error
		if id, err = insertEvent(ctx, tx, e); err != nil || also == nil {
			return err
		}
		return also(tx)
	})
	if err != nil {
		return 0, fmt.Errorf("store: append %s event to session %s: %w", e.Kind, e.Session, err)
	}
	return id, nil
}

// checkEvent refuses an event the table can't hold.
func checkEvent(e Event) error {
	switch e.Source {
	case SourceAgent, SourceTmux, SourceFocus:
	default:
		return fmt.Errorf("store: event source %q is not agent, tmux or focus", e.Source)
	}
	if e.Kind == "" {
		return errors.New("store: an event needs a kind")
	}
	if len(e.Details) > 0 && !json.Valid(e.Details) {
		return errors.New("store: event details are not valid JSON")
	}
	return nil
}

// insertEvent writes an event that checkEvent passed, with its time set, and
// returns its ID.
func insertEvent(ctx context.Context, tx *sql.Tx, e Event) (int64, error) {
	details := string(e.Details)
	if details == "" {
		details = "{}"
	}
	res, err := tx.ExecContext(ctx,
		`INSERT INTO events (session, time, source, kind, details) VALUES (?, ?, ?, ?, ?)`,
		e.Session, stamp(e.Time), e.Source, e.Kind, details)
	if err != nil {
		return 0, orNoSession(ctx, tx, e.Session, err)
	}
	return res.LastInsertId()
}

// orNoSession is err, from inserting a row that belongs to session, or
// ErrNotFound when it failed because there is no such session.
func orNoSession(ctx context.Context, tx *sql.Tx, session string, err error) error {
	var one int
	if errors.Is(tx.QueryRowContext(ctx, `SELECT 1 FROM sessions WHERE id = ?`, session).Scan(&one), sql.ErrNoRows) {
		return ErrNotFound
	}
	return err
}

// EventsSince returns a session's events at or after since, oldest first.
// A zero since returns them all.
func (s *Store) EventsSince(ctx context.Context, session string, since time.Time) ([]Event, error) {
	return eventsSince(ctx, s.db, session, since)
}

// querier is what reads need: the database, or a transaction on it.
type querier interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row
}

func eventsSince(ctx context.Context, q querier, session string, since time.Time) ([]Event, error) {
	from := int64(math.MinInt64)
	if !since.IsZero() {
		from = since.UnixNano()
	}
	rows, err := q.QueryContext(ctx,
		`SELECT id, session, time, source, kind, details FROM events
		WHERE session = ? AND time >= ? ORDER BY time, id`, session, from)
	if err != nil {
		return nil, fmt.Errorf("store: events of session %s: %w", session, err)
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var (
			e       Event
			t       sql.NullInt64
			details string
		)
		if err := rows.Scan(&e.ID, &e.Session, &t, &e.Source, &e.Kind, &details); err != nil {
			return nil, fmt.Errorf("store: events of session %s: %w", session, err)
		}
		e.Time = unstamp(t)
		e.Details = json.RawMessage(details)
		out = append(out, e)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: events of session %s: %w", session, err)
	}
	return out, nil
}

// AgentEventSeen reports whether any session Focus started with agent has an
// event from the agent (SourceAgent) of a kind other than except.
func (s *Store) AgentEventSeen(ctx context.Context, agent, except string) (bool, error) {
	var seen bool
	err := s.db.QueryRowContext(ctx,
		`SELECT EXISTS (SELECT 1 FROM sessions s JOIN events e ON e.session = s.id
		WHERE s.agent = ? AND s.origin IN (?, ?) AND e.source = ? AND e.kind <> ?)`,
		agent, OriginFocus, OriginWorkflow, SourceAgent, except).Scan(&seen)
	if err != nil {
		return false, fmt.Errorf("store: events of %s sessions: %w", agent, err)
	}
	return seen, nil
}

// LatestText returns the text value of the JSON field key (a name such as
// "transcript_path") in the details of session's latest event at or after
// since that has a non-empty one, or "" when none has. It reads that one
// event, scanning back from the newest, so its cost doesn't grow with the
// number of events. A zero since looks at them all.
func (s *Store) LatestText(ctx context.Context, session string, since time.Time, key string) (string, error) {
	from := int64(math.MinInt64)
	if !since.IsZero() {
		from = since.UnixNano()
	}
	path := "$." + key
	var v string
	err := s.db.QueryRowContext(ctx,
		`SELECT json_extract(details, ?) FROM events
		WHERE session = ? AND time >= ?
			AND json_type(details, ?) = 'text' AND json_extract(details, ?) <> ''
		ORDER BY time DESC, id DESC LIMIT 1`, path, session, from, path, path).Scan(&v)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return "", nil
	case err != nil:
		return "", fmt.Errorf("store: latest %s of session %s: %w", key, session, err)
	}
	return v, nil
}
