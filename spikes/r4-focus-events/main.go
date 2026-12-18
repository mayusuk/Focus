// Command r4-focus-events is the throwaway demo for Focus spike R4 (plan.md,
// Risks and spikes): does the terminal tell Focus when its window or tab
// gains and loses focus, in iTerm2 and Terminal.app, directly and while
// attached through the private tmux server? And if not, can macOS say which
// window is in front instead?
//
//	go run ./spikes/r4-focus-events direct [-log FILE] [-probe-every 1s] [-ask-tab]
//	go run ./spikes/r4-focus-events tmux   [-log FILE] [-socket focus-r4-demo] [-keep]
//	go run ./spikes/r4-focus-events probe  [-log FILE] [-ask-tab] [-delay 3s] [-count 1]
//
// direct runs the focus program in this terminal; tmux runs it in a private
// tmux server with focus hooks and attaches in place; probe runs the macOS
// fallback. Each appends to the same event log. See FINDINGS.md.
package main

import (
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

func main() {
	os.Exit(dispatch(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

const usage = `usage: r4-focus-events <direct|tmux|probe> [flags]
  direct   show focus and blur events in this terminal
  tmux     the same inside a private tmux server, with tmux's focus hooks
  probe    ask macOS which app, window and tab are in front`

func dispatch(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	cmd := "direct"
	if len(args) > 0 && !strings.HasPrefix(args[0], "-") {
		cmd, args = args[0], args[1:]
	}
	var err error
	switch cmd {
	case "direct":
		err = cmdDirect(args, stdin, stdout, stderr)
	case "tmux":
		err = cmdTmux(args, stdin, stdout, stderr)
	case "probe":
		err = cmdProbe(args, stdout, stderr)
	case "program":
		err = cmdProgram(args, stdin, stdout, stderr)
	case "hooklog":
		err = cmdHookLog(args, stderr)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err == flag.ErrHelp {
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "r4:", err)
		return 1
	}
	return 0
}

func defaultLogPath() string { return filepath.Join(os.TempDir(), "focus-r4.log") }

// programFlags are the flags shared by direct and program.
type programFlags struct {
	log         *string
	label       *string
	probeEvery  *time.Duration
	askTab      *bool
	selfTTY     *string
	termProgram *string
	itermID     *string
}

func addProgramFlags(fs *flag.FlagSet, label string) programFlags {
	return programFlags{
		log:         fs.String("log", defaultLogPath(), "event log to append to"),
		label:       fs.String("label", label, "label written with each event"),
		probeEvery:  fs.Duration("probe-every", 0, "also run the macOS fallback this often (0: off)"),
		askTab:      fs.Bool("ask-tab", false, "let the fallback ask the terminal for its selected tab (needs Automation)"),
		selfTTY:     fs.String("self-tty", "", "tty of Focus's terminal tab (default: this terminal's)"),
		termProgram: fs.String("term-program", os.Getenv("TERM_PROGRAM"), "the terminal app, as in TERM_PROGRAM"),
		itermID:     fs.String("iterm-session-id", os.Getenv("ITERM_SESSION_ID"), "ITERM_SESSION_ID of Focus's tab"),
	}
}

func (f programFlags) config(stdin *os.File) programConfig {
	tty := *f.selfTTY
	if tty == "" {
		tty, _ = ttyName(stdin)
	}
	return programConfig{
		Label:      *f.label,
		Log:        newEventLog(*f.log),
		ProbeEvery: *f.probeEvery,
		AskTab:     *f.askTab,
		Self:       identityFrom(*f.termProgram, *f.itermID, tty),
	}
}

func cmdDirect(args []string, stdin *os.File, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("direct", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pf := addProgramFlags(fs, "direct")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if os.Getenv("TMUX") != "" {
		fmt.Fprintln(stderr, "r4: note: running inside your own tmux; its focus-events option decides what reaches the program")
	}
	cfg := pf.config(stdin)
	if err := runProgram(stdin, stdout, cfg); err != nil {
		return err
	}
	fmt.Fprintf(stdout, "Event log: %s\n", *pf.log)
	return nil
}

// cmdProgram is the program as the tmux session runs it.
func cmdProgram(args []string, stdin *os.File, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("program", flag.ContinueOnError)
	fs.SetOutput(stderr)
	pf := addProgramFlags(fs, "tmux")
	if err := fs.Parse(args); err != nil {
		return err
	}
	return runProgram(stdin, stdout, pf.config(stdin))
}

// cmdHookLog appends one tmux hook call to the log: hooklog -log FILE <hook> <client> <pane>.
func cmdHookLog(args []string, stderr io.Writer) error {
	fs := flag.NewFlagSet("hooklog", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", defaultLogPath(), "event log to append to")
	if err := fs.Parse(args); err != nil {
		return err
	}
	rest := fs.Args()
	if len(rest) == 0 {
		return fmt.Errorf("hooklog needs the hook name")
	}
	_, err := newEventLog(*logPath).add(srcTmuxHook, rest[0], strings.Join(rest[1:], " "))
	return err
}

func cmdTmux(args []string, stdin *os.File, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("tmux", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", defaultLogPath(), "event log to append to")
	socket := fs.String("socket", "focus-r4-demo", "name of the private tmux socket (tmux -L)")
	keep := fs.Bool("keep", false, "leave the private server running after detach")
	probeEvery := fs.Duration("probe-every", 0, "also run the macOS fallback this often (0: off)")
	askTab := fs.Bool("ask-tab", false, "let the fallback ask the terminal for its selected tab (needs Automation)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if os.Getenv("TMUX") != "" {
		return fmt.Errorf("run this outside tmux")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return fmt.Errorf("tmux is not on PATH (brew install tmux)")
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logAbs, err := filepath.Abs(*logPath)
	if err != nil {
		return err
	}
	srv, err := newServer(*socket, exe, logAbs)
	if err != nil {
		return err
	}
	if srv.running() {
		os.RemoveAll(srv.dir)
		return fmt.Errorf("a server already runs on socket %q; stop it with: tmux -L %s kill-server", *socket, *socket)
	}
	defer func() {
		if !*keep {
			if err := srv.kill(); err != nil {
				fmt.Fprintln(stderr, "r4:", err)
			}
		}
	}()
	// Inside the pane, the tty and TERM_PROGRAM are tmux's, so pass the
	// terminal's own: the fallback compares them with the front tab.
	tty, _ := ttyName(stdin)
	argv := programCommand(exe, logAbs, tty, os.Getenv("TERM_PROGRAM"), os.Getenv("ITERM_SESSION_ID"), *probeEvery, *askTab)
	if err := srv.startSession(sessionName, argv); err != nil {
		return err
	}
	ver, _ := exec.Command("tmux", "-V").Output()
	fmt.Fprintf(stdout, "Private tmux server %q (%s) runs the focus program. Event log: %s\n", *socket, strings.TrimSpace(string(ver)), logAbs)
	fmt.Fprintln(stdout, "Once attached, switch apps, windows, tabs and Spaces. Press q to end the program, or detach with your usual key.")
	attach := srv.command("attach-session", "-t", sessionName)
	attach.Stdin, attach.Stdout, attach.Stderr = stdin, os.Stdout, os.Stderr
	err = attach.Run()
	fmt.Fprintf(stdout, "\nDetached (tmux client: %v). Event log: %s\n", errText(err), logAbs)
	if *keep {
		fmt.Fprintf(stdout, "Left running. Reattach: tmux -L %s attach -t %s. Stop: tmux -L %s kill-server\n", *socket, sessionName, *socket)
	}
	return nil
}

// programCommand is the argv the tmux session runs.
func programCommand(exe, logPath, tty, termProgram, itermID string, probeEvery time.Duration, askTab bool) []string {
	argv := []string{"env", asMainEnv + "=1", exe, "program", "-log", logPath, "-label", "tmux"}
	// Empty values are left out: an empty argument may not survive tmux.
	for _, f := range [][2]string{{"-self-tty", tty}, {"-term-program", termProgram}, {"-iterm-session-id", itermID}} {
		if f[1] != "" {
			argv = append(argv, f[0], f[1])
		}
	}
	if probeEvery > 0 {
		argv = append(argv, "-probe-every", probeEvery.String())
	}
	if askTab {
		argv = append(argv, "-ask-tab")
	}
	return argv
}

func cmdProbe(args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("probe", flag.ContinueOnError)
	fs.SetOutput(stderr)
	logPath := fs.String("log", "", "event log to append to (default: none)")
	askTab := fs.Bool("ask-tab", true, "ask the terminal for its selected tab (needs Automation)")
	delay := fs.Duration("delay", 0, "wait this long before each run, to switch windows meanwhile")
	count := fs.Int("count", 1, "how many times to run")
	selfTTY := fs.String("self-tty", "", "tty of Focus's terminal tab (default: this terminal's)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	tty := *selfTTY
	if tty == "" {
		tty, _ = ttyName(os.Stdin)
	}
	self := identityFrom(os.Getenv("TERM_PROGRAM"), os.Getenv("ITERM_SESSION_ID"), tty)
	fmt.Fprintf(stdout, "This terminal: TERM_PROGRAM %q (%s), tty %s, ITERM_SESSION_ID %q\n", self.TermProgram, self.BundleID, self.TTY, self.ITermSessionEnv)
	p := newProber(*askTab)
	log := newEventLog(*logPath)
	for i := 0; i < *count; i++ {
		if *delay > 0 {
			fmt.Fprintf(stdout, "Probing in %v...\n", *delay)
			time.Sleep(*delay)
		}
		s := p.probe(context.Background())
		d := decide(s, self)
		line := describe(s, d)
		fmt.Fprintln(stdout, line)
		if s.TabErr != "" {
			fmt.Fprintln(stdout, "  tab:", s.TabErr)
		}
		if _, err := log.add(srcProbe, "probe", line); err != nil {
			return err
		}
	}
	return nil
}

func errText(err error) string {
	if err == nil {
		return "exit 0"
	}
	return err.Error()
}
