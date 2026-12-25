package core

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// kindNames are the events table's names for the rules' kinds. They are
// stored, so a name never changes once shipped.
var kindNames = map[rules.Kind]string{
	rules.KindPrompt:             "prompt",
	rules.KindResume:             "resume",
	rules.KindStop:               "stop",
	rules.KindPermissionAnswered: "permission-answered",
	rules.KindPermissionReleased: "permission-released",
	rules.KindFinishSignal:       "finish-signal",
	rules.KindTurnStarted:        "turn-started",
	rules.KindTurnContinued:      "turn-continued",
	rules.KindToolStarted:        "tool-started",
	rules.KindToolEnded:          "tool-ended",
	rules.KindPermissionRequest:  "permission-request",
	rules.KindTurnEnded:          "turn-ended",
	rules.KindIdlePrompt:         "idle-prompt",
	rules.KindLimitOrLogin:       "limit-or-login",
	rules.KindAgentDone:          "agent-done",
	rules.KindExit:               "exit",
}

// Event kinds the rules don't read.
const (
	// KindOther is an agent hook call the rules don't read, such as an
	// unknown hook or a notification other than idle_prompt. Its payload is
	// kept whole.
	KindOther = "agent-other"
	// KindFinishCheck is a finish-signal check that found no signal, or
	// could not tell (Details.Error). A check that found one is
	// "finish-signal", which the rules read.
	KindFinishCheck = "finish-check"
)

var kindsByName = func() map[string]rules.Kind {
	m := make(map[string]rules.Kind, len(kindNames))
	for k, name := range kindNames {
		m[name] = k
	}
	return m
}()

// KindName is the events table's name for a rules kind, or "" for none.
func KindName(k rules.Kind) string { return kindNames[k] }

// limitNames are the stored names of the rules' limits.
var limitNames = map[rules.LimitKind]string{
	rules.UsageLimit:   "usage-limit",
	rules.LoginExpired: "login-expired",
	rules.Billing:      "billing",
}

func limitByName(name string) (rules.LimitKind, bool) {
	for k, n := range limitNames {
		if n == name {
			return k, true
		}
	}
	return 0, false
}

// Exit kinds as stored.
const (
	exitClean   = "clean"
	exitCrashed = "crashed"
)

