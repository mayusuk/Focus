package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	ghhost "github.com/mayusuk/focus/internal/codehost/github"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// SessionEnv names the variable that tells focus hook and focus done which
// session they run for. Focus sets it on every session it starts.
const SessionEnv = core.SessionEnv

// maxPayload bounds a hook payload read from stdin.
const maxPayload = 64 << 20

const hookUsage = "usage: focus hook claude | focus hook codex | focus hook tmux pane-died <session> <status> <signal> | focus hook tmux client-focus-in|client-focus-out <client tty>"

// hookCommand is focus hook: it records what an agent's or tmux's hook
// reports, checks the finish signal when the event calls for it, recomputes
// the session's state, and notifies the developer when the session is in a
// new wait and Focus isn't in front (plan.md, Commands).
func (a *app) hookCommand(args []string) int {
	switch {
	case len(args) == 1:
		if drv := a.drivers(nil)[args[0]]; drv != nil {
			return a.hookAgent(drv)
		}
	case len(args) == 5 && args[0] == "tmux" && args[1] == "pane-died":
		return a.hookPaneDied(args[2], args[3], args[4])
	case len(args) == 3 && args[0] == "tmux" && (args[1] == clientFocusIn || args[1] == clientFocusOut):
		return a.hookClientFocus(args[1], args[2])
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
	// request and outcome are a held permission request's ID, and what
	// became of it: held, allow, deny, or released and why. For a
	// client-focus hook, outcome is what it recorded.
	request string
	outcome string
	// tty is the tmux client's tty, for a client-focus hook.
	tty string
	// quiet keeps a failure to write the log off stderr, for focus status,
	// whose stderr tmux shows nowhere and which must print nothing there.
	quiet bool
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

// hookAgent is focus hook <agent>, which the agent drv drives runs for every
// hook event Focus installs, with the event's JSON on stdin.
//
// A session's agent never changes, so a call for a session of another agent,
// such as a codex the developer ran inside a Claude Code session, whose
// environment it inherits, is logged and otherwise ignored.
func (a *app) hookAgent(drv agent.AgentDriver) int {
	id := os.Getenv(SessionEnv)
	if id == "" {
		// Outside Focus: exit at once, reading nothing and writing nothing.
		return exitOK
	}
	r := &run{a: a, start: a.now(), command: "hook " + drv.Name(), session: id}
	st, paths, s, ok, err := a.session(id)
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	if !ok {
		return exitOK
	}
	defer st.Close()
	r.logPath = paths.Log()
	if s.Agent != drv.Name() {
		r.log(core.Result{Problems: []string{
			fmt.Sprintf("ignored: the session's agent is %s, not %s", s.Agent, drv.Name())}}, nil)
		return exitOK
	}

	payload, err := io.ReadAll(io.LimitReader(a.stdin, maxPayload))
	if err != nil {
		return r.fail(paths, fmt.Errorf("read the payload: %w", err))
	}
	e, err := drv.ParseHook("", payload)
	if err != nil {
		return r.fail(paths, err)
	}
	e.SessionID = id
	r.event = e.Hook
	if e.Kind == rules.KindPermissionRequest {
		return a.holdPermission(r, st, paths, drv, id, e)
	}
	res, err := a.hook(st, paths, finishTimeout(drv, e.Hook)).Agent(context.Background(), id, e)
	if err != nil {
		return r.failUnlessRemoved(paths, err)
	}
	r.log(res, nil)
	return exitOK
}

// finishTimeout is how long the finish check may take in drv's hook named
// hook, or zero for its usual limit. Codex kills an Interrupt or SessionEnd
// hook after 3 seconds, sooner than the pr signal's gh call may take. A
// second is kept for the rest of the hook's work, so that a check that runs
// out of time is usually recorded. The login shell Codex runs the hook
// through can use up that second before focus starts, so these hooks also
// store the session's state before the check (core.Hook.StoreFirst).
func finishTimeout(drv agent.AgentDriver, hook string) time.Duration {
	t, ok := drv.(agent.HookTimer)
	if !ok {
		return 0
	}
	if left := t.HookTimeout(hook) - time.Second; left < codehost.HookTimeout {
		return max(left, time.Second)
	}
	return 0
}

// holdPermission holds a PermissionRequest for the panel (plan.md K7): it
// records the request as held, waits for the panel's answer and prints it
// as the PermissionAnswer of the session's own driver, drv, or releases it
// with no output, so the agent shows its own dialog. Focus releases it before
// an attach; the hook releases it itself at its deadline (core.HoldDeadline),
// on SIGINT, SIGTERM or SIGHUP, and when the agent that ran it goes away.
// Every way out exits 0, apart from a store failure, which exits 1 with no
// output: also the agent's own dialog, never a deny. It logs a line when the
// request is held and one when it ends.
func (a *app) holdPermission(r *run, st *store.Store, paths config.Paths, drv agent.AgentDriver, id string, e agent.Event) int {
	deadline := a.holdDeadline
	if deadline == 0 {
		var err error
		if deadline, err = core.HoldDeadline(drv, e.Hook); err != nil {
			return r.fail(paths, err)
		}
	}
	// From here on a signal is a release, never a request left held.
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	ppid := a.ppid()
	hk := a.hook(st, paths, 0)
	r.request = e.RequestID
	res, err := hk.Permission(context.Background(), id, e)
	if err != nil {
		return r.failUnlessRemoved(paths, err)
	}
	r.outcome = "held"
	r.log(res, nil)

	hold := &core.Hold{Store: st, Deadline: deadline, Now: a.now,
		ParentGone: func() bool { return a.ppid() != ppid }}
	out, err := hold.Wait(ctx, e.RequestID)
	end := &run{a: a, start: r.start, command: r.command, session: id, event: e.Hook, logPath: r.logPath, request: e.RequestID}
	if err != nil {
		return end.fail(paths, err)
	}
	var answer []byte
	switch {
	case out.Answered && out.Allow:
		end.outcome = "allow"
	case out.Answered:
		end.outcome = "deny"
	default:
		end.outcome = "released:" + out.Released
	}
	if out.Answered {
		answer = drv.PermissionAnswer(out.Allow, out.Note)
	}
	// The panel's answer and Focus's release recomputed already; a release
	// of the hook's own did not, and the session must stop offering the
	// request to the panel. A recompute that changes nothing writes nothing.
	s, rerr := core.Recompute(context.Background(), st, hk.Drivers, id, a.now())
	done := core.Result{Session: s}
	if rerr != nil && !errors.Is(rerr, store.ErrNotFound) {
		done.Problems = append(done.Problems, rerr.Error())
	}
	if answer != nil {
		if _, err := fmt.Fprintf(a.stdout, "%s\n", answer); err != nil {
			return end.fail(paths, fmt.Errorf("print the answer: %w", err))
		}
	}
	if rerr == nil {
		// Only once the agent can read its answer.
		hk.Alerts.Notify(context.Background(), s)
	}
	end.log(done, nil)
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
	res, err := a.hook(st, paths, 0).PaneDied(context.Background(), id, status, signal)
	if err != nil {
		return r.failUnlessRemoved(paths, err)
	}
	r.log(res, nil)
	return exitOK
}

// The tmux hooks that say the attached terminal's window gained or lost
// focus.
const (
	clientFocusIn  = "client-focus-in"
	clientFocusOut = "client-focus-out"
)

// hookClientFocus is focus hook tmux client-focus-in and client-focus-out,
// which Focus's tmux server runs when the terminal window a client is
// attached from comes to the front or goes behind, with the client's tty.
// When that tty is the running TUI's, as while the TUI's terminal is
// attached to a session, it records whether the TUI is in front, with
// source tmux (plan decision 8). Another client, or no TUI, changes
// nothing. With no database it does nothing at all, creating nothing.
//
// tmux runs these hooks one at a time, so quick changes are recorded in
// order. The TUI writes the same row from its own process, so a hook that
// waited for the store while the developer detached drops its report when the
// row's state is newer than the hook's start. Two late reports still get
// through: one from a hook that tmux started late, because it queued behind
// another, and one where the TUI's newer report repeated the state the row
// already held, which leaves the row's time as it was. The next focus change
// puts either right.
func (a *app) hookClientFocus(event, tty string) int {
	r := &run{a: a, start: a.now(), command: "hook tmux", event: event, tty: tty}
	paths, err := config.DefaultPaths()
	if err != nil {
		return r.fail(paths, err)
	}
	if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
		return exitOK
	}
	ctx := context.Background()
	st, err := store.Open(ctx, paths.DB())
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	defer st.Close()
	r.logPath = paths.Log()
	u, err := st.GetUI(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound):
		r.outcome = "no-tui"
	case err != nil:
		return r.fail(paths, fmt.Errorf("read the TUI's record: %w", err))
	case u.TTY == "" || u.TTY != tty:
		r.outcome = "other-client"
	default:
		front := event == clientFocusIn
		changed, err := st.SetFrontAt(ctx, u.PID, front, store.FrontTmux, r.start)
		if errors.Is(err, store.ErrNotFound) {
			// The TUI quit, or another took its place, since the read.
			r.outcome = "no-tui"
			break
		}
		if errors.Is(err, store.ErrStale) {
			r.outcome = "stale"
			break
		}
		if err != nil {
			return r.fail(paths, err)
		}
		r.outcome = "behind"
		if front {
			r.outcome = "front"
		}
		if !changed {
			r.outcome += ",unchanged"
		}
	}
	r.log(core.Result{}, nil)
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
	res, err := a.hook(st, paths, 0).Done(context.Background(), id)
	if err != nil {
		return r.failUnlessRemoved(paths, err)
	}
	r.log(res, nil)
	fmt.Fprintln(a.stdout, "focus done: recorded; Focus counts it when this turn ends")
	return exitOK
}

