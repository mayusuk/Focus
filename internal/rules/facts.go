package rules

import "time"

// Kind is what an event says happened. The agent drivers and focus hook map
// each agent's own hook events into these, so the rules never see
// agent-specific names (plan.md, Session state engine, the facts table).
type Kind int

const (
	// Focus's own events.

	// KindPrompt: Focus sent the agent a prompt, the first one, a reply or a
	// follow-up. It starts the rules again, and counts as mid-turn for
	// PromptWindow or until the agent's first hook event after it.
	KindPrompt Kind = iota + 1
	// KindResume: Focus resumed a Stopped or Failed session. It starts the
	// rules again.
	KindResume
	// KindStop: the developer stopped the session from Focus.
	KindStop
	// KindPermissionAnswered: the developer approved or denied the pending
	// permission from the panel.
	KindPermissionAnswered
	// KindPermissionReleased: Focus released a held permission request,
	// so the agent's own dialog took over. Focus no longer records it, as
	// that dialog still waits on the developer (rule 5); stores written by
	// an earlier Focus may still hold such events.
	KindPermissionReleased
	// KindFinishSignal: focus hook checked the workflow's finish signal and
	// it was given. It counts only since the latest prompt.
	KindFinishSignal

	// The agent's events, from its hooks or from focus done.

	// KindTurnStarted: the agent took a prompt and started a turn. The
	// prompt may be Focus's or one the developer typed while attached, so a
	// finish signal before it no longer counts.
	KindTurnStarted
	// KindTurnContinued: the agent started a turn by itself, on no one's
	// prompt, such as when a task it ran in the background finished. It is
	// mid-turn, but still on the latest prompt, so a finish signal given since
	// that prompt still counts.
	KindTurnContinued
	// KindToolStarted: the agent is about to run a tool.
	KindToolStarted
	// KindToolEnded: a tool the agent ran finished.
	KindToolEnded
	// KindPermissionRequest: the agent asks permission to use Event.Tool.
	KindPermissionRequest
	// KindTurnEnded: the agent finished its turn.
	KindTurnEnded
	// KindIdlePrompt: the agent says it is idle, waiting for input, such as
	// after an interrupt, when no turn-ended event comes. It counts as the
	// turn ending.
	KindIdlePrompt
	// KindLimitOrLogin: the agent's turn stopped on Event.Limit.
	KindLimitOrLogin
	// KindAgentDone: the agent ran focus done.
	KindAgentDone

	// The session host's events.

	// KindExit: the agent ended, as Event.Exit says.
	KindExit
)

// fromAgent reports whether the event comes from the agent or its session
// host, rather than from Focus. The first such event after a prompt closes
// the prompt's mid-turn window.
func (k Kind) fromAgent() bool { return k >= KindTurnStarted }

// Event is one thing that happened to a session, in this package's terms.
type Event struct {
	Time time.Time
	Kind Kind
	// Tool is the tool a KindPermissionRequest asks for.
	Tool string
	// Limit is what a KindLimitOrLogin hit.
	Limit LimitKind
	// Exit is how a KindExit ended.
	Exit Exit
}

// Mark is taken whenever a prompt goes in: its time, and the session
// branch's pushed head then (plan.md K15). PushedHead is empty when nothing
// was pushed.
type Mark struct {
	At         time.Time
	PushedHead string
}

// PromptWindow is how long a prompt Focus sent counts as mid-turn before the
// agent's first hook event arrives.
const PromptWindow = 30 * time.Second

// FactsFrom builds a session's facts from its events, oldest first, and its
// prompt mark. now closes the prompt's mid-turn window.
//
// Events before the mark are ignored. A prompt or a resume starts the facts
// again, so only events since the latest of them count: the turn,
// permission, limit and finish-signal facts, and the stop and exit facts
// that a resume or follow-up clears. A turn starting clears the last turn's
// facts and the finish signal, since it starts on a prompt too, such as one
// the developer typed while attached. A permission stays pending from its
// request until it is answered, released, the next tool event, or the end of
// the turn. A crash is never downgraded by a clean exit after it.
//
// FactsFrom leaves MarkedDone and PRMerged to the caller, who knows them from
// the session and its pull request. The caller may also OR the session's
// stopped flag into StoppedByUser.
func FactsFrom(events []Event, mark Mark, now time.Time) Facts {
	var f Facts
	// The prompt's mid-turn window: open from the mark's prompt until the
	// agent's first event after it.
	windowOpen := !mark.At.IsZero()
	windowFrom := mark.At
	for _, e := range events {
		if e.Time.Before(mark.At) {
			continue
		}
		if e.Kind.fromAgent() {
			windowOpen = false
		}
		switch e.Kind {
		case KindPrompt:
			f = Facts{}
			windowOpen, windowFrom = true, e.Time
		case KindResume:
			f = Facts{}
			windowOpen = false
		case KindStop:
			f.StoppedByUser = true
		case KindPermissionAnswered, KindPermissionReleased:
			f.Permission = nil
		case KindFinishSignal:
			f.FinishSignal = true
		case KindTurnStarted:
			// A turn starts on a prompt, which may be one the developer typed
			// while attached rather than one Focus sent. A finish signal
			// given before it is not since the latest prompt (US2.5).
			f.MidTurn, f.TurnEnded = true, false
			f.Permission, f.LimitOrLogin = nil, nil
			f.FinishSignal = false
		case KindTurnContinued:
			f.MidTurn, f.TurnEnded = true, false
			f.Permission, f.LimitOrLogin = nil, nil
		case KindToolStarted, KindToolEnded:
			f.MidTurn, f.TurnEnded = true, false
			f.Permission = nil
		case KindPermissionRequest:
			f.MidTurn, f.TurnEnded = true, false
			f.Permission = &PendingPermission{Tool: e.Tool}
		case KindTurnEnded, KindIdlePrompt:
			f.MidTurn, f.TurnEnded = false, true
			f.Permission = nil
		case KindLimitOrLogin:
			f.MidTurn, f.TurnEnded = false, true
			f.Permission = nil
			f.LimitOrLogin = &Limit{Kind: e.Limit}
		case KindAgentDone:
			// A finish signal for a done workflow; DoneSignal reads it.
		case KindExit:
			f.MidTurn = false
			f.Permission = nil
			if !f.Exit.Crashed() {
				f.Exit = e.Exit
			}
		}
	}
	if windowOpen && now.Sub(windowFrom) < PromptWindow {
		f.MidTurn = true
	}
	return f
}
