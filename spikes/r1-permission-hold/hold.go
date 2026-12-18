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
//
// Wait takes an answer by claiming it (see Store.claim). Before it gives up
// it withdraws the held request and then claims one last time, so an answer
// written while the request was still held is always delivered: that is the
// promise Store.Answer makes when it succeeds.
func (s Store) Wait(ctx context.Context, p Pending, interval, hold time.Duration) Outcome {
	deadline := time.NewTimer(hold)
	defer deadline.Stop()
	tick := time.NewTicker(interval)
	defer tick.Stop()
	giveUp := func(reason string) Outcome {
		s.withdraw(p.ID)
		// One last look, so an answer written right before the withdraw counts.
		if a, ok := s.claim(p.ID); ok {
			return Outcome{Decision: a.Decision, Note: a.Note, Reason: "answered"}
		}
		return Outcome{Decision: Release, Reason: reason}
	}
	for {
		if a, ok := s.claim(p.ID); ok {
			return Outcome{Decision: a.Decision, Note: a.Note, Reason: "answered"}
		}
		select {
		case <-ctx.Done():
			return giveUp("cancelled")
		case <-deadline.C:
			return giveUp("deadline")
		case <-tick.C:
		}
	}
}
