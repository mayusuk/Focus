package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// Holding a permission request for the panel (plan.md K7; spikes/FINDINGS.md,
// change 5). focus hook holds a PermissionRequest from a session Focus
// started: it records a held row in the requests table, keyed by the request
// ID, and waits. The panel's answer claims the row with one conditional
// update (held to allowed or denied), and the hook prints it. Any other way
// out is a release: the hook exits 0 with no output, so the agent shows its
// own dialog. Before it gives up, the hook withdraws the row (held to
// released) and then looks once more, so an answer racing it was either
// claimed, and is printed, or is refused. It never denies by accident.

// ErrNotWaiting is the panel's answer to a request that is no longer held:
// it was answered, released or never held. A late answer can never reach
// the session's next request, since every answer names its request.
var ErrNotWaiting = errors.New("this request is no longer waiting; attach to answer it")

// Hold timings.
const (
	// HoldPoll is how often a held hook reads the store's change counter:
	// at least four times a second (plan.md, Data and state).
	HoldPoll = 200 * time.Millisecond
	// ParentPoll is how often a held hook checks that the agent that ran
	// it is still its parent, which covers an agent killed with SIGKILL
	// that never signals its hooks.
	ParentPoll = time.Second
	// HoldMargin is how long before the agent's hook timeout a held hook
	// releases itself, so the agent never kills it and the developer gets
	// the agent's own dialog rather than a lost request.
	HoldMargin = 5 * time.Minute
)

// HoldDeadline is how long focus hook holds one of drv's permission requests,
// which came through its hook named hook: HoldMargin less than the agent lets
// that hook run.
func HoldDeadline(drv agent.AgentDriver, hook string) (time.Duration, error) {
	t, ok := drv.(agent.HookTimer)
	if !ok {
		return 0, fmt.Errorf("hold a permission request: the %s driver doesn't say how long its hooks may run", drv.Name())
	}
	d := t.HookTimeout(hook) - HoldMargin
	if d <= 0 {
		return 0, fmt.Errorf("hold a permission request: %s lets its %s hook run only %v", drv.Name(), hook, t.HookTimeout(hook))
	}
	return d, nil
}

// Release reasons, as a held hook logs them.
const (
	ReleasedByFocus  = "by-focus"    // Focus released it, as before an attach
	ReleasedDeadline = "deadline"    // the hold deadline passed
	ReleasedSignal   = "signal"      // the hook was interrupted or terminated
	ReleasedParent   = "parent-gone" // the agent that ran the hook went away
)

// HeldPermission is a permission request a session holds for the panel.
type HeldPermission struct {
	RequestID string
	Tool      string
	ToolInput json.RawMessage
	// OtherChoices says the agent's own dialog offers more than approve and
	// deny, such as "always allow". The panel can still approve or deny;
	// the other choices need attach (US3.3).
	OtherChoices bool
	HeldAt       time.Time
}

// heldPayload is a held request's payload column.
type heldPayload struct {
	Tool         string          `json:"tool,omitempty"`
	ToolInput    json.RawMessage `json:"tool_input,omitempty"`
	OtherChoices bool            `json:"other_choices,omitempty"`
}

func heldFrom(r store.Request) HeldPermission {
	var p heldPayload
	_ = json.Unmarshal([]byte(r.Payload), &p) // a bad payload still names its request
	return HeldPermission{RequestID: r.ID, Tool: p.Tool, ToolInput: p.ToolInput, OtherChoices: p.OtherChoices, HeldAt: r.HeldAt}
}

// HeldPermissions are the permission requests session id holds right now,
// oldest first: what the panel can approve or deny. One session can hold
// several at once (parallel tool calls, subagents).
func HeldPermissions(ctx context.Context, st *store.Store, id string) ([]HeldPermission, error) {
	rows, err := st.HeldRequests(ctx, id)
	if err != nil {
		return nil, err
	}
	out := make([]HeldPermission, 0, len(rows))
	for _, r := range rows {
		if r.Kind == store.RequestKindPermission {
			out = append(out, heldFrom(r))
		}
	}
	return out, nil
}

