package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Outside is what focus hook does with a call from a session started outside
// Focus (plan.md K13): it records where the session runs, and its state by the
// same rules as any session's. There is no finish signal, no stop and no
// mark-done, so the state is Working or Blocked. It notifies about a new wait
// as for any session, holds no permission request and uses no network.
type Outside struct {
	Store   *store.Store
	Drivers Drivers
	// Agent finds the agent's process. Only a session with a terminal counts
	// (Phase 4 plan decision 6): one whose process has none isn't recorded.
	Agent func() (process.Process, error)
	// Terminal describes the terminal of the agent's process. It is asked only
	// for a new row, and when the process changed.
	Terminal func(process.Process) (OutsideTerminal, error)
	// Places finds where in git a folder is; workspace.Git does.
	Places Places
	// Alerts notifies the developer about a wait that begins; nil never does.
	Alerts *Alerts
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// OutsideTerminal is the terminal an outside session runs in.
type OutsideTerminal struct {
	// Program is $TERM_PROGRAM, BundleID the app's bundle ID, TTY the tty's
	// path, and ITermSession iTerm2's session UUID.
	Program, BundleID, TTY, ITermSession string
}

// Places finds where in git a folder is.
type Places interface {
	Place(dir string) (workspace.Place, error)
}

// OutsideResult is what Outside.Record did, for the log.
type OutsideResult struct {
	Session store.OutsideSession
	// Changed says the developer sees a difference; Ended that the session
	// ended and its row is gone.
	Changed, Ended bool
	// Problems are what it carried on past, such as a git that failed.
	Problems []string
}

// Record records a hook call of the agent named name, as its driver parsed it.
//
// A session gets its row at its first event that says what it is doing, which
// is its first prompt unless Focus was installed meanwhile, and loses it when
// the agent exits. After /clear or /resume the same process goes on under
// another session ID: the first prompt there replaces the row, and the link to
// a ticket stays (store.UpsertOutside). An exit before that prompt deletes the
// row too, though it names the new ID.
func (o *Outside) Record(ctx context.Context, name string, e agent.Event) (OutsideResult, error) {
	var res OutsideResult
	if e.Kind == 0 {
		return res, nil // it says nothing about the state
	}
	cur, err := o.Store.GetOutside(ctx, name, e.AgentSessionID)
	found := err == nil
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return res, err
	}

	p, err := o.Agent()
	known := err == nil
	switch {
	case !known && !found:
		return res, fmt.Errorf("find the agent's process: %w", err)
	case !known:
		// The row says where the session runs; its state still counts.
		res.Problems = append(res.Problems, "find the agent's process: "+err.Error())
	case p.TTY == 0:
		return res, nil
	}

	if e.Kind == rules.KindExit {
		if known {
			// The process's row goes whatever its session ID: after /clear or
			// /resume it has the old one until the next prompt. A row with
			// this session ID may be another process's, with the same
			// conversation open, and stays.
			cur, err = o.Store.DeleteOutsideProcess(ctx, name, store.OutsideProcess{PID: p.PID, Started: p.Started})
		} else {
			err = o.Store.DeleteOutside(ctx, name, e.AgentSessionID)
		}
		if errors.Is(err, store.ErrNotFound) {
			return res, nil
		}
		if err == nil {
			res.Session, res.Ended = cur, true
		}
		return res, err
	}

	same := found && (!known || p.Same(cur.PID, cur.PIDStarted))
	var term OutsideTerminal
	if !same {
		if term, err = o.Terminal(p); err != nil {
			return res, fmt.Errorf("find the agent's terminal: %w", err)
		}
	}
	moved := !found || e.Cwd != "" && e.Cwd != cur.Folder
	folder := e.Cwd
	if folder == "" {
		folder = cur.Folder
	}
	var place workspace.Place
	readPlace, unread := folder != "" && (moved || endsTurn(e.Kind)), false
	if readPlace {
		if place, err = o.Places.Place(folder); err != nil {
			res.Problems = append(res.Problems, "read the folder's git worktree: "+err.Error())
			// A folder it has moved to must not show the last one's branch, but
			// the session stays in its project until git can be read there
			// (OutsideProject).
			readPlace, unread = moved, true
		}
	}
	summary := ""
	// The summary changes with each message between two tools, so reading it
	// at a tool's event would reload the TUI all through a turn.
	if d := o.Drivers[name]; d != nil && e.TranscriptPath != "" && !(found && toolEvent(e.Kind)) {
		// As for any session, one that can't be read keeps the last one.
		summary, _ = d.Summary(e.TranscriptPath)
	}

	var proc store.OutsideProcess
	if known {
		proc = store.OutsideProcess{PID: p.PID, Started: p.Started}
	}
	at := o.now()
	res.Session, res.Changed, err = o.Store.UpsertOutside(ctx, name, e.AgentSessionID, proc,
		func(s *store.OutsideSession, was store.OutsideBefore) error {
			if was.Replaces && !startsTurn(e.Kind) {
				// A late event of the conversation that /clear left behind.
				return store.ErrSkip
			}
			if !was.Found && found {
				return store.ErrSkip // it ended meanwhile
			}
			before := *s
			if !same {
				s.Terminal, s.TerminalBundle, s.TTY, s.ITermSession = term.Program, term.BundleID, term.TTY, term.ITermSession
			}
			if readPlace {
				s.Folder, s.WorktreePath, s.CheckoutPath, s.Branch = folder, place.Worktree, place.Checkout, place.Branch
				s.PlaceUnread = unread
			}
			if summary != "" {
				s.Summary = summary
			}
			if e.Kind == rules.KindTurnEnded && e.Message != "" {
				s.LastOutput = e.Message
			}
			decideOutside(s, e, at)
			s.WaitKey = outsideWaitKey(before, *s, at)
			return nil
		})
	if err == nil {
		o.Alerts.NotifyOutside(ctx, res.Session)
	}
	return res, err
}

