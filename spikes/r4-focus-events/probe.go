package main

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// The fallback probe asks macOS which app is in front and, when that app is
// Focus's own terminal, which tab of it is selected, and compares the answer
// with Focus's own terminal identity.
//
//   - Front app: `lsappinfo front` and `lsappinfo info`. No permission needed.
//   - Selected tab: AppleScript sent to the terminal through osascript. Needs
//     the Automation permission (System Settings > Privacy & Security >
//     Automation) for the app that runs Focus to control iTerm2 or Terminal.
//     The first call shows a prompt and blocks until it is answered, so every
//     call has a timeout.

const (
	bundleITerm2   = "com.googlecode.iterm2"
	bundleTerminal = "com.apple.Terminal"
)

// The scripts only run when the terminal is already the front app: `tell
// application` would otherwise launch it.
const (
	// iTerm2: the focused session (pane) of the frontmost window: its unique
	// ID, which is the part of $ITERM_SESSION_ID after the colon, and its tty.
	iTermTabScript = `tell application id "com.googlecode.iterm2" to tell current session of current window to return (unique id) & tab & (tty)`
	// Terminal.app: the tty of the selected tab of the frontmost window.
	terminalTabScript = `tell application id "com.apple.Terminal" to return tty of selected tab of front window`
)

// frontApp is the app macOS has in front.
type frontApp struct {
	BundleID string
	Name     string
	PID      int
}

// termTab is the selected tab (iTerm2: session) of the front terminal window.
type termTab struct {
	TTY       string
	SessionID string // iTerm2 only
}

// snapshot is one run of the probe.
type snapshot struct {
	App     frontApp
	AppErr  string
	AppTook time.Duration
	Tab     *termTab // nil when not asked or when asking failed
	TabErr  string
	TabTook time.Duration
}

// identity is what Focus knows about its own window.
type identity struct {
	BundleID        string // from TERM_PROGRAM
	TTY             string // the tty of the terminal tab Focus is drawn in
	ITermSession    string // the UUID part of ITERM_SESSION_ID
	TermProgram     string
	ITermSessionEnv string // ITERM_SESSION_ID as found
}

// identityFrom builds Focus's identity from TERM_PROGRAM, ITERM_SESSION_ID
// and its tty. Inside tmux these describe the pane, not the terminal, so the
// caller passes the client's values instead.
func identityFrom(termProgram, itermSessionID, tty string) identity {
	id := identity{TTY: tty, TermProgram: termProgram, ITermSessionEnv: itermSessionID}
	switch termProgram {
	case "iTerm.app":
		id.BundleID = bundleITerm2
	case "Apple_Terminal":
		id.BundleID = bundleTerminal
	}
	if _, uuid, ok := strings.Cut(itermSessionID, ":"); ok {
		id.ITermSession = uuid
	}
	return id
}

type verdict int

const (
	verdictUnknown verdict = iota
	verdictFront
	verdictBackground
)

func (v verdict) String() string {
	switch v {
	case verdictFront:
		return "in front"
	case verdictBackground:
		return "in background"
	}
	return "unknown"
}

type decision struct {
	Verdict verdict
	Reason  string
}

// decide compares a snapshot with Focus's identity.
func decide(s snapshot, self identity) decision {
	switch {
	case s.AppErr != "":
		return decision{verdictUnknown, "front app unknown: " + s.AppErr}
	case self.BundleID == "":
		return decision{verdictUnknown, fmt.Sprintf("own terminal unknown (TERM_PROGRAM %q)", self.TermProgram)}
	case s.App.BundleID != self.BundleID:
		return decision{verdictBackground, "front app is " + s.App.BundleID}
	case s.Tab == nil && s.TabErr != "":
		return decision{verdictUnknown, "terminal in front, tab unknown: " + s.TabErr}
	case s.Tab == nil:
		return decision{verdictUnknown, "terminal in front, tab not asked"}
	case self.TTY != "" && s.Tab.TTY != "":
		if s.Tab.TTY == self.TTY {
			return decision{verdictFront, "front tab is ours (" + self.TTY + ")"}
		}
		return decision{verdictBackground, "front tab is " + s.Tab.TTY + ", ours is " + self.TTY}
	case self.ITermSession != "" && s.Tab.SessionID != "":
		if s.Tab.SessionID == self.ITermSession {
			return decision{verdictFront, "front session is ours (" + self.ITermSession + ")"}
		}
		return decision{verdictBackground, "front session is " + s.Tab.SessionID + ", ours is " + self.ITermSession}
	}
	return decision{verdictUnknown, "terminal in front, nothing to compare the tab with"}
}

// parseLsappinfoFront parses `lsappinfo front`, such as "ASN:0x0-0x28028:".
func parseLsappinfoFront(out string) (string, error) {
	asn := strings.TrimSpace(out)
	if !strings.HasPrefix(asn, "ASN:") {
		return "", fmt.Errorf("lsappinfo front printed %q, want an ASN", asn)
	}
	return asn, nil
}

// parseLsappinfoInfo parses `lsappinfo info -only bundleid -only name -only pid <ASN>`:
//
//	"CFBundleIdentifier"="com.apple.Terminal"
//	"LSDisplayName"="Terminal"
//	"pid"=1322
func parseLsappinfoInfo(out string) (frontApp, error) {
	var app frontApp
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		k, v = strings.Trim(k, `"`), strings.Trim(v, `"`)
		switch k {
		case "CFBundleIdentifier":
			app.BundleID = v
		case "LSDisplayName":
			app.Name = v
		case "pid":
			app.PID, _ = strconv.Atoi(v)
		}
	}
	if app.BundleID == "" {
		return app, fmt.Errorf("lsappinfo info printed no bundle ID: %q", strings.TrimSpace(out))
	}
	return app, nil
}

