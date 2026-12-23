// Package core holds Focus's commands and the state engine they share: it
// turns the events focus hook records into each session's state (plan.md,
// Architecture, Core and focus hook; Session state engine; K14), checks the
// workflow's finish signal (plan.md, Finish signals; K15), and records the
// prompts Focus sends.
package core

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Drivers are the agent drivers by name, such as "claude".
type Drivers map[string]agent.AgentDriver

// OutputLines is how much of a crashed agent's output a Failed session keeps.
const OutputLines = 40

// Recompute works out session id's state from its facts and stores it, with
// its reason, what it waits on and its summary, and returns the session as
// stored (plan.md, Session state engine; K14). focus hook runs it after
// every event, and the TUI's polling when time or GitHub changes a fact.
//
// The facts are the session's events since its prompt mark, through
// rules.FactsFrom; the stopped and done flags of the session row; and
// whether the branch's pull request merged, from the pull_requests cache.
// now closes the 30-second mid-turn window after a prompt.
//
// The read and the write are one transaction, so a recompute never stores a
// state worked out from fewer events than another process has since stored
// one from. When nothing changed, nothing is written.
//
// It also marks a wait that begins (waitKey). Every caller that finishes with
// the session then passes it to Alerts.Notify.
//
// The summary is read from the transcript before that transaction, so the
// write lock, which every other hook and the TUI wait on, is held for SQL
// only, never for a file read (finding F2 on #83).
func Recompute(ctx context.Context, st *store.Store, drivers Drivers, id string, now time.Time) (store.Session, error) {
	sum := readSummary(ctx, st, drivers, id)
	s, _, err := st.UpdateSessionReading(ctx, id, func(r store.Reader, ss *store.Session) error {
		return recompute(r, sum, ss, now)
	})
	if err != nil {
		return store.Session{}, fmt.Errorf("recompute session %s: %w", id, err)
	}
	return s, nil
}

func recompute(r store.Reader, sum transcriptSummary, ss *store.Session, now time.Time) error {
	mark := markOf(*ss)
	stored, err := r.EventsSince(ss.ID, mark.At)
	if err != nil {
		return err
	}
	evs := forMark(decode(stored), mark)
	f := rules.FactsFrom(rulesEvents(evs), mark, now)
	f.StoppedByUser = f.StoppedByUser || ss.Stopped
	f.MarkedDone = ss.Done

	pr, err := sessionPR(r.GetPR, *ss)
	if err != nil {
		return err
	}
	f.PRMerged = merged(pr)

	// The rules keep one pending permission, which any answer, release or
	// tool event clears. A session can hold several at once, so one still
	// held keeps it Blocked: permission after another is answered.
	held, err := r.HeldRequests(ss.ID)
	if err != nil {
		return err
	}
	pending := stillHeld(evs, held)
	if f.Permission == nil && len(pending) > 0 {
		f.Permission = &rules.PendingPermission{Tool: heldFrom(pending[0]).Tool}
		f.MidTurn, f.TurnEnded = true, false
	}

	// A finish check that could not tell keeps the session Blocked: unclear
	// until something settles it: a later check, or for pr, the TUI's poll
	// storing the pull request after the failure (plan.md, Finish signals).
	failed := failedCheck(evs)
	if failed != nil && !f.FinishSignal && finishOf(*ss) == config.FinishPR &&
		pr != nil && pr.Error == "" && pr.FetchedAt.After(failed.Time) {
		failed = nil
		if pr.State == string(codehost.Open) && rules.PRSignal(mark, &rules.PullRequest{Head: pr.HeadSHA}) {
			f.FinishSignal = true
		}
	}

	status := rules.Decide(f)
	hint := ""
	if failed != nil && !f.FinishSignal && idleWithoutSignal(status, f) {
		status = rules.Status{State: rules.Blocked, Reason: rules.Unclear}
		hint = checkHint(failed.Details)
	}

	was := *ss
	ss.State, ss.Reason = StateName(status.State), ReasonName(status.Reason)
	checking := idleWithoutSignal(status, f) && finishCheckRuns(evs, now)
	ss.WaitKey = waitKey(was, *ss, pending, checking, now)
	ss.Waiting = nil
	ss.LastOutput = ""
	if w, ok := waitingFor(status, f, evs, pending, hint, noHooksHint(*ss)); ok {
		ss.Waiting = mustJSON(w)
	}
	if status.State == rules.Failed {
		if e := lastCrash(evs); e != nil {
			ss.LastOutput = e.Details.Output
		}
	}
	if text, ok := sum.For(latestTranscript(evs)); ok {
		ss.Summary = text
	}
	return nil
}

// prGetter reads a branch's row of the pull_requests cache.
type prGetter func(repo, branch string) (store.PullRequest, error)

