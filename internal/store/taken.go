package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
)

// TakenTicket is a ticket that was dispatched at least once in a project, by
// hand or by a workflow, or linked to an outside session. It outlives the
// session and the link, so that no workflow takes the ticket again once that is
// archived or removed (Phase 4 plan decisions 15 and 26).
type TakenTicket struct {
	Project string
	Repo    string // owner/name, compared without letter case
	Number  int
}

// TakeTicket records that ticket t is dispatched, and reports whether it is
// the first time in any project: two projects may share a repository.
func (s *Store) TakeTicket(ctx context.Context, t TakenTicket) (first bool, err error) {
	if t.Project == "" || t.Repo == "" || t.Number <= 0 {
		return false, errors.New("store: a taken ticket needs a project, a repo and a number")
	}
	err = s.write(ctx, func(tx *sql.Tx) error {
		if err := tx.QueryRowContext(ctx,
			`SELECT NOT EXISTS (SELECT 1 FROM taken_tickets WHERE repo = ? AND number = ?)`,
			t.Repo, t.Number).Scan(&first); err != nil {
			return err
		}
		added, err := s.take(ctx, tx, t)
		if err == nil && !added {
			return errNoChange
		}
		return err
	})
	if err != nil && !errors.Is(err, errNoChange) {
		return false, fmt.Errorf("store: take ticket %s#%d: %w", t.Repo, t.Number, err)
	}
	return first, nil
}

// take records t as taken, and reports whether it wasn't yet in its project.
func (s *Store) take(ctx context.Context, tx *sql.Tx, t TakenTicket) (added bool, err error) {
	res, err := tx.ExecContext(ctx,
		`INSERT OR IGNORE INTO taken_tickets (project, repo, number, taken_at) VALUES (?, ?, ?, ?)`,
		t.Project, t.Repo, t.Number, stamp(s.now()))
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// TakenTickets returns every ticket taken in any project.
func (s *Store) TakenTickets(ctx context.Context) ([]TakenTicket, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT project, repo, number FROM taken_tickets ORDER BY project, repo, number`)
	if err != nil {
		return nil, fmt.Errorf("store: taken tickets: %w", err)
	}
	defer rows.Close()
	var out []TakenTicket
	for rows.Next() {
		var t TakenTicket
		if err := rows.Scan(&t.Project, &t.Repo, &t.Number); err != nil {
			return nil, fmt.Errorf("store: taken tickets: %w", err)
		}
		out = append(out, t)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: taken tickets: %w", err)
	}
	return out, nil
}
