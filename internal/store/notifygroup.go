package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"
)

// NotifyGroup is the sessions one notification is about, the one row of the
// notify_group table (Phase 2 plan decision 7).
type NotifyGroup struct {
	// Started is when the group's first wait came, and Posted when its
	// latest did, which is when its notification was last due.
	Started, Posted time.Time
	// Seq grows by one with every wait that starts or joins a group, and
	// never goes back. A notification made from an older Seq is out of date.
	Seq int64
	// Members are the group's sessions as stored now, in the order they
	// joined. Some may no longer wait.
	Members []Session
	// Outside are those of them that were started outside Focus, likewise.
	Outside []OutsideSession
}

// StartNotification takes session id's wait to notify about it, at at. id is a
// Session's, or an OutsideSession's ID(), here as in SeeWait. If
// the session's wait was not yet dealt with, it records it as notified and
// puts the session in the notification group: the current one when its last
// wait came within within of at, and a new one otherwise. It reports false,
// and writes nothing, when there is no wait to notify about: the session
// doesn't wait, or its wait was dealt with, as by another process.
//
// It is one transaction holding the write lock, so of several processes one
// takes the wait, and sessions taken at the same moment all end up in the
// group.
func (s *Store) StartNotification(ctx context.Context, id string, at time.Time, within time.Duration) (bool, error) {
	at = s.orNow(at)
	return s.settleWait(ctx, id, at, func(tx *sql.Tx) error {
		g, ids, err := notifyGroup(ctx, tx)
		if err != nil {
			return err
		}
		// A wait stamped a little before the last, by a hook that raced it,
		// joins too.
		if g.Seq == 0 || at.Sub(g.Posted).Abs() > within {
			g.Started, ids = at, nil
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
		members, err := json.Marshal(ids)
		if err != nil {
			return err
		}
		_, err = tx.ExecContext(ctx, `INSERT INTO notify_group (id, started, posted, seq, members) VALUES (1, ?, ?, ?, ?)
			ON CONFLICT (id) DO UPDATE SET started = excluded.started, posted = excluded.posted,
				seq = excluded.seq, members = excluded.members`,
			stamp(g.Started), stamp(at), g.Seq+1, string(members))
		return err
	})
}

// SeeWait records at at that the developer has seen session id's wait, with
// Focus in front, so it is never notified about. It reports false when there
// was no wait left to deal with, as StartNotification does.
func (s *Store) SeeWait(ctx context.Context, id string, at time.Time) (bool, error) {
	return s.settleWait(ctx, id, s.orNow(at), func(*sql.Tx) error { return nil })
}

// settleWait records session id's current wait as dealt with, if it wasn't,
// and runs then in the same transaction. For an outside session the change
// counter stays, as for any write to its row that shows nowhere.
func (s *Store) settleWait(ctx context.Context, id string, at time.Time, then func(tx *sql.Tx) error) (bool, error) {
	table, where, args := "sessions", "id = ?", []any{stamp(at), id}
	agent, agentSessionID, outside := ParseOutsideID(id)
	if outside {
		table, where, args = "outside_sessions", "agent = ? AND agent_session_id = ?", []any{stamp(at), agent, agentSessionID}
	}
	err := s.writeSeen(ctx, func(tx *sql.Tx) (bool, error) {
		if err := changedOne(tx.ExecContext(ctx, `UPDATE `+table+` SET notified_key = wait_key, notified_at = ?
			WHERE `+where+` AND wait_key != '' AND wait_key != notified_key`, args...)); err != nil {
			return false, err
		}
		return !outside, then(tx)
	})
	if errors.Is(err, errNoChange) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("store: record that session %s's wait was dealt with: %w", id, err)
	}
	return true, nil
}

// GetNotifyGroup returns the current notification group with its sessions,
// in one snapshot; a zero one when nothing was ever notified about.
func (s *Store) GetNotifyGroup(ctx context.Context) (NotifyGroup, error) {
	var g NotifyGroup
	err := s.read(ctx, func(tx *sql.Tx) error {
		var (
			ids []string
			err error
		)
		if g, ids, err = notifyGroup(ctx, tx); err != nil {
			return err
		}
		for _, id := range ids {
			if agent, agentSessionID, ok := ParseOutsideID(id); ok {
				o, err := getOutside(ctx, tx, agent, agentSessionID)
				if errors.Is(err, ErrNotFound) {
					continue // it ended
				}
				if err != nil {
					return err
				}
				g.Outside = append(g.Outside, o)
				continue
			}
			ss, err := sessionsWhere(ctx, tx, `WHERE id = ?`, id)
			if err != nil {
				return err
			}
			g.Members = append(g.Members, ss...) // none, when the session was removed
		}
		return nil
	})
	if err != nil {
		return NotifyGroup{}, fmt.Errorf("store: the notification group: %w", err)
	}
	return g, nil
}

// notifyGroup reads the group's row and its members' IDs; a zero group when
// there is none.
func notifyGroup(ctx context.Context, tx *sql.Tx) (NotifyGroup, []string, error) {
	var (
		g               NotifyGroup
		started, posted sql.NullInt64
		members         string
		ids             []string
	)
	err := tx.QueryRowContext(ctx, `SELECT started, posted, seq, members FROM notify_group WHERE id = 1`).
		Scan(&started, &posted, &g.Seq, &members)
	if errors.Is(err, sql.ErrNoRows) {
		return NotifyGroup{}, nil, nil
	}
	if err != nil {
		return NotifyGroup{}, nil, err
	}
	if err := json.Unmarshal([]byte(members), &ids); err != nil {
		return NotifyGroup{}, nil, fmt.Errorf("read the group's members: %w", err)
	}
	g.Started, g.Posted = unstamp(started), unstamp(posted)
	return g, ids, nil
}
