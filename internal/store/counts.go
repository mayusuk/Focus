package store

import (
	"context"
	"fmt"
	"sort"
)

// Tally is one project's counts as stored: its unarchived sessions by
// stored state, and its backlog.
type Tally struct {
	Project string
	// States counts the project's unarchived sessions by their stored state
	// name; a session not yet recomputed counts under "".
	States map[string]int
	// Backlog counts the project's cached tickets that no unarchived session
	// works on (FR-003): a dispatched ticket shows under its session instead,
	// and returns to the backlog when that session is archived.
	Backlog int
}

// Tallies returns every project's Tally that has an unarchived session or a
// cached ticket, by project name. It is one statement, so it reads one
// snapshot, and reads only the sessions' stored states, so it is cheap
// enough for focus status to run every second.
func (s *Store) Tallies(ctx context.Context) ([]Tally, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT project, 0, state, COUNT(*) FROM sessions WHERE archived = 0 GROUP BY project, state
		UNION ALL
		SELECT t.project, 1, '', COUNT(*) FROM tickets t
		WHERE NOT EXISTS (
			SELECT 1 FROM sessions s
			WHERE s.project = t.project AND s.archived = 0 AND s.repo = t.repo AND s.ticket_number = t.number)
		GROUP BY t.project`)
	if err != nil {
		return nil, fmt.Errorf("store: counts: %w", err)
	}
	defer rows.Close()
	byProject := map[string]*Tally{}
	for rows.Next() {
		var (
			project, state string
			ticket         bool
			n              int
		)
		if err := rows.Scan(&project, &ticket, &state, &n); err != nil {
			return nil, fmt.Errorf("store: counts: %w", err)
		}
		t := byProject[project]
		if t == nil {
			t = &Tally{Project: project, States: map[string]int{}}
			byProject[project] = t
		}
		if ticket {
			t.Backlog += n
		} else {
			t.States[state] += n
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("store: counts: %w", err)
	}
	out := make([]Tally, 0, len(byProject))
	for _, t := range byProject {
		out = append(out, *t)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Project < out[j].Project })
	return out, nil
}
