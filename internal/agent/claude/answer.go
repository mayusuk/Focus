package claude

import (
	"encoding/json"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

type decision struct {
	Behavior string `json:"behavior"`
	Message  string `json:"message,omitempty"`
}

type hookSpecificOutput struct {
	HookEventName string   `json:"hookEventName"`
	Decision      decision `json:"decision"`
}

type hookOutput struct {
	HookSpecificOutput hookSpecificOutput `json:"hookSpecificOutput"`
}

// PermissionAnswer is what a held PermissionRequest hook prints for the
// developer's allow or deny (FINDINGS, Inputs for Phase 1). A deny always
// carries a message, since that is what the model sees: an empty note
// becomes agent.DefaultDenyNote. Releasing a request has no answer: the hook
// exits 0 with no output, and Claude Code shows its own dialog.
func (d *Driver) PermissionAnswer(allow bool, note string) []byte {
	dec := decision{Behavior: "allow"}
	if !allow {
		note = strings.TrimSpace(note)
		if note == "" {
			note = agent.DefaultDenyNote
		}
		dec = decision{Behavior: "deny", Message: note}
	}
	b, err := json.Marshal(hookOutput{hookSpecificOutput{HookEventName: "PermissionRequest", Decision: dec}})
	if err != nil {
		panic(err) // strings and structs always marshal
	}
	return b
}
