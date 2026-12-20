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
	// Now is the clock; time.Now when nil.
	Now func() time.Time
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
// parsed it. A turn that ended, or an agent that exited cleanly, gets its
// finish signal checked before the recompute. A PermissionRequest to be held
// for the panel goes through Permission, which calls Agent.
func (h *Hook) Agent(ctx context.Context, id string, e agent.Event) (Result, error) {
	if _, err := h.Store.AppendEvent(ctx, AgentEvent(id, e, h.now())); err != nil {
		return Result{}, err
	}
	var res Result
	if e.Kind == rules.KindTurnEnded || (e.Kind == rules.KindExit && e.Exit.Clean()) {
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
func (h *Hook) PaneDied(ctx context.Context, id, status, signal string) (Result, error) {
	exit, code, err := ParseExit(status, signal)
	if err != nil {
		return Result{}, err
	}
	return h.exited(ctx, id, "pane-died", exit, code, strings.TrimSpace(signal))
}

// exited records an exit of session id's agent, found by hook (tmux's
// pane-died, or the poller's start-up check), as PaneDied describes.
func (h *Hook) exited(ctx context.Context, id, hook string, exit rules.Exit, code *int, signal string) (Result, error) {
	s, err := h.Store.GetSession(ctx, id)
	if err != nil {
		return Result{}, err
	}
	var res Result
	output := ""
	if exit.Crashed() && h.Capture != nil {
		target := s.TmuxTarget
		if target == "" {
			target = s.ID
		}
		out, err := h.Capture(target, OutputLines)
		if err != nil {
			res.Problems = append(res.Problems, "capture the last output: "+err.Error())
		}
		output = lastLines(out, OutputLines)
	}
	if _, err := h.Store.AppendEvent(ctx, exitEvent(id, hook, exit, code, signal, output, h.now())); err != nil {
		return res, err
	}
	if exit.Clean() {
		if err := h.checkFinish(ctx, id, &res); err != nil {
			return res, err
		}
	}
	return h.recompute(ctx, id, res)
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
	return res, err
}

// checkFinish checks the session's finish signal and records what it found:
// a finish-signal event when it was given, and otherwise a finish-check
// event, with the error when the check could not tell. It checks only when
// that could change something: not for a session stopped or marked done, not
// once the signal was given since the mark, and not twice for one idle spell
// (a Stop, then SessionEnd, then pane-died). Only store errors are returned.
func (h *Hook) checkFinish(ctx context.Context, id string, res *Result) error {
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
	evs := decode(stored)
	if rules.FactsFrom(rulesEvents(evs), mark, h.now()).FinishSignal || checked(evs) {
		return nil
	}
	given, err := sig.Given(ctx, s)
	d := Details{Finish: string(finish)}
	var e store.Event
	switch {
	case err != nil:
		d.Error = err.Error()
		res.Problems = append(res.Problems, fmt.Sprintf("check the %s finish signal: %v", finish, err))
		e = store.Event{Session: id, Time: h.now(), Source: store.SourceFocus, Kind: KindFinishCheck, Details: mustJSON(d)}
	case given:
		e = FocusEvent(id, rules.KindFinishSignal, d, h.now())
	default:
		e = store.Event{Session: id, Time: h.now(), Source: store.SourceFocus, Kind: KindFinishCheck, Details: mustJSON(d)}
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
