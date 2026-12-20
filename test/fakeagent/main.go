// Command fakeagent stands in for Claude Code's claude inside a tmux pane,
// so integration tests can drive Focus without model calls (plan.md,
// Testing strategy). Point the Claude driver's Bin at it.
//
// It takes the arguments the driver's LaunchCommand and ResumeCommand build:
//
//	fakeagent --session-id <uuid> [--model <model>] [--] <first prompt>
//	fakeagent --resume <uuid> [--model <model>]
//
// It reads Claude Code's hooks from FAKEAGENT_SETTINGS, or else from
// settings.json in CLAUDE_CONFIG_DIR or ~/.claude, as Claude Code does, and
// runs every command hook for each event it fires: through the shell, in its
// working directory, with the payload on stdin, its own environment
// (FOCUS_SESSION included) plus CLAUDE_PROJECT_DIR, in parallel, and killed
// at the hook's timeout (600 seconds by default). A missing settings file
// means no hooks.
//
// What it does comes from the script in the file FAKEAGENT_SCRIPT names: one
// step per line, with blank lines and lines starting with "#" skipped.
//
//	prompt            UserPromptSubmit with the first prompt; once that is
//	                  used, with the next line typed into the pane
//	wait              waits for a line typed into the pane, then
//	                  UserPromptSubmit with it
//	tool <name>       PreToolUse, then PostToolUse, for the tool
//	ask <text>        prints the text, then Stop with it as the last message
//	permission <tool> PermissionRequest; prints "approved" or
//	                  "denied (<message>)" for a hook's answer, and with no
//	                  answer shows its own dialog, "Allow <tool>? (y/n)", and
//	                  waits for a y or n line
//	limit <kind>      StopFailure with the error type rate_limit,
//	                  authentication_failed, billing_error or server_error
//	crash <code>      exits with the code (1 to 255) and no SessionEnd
//	exit              SessionEnd, then exits 0
//	commit            adds a line to fakeagent.txt and commits everything,
//	                  as a Bash tool call
//	push              git push --set-upstream origin HEAD, as a Bash call
//	done              runs `focus done` as a Bash call: FAKEAGENT_FOCUS
//	                  names the focus binary, or else focus on PATH
//	sleep <ms>        waits that many milliseconds
//
// A malformed script fails before anything runs, with exit code 2 and the
// file and line of the problem.
//
// After the last step it stays at its prompt, as Claude Code does: each line
// typed fires UserPromptSubmit then Stop, until its input closes.
//
// It prints what it does to the pane in plain lines, for Capture. Each
// SIGINT is counted and printed ("SIGINT <n>"); one that arrives during a
// step interrupts it (killing any hook still running, after a SIGTERM),
// prints "interrupted", fires Notification idle_prompt, and the script goes
// on with the next step.
package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
)

func main() {
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

// options are the command-line arguments.
type options struct {
	SessionID string
	Model     string
	Resume    bool
	Prompt    string
	HasPrompt bool
}

// parseArgs reads the arguments Claude Code's LaunchCommand and
// ResumeCommand build.
func parseArgs(args []string) (options, error) {
	var o options
	var positional []string
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch a {
		case "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case "--session-id", "--model", "--resume":
			if i+1 >= len(args) {
				return o, fmt.Errorf("%s needs a value", a)
			}
			i++
			switch a {
			case "--session-id":
				o.SessionID = args[i]
			case "--model":
				o.Model = args[i]
			case "--resume":
				o.SessionID, o.Resume = args[i], true
			}
		default:
			if strings.HasPrefix(a, "-") {
				return o, fmt.Errorf("unknown option %q", a)
			}
			positional = append(positional, a)
		}
	}
	switch len(positional) {
	case 0:
	case 1:
		o.Prompt, o.HasPrompt = positional[0], true
	default:
		return o, fmt.Errorf("want one prompt argument, got %d", len(positional))
	}
	if o.SessionID == "" {
		o.SessionID = newUUID()
	}
	return o, nil
}

// configDir is Claude Code's config directory.
func configDir() string {
	if dir := os.Getenv("CLAUDE_CONFIG_DIR"); dir != "" {
		return dir
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".claude"
	}
	return filepath.Join(home, ".claude")
}

// settingsFile is the settings file the hooks come from.
func settingsFile() string {
	if f := os.Getenv("FAKEAGENT_SETTINGS"); f != "" {
		return f
	}
	return filepath.Join(configDir(), "settings.json")
}

// run is the fake agent; it returns the exit code.
func run(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	fail := func(err error) int {
		fmt.Fprintln(stderr, "fakeagent:", err)
		return 2
	}
	opts, err := parseArgs(args)
	if err != nil {
		return fail(err)
	}
	scriptPath := os.Getenv("FAKEAGENT_SCRIPT")
	if scriptPath == "" {
		return fail(errors.New("FAKEAGENT_SCRIPT is not set; it names the script file"))
	}
	steps, err := parseScriptFile(scriptPath)
	if err != nil {
		return fail(err)
	}
	hooks, err := loadHooks(settingsFile())
	if err != nil {
		return fail(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		return fail(err)
	}
	focusBin := os.Getenv("FAKEAGENT_FOCUS")
	if focusBin == "" {
		focusBin = "focus"
	}

	a := &agent{
		opts:     opts,
		cwd:      cwd,
		hooks:    hooks,
		focusBin: focusBin,
		out:      &printer{w: stdout},
		lines:    readLines(stdin),
		p:        &payloads{sessionID: opts.SessionID, cwd: cwd, configDir: configDir()},
	}
	sigs := make(chan os.Signal, 16)
	signal.Notify(sigs, os.Interrupt)
	defer signal.Stop(sigs)
	go func() {
		for range sigs {
			a.interrupt()
		}
	}()
	return a.run(steps)
}