func (o *Outside) now() time.Time {
	if o.Now == nil {
		return time.Now()
	}
	return o.Now()
}

// endsTurn reports whether the agent waits for input after an event of kind k.
func endsTurn(k rules.Kind) bool {
	return k == rules.KindTurnEnded || k == rules.KindIdlePrompt || k == rules.KindLimitOrLogin
}

// startsTurn reports whether k starts a turn, on a prompt or by the agent itself.
func startsTurn(k rules.Kind) bool {
	return k == rules.KindTurnStarted || k == rules.KindTurnContinued
}

func toolEvent(k rules.Kind) bool { return k == rules.KindToolStarted || k == rules.KindToolEnded }

// outsideEvent is one of the events an outside session's state is worked out
// from, as its row keeps them.
type outsideEvent struct {
	Time    time.Time `json:"time"`
	Kind    string    `json:"kind"`
	Details Details   `json:"details"`
}

// decideOutside adds e to the events s keeps, and works out its state from
// them as recompute does for a session of Focus's.
func decideOutside(s *store.OutsideSession, e agent.Event, at time.Time) {
	var kept []outsideEvent
	if json.Unmarshal(s.Events, &kept) != nil {
		kept = nil // none yet; or unreadable, which the next events make right
	}
	evs := outsideEvents(kept)
	if next, ok := keepOutside(evs, e.Kind); ok {
		// What the row may hold (Phase 4 plan decision 10): what the session
		// waits on. Neither the prompt, nor a tool's input or result.
		d := Details{}
		switch e.Kind {
		case rules.KindPermissionRequest:
			d.RequestID, d.Tool, d.ToolInput, d.OtherChoices = e.RequestID, e.Tool, e.ToolInput, e.OtherChoices
		case rules.KindTurnEnded, rules.KindIdlePrompt:
			d.Message = e.Message
		case rules.KindLimitOrLogin:
			d.Message, d.Limit = e.Message, limitNames[e.Limit]
		}
		kept = kept[:0]
		for _, k := range next {
			kept = append(kept, outsideEvent{Time: k.Time, Kind: k.Kind, Details: k.Details})
		}
		kept = append(kept, outsideEvent{Time: at.UTC(), Kind: kindNames[e.Kind], Details: d})
		s.Events = mustJSON(kept)
		evs = outsideEvents(kept)
	}
	f := rules.FactsFrom(rulesEvents(evs), rules.Mark{}, at)
	status := rules.Decide(f)
	s.State, s.Reason = StateName(status.State), ReasonName(status.Reason)
	s.Waiting = nil
	if w, ok := waitingFor(status, f, evs, nil, "", ""); ok {
		s.Waiting = mustJSON(w)
	}
}

// outsideEvents reads the kept events as recompute reads stored ones.
func outsideEvents(kept []outsideEvent) []decoded {
	evs := make([]store.Event, len(kept))
	for i, k := range kept {
		evs[i] = store.Event{Time: k.Time, Source: store.SourceAgent, Kind: k.Kind, Details: mustJSON(k.Details)}
	}
	return decode(evs)
}

// keepOutside is what the rules still need of evs once an event of kind k
// comes after them: the turn's start, and a limit it hit, which only the next
// turn clears. Any other event is overruled by the one after it
// (rules.FactsFrom), and goes. false means the event adds nothing, so evs stay
// as they are: another tool event, or an idle prompt after the turn ended,
// which would only hide the agent's question.
func keepOutside(evs []decoded, k rules.Kind) ([]decoded, bool) {
	if startsTurn(k) {
		return nil, true
	}
	if len(evs) > 0 {
		last := evs[len(evs)-1].Rules.Kind
		if toolEvent(k) && toolEvent(last) || k == rules.KindIdlePrompt && endsTurn(last) {
			return evs, false
		}
	}
	var out []decoded
	for _, e := range evs {
		if startsTurn(e.Rules.Kind) || e.Rules.Kind == rules.KindLimitOrLogin && k != rules.KindLimitOrLogin {
			out = append(out, e)
		}
	}
	return out, true
}
