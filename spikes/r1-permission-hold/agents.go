package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Request is one PermissionRequest hook call, parsed from the agent's JSON.
type Request struct {
	Agent     string          // "claude" or "codex"
	SessionID string          // the agent's own session ID
	Tool      string          // tool_name
	Input     json.RawMessage // tool_input, as sent
	Cwd       string
}

// hookPayload holds the fields both agents send to a PermissionRequest hook.
// Claude Code documents session_id, transcript_path, cwd, permission_mode,
// hook_event_name, tool_name, tool_input and permission_suggestions. Codex
// follows the same names (plus turn_id and model); see FINDINGS.md.
type hookPayload struct {
	SessionID     string          `json:"session_id"`
	HookEventName string          `json:"hook_event_name"`
	ToolName      string          `json:"tool_name"`
	ToolInput     json.RawMessage `json:"tool_input"`
	Cwd           string          `json:"cwd"`
}

var agents = map[string]bool{"claude": true, "codex": true}

// ParseRequest parses a PermissionRequest payload from the named agent.
func ParseRequest(agent string, payload []byte) (Request, error) {
	if !agents[agent] {
		return Request{}, fmt.Errorf("unknown agent %q (want claude or codex)", agent)
	}
	var p hookPayload
	dec := json.NewDecoder(bytes.NewReader(payload))
	if err := dec.Decode(&p); err != nil {
		return Request{}, fmt.Errorf("parse %s payload: %w", agent, err)
	}
	if dec.More() {
		return Request{}, fmt.Errorf("parse %s payload: trailing data after the JSON object", agent)
	}
	switch {
	case p.HookEventName != "PermissionRequest":
		return Request{}, fmt.Errorf("parse %s payload: hook_event_name is %q, want PermissionRequest", agent, p.HookEventName)
	case p.SessionID == "":
		return Request{}, fmt.Errorf("parse %s payload: session_id is missing", agent)
	case p.ToolName == "":
		return Request{}, fmt.Errorf("parse %s payload: tool_name is missing", agent)
	}
	return Request{Agent: agent, SessionID: p.SessionID, Tool: p.ToolName, Input: p.ToolInput, Cwd: p.Cwd}, nil
}

// Summary is a one-line description of what the tool wants to do, for the panel.
func (r Request) Summary() string {
	const max = 120
	var in map[string]any
	_ = json.Unmarshal(r.Input, &in)
	var s string
	switch {
	case in["command"] != nil:
		switch c := in["command"].(type) {
		case string:
			s = c
		case []any:
			parts := make([]string, 0, len(c))
			for _, p := range c {
				parts = append(parts, fmt.Sprint(p))
			}
			s = strings.Join(parts, " ")
		}
	case in["file_path"] != nil:
		s = fmt.Sprint(in["file_path"])
	case in["url"] != nil:
		s = fmt.Sprint(in["url"])
	}
	if s == "" {
		var b bytes.Buffer
		if err := json.Compact(&b, r.Input); err == nil {
			s = b.String()
		}
	}
	s = strings.Join(strings.Fields(s), " ")
	if runes := []rune(s); len(runes) > max {
		s = string(runes[:max-1]) + "…"
	}
	return r.Tool + ": " + s
}

// Decision is the developer's answer to a held request.
type Decision string

const (
	Allow   Decision = "allow"
	Deny    Decision = "deny"
	Release Decision = "release"
)

func parseDecision(s string) (Decision, error) {
	switch d := Decision(s); d {
	case Allow, Deny, Release:
		return d, nil
	}
	return "", fmt.Errorf("unknown decision %q (want allow, deny or release)", s)
}

// defaultDenyNote is sent when the developer denies without a note, so the
// model always learns why the tool did not run.
const defaultDenyNote = "The developer denied this from Focus."

// permissionDecision is the decision object inside hookSpecificOutput.
type permissionDecision struct {
	Behavior string `json:"behavior"`
	Message  string `json:"message,omitempty"`
}

type hookSpecificOutput struct {
	HookEventName string             `json:"hookEventName"`
	Decision      permissionDecision `json:"decision"`
}

type hookOutput struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

// PermissionAnswer is what the held hook prints on stdout for allow or deny.
// Release has no output: the hook exits 0 silently and the agent shows its
// own permission dialog.
//
// Both agents take the same shape today. They are kept as separate cases so
// a driver can change on its own when an agent's format moves (plan.md R8).
func PermissionAnswer(agent string, d Decision, note string) ([]byte, error) {
	var dec permissionDecision
	switch d {
	case Allow:
		dec = permissionDecision{Behavior: "allow"}
	case Deny:
		if strings.TrimSpace(note) == "" {
			note = defaultDenyNote
		}
		dec = permissionDecision{Behavior: "deny", Message: note}
	default:
		return nil, errors.New("only allow and deny have an answer to print")
	}
	switch agent {
	case "claude", "codex":
		return json.Marshal(hookOutput{hookSpecificOutput{HookEventName: "PermissionRequest", Decision: dec}})
	}
	return nil, fmt.Errorf("unknown agent %q", agent)
}
