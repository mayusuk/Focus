package terminal

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
)

// RunFunc runs a command and returns its standard output. A command that
// fails returns a *CommandError carrying its standard error.
type RunFunc func(ctx context.Context, name string, args ...string) (string, error)

// CommandError is a command that failed, with what it wrote to stderr.
type CommandError struct {
	Name   string
	Err    error
	Stderr string
}

func (e *CommandError) Error() string {
	if s := strings.TrimSpace(e.Stderr); s != "" {
		return fmt.Sprintf("%s: %v: %s", e.Name, e.Err, s)
	}
	return fmt.Sprintf("%s: %v", e.Name, e.Err)
}

func (e *CommandError) Unwrap() error { return e.Err }

// ExecRun runs the command with os/exec.
func ExecRun(ctx context.Context, name string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), &CommandError{Name: name, Err: err, Stderr: stderr.String()}
	}
	return stdout.String(), nil
}

// ErrAutomationDenied is macOS refusing to let the app that ran Focus
// control the terminal (AppleScript error -1743). Errors that are it are
// *AutomationError, which says how to allow it.
var ErrAutomationDenied = errors.New("terminal: macOS denied Automation")

// AutomationError is ErrAutomationDenied for one terminal.
type AutomationError struct {
	Terminal string // the terminal's name, such as "iTerm2"
}

func (e *AutomationError) Error() string {
	return fmt.Sprintf("macOS doesn't allow Focus to control %s (Automation, -1743); %s", e.Terminal, e.Fix())
}

// Fix says how to allow it.
func (e *AutomationError) Fix() string {
	return fmt.Sprintf("open System Settings, Privacy & Security, Automation, and allow the app that ran Focus to control %s", e.Terminal)
}

// Is makes errors.Is(err, ErrAutomationDenied) true.
func (e *AutomationError) Is(target error) bool { return target == ErrAutomationDenied }

// scriptError explains a failed osascript run that did what: the
// Automation permission, a timeout, or osascript's own message.
func scriptError(ctx context.Context, what, bundle string, err error) error {
	var ce *CommandError
	switch {
	case errors.As(err, &ce) && strings.Contains(ce.Stderr, "(-1743)"):
		return fmt.Errorf("terminal: %s: %w", what, &AutomationError{Terminal: appName(bundle)})
	case errors.Is(ctx.Err(), context.DeadlineExceeded):
		return fmt.Errorf("terminal: %s: osascript timed out (macOS may be waiting for an answer to its Automation prompt): %w", what, err)
	}
	return fmt.Errorf("terminal: %s: %w", what, err)
}