// Details is an event's details column: what Focus keeps of each event.
// Every field is optional; each kind fills the ones it has.
type Details struct {
	// Hook is the agent's own name for the event, such as "Stop".
	Hook           string `json:"hook,omitempty"`
	AgentSessionID string `json:"agent_session_id,omitempty"`
	// RequestID, Tool and ToolInput are a permission request's. A tool
	// event keeps only its tool: its input can be a whole file.
	RequestID string          `json:"request_id,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	// OtherChoices says a permission request's own dialog offers more than
	// approve and deny.
	OtherChoices bool `json:"other_choices,omitempty"`
	// Decision is a panel answer's: allow or deny, with the deny's note in
	// Message.
	Decision string `json:"decision,omitempty"`
	// Message is the event's text: the prompt, the agent's last reply (its
	// question), a notification, or a limit's API error.
	Message        string `json:"message,omitempty"`
	TranscriptPath string `json:"transcript_path,omitempty"`
	// Limit is a limit-or-login's kind: usage-limit, login-expired or
	// billing.
	Limit string `json:"limit,omitempty"`
	// Exit is an exit's kind, clean or crashed, with tmux's exit status and
	// signal when tmux reported it, and the pane's last lines for a crash.
	Exit   string `json:"exit,omitempty"`
	Status *int   `json:"status,omitempty"`
	Signal string `json:"signal,omitempty"`
	Output string `json:"output,omitempty"`
	// Finish is the finish signal a check or finish-signal event is about;
	// Error is why a check could not tell. Mark is the time of the prompt
	// mark the check compared against: once the mark moves, the check says
	// nothing about the new one (forMark).
	Finish string     `json:"finish,omitempty"`
	Error  string     `json:"error,omitempty"`
	Mark   *time.Time `json:"mark,omitempty"`
	// Payload is the whole payload of an event the rules don't read.
	Payload json.RawMessage `json:"payload,omitempty"`
}

// AgentEvent is the events row for a hook call the agent's driver parsed,
// at time at.
func AgentEvent(session string, e agent.Event, at time.Time) store.Event {
	d := Details{
		Hook:           e.Hook,
		AgentSessionID: e.AgentSessionID,
		Tool:           e.Tool,
		Message:        e.Message,
		TranscriptPath: e.TranscriptPath,
	}
	kind := kindNames[e.Kind]
	switch e.Kind {
	case 0:
		kind, d.Payload = KindOther, e.Raw
	case rules.KindPermissionRequest:
		d.RequestID, d.ToolInput, d.OtherChoices = e.RequestID, e.ToolInput, e.OtherChoices
	case rules.KindLimitOrLogin:
		d.Limit = limitNames[e.Limit]
	case rules.KindExit:
		d.Exit = exitName(e.Exit)
	}
	return store.Event{Session: session, Time: at, Source: store.SourceAgent, Kind: kind, Details: mustJSON(d)}
}

// ExitEvent is the events row for an exit tmux reported: crashed when the
// status is not 0 or a signal ended the agent, with the pane's last output.
func ExitEvent(session string, exit rules.Exit, status *int, signal, output string, at time.Time) store.Event {
	return exitEvent(session, "pane-died", exit, status, signal, output, at)
}

// exitEvent is ExitEvent for an exit found by hook.
func exitEvent(session, hook string, exit rules.Exit, status *int, signal, output string, at time.Time) store.Event {
	d := Details{Hook: hook, Exit: exitName(exit), Status: status, Signal: signal, Output: output}
	return store.Event{Session: session, Time: at, Source: store.SourceTmux, Kind: kindNames[rules.KindExit], Details: mustJSON(d)}
}

// FocusEvent is the events row for something Focus itself did.
func FocusEvent(session string, k rules.Kind, d Details, at time.Time) store.Event {
	return store.Event{Session: session, Time: at, Source: store.SourceFocus, Kind: kindNames[k], Details: mustJSON(d)}
}

func exitName(e rules.Exit) string {
	switch e.Kind {
	case rules.ExitedClean:
		return exitClean
	case rules.ExitedCrashed:
		return exitCrashed
	}
	return ""
}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(fmt.Sprintf("core: marshal %T: %v", v, err)) // plain structs always marshal
	}
	return b
}

// decoded is a stored event with its details read, and the rules' view of
// it when the rules read it.
type decoded struct {
	store.Event
	Details Details
	Rules   rules.Event
	// Read says the rules read the event.
	Read bool
}

// decode reads stored events. An event whose details can't be read keeps
// its kind with empty details, so one bad row never hides the rest.
func decode(events []store.Event) []decoded {
	out := make([]decoded, len(events))
	for i, e := range events {
		d := decoded{Event: e}
		_ = json.Unmarshal(e.Details, &d.Details)
		if k, ok := kindsByName[e.Kind]; ok {
			d.Read = true
			d.Rules = rules.Event{Time: e.Time, Kind: k, Tool: d.Details.Tool}
			switch k {
			case rules.KindLimitOrLogin:
				d.Rules.Limit, _ = limitByName(d.Details.Limit)
			case rules.KindExit:
				d.Rules.Exit = exitFrom(d.Details)
			}
		}
		out[i] = d
	}
	return out
}

func exitFrom(d Details) rules.Exit {
	switch d.Exit {
	case exitCrashed:
		e := rules.Exit{Kind: rules.ExitedCrashed}
		if d.Status != nil {
			e.Status = *d.Status
		}
		return e
	case exitClean:
		return rules.Exit{Kind: rules.ExitedClean}
	}
	// An exit Focus can't read counts as clean, as a pane lost in a
	// restart does.
	return rules.Exit{Kind: rules.ExitedClean}
}

// forMark leaves out of evs the finish checks, given or not, that were made
// against a prompt mark other than mark. A check that was still asking the
// code host when a prompt took a new mark found the signal for the old mark
// only, so it must not count toward the new one (US2.5). A check recorded
// before checks named their mark counts as before.
func forMark(evs []decoded, mark rules.Mark) []decoded {
	out := make([]decoded, 0, len(evs))
	for _, e := range evs {
		finish := e.Kind == KindFinishCheck || (e.Read && e.Rules.Kind == rules.KindFinishSignal)
		if finish && e.Details.Mark != nil && !e.Details.Mark.Equal(mark.At) {
			continue
		}
		out = append(out, e)
	}
	return out
}

func rulesEvents(ds []decoded) []rules.Event {
	out := make([]rules.Event, 0, len(ds))
	for _, d := range ds {
		if d.Read {
			out = append(out, d.Rules)
		}
	}
	return out
}
