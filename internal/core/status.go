package core

import (
	"encoding/json"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// The sessions table's names for the states and reasons. They are stored and
// queried (the status line counts "blocked" rows), so a name never changes
// once shipped.
var (
	stateNames = map[rules.State]string{
		rules.Working:        "working",
		rules.Blocked:        "blocked",
		rules.ReadyForReview: "ready-for-review",
		rules.Done:           "done",
		rules.Failed:         "failed",
		rules.Stopped:        "stopped",
	}
	reasonNames = map[rules.Reason]string{
		rules.NoReason:     "",
		rules.Permission:   "permission",
		rules.LimitOrLogin: "limit-or-login",
		rules.Question:     "question",
		rules.Unclear:      "unclear",
	}
)

// StateName and ReasonName are a status as the sessions table stores it.
func StateName(s rules.State) string   { return stateNames[s] }
func ReasonName(r rules.Reason) string { return reasonNames[r] }

// ParseStatus reads a status back from the sessions table, and false when
// the row holds none, as before the first recompute.
func ParseStatus(state, reason string) (rules.Status, bool) {
	var st rules.Status
	found := false
	for k, name := range stateNames {
		if name == state {
			st.State, found = k, true
		}
	}
	if !found {
		return rules.Status{}, false
	}
	for k, name := range reasonNames {
		if name == reason {
			st.Reason = k
			return st, true
		}
	}
	return rules.Status{}, false
}

// Waiting is what a Blocked or Failed session waits on, stored as JSON in
// the session's Waiting column. Each reason fills its own fields; a Failed
// session's last output is in its LastOutput column.
type Waiting struct {
	// Question is the agent's last reply, for Blocked: question.
	Question string `json:"question,omitempty"`
	// RequestID, Tool and ToolInput are the permission asked for, for
	// Blocked: permission.
	RequestID string          `json:"request_id,omitempty"`
	Tool      string          `json:"tool,omitempty"`
	ToolInput json.RawMessage `json:"tool_input,omitempty"`
	// OtherChoices says the agent's own dialog offers more than approve
	// and deny, such as "always allow": the panel says those need attach
	// (US3.3), and still approves or denies.
	OtherChoices bool `json:"other_choices,omitempty"`
	// Held says the request is held for the panel, so approve and deny
	// work. A request the hook released itself (its deadline passed) is
	// answered only in the agent's own dialog, by attaching.
	Held bool `json:"held,omitempty"`
	// Limit is what stopped the agent, such as "usage limit", and Message
	// the agent's own words for it, for Blocked: limit or login.
	Limit   string `json:"limit,omitempty"`
	Message string `json:"message,omitempty"`
	// Hint says why Focus can't tell, for Blocked: unclear.
	Hint string `json:"hint,omitempty"`
	// Exit is how a Failed agent ended, such as "exit status 3".
	Exit string `json:"exit,omitempty"`
}

// ReadWaiting reads a session's Waiting column; empty gives a zero Waiting.
func ReadWaiting(raw json.RawMessage) (Waiting, error) {
	var w Waiting
	if len(raw) == 0 {
		return w, nil
	}
	err := json.Unmarshal(raw, &w)
	return w, err
}

// noHooksHint is the hint for a session with no hook call since its prompt. A
// Codex session's agent session ID comes only from a hook call, so one that
// has it ran Focus's hooks before, and trust isn't what is wrong.
func noHooksHint(s store.Session) string {
	if s.Agent == "codex" && s.AgentSessionID == "" {
		return HintUntrustedHooks
	}
	return HintNoHooks
}

// The hints a Blocked: unclear session shows.
const (
	// HintPRCheckFailed: the pr finish signal's gh call failed or timed
	// out, so Focus can't tell whether the agent is done (plan.md, Finish
	// signals). The TUI's next poll settles it.
	HintPRCheckFailed = "couldn't check the pull request"
	// HintNoHooks: no hook call came since the prompt, which is what an
	// agent whose hooks are missing or untrusted looks like (plan.md,
	// Session state engine, rule 11).
	HintNoHooks = "no hook call from the agent since the prompt; run focus doctor to check its hooks"
	// HintUntrustedHooks is HintNoHooks for a Codex session that never sent a
	// hook call: Codex runs no hook until the developer trusts it (plan.md
	// R6; Phase 2 plan decision 15).
	HintUntrustedHooks = "Codex hasn't run Focus's hooks: trust them once in Codex's /hooks screen"
	// HintResumed: Focus resumed the session without a prompt, and the agent
	// has sent nothing since: it waits for one (Phase 3 plan decision 2).
	HintResumed = "Resumed with its earlier conversation: tell it what to do next"
	// HintUnknown: hook calls came, but none says what the agent is doing.
	HintUnknown = "the agent's hook calls don't say what it is doing; attach to see"
)
