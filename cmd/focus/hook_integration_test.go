package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// These tests run test/fakeagent with Claude Code's hooks pointing at a
// freshly built focus and a temporary FOCUS_HOME, and check the state focus
// hook stores after each step of the agent's script (US2.1 to US2.5). Each
// state must be stored within stateDeadline of the step that causes it
// (SC-002); the tests log how long each took.
//
// Each runs twice. Through tmux, with -tags integration, the agent runs in
// a real tmux server whose pane-died hook calls focus hook tmux, and lines
// are typed with send-keys. Through pipes, which needs no tmux and so runs
// everywhere, the agent is a child process with its input on a pipe, and the
// test calls focus hook tmux pane-died itself when the agent exits, as
// tmux's hook would; only the crash's captured output is left out.

// stateDeadline is SC-002's limit.
const stateDeadline = 10 * time.Second

// integrationOnly skips the test without -tags integration, and fails it
// when the tag is set but tmux is missing, so CI never skips silently.
func integrationOnly(t *testing.T) {
	t.Helper()
	if !integration {
		t.Skip("drives real tmux: run with -tags integration, as scripts/check.sh and CI do")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		t.Fatal("tmux is not on PATH, and this test needs it: brew install tmux")
	}
}

// agentRun is one fake agent, in its own tmux server or behind pipes, with
// its own data directory, hooks file, git repository and Focus session.
type agentRun struct {
	t        *testing.T
	id       string
	drivers  core.Drivers
	viaTmux  bool
	socket   string
	root     string
	home     string // FOCUS_HOME
	work     string // the session's worktree
	tmuxConf string
	env      []string
	st       *store.Store
	step     string
	stepAt   time.Time

	// Through pipes: the agent's input and output, and a channel closed
	// once it has exited and the pane-died hook has run.
	stdin  io.WriteCloser
	out    *lockedBuffer
	exited chan struct{}
}

// lockedBuffer is a buffer two goroutines can use.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *lockedBuffer) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

// startAgent is startAgentAs for Claude Code, with Focus's hooks installed.
func startAgent(t *testing.T, viaTmux bool, id string, finish config.Finish, script string) *agentRun {
	t.Helper()
	return startAgentAs(t, claude.Name, true, viaTmux, id, finish, script)
}

