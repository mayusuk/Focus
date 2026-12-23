package store

import (
	"context"
	"fmt"
	"sort"
)

// Tally is one project's counts as stored: its unarchived sessions by
// stored state, its outside sessions the same way, and its backlog.
type Tally struct {
	// Project is empty for the outside sessions in no project.
	Project string
	// States counts the project's unarchived sessions by their stored state
	// name; a session not yet recomputed counts under "".
	States map[string]int
	// Outside counts its outside sessions by their stored state name; nil when
	// it has none.
	Outside map[string]int
	// Backlog counts the project's cached tickets that no unarchived session
	// works on and no outside session is linked to (FR-003): such a ticket
	// shows under its session instead, and returns to the backlog when that
	// session is archived, or its link ends. Tickets kept
	// only for a session's row (OffList) never count. Store.Backlog lists
	// the same tickets.
	Backlog int
}

// Tallies returns every project's Tally that has an unarchived session, an
// outside session or a cached ticket, by project name. It is one statement, so it reads one
// snapshot, and reads only the sessions' stored states, so it is cheap
// enough for focus status to run every second.
func (s *Store) Tallies(ctx context.Context) ([]Tally, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT project, 0, state, COUNT(*) FROM sessions WHERE archived = 0 GROUP BY project, state
		UNION ALL
		SELECT t.project, 1, '', COUNT(*) FROM tickets t
		WHERE `+inBacklog+`
		GROUP BY t.project
		UNION ALL
		SELECT project, 2, state, COUNT(*) FROM outside_sessions GROUP BY project, state`)
	if err != nil {
		return nil, fmt.Errorf("store: counts: %w", err)
	}
	defer rows.Close()
	byProject := map[string]*Tally{}
	for rows.Next() {
		var (
			project, state string
			what, n        int
		)
		if err := rows.Scan(&project, &what, &state, &n); err != nil {
			return nil, fmt.Errorf("store: counts: %w", err)
		}
		t := byProject[project]
		if t == nil {
			t = &Tally{Project: project, States: map[string]int{}}
			byProject[project] = t
		}
		switch what {
		case 0:
			t.States[state] += n
		case 1:
			t.Backlog += n
		case 2:
			if t.Outside == nil {
				t.Outside = map[string]int{}
			}
			t.Outside[state] += n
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
