package main

import (
	"crypto/rand"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

// Claude Code's side. The payloads below have the same fields, by event, as the recorded ones
// in internal/agent/claude/testdata/hooks/; TestPayloadsMatchRecorded keeps
// them in step.

// payloads builds hook payloads for one session.
type payloads struct {
	sessionID string
	cwd       string
	// configDir is Claude Code's config directory, for transcript_path.
	configDir string
	// promptID is the current turn's, set by each UserPromptSubmit.
	promptID string
}

func (p *payloads) common(event string) map[string]any {
	return map[string]any{
		"session_id":      p.sessionID,
		"transcript_path": p.transcriptPath(),
		"cwd":             p.cwd,
		"hook_event_name": event,
	}
}

// nonAlnum is what Claude Code replaces in a project's path to name its
// folder under projects/.
var nonAlnum = regexp.MustCompile(`[^A-Za-z0-9]`)

// transcriptPath is where Claude Code keeps the session's transcript. The
// fake agent writes none.
func (p *payloads) transcriptPath() string {
	return filepath.Join(p.configDir, "projects", nonAlnum.ReplaceAllString(p.cwd, "-"), p.sessionID+".jsonl")
}

func (p *payloads) userPromptSubmit(prompt string) map[string]any {
	p.promptID = newUUID()
	m := p.common("UserPromptSubmit")
	m["prompt_id"] = p.promptID
	m["permission_mode"] = "default"
	m["prompt"] = prompt
	return m
}

func (p *payloads) preToolUse(tool string, input map[string]any, toolUseID string) map[string]any {
	if p.promptID == "" {
		p.promptID = newUUID()
	}
	m := p.common("PreToolUse")
	m["prompt_id"] = p.promptID
	m["scratchpad_dir"] = filepath.Join(os.TempDir(), "fakeagent", p.sessionID, "scratchpad")
	m["permission_mode"] = "default"
	m["effort"] = "high"
	m["tool_name"] = tool
	m["tool_input"] = input
	m["tool_use_id"] = toolUseID
	return m
}

func (p *payloads) postToolUse(tool string, input, response map[string]any, toolUseID string, durationMS int64) map[string]any {
	m := p.common("PostToolUse")
	m["permission_mode"] = "default"
	m["tool_name"] = tool
	m["tool_input"] = input
	m["tool_response"] = response
	m["tool_use_id"] = toolUseID
	m["duration_ms"] = durationMS
	return m
}

func (p *payloads) stop(lastMessage string) map[string]any {
	m := p.common("Stop")
	m["permission_mode"] = "default"
	m["stop_hook_active"] = false
	m["last_assistant_message"] = lastMessage
	m["background_tasks"] = []any{}
	m["session_crons"] = []any{}
	return m
}

func (p *payloads) stopFailure(kind string) map[string]any {
	m := p.common("StopFailure")
	lm := limitMessages[kind]
	m["error"] = kind
	if lm.details != "" {
		m["error_details"] = lm.details
	}
	m["last_assistant_message"] = lm.message
	return m
}

func (p *payloads) idlePrompt() map[string]any {
	m := p.common("Notification")
	m["message"] = "Claude is waiting for your input"
	m["notification_type"] = "idle_prompt"
	return m
}

func (p *payloads) permissionRequest(tool string, input map[string]any) map[string]any {
	m := p.common("PermissionRequest")
	m["permission_mode"] = "default"
	m["tool_name"] = tool
	m["tool_input"] = input
	// Claude Code offers to remember a Bash command; the recorded Bash
	// request has this, the Write one doesn't.
	if cmd, ok := input["command"].(string); ok && tool == "Bash" {
		m["permission_suggestions"] = []any{map[string]any{
			"type":        "addRules",
			"rules":       []any{map[string]any{"toolName": "Bash", "ruleContent": cmd}},
			"behavior":    "allow",
			"destination": "localSettings",
		}}
	}
	return m
}

func (p *payloads) sessionEnd() map[string]any {
	m := p.common("SessionEnd")
	m["reason"] = "prompt_input_exit"
	return m
}

// The methods below make payloads Claude Code's session.

func (p *payloads) hookEnv() []string { return []string{"CLAUDE_PROJECT_DIR=" + p.cwd} }

func (p *payloads) turnStarted(prompt string) hookEvent {
	return hookEvent{"UserPromptSubmit", "", p.userPromptSubmit(prompt)}
}

func (p *payloads) turnEnded(reply string) hookEvent {
	return hookEvent{"Stop", "", p.stop(reply)}
}

func (p *payloads) limited(kind string) hookEvent {
	return hookEvent{"StopFailure", kind, p.stopFailure(kind)}
}

// turnOver does nothing: Claude Code's idle prompt doesn't depend on a turn.
func (p *payloads) turnOver() {}

func (p *payloads) interrupted() (hookEvent, bool) {
	return hookEvent{"Notification", "idle_prompt", p.idlePrompt()}, true
}

func (p *payloads) exited() hookEvent {
	return hookEvent{"SessionEnd", "prompt_input_exit", p.sessionEnd()}
}

func (p *payloads) tool(name string) (string, map[string]any) { return name, toolInput(name, p.cwd) }

func (p *payloads) bashInput(command, description string) map[string]any {
	return map[string]any{"command": command, "description": description}
}

func (p *payloads) newToolID() string { return newToolUseID() }

func (p *payloads) toolStarted(tool string, input map[string]any, id string) hookEvent {
	return hookEvent{"PreToolUse", tool, p.preToolUse(tool, input, id)}
}

func (p *payloads) toolEnded(tool string, input map[string]any, id, stdout, stderr string, took time.Duration) hookEvent {
	return hookEvent{"PostToolUse", tool, p.postToolUse(tool, input, toolResponse(tool, input, stdout, stderr), id, took.Milliseconds())}
}

func (p *payloads) permissionAsked(tool string, input map[string]any) hookEvent {
	return hookEvent{"PermissionRequest", tool, p.permissionRequest(tool, input)}
}

func (p *payloads) decision(results []hookResult) (behavior, message string) {
	return permissionDecision(results)
}

// toolInput is a plausible tool_input for the tool. A Bash step that runs a
// command passes its own.
func toolInput(tool, cwd string) map[string]any {
	file := filepath.Join(cwd, "fakeagent.txt")
	switch tool {
	case "Bash":
		return map[string]any{"command": "true", "description": "Fake agent step"}
	case "Write":
		return map[string]any{"file_path": file, "content": "fake agent\n"}
	case "Edit":
		return map[string]any{"file_path": file, "old_string": "fake", "new_string": "fake agent"}
	case "Read":
		return map[string]any{"file_path": file}
	}
	return map[string]any{}
}

// toolResponse is a plausible tool_response for the tool.
func toolResponse(tool string, input map[string]any, stdout, stderr string) map[string]any {
	switch tool {
	case "Bash":
		return map[string]any{"stdout": stdout, "stderr": stderr, "interrupted": false}
	case "Write":
		return map[string]any{"filePath": input["file_path"], "type": "create"}
	case "Edit", "Read":
		return map[string]any{"filePath": input["file_path"]}
	}
	return map[string]any{}
}

// newUUID is a random version 4 UUID.
func newUUID() string {
	var b [16]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}

// newToolUseID is an ID in the form of Claude Code's tool_use_id.
func newToolUseID() string {
	var b [12]byte
	_, _ = rand.Read(b[:])
	return fmt.Sprintf("toolu_01%x", b[:])
}
