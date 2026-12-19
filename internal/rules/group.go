package rules

// GroupState returns the state of a ticket group from its sessions' states
// (FR-040). The group is Blocked if any session is Blocked, or Failed if any
// has failed; Blocked wins when both hold, and the group takes the first
// blocked session's reason. Otherwise it is Done once every session is Done,
// Ready for review once every session is ready for review or Done, and
// Working until then.
//
// A group with no sessions is Blocked: unclear, since Focus can't tell what
// it is doing.
func GroupState(sessions []Status) Status {
	if len(sessions) == 0 {
		return blocked(Unclear)
	}
	for _, s := range sessions {
		if s.State == Blocked {
			return blocked(s.Reason)
		}
	}
	allDone, allReady := true, true
	for _, s := range sessions {
		switch s.State {
		case Failed:
			return status(Failed)
		case Done:
		case ReadyForReview:
			allDone = false
		default:
			allDone, allReady = false, false
		}
	}
	switch {
	case allDone:
		return status(Done)
	case allReady:
		return status(ReadyForReview)
	default:
		return status(Working)
	}
}
