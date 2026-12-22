// Package claude is the AgentDriver for Claude Code: its launch and resume
// commands, the hooks Focus adds to ~/.claude/settings.json, the mapping of
// its hook payloads onto the rules' facts, its permission answers, and a
// session's one-line summary from its transcript (plan.md, Interfaces and
// Session state engine; spikes/FINDINGS.md, Inputs for Phase 1).
//
// Resuming with a prompt follows `claude --help` of Claude Code 2.1.355: its
// usage is "claude [options] [command] [prompt]", and "--resume [value]" is
// one of the options, so the prompt after "--" is the same argument a launch
// passes. Only the help was checked, not a session resumed that way.
package claude

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/mayusuk/focus/internal/agent"
)

// Name is the driver's name, as in `focus hook claude` and config.toml's
// agent = "claude".
const Name = "claude"

// Aliases are the models Focus offers for Claude Code before any the config
// names. Claude Code resolves each to the latest model of its family.
var Aliases = []string{"opus", "sonnet", "haiku"}

// Runner runs a command and returns its standard output. A command that
// exits non-zero returns its output with an *exec.ExitError; one that is not
// installed returns an error that wraps exec.ErrNotFound. Tests pass a fake.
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

// Driver is Claude Code's AgentDriver.
type Driver struct {
	// Bin is the claude command, "claude" by default, found on PATH.
	Bin string
	// SettingsFile is Claude Code's user settings file, where Focus's hooks
	// go. Tests point it at a temporary file.
	SettingsFile string
	// FocusBin is the absolute path of the focus binary, which Check looks
	// for in the hooks.
	FocusBin string
	// Models are models the config names for Claude Code, offered after the
	// aliases.
	Models []string
	// ModelsFrom, when set, gives the config's models at each Check in
	// place of Models, for a driver made before the config is read, such
	// as the TUI's, whose config changes while it runs.
	ModelsFrom func() []string
	// Run runs commands; ExecRunner when nil.
	Run Runner
}

var (
	_ agent.AgentDriver    = (*Driver)(nil)
	_ agent.HookRemover    = (*Driver)(nil)
	_ agent.HookTimer      = (*Driver)(nil)
	_ agent.InstallChecker = (*Driver)(nil)
	_ agent.SessionIDTaker = (*Driver)(nil)
	_ agent.PromptResumer  = (*Driver)(nil)
)

// New returns the driver for the developer's own Claude Code: claude from
// PATH and its user settings file (SettingsFile).
func New(focusBin string, models []string) *Driver {
	return &Driver{Bin: "claude", SettingsFile: SettingsFile(), FocusBin: focusBin, Models: models}
}

// SettingsFile is Claude Code's user settings file: settings.json in
// CLAUDE_CONFIG_DIR when that is set, as Claude Code itself reads it, and
// in ~/.claude otherwise.
func SettingsFile() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return filepath.Join(dir, "settings.json")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return filepath.Join(".claude", "settings.json")
	}
	return filepath.Join(home, ".claude", "settings.json")
}

// Name is "claude".
func (d *Driver) Name() string { return Name }

// TakesSessionID: --session-id starts Claude Code under Focus's ID.
func (d *Driver) TakesSessionID() bool { return true }

func (d *Driver) bin() string {
	if d.Bin == "" {
		return "claude"
	}
	return d.Bin
}

// LaunchCommand starts a new interactive session under the session ID Focus
// chose, so Focus knows it before any hook fires, with the model when one
// is set, and the first prompt as one argument (plan decision 9). The "--"
// ends the options, so a prompt that starts with "-" is never read as one.
func (d *Driver) LaunchCommand(s agent.SessionSpec, firstPrompt string) []string {
	argv := []string{d.bin(), "--session-id", s.AgentSessionID}
	if s.Model != "" {
		argv = append(argv, "--model", s.Model)
	}
	return append(argv, "--", firstPrompt)
}

// ResumeCommand continues the session's conversation, on the session's
// model when it has one, since Claude Code would otherwise resume on its
// default.
func (d *Driver) ResumeCommand(s agent.Session) []string {
	argv := []string{d.bin(), "--resume", s.AgentSessionID}
	if s.Model != "" {
		argv = append(argv, "--model", s.Model)
	}
	return argv
}

// ResumePromptCommand is ResumeCommand with a prompt as its last argument,
// after a "--" as in LaunchCommand.
func (d *Driver) ResumePromptCommand(s agent.Session, prompt string) []string {
	return append(d.ResumeCommand(s), "--", prompt)
}
