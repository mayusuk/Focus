// Command r1-permission-hold is the Phase 0 spike for risk R1 (plan.md): it
// holds Claude Code's or Codex's PermissionRequest hook until an answer is
// written, then prints allow or deny, or exits silently so the agent shows
// its own dialog (release). See FINDINGS.md.
//
//	r1-permission-hold hook claude|codex          (called by the agent)
//	r1-permission-hold answer <request|session> allow|deny|release [note...]
//	r1-permission-hold pending                    (list held requests)
//
// Environment:
//
//	FOCUS_SPIKE_DIR   spike state directory (default $TMPDIR/focus-r1-spike)
//	FOCUS_SPIKE_HOLD  how long to hold before releasing (default 55m)
//	FOCUS_SPIKE_POLL  poll interval (default 250ms)
package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

const (
	defaultHold = 55 * time.Minute // under the 3600 s timeout in the settings snippets
	defaultPoll = 250 * time.Millisecond
	maxPayload  = 1 << 20
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ctx = watchParent(ctx)
	os.Exit(run(ctx, os.Args[1:], os.Stdin, os.Stdout, os.Stderr, os.Getenv))
}

// watchParent cancels ctx when the process that started the hook goes away
// (the hook is re-parented), so a held hook never outlives its agent.
func watchParent(ctx context.Context) context.Context {
	ctx, cancel := context.WithCancel(ctx)
	parent := os.Getppid()
	go func() {
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				if os.Getppid() != parent {
					cancel()
					return
				}
			}
		}
	}()
	return ctx
}

type config struct {
	store Store
	hold  time.Duration
	poll  time.Duration
}

func loadConfig(getenv func(string) string) (config, error) {
	c := config{store: Store{Dir: getenv("FOCUS_SPIKE_DIR")}, hold: defaultHold, poll: defaultPoll}
	if c.store.Dir == "" {
		c.store.Dir = filepath.Join(os.TempDir(), "focus-r1-spike")
	}
	for _, v := range []struct {
		name string
		dst  *time.Duration
	}{{"FOCUS_SPIKE_HOLD", &c.hold}, {"FOCUS_SPIKE_POLL", &c.poll}} {
		if s := getenv(v.name); s != "" {
			d, err := time.ParseDuration(s)
			if err != nil || d <= 0 {
				return config{}, fmt.Errorf("%s=%q is not a positive duration", v.name, s)
			}
			*v.dst = d
		}
	}
	return c, nil
}

const usage = "usage: r1-permission-hold hook claude|codex | answer <request|session> allow|deny|release [note...] | pending"

func run(ctx context.Context, args []string, stdin io.Reader, stdout, stderr io.Writer, getenv func(string) string) int {
	cfg, err := loadConfig(getenv)
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold:", err)
		return 2
	}
	switch {
	case len(args) == 2 && args[0] == "hook":
		return runHook(ctx, cfg, args[1], stdin, stdout, stderr)
	case len(args) >= 3 && args[0] == "answer":
		return runAnswer(cfg, args[1], args[2], strings.Join(args[3:], " "), stdout, stderr)
	case len(args) == 1 && args[0] == "pending":
		return runPending(cfg, stdout, stderr)
	}
	fmt.Fprintln(stderr, usage)
	return 2
}

// runHook handles one PermissionRequest call. Exit codes:
//
//	0 with JSON on stdout: allow or deny
//	0 with no output:      release (the agent's own dialog appears)
//	1:                     the payload could not be read; nothing is held
func runHook(ctx context.Context, cfg config, agent string, stdin io.Reader, stdout, stderr io.Writer) int {
	start := time.Now()
	payload, err := io.ReadAll(io.LimitReader(stdin, maxPayload))
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold: read stdin:", err)
		return 1
	}
	if _, err := cfg.store.Capture(agent, payload, start); err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold: capture payload:", err)
	}
	req, err := ParseRequest(agent, payload)
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold:", err)
		cfg.store.log("%s parse error: %v", agent, err)
		return 1
	}
	p, err := cfg.store.Hold(req, start)
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold: hold:", err)
		return 1
	}
	defer cfg.store.Clear(p.ID)
	cfg.store.log("%s session=%s request=%s held: %s", agent, p.SessionID, p.ID, p.Summary)

	out := cfg.store.Wait(ctx, p, cfg.poll, cfg.hold)
	cfg.store.log("%s session=%s request=%s %s after %s: %s %q",
		agent, p.SessionID, p.ID, out.Reason, time.Since(start).Round(time.Millisecond), out.Decision, out.Note)
	if out.Decision == Release {
		return 0
	}
	b, err := PermissionAnswer(agent, out.Decision, out.Note)
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold:", err)
		return 1
	}
	fmt.Fprintln(stdout, string(b))
	return 0
}

// runAnswer answers one held request. target is its request ID, or its
// session ID when that session has only one request held.
func runAnswer(cfg config, target, decision, note string, stdout, stderr io.Writer) int {
	d, err := parseDecision(decision)
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold:", err)
		return 2
	}
	p, err := cfg.store.Answer(target, d, note, time.Now())
	if err != nil {
		fmt.Fprintf(stderr, "r1-permission-hold: answer %s: %v\n", target, err)
		return 1
	}
	fmt.Fprintf(stdout, "%s %s (%s, request %s)\n", d, p.Summary, p.Agent, p.ID)
	return 0
}

func runPending(cfg config, stdout, stderr io.Writer) int {
	ps, err := cfg.store.ListPending()
	if err != nil {
		fmt.Fprintln(stderr, "r1-permission-hold:", err)
		return 1
	}
	for _, p := range ps {
		fmt.Fprintf(stdout, "%s\t%s\t%s\t%s\theld %s\n", p.ID, p.SessionID, p.Agent, p.Summary, time.Since(p.Created).Round(time.Second))
	}
	return 0
}

// log appends a line to hook.log in the spike directory, as evidence for
// FINDINGS.md (hold times, outcomes). Failures to log are ignored.
func (s Store) log(format string, args ...any) {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(s.Dir, "hook.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid=%d %s\n", time.Now().Format(time.RFC3339), os.Getpid(), fmt.Sprintf(format, args...))
}