// parseTabReply parses the reply of iTermTabScript or terminalTabScript.
func parseTabReply(bundleID, out string) (termTab, error) {
	out = strings.TrimSpace(out)
	switch bundleID {
	case bundleITerm2:
		id, tty, ok := strings.Cut(out, "\t")
		if !ok || id == "" || !strings.HasPrefix(tty, "/dev/") {
			return termTab{}, fmt.Errorf("iTerm2 replied %q, want <unique id> TAB <tty>", out)
		}
		return termTab{SessionID: id, TTY: tty}, nil
	case bundleTerminal:
		if !strings.HasPrefix(out, "/dev/") {
			return termTab{}, fmt.Errorf("Terminal replied %q, want a tty", out)
		}
		return termTab{TTY: out}, nil
	}
	return termTab{}, fmt.Errorf("no tab script for %s", bundleID)
}

// explainOsascriptError turns osascript's stderr into a short reason.
func explainOsascriptError(stderr string) string {
	s := strings.TrimSpace(stderr)
	switch {
	case strings.Contains(s, "(-1743)"):
		return "Automation permission denied (-1743)"
	case strings.Contains(s, "(-1744)"):
		return "Automation permission would need a prompt (-1744)"
	case strings.Contains(s, "(-600)"):
		return "terminal not running (-600)"
	case strings.Contains(s, "(-1719)"), strings.Contains(s, "(-1728)"):
		return "no front window or tab (" + s + ")"
	case s == "":
		return "osascript failed with no message"
	}
	return s
}

// runFunc runs a command and returns its stdout, or an error that carries its stderr.
type runFunc func(ctx context.Context, name string, args ...string) (string, error)

// commandError is a failed command, with its stderr.
type commandError struct {
	Err    error
	Stderr string
}

func (e *commandError) Error() string {
	return fmt.Sprintf("%v: %s", e.Err, strings.TrimSpace(e.Stderr))
}
func (e *commandError) Unwrap() error { return e.Err }

func execRun(ctx context.Context, name string, args ...string) (string, error) {
	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		return stdout.String(), &commandError{Err: err, Stderr: stderr.String()}
	}
	return stdout.String(), nil
}

// prober runs the probe.
type prober struct {
	run     runFunc
	timeout time.Duration
	askTab  bool // also ask the terminal for its selected tab (needs Automation)
	now     func() time.Time
}

func newProber(askTab bool) *prober {
	return &prober{run: execRun, timeout: 3 * time.Second, askTab: askTab, now: time.Now}
}

func (p *prober) probe(ctx context.Context) snapshot {
	var s snapshot
	start := p.now()
	s.App, s.AppErr = p.frontApp(ctx)
	s.AppTook = p.now().Sub(start)
	if s.AppErr != "" || !p.askTab {
		return s
	}
	script := ""
	switch s.App.BundleID {
	case bundleITerm2:
		script = iTermTabScript
	case bundleTerminal:
		script = terminalTabScript
	default:
		return s
	}
	start = p.now()
	tctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	out, err := p.run(tctx, "osascript", "-e", script)
	s.TabTook = p.now().Sub(start)
	if err != nil {
		var ce *commandError
		switch {
		case errors.Is(tctx.Err(), context.DeadlineExceeded):
			s.TabErr = fmt.Sprintf("osascript timed out after %v (an Automation prompt may be waiting)", p.timeout)
		case errors.As(err, &ce):
			s.TabErr = explainOsascriptError(ce.Stderr)
		default:
			s.TabErr = err.Error()
		}
		return s
	}
	tab, err := parseTabReply(s.App.BundleID, out)
	if err != nil {
		s.TabErr = err.Error()
		return s
	}
	s.Tab = &tab
	return s
}

func (p *prober) frontApp(ctx context.Context) (frontApp, string) {
	ctx, cancel := context.WithTimeout(ctx, p.timeout)
	defer cancel()
	out, err := p.run(ctx, "lsappinfo", "front")
	if err != nil {
		return frontApp{}, "lsappinfo front: " + err.Error()
	}
	asn, err := parseLsappinfoFront(out)
	if err != nil {
		return frontApp{}, err.Error()
	}
	out, err = p.run(ctx, "lsappinfo", "info", "-only", "bundleid", "-only", "name", "-only", "pid", asn)
	if err != nil {
		return frontApp{}, "lsappinfo info: " + err.Error()
	}
	app, err := parseLsappinfoInfo(out)
	if err != nil {
		return frontApp{}, err.Error()
	}
	return app, ""
}

// describe is a one-line summary of a snapshot and its decision.
func describe(s snapshot, d decision) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%s: %s; app %s (%s, pid %d) in %v", d.Verdict, d.Reason, s.App.BundleID, s.App.Name, s.App.PID, s.AppTook.Round(time.Millisecond))
	if s.Tab != nil {
		fmt.Fprintf(&b, "; tab tty %s session %q in %v", s.Tab.TTY, s.Tab.SessionID, s.TabTook.Round(time.Millisecond))
	} else if s.TabErr != "" {
		fmt.Fprintf(&b, "; tab error after %v", s.TabTook.Round(time.Millisecond))
	}
	return b.String()
}
