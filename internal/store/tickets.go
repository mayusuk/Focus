package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Ticket is one cached ticket of a project's backlog, a row of the tickets
// table.
type Ticket struct {
	Project   string
	Repo      string
	Number    int
	Title     string
	Body      string
	Author    string
	Labels    []string
	Assignees []string
	State     string
	URL       string
	Created   time.Time
	// Position is the ticket's place in the project's order, from 0. It is
	// the ticket's index in the list ReplaceTickets was given.
	Position int
	// FetchedAt is when the ticket's set was fetched.
	FetchedAt time.Time
	// Error is the latest refresh's error, empty when it succeeded.
	Error string
}

// TicketSet is a project's cached tickets and how fresh they are.
type TicketSet struct {
	Tickets []Ticket
	// FetchedAt is when the tickets were last fetched; zero if never.
	FetchedAt time.Time
	// Error and FailedAt record the latest refresh if it failed; Tickets are
	// then the set from FetchedAt. Both are empty after a refresh succeeds.
	Error    string
	FailedAt time.Time
}

// ReplaceTickets replaces a project's cached tickets with tickets, fetched at
// fetchedAt, in board order, and clears any recorded refresh error. It is
// one transaction, so a reader sees the old set or the new one, never a mix.
func (s *Store) ReplaceTickets(ctx context.Context, project string, tickets []Ticket, fetchedAt time.Time) error {
	if project == "" {
		return errors.New("store: tickets need a project")
	}
	fetchedAt = s.orNow(fetchedAt)
	err := s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `DELETE FROM tickets WHERE project = ?`, project); err != nil {
			return err
		}
		for i, t := range tickets {
			if t.Project != "" && t.Project != project {
				return fmt.Errorf("ticket %s#%d belongs to project %q", t.Repo, t.Number, t.Project)
			}
			labels, err := jsonList(t.Labels)
			if err != nil {
				return err
			}
			assignees, err := jsonList(t.Assignees)
			if err != nil {
				return err
			}
			_, err = tx.ExecContext(ctx, `INSERT INTO tickets
				(project, repo, number, title, body, author, labels, assignees, state, url, created, position, fetched_at, error)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '')`,
				project, t.Repo, t.Number, t.Title, t.Body, t.Author, labels, assignees, t.State, t.URL,
				stamp(t.Created), i, stamp(fetchedAt))
			if err != nil {
				return fmt.Errorf("ticket %s#%d: %w", t.Repo, t.Number, err)
			}
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO ticket_refreshes (project, fetched_at, failed_at, error)
			VALUES (?, ?, NULL, '')
			ON CONFLICT (project) DO UPDATE SET fetched_at = excluded.fetched_at, failed_at = NULL, error = ''`,
			project, stamp(fetchedAt))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: replace tickets of %s: %w", project, err)
	}
	return nil
}

// RecordTicketError records that refreshing a project's tickets failed at
// at, keeping the tickets already cached, so a stale view shows with its
// error rather than going blank (plan.md, Data and state).
func (s *Store) RecordTicketError(ctx context.Context, project, msg string, at time.Time) error {
	if msg == "" {
		msg = "refresh failed"
	}
	at = s.orNow(at)
	err := s.write(ctx, func(tx *sql.Tx) error {
		if _, err := tx.ExecContext(ctx, `UPDATE tickets SET error = ? WHERE project = ?`, msg, project); err != nil {
			return err
		}
		_, err := tx.ExecContext(ctx, `INSERT INTO ticket_refreshes (project, fetched_at, failed_at, error)
			VALUES (?, NULL, ?, ?)
			ON CONFLICT (project) DO UPDATE SET failed_at = excluded.failed_at, error = excluded.error`,
			project, stamp(at), msg)
		return err
	})
	if err != nil {
		return fmt.Errorf("store: record ticket error for %s: %w", project, err)
	}
	return nil
}

// Tickets returns a project's cached tickets in board order, with when they
// were fetched and the latest refresh error.
func (s *Store) Tickets(ctx context.Context, project string) (TicketSet, error) {
	var set TicketSet
	var fetched, failed sql.NullInt64
	err := s.db.QueryRowContext(ctx,
		`SELECT fetched_at, failed_at, error FROM ticket_refreshes WHERE project = ?`, project).
		Scan(&fetched, &failed, &set.Error)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return TicketSet{}, fmt.Errorf("store: tickets of %s: %w", project, err)
	}
	set.FetchedAt, set.FailedAt = unstamp(fetched), unstamp(failed)

	rows, err := s.db.QueryContext(ctx, `SELECT project, repo, number, title, body, author, labels, assignees,
		state, url, created, position, fetched_at, error
		FROM tickets WHERE project = ? ORDER BY position`, project)
	if err != nil {
		return TicketSet{}, fmt.Errorf("store: tickets of %s: %w", project, err)
	}
	defer rows.Close()
	for rows.Next() {
		var (
			t                 Ticket
			labels, assignees string
			created, fetchAt  sql.NullInt64
		)
		if err := rows.Scan(&t.Project, &t.Repo, &t.Number, &t.Title, &t.Body, &t.Author, &labels, &assignees,
			&t.State, &t.URL, &created, &t.Position, &fetchAt, &t.Error); err != nil {
			return TicketSet{}, fmt.Errorf("store: tickets of %s: %w", project, err)
		}
		if err := json.Unmarshal([]byte(labels), &t.Labels); err != nil {
			return TicketSet{}, fmt.Errorf("store: labels of %s#%d: %w", t.Repo, t.Number, err)
		}
		if err := json.Unmarshal([]byte(assignees), &t.Assignees); err != nil {
			return TicketSet{}, fmt.Errorf("store: assignees of %s#%d: %w", t.Repo, t.Number, err)
		}
		t.Created, t.FetchedAt = unstamp(created), unstamp(fetchAt)
		set.Tickets = append(set.Tickets, t)
	}
	if err := rows.Err(); err != nil {
		return TicketSet{}, fmt.Errorf("store: tickets of %s: %w", project, err)
	}
	return set, nil
}

// jsonList encodes a list of strings as a JSON array, never null.
func jsonList(v []string) (string, error) {
	if v == nil {
		v = []string{}
	}
	b, err := json.Marshal(v)
	return string(b), err
}
