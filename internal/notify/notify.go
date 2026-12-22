// Package notify posts system notifications (plan.md, Interfaces: Notifier;
// K11). It uses terminal-notifier, whose one group makes a new alert replace
// the last and whose click runs a command, and falls back to AppleScript,
// which has neither, when terminal-notifier is not on PATH.
//
// It only posts. When to notify, and what to say, is internal/core's to
// decide. Do Not Disturb and Focus modes stay the system's job (FR-039), so
// nothing here passes -ignoreDnD, nor -sender or -activate, which would
// replace the click command.
package notify

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
)

// DefaultTimeout bounds one post: hooks notify, and an agent waits for its
// hooks (Phase 2 plan decision 11).
const DefaultTimeout = 2 * time.Second

// The programs a System posts with, as Tool.Name gives them.
const (
	TerminalNotifier = "terminal-notifier"
	AppleScript      = "osascript"
)

// Notifier posts a notification. One posted with the same group replaces the
// last; onClick is a shell command that runs when the developer chooses it.
type Notifier interface {
	Notify(group, title, body, onClick string) error
}

// System is the Notifier for macOS's Notification Center. Its zero value is
// ready to use.
type System struct {
	// Timeout bounds each post, from start to return; zero means
	// DefaultTimeout.
	Timeout time.Duration
}

var _ Notifier = System{}

// Tool is a program that posts notifications.
type Tool struct {
	// Name is TerminalNotifier or AppleScript.
	Name string
	// Path is where it was found on PATH.
	Path string
}

// Fallback says that the tool is AppleScript, so notifications have no click
// action and don't replace each other.
func (t Tool) Fallback() bool { return t.Name == AppleScript }

// Available reports which tool Notify will use: terminal-notifier, or the
// AppleScript fallback without it. It fails when neither is on PATH.
func (System) Available() (Tool, error) {
	for _, name := range []string{TerminalNotifier, AppleScript} {
		if path, err := exec.LookPath(name); err == nil {
			return Tool{Name: name, Path: path}, nil
		}
	}
	return Tool{}, errors.New("can't post notifications: neither terminal-notifier nor osascript is on PATH")
}

// Notify posts a notification with the tool Available reports. Posting with
// the fallback is not an error, though it ignores group and onClick.
func (s System) Notify(group, title, body, onClick string) error {
	tool, err := s.Available()
	if err != nil {
		return err
	}
	args := terminalNotifierArgs(group, title, body, onClick)
	if tool.Fallback() {
		args = appleScriptArgs(title, body)
	}
	return s.run(tool, args)
}

// run runs the tool and returns within the timeout, even when a child of the
// tool outlives it and keeps its stderr open: the tool is killed a little
// before the bound, which leaves time to stop waiting for that child.
func (s System) run(tool Tool, args []string) error {
	timeout := s.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	grace := timeout / 10
	ctx, cancel := context.WithTimeout(context.Background(), timeout-2*grace)
	defer cancel()

	var stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, tool.Path, args...)
	cmd.Stderr = &stderr
	cmd.WaitDelay = grace
	err := cmd.Run()
	switch {
	case err == nil, errors.Is(err, exec.ErrWaitDelay):
		// ErrWaitDelay: the tool itself exited 0, so it has posted.
		return nil
	case ctx.Err() != nil:
		return fmt.Errorf("%s did not finish within %v: %w", tool.Name, timeout, ctx.Err())
	}
	if msg := strings.TrimSpace(stderr.String()); msg != "" {
		return fmt.Errorf("%s: %w: %s", tool.Name, err, msg)
	}
	return fmt.Errorf("%s: %w", tool.Name, err)
}

// terminalNotifierArgs is terminal-notifier's argument list.
func terminalNotifierArgs(group, title, body, onClick string) []string {
	var args []string
	add := func(flag, value string) { args = append(args, flag, escape(value)) }
	if group != "" {
		add("-group", group)
	}
	add("-title", title)
	add("-message", body)
	if onClick != "" {
		add("-execute", onClick)
	}
	return args
}

// escape prepares a value for terminal-notifier, which reads its options
// through macOS's NSUserDefaults and strips one leading backslash from each.
// NSUserDefaults drops a value that starts with "-" or "[", and reads one
// that starts with "(", "{", "<" or a double quote, even after spaces, as a
// property list. A backslash in front keeps the value a string; one that
// starts with a backslash needs another, or it would lose its own.
func escape(value string) string {
	if strings.HasPrefix(value, `\`) {
		return `\` + value
	}
	if s := strings.TrimSpace(value); s != "" && strings.ContainsRune(`-[({<"`, rune(s[0])) {
		return `\` + value
	}
	return value
}

// appleScript posts its two arguments as a title and a message. They reach
// it through argv, never pasted into the script, so no text can change what
// the script does.
var appleScript = []string{
	`on run argv`,
	`display notification (item 2 of argv) with title (item 1 of argv)`,
	`end run`,
}

// appleScriptArgs is osascript's argument list for the fallback.
func appleScriptArgs(title, body string) []string {
	var args []string
	for _, line := range appleScript {
		args = append(args, "-e", line)
	}
	// After "--", a title that starts with "-" is not read as an option.
	return append(args, "--", title, body)
}
