package core

import (
	"context"
	"fmt"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Count is how many sessions are in each state the status line and the
// projects view show (FR-002, FR-015). Blocked includes the failed
// sessions, and Failed says how many of them failed. Stopped and Done
// sessions, and a session not yet recomputed, are in none of them.
type Count struct {
	Working int
	Blocked int
	Failed  int
	Review  int
}

// ProjectCount is one project's Count, how many unarchived sessions it has
// in any state, those started outside Focus included, and its backlog: the
// cached tickets none of them works on or is linked to.
type ProjectCount struct {
	Project string
	Count
	Sessions int
	// Outside is how many of Sessions were started outside Focus.
	Outside int
	Backlog int
}

// Totals is the Count across all projects and Other, and each one's own, which
// add up to it.
type Totals struct {
	Count
	// Projects holds each project that has an unarchived session, an outside
	// session or a cached ticket, by name.
	Projects []ProjectCount
	// Other counts the outside sessions in no project, Other sessions in the
	// Projects view. Its Project is empty.
	Other ProjectCount
}

// Project returns the named project's counts, zero when it has nothing.
func (t Totals) Project(name string) ProjectCount {
	for _, p := range t.Projects {
		if p.Project == name {
			return p
		}
	}
	return ProjectCount{Project: name}
}

// Counts reads the counts from the sessions' stored states, those started
// outside Focus included (Phase 4 plan decision 7), and the cached
// tickets, in one query, so it is cheap enough to run every second.
// Archived sessions don't count, and their tickets count toward the
// backlog again.
func Counts(ctx context.Context, st *store.Store) (Totals, error) {
	tallies, err := st.Tallies(ctx)
	if err != nil {
		return Totals{}, err
	}
	var out Totals
	for _, t := range tallies {
		p := ProjectCount{Project: t.Project, Backlog: t.Backlog}
		p.Working = t.States[StateName(rules.Working)]
		p.Failed = t.States[StateName(rules.Failed)]
		p.Blocked = t.States[StateName(rules.Blocked)] + p.Failed
		p.Review = t.States[StateName(rules.ReadyForReview)]
		for _, n := range t.States {
			p.Sessions += n
		}
		// An outside session is only ever Working or Blocked.
		p.Working += t.Outside[StateName(rules.Working)]
		p.Blocked += t.Outside[StateName(rules.Blocked)]
		for _, n := range t.Outside {
			p.Outside += n
		}
		p.Sessions += p.Outside
		out.add(p.Count)
		if t.Project == "" {
			out.Other = p
			continue
		}
		out.Projects = append(out.Projects, p)
	}
	return out, nil
}

func (c *Count) add(o Count) {
	c.Working += o.Working
	c.Blocked += o.Blocked
	c.Failed += o.Failed
	c.Review += o.Review
}

// BlockedText is the blocked count as every view shows it: "Blocked 3 (1
// failed)", or "Blocked 3" when none failed (FR-015).
func (c Count) BlockedText() string {
	if c.Failed == 0 {
		return fmt.Sprintf("Blocked %d", c.Blocked)
	}
	return fmt.Sprintf("Blocked %d (%d failed)", c.Blocked, c.Failed)
}

// StatusLine is the counts as the status line shows them, in every view and
// in tmux's status bar while attached: "Blocked 3 (1 failed) · Review 2".
func (c Count) StatusLine() string {
	return fmt.Sprintf("%s · Review %d", c.BlockedText(), c.Review)
}

// StatusUnavailable is what focus status prints instead of the counts when
// it can't read them; the error goes to the log, never the status bar.
const StatusUnavailable = "Focus: status unavailable"