// sessionPR is the cached pull request of session s's branch, or nil.
func sessionPR(get prGetter, s store.Session) (*store.PullRequest, error) {
	if s.Repo == "" || s.Branch == "" {
		return nil, nil
	}
	p, err := get(s.Repo, s.Branch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &p, nil
}

// merged reports whether pr, which may be nil, has merged.
func merged(pr *store.PullRequest) bool {
	return pr != nil && (pr.Merged || pr.State == string(codehost.Merged))
}

// markOf is the session's prompt mark in the rules' terms.
func markOf(s store.Session) rules.Mark {
	return rules.Mark{At: s.PromptMark.At, PushedHead: s.PromptMark.PushedHead}
}

// finishOf is the session's finish signal; pr when the row names none.
func finishOf(s store.Session) config.Finish {
	if s.Finish == "" {
		return config.FinishPR
	}
	return config.Finish(s.Finish)
}

// idleWithoutSignal reports whether status is one a missing finish signal
// gave: Blocked: question after a turn ended (rule 10), Stopped after a
// clean exit (rule 9, not a stop from Focus), or Blocked: unclear (rule 11).
func idleWithoutSignal(status rules.Status, f rules.Facts) bool {
	switch {
	case status.State == rules.Blocked && (status.Reason == rules.Question || status.Reason == rules.Unclear):
		return true
	case status.State == rules.Stopped && !f.StoppedByUser:
		return true
	}
	return false
}

// activity are the events after which the finish signal must be checked
// again: a prompt, or the agent doing anything.
func activity(k rules.Kind) bool {
	switch k {
	case rules.KindPrompt, rules.KindResume, rules.KindTurnStarted, rules.KindTurnContinued, rules.KindToolStarted,
		rules.KindToolEnded, rules.KindPermissionRequest:
		return true
	}
	return false
}

// failedCheck is the latest finish check, if it could not tell and nothing
// has happened since that a new check would decide again.
func failedCheck(evs []decoded) *decoded {
	var failed *decoded
	for i := range evs {
		e := &evs[i]
		switch {
		case e.Read && (activity(e.Rules.Kind) || e.Rules.Kind == rules.KindFinishSignal):
			failed = nil
		case e.Kind == KindFinishCheck:
			failed = nil
			if e.Details.Error != "" {
				failed = e
			}
		}
	}
	return failed
}

// checked reports whether a finish check was recorded after the agent's
// latest activity, so another would find the same.
func checked(evs []decoded) bool {
	done := false
	for _, e := range evs {
		switch {
		case e.Read && activity(e.Rules.Kind):
			done = false
		case e.Kind == KindFinishCheck || (e.Read && e.Rules.Kind == rules.KindFinishSignal):
			done = true
		}
	}
	return done
}

// finishCheckRuns reports whether the hook that recorded the end of the
// agent's turn, or its clean exit, may still be checking the finish signal:
// no check is recorded since, and FinishCheckLimit hasn't passed.
func finishCheckRuns(evs []decoded, now time.Time) bool {
	if checked(evs) {
		return false
	}
	var ended time.Time
	for _, e := range evs {
		switch {
		case !e.Read:
		case activity(e.Rules.Kind):
			ended = time.Time{}
		case checksFinish(e.Rules.Kind, e.Rules.Exit):
			ended = e.Time
		}
	}
	return !ended.IsZero() && now.Sub(ended) < FinishCheckLimit
}

// checksFinish reports whether the hook that records an event of kind k,
// with exit for an exit, checks the finish signal: a turn that ended, or a
// clean exit.
func checksFinish(k rules.Kind, exit rules.Exit) bool {
	return k == rules.KindTurnEnded || (k == rules.KindExit && exit.Clean())
}

func checkHint(d Details) string {
	if d.Finish == "" || d.Finish == string(config.FinishPR) {
		return HintPRCheckFailed
	}
	return fmt.Sprintf("couldn't check the %s finish signal: %s", d.Finish, d.Error)
}

// waitingFor is what a Blocked or Failed session waits on; false for any
// other state.
// A permission names the oldest request still held, or else the latest
// asked. hint is why Focus can't tell, when a finish check failed, and noHooks
// the hint when no hook call came.
func waitingFor(status rules.Status, f rules.Facts, evs []decoded, held []store.Request, hint, noHooks string) (Waiting, bool) {
	var w Waiting
	switch status.State {
	case rules.Failed:
		if e := lastCrash(evs); e != nil {
			w.Exit = exitText(e.Details)
		}
		return w, true
	case rules.Blocked:
	default:
		return w, false
	}
	switch status.Reason {
	case rules.Question:
		w.Question = lastReply(evs)
	case rules.Permission:
		if len(held) > 0 {
			p := heldFrom(held[0])
			w.RequestID, w.Tool, w.ToolInput, w.OtherChoices, w.Held = p.RequestID, p.Tool, p.ToolInput, p.OtherChoices, true
		} else if e := last(evs, rules.KindPermissionRequest); e != nil {
			w.RequestID, w.Tool, w.ToolInput, w.OtherChoices = e.Details.RequestID, e.Details.Tool, e.Details.ToolInput, e.Details.OtherChoices
		}
	case rules.LimitOrLogin:
		if f.LimitOrLogin != nil {
			w.Limit = f.LimitOrLogin.Kind.String()
		}
		if e := last(evs, rules.KindLimitOrLogin); e != nil {
			w.Message = e.Details.Message
		}
	case rules.Unclear:
		w.Hint = hint
		switch {
		case hint != "":
		case resumedIdle(evs):
			w.Hint = HintResumed
		case heardFromAgent(evs):
			w.Hint = HintUnknown
		default:
			w.Hint = noHooks
		}
	}
	return w, true
}

// lastReply is what the agent said last at the end of its latest turn. Its
// idle notification, such as Claude Code's "Claude is waiting for your input" a
// minute later, says less, so its text stands in only when the turn ended
// without a reply, as after an interrupt.
func lastReply(evs []decoded) string {
	idle := ""
	for i := len(evs) - 1; i >= 0; i-- {
		e := evs[i]
		switch {
		case !e.Read:
		case activity(e.Rules.Kind):
			return idle
		case e.Rules.Kind == rules.KindTurnEnded && e.Details.Message != "":
			return e.Details.Message
		case e.Rules.Kind == rules.KindIdlePrompt && idle == "":
			idle = e.Details.Message
		}
	}
	return idle
}

// last is the latest event of one of the kinds.
func last(evs []decoded, kinds ...rules.Kind) *decoded {
	for i := len(evs) - 1; i >= 0; i-- {
		if !evs[i].Read {
			continue
		}
		for _, k := range kinds {
			if evs[i].Rules.Kind == k {
				return &evs[i]
			}
		}
	}
	return nil
}

// lastCrash is the latest exit that was a crash.
func lastCrash(evs []decoded) *decoded {
	for i := len(evs) - 1; i >= 0; i-- {
		if evs[i].Read && evs[i].Rules.Kind == rules.KindExit && evs[i].Rules.Exit.Crashed() {
			return &evs[i]
		}
	}
	return nil
}

func exitText(d Details) string {
	switch {
	case d.Hook == HookDispatch:
		return "didn't start"
	case d.Signal != "":
		return "killed by signal " + d.Signal
	case d.Status != nil:
		return fmt.Sprintf("exit status %d", *d.Status)
	}
	return "crashed"
}

// heardFromAgent reports whether any event came from the agent's hooks.
func heardFromAgent(evs []decoded) bool {
	for _, e := range evs {
		if e.Source == store.SourceAgent {
			return true
		}
	}
	return false
}

// resumedIdle reports whether Focus resumed the session without a prompt, and
// the agent has sent nothing since.
func resumedIdle(evs []decoded) bool {
	resumed := false
	for _, e := range evs {
		switch {
		case e.Read && e.Rules.Kind == rules.KindResume:
			resumed = true
		case e.Source == store.SourceAgent, e.Read && e.Rules.Kind == rules.KindPrompt:
			resumed = false
		}
	}
	return resumed
}

// transcriptSummary is a session's one-line summary, read through the
// agent's driver from the transcript at Path. Text is empty when there was
// none to read.
type transcriptSummary struct {
	Path, Text string
}

// For is the summary to store when path is the latest transcript an event
// names. false keeps the summary stored: there is no transcript yet, it
// can't be read or has no reply yet, or an event recorded since the summary
// was read names another transcript, whose own hook call reads it.
func (s transcriptSummary) For(path string) (string, bool) {
	if path == "" || path != s.Path || s.Text == "" {
		return "", false
	}
	return s.Text, true
}

// readSummary reads session id's summary from the latest transcript an
// event since its prompt mark names, outside any write transaction. Any
// failure reads none, which keeps the summary stored; the recompute that
// follows reports a store failure itself.
func readSummary(ctx context.Context, st *store.Store, drivers Drivers, id string) transcriptSummary {
	s, err := st.GetSession(ctx, id)
	if err != nil {
		return transcriptSummary{}
	}
	d := drivers[s.Agent]
	if d == nil {
		return transcriptSummary{}
	}
	// Only the newest event to name a transcript is read, so a long turn's
	// events aren't read and decoded here as well as in the recompute.
	p, err := st.LatestText(ctx, id, s.PromptMark.At, "transcript_path")
	if err != nil || p == "" {
		return transcriptSummary{}
	}
	text, err := d.Summary(p)
	if err != nil {
		return transcriptSummary{}
	}
	return transcriptSummary{Path: p, Text: text}
}

// latestTranscript is the transcript path the latest event to name one
// names, or "".
func latestTranscript(evs []decoded) string {
	for i := len(evs) - 1; i >= 0; i-- {
		if p := evs[i].Details.TranscriptPath; p != "" {
			return p
		}
	}
	return ""
}
