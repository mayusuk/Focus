package core

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Hook is what focus hook and focus done do with each call: record the
// event, check the workflow's finish signal when the event calls for it, and
// recompute the session's state (plan.md, Architecture, focus hook). Apart
// from the pr signal's one code host call, everything it does is local.
type Hook struct {
	Store   *store.Store
	Drivers Drivers
	// Signals are the finish signals by name. A session whose signal is
	// missing here is never checked.
	Signals map[config.Finish]FinishSignal
	// Capture returns the last lines of a tmux target's pane, for a crashed
	// agent's last output. Nil leaves the output out.
	Capture func(target string, lines int) (string, error)
	// Pane says what a tmux target's pane is doing now, for a pane-died hook
	// that comes late. Nil can't tell.
	Pane func(target string) PaneState
	// Heads reads a worktree's heads without asking the remote, for the
	// prompt mark of a prompt the developer typed while attached. Nil takes
	// no such mark.
	Heads LocalHeads
	// StoreFirst recomputes and stores the session's state before a finish
	// check as well as after it, for a hook its agent may kill during the
	// check: the kill then loses only the finish signal. The state stored
	// meanwhile is the one with no signal, such as Blocked: question.
	StoreFirst bool
	// Alerts notifies the developer when the call leaves the session in a
	// new wait; nil doesn't. A state stored while the finish check runs, by
	// StoreFirst or by another process, is not notified about, since the
	// check may well change it.
	Alerts *Alerts
	// Now is the clock; time.Now when nil.
	Now func() time.Time
}

// PaneState is what a session's pane is doing.
type PaneState int

const (
	// PaneUnknown: tmux couldn't say.
	PaneUnknown PaneState = iota
	// PaneRuns: the program in it runs.
	PaneRuns
	// PaneDead: its program ended, and the pane is kept for its exit.
	PaneDead
	// PaneGone: there is no such pane.
	PaneGone
)

// LocalHeads reads a worktree's HEAD and its pushed head from local refs
// only; workspace.Git does.
type LocalHeads interface {
	LocalHeads(w workspace.Worktree) (local, pushed string, err error)
}

// Result is what a hook call did: the session as stored after it, and the
// problems it carried on past, such as a finish check that could not tell
// or output that could not be captured, for the log.
type Result struct {
	Session  store.Session
	Problems []string
}

func (h *Hook) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

// Agent records a hook call from the agent of session id, as its driver
// parsed it, with the agent's session ID when the session has none yet. A
// turn that ended, or an agent that exited cleanly, gets its
// finish signal checked before the recompute. A PermissionRequest to be held
// for the panel goes through Permission, which calls Agent.
//
// A turn that starts on a prompt the developer typed while attached, not on
// one Focus sent, takes a new prompt mark first, as Prompted does for
// Focus's own, so the finish signal must come again (FR-041, US2.5).
func (h *Hook) Agent(ctx context.Context, id string, e agent.Event) (Result, error) {
	at := h.now()
	var res Result
	if e.Kind == rules.KindTurnStarted {
		if err := h.markTyped(ctx, id, at, &res); err != nil {
			return res, err
		}
	}
	if _, err := h.Store.AppendAgentEvent(ctx, AgentEvent(id, e, at), e.AgentSessionID); err != nil {
		return res, err
	}
	if checksFinish(e.Kind, e.Exit) {
		if err := h.checkFinish(ctx, id, &res); err != nil {
			return res, err
		}
	}
	return h.recompute(ctx, id, res)
}

// PaneDied records the exit tmux reported for session id's pane, from its
// pane-died hook's #{pane_dead_status} and #{pane_dead_signal}: a crash when
// the status is not 0 or a signal ended the agent, with the pane's last
// OutputLines lines for the Failed row. A clean exit gets the finish signal
// checked.
//
// tmux runs the hook in the background, and names only the session, so the
// exit may be of a pane that Resume has replaced since. Nothing is recorded
// for such an exit, which shows in one of three ways:
//   - the session's pane runs, so the exit isn't its agent's;
//   - the session was resumed and its pane is gone: Resume clears the old
//     pane, records the resume and only then starts the new one, whose own
//     pane stays when it dies;
//   - a resume was recorded after this looked at the pane (exited).
func (h *Hook) PaneDied(ctx context.Context, id, status, signal string) (Result, error) {
	exit, code, err := ParseExit(status, signal)
	if err != nil {
		return Result{}, err
	}
	s, err := h.Store.GetSession(ctx, id)
	if err != nil {
		return Result{}, err
	}
	// Read before the pane, so a resume after the look at it is a newer one.
	resume, err := h.latestResume(ctx, id)
	if err != nil {
		return Result{}, err
	}
	if h.Pane != nil {
		pane := h.Pane(targetOf(s))
		if pane == PaneRuns || pane == PaneGone && resume != 0 {
			return Result{Session: s, Problems: []string{problemStartedAgain}}, nil
		}
	}
	return h.exited(ctx, id, "pane-died", exit, code, strings.TrimSpace(signal), resume)
}

