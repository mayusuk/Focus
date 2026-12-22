package claude

import (
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/hookfile"
)

// HookEvents are the Claude Code hook events Focus adds a hook to, each
// feeding one row of the facts table (plan.md, Session state engine).
var HookEvents = []string{
	"UserPromptSubmit",
	"PreToolUse",
	"PostToolUse",
	"Stop",
	"StopFailure",
	"Notification",
	"PermissionRequest",
	"SessionEnd",
}

// PermissionTimeout is the PermissionRequest hook's timeout in seconds.
// Claude Code's default for a command hook is 600, too short to hold a
// request for the panel longer than 10 minutes (FINDINGS change 5).
const PermissionTimeout = 3600

// hooks is Focus's hooks in Claude Code's settings: the tool events get a
// "*" matcher, as in FINDINGS' hook entry; the others match everything
// without one.
var hooks = hookfile.Spec{
	Agent:         Name,
	Events:        HookEvents,
	MatcherEvents: map[string]bool{"PreToolUse": true, "PostToolUse": true, "PermissionRequest": true},
	Timeouts:      map[string]int{"PermissionRequest": PermissionTimeout},
}

// HookCommand is the command Focus's hooks run: the focus binary's absolute
// path, shell-quoted, then "hook claude".
func HookCommand(focusBin string) string { return hooks.Command(focusBin) }

// HookPatch adds Focus's hook to each of HookEvents in Claude Code's user
// settings, beside the developer's own hooks, which it never replaces. A
// Focus entry that is already there is kept, or updated in place when it
// runs another focus path or lacks the PermissionRequest timeout. Applying
// it to a file that already has Focus's hooks changes nothing.
func (d *Driver) HookPatch(focusBin string) agent.SettingsPatch {
	return hookfile.Patch(d.settingsFile(), func(before []byte, file string) ([]byte, string, error) {
		return InstallHooks(before, file, focusBin)
	})
}

// RemoveHooksPatch takes out every hook entry whose command is Focus's, and
// nothing else (plan.md K12).
func (d *Driver) RemoveHooksPatch(focusBin string) agent.SettingsPatch {
	return hookfile.Patch(d.settingsFile(), func(before []byte, file string) ([]byte, string, error) {
		return RemoveHooks(before, file, focusBin)
	})
}

// HookTimeout is how long the agent lets Focus's hook for the event run.
func (d *Driver) HookTimeout(hook string) time.Duration { return hooks.Timeout(hook) }

func (d *Driver) settingsFile() string {
	if d.SettingsFile == "" {
		return SettingsFile()
	}
	return d.SettingsFile
}

// InstallHooks returns the settings JSON before with Focus's hooks added, and
// a summary of the change. When nothing changes, it returns before itself.
func InstallHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	return hooks.Install(before, file, focusBin)
}

// RemoveHooks returns the settings JSON before without any hook entry whose
// command is Focus's, and a summary of the change. A matcher group, an
// event or the hooks object left empty by the removal goes too. When nothing
// changes, it returns before itself.
func RemoveHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	return hooks.Remove(before, file, focusBin)
}

// isFocusCommand reports whether a hook command is Focus's: "hook claude"
// run by this focus binary, or by any binary named focus.
func isFocusCommand(cmd any, focusBin string) bool { return hooks.IsFocusCommand(cmd, focusBin) }

// otherFocusBins lists the focus binaries other than focusBin that Focus's
// hook entries in the settings JSON before run.
func otherFocusBins(before []byte, focusBin string) []string {
	return hooks.OtherFocusBins(before, focusBin)
}
