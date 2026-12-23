package claude

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/rules"
)

// payload holds the fields Focus reads from Claude Code's hook input (the
// Claude Code hooks reference). Every other field stays in Event.Raw.
type payload struct {
	SessionID      string          `json:"session_id"`
	HookEventName  string          `json:"hook_event_name"`
	TranscriptPath string          `json:"transcript_path"`
	Cwd            string          `json:"cwd"`
	ToolName       string          `json:"tool_name"`
	ToolInput      json.RawMessage `json:"tool_input"`
	ToolUseID      string          `json:"tool_use_id"`
	// Prompt is UserPromptSubmit's prompt.
	Prompt string `json:"prompt"`
	// Message and NotificationType are a Notification's.
	Message          string `json:"message"`
	NotificationType string `json:"notification_type"`
	// LastAssistantMessage is Stop's last reply, or StopFailure's API error
	// text.
	LastAssistantMessage string `json:"last_assistant_message"`
	// Error is StopFailure's error type.
	Error string `json:"error"`
	// Reason is SessionEnd's reason.
	Reason string `json:"reason"`
	// PermissionSuggestions are the choices a PermissionRequest's dialog
	// offers beyond allow and deny, such as an "always allow" rule. It is
	// kept raw, so a shape Focus doesn't expect never fails the payload.
	PermissionSuggestions json.RawMessage `json:"permission_suggestions"`
}

// toolEvents need a tool_name.
var toolEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true, "PermissionRequest": true}

// limits maps StopFailure's error types onto the rules' limits. Any other
// error type ends the turn (see ParseHook).
var limits = map[string]rules.LimitKind{
	"rate_limit":            rules.UsageLimit,
	"authentication_failed": rules.LoginExpired,
	"billing_error":         rules.Billing,
}

// taskNotification begins the prompt Claude Code sends itself when a background
// task finishes.
const taskNotification = "<task-notification>"

// ParseHook reads one hook call's JSON. event is the hook's event name when
// the caller knows it, or "" to take it from the payload's hook_event_name;
// when both are given they must match. Focus's hooks run `focus hook claude`
// with no event name, so focus hook passes "".
//
// The events map onto the facts table (plan.md, Session state engine):
// UserPromptSubmit starts a turn, or continues one when its prompt is a
// background task's notification; PreToolUse and PostToolUse are tool
// events, so mid-turn; Stop ends the turn, as does an idle_prompt
// Notification; PermissionRequest is a pending permission, with
// OtherChoices when it has permission_suggestions; StopFailure is a
// limit or login for rate_limit, authentication_failed and billing_error;
// SessionEnd is a clean exit. A StopFailure with any other error type (a
// server error, say) still ends the turn, so the session shows Blocked
// rather than a Working that will never change. A SessionEnd for /clear or
// /resume is no exit, since Claude Code goes on running.
//
// Unknown events, other notifications and unknown fields never fail: the
// event comes back with Kind 0 and the payload in Raw. A payload that isn't
// one JSON object, names another event, or lacks a field its event needs is
// an error.
func (d *Driver) ParseHook(event string, raw []byte) (agent.Event, error) {
	return ParseHook(event, raw)
}

// ParseHook is Driver.ParseHook, for callers without a driver.
func ParseHook(event string, raw []byte) (agent.Event, error) {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || trimmed[0] != '{' {
		return agent.Event{}, errors.New("claude hook payload: not a JSON object")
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
		return agent.Event{}, fmt.Errorf("claude hook payload: %w", err)
	}
	if _, err := dec.Token(); err != io.EOF {
		return agent.Event{}, errors.New("claude hook payload: more data after the JSON object")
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
		return agent.Event{}, errors.New("claude hook payload: hook_event_name is missing")
	case name == "":
		name = event
	case event != "" && name != event:
		return agent.Event{}, fmt.Errorf("claude hook payload: hook_event_name is %q, want %q", name, event)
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
	if !known(name) {
		return e, nil
	}
	if fieldsErr != nil {
		return agent.Event{}, fmt.Errorf("claude %s payload: %w", name, fieldsErr)
	}
	if p.SessionID == "" {
		return agent.Event{}, fmt.Errorf("claude %s payload: session_id is missing", name)
	}
	if toolEvents[name] && p.ToolName == "" {
		return agent.Event{}, fmt.Errorf("claude %s payload: tool_name is missing", name)
	}

	switch name {
	case "UserPromptSubmit":
		e.Kind, e.Message = rules.KindTurnStarted, p.Prompt
		// Claude Code sends itself this prompt when a task it ran in the
		// background finishes. The developer asked for nothing new.
		if strings.HasPrefix(strings.TrimSpace(p.Prompt), taskNotification) {
			e.Kind = rules.KindTurnContinued
		}
	case "PreToolUse":
		e.Kind = rules.KindToolStarted
	case "PostToolUse":
		e.Kind = rules.KindToolEnded
	case "Stop":
		e.Kind, e.Message = rules.KindTurnEnded, p.LastAssistantMessage
	case "StopFailure":
		e.Message = p.LastAssistantMessage
		if limit, ok := limits[p.Error]; ok {
			e.Kind, e.Limit = rules.KindLimitOrLogin, limit
		} else {
			e.Kind = rules.KindTurnEnded
		}
	case "Notification":
		e.Message = p.Message
		if p.NotificationType == "idle_prompt" {
			e.Kind = rules.KindIdlePrompt
		}
	case "PermissionRequest":
		e.Kind = rules.KindPermissionRequest
		// Claude Code sends PermissionRequest without tool_use_id, and with
		// no other ID for the request. Each hook call is one request, held
		// by its own focus hook process, so a fresh ID names it.
		if e.RequestID == "" {
			e.RequestID = newRequestID()
		}
		// Claude Code offers its suggestions, such as "always allow", in its
		// own dialog; only allow and deny can come back from the hook.
		e.OtherChoices = offersChoices(p.PermissionSuggestions)
	case "SessionEnd":
		if p.Reason != "clear" && p.Reason != "resume" {
			e.Kind, e.Exit = rules.KindExit, rules.Exit{Kind: rules.ExitedClean}
		}
	}
	return e, nil
}

// offersChoices reports whether permission_suggestions offers anything:
// it is there, and is not null or empty.
func offersChoices(raw json.RawMessage) bool {
	switch string(bytes.Join(bytes.Fields(raw), nil)) {
	case "", "null", "[]", "{}", `""`, "false":
		return false
	}
	return true
}

// known reports whether ParseHook maps the event, which is every event
// Focus installs a hook for.
func known(event string) bool {
	for _, ev := range HookEvents {
		if ev == event {
			return true
		}
	}
	return false
}

// newRequestID is a random ID for a permission request without one.
func newRequestID() string {
	var b [12]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return "focus-" + hex.EncodeToString(b[:])
}