// problemStartedAgain is logged for an exit of an agent a resume replaced.
const problemStartedAgain = "ignored: the session's agent has been started again since"

// errResumedSince stops exited's write when a newer resume is recorded.
var errResumedSince = errors.New("resumed since")

// latestResume is the event ID of session id's latest resume, or 0.
func (h *Hook) latestResume(ctx context.Context, id string) (int64, error) {
	evs, err := h.Store.EventsSince(ctx, id, time.Time{})
	return latestResume(evs), err
}

func latestResume(evs []store.Event) int64 {
	var id int64
	for _, e := range evs {
		if e.Kind == kindNames[rules.KindResume] {
			id = max(id, e.ID)
		}
	}
	return id
}

// exited records an exit of session id's agent, found by hook (tmux's
// pane-died, or the poller's start-up check), as PaneDied describes. resume
// is latestResume from before the exit was found: when a newer one has been
// recorded, the exit is the old agent's, and nothing is recorded. The check
// and the write are one transaction, as a resume's record is.
func (h *Hook) exited(ctx context.Context, id, hook string, exit rules.Exit, code *int, signal string, resume int64) (Result, error) {
	s, err := h.Store.GetSession(ctx, id)
	if err != nil {
		return Result{}, err
	}
	var res Result
	output := ""
	if exit.Crashed() && h.Capture != nil {
		out, err := h.Capture(targetOf(s), OutputLines)
		if err != nil {
			res.Problems = append(res.Problems, "capture the last output: "+err.Error())
		}
		output = lastLines(out, OutputLines)
	}
	_, err = h.Store.UpdateSessionWriting(ctx, id, func(w store.Writer, _ *store.Session) error {
		evs, err := w.EventsSince(id, time.Time{})
		if err != nil {
			return err
		}
		if latestResume(evs) != resume {
			return errResumedSince
		}
		return w.AppendEvent(exitEvent(id, hook, exit, code, signal, output, h.now()))
	})
	if errors.Is(err, errResumedSince) {
		s, err := h.Store.GetSession(ctx, id)
		return Result{Session: s, Problems: []string{problemStartedAgain}}, err
	}
	if err != nil {
		return res, err
	}
	if exit.Clean() {
		if err := h.checkFinish(ctx, id, &res); err != nil {
			return res, err
		}
	}
	return h.recompute(ctx, id, res)
}

// targetOf is the session's tmux target. One with none stored, as when its
// first start failed, has its ID, which is what the host names it by.
func targetOf(s store.Session) string {
	if s.TmuxTarget == "" {
		return s.ID
	}
	return s.TmuxTarget
}

// Done records that the agent of session id ran focus done, which the done
// finish signal reads at the end of the turn.
func (h *Hook) Done(ctx context.Context, id string) (Result, error) {
	e := store.Event{Session: id, Time: h.now(), Source: store.SourceAgent, Kind: kindNames[rules.KindAgentDone],
		Details: mustJSON(Details{Hook: "focus done"})}
	if _, err := h.Store.AppendEvent(ctx, e); err != nil {
		return Result{}, err
	}
	return h.recompute(ctx, id, Result{})
}

func (h *Hook) recompute(ctx context.Context, id string, res Result) (Result, error) {
	s, err := Recompute(ctx, h.Store, h.Drivers, id, h.now())
	res.Session = s
	switch {
	case err != nil:
	case h.Signals[finishOf(s)] == nil:
		h.Alerts.notify(ctx, s) // no check runs that could change the wait
	default:
		h.Alerts.Notify(ctx, s)
	}
	return res, err
}

