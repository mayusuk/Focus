// Command fakeagent stands in for Claude Code's claude, or for Codex's
// codex, inside a tmux pane, so integration tests can drive Focus without
// model calls (plan.md, Testing strategy).
//
// It is Claude Code unless it is told to be Codex, in one of two ways:
//
//   - by name: it runs under the name codex, through a symlink or a stub
//     named codex that runs `exec -a codex fakeagent "$@"` in bash;
//   - by flag: its first arguments are --agent codex, as from a stub that
//     runs `exec fakeagent --agent codex "$@"`. The flag wins over the
//     name, and --agent claude forces Claude Code.
//
// Point the Claude driver's Bin at fakeagent itself, and the Codex driver's
// at such a symlink or stub.
//
// # Claude Code mode
//
// It takes the arguments the driver's LaunchCommand, ResumeCommand and
// ResumePromptCommand build:
//
//	fakeagent --session-id <uuid> [--model <model>] [--] <first prompt>
//	fakeagent --resume <uuid> [--model <model>] [[--] <prompt>]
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
//	prompt            UserPromptSubmit with the prompt on the command line, a
//	                  launch's or a resume's; once that is used, or with
//	                  none, with the next line typed into the pane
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
//	                  as a Bash tool call; the message names the session, so
//	                  no two sessions make the same commit
//	push              git push --set-upstream origin HEAD, as a Bash call
//	done              runs `focus done` as a Bash call: FAKEAGENT_FOCUS
//	                  names the focus binary, or else focus on PATH
//	sleep <ms>        waits that many milliseconds
//	nohooks           runs no hooks from here on; as the first step, it
//	                  stands for Codex's hooks before they are trusted
//	                  (plan.md R6)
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
//
// # Codex mode
//
// The same scripts drive it. It takes the arguments the Codex driver builds:
//
//	fakeagent [--model <model>] [--] <first prompt>
//	fakeagent resume [--model <model>] [--] <session id> [<prompt>]
//	fakeagent --version       prints "codex-cli 0.179.0"
//	fakeagent login status    says it is logged in, and exits 0
//
// Codex takes no session ID at launch, so it makes its own at start and
// sends it as every payload's session_id.
//
// Its hooks come from FAKEAGENT_SETTINGS, or else from hooks.json in
// CODEX_HOME or ~/.codex, and run by the same rules, without
// CLAUDE_PROJECT_DIR. As the codex package's comment says of Codex, SessionEnd
// and Interrupt hooks get 1 second by default and at most 3, and only the
// tool events and PermissionRequest read a matcher. The steps map onto
// Codex's events:
//
//   - prompt, wait, tool, ask, permission and exit fire the events of the
//     same names. Codex has no Write, Edit or Read tool: Write and Edit are
//     sent as apply_patch, and Read as a Bash call.
//   - limit fires a failed PostModelRequest whose error is Codex's message
//     for a usage limit, an expired login, a spend cap or, for server_error,
//     a dropped stream, which is no limit. No Stop follows it.
//     PostModelRequest isn't fired for the requests that succeed.
//   - A SIGINT during a step fires Interrupt, and only when a turn is under
//     way. A turn lasts until the hooks of its Stop or failed
//     PostModelRequest have finished.
//
// It writes a rollout transcript at the path the payloads name, under
// sessions/ in CODEX_HOME, or else beside the FAKEAGENT_SETTINGS file, or
// else in ~/.codex. So a test that sets either variable never writes to the
// developer's own ~/.codex. A resumed session goes on with its transcript.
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

// pickAgent says whether to be Codex rather than Claude Code, and returns the
// arguments without a leading --agent flag.
func pickAgent(argv0 string, args []string) (isCodex bool, rest []string, err error) {
	if len(args) == 0 || args[0] != "--agent" {
		return filepath.Base(argv0) == "codex", args, nil
	}
	if len(args) == 1 {
		return false, nil, errors.New("--agent needs a value")
	}
	switch args[1] {
	case "claude":
		return false, args[2:], nil
	case "codex":
		return true, args[2:], nil
	}
	return false, nil, fmt.Errorf("unknown agent %q (want claude or codex)", args[1])
}

// options are the command-line arguments.
type options struct {
	SessionID string
	Model     string
	Resume    bool
	Prompt    string
	HasPrompt bool
}

// parseArgs reads the arguments Claude Code's LaunchCommand, ResumeCommand
// and ResumePromptCommand build.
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

// settingsFile is Claude Code's settings file, where the hooks come from.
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
	isCodex, args, err := pickAgent(os.Args[0], args)
	if err != nil {
		return fail(err)
	}
	parse, settings := parseArgs, settingsFile
	if isCodex {
		if codexCommand(args, stdout, stderr) {
			return 0
		}
		parse, settings = parseCodexArgs, codexHooksFile
	}
	opts, err := parse(args)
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
	hooks, err := loadHooks(settings())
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

	out := &printer{w: stdout}
	var s session = &payloads{sessionID: opts.SessionID, cwd: cwd, configDir: configDir()}
	if isCodex {
		codexHooks(hooks)
		if s, err = newCodexSession(opts, codexHome(), cwd, out); err != nil {
			return fail(err)
		}
	}

	a := &agent{
		opts:     opts,
		cwd:      cwd,
		hooks:    hooks,
		focusBin: focusBin,
		out:      out,
		lines:    readLines(stdin),
		s:        s,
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