// Permission records a PermissionRequest from session id's agent and holds
// it: a held requests row keyed by its request ID, then the event and a
// recompute, so the session shows Blocked: permission with a request the
// panel can answer at once, and the developer is notified. The caller then
// waits with a Hold, which finds an answer given meanwhile. If recording
// the event fails, the row is withdrawn again, so nothing is left held that
// no hook waits on.
func (h *Hook) Permission(ctx context.Context, id string, e agent.Event) (Result, error) {
	if e.Kind != rules.KindPermissionRequest || e.RequestID == "" {
		return Result{}, fmt.Errorf("hold a permission request: event %s has no request ID", e.Hook)
	}
	p := heldPayload{Tool: e.Tool, ToolInput: e.ToolInput, OtherChoices: e.OtherChoices}
	if _, err := h.Store.InsertRequest(ctx, store.Request{ID: e.RequestID, Session: id, Kind: store.RequestKindPermission,
		Payload: string(mustJSON(p)), HeldAt: h.now()}); err != nil {
		return Result{}, err
	}
	res, err := h.Agent(ctx, id, e)
	if err != nil {
		if _, werr := h.Store.WithdrawRequest(context.Background(), e.RequestID, h.now()); werr != nil {
			err = fmt.Errorf("%w; and withdrawing the held request: %v", err, werr)
		}
	}
	return res, err
}

// Hold waits for the panel's answer to one held request.
type Hold struct {
	Store *store.Store
	// Poll is how often the change counter is read; HoldPoll when zero.
	Poll time.Duration
	// Deadline is how long to hold before releasing; it must be set, and
	// shorter than the agent's hook timeout by HoldMargin.
	Deadline time.Duration
	// ParentGone reports whether the agent that ran the hook went away. It
	// is checked every ParentPoll; nil never checks.
	ParentGone func() bool
	// Now is the clock; time.Now when nil.
	Now func() time.Time

	// read reads a request; Store.GetRequest when nil. Tests make it fail.
	read func(ctx context.Context, id string) (store.Request, error)
}

// Outcome is how a held request ended.
type Outcome struct {
	// Answered says the panel's answer was claimed: Allow and Note are it.
	// Otherwise the request was released, for Released's reason, and the
	// hook prints nothing.
	Answered bool
	Allow    bool
	Note     string
	Released string
}

func (h *Hold) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

// Wait holds request id until the panel answers it, Focus releases it, the
// deadline passes, ctx ends (a signal) or ParentGone says the agent went
// away. It reads the change counter every Poll, and the request only when
// the counter moved, so a long hold costs almost nothing.
//
// On a release of its own (deadline, signal, parent gone) it withdraws the
// request, then reads it once more: an answer claimed before the withdraw
// is returned, so an Answer that succeeded always reaches the agent. An
// error means the request's fate is unknown; the hook then prints nothing,
// which also leaves the agent's own dialog.
func (h *Hold) Wait(ctx context.Context, id string) (Outcome, error) {
	poll := h.Poll
	if poll <= 0 {
		poll = HoldPoll
	}
	deadline := time.NewTimer(h.Deadline)
	defer deadline.Stop()
	ticks := time.NewTicker(poll)
	defer ticks.Stop()
	var parent <-chan time.Time
	if h.ParentGone != nil {
		pt := time.NewTicker(ParentPoll)
		defer pt.Stop()
		parent = pt.C
	}

	seen := int64(-1)
	for {
		if n, err := h.Store.Changes(ctx); err == nil && n != seen {
			seen = n
			read := h.read
			if read == nil {
				read = h.Store.GetRequest
			}
			r, err := read(ctx, id)
			switch {
			case errors.Is(err, store.ErrNotFound):
				// Gone with its session: nothing can answer it now.
				return Outcome{Released: ReleasedByFocus}, nil
			case err == nil:
				if out, ok := settled(r); ok {
					return out, nil
				}
			}
			if err != nil {
				// Another read error: read again at the next tick, even
				// if the counter has not moved by then; the deadline
				// bounds how long.
				seen = -1
			}
		}
		select {
		case <-ctx.Done():
			return h.giveUp(id, ReleasedSignal)
		case <-deadline.C:
			return h.giveUp(id, ReleasedDeadline)
		case <-parent:
			if h.ParentGone() {
				return h.giveUp(id, ReleasedParent)
			}
		case <-ticks.C:
		}
	}
}

