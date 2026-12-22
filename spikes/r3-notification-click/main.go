// Command r3-notification-click is the Phase 0 spike for risk R3 (plan.md): a
// notification click brings up Focus at the right session, raising the
// running TUI's window and tab in iTerm2 or Terminal.app, or opening Focus in
// a new iTerm2 window when it isn't running. See FINDINGS.md.
//
//	r3-notification-click tui [session]     the TUI stand-in
//	r3-notification-click notify [-count n] [-fallback] <session> [text...]
//	r3-notification-click open <session>    what a click runs
//	r3-notification-click where             what open would do now
//
// Environment:
//
//	FOCUS_SPIKE_DIR   spike state directory (default $TMPDIR/focus-r3-spike)
package main

import (
	"bytes"
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	os.Exit(run(ctx, os.Args[1:], defaultEnv(), os.Stdout, os.Stderr))
}

// env is everything the commands take from the outside world, so tests can
// replace the parts that need a GUI.
type env struct {
	getenv   func(string) string
	now      func() time.Time
	alive    func(int) bool
	lookPath func(string) (string, error)
	exe      func() (string, error)
	tty      func() string
	pid      int
	exists   func(path string) bool
	// runCmd runs a program (osascript, terminal-notifier) and returns its
	// combined output.
	runCmd func(name string, args ...string) ([]byte, error)
	poll   time.Duration
}

func defaultEnv() env {
	return env{
		getenv:   os.Getenv,
		now:      time.Now,
		alive:    pidAlive,
		lookPath: exec.LookPath,
		exe:      os.Executable,
		tty:      currentTTY,
		pid:      os.Getpid(),
		exists: func(p string) bool {
			_, err := os.Stat(p)
			return err == nil
		},
		runCmd: func(name string, args ...string) ([]byte, error) {
			return exec.Command(name, args...).CombinedOutput()
		},
		poll: 250 * time.Millisecond,
	}
}

// currentTTY asks tty(1) for the terminal on stdin.
func currentTTY() string {
	cmd := exec.Command("tty")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

func (e env) store() Store {
	dir := e.getenv("FOCUS_SPIKE_DIR")
	if dir == "" {
		dir = filepath.Join(os.TempDir(), "focus-r3-spike")
	}
	return Store{Dir: dir}
}

const usage = "usage: r3-notification-click tui [session] | notify [-count n] [-fallback] <session> [text...] | open <session> | where"

func run(ctx context.Context, args []string, e env, stdout, stderr io.Writer) int {
	if len(args) == 0 {
		fmt.Fprintln(stderr, usage)
		return 2
	}
	var err error
	switch cmd, rest := args[0], args[1:]; {
	case cmd == "tui" && len(rest) <= 1:
		session := ""
		if len(rest) == 1 {
			session = rest[0]
		}
		err = runTUI(ctx, e, session, stdout)
	case cmd == "notify":
		err = runNotify(e, rest, stdout, stderr)
	case cmd == "open" && len(rest) == 1 && rest[0] != "":
		err = runOpen(e, rest[0], stdout)
	case cmd == "where" && len(rest) == 0:
		err = runWhere(e, stdout)
	default:
		fmt.Fprintln(stderr, usage)
		return 2
	}
	if err != nil {
		fmt.Fprintln(stderr, "r3-notification-click:", err)
		return 1
	}
	return 0
}

// runTUI is the stand-in for Focus's TUI: it records where it runs, beats
// every second, and prints each open request until it is stopped.
func runTUI(ctx context.Context, e env, session string, stdout io.Writer) error {
	s := e.store()
	w := DetectWindow(e.getenv, e.tty())
	w.PID, w.Session, w.Started = e.pid, session, e.now()
	// Before Record: open adds requests as soon as the window is recorded,
	// and one added before the offset is taken would be skipped.
	offset := s.RequestsEnd()
	if err := s.Record(w); err != nil {
		return err
	}
	defer s.Forget(e.pid)
	fmt.Fprintf(stdout, "Focus stand-in (pid %d) in %s, iTerm2 session %q, tty %q, tmux %v\n", w.PID, w.App, w.ITermID, w.TTY, w.InTmux)
	if err := w.Validate(); err != nil {
		fmt.Fprintf(stdout, "warning: open cannot raise this window: %v\n", err)
	}
	if session != "" {
		fmt.Fprintf(stdout, "%s opened at session %s\n", e.now().Format("15:04:05"), session)
	}
	fmt.Fprintln(stdout, "waiting for open requests; Ctrl-C to quit")

	tick := time.NewTicker(e.poll)
	defer tick.Stop()
	lastBeat := e.now()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-tick.C:
		}
		reqs, next, err := s.ReadRequests(offset)
		if err != nil {
			return err
		}
		offset = next
		for _, r := range reqs {
			fmt.Fprintf(stdout, "%s open session %s (asked %s ago)\n", e.now().Format("15:04:05"), r.Session, e.now().Sub(r.At).Round(time.Millisecond))
		}
		if now := e.now(); now.Sub(lastBeat) >= time.Second {
			if err := s.Heartbeat(now); err != nil {
				return err
			}
			lastBeat = now
		}
	}
}

