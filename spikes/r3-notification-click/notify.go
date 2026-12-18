package main

import "fmt"

// Group is the one notification group Focus uses (K11): each new alert
// replaces the last.
const Group = "focus"

// Note is one notification.
type Note struct {
	Session string
	Body    string // the session's question or error
	Count   int    // sessions that need the developer; 0 or 1 means just this one
}

// Title names the session, or says how many sessions need the developer.
func (n Note) Title() string {
	if n.Count > 1 {
		return fmt.Sprintf("Focus: %d sessions need you", n.Count)
	}
	return "Focus: " + n.Session + " needs you"
}

// Message is the notification body; it always names the session the click
// opens, since with several waiting the title no longer does.
func (n Note) Message() string {
	body := n.Body
	if body == "" {
		body = "Blocked"
	}
	return n.Session + ": " + body
}

// ClickCommand is the shell command a click runs. terminal-notifier runs it
// with a minimal environment, so it names the binary by absolute path and
// passes the state directory explicitly rather than trusting PATH or TMPDIR.
// Its output goes to click.log, since nobody sees it otherwise.
func ClickCommand(bin, dir, session string) string {
	return ShellJoin("env", "FOCUS_SPIKE_DIR="+dir, bin, "open", session) +
		" >>" + ShellQuote(dir+"/click.log") + " 2>&1"
}

// TerminalNotifierArgs is the argument list for terminal-notifier. It never
// passes -ignoreDnD, so Do Not Disturb and Focus modes hold the notification,
// and never -sender or -activate, which would replace the click action.
func TerminalNotifierArgs(n Note, click string) []string {
	return []string{
		"-group", Group,
		"-title", n.Title(),
		"-message", n.Message(),
		"-execute", click,
	}
}

// fallbackScript posts a notification with AppleScript. It has no click
// action and no group: macOS attributes it to Script Editor, and a click
// opens Script Editor (plan.md K11 keeps it only as a fallback).
var fallbackScript = []string{
	`on run argv`,
	`display notification (item 2 of argv) with title (item 1 of argv)`,
	`end run`,
}

// FallbackArgs is the osascript argument list for the fallback notification.
func FallbackArgs(n Note) []string {
	return osascriptArgs(fallbackScript, n.Title(), n.Message())
}