// startAgentAs sets everything up, takes the first prompt's mark as dispatch
// does, and starts the fake agent as agentName with script, in a new tmux
// session or behind pipes. Without hooks, the agent runs none of Focus's.
func startAgentAs(t *testing.T, agentName string, hooks, viaTmux bool, id string, finish config.Finish, script string) *agentRun {
	t.Helper()
	if viaTmux {
		integrationOnly(t)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var b [6]byte
	_, _ = rand.Read(b[:])
	r := &agentRun{
		t:        t,
		id:       id,
		drivers:  fakeAgentDrivers(t, root),
		viaTmux:  viaTmux,
		socket:   "focus-it-" + hex.EncodeToString(b[:]),
		root:     root,
		home:     filepath.Join(root, "focus-home"),
		work:     filepath.Join(root, "work"),
		tmuxConf: filepath.Join(root, "tmux.conf"),
	}
	claudeDir := filepath.Join(root, "claude")
	scriptFile := filepath.Join(root, "script.txt")
	userHome := filepath.Join(root, "home")
	for _, d := range []string{claudeDir, userHome, r.home} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(scriptFile, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}

	// The environment the tmux server, the agent and its hooks share.
	r.env = environWithout("TMUX", "TMUX_PANE", "HOME", "CLAUDE_CONFIG_DIR", "FOCUS_HOME", SessionEnv,
		"FAKEAGENT_SCRIPT", "FAKEAGENT_FOCUS", "FAKEAGENT_SETTINGS", "CODEX_HOME", "GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE")
	r.env = append(r.env,
		"HOME="+userHome,
		"CLAUDE_CONFIG_DIR="+claudeDir,
		"FOCUS_HOME="+r.home,
		"FAKEAGENT_SCRIPT="+scriptFile,
		"FAKEAGENT_FOCUS="+focusBin,
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Focus Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Focus Test", "GIT_COMMITTER_EMAIL=test@example.com",
	)

	// Focus's hooks in the agent's own file, as focus hooks install writes
	// them, pointing at the freshly built focus.
	switch {
	case agentName == codex.Name:
		r.env = append(r.env, codexEnv(t, root, hooks)...)
		r.env = append(r.env, "PATH="+stubGH(t, root))
	case hooks:
		settings := filepath.Join(claudeDir, "settings.json")
		after, _, err := claude.InstallHooks(nil, settings, focusBin)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(settings, after, 0o644); err != nil {
			t.Fatal(err)
		}
	}

	// A bare origin with one commit on main, and the session's checkout on
	// its own branch, nothing pushed yet.
	origin := filepath.Join(root, "origin.git")
	r.git(root, "init", "--quiet", "--bare", "--initial-branch=main", origin)
	r.git(root, "clone", "--quiet", origin, r.work)
	if err := os.WriteFile(filepath.Join(r.work, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	r.git(r.work, "checkout", "--quiet", "-b", "main")
	r.git(r.work, "add", ".")
	r.git(r.work, "commit", "--quiet", "-m", "first")
	r.git(r.work, "push", "--quiet", "origin", "main")
	r.git(r.work, "checkout", "--quiet", "-b", "pr-#7")

	// The session row, as dispatch writes it.
	r.st, err = store.Open(context.Background(), filepath.Join(r.home, "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.st.Close() })
	if _, err := r.st.InsertSession(context.Background(), store.Session{
		ID: id, Project: "demo", RepoPath: r.work, Repo: "acme/demo", TicketNumber: 7, Agent: agentName,
		Host: config.Host, TmuxTarget: id, WorktreePath: r.work, Branch: "pr-#7", BaseBranch: "main",
		Finish: string(finish),
	}); err != nil {
		t.Fatal(err)
	}

	// Focus's tmux server keeps dead panes and runs focus hook tmux when
	// one dies, as internal/host/tmux will set it up.
	conf := fmt.Sprintf("set -g remain-on-exit on\n"+
		"set-hook -g pane-died \"run-shell -b \\\"'%s' hook tmux pane-died '#{session_name}' '#{pane_dead_status}' '#{pane_dead_signal}'\\\"\"\n",
		focusBin)
	if err := os.WriteFile(r.tmuxConf, []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if t.Failed() {
			r.dump()
		}
		r.stop()
		// A hook that stored the last state may still be writing its log
		// line; let it finish before the temporary directory goes.
		time.Sleep(300 * time.Millisecond)
	})

	r.prompted()
	agentSessionID := "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10"
	argv := r.drivers[agentName].LaunchCommand(agent.SessionSpec{ID: id, AgentSessionID: agentSessionID}, "Work on acme/demo#7")
	r.begin("start the agent")
	if viaTmux {
		r.tmux(append([]string{"new-session", "-d", "-s", id, "-x", "120", "-y", "40", "-c", r.work, "-e", SessionEnv + "=" + id}, argv...)...)
	} else {
		r.startPiped(argv)
	}
	return r
}

// startPiped starts the agent as a child process with its input on a pipe,
// and when it exits runs focus hook tmux pane-died as tmux's hook would.
func (r *agentRun) startPiped(argv []string) {
	r.t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = r.work
	cmd.Env = append(r.env, SessionEnv+"="+r.id)
	r.out = &lockedBuffer{}
	cmd.Stdout, cmd.Stderr = r.out, r.out
	stdin, err := cmd.StdinPipe()
	if err != nil {
		r.t.Fatal(err)
	}
	r.stdin = stdin
	if err := cmd.Start(); err != nil {
		r.t.Fatal(err)
	}
	r.exited = make(chan struct{})
	go func() {
		defer close(r.exited)
		_ = cmd.Wait()
		status, signal := strconv.Itoa(cmd.ProcessState.ExitCode()), ""
		if ws, ok := cmd.ProcessState.Sys().(syscall.WaitStatus); ok && ws.Signaled() {
			status, signal = "", strconv.Itoa(int(ws.Signal()))
		}
		hook := exec.Command(focusBin, "hook", "tmux", "pane-died", r.id, status, signal)
		hook.Env = r.env
		if out, err := hook.CombinedOutput(); err != nil {
			fmt.Fprintf(r.out, "pane-died hook: %v: %s\n", err, out)
		}
	}()
}

// stop ends the agent: it kills the tmux server, or closes the agent's
// input and waits for it to exit and its pane-died hook to run.
func (r *agentRun) stop() {
	if r.viaTmux {
		_, _ = r.tmuxOut("kill-server")
		return
	}
	if r.stdin == nil {
		return
	}
	_ = r.stdin.Close()
	select {
	case <-r.exited:
	case <-time.After(10 * time.Second):
		r.t.Errorf("the agent did not exit within 10s of its input closing")
	}
}

func (r *agentRun) git(dir string, args ...string) {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = r.env
	if out, err := cmd.CombinedOutput(); err != nil {
		r.t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}

func (r *agentRun) tmuxOut(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-L", r.socket, "-f", r.tmuxConf}, args...)...)
	cmd.Env = r.env
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, out)
	}
	return string(out), nil
}

func (r *agentRun) tmux(args ...string) {
	r.t.Helper()
	if _, err := r.tmuxOut(args...); err != nil {
		r.t.Fatal(err)
	}
}

// prompted takes the prompt mark, as dispatch and follow-ups do.
func (r *agentRun) prompted() {
	r.t.Helper()
	if _, err := core.Prompted(context.Background(), r.st, r.drivers, workspace.New(filepath.Join(r.home, "worktrees")), r.id, time.Now()); err != nil {
		r.t.Fatal(err)
	}
}

// typeLine types a line into the agent's pane, as the developer would.
func (r *agentRun) typeLine(text string) {
	r.t.Helper()
	r.begin("type " + text)
	if !r.viaTmux {
		if _, err := io.WriteString(r.stdin, text+"\n"); err != nil {
			r.t.Fatal(err)
		}
		return
	}
	r.tmux("send-keys", "-t", r.id, "-l", text)
	r.tmux("send-keys", "-t", r.id, "Enter")
}

// begin starts the clock on a step.
func (r *agentRun) begin(step string) {
	r.step, r.stepAt = step, time.Now()
}

// expect waits until the stored state is want and ok accepts the session
// and its events, and fails if that takes longer than stateDeadline.
func (r *agentRun) expect(want rules.Status, ok func(store.Session, core.Waiting, []store.Event) bool) store.Session {
	r.t.Helper()
	deadline := r.stepAt.Add(stateDeadline)
	var last store.Session
	for {
		// The events first: a hook may store its event between the two reads,
		// and then the session must be the one with what that event brought,
		// such as the agent's session ID, not the one from before it.
		evs, err := r.st.EventsSince(context.Background(), r.id, time.Time{})
		if err != nil {
			r.t.Fatal(err)
		}
		s, err := r.st.GetSession(context.Background(), r.id)
		if err != nil {
			r.t.Fatal(err)
		}
		last = s
		got, _ := core.ParseStatus(s.State, s.Reason)
		if got == want {
			w, err := core.ReadWaiting(s.Waiting)
			if err != nil {
				r.t.Fatal(err)
			}
			if ok == nil || ok(s, w, evs) {
				r.t.Logf("%-24s -> %-22s stored after %v", r.step, want, time.Since(r.stepAt).Round(time.Millisecond))
				return s
			}
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: want %v within %v (SC-002); the session is %q %q, waiting on %s",
				r.step, want, stateDeadline, last.State, last.Reason, last.Waiting)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// dump logs the pane, the hook log and the events, for a failed run.
func (r *agentRun) dump() {
	switch {
	case !r.viaTmux && r.out != nil:
		r.t.Logf("agent output:\n%s", r.out.String())
	case r.viaTmux:
		if out, err := r.tmuxOut("capture-pane", "-p", "-t", r.id, "-S", "-200"); err == nil {
			r.t.Logf("pane:\n%s", out)
		} else {
			r.t.Logf("capture the pane: %v", err)
		}
	}
	if b, err := os.ReadFile(filepath.Join(r.home, "focus.log")); err == nil {
		r.t.Logf("focus.log:\n%s", b)
	}
	if evs, err := r.st.EventsSince(context.Background(), r.id, time.Time{}); err == nil {
		for _, e := range evs {
			r.t.Logf("event %s %s %s %s", e.Time.Format("15:04:05.000"), e.Source, e.Kind, e.Details)
		}
	}
}

// hasEvent reports whether an event of the kind came from source after the
// session's prompt mark.
func hasEvent(s store.Session, evs []store.Event, source, kind string) bool {
	for _, e := range evs {
		if e.Source == source && e.Kind == kind && !e.Time.Before(s.PromptMark.At) {
			return true
		}
	}
	return false
}

var (
	itWorking  = rules.Status{State: rules.Working}
	itReady    = rules.Status{State: rules.ReadyForReview}
	itStopped  = rules.Status{State: rules.Stopped}
	itFailed   = rules.Status{State: rules.Failed}
	itQuestion = rules.Status{State: rules.Blocked, Reason: rules.Question}
	itPerm     = rules.Status{State: rules.Blocked, Reason: rules.Permission}
	itLimit    = rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}
)

func turnStarted(s store.Session, _ core.Waiting, evs []store.Event) bool {
	return hasEvent(s, evs, store.SourceAgent, "turn-started")
}

func asked(text string) func(store.Session, core.Waiting, []store.Event) bool {
	return func(_ store.Session, w core.Waiting, _ []store.Event) bool { return w.Question == text }
}

// TestHookStatesWithPushFinish walks one agent through a question, a
// permission prompt, a usage limit, a push that is its finish signal, a
// follow-up from Focus that ends with a question and no new push (US2.5),
// and a clean exit.
func TestHookStatesWithPushFinish(t *testing.T) {
	bothWays(t, testPushFinish)
}

// bothWays runs a scenario through pipes and through tmux.
func bothWays(t *testing.T, scenario func(t *testing.T, viaTmux bool)) {
	t.Run("pipes", func(t *testing.T) { scenario(t, false) })
	t.Run("tmux", func(t *testing.T) { scenario(t, true) })
}

func testPushFinish(t *testing.T, viaTmux bool) {
	r := startAgent(t, viaTmux, "fs-push", config.FinishPush, `
prompt
wait
ask Which database should I use?
wait
wait
permission Bash
limit rate_limit
wait
commit
push
ask Pushed the branch.
wait
wait
ask Should the tests cover the CLI too?
wait
exit
`)
	r.expect(itWorking, turnStarted)

	r.typeLine("go")
	r.expect(itQuestion, asked("Which database should I use?"))

	r.typeLine("postgres")
	r.expect(itWorking, nil)

	r.typeLine("continue")
	w := r.expectHeld("Bash")

	r.answer(w.RequestID, true, "")
	r.expect(itLimit, func(_ store.Session, w core.Waiting, _ []store.Event) bool { return w.Limit == "usage limit" })

	r.typeLine("try again")
	r.expect(itReady, func(s store.Session, _ core.Waiting, evs []store.Event) bool {
		return hasEvent(s, evs, store.SourceFocus, "finish-signal")
	})

	// A follow-up from Focus: a new mark, then the text into the pane.
	r.begin("follow up")
	r.prompted()
	r.typeLine("add tests")
	r.expect(itWorking, turnStarted)

	r.typeLine("go on")
	s := r.expect(itQuestion, asked("Should the tests cover the CLI too?"))
	if s.PromptMark.PushedHead == "" {
		t.Error("the follow-up's mark has no pushed head; the push before it should be there")
	}

	r.typeLine("bye")
	r.expect(itStopped, func(s store.Session, _ core.Waiting, evs []store.Event) bool {
		return hasEvent(s, evs, store.SourceAgent, "exit") && hasEvent(s, evs, store.SourceTmux, "exit")
	})
}

// TestHookPermissionHold: focus hook holds the fake agent's permission
// requests for the panel. An approve and a deny through core.Answer reach the
// agent, which goes back to Working; a release before an attach brings up
// the agent's own dialog, answered in the pane (US3.2, US3.3, FR-017).
func TestHookPermissionHold(t *testing.T) {
	bothWays(t, testPermissionHold)
}

func testPermissionHold(t *testing.T, viaTmux bool) {
	r := startAgent(t, viaTmux, "fs-perm", config.FinishDone, `
prompt
wait
permission Bash
wait
permission Write
wait
permission Bash
ask All done?
wait
`)
	r.expect(itWorking, turnStarted)

	// Approve from the panel.
	r.typeLine("go")
	w := r.expectHeld("Bash")
	if !w.OtherChoices {
		t.Error("the Bash request offers \"always allow\", but the panel isn't told")
	}
	r.answer(w.RequestID, true, "")
	r.waitOutput("approved", 1)
	r.expect(itWorking, answered(w.RequestID))

	// Deny from the panel, with a note.
	r.typeLine("next")
	w = r.expectHeld("Write")
	r.answer(w.RequestID, false, "use notes.md")
	r.waitOutput("denied (use notes.md)", 1)
	r.expect(itWorking, answered(w.RequestID))

	// Released before an attach: the agent's own dialog appears.
	r.typeLine("again")
	w = r.expectHeld("Bash")
	r.begin("release for an attach")
	ids, err := core.Release(context.Background(), r.st, r.drivers, r.id, time.Now())
	if err != nil || len(ids) != 1 || ids[0] != w.RequestID {
		t.Fatalf("Release = %v, %v; want %s", ids, err, w.RequestID)
	}
	r.waitOutput("Allow Bash? (y/n)", 1)
	// The agent's own dialog waits: still Blocked: permission, not held.
	r.expect(itPerm, func(_ store.Session, w core.Waiting, _ []store.Event) bool { return w.Tool == "Bash" && !w.Held })
	if _, err := core.Answer(context.Background(), r.st, nil, w.RequestID, true, "", time.Now()); err == nil {
		t.Error("an answer after the release succeeded")
	}
	r.typeLine("y")
	r.waitOutput("approved", 2)
	r.expect(itQuestion, asked("All done?"))
}

// expectHeld waits for Blocked: permission on a request for tool that the
// panel can answer.
func (r *agentRun) expectHeld(tool string) core.Waiting {
	r.t.Helper()
	s := r.expect(itPerm, func(_ store.Session, w core.Waiting, _ []store.Event) bool { return w.Tool == tool && w.Held })
	w, err := core.ReadWaiting(s.Waiting)
	if err != nil {
		r.t.Fatal(err)
	}
	return w
}

// answer approves or denies a held request from the panel.
func (r *agentRun) answer(requestID string, allow bool, note string) {
	r.t.Helper()
	r.begin(fmt.Sprintf("answer allow=%v", allow))
	if _, err := core.Answer(context.Background(), r.st, r.drivers, requestID, allow, note, time.Now()); err != nil {
		r.t.Fatalf("Answer(%s): %v", requestID, err)
	}
}

// answered accepts a session whose request id was answered from the panel.
func answered(id string) func(store.Session, core.Waiting, []store.Event) bool {
	return func(s store.Session, _ core.Waiting, evs []store.Event) bool {
		for _, e := range evs {
			if e.Kind == "permission-answered" && strings.Contains(string(e.Details), `"request_id":"`+id+`"`) {
				return true
			}
		}
		return false
	}
}

// output is what the agent has printed: its pane, or its piped output.
func (r *agentRun) output() string {
	if !r.viaTmux {
		return r.out.String()
	}
	out, err := r.tmuxOut("capture-pane", "-p", "-t", r.id, "-S", "-200")
	if err != nil {
		r.t.Fatal(err)
	}
	return out
}

// waitOutput waits until a line of the agent's output is text, n times,
// within stateDeadline of the step.
func (r *agentRun) waitOutput(text string, n int) {
	r.t.Helper()
	deadline := r.stepAt.Add(stateDeadline)
	for {
		count := 0
		for _, l := range strings.Split(r.output(), "\n") {
			if strings.TrimSpace(l) == text {
				count++
			}
		}
		if count >= n {
			r.t.Logf("%-24s -> %-22q shown after %v", r.step, text, time.Since(r.stepAt).Round(time.Millisecond))
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("%s: want %q shown %d times within %v, saw it %d times", r.step, text, n, stateDeadline, count)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestHookStatesWithDoneFinish: the agent runs focus done, then ends its
// turn, and the session is Ready for review.
func TestHookStatesWithDoneFinish(t *testing.T) {
	bothWays(t, testDoneFinish)
}

func testDoneFinish(t *testing.T, viaTmux bool) {
	r := startAgent(t, viaTmux, "fs-done", config.FinishDone, `
prompt
wait
done
ask All finished.
wait
`)
	r.expect(itWorking, turnStarted)
	r.typeLine("go")
	r.expect(itReady, func(s store.Session, _ core.Waiting, evs []store.Event) bool {
		return hasEvent(s, evs, store.SourceAgent, "agent-done") && hasEvent(s, evs, store.SourceFocus, "finish-signal")
	})
}

// TestHookStatesOnACrash: the agent exits 3 with no SessionEnd, and tmux's
// pane-died hook makes the session Failed with its last output.
func TestHookStatesOnACrash(t *testing.T) {
	bothWays(t, testCrash)
}

func testCrash(t *testing.T, viaTmux bool) {
	r := startAgent(t, viaTmux, "fs-crash", config.FinishPR, `
prompt
wait
crash 3
`)
	r.expect(itWorking, turnStarted)
	r.typeLine("go")
	s := r.expect(itFailed, nil)
	w, _ := core.ReadWaiting(s.Waiting)
	if w.Exit != "exit status 3" {
		t.Errorf("exit %q, want exit status 3", w.Exit)
	}
	if viaTmux && !strings.Contains(s.LastOutput, "crash: exit 3") {
		t.Errorf("last output %q, want the pane's last lines with the crash", s.LastOutput)
	}
}