// hook is the pipeline on an open store, with the production signals.
// prTimeout bounds the pr signal's code host call; zero is its usual limit.
// Any other limit means the agent soon kills the hook (finishTimeout), so
// the session's state is stored before the check too.
func (a *app) hook(st *store.Store, paths config.Paths, prTimeout time.Duration) *core.Hook {
	host := a.codeHost
	if host == nil {
		host = ghhost.New(ghcli.New())
	}
	git := workspace.New(paths.Worktrees())
	return &core.Hook{
		Store:   st,
		Drivers: a.drivers(nil),
		Signals: map[config.Finish]core.FinishSignal{
			config.FinishPR:   &core.PRSignal{Host: host, Store: st, Timeout: prTimeout, Now: a.now},
			config.FinishPush: core.PushSignal{Heads: git},
			config.FinishDone: core.DoneSignal{Store: st},
		},
		Capture:    a.capture,
		Pane:       a.paneState,
		Heads:      git,
		StoreFirst: prTimeout > 0,
		Alerts:     a.alerts(st, paths),
		Now:        a.now,
	}
}

// failUnlessRemoved is fail, except that a session removed while the hook ran
// ends it quietly, as one that was gone before it started does: an agent that
// is stopped for a removal still sends its last events.
func (r *run) failUnlessRemoved(paths config.Paths, err error) int {
	if errors.Is(err, store.ErrNotFound) {
		return exitOK
	}
	return r.fail(paths, err)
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
	fmt.Fprintf(&b, "%s %s", r.start.UTC().Format(time.RFC3339Nano), r.command)
	if r.session != "" {
		fmt.Fprintf(&b, " session=%s", quote(r.session))
	}
	if r.event != "" {
		fmt.Fprintf(&b, " event=%s", quote(r.event))
	}
	if r.tty != "" {
		fmt.Fprintf(&b, " tty=%s", quote(r.tty))
	}
	if r.request != "" {
		fmt.Fprintf(&b, " request=%s", quote(r.request))
	}
	if r.outcome != "" {
		fmt.Fprintf(&b, " outcome=%s", quote(r.outcome))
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
		if !r.quiet {
			fmt.Fprintf(r.a.stderr, "focus %s: write the log: %v\n", r.command, ferr)
		}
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

// tmuxPaneState says what tmux session target's pane is doing, asking the
// server as tmuxCapture does.
func tmuxPaneState(target string) core.PaneState {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "tmux", "display-message", "-p", "-t", "="+target+":", "#{session_name}:#{pane_dead}").Output()
	if err != nil {
		return core.PaneUnknown
	}
	return parsePaneState(target, string(out))
}

// parsePaneState reads display-message's "#{session_name}:#{pane_dead}". It
// succeeds with empty fields for a session that is gone, so only an answer
// that names the session is about its pane.
func parsePaneState(target, out string) core.PaneState {
	name, dead, ok := strings.Cut(strings.TrimSpace(out), ":")
	switch {
	case !ok:
		return core.PaneUnknown
	case name != target:
		return core.PaneGone
	case dead == "1":
		return core.PaneDead
	}
	return core.PaneRuns
}
