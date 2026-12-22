package tui

import (
	"os"
	"path/filepath"

	"github.com/mayusuk/focus/internal/terminal"
)

// Terminal is the terminal the TUI runs in, as the ui row records it
// (FINDINGS change 3): what a notification's click raises, and what the
// front-window fallback compares with.
type Terminal struct {
	// Program is $TERM_PROGRAM, such as "iTerm.app" or "Apple_Terminal".
	Program string
	// BundleID is the terminal app's bundle ID, such as
	// "com.googlecode.iterm2".
	BundleID string
	// TTY is the TUI's terminal device, such as /dev/ttys003.
	TTY string
	// ITermSession is iTerm2's session UUID, empty outside iTerm2.
	ITermSession string
	// TmuxTmpDir is $TMUX_TMPDIR, the folder of the tmux sockets the TUI's
	// tmux commands use, as an absolute path. Empty when unset.
	TmuxTmpDir string
}

// DetectTerminal reads the terminal the TUI runs in from its environment,
// and its tty from the first of files that is a terminal, such as stdin
// and then stdout. A tty it can't name is left empty.
func DetectTerminal(getenv func(string) string, files ...*os.File) Terminal {
	if getenv == nil {
		getenv = os.Getenv
	}
	t := Terminal{
		Program: getenv("TERM_PROGRAM"),
		// macOS gives an app's children its bundle ID.
		BundleID:     getenv("__CFBundleIdentifier"),
		ITermSession: ITermSessionUUID(getenv),
	}
	if dir := getenv("TMUX_TMPDIR"); dir != "" {
		// focus open uses it from another working directory.
		if abs, err := filepath.Abs(dir); err == nil {
			dir = abs
		}
		t.TmuxTmpDir = dir
	}
	if t.BundleID == "" {
		t.BundleID = terminal.BundleFor(t.Program)
	}
	for _, f := range files {
		if f == nil {
			continue
		}
		if name, err := TTYName(f); err == nil {
			t.TTY = name
			break
		}
	}
	return t
}

// ITermSessionUUID returns iTerm2's session UUID from $ITERM_SESSION_ID, as
// terminal.ParseITermSessionID reads it, or "" when it holds none. It is
// never read inside tmux, where the variable can be left over from another
// tab, nor in a terminal other than iTerm2, which may have inherited it from
// one.
func ITermSessionUUID(getenv func(string) string) string {
	if getenv("TMUX") != "" || getenv("TERM_PROGRAM") != terminal.AppITerm2 {
		return ""
	}
	uuid, err := terminal.ParseITermSessionID(getenv("ITERM_SESSION_ID"))
	if err != nil {
		return ""
	}
	return uuid
}
