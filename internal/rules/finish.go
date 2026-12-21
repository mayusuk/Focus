package rules

// The workflow finish signals, compared against the prompt mark (plan.md,
// Finish signals; K15). There is no commit signal: agents often commit
// mid-task and then ask a question.

// PullRequest is the open pull request for a session's branch.
type PullRequest struct {
	// Head is the commit the pull request's branch points at.
	Head string
}

// PRSignal reports the pr signal: a pull request exists for the branch and
// its head differs from the pushed head at the mark. At the first prompt
// nothing was pushed, so any pull request counts; after a follow-up, new
// commits must reach the open pull request. pr is nil when the branch has
// none.
func PRSignal(mark Mark, pr *PullRequest) bool {
	if pr == nil {
		return false
	}
	return mark.PushedHead == "" || pr.Head != mark.PushedHead
}

// PushSignal reports the push signal: the branch's pushed head differs from
// the pushed head at the mark. pushedHead is empty when nothing is pushed.
func PushSignal(mark Mark, pushedHead string) bool {
	return pushedHead != "" && pushedHead != mark.PushedHead
}

// DoneSignal reports the done signal: the agent ran focus done after the
// mark. events are oldest first, as for FactsFrom, and a prompt, resume or
// turn start after the mark starts the count again: the agent runs focus
// done in the turn it finishes, after that turn's prompt.
func DoneSignal(events []Event, mark Mark) bool {
	done := false
	for _, e := range events {
		if e.Time.Before(mark.At) {
			continue
		}
		switch e.Kind {
		case KindPrompt, KindResume, KindTurnStarted:
			done = false
		case KindAgentDone:
			done = true
		}
	}
	return done
}