// checkFinish checks the session's finish signal and records what it found:
// a finish-signal event when it was given, and otherwise a finish-check
// event, with the error when the check could not tell. It checks only when
// that could change something: not for a session stopped or marked done, not
// once the signal was given since the mark, and not twice for one idle spell
// (a Stop, then SessionEnd, then pane-died). Only store errors are returned.
//
// The pr check can take seconds, and a prompt can take a new mark meanwhile.
// What the check found holds only for the mark it read, so its event names
// that mark, which forMark compares, and is stamped with the time the check
// started, so a prompt or turn start during the check sorts after it
// (finding F1 on #83).
func (h *Hook) checkFinish(ctx context.Context, id string, res *Result) error {
	started := h.now()
	s, err := h.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	finish := finishOf(s)
	sig := h.Signals[finish]
	if sig == nil || s.Stopped || s.Done {
		return nil
	}
	mark := markOf(s)
	stored, err := h.Store.EventsSince(ctx, id, mark.At)
	if err != nil {
		return err
	}
	evs := forMark(decode(stored), mark)
	if rules.FactsFrom(rulesEvents(evs), mark, started).FinishSignal || checked(evs) {
		return nil
	}
	if h.StoreFirst {
		if _, err := Recompute(ctx, h.Store, h.Drivers, id, started); err != nil {
			return err
		}
	}
	given, err := sig.Given(ctx, s)
	markAt := mark.At
	d := Details{Finish: string(finish), Mark: &markAt}
	var e store.Event
	switch {
	case err != nil:
		d.Error = err.Error()
		res.Problems = append(res.Problems, fmt.Sprintf("check the %s finish signal: %v", finish, err))
		e = store.Event{Session: id, Time: started, Source: store.SourceFocus, Kind: KindFinishCheck, Details: mustJSON(d)}
	case given:
		e = FocusEvent(id, rules.KindFinishSignal, d, started)
	default:
		e = store.Event{Session: id, Time: started, Source: store.SourceFocus, Kind: KindFinishCheck, Details: mustJSON(d)}
	}
	_, err = h.Store.AppendEvent(ctx, e)
	return err
}

// ParseExit reads tmux's #{pane_dead_status} and #{pane_dead_signal}. tmux
// gives the status when the program exited and the signal when one killed
// it; the other is empty. Both empty is an exit Focus can't read, which
// counts as clean, as a pane lost in a restart does.
func ParseExit(status, signal string) (rules.Exit, *int, error) {
	status, signal = strings.TrimSpace(status), strings.TrimSpace(signal)
	var code *int
	if status != "" {
		n, err := strconv.Atoi(status)
		if err != nil || n < 0 {
			return rules.Exit{}, nil, fmt.Errorf("exit status %q is not a number", status)
		}
		code = &n
	}
	switch {
	case signal != "":
		e := rules.Exit{Kind: rules.ExitedCrashed}
		if code != nil {
			e.Status = *code
		}
		return e, code, nil
	case code != nil && *code != 0:
		return rules.Exit{Kind: rules.ExitedCrashed, Status: *code}, code, nil
	}
	return rules.Exit{Kind: rules.ExitedClean}, code, nil
}