// runNotify posts a notification whose click runs `open <session>`, through
// terminal-notifier, or through AppleScript when terminal-notifier is
// missing or -fallback is given.
func runNotify(e env, args []string, stdout, stderr io.Writer) error {
	fs := flag.NewFlagSet("notify", flag.ContinueOnError)
	fs.SetOutput(stderr)
	count := fs.Int("count", 1, "how many sessions need the developer")
	fallback := fs.Bool("fallback", false, "use AppleScript even if terminal-notifier is installed")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if fs.NArg() < 1 || fs.Arg(0) == "" {
		return errors.New("notify needs a session")
	}
	n := Note{Session: fs.Arg(0), Body: strings.Join(fs.Args()[1:], " "), Count: *count}
	s := e.store()

	name, args, err := notifyCommand(e, s, n, *fallback)
	if err != nil {
		return err
	}
	out, err := e.runCmd(name, args...)
	s.Logf("notify session=%s via %s: err=%v out=%q", n.Session, filepath.Base(name), err, bytes.TrimSpace(out))
	if err != nil {
		return fmt.Errorf("%s: %v: %s", filepath.Base(name), err, bytes.TrimSpace(out))
	}
	fmt.Fprintf(stdout, "notified via %s: %s / %s\n", filepath.Base(name), n.Title(), n.Message())
	return nil
}

func notifyCommand(e env, s Store, n Note, fallback bool) (string, []string, error) {
	if !fallback {
		if tn, err := e.lookPath("terminal-notifier"); err == nil {
			bin, err := e.exe()
			if err != nil {
				return "", nil, err
			}
			dir, err := filepath.Abs(s.Dir)
			if err != nil {
				return "", nil, err
			}
			return tn, TerminalNotifierArgs(n, ClickCommand(bin, dir, n.Session)), nil
		}
	}
	return "osascript", FallbackArgs(n), nil
}

// runOpen is what a click runs. It logs the environment it was started in,
// which is one of the spike's questions.
func runOpen(e env, session string, stdout io.Writer) error {
	s := e.store()
	wd, _ := os.Getwd()
	s.Logf("open session=%s cwd=%q PATH=%q TERM_PROGRAM=%q TMPDIR=%q ppid=%d",
		session, wd, e.getenv("PATH"), e.getenv("TERM_PROGRAM"), e.getenv("TMPDIR"), os.Getppid())

	w, beat, recorded, loadErr := s.Load()
	action, why := Choose(w, recorded, loadErr, beat, e.now(), e.alive)
	s.Logf("open session=%s action=%s: %s", session, action, why)

	if action == ActionRaise {
		args, err := RaiseArgs(w)
		if err != nil {
			return err
		}
		// Write the request only once the raise worked, so the stand-in's
		// "open session" line means its tab really came to the front, not
		// just that a click ran (for example with Automation denied, -1743).
		if err := osascript(e, s, stdout, args); err != nil {
			return err
		}
		return s.AddRequest(Request{Session: session, At: e.now()})
	}

	bin, err := e.exe()
	if err != nil {
		return err
	}
	dir, err := filepath.Abs(s.Dir)
	if err != nil {
		return err
	}
	iterm := ITermInstalled(e.getenv("HOME"), e.exists)
	s.Logf("open session=%s iTerm2 installed=%v", session, iterm)
	return osascript(e, s, stdout, OpenArgs(iterm, bin, dir, session))
}

func osascript(e env, s Store, stdout io.Writer, args []string) error {
	start := e.now()
	out, err := e.runCmd("osascript", args...)
	out = bytes.TrimSpace(out)
	s.Logf("osascript after %s: err=%v out=%q", e.now().Sub(start).Round(time.Millisecond), err, out)
	if err != nil {
		return fmt.Errorf("osascript: %v: %s", err, out)
	}
	fmt.Fprintf(stdout, "%s\n", out)
	return nil
}

// runWhere prints the recorded window and what open would do, without
// touching any terminal.
func runWhere(e env, stdout io.Writer) error {
	w, beat, recorded, loadErr := e.store().Load()
	action, why := Choose(w, recorded, loadErr, beat, e.now(), e.alive)
	if recorded {
		fmt.Fprintf(stdout, "recorded: pid %d, %s, iTerm2 session %q, tty %q, last beat %s ago\n",
			w.PID, w.App, w.ITermID, w.TTY, e.now().Sub(beat).Round(time.Second))
	}
	fmt.Fprintf(stdout, "open would %s: %s\n", action, why)
	return nil
}
