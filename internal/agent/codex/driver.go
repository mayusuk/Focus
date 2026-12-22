// Package codex is the AgentDriver for the Codex CLI: its launch and resume
// commands, the hooks Focus adds to Codex's hooks.json, the mapping of its
// hook payloads onto the rules' facts, its permission answers, and a
// session's one-line summary from its rollout transcript (plan.md,
// Interfaces and Session state engine; plan decisions 12 to 14).
//
// It follows Codex as its source and generated hook schemas give it, read
// at rust-v0.179.0 (codex-rs/hooks/schema/generated, codex-rs/hooks/src,
// codex-rs/cli and codex-rs/protocol), since developers.openai.com was out
// of reach where it was written. What it relies on:
//
//   - Config: hooks.json in CODEX_HOME, or ~/.codex when that is unset:
//     {"hooks": {"<Event>": [{"matcher": "...", "hooks": [{"type":
//     "command", "command": "...", "timeout": <seconds>}]}]}}. Commands run
//     through $SHELL -lc. Hooks are on by default ([features] hooks is
//     stable), so config.toml needs no change, but Codex runs a hook only
//     once the developer trusts it in /hooks (plan.md R6).
//   - Timeouts: 600 seconds by default, with no ceiling, except SessionEnd
//     and Interrupt: 1 second by default, at most 3.
//   - Events: UserPromptSubmit, PreToolUse and PostToolUse (mid-turn); Stop
//     and Interrupt (turn ended); PermissionRequest (permission pending);
//     PostModelRequest, whose "error" is the failed request's message
//     (limit or login, read from the text); SessionEnd (exit). Every
//     payload has session_id, hook_event_name, cwd and transcript_path
//     (which may be null); turn events add turn_id and model; tool events
//     add tool_name and tool_input, and PreToolUse and PostToolUse
//     tool_use_id. PermissionRequest has no ID of its own.
//   - Releases: 0.124 has UserPromptSubmit, PreToolUse, PostToolUse, Stop
//     and PermissionRequest. SessionEnd came in 0.145, Interrupt in 0.150
//     and PostModelRequest in 0.164 (AllEventsVersion). An older Codex
//     ignores the events in hooks.json it doesn't know and runs the rest,
//     and Check warns about what Focus can't see there.
//   - Answer: PermissionRequest reads {"hookSpecificOutput":
//     {"hookEventName": "PermissionRequest", "decision": {"behavior":
//     "allow"|"deny", "message": "..."}}} from stdout; exit 0 with no output
//     leaves the decision to Codex's own approval prompt.
//   - CLI: `codex --version` prints "codex-cli <version>"; `codex login
//     status` exits 0 when logged in and 1, saying "Not logged in" on
//     stderr, when not; `codex [--model <model>] [PROMPT]` starts a
//     session; `codex resume [--model <model>] <SESSION_ID> [PROMPT]`
//     continues one, on the prompt when there is one (codex-rs/cli/src/
//     main.rs: ResumeCommand has the TUI's own arguments after the ID, and
//     the test resume_with_session_id_accepts_prompt_positional passes
//     both). Codex takes no session ID chosen up front, so Focus learns it
//     from the first hook.
//   - Transcript: the rollout JSONL, one {"type": ..., "payload": ...} item
//     a line; assistant text is a "response_item" message with role
//     "assistant" and "output_text" content, or an "event_msg"
//     agent_message.
package codex

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mayusuk/focus/internal/agent"
)

// Name is the driver's name, as in `focus hook codex` and config.toml's
// agent = "codex".
const Name = "codex"

// MinVersion is the oldest Codex Focus runs: the first with stable hooks
// (spec Clarifications 2026-11-14; plan.md Q3). It lacks some of HookEvents,
// which all came by AllEventsVersion.
const MinVersion = "0.124.0"

// The first releases whose hooks include Interrupt, and PostModelRequest,
// the last of HookEvents to come (codex-rs/config/src/hook_config.rs and
// codex-rs/hooks/schema/generated at each release's tag). SessionEnd came in
// 0.145, but Focus misses nothing without it, since tmux reports the exit.
const (
	interruptVersion = "0.150.0"
	AllEventsVersion = "0.164.0"
)

