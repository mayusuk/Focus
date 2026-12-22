package codex

import (
	"bytes"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/rules"
)

// payload holds the fields Focus reads from Codex's hook input (Codex's
// generated *.command.input schemas). Every other field stays in Event.Raw.
type payload struct {
	SessionID     string `json:"session_id"`
	HookEventName string `json:"hook_event_name"`
	// TranscriptPath is null when Codex keeps no rollout file.
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	TurnID         string          `json:"turn_id"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	// ToolUseID is PreToolUse's and PostToolUse's; PermissionRequest has
	// none.
	ToolUseID string `json:"tool_use_id"`
	// Prompt is UserPromptSubmit's prompt.
	Prompt string `json:"prompt"`
	// LastAssistantMessage is Stop's last reply; null when there is none.
	LastAssistantMessage string `json:"last_assistant_message"`
	// Status and Error are PostModelRequest's: "completed", "failed" or
	// "cancelled", and the failed request's message.
	Status string `json:"status"`
	Error  string `json:"error"`
}

// toolEvents need a tool_name.
var toolEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true, "PermissionRequest": true}

// ParseHook reads one hook call's JSON. event is the hook's event name when
// the caller knows it, or "" to take it from the payload's hook_event_name;
// when both are given they must match. Focus's hooks run `focus hook codex`
// with no event name, so focus hook passes "".
//
// The events map onto the facts table (plan.md, Session state engine, the
// Codex column): UserPromptSubmit starts a turn; PreToolUse and PostToolUse
// are tool events, so mid-turn; Stop and Interrupt end the turn;
// PermissionRequest is a pending permission; a PostModelRequest that failed
// for a usage limit, spending or credit limit, or a login that needs
// renewing is a limit or login; SessionEnd is a clean exit. Any other
// PostModelRequest, such as a completed one or a failure Codex retries, is
// recorded but says nothing about the state.
//
// Unknown events and unknown fields never fail: the event comes back with
// Kind 0 and the payload in Raw. A payload that isn't one JSON object,
// names another event, or lacks a field its event needs is an error.
func (d *Driver) ParseHook(event string, raw []byte) (agent.Event, error) {
	return ParseHook(event, raw)
}

// ParseHook is Driver.ParseHook, for callers without a driver.
func ParseHook(event string, raw []byte) (agent.Event, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return agent.Event{}, errors.New("codex hook payload: not a JSON object")
	}
	// First the object and the fields every hook gets, strictly.
	var base struct {
		SessionID      string `json:"session_id"`
		HookEventName  string `json:"hook_event_name"`
		TranscriptPath string `json:"transcript_path"`
		Cwd            string `json:"cwd"`
	}
	dec := json.NewDecoder(bytes.NewReader(trimmed))
	if err := dec.Decode(&base); err != nil {
		return agent.Event{}, fmt.Errorf("codex hook payload: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return agent.Event{}, errors.New("codex hook payload: more data after the JSON object")
	}
	// Then the event's own fields. An unknown event may use one of their
	// names for something else, so for it they are read only if they fit.
	var p payload
	fieldsErr := json.Unmarshal(trimmed, &p)
	if fieldsErr != nil {
		p = payload{SessionID: base.SessionID, HookEventName: base.HookEventName,
			TranscriptPath: base.TranscriptPath, Cwd: base.Cwd}
	}
	name := p.HookEventName
	switch {
	case name == "" && event == "":
		return agent.Event{}, errors.New("codex hook payload: hook_event_name is missing")
	case name == "":
		name = event
	case event != "" && name != event:
		return agent.Event{}, fmt.Errorf("codex hook payload: hook_event_name is %q, want %q", name, event)
	}

	e := agent.Event{
		AgentSessionID: p.SessionID,
		Hook:           name,
		Tool:           p.ToolName,
		ToolInput:      p.ToolInput,
		RequestID:      p.ToolUseID,
		TranscriptPath: p.TranscriptPath,
		Cwd:            p.Cwd,
		Raw:            json.RawMessage(bytes.Clone(trimmed)),
	}
	if !slices.Contains(HookEvents, name) {
		return e, nil
	}
	if fieldsErr != nil {
		return agent.Event{}, fmt.Errorf("codex %s payload: %w", name, fieldsErr)
	}
	if p.SessionID == "" {
		return agent.Event{}, fmt.Errorf("codex %s payload: session_id is missing", name)
	}
	if toolEvents[name] && p.ToolName == "" {
		return agent.Event{}, fmt.Errorf("codex %s payload: tool_name is missing", name)
	}

	switch name {
	case "UserPromptSubmit":
		e.Kind, e.Message = rules.KindTurnStarted, p.Prompt
	case "PreToolUse":
		e.Kind = rules.KindToolStarted
	case "PostToolUse":
		e.Kind = rules.KindToolEnded
	case "Stop":
		e.Kind, e.Message = rules.KindTurnEnded, p.LastAssistantMessage
	case "Interrupt":
		e.Kind = rules.KindTurnEnded
	case "PermissionRequest":
		e.Kind = rules.KindPermissionRequest
		if e.RequestID == "" {
			e.RequestID = requestID(p.TurnID, p.ToolName, p.ToolInput)
		}
	case "PostModelRequest":
		e.Message = p.Error
		if limit, ok := limitOf(p.Status, p.Error); ok {
			e.Kind, e.Limit = rules.KindLimitOrLogin, limit
		}
	case "SessionEnd":
		// Codex sends SessionEnd only as the session ends, with the reason
		// "other".
		e.Kind, e.Exit = rules.KindExit, rules.Exit{Kind: rules.ExitedClean}
	}
	return e, nil
}

// requestID names a PermissionRequest, which Codex sends with no ID: "codex-",
// a hash of its turn and tool call, then a random part. The hash ties the ID
// to the call it asks about; the random part keeps two requests for the same
// call apart, such as a command the model tries again in the same turn after
// a deny, since the store holds each request under its own ID.
func requestID(turnID, tool string, input json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, input) != nil {
		compact.Reset()
		compact.Write(input)
	}
	sum := sha256.Sum256([]byte(turnID + "\x00" + tool + "\x00" + compact.String()))
	var r [6]byte
	_, _ = rand.Read(r[:]) // crypto/rand.Read never fails
	return "codex-" + hex.EncodeToString(sum[:6]) + "-" + hex.EncodeToString(r[:])
}

// The phrases of Codex's error messages (codex-rs/protocol/src/error.rs and
// codex-rs/login/src/auth/manager.rs) that mean a limit or a login, matched
// in lower case with straight apostrophes. A rate limit Codex retries on
// its own ("rate limit exceeded", a 429) is none of them.
//
// Nor is a 401 by itself. Codex refreshes an expired token and sends the
// request again before the hook runs (handle_unauthorized in
// codex-rs/core/src/client.rs), so the hook never sees a 401 that this
// fixes. But when the refresh itself fails for a passing reason, or the
// server still answers 401 after it, the hook can get "unexpected status 401
// Unauthorized: ...", and Codex then retries that request like a dropped
// stream (retry_policy in error.rs), with a new refresh each time. Only the
// texts that no retry can fix count: a refresh that failed for good, which
// says to sign in again, and a request sent with no credentials or with an
// API key the server refuses. The last two are the OpenAI API's own words,
// which Codex passes on.
var (
	usagePhrases = []string{
		"hit your usage limit",
	}
	billingPhrases = []string{
		"out of credits",
		"spend cap",
		"spend limit",
		"quota exceeded",
		"upgrade to plus",
	}
	loginPhrases = []string{
		"sign in again",
		"log in again",
		"not logged in",
		"missing bearer or basic authentication",
		"incorrect api key provided",
	}
)

// limitOf reads a failed model request's error as a limit or login, and
// false when it is neither or the request didn't fail.
func limitOf(status, msg string) (rules.LimitKind, bool) {
	if status != "failed" || msg == "" {
		return 0, false
	}
	m := strings.ToLower(strings.ReplaceAll(msg, "’", "'"))
	has := func(phrases []string) bool {
		return slices.ContainsFunc(phrases, func(p string) bool { return strings.Contains(m, p) })
	}
	switch {
	case has(loginPhrases):
		return rules.LoginExpired, true
	case has(usagePhrases):
		return rules.UsageLimit, true
	case has(billingPhrases):
		return rules.Billing, true
	}
	return 0, false
}
