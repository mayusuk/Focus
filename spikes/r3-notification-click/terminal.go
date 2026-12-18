package main

import (
	"fmt"
	"strings"
	"time"
)

// Action is what `open <session>` does.
type Action int

const (
	ActionOpen  Action = iota // start the stand-in in a new iTerm2 window
	ActionRaise               // write the request and raise the stand-in's window
)

func (a Action) String() string {
	if a == ActionRaise {
		return "raise"
	}
	return "open"
}

// staleAfter is how old the stand-in's heartbeat may be before it counts as
// gone. It beats every second.
const staleAfter = 5 * time.Second

// Choose decides between raising the running stand-in and opening a new one.
// It raises only when a valid window is recorded, its process is alive and
// its heartbeat is fresh; the heartbeat guards against a reused pid.
func Choose(w WindowRef, recorded bool, loadErr error, beat, now time.Time, alive func(int) bool) (Action, string) {
	switch {
	case !recorded:
		return ActionOpen, "no stand-in recorded"
	case loadErr != nil:
		return ActionOpen, loadErr.Error()
	case !alive(w.PID):
		return ActionOpen, fmt.Sprintf("pid %d is gone", w.PID)
	case now.Sub(beat) > staleAfter:
		return ActionOpen, fmt.Sprintf("heartbeat is %s old", now.Sub(beat).Round(time.Second))
	}
	return ActionRaise, fmt.Sprintf("pid %d alive in %s", w.PID, w.App)
}

// The AppleScripts take their values from argv (`on run argv`) rather than
// from text pasted into the script, so a session name can never change the
// script.

// iTerm2: find the session by its UUID, unminimise its window, select the
// window, tab and session, and bring iTerm2 to the front.
var raiseITermScript = []string{
	`on run argv`,
	`set sid to item 1 of argv`,
	`tell application "iTerm2"`,
	`repeat with w in windows`,
	`repeat with t in tabs of w`,
	`repeat with s in sessions of t`,
	`if (id of s as text) is sid then`,
	`try`,
	`if miniaturized of w then set miniaturized of w to false`,
	`end try`,
	`select w`,
	`tell t to select`,
	`tell s to select`,
	`activate`,
	`return "raised iTerm2 session " & sid`,
	`end if`,
	`end repeat`,
	`end repeat`,
	`end repeat`,
	`end tell`,
	`error "no iTerm2 session " & sid`,
	`end run`,
}

// Terminal.app: find the tab by its tty, unminimise its window, select the
// tab, put the window in front and bring Terminal.app to the front.
var raiseTerminalScript = []string{
	`on run argv`,
	`set ttyPath to item 1 of argv`,
	`tell application "Terminal"`,
	`repeat with w in windows`,
	`repeat with t in tabs of w`,
	`if (tty of t) is ttyPath then`,
	`if miniaturized of w then set miniaturized of w to false`,
	`set selected tab of w to t`,
	`set index of w to 1`,
	`activate`,
	`return "raised Terminal.app tab " & ttyPath`,
	`end if`,
	`end repeat`,
	`end repeat`,
	`end tell`,
	`error "no Terminal.app tab on " & ttyPath`,
	`end run`,
}

// iTerm2, stand-in not running: open a new window and type the command into
// its login shell, so PATH and quoting are the shell's. If iTerm2 was not
// running, launching it may open its own default window; the spike reuses
// that window instead of adding a second one.
var openITermScript = []string{
	`on run argv`,
	`set cmd to item 1 of argv`,
	`set wasRunning to application "iTerm2" is running`,
	`tell application "iTerm2"`,
	`activate`,
	`if wasRunning or (count of windows) is 0 then`,
	`set w to (create window with default profile)`,
	`else`,
	`set w to current window`,
	`end if`,
	`tell current session of w to write text cmd`,
	`end tell`,
	`return "opened iTerm2 window"`,
	`end run`,
}

// Terminal.app, when iTerm2 is not installed: a script naming iTerm2's terms
// does not even compile without iTerm2's dictionary, so `open` checks first
// and uses Terminal.app's `do script`, which opens a new window running cmd
// in the login shell.
var openTerminalScript = []string{
	`on run argv`,
	`set cmd to item 1 of argv`,
	`tell application "Terminal"`,
	`do script cmd`,
	`activate`,
	`end tell`,
	`return "opened Terminal.app window"`,
	`end run`,
}

// iTermPaths are where iTerm2 is installed, normally.
var iTermPaths = []string{"/Applications/iTerm.app", "~/Applications/iTerm.app"}

// ITermInstalled reports whether iTerm2 is in one of iTermPaths.
func ITermInstalled(home string, exists func(string) bool) bool {
	for _, p := range iTermPaths {
		if strings.HasPrefix(p, "~/") {
			if home == "" {
				continue
			}
			p = home + p[1:]
		}
		if exists(p) {
			return true
		}
	}
	return false
}

// osascriptArgs builds `osascript -e line ... arg ...`.
func osascriptArgs(script []string, argv ...string) []string {
	args := make([]string, 0, 2*len(script)+len(argv))
	for _, l := range script {
		args = append(args, "-e", l)
	}
	return append(args, argv...)
}

// RaiseArgs is the osascript argument list that raises w.
func RaiseArgs(w WindowRef) ([]string, error) {
	if err := w.Validate(); err != nil {
		return nil, err
	}
	if w.App == AppITerm2 {
		return osascriptArgs(raiseITermScript, w.ITermID), nil
	}
	return osascriptArgs(raiseTerminalScript, w.TTY), nil
}

// OpenArgs is the osascript argument list that opens the stand-in at session
// in a new iTerm2 window, or a new Terminal.app window when iTerm2 is not
// installed.
func OpenArgs(iterm bool, bin, dir, session string) []string {
	cmd := ShellJoin("env", "FOCUS_SPIKE_DIR="+dir, bin, "tui", session)
	if !iterm {
		return osascriptArgs(openTerminalScript, cmd)
	}
	return osascriptArgs(openITermScript, cmd)
}

// ShellQuote quotes s for /bin/sh.
func ShellQuote(s string) string {
	if s != "" && strings.Trim(s, "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789-_./=:@%+,") == "" {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// ShellJoin quotes each word and joins them with spaces.
func ShellJoin(words ...string) string {
	q := make([]string, len(words))
	for i, w := range words {
		q[i] = ShellQuote(w)
	}
	return strings.Join(q, " ")
}
