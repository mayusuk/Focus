package rules

// ExitKind says whether and how the agent ended.
type ExitKind int

const (
	// NotExited: the agent is still running, as far as Focus knows.
	NotExited ExitKind = iota
	// ExitedClean: the agent exited without an error, or its pane vanished
	// in a restart.
	ExitedClean
	// ExitedCrashed: the agent exited with an error or crashed.
	ExitedCrashed
)

// Exit is how the agent ended, if it has.
type Exit struct {
	Kind ExitKind
	// Status is the exit status of a crashed agent, as tmux reports it.
	Status int
}

// Crashed reports whether the agent exited with an error or crashed.
func (e Exit) Crashed() bool { return e.Kind == ExitedCrashed }

// Clean reports whether the agent exited without an error, or vanished in a
// restart.
func (e Exit) Clean() bool { return e.Kind == ExitedClean }

// PendingPermission is a permission prompt the agent waits on.
type PendingPermission struct {
	// Tool is the tool the agent asks to use.
	Tool string
}

// LimitKind is what stopped the agent: a usage limit or a login problem.
// The names are Focus's own; drivers map their agent's errors into them.
type LimitKind int

const (
	UsageLimit LimitKind = iota
	LoginExpired
	Billing
)

// String names the limit for a Blocked row's detail.
func (k LimitKind) String() string {
	switch k {
	case UsageLimit:
		return "usage limit"
	case LoginExpired:
		return "login expired"
	case Billing:
		return "billing"
	}
	return "limit(?)"
}

// Limit is a usage limit or expired login the agent hit.
type Limit struct {
	Kind LimitKind
}

// Facts are what Decide decides from (plan.md, Session state engine).
// FactsFrom builds the event facts; the caller adds StoppedByUser,
// MarkedDone and PRMerged from the session and its pull request.
type Facts struct {
	// StoppedByUser: the developer stopped the session from Focus.
	StoppedByUser bool
	// MarkedDone: the developer marked the session done.
	MarkedDone bool
	// PRMerged: the session's pull request has merged.
	PRMerged bool
	// MidTurn: the agent is producing output or running tools, or Focus
	// sent it a prompt moments ago.
	MidTurn bool
	// Exit is how the agent ended, if it has.
	Exit Exit
	// Permission is the permission prompt waiting, or nil.
	Permission *PendingPermission
	// LimitOrLogin is the usage limit or login problem the agent hit, or nil.
	LimitOrLogin *Limit
	// TurnEnded: the agent finished its turn and waits for input.
	TurnEnded bool
	// FinishSignal: the workflow's finish signal came since the latest prompt.
	FinishSignal bool
}

// Idle reports whether the turn ended, or the agent ended cleanly.
func (f Facts) Idle() bool { return f.TurnEnded || f.Exit.Clean() }

// Decide returns a session's status from its facts. Its cases are the
// spec's Session state rules, in order; the first that matches wins.
func Decide(f Facts) Status {
	switch {
	case f.StoppedByUser: // 1
		return status(Stopped)
	case f.MarkedDone: // 2
		return status(Done)
	case f.PRMerged && !f.MidTurn: // 3
		return status(Done)
	case f.Exit.Crashed(): // 4
		return status(Failed)
	case f.Permission != nil: // 5
		return blocked(Permission)
	case f.LimitOrLogin != nil: // 6
		return blocked(LimitOrLogin)
	case f.MidTurn: // 7
		return status(Working)
	case f.Idle() && f.FinishSignal: // 8
		return status(ReadyForReview)
	case f.Exit.Clean(): // 9
		return status(Stopped)
	case f.TurnEnded: // 10
		return blocked(Question)
	default: // 11
		return blocked(Unclear)
	}
}
