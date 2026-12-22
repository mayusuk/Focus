package codex

import (
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/hookfile"
)

// HookEvents are the Codex hook events Focus adds a hook to, each feeding
// one row of the facts table (plan.md, Session state engine, the Codex
// column).
var HookEvents = []string{
	"UserPromptSubmit",
	"PreToolUse",
	"PostToolUse",
	"Stop",
	"Interrupt",
	"PermissionRequest",
	"PostModelRequest",
	"SessionEnd",
}

// PermissionTimeout is the PermissionRequest hook's timeout in seconds.
// Codex's default for a command hook is 600, too short to hold a request
// for the panel longer than 10 minutes (FINDINGS change 5).
const PermissionTimeout = 3600

// EndTimeout is the SessionEnd and Interrupt hooks' timeout in seconds:
// the most Codex allows for them. Its default of 1 second leaves focus hook
// little time to record the event.
const EndTimeout = 3

// hooks is Focus's hooks in Codex's hooks.json: the tool events get a "*"
// matcher; Codex ignores matchers on the others.
var hooks = hookfile.Spec{
	Agent:         Name,
	Events:        HookEvents,
	MatcherEvents: map[string]bool{"PreToolUse": true, "PostToolUse": true, "PermissionRequest": true},
	Timeouts: map[string]int{
		"PermissionRequest": PermissionTimeout,
		"SessionEnd":        EndTimeout,
		"Interrupt":         EndTimeout,
	},
}

// HookCommand is the command Focus's hooks run: the focus binary's absolute
// path, shell-quoted, then "hook codex".
func HookCommand(focusBin string) string { return hooks.Command(focusBin) }

// HookPatch adds Focus's hook to each of HookEvents in Codex's hooks.json,
// beside the developer's own hooks, which it never replaces (plan.md K12).
// A Focus entry that is already there is kept, or updated in place when it
// runs another focus path or lacks its timeout. Applying it to a file that
// already has Focus's hooks changes nothing. Hooks are on by default in
// Codex 0.124 and later, so config.toml is left alone. All of HookEvents go
// in whatever the version: a Codex too old for one ignores it, and runs it
// once upgraded. Codex asks the developer to trust the new hooks once in
// /hooks.
func (d *Driver) HookPatch(focusBin string) agent.SettingsPatch {
	return hookfile.Patch(d.hooksFile(), func(before []byte, file string) ([]byte, string, error) {
		return InstallHooks(before, file, focusBin)
	})
}

// RemoveHooksPatch takes out every hook entry whose command is Focus's, and
// nothing else (plan.md K12).
func (d *Driver) RemoveHooksPatch(focusBin string) agent.SettingsPatch {
	return hookfile.Patch(d.hooksFile(), func(before []byte, file string) ([]byte, string, error) {
		return RemoveHooks(before, file, focusBin)
	})
}

// HookTimeout is how long the agent lets Focus's hook for the event run.
func (d *Driver) HookTimeout(hook string) time.Duration { return hooks.Timeout(hook) }

// HookTrustStep is what the developer does once, in Codex, before it runs
// Focus's hooks (plan.md R6; plan decision 15).
func (d *Driver) HookTrustStep() string {
	return "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries."
}

func (d *Driver) hooksFile() string {
	if d.HooksFile == "" {
		return HooksFile()
	}
	return d.HooksFile
}

// InstallHooks returns the hooks JSON before with Focus's hooks added, and a
// summary of the change. When nothing changes, it returns before itself.
func InstallHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	return hooks.Install(before, file, focusBin)
}

// RemoveHooks returns the hooks JSON before without any hook entry whose
// command is Focus's, and a summary of the change. A matcher group, an
// event or the hooks object left empty by the removal goes too. When nothing
// changes, it returns before itself.
func RemoveHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	return hooks.Remove(before, file, focusBin)
}
