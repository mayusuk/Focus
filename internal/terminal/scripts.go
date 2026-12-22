package terminal

// The AppleScripts, one statement per line, each passed to osascript as its
// own -e. Every value comes in through `on run argv`, never through the
// script's text, so a tty or a session name can't change what a script does.
// They name each terminal by its bundle ID. A script that tells iTerm2
// anything compiles only where iTerm2 is installed, so callers check first.

// The raise scripts walk the windows, but act on the match only through
// `window id wid` and positions inside that window. A loop variable such as w
// is a reference by position ("item 2 of windows"), looked up again on each
// use, and unminimising or selecting a window changes the windows' order.

// The replies of the raise scripts; the count scripts share the last.
const (
	replyRaised     = "raised"
	replyMissing    = "missing"
	replyNotRunning = "not running"
)

// raiseITermScript finds the session with the UUID in argv, unminimises its
// window, selects the window, tab and session, and brings iTerm2 to the
// front. It never launches iTerm2.
var raiseITermScript = []string{
	`on run argv`,
	`set sid to item 1 of argv`,
	`if not (application id "com.googlecode.iterm2" is running) then return "not running"`,
	`tell application id "com.googlecode.iterm2"`,
	`repeat with w in windows`,
	`set wid to id of w`,
	`set tabNo to 0`,
	`repeat with t in tabs of window id wid`,
	`set tabNo to tabNo + 1`,
	`set sessionNo to 0`,
	`repeat with s in sessions of t`,
	`set sessionNo to sessionNo + 1`,
	`if (id of s as text) is sid then`,
	`try`,
	`if miniaturized of window id wid then set miniaturized of window id wid to false`,
	`end try`,
	`select window id wid`,
	`tell tab tabNo of window id wid to select`,
	`tell session sessionNo of tab tabNo of window id wid to select`,
	`activate`,
	`return "raised"`,
	`end if`,
	`end repeat`,
	`end repeat`,
	`end repeat`,
	`end tell`,
	`return "missing"`,
	`end run`,
}

// raiseTerminalScript finds the tab on the tty in argv, unminimises its
// window, selects the tab, puts the window in front and brings Terminal.app
// to the front. It never launches Terminal.app.
var raiseTerminalScript = []string{
	`on run argv`,
	`set ttyPath to item 1 of argv`,
	`if not (application id "com.apple.Terminal" is running) then return "not running"`,
	`tell application id "com.apple.Terminal"`,
	`repeat with w in windows`,
	`set wid to id of w`,
	`set tabNo to 0`,
	`repeat with t in tabs of window id wid`,
	`set tabNo to tabNo + 1`,
	`if (tty of t) is ttyPath then`,
	`try`,
	`if miniaturized of window id wid then set miniaturized of window id wid to false`,
	`end try`,
	`set selected tab of window id wid to tab tabNo of window id wid`,
	`set index of window id wid to 1`,
	`activate`,
	`return "raised"`,
	`end if`,
	`end repeat`,
	`end repeat`,
	`end tell`,
	`return "missing"`,
	`end run`,
}

// openITermScript opens a new iTerm2 window and types the command line in
// argv into its login shell, so PATH and quoting are the shell's. When iTerm2
// wasn't running, launching it opens a window of its own, which is used
// instead of adding a second one.
var openITermScript = []string{
	`on run argv`,
	`set cmd to item 1 of argv`,
	`set wasRunning to application id "com.googlecode.iterm2" is running`,
	`tell application id "com.googlecode.iterm2"`,
	`activate`,
	`if wasRunning or (count of windows) is 0 then`,
	`set w to (create window with default profile)`,
	`else`,
	`set w to current window`,
	`end if`,
	`tell current session of w to write text cmd`,
	`end tell`,
	`end run`,
}

// openTerminalScript opens a new Terminal.app window that runs the command
// line in argv in the login shell.
var openTerminalScript = []string{
	`on run argv`,
	`set cmd to item 1 of argv`,
	`tell application id "com.apple.Terminal"`,
	`do script cmd`,
	`activate`,
	`end tell`,
	`end run`,
}

// The front-tab scripts run only when their terminal is already the front
// app, since telling an app that isn't running launches it.

// frontITermScript replies with the unique ID and tty of the current session
// of iTerm2's current window, on two lines.
var frontITermScript = []string{
	`tell application id "com.googlecode.iterm2"`,
	`set s to current session of current window`,
	`return (unique ID of s) & (character id 10) & (tty of s)`,
	`end tell`,
}

// frontTerminalScript replies with the tty of the selected tab of
// Terminal.app's front window.
var frontTerminalScript = []string{
	`tell application id "com.apple.Terminal"`,
	`return tty of selected tab of front window`,
	`end tell`,
}

// The count scripts send the terminal one harmless Apple event, for
// CheckAutomation. They ask for its windows and not its name, since
// AppleScript knows an app's name by itself: `get name` sends nothing, and
// succeeds even where Automation is denied. They never launch the terminal.

// countITermScript replies with how many windows iTerm2 has.
var countITermScript = []string{
	`if not (application id "com.googlecode.iterm2" is running) then return "not running"`,
	`tell application id "com.googlecode.iterm2" to return (count of windows)`,
}

// countTerminalScript replies with how many windows Terminal.app has.
var countTerminalScript = []string{
	`if not (application id "com.apple.Terminal" is running) then return "not running"`,
	`tell application id "com.apple.Terminal" to return (count of windows)`,
}

// osascriptArgs builds `osascript -e <line> ... <argv> ...`.
func osascriptArgs(script []string, argv ...string) []string {
	args := make([]string, 0, 2*len(script)+len(argv))
	for _, l := range script {
		args = append(args, "-e", l)
	}
	return append(args, argv...)
}
