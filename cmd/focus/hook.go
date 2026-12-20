package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/agent/claude"
	ghhost "github.com/mayusuk/focus/internal/codehost/github"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// SessionEnv names the variable that tells focus hook and focus done which
// session they run for. Focus sets it on every session it starts.
const SessionEnv = "FOCUS_SESSION"

// maxPayload bounds a hook payload read from stdin.
const maxPayload = 64 << 20

const hookUsage = "usage: focus hook claude | focus hook tmux pane-died <session> <status> <signal>"

// hookCommand is focus hook: it records what an agent's or tmux's hook
// reports, checks the finish signal when the event calls for it, and
// recomputes the session's state (plan.md, Commands).
func (a *app) hookCommand(args []string) int {
	switch {
	case len(args) == 1 && args[0] == claude.Name:
		return a.hookClaude()
	case len(args) == 5 && args[0] == "tmux" && args[1] == "pane-died":
		return a.hookPaneDied(args[2], args[3], args[4])
	}
	fmt.Fprintln(a.stderr, hookUsage)
	return exitError
}

// run is one hook run, for its log line.
type run struct {
	a       *app
	start   time.Time
	command string
	session string
	event   string
	logPath string
}

// session opens the store for the session id names, and reports false when
// Focus has no such session: no id, no database, or no row. Then the hook
// does nothing at all, as for an agent started outside Focus (plan
// decision 8). Nothing is created: a missing database stays missing.
func (a *app) session(id string) (*store.Store, config.Paths, store.Session, bool, error) {
	if id == "" {
		return nil, config.Paths{}, store.Session{}, false, nil
	}
	paths, err := config.DefaultPaths()
	if err != nil {
		return nil, paths, store.Session{}, false, err
	}
	if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
		return nil, paths, store.Session{}, false, nil
	}
	st, err := store.Open(context.Background(), paths.DB())
	if err != nil {
		return nil, paths, store.Session{}, false, err
	}
	s, err := st.GetSession(context.Background(), id)
	if errors.Is(err, store.ErrNotFound) {
		st.Close()
		return nil, paths, store.Session{}, false, nil
	}
	if err != nil {
		st.Close()
		return nil, paths, store.Session{}, false, err
	}
	return st, paths, s, true, nil
}

// hookClaude is focus hook claude, which Claude Code runs for every hook
// event Focus installs, with the event's JSON on stdin.
func (a *app) hookClaude() int {
	id := os.Getenv(SessionEnv)
	if id == "" {
		// Outside Focus: exit at once, reading nothing and writing nothing.
		return exitOK
	}
	r := &run{a: a, start: a.now(), command: "hook claude", session: id}
	st, paths, _, ok, err := a.session(id)
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	if !ok {
		return exitOK
	}
	defer st.Close()
	r.logPath = paths.Log()

	payload, err := io.ReadAll(io.LimitReader(a.stdin, maxPayload))
	if err != nil {
		return r.fail(paths, fmt.Errorf("read the payload: %w", err))
	}
	e, err := claude.ParseHook("", payload)
	if err != nil {
		return r.fail(paths, err)
	}
	e.SessionID = id
	r.event = e.Hook
	res, err := a.hook(st, paths).Agent(context.Background(), id, e)
	if err != nil {
		return r.fail(paths, err)
	}
	r.log(res, nil)
	return exitOK
}

// hookPaneDied is focus hook tmux pane-died, which Focus's tmux server runs
// when an agent's pane dies, with tmux's #{session_name},
// #{pane_dead_status} and #{pane_dead_signal}.
func (a *app) hookPaneDied(id, status, signal string) int {
	r := &run{a: a, start: a.now(), command: "hook tmux", session: id, event: "pane-died"}
	st, paths, _, ok, err := a.session(id)
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	if !ok {
		return exitOK
	}
	defer st.Close()
	r.logPath = paths.Log()
	res, err := a.hook(st, paths).PaneDied(context.Background(), id, status, signal)
	if err != nil {
		return r.fail(paths, err)
	}
	r.log(res, nil)
	return exitOK
}

