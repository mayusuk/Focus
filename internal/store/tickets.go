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
	// OffList marks a ticket kept only for a session's row: it is not in
	// the tracker's open list (it was closed after dispatch, say), so it is
	// never in the backlog. Its State says what became of it.
	OffList bool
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
// Tickets marked OffList go in with the rest; callers put them last.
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
				(project, repo, number, title, body, author, labels, assignees, state, url, created, position, fetched_at, error, off_list)
				VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, '', ?)`,
				project, t.Repo, t.Number, t.Title, t.Body, t.Author, labels, assignees, t.State, t.URL,
				stamp(t.Created), i, stamp(fetchedAt), t.OffList)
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
// were fetched and the latest refresh error, all from one snapshot. It
// includes the tickets kept for sessions' rows (OffList) and dispatched ones;
// Backlog leaves both out.
func (s *Store) Tickets(ctx context.Context, project string) (TicketSet, error) {
	return s.ticketSet(ctx, project, `SELECT `+ticketColumns+` FROM tickets t WHERE t.project = ? ORDER BY t.position`)
}

// Backlog returns the project's backlog (FR-003): its cached tickets from
// the tracker's open list that no unarchived session of the project works
// on and no outside session is linked to, in board order, with the set's
// freshness. Such a ticket shows under its session instead, and comes back
// when that session is archived, or its link ends.
// It is the list behind the count Tallies gives.
func (s *Store) Backlog(ctx context.Context, project string) (TicketSet, error) {
	return s.ticketSet(ctx, project, `SELECT `+ticketColumns+` FROM tickets t
		WHERE t.project = ? AND `+inBacklog+` ORDER BY t.position`)
}

// Ticket returns one cached ticket of a project, such as a session's own
// for its row, or ErrNotFound.
func (s *Store) Ticket(ctx context.Context, project, repo string, number int) (Ticket, error) {
	t, err := scanTicket(s.db.QueryRowContext(ctx, `SELECT `+ticketColumns+` FROM tickets t
		WHERE t.project = ? AND t.repo = ? AND t.number = ?`, project, repo, number))
	if errors.Is(err, sql.ErrNoRows) {
		return Ticket{}, fmt.Errorf("store: ticket %s#%d of %s: %w", repo, number, project, ErrNotFound)
	}
	if err != nil {
		return Ticket{}, fmt.Errorf("store: ticket %s#%d of %s: %w", repo, number, project, err)
	}
	return t, nil
}

// Refresh is how fresh a project's cached tickets are: when they were last
// fetched, and the latest failure since then. A project with no Refresh has
// never been fetched, so its backlog is still loading.
type Refresh struct {
	Project string
	// FetchedAt is the last good fetch; zero when none has succeeded yet.
	FetchedAt time.Time
	// Error and FailedAt are the latest failure since FetchedAt; empty when
	// the last refresh succeeded.
	Error    string
	FailedAt time.Time
}

// Refreshes returns every project's Refresh that has one, by project name,
// for the projects view's "loading" and "stale" (FR-045).
func (s *Store) Refreshes(ctx context.Context) ([]Refresh, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT project, fetched_at, failed_at, error FROM ticket_refreshes ORDER BY project`)
	if err != nil {
		return nil, fmt.Errorf("store: refreshes: %w", err)
	}
	defer rows.Close()
	var out []Refresh
	for rows.Next() {
		var (
			r               Refresh
			fetched, failed sql.NullInt64
		)
		if err := rows.Scan(&r.Project, &fetched, &failed, &r.Error); err != nil {
			return nil, fmt.Errorf("store: refreshes: %w", err)
		}
		r.FetchedAt, r.FailedAt = unstamp(fetched), unstamp(failed)
		out = append(out, r)
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: refreshes: %w", err)
	}
	return out, nil
}

const ticketColumns = `t.project, t.repo, t.number, t.title, t.body, t.author, t.labels, t.assignees,
	t.state, t.url, t.created, t.position, t.fetched_at, t.error, t.off_list`

// inBacklog is the condition on a tickets row t that puts it in the
// backlog: it is on the tracker's list, no unarchived session of its
// project works on it, and no outside session is linked to it. A session names
// its ticket by its ticket repo, or by its repo when that is empty
// (Session.TicketRepoName).
const inBacklog = `t.off_list = 0 AND NOT EXISTS (
	SELECT 1 FROM sessions s
	WHERE s.project = t.project AND s.archived = 0
		AND COALESCE(NULLIF(s.ticket_repo, ''), s.repo) = t.repo AND s.ticket_number = t.number)
	AND NOT EXISTS (
	SELECT 1 FROM outside_sessions o
	WHERE o.ticket_project = t.project AND o.ticket_repo = t.repo AND o.ticket_number = t.number)`

// ticketSet reads the set's freshness and the tickets query selects, which
// takes the project as its one parameter. Both reads are in one read
// transaction, so they see one snapshot. Otherwise a ReplaceTickets or
// RecordTicketError that committed between them could give a set whose
// Error disagrees with its tickets' (a stale error over a fresh set, say).
func (s *Store) ticketSet(ctx context.Context, project, query string) (TicketSet, error) {
	var set TicketSet
	err := s.read(ctx, func(tx *sql.Tx) error {
		var fetched, failed sql.NullInt64
		err := tx.QueryRowContext(ctx,
			`SELECT fetched_at, failed_at, error FROM ticket_refreshes WHERE project = ?`, project).
			Scan(&fetched, &failed, &set.Error)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return err
		}
		set.FetchedAt, set.FailedAt = unstamp(fetched), unstamp(failed)

		if s.betweenReads != nil {
			s.betweenReads()
		}

		rows, err := tx.QueryContext(ctx, query, project)
		if err != nil {
			return err
		}
		defer rows.Close()
		for rows.Next() {
			t, err := scanTicket(rows)
			if err != nil {
				return err
			}
			set.Tickets = append(set.Tickets, t)
		}
		return rows.Err()
	})
	if err != nil {
		return TicketSet{}, fmt.Errorf("store: tickets of %s: %w", project, err)
	}
	return set, nil
}

func scanTicket(row scanner) (Ticket, error) {
	var (
		t                 Ticket
		labels, assignees string
		created, fetchAt  sql.NullInt64
	)
	if err := row.Scan(&t.Project, &t.Repo, &t.Number, &t.Title, &t.Body, &t.Author, &labels, &assignees,
		&t.State, &t.URL, &created, &t.Position, &fetchAt, &t.Error, &t.OffList); err != nil {
		return Ticket{}, err
	}
	if err := json.Unmarshal([]byte(labels), &t.Labels); err != nil {
		return Ticket{}, fmt.Errorf("labels of %s#%d: %w", t.Repo, t.Number, err)
	}
	if err := json.Unmarshal([]byte(assignees), &t.Assignees); err != nil {
		return Ticket{}, fmt.Errorf("assignees of %s#%d: %w", t.Repo, t.Number, err)
	}
	t.Created, t.FetchedAt = unstamp(created), unstamp(fetchAt)
	return t, nil
}

// jsonList encodes a list of strings as a JSON array, never null.
func jsonList(v []string) (string, error) {
	if v == nil {
		v = []string{}
	}
	b, err := json.Marshal(v)
	return string(b), err
}
