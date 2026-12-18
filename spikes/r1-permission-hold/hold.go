package main

import (
	"context"
	"time"
)

// Outcome is how a held request ended.
type Outcome struct {
	Decision Decision // Allow, Deny or Release
	Note     string   // the deny note, if any
	Reason   string   // "answered", "deadline" or "cancelled"
}

// Wait polls for the answer to held request p every interval until it comes,
// the hold deadline passes or ctx ends. A deadline or a cancel counts as a
// release: the hook exits without a decision, so if the agent is still there
// it falls back to its own permission dialog.
func (s Store) Wait(ctx context.Context, p Pending, interval, hold time.Duration) Outcome {
	deadline := time.NewTimer(hold)
	defer deadline.Stop()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	for {
		if a, ok := s.answerFor(p.SessionID, p.ID); ok {
			return Outcome{Decision: a.Decision, Note: a.Note, Reason: "answered"}
		}
		select {
		case <-ctx.Done():
			return Outcome{Decision: Release, Reason: "cancelled"}
		case <-deadline.C:
			// One last look, so an answer written right at the deadline counts.
			if a, ok := s.answerFor(p.SessionID, p.ID); ok {
				return Outcome{Decision: a.Decision, Note: a.Note, Reason: "answered"}
			}
			return Outcome{Decision: Release, Reason: "deadline"}
		case <-tick.C:
		}
	}
}