// giveUp withdraws request id, so no answer can claim it any more, then
// takes an answer that was claimed first.
func (h *Hold) giveUp(id, why string) (Outcome, error) {
	// The wait's context may be the one that ended.
	ctx, cancel := context.WithTimeout(context.Background(), store.BusyTimeout+5*time.Second)
	defer cancel()
	withdrawn, err := h.Store.WithdrawRequest(ctx, id, h.now())
	if err != nil {
		return Outcome{}, fmt.Errorf("release request %s: %w", id, err)
	}
	if withdrawn {
		return Outcome{Released: why}, nil
	}
	r, err := h.Store.GetRequest(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return Outcome{Released: why}, nil
	}
	if err != nil {
		return Outcome{}, fmt.Errorf("read request %s after releasing it: %w", id, err)
	}
	if out, ok := settled(r); ok {
		return out, nil
	}
	// Not held, so not withdrawn, yet held: impossible, since a request
	// leaves held only once. Treat it as released.
	return Outcome{Released: why}, nil
}

// settled is the outcome of a request that left held, and false while it is
// still held.
func settled(r store.Request) (Outcome, bool) {
	switch r.Status {
	case store.RequestAllowed:
		return Outcome{Answered: true, Allow: true, Note: r.Note}, true
	case store.RequestDenied:
		return Outcome{Answered: true, Note: r.Note}, true
	case store.RequestReleased:
		return Outcome{Released: ReleasedByFocus}, true
	}
	return Outcome{}, false
}

// Answer is the panel's approve or deny for one held permission request,
// with a note for a deny (the model sees it). It succeeds only if it claims
// the request while it is still held, and then the waiting hook prints it;
// otherwise it returns ErrNotWaiting and changes nothing. It records a
// permission-answered event and recomputes the request's session, which it
// returns.
func Answer(ctx context.Context, st *store.Store, drivers Drivers, requestID string, allow bool, note string, at time.Time) (store.Session, error) {
	r, err := st.GetRequest(ctx, requestID)
	if errors.Is(err, store.ErrNotFound) || (err == nil && r.Kind != store.RequestKindPermission) {
		return store.Session{}, ErrNotWaiting
	}
	if err != nil {
		return store.Session{}, err
	}
	status, decision := store.RequestAllowed, "allow"
	if !allow {
		status, decision = store.RequestDenied, "deny"
	} else {
		note = "" // an allow carries no message
	}
	note = strings.TrimSpace(note)
	ok, err := st.ClaimRequest(ctx, requestID, status, note, at)
	if err != nil {
		return store.Session{}, err
	}
	if !ok {
		return store.Session{}, ErrNotWaiting
	}
	d := Details{RequestID: requestID, Decision: decision, Message: note}
	if _, err := st.AppendEvent(ctx, FocusEvent(r.Session, rules.KindPermissionAnswered, d, at)); err != nil {
		return store.Session{}, fmt.Errorf("the answer was sent, but recording it failed: %w", err)
	}
	return Recompute(ctx, st, drivers, r.Session, at)
}

// Release releases every permission request session id holds, as Focus
// does before it attaches, so the agent shows its own dialog for each. It
// records no event: the agent's dialog still waits on the developer, so the
// session stays Blocked: permission (rule 5), as after a release the hook
// makes itself, until the tool event that follows the developer's answer in
// the dialog. The recompute marks the requests no longer held, so the panel
// says to attach. It returns the request IDs it released; none means
// nothing was held.
func Release(ctx context.Context, st *store.Store, drivers Drivers, id string, at time.Time) ([]string, error) {
	ids, err := st.ReleaseHeld(ctx, id, store.RequestKindPermission, at)
	if err != nil || len(ids) == 0 {
		return nil, err
	}
	_, err = Recompute(ctx, st, drivers, id, at)
	return ids, err
}

// stillHeld are the held requests that still block the session: held in
// the requests table, asked since the mark (their permission-request event
// is among evs), and not since ended by the turn ending, a limit, an exit,
// or an answer or release of their own. Tool events don't end them: with
// two requests held, the first one's tool runs while the second waits.
func stillHeld(evs []decoded, held []store.Request) []store.Request {
	open := map[string]bool{}
	for _, e := range evs {
		if !e.Read {
			continue
		}
		switch e.Rules.Kind {
		case rules.KindPermissionRequest:
			if e.Details.RequestID != "" {
				open[e.Details.RequestID] = true
			}
		case rules.KindPermissionAnswered, rules.KindPermissionReleased:
			if e.Details.RequestID == "" {
				clear(open)
			}
			delete(open, e.Details.RequestID)
		case rules.KindTurnEnded, rules.KindIdlePrompt, rules.KindLimitOrLogin, rules.KindExit,
			rules.KindPrompt, rules.KindResume:
			clear(open)
		}
	}
	var out []store.Request
	for _, r := range held {
		if r.Kind == store.RequestKindPermission && open[r.ID] {
			out = append(out, r)
		}
	}
	return out
}
