// Package rules holds the spec's Session state rules as pure functions:
// Decide, the ticket group state, the facts it decides from, and the
// finish-signal comparisons (spec.md, Session state rules; plan.md, Session
// state engine and Finish signals). It does no I/O, so every rule tests as a
// plain function.
package rules

// State is one of the six session states (FR-012). There is no Unknown
// state: rule 11 covers it with Blocked: unclear.
type State int

const (
	Working State = iota
	Blocked
	ReadyForReview
	Done
	Failed
	Stopped
)

// String is the state as the TUI and focus status show it.
func (s State) String() string {
	switch s {
	case Working:
		return "Working"
	case Blocked:
		return "Blocked"
	case ReadyForReview:
		return "Ready for review"
	case Done:
		return "Done"
	case Failed:
		return "Failed"
	case Stopped:
		return "Stopped"
	}
	return "State(?)"
}

// Reason says why a session is Blocked. Every other state has NoReason.
type Reason int

const (
	NoReason Reason = iota
	Permission
	LimitOrLogin
	Question
	Unclear
)

// String is the reason as a Blocked row shows it, or "" for NoReason.
func (r Reason) String() string {
	switch r {
	case NoReason:
		return ""
	case Permission:
		return "permission"
	case LimitOrLogin:
		return "limit or login"
	case Question:
		return "question"
	case Unclear:
		return "unclear"
	}
	return "reason(?)"
}

// Status is a state with its reason.
type Status struct {
	State  State
	Reason Reason
}

// String is the status as the TUI and focus status show it, such as
// "Working" or "Blocked: permission".
func (s Status) String() string {
	if s.Reason == NoReason {
		return s.State.String()
	}
	return s.State.String() + ": " + s.Reason.String()
}

func blocked(r Reason) Status { return Status{State: Blocked, Reason: r} }

func status(s State) Status { return Status{State: s} }