// done is focus done, which a workflow's prompt tells the agent to run as
// its last step, for the done finish signal.
func (a *app) done() int {
	id := os.Getenv(SessionEnv)
	if id == "" {
		fmt.Fprintln(a.stdout, "focus done: this is not a session Focus started (FOCUS_SESSION is not set), so there is nothing to record")
		return exitOK
	}
	r := &run{a: a, start: a.now(), command: "done", session: id, event: "focus done"}
	st, paths, _, ok, err := a.session(id)
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	if !ok {
		fmt.Fprintf(a.stdout, "focus done: Focus has no session %s, so there is nothing to record\n", id)
		return exitOK
	}
	defer st.Close()
	r.logPath = paths.Log()
	res, err := a.hook(st, paths).Done(context.Background(), id)
	if err != nil {
		return r.fail(paths, err)
	}
	r.log(res, nil)
	fmt.Fprintln(a.stdout, "focus done: recorded; Focus counts it when this turn ends")
	return exitOK
}

// hook is the pipeline on an open store, with the production signals.
func (a *app) hook(st *store.Store, paths config.Paths) *core.Hook {
	host := a.codeHost
	if host == nil {
		host = ghhost.New(ghcli.New())
	}
	return &core.Hook{
		Store:   st,
		Drivers: core.Drivers{claude.Name: &claude.Driver{}},
		Signals: map[config.Finish]core.FinishSignal{
			config.FinishPR:   &core.PRSignal{Host: host, Store: st, Now: a.now},
			config.FinishPush: core.PushSignal{Heads: workspace.New(paths.Worktrees())},
			config.FinishDone: core.DoneSignal{Store: st},
		},
		Capture: a.capture,
		Now:     a.now,
	}
}

// fail logs err, says it on stderr, and returns the error exit code.
func (r *run) fail(paths config.Paths, err error) int {
	if r.logPath == "" && paths.Dir != "" {
		if _, serr := os.Stat(paths.Dir); serr == nil {
			r.logPath = paths.Log()
		}
	}
	r.log(core.Result{}, err)
	fmt.Fprintf(r.a.stderr, "focus %s: %v\n", r.command, err)
	return exitError
}

// log appends the run's line to the log file, so the developer can trace
// how a session got its state: the time, the command, the session, the
// event, the resulting state, how long the run took, and any problem.
func (r *run) log(res core.Result, err error) {
	if r.logPath == "" {
		return
	}
	var b strings.Builder
	fmt.Fprintf(&b, "%s %s session=%s", r.start.UTC().Format(time.RFC3339Nano), r.command, quote(r.session))
	if r.event != "" {
		fmt.Fprintf(&b, " event=%s", quote(r.event))
	}
	if res.Session.ID != "" {
		state := res.Session.State
		if st, ok := core.ParseStatus(res.Session.State, res.Session.Reason); ok {
			state = st.String()
		}
		fmt.Fprintf(&b, " state=%s", quote(state))
	}
	fmt.Fprintf(&b, " took=%s", r.a.now().Sub(r.start).Round(time.Microsecond))
	for _, p := range res.Problems {
		fmt.Fprintf(&b, " problem=%s", strconv.Quote(p))
	}
	if err != nil {
		fmt.Fprintf(&b, " error=%s", strconv.Quote(err.Error()))
	}
	b.WriteByte('\n')
	f, ferr := os.OpenFile(r.logPath, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if ferr != nil {
		fmt.Fprintf(r.a.stderr, "focus %s: write the log: %v\n", r.command, ferr)
		return
	}
	defer f.Close()
	// One write of one line: O_APPEND keeps concurrent hooks' lines whole.
	_, _ = f.WriteString(b.String())
}

// quote leaves a plain word as it is and quotes anything else.
func quote(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n\"=\\") {
		return s
	}
	return strconv.Quote(s)
}

// tmuxCapture returns the last lines of a tmux target's pane, as text
// without escape codes. Run from a hook of Focus's tmux server, tmux finds
// that server through TMUX, which tmux sets for the commands its hooks run.
// The tmux-host task's SessionHost.Capture can take its place.
func tmuxCapture(target string, lines int) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "tmux", "capture-pane", "-p", "-J", "-t", target, "-S", "-"+strconv.Itoa(lines))
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		return "", fmt.Errorf("tmux capture-pane: %w: %s", err, strings.TrimSpace(errOut.String()))
	}
	return string(out), nil
}