// lastLines is the last n lines of s, without the blank lines at its end.
func lastLines(s string, n int) string {
	lines := strings.Split(strings.TrimRight(s, " \t\r\n"), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	for i, l := range lines {
		lines[i] = strings.TrimRight(l, " \t\r")
	}
	return strings.Join(lines, "\n")
}

// Heads reads a worktree's heads for the prompt mark; workspace.Git does.
type Heads interface {
	Heads(w workspace.Worktree) (local, pushed string, err error)
}

// Prompted records that Focus sent session id a prompt at at: the branch's
// heads become the prompt mark, a prompt event starts the rules again, and
// the session is recomputed, so it shows Working at once (plan.md K15). The
// first prompt, a reply and a follow-up all call it. A remote that can't be
// reached gives the heads last fetched; any other failure to read them
// records nothing.
func Prompted(ctx context.Context, st *store.Store, drivers Drivers, heads Heads, id string, at time.Time) (store.Session, error) {
	return prompted(ctx, st, drivers, heads, id, "", at)
}

// markTyped takes a new prompt mark at at for session id when the turn
// starting now was not started by a prompt from Focus: the developer typed
// it while attached (FR-041). A finish signal given before it must then come
// again, compared with the heads now (K15). The heads come from local refs
// only, as for the push signal, so the hook never waits on the network.
//
// When the turn before was cut short, the new mark keeps the old pushed head
// (cutShort): "continue" after an interrupt doesn't ask for more than was asked
// before, so what the agent pushed in the turn it cut short counts.
//
// When the heads can't be read, the old mark stays and the problem is
// noted; only store errors are returned. A mark Focus took meanwhile is
// kept, since its prompt is the one this turn started on.
func (h *Hook) markTyped(ctx context.Context, id string, at time.Time, res *Result) error {
	if h.Heads == nil {
		return nil
	}
	s, err := h.Store.GetSession(ctx, id)
	if err != nil {
		return err
	}
	stored, err := h.Store.EventsSince(ctx, id, s.PromptMark.At)
	if err != nil {
		return err
	}
	evs := decode(stored)
	if focusPromptWaiting(evs) {
		return nil
	}
	var local, pushed string
	if s.WorktreePath != "" {
		if local, pushed, err = h.Heads.LocalHeads(WorktreeOf(s)); err != nil {
			res.Problems = append(res.Problems, "take the prompt mark for a prompt typed in the session: "+err.Error())
			return nil
		}
	}
	pushed = markHead(s, evs, pushed)
	_, err = h.Store.UpdateSession(ctx, id, func(ss *store.Session) error {
		if ss.PromptMark.At.Equal(s.PromptMark.At) {
			ss.PromptMark = store.PromptMark{At: at, PushedHead: pushed, LocalHead: local}
		}
		return nil
	})
	return err
}

// focusPromptWaiting reports whether a prompt Focus sent has not yet started
// a turn: the latest prompt or turn start among evs is Focus's prompt. Focus
// records its prompt before it sends it, so the agent's next turn start is
// that prompt's; any other turn start is a prompt the developer typed. A
// resume leaves no earlier prompt waiting: the agent that had it is gone.
func focusPromptWaiting(evs []decoded) bool {
	waiting := false
	for _, e := range evs {
		if !e.Read {
			continue
		}
		switch e.Rules.Kind {
		case rules.KindPrompt:
			waiting = true
		case rules.KindTurnStarted, rules.KindResume:
			waiting = false
		}
	}
	return waiting
}

// cutShort reports whether the latest turn that a prompt started never came to
// its end, before the finish signal was given: the developer interrupted it or
// typed on while it ran, or it hit a limit. evs are the events since the prompt
// mark. Such a turn shows as no turn-ended event, or as one without a reply
// (Codex's Interrupt). A turn the agent started by itself counts too, unless the
// finish signal came before it: the prompt's work was finished then. After an
// exit or a resume the rules start again (spec.md, Session state rules).
func cutShort(evs []decoded) bool {
	cut, finished := false, false
	for _, e := range evs {
		if !e.Read {
			continue
		}
		switch e.Rules.Kind {
		case rules.KindTurnStarted:
			cut, finished = true, false
		case rules.KindTurnContinued:
			cut = !finished
		case rules.KindTurnEnded:
			cut = cut && e.Details.Message == ""
		case rules.KindFinishSignal:
			cut, finished = false, true
		case rules.KindExit, rules.KindResume:
			cut = false
		}
	}
	return cut
}

// markHead is the pushed head for a new prompt mark of s: the old mark's when
// the turn before was cut short, and else pushed, the head now. evs are the
// events since the old mark.
func markHead(s store.Session, evs []decoded, pushed string) string {
	if cutShort(evs) {
		return s.PromptMark.PushedHead
	}
	return pushed
}

// prompted is Prompted, with the prompt's text kept in its event.
func prompted(ctx context.Context, st *store.Store, drivers Drivers, heads Heads, id, text string, at time.Time) (store.Session, error) {
	s, err := st.GetSession(ctx, id)
	if err != nil {
		return store.Session{}, err
	}
	var local, pushed string
	if s.WorktreePath != "" {
		local, pushed, err = heads.Heads(WorktreeOf(s))
		if err != nil && !errors.Is(err, workspace.ErrStale) {
			return store.Session{}, fmt.Errorf("read the heads for the prompt mark: %w", err)
		}
	}
	stored, err := st.EventsSince(ctx, id, s.PromptMark.At)
	if err != nil {
		return store.Session{}, err
	}
	pushed = markHead(s, decode(stored), pushed)
	if _, err := st.UpdateSession(ctx, id, func(ss *store.Session) error {
		ss.PromptMark = store.PromptMark{At: at, PushedHead: pushed, LocalHead: local}
		return nil
	}); err != nil {
		return store.Session{}, err
	}
	if _, err := st.AppendEvent(ctx, FocusEvent(id, rules.KindPrompt, Details{Message: text}, at)); err != nil {
		return store.Session{}, err
	}
	return Recompute(ctx, st, drivers, id, at)
}