// Models are the models Focus offers for Codex before any the config names:
// the ones Codex 0.179's bundled model catalog lists for its picker, in its
// order (codex-rs/models-manager/models.json).
var Models = []string{
	"gpt-6.3-astra",
	"gpt-6.2-sol",
	"gpt-6.2-astra",
	"gpt-6.1-terra",
	"gpt-6.1-sol",
	"gpt-6-astra",
	"gpt-6-sol",
	"gpt-6-luna",
	"gpt-5.6-sol",
	"gpt-5.6-terra",
	"gpt-5.6-luna",
	"gpt-5.5",
}

// Runner runs a command and returns its standard output. A command that
// exits non-zero returns its output with an *exec.ExitError, which holds
// its standard error; one that is not installed returns an error that wraps
// exec.ErrNotFound. Tests pass a fake.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner runs commands for real. It waits at most a second for the output
// once the CLI has exited or ctx has ended, since a CLI that is a wrapper, as
// one installed through npm can be, may leave a child process that holds the
// output open. A CLI that exited 0 by itself has answered, so running out of
// that second is no error.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.WaitDelay = time.Second
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		// Go returns it only for a process that exited 0 before ctx ended.
		err = nil
	}
	return out, err
}

// Driver is Codex's AgentDriver.
type Driver struct {
	// Bin is the codex command, "codex" by default, found on PATH.
	Bin string
	// HooksFile is Codex's hooks.json, where Focus's hooks go. Tests point
	// it at a temporary file.
	HooksFile string
	// FocusBin is the absolute path of the focus binary, which Check looks
	// for in the hooks.
	FocusBin string
	// Models are models the config names for Codex, offered after the
	// catalog's.
	Models []string
	// ModelsFrom, when set, gives the config's models at each Check in
	// place of Models, for a driver made before the config is read.
	ModelsFrom func() []string
	// Run runs commands; ExecRunner when nil.
	Run Runner
}

var (
	_ agent.AgentDriver    = (*Driver)(nil)
	_ agent.HookRemover    = (*Driver)(nil)
	_ agent.HookTimer      = (*Driver)(nil)
	_ agent.InstallChecker = (*Driver)(nil)
	_ agent.HookTruster    = (*Driver)(nil)
	_ agent.PromptResumer  = (*Driver)(nil)
)

// New returns the driver for the developer's own Codex: codex from PATH and
// its hooks file (HooksFile).
func New(focusBin string, models []string) *Driver {
	return &Driver{Bin: "codex", HooksFile: HooksFile(), FocusBin: focusBin, Models: models}
}

// HooksFile is Codex's user hooks file: hooks.json in CODEX_HOME when that
// is set, as Codex itself reads it, and in ~/.codex otherwise (plan
// decision 13).
func HooksFile() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return filepath.Join(dir, "hooks.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".codex", "hooks.json")
	}
	return filepath.Join(home, ".codex", "hooks.json")
}

// Name is "codex".
func (d *Driver) Name() string { return Name }

func (d *Driver) bin() string {
	if d.Bin == "" {
		return "codex"
	}
	return d.Bin
}

// LaunchCommand starts a new interactive session with the model when one is
// set, and the first prompt as one argument (plan decision 12). Codex takes
// no session ID chosen up front, so s.AgentSessionID is not used: Focus
// learns Codex's from the first hook's session_id. The "--" ends the
// options, so a prompt that starts with "-" is never read as one.
func (d *Driver) LaunchCommand(s agent.SessionSpec, firstPrompt string) []string {
	argv := []string{d.bin()}
	if s.Model != "" {
		argv = append(argv, "--model", s.Model)
	}
	return append(argv, "--", firstPrompt)
}

// ResumeCommand continues the session's conversation, on the session's
// model when it has one. The "--" keeps an ID that starts with "-" an ID,
// as Codex's own resume hint does.
func (d *Driver) ResumeCommand(s agent.Session) []string {
	argv := []string{d.bin(), "resume"}
	if s.Model != "" {
		argv = append(argv, "--model", s.Model)
	}
	return append(argv, "--", s.AgentSessionID)
}

// ResumePromptCommand is ResumeCommand with a prompt after the session ID,
// so both follow the "--".
func (d *Driver) ResumePromptCommand(s agent.Session, prompt string) []string {
	return append(d.ResumeCommand(s), prompt)
}
