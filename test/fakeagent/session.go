package main

import "time"

// hookEvent is one event to run hooks for.
type hookEvent struct {
	name string
	// value is what the event's matchers are read against: the tool,
	// notification type, error type or end reason.
	value   string
	payload map[string]any
}

// session is the agent the fake stands in for: which event each thing the
// script does fires, and with what payload. payloads is Claude Code's, and
// codexSession Codex's. Its methods are called from the script's goroutine
// only.
type session interface {
	turnStarted(prompt string) hookEvent
	turnEnded(reply string) hookEvent
	// limited is a limit step's; kind is one of limitMessages.
	limited(kind string) hookEvent
	// turnOver says the hooks of a turnEnded or limited event finished
	// without a SIGINT, so no turn is under way.
	turnOver()
	// interrupted is a SIGINT during a step; ok is false when the agent
	// fires nothing for it.
	interrupted() (ev hookEvent, ok bool)
	exited() hookEvent

	// tool is the agent's own tool, with a plausible input, for the one a
	// script names.
	tool(name string) (tool string, input map[string]any)
	// bashInput is the Bash tool's input for a command.
	bashInput(command, description string) map[string]any
	newToolID() string
	toolStarted(tool string, input map[string]any, id string) hookEvent
	toolEnded(tool string, input map[string]any, id, stdout, stderr string, took time.Duration) hookEvent

	permissionAsked(tool string, input map[string]any) hookEvent
	// decision reads the PermissionRequest hooks' answers: "allow", "deny"
	// with a message, or "" when no hook answered.
	decision(results []hookResult) (behavior, message string)

	// hookEnv is what hooks get beside the agent's own environment.
	hookEnv() []string
}

var (
	_ session = (*payloads)(nil)
	_ session = (*codexSession)(nil)
)
