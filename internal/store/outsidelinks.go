package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// ErrNoProject refuses to link an outside session that is in no project.
var ErrNoProject = errors.New("store: the session is in no project")

// OutsidePlace says which project an outside session is in, as worked out from
// where it was in git.
type OutsidePlace struct {
	Agent          string
	AgentSessionID string
	WorktreePath   string
	CheckoutPath   string
	// Project is empty for none.
	Project string
}

// AssignOutside records the projects of outside sessions, all in one
// transaction. A session that has ended, or has moved in git since it was
// read, is passed over. A link to a ticket of another project than the
// session's ends. Nothing is written, and the change counter stays, when every
// session is where it was.
func (s *Store) AssignOutside(ctx context.Context, places []OutsidePlace) error {
	if len(places) == 0 {
		return nil
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		var changed int64
		for _, p := range places {
			for _, set := range []string{
				`SET ticket_project = '', ticket_repo = '', ticket_number = 0, updated = ? WHERE ticket_project NOT IN ('', ?)`,
				`SET updated = ?, project = ? WHERE 1`,
			} {
				res, err := tx.ExecContext(ctx, `UPDATE outside_sessions `+set+`
					AND agent = ? AND agent_session_id = ? AND worktree_path = ? AND checkout_path = ?
					AND (project <> ? OR ticket_project NOT IN ('', ?))`,
					stamp(s.now()), p.Project, p.Agent, p.AgentSessionID, p.WorktreePath, p.CheckoutPath, p.Project, p.Project)
				if err != nil {
					return err
				}
				n, err := res.RowsAffected()
				if err != nil {
					return err
				}
				changed += n
			}
		}
		if changed == 0 {
			return errNoChange
		}
		return nil
	})
	if err != nil && !errors.Is(err, errNoChange) {
		return fmt.Errorf("store: assign the outside sessions to projects: %w", err)
	}
	return nil
}

// LinkOutside links an outside session to the cached ticket repo#number of its
// project, in place of any it was linked to (FR-037). The ticket then leaves
// the backlog until the link ends, and counts as taken for good (TakenTicket).
// It returns ErrNoProject for a session in no project, and ErrNotFound when
// the session has ended or its project has no such ticket.
//
// Only this database changes: nothing is written to the tracker.
func (s *Store) LinkOutside(ctx context.Context, agent, agentSessionID, repo string, number int) (OutsideSession, error) {
	o, err := s.relink(ctx, agent, agentSessionID, func(tx *sql.Tx, o *OutsideSession) error {
		if o.Project == "" {
			return ErrNoProject
		}
		// The link keeps the repo's name as the cache has it, which the backlog
		// compares with.
		var name string
		err := tx.QueryRowContext(ctx,
			`SELECT repo FROM tickets WHERE project = ? AND repo = ? COLLATE NOCASE AND number = ?`,
			o.Project, repo, number).Scan(&name)
		if errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("ticket %s#%d of %s: %w", repo, number, o.Project, ErrNotFound)
		}
		if err != nil {
			return err
		}
		o.TicketProject, o.TicketRepo, o.TicketNumber = o.Project, name, number
		_, err = s.take(ctx, tx, TakenTicket{Project: o.Project, Repo: name, Number: number})
		return err
	})
	if err != nil {
		return OutsideSession{}, fmt.Errorf("store: link outside %s session %s: %w", agent, agentSessionID, err)
	}
	return o, nil
}

// UnlinkOutside ends an outside session's link to its ticket, if it has one.
// It returns ErrNotFound when the session has ended.
func (s *Store) UnlinkOutside(ctx context.Context, agent, agentSessionID string) (OutsideSession, error) {
	o, err := s.relink(ctx, agent, agentSessionID, func(_ *sql.Tx, o *OutsideSession) error {
		o.TicketProject, o.TicketRepo, o.TicketNumber = "", "", 0
		return nil
	})
	if err != nil {
		return OutsideSession{}, fmt.Errorf("store: unlink outside %s session %s: %w", agent, agentSessionID, err)
	}
	return o, nil
}

// relink has change set the ticket of an outside session, and stores and
// returns it. The change counter moves only when the link differs.
func (s *Store) relink(ctx context.Context, agent, id string, change func(*sql.Tx, *OutsideSession) error) (OutsideSession, error) {
	var out OutsideSession
	err := s.write(ctx, func(tx *sql.Tx) error {
		before, err := getOutside(ctx, tx, agent, id)
		if err != nil {
			return err
		}
		out = before
		if err := change(tx, &out); err != nil {
			return err
		}
		if out.TicketProject == before.TicketProject && out.TicketRepo == before.TicketRepo && out.TicketNumber == before.TicketNumber {
			return errNoChange
		}
		out.Updated = s.now().UTC()
		_, err = tx.ExecContext(ctx, `UPDATE outside_sessions
			SET ticket_project = ?, ticket_repo = ?, ticket_number = ?, updated = ? WHERE agent = ? AND agent_session_id = ?`,
			out.TicketProject, out.TicketRepo, out.TicketNumber, stamp(out.Updated), agent, id)
		return err
	})
	if err != nil && !errors.Is(err, errNoChange) {
		return OutsideSession{}, err
	}
	return out, nil
}
