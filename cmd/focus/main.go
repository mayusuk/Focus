// Command focus is the Focus binary. Phase 1 builds it up a command at a
// time (plan.md, Source layout; Commands): so far it has the TUI (focus
// with no arguments, or focus --open <session>), --version, the hooks that
// agents and tmux call (focus hook claude, focus hook codex, focus hook
// tmux), focus done, focus status, focus open, focus doctor, and focus hooks
// install and remove. The other subcommands come with their tasks.
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/tui"
)

// version is set at build time with -ldflags "-X main.version=...".
var version = "dev"

func main() {
	os.Exit(newApp().run(os.Args[1:]))
}

// app is one run of focus: its streams, and what tests swap out. The data
// directory comes from FOCUS_HOME (config.Dir), and the session from
// FOCUS_SESSION, as in production.
type app struct {
	stdin          io.Reader
	stdout, stderr io.Writer
	// now is the clock.
	now func() time.Time
	// codeHost answers the pr finish signal; GitHub through gh when nil.
	codeHost codehost.CodeHost
	// host is where the TUI's dispatcher runs sessions; Focus's tmux server
	// when nil.
	host host.SessionHost
	// capture returns the last lines of a tmux target's pane.
	capture func(target string, lines int) (string, error)
	// paneState says what a tmux target's pane is doing.
	paneState func(target string) core.PaneState
	// holdDeadline is how long focus hook holds a permission request before
	// it releases it; core.HoldDeadline of the agent's driver when zero.
	holdDeadline time.Duration
	// ppid is the parent process's ID, which a held hook watches to notice
	// that the agent went away, and from which the hook of a session started
	// outside Focus looks for the agent.
	ppid func() int
	// processes is where that hook looks; the system's when nil.
	processes process.Table
	// focusBin is this focus binary's absolute path, which Focus's hooks
	// run.
	focusBin func() (string, error)
	// claudeSettings is Claude Code's user settings file, where focus hooks
	// writes and focus doctor looks; empty means claude.SettingsFile(), from
	// HOME or CLAUDE_CONFIG_DIR.
	claudeSettings string
	// runCmd runs git, tmux, terminal-notifier and the agents' checks for focus
	// doctor, and gh runs gh; the real commands when nil.
	runCmd core.CommandRunner
	gh     ghcli.Runner
	// getenv reads the environment, for the TUI's start-up check of $TMUX, and
	// for the terminal of a session started outside Focus.
	getenv func(string) string
	// terminal controls the terminal that [defaults] terminal names, for
	// focus open; terminal.New when nil.
	terminal func(configured string) terminal.Terminal
	// mainTerminal is the terminal focus doctor checks, by the same name;
	// terminal.New when nil.
	mainTerminal func(configured string) *terminal.Mac
	// detach detaches the tmux client on a tty from the data directory's
	// tmux server, whose socket is under tmpDir, the TUI's $TMUX_TMPDIR, and
	// reports whether there was one; tmux when nil.
	detach func(dataDir, tmpDir, tty string) (bool, error)
	// notifier posts notifications; the system's when nil. front asks macOS
	// whether the TUI's window is in front; the terminal package when nil.
	notifier notify.Notifier
	front    func(context.Context, terminal.WindowRef) (terminal.Placement, error)
	// keymap is keymap.toml as the TUI read it at its start; nil when it has
	// problems, and then nothing in it counts.
	keymap *config.Keymap
	// runTUI runs the TUI once its start-up checks pass; tui.Run when nil.
	runTUI func(context.Context, tui.RunOptions) error
}

func newApp() *app {
	return &app{stdin: os.Stdin, stdout: os.Stdout, stderr: os.Stderr, now: time.Now, capture: tmuxCapture, paneState: tmuxPaneState,
		ppid: os.Getppid, focusBin: executable, getenv: os.Getenv}
}

// Exit codes. A hook never exits 2: the agents read 2 from a hook as
// "block" (deny the permission, stop the tool), and a Focus failure must
// never decide for the developer.
const (
	exitOK    = 0
	exitError = 1
	exitUsage = 2
)

// run handles the command-line arguments and returns the exit code.
func (a *app) run(args []string) int {
	if len(args) == 1 && (args[0] == "--version" || args[0] == "version") {
		fmt.Fprintf(a.stdout, "focus %s\n", version)
		return exitOK
	}
	if len(args) == 0 {
		return a.openTUI("")
	}
	switch args[0] {
	case "hook":
		return a.hookCommand(args[1:])
	case "done":
		if len(args) == 1 {
			return a.done()
		}
		fmt.Fprintln(a.stderr, "usage: focus done")
		return exitUsage
	case "doctor":
		if len(args) == 1 {
			return a.doctor(false)
		}
		if len(args) == 2 && args[1] == "--notify" {
			return a.doctor(true)
		}
		fmt.Fprintln(a.stderr, "usage: focus doctor [--notify]")
		return exitUsage
	case "open":
		if len(args) == 1 {
			return a.open("")
		}
		if len(args) == 2 && args[1] != "" {
			return a.open(args[1])
		}
		fmt.Fprintln(a.stderr, "usage: focus open [<session>]")
		return exitUsage
	case "--open":
		if len(args) == 2 && args[1] != "" {
			return a.openTUI(args[1])
		}
		fmt.Fprintln(a.stderr, "usage: focus --open <session>")
		return exitUsage
	case "hooks":
		return a.hooksCommand(args[1:])
	case "status":
		if len(args) == 1 {
			return a.status()
		}
		fmt.Fprintln(a.stderr, "usage: focus status")
		return exitUsage
	}
	fmt.Fprintln(a.stderr, "focus: not built yet; this build has only the TUI (focus alone, or --open <session>), --version, hook, done, status, open, doctor and hooks")
	return exitUsage
}
