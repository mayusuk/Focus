package main

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
)

// processTree is a made-up process table; a process that isn't in it is gone.
type processTree map[int]process.Process

func (t processTree) Process(pid int) (process.Process, error) {
	p, ok := t[pid]
	if !ok {
		return process.Process{}, process.ErrGone
	}
	p.PID = pid
	return p, nil
}

func (t processTree) TTYName(dev uint64) (string, error) {
	if dev != testTTY {
		return "", errors.New("no such terminal")
	}
	return "/dev/ttys007", nil
}

const testTTY = 0x10000007

// The agent's process in most of these tests, and the shell it runs the hook
// through.
const (
	agentPID = 4100
	shellPID = 4200
)

var agentStarted = time.Date(2026, 12, 23, 9, 0, 0, 5000, time.UTC)

// outsideCaller makes hook calls as an agent the developer started in a
// terminal of their own.
type outsideCaller struct {
	t     *testing.T
	h     *home
	agent string
	tree  processTree
	env   map[string]string
	// dir is the folder the agent works in.
	dir string
}

func newOutside(t *testing.T, agentName string) *outsideCaller {
	t.Helper()
	h := newHome(t)
	h.open().Close()
	return &outsideCaller{t: t, h: h, agent: agentName, dir: filepath.Dir(h.dir),
		tree: processTree{
			shellPID: {PPID: agentPID, Name: "sh"},
			agentPID: {PPID: 4000, Name: agentName, TTY: testTTY, Started: agentStarted},
			4000:     {PPID: 1, Name: "zsh", TTY: testTTY},
		},
		env: map[string]string{"TERM_PROGRAM": terminal.AppITerm2, "__CFBundleIdentifier": terminal.BundleITerm2,
			"ITERM_SESSION_ID": "w0t1p0:6A1D2B9C-0000-4000-8000-00000000000A"},
	}
}

// edited is the payload in with the fields given changed.
func edited(t *testing.T, in string, fields map[string]any) string {
	t.Helper()
	var m map[string]any
	if err := json.Unmarshal([]byte(in), &m); err != nil {
		t.Fatal(err)
	}
	for k, v := range fields {
		m[k] = v
	}
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// recorded is a recorded payload of the agent's, in the caller's folder.
func (o *outsideCaller) recorded(file string, fields map[string]any) string {
	o.t.Helper()
	in := edited(o.t, agentPayload(o.t, o.agent, file), map[string]any{"cwd": o.dir, "transcript_path": ""})
	return edited(o.t, in, fields)
}

// call runs focus hook with the payload in, and checks what every such call
// owes the developer's session: exit 0, and not a word.
func (o *outsideCaller) call(in string) {
	o.t.Helper()
	a, stdout, stderr := testApp(in)
	a.processes, a.ppid = o.tree, func() int { return shellPID }
	a.getenv = func(k string) string { return o.env[k] }
	o.quiet(a, stdout, stderr)
}

func (o *outsideCaller) quiet(a *app, stdout, stderr *bytes.Buffer) {
	o.t.Helper()
	if code := a.run([]string{"hook", o.agent}); code != 0 {
		o.t.Errorf("exit %d, want 0", code)
	}
	if stdout.Len()+stderr.Len() != 0 {
		o.t.Errorf("printed %q and %q, want nothing", stdout, stderr)
	}
}

func (h *home) outside() []store.OutsideSession {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	out, err := st.OutsideSessions(context.Background())
	if err != nil {
		h.t.Fatal(err)
	}
	return out
}

// one is the only outside session.
func (o *outsideCaller) one() store.OutsideSession {
	o.t.Helper()
	out := o.h.outside()
	if len(out) != 1 {
		o.t.Fatalf("%d outside sessions, want one: %+v\nlog: %q", len(out), out, o.h.logLines())
	}
	return out[0]
}

func TestOutsideStates(t *testing.T) {
	working := rules.Status{State: rules.Working}
	question := rules.Status{State: rules.Blocked, Reason: rules.Question}
	permission := rules.Status{State: rules.Blocked, Reason: rules.Permission}
	limit := rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}
	type step struct {
		file string
		want rules.Status
		// wait is what the row waits on, but for a request's ID and input.
		wait core.Waiting
		// input is in the permission's input.
		input string
		// output is the row's latest output.
		output string
		gone   bool
	}
	const claudeSays = "I've completed the refactoring. Here's a summary..."
	const codexSays = "Opened PR #24: the redirect now checks the session first.\nTests pass."
	for _, tc := range []struct {
		name, agent string
		steps       []step
	}{
		{"a turn that ends with a question", "claude", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "pre-tool-use.json", want: working},
			{file: "post-tool-use.json", want: working},
			{file: "stop.json", want: question, wait: core.Waiting{Question: claudeSays}, output: claudeSays},
			// The agent's reminder doesn't hide its question.
			{file: "notification-idle-prompt.json", want: question, wait: core.Waiting{Question: claudeSays}, output: claudeSays},
			{file: "user-prompt-submit.json", want: working, output: claudeSays},
			{file: "session-end.json", gone: true},
		}},
		{"a permission and its answer", "claude", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "pre-tool-use.json", want: working},
			{file: "permission-request-bash.json", want: permission, wait: core.Waiting{Tool: "Bash", OtherChoices: true}, input: "rm -rf node_modules"},
			{file: "notification-permission-prompt.json", want: permission, wait: core.Waiting{Tool: "Bash", OtherChoices: true}, input: "rm -rf node_modules"},
			{file: "post-tool-use.json", want: working},
		}},
		{"an interrupt, which only the idle prompt tells", "claude", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "pre-tool-use.json", want: working},
			{file: "notification-idle-prompt.json", want: question, wait: core.Waiting{Question: "Claude is waiting for your input"}},
		}},
		{"a usage limit, until the next prompt", "claude", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "stop-failure-rate-limit.json", want: limit, wait: core.Waiting{Limit: "usage limit", Message: "API Error: Rate limit reached"}},
			{file: "notification-idle-prompt.json", want: limit, wait: core.Waiting{Limit: "usage limit", Message: "API Error: Rate limit reached"}},
			{file: "user-prompt-submit.json", want: working},
		}},
		{"an expired login", "claude", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "stop-failure-authentication-failed.json", want: limit, wait: core.Waiting{Limit: "login expired", Message: "API Error: OAuth token has expired"}},
		}},
		{"Focus installed during a turn", "claude", []step{
			{file: "session-end.json", gone: true},
			{file: "unknown-event.json", gone: true},
			{file: "post-tool-use.json", want: working},
		}},
		{"a turn that ends with a message", "codex", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "pre-tool-use.json", want: working},
			{file: "post-tool-use.json", want: working},
			{file: "post-model-request-completed.json", want: working},
			{file: "stop.json", want: question, wait: core.Waiting{Question: codexSays}, output: codexSays},
			{file: "session-end.json", gone: true},
		}},
		{"a permission and its answer", "codex", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "permission-request-bash.json", want: permission, wait: core.Waiting{Tool: "Bash"}, input: "git push origin HEAD"},
			{file: "post-tool-use.json", want: working},
		}},
		{"an interrupt", "codex", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "pre-tool-use.json", want: working},
			{file: "interrupt.json", want: question},
			{file: "stop-no-message.json", want: question},
		}},
		{"a usage limit", "codex", []step{
			{file: "user-prompt-submit.json", want: working},
			{file: "post-model-request-usage-limit.json", want: limit, wait: core.Waiting{Limit: "usage limit",
				Message: "You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:00 PM."}},
			{file: "user-prompt-submit.json", want: working},
		}},
	} {
		t.Run(tc.agent+": "+tc.name, func(t *testing.T) {
			o := newOutside(t, tc.agent)
			for i, s := range tc.steps {
				o.call(o.recorded(s.file, nil))
				if s.gone {
					if out := o.h.outside(); len(out) != 0 {
						t.Fatalf("step %d, %s: rows %+v, want none", i, s.file, out)
					}
					continue
				}
				got := o.one()
				if st, ok := core.ParseStatus(got.State, got.Reason); !ok || st != s.want {
					t.Fatalf("step %d, %s: state %q %q, want %v", i, s.file, got.State, got.Reason, s.want)
				}
				w, err := core.ReadWaiting(got.Waiting)
				if err != nil {
					t.Fatal(err)
				}
				if (w.RequestID != "") != (s.want == permission) || !strings.Contains(string(w.ToolInput), s.input) {
					t.Errorf("step %d, %s: request %q for %s, want input with %q", i, s.file, w.RequestID, w.ToolInput, s.input)
				}
				w.RequestID, w.ToolInput = "", nil
				if string(mustMarshal(t, w)) != string(mustMarshal(t, s.wait)) {
					t.Errorf("step %d, %s: waits on %+v, want %+v", i, s.file, w, s.wait)
				}
				if got.LastOutput != s.output {
					t.Errorf("step %d, %s: latest output %q, want %q", i, s.file, got.LastOutput, s.output)
				}
			}
			for _, l := range o.h.logLines() {
				if strings.Contains(l, "error=") || strings.Contains(l, "problem=") {
					t.Errorf("logged %s", l)
				}
			}
		})
	}
}

func mustMarshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// gitIn runs git in dir, free of the developer's configuration.
func gitIn(t *testing.T, dir string, args ...string) {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(config.GitEnv(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Focus Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Focus Test", "GIT_COMMITTER_EMAIL=test@example.com")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
}

// TestOutsideWhere: the row says where the session runs: its process, its
// terminal, and its folder in git, whose branch is read again as a turn ends.
func TestOutsideWhere(t *testing.T) {
	o := newOutside(t, "claude")
	repo, tree := filepath.Join(o.dir, "repo"), filepath.Join(o.dir, "tree")
	gitIn(t, o.dir, "init", "--quiet", "--initial-branch=main", repo)
	gitIn(t, repo, "commit", "--quiet", "--allow-empty", "-m", "first")
	gitIn(t, repo, "worktree", "add", "--quiet", "-b", "side", tree)
	sub := filepath.Join(tree, "sub")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	transcript := filepath.Join(o.dir, "transcript.jsonl")
	if err := os.WriteFile(transcript, []byte(`{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the redirect"}]}}`+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	o.call(o.recorded("user-prompt-submit.json", map[string]any{"cwd": sub, "transcript_path": transcript}))
	got := o.one()
	want := store.OutsideSession{Agent: "claude", AgentSessionID: "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10",
		PID: agentPID, PIDStarted: agentStarted, Terminal: terminal.AppITerm2, TerminalBundle: terminal.BundleITerm2,
		TTY: "/dev/ttys007", ITermSession: "6A1D2B9C-0000-4000-8000-00000000000A",
		Folder: sub, WorktreePath: tree, CheckoutPath: repo, Branch: "side",
		State: core.StateName(rules.Working), Summary: "Looking at the redirect",
		Events: got.Events, Created: got.Created, Updated: got.Updated, StateSince: got.StateSince}
	if string(mustMarshal(t, got)) != string(mustMarshal(t, want)) {
		t.Errorf("recorded %+v\nwant     %+v", got, want)
	}

	// The terminal is read once per process, the branch only as a turn ends.
	o.env["TERM_PROGRAM"] = terminal.AppTerminal
	gitIn(t, tree, "checkout", "--quiet", "-b", "other")
	o.call(o.recorded("pre-tool-use.json", map[string]any{"cwd": sub}))
	if got := o.one(); got.Branch != "side" || got.Terminal != terminal.AppITerm2 {
		t.Errorf("at a tool: branch %q, terminal %q; want what was read before", got.Branch, got.Terminal)
	}
	o.call(o.recorded("stop.json", map[string]any{"cwd": sub}))
	if got := o.one(); got.Branch != "other" || got.Terminal != terminal.AppITerm2 {
		t.Errorf("at the turn's end: branch %q, terminal %q", got.Branch, got.Terminal)
	}

	// The conversation goes on in another process, in the main checkout.
	o.tree[agentPID] = process.Process{PPID: 4000, Name: "claude", TTY: testTTY, Started: agentStarted.Add(time.Hour)}
	o.call(o.recorded("user-prompt-submit.json", map[string]any{"cwd": repo}))
	if got := o.one(); got.Terminal != terminal.AppTerminal || !got.PIDStarted.Equal(agentStarted.Add(time.Hour)) ||
		got.WorktreePath != repo || got.CheckoutPath != repo || got.Branch != "main" {
		t.Errorf("in another process and folder: %+v", got)
	}

	// A folder outside git is recorded too.
	o.call(o.recorded("pre-tool-use.json", nil))
	if got := o.one(); got.Folder != o.dir || got.WorktreePath != "" || got.CheckoutPath != "" || got.Branch != "" {
		t.Errorf("outside git: %+v", got)
	}
}

func TestOutsideNeedsATerminal(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(processTree)
		rows   int
		logs   string
	}{
		"through a login shell with no tty": {func(p processTree) {
			p[shellPID] = process.Process{PPID: 4150, Name: "sh"}
			p[4150] = process.Process{PPID: agentPID, Name: "-zsh"}
		}, 1, ""},
		"no tty": {func(p processTree) {
			p[agentPID] = process.Process{PPID: 1, Name: "claude", Started: agentStarted}
		}, 0, ""},
		"the agent ends while it is read": {func(p processTree) { delete(p, agentPID) }, 0, "no such process"},
		"an orphaned hook": {func(p processTree) {
			p[shellPID] = process.Process{PPID: 1, Name: "sh"}
		}, 0, "no agent"},
		"a tty with no name": {func(p processTree) {
			p[agentPID] = process.Process{PPID: 1, Name: "claude", Started: agentStarted, TTY: 9}
		}, 0, "no such terminal"},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOutside(t, "claude")
			tc.change(o.tree)
			before := o.h.changes()
			o.call(o.recorded("user-prompt-submit.json", nil))
			if got := o.h.outside(); len(got) != tc.rows {
				t.Errorf("rows %+v, want %d", got, tc.rows)
			}
			if tc.rows == 0 && o.h.changes() != before {
				t.Error("the change counter moved")
			}
			log := strings.Join(o.h.logLines(), "\n")
			if tc.logs == "" && strings.Contains(log, "error=") || !strings.Contains(log, tc.logs) {
				t.Errorf("log %q, want it to say %q", log, tc.logs)
			}
		})
	}
}

// TestOutsideWithoutATerminalLeavesTheDatabaseAlone: an agent with no terminal
// is never recorded, so its hooks don't even open the database. A damaged one
// shows it: opening it would log an error.
func TestOutsideWithoutATerminalLeavesTheDatabaseAlone(t *testing.T) {
	for _, agentName := range []string{"claude", "codex"} {
		o := newOutside(t, agentName)
		notADatabase(t, o.h)
		o.tree[agentPID] = process.Process{PPID: 1, Name: agentName, Started: agentStarted}
		for _, f := range []string{"user-prompt-submit.json", "permission-request-bash.json", "stop.json"} {
			o.call(o.recorded(f, nil))
		}
		if log := o.h.logLines(); len(log) != 0 {
			t.Errorf("%s: log %q, want nothing", agentName, log)
		}
	}
}

// TestOutsideProcessUnknownKeepsTheRow: once a session is recorded, a look-up
// that fails doesn't lose its state.
func TestOutsideProcessUnknownKeepsTheRow(t *testing.T) {
	o := newOutside(t, "claude")
	o.call(o.recorded("user-prompt-submit.json", nil))
	tree := o.tree
	o.tree = processTree{}
	o.call(o.recorded("stop.json", nil))
	if got := o.one(); got.Reason != core.ReasonName(rules.Question) || got.PID != agentPID || got.TTY == "" {
		t.Errorf("after a failed look-up: %+v", got)
	}
	// An exit of another process with the same conversation isn't this one's.
	o.tree = processTree{shellPID: {PPID: 9, Name: "sh"}, 9: {PPID: 1, Name: "claude", TTY: testTTY, Started: agentStarted}}
	o.call(o.recorded("session-end.json", nil))
	o.one()
	o.tree = tree
	o.call(o.recorded("session-end.json", nil))
	if got := o.h.outside(); len(got) != 0 {
		t.Errorf("rows after the exit: %+v", got)
	}
}

func TestOutsidePermissionIsNotHeld(t *testing.T) {
	for _, agentName := range []string{"claude", "codex"} {
		o := newOutside(t, agentName)
		start := time.Now()
		o.call(o.recorded("permission-request-bash.json", nil))
		if took := time.Since(start); took > 2*time.Second {
			t.Errorf("%s: took %v, want a return at once", agentName, took)
		}
		w, err := core.ReadWaiting(o.one().Waiting)
		if err != nil || w.Tool != "Bash" || w.Held {
			t.Errorf("%s: waits on %+v, %v; want Bash, not held", agentName, w, err)
		}
	}
}

// TestOutsideClearAndResume: another conversation in the same process takes
// the row's place, and its link.
func TestOutsideClearAndResume(t *testing.T) {
	for _, reason := range []string{"clear", "resume"} {
		t.Run(reason, func(t *testing.T) {
			o := newOutside(t, "claude")
			o.call(o.recorded("user-prompt-submit.json", nil))
			st := o.h.open()
			old := o.one()
			if _, _, err := st.UpsertOutside(context.Background(), old.Agent, old.AgentSessionID, store.OutsideProcess{},
				func(s *store.OutsideSession, _ store.OutsideBefore) error {
					s.TicketProject, s.TicketRepo, s.TicketNumber = "demo", "acme/demo", 7
					return nil
				}); err != nil {
				t.Fatal(err)
			}
			st.Close()

			o.call(o.recorded("session-end.json", map[string]any{"reason": reason}))
			if got := o.one(); got.AgentSessionID != old.AgentSessionID {
				t.Errorf("before the next prompt: %+v", got)
			}
			next := map[string]any{"session_id": "next"}
			o.call(o.recorded("user-prompt-submit.json", next))
			got := o.one()
			if got.AgentSessionID != "next" || got.TicketProject != "demo" || got.TicketRepo != "acme/demo" || got.TicketNumber != 7 {
				t.Errorf("after /%s: %+v, want session next with the link", reason, got)
			}
			// A hook of the old conversation that comes late changes nothing.
			o.call(o.recorded("stop.json", nil))
			if got := o.one(); got.AgentSessionID != "next" || got.State != core.StateName(rules.Working) {
				t.Errorf("after a late hook: %+v", got)
			}
		})
	}
}

// TestOutsideExitBeforeTheNextPrompt: an agent that exits after /clear or
// /resume and before another prompt names a session with no row of its own.
// The row its process still has under the old ID goes.
func TestOutsideExitBeforeTheNextPrompt(t *testing.T) {
	next := map[string]any{"session_id": "next"}
	another := process.Process{PPID: 4000, Name: "claude", TTY: testTTY, Started: agentStarted.Add(time.Hour)}
	for _, reason := range []string{"clear", "resume"} {
		t.Run(reason, func(t *testing.T) {
			o := newOutside(t, "claude")
			o.call(o.recorded("user-prompt-submit.json", nil))
			o.call(o.recorded("stop.json", nil))
			o.call(o.recorded("session-end.json", map[string]any{"reason": reason}))

			// The exit of another process leaves the row.
			mine, before := o.tree[agentPID], o.h.changes()
			o.tree[agentPID] = another
			o.call(o.recorded("session-end.json", next))
			o.one()
			if got := o.h.changes(); got != before {
				t.Errorf("another process's exit moved the change counter by %d", got-before)
			}

			o.tree[agentPID] = mine
			o.call(o.recorded("session-end.json", next))
			if got := o.h.outside(); len(got) != 0 {
				t.Errorf("rows after the exit: %+v, want none", got)
			}
		})
	}
	t.Run("resumed one that is open elsewhere", func(t *testing.T) {
		o := newOutside(t, "claude")
		o.call(o.recorded("user-prompt-submit.json", nil))
		mine := o.tree[agentPID]
		o.tree[agentPID] = another
		o.call(o.recorded("user-prompt-submit.json", next))
		o.tree[agentPID] = mine
		o.call(o.recorded("session-end.json", next))
		if got := o.one(); got.AgentSessionID != "next" || !got.PIDStarted.Equal(another.Started) {
			t.Errorf("left %+v, want only the other process's", got)
		}
	})
}

// panickyDriver stands for a bug.
type panickyDriver struct{ agent.AgentDriver }

func (panickyDriver) Name() string                                  { return "claude" }
func (panickyDriver) ParseHook(string, []byte) (agent.Event, error) { panic("a bug") }

func TestOutsideFailuresAreSilent(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(t *testing.T, o *outsideCaller)
		in    string
		logs  string
	}{
		"damaged database": {setup: func(t *testing.T, o *outsideCaller) { notADatabase(t, o.h) }, logs: "not a database"},
		"newer database": {setup: func(t *testing.T, o *outsideCaller) {
			db, err := sql.Open("sqlite", o.h.db())
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(`PRAGMA user_version = 9999`); err != nil {
				t.Fatal(err)
			}
		}, logs: "newer version"},
		"not JSON":     {in: "hello", logs: "not a JSON object"},
		"no payload":   {in: " ", logs: "not a JSON object"},
		"process gone": {setup: func(_ *testing.T, o *outsideCaller) { o.tree = processTree{} }, logs: "no such process"},
		"no git": {setup: func(t *testing.T, _ *outsideCaller) { t.Setenv("PATH", t.TempDir()) },
			logs: "read the folder's git worktree"},
	} {
		t.Run(name, func(t *testing.T) {
			o := newOutside(t, "claude")
			if tc.setup != nil {
				tc.setup(t, o)
			}
			in := tc.in
			if in == "" {
				in = o.recorded("user-prompt-submit.json", nil)
			}
			o.call(in)
			if log := strings.Join(o.h.logLines(), "\n"); !strings.Contains(log, tc.logs) {
				t.Errorf("log %q, want it to say %q", log, tc.logs)
			}
			if name == "no git" {
				if got := o.one(); got.Folder != o.dir || got.Branch != "" {
					t.Errorf("without git: %+v, want the folder alone", got)
				}
			}
		})
	}
	t.Run("a bug", func(t *testing.T) {
		o := newOutside(t, "claude")
		a, stdout, stderr := testApp("{}")
		if code := a.hookOutside(panickyDriver{}); code != 0 || stdout.Len()+stderr.Len() != 0 {
			t.Errorf("exit %d, output %q %q", code, stdout, stderr)
		}
		if log := strings.Join(o.h.logLines(), "\n"); !strings.Contains(log, "a bug") {
			t.Errorf("log %q", log)
		}
	})
	t.Run("unwritable log", func(t *testing.T) {
		o := newOutside(t, "claude")
		if err := os.Mkdir(o.h.log(), 0o700); err != nil {
			t.Fatal(err)
		}
		o.call("hello")
	})
}

// TestOutsideGivesUpOnALockedDatabase: the agent waits about a second, not
// the 10 seconds a session of Focus's own does.
func TestOutsideGivesUpOnALockedDatabase(t *testing.T) {
	o := newOutside(t, "claude")
	db, err := sql.Open("sqlite", o.h.db())
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	conn, err := db.Conn(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	if _, err := conn.ExecContext(context.Background(), `BEGIN IMMEDIATE`); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	o.call(o.recorded("user-prompt-submit.json", nil))
	if took := time.Since(start); took < outsideBusy/2 || took > 5*time.Second {
		t.Errorf("took %v, want about %v", took, outsideBusy)
	}
	if _, err := conn.ExecContext(context.Background(), `ROLLBACK`); err != nil {
		t.Fatal(err)
	}
	if got := o.h.outside(); len(got) != 0 {
		t.Errorf("rows %+v", got)
	}
	if log := strings.Join(o.h.logLines(), "\n"); !strings.Contains(log, "error=") {
		t.Errorf("log %q, want the error", log)
	}
}

// TestOutsideNoDatabaseMakesNothing: neither the data directory nor, in one
// that is there, a file.
func TestOutsideNoDatabaseMakesNothing(t *testing.T) {
	h := newHome(t)
	o := &outsideCaller{t: t, h: h, agent: "codex", dir: t.TempDir()}
	o.call(o.recorded("user-prompt-submit.json", nil))
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was made (%v)", err)
	}
	if err := os.Mkdir(h.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	o.call(o.recorded("user-prompt-submit.json", nil))
	o.call("not JSON")
	if files, err := os.ReadDir(h.dir); err != nil || len(files) != 0 {
		t.Errorf("made %v (%v)", files, err)
	}
}

// TestOutsideIsOnlyForCallsWithNoSession: a call that names a session, known
// or not, makes no outside row.
func TestOutsideIsOnlyForCallsWithNoSession(t *testing.T) {
	o := newOutside(t, "claude")
	st := o.h.open()
	if _, err := st.InsertSession(context.Background(), focusSession("fs-1", config.FinishDone)); err != nil {
		t.Fatal(err)
	}
	st.Close()
	for _, id := range []string{"fs-1", "ghost"} {
		t.Setenv(SessionEnv, id)
		for _, f := range []string{"user-prompt-submit.json", "stop.json"} {
			o.call(o.recorded(f, nil))
		}
	}
	if got := o.h.outside(); len(got) != 0 {
		t.Errorf("rows %+v, want none", got)
	}
	wantStatus(t, o.h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Question})
}

// TestOutsideKeepsNoPayload: what a tool was given and gave back, the prompts
// and an answered permission are nowhere in the data directory's files.
func TestOutsideKeepsNoPayload(t *testing.T) {
	o := newOutside(t, "claude")
	st := o.h.open() // keeps the write-ahead log, so it is searched too
	defer st.Close()
	o.call(o.recorded("user-prompt-submit.json", map[string]any{"prompt": "MARKER-prompt"}))
	o.call(o.recorded("pre-tool-use.json", map[string]any{"tool_input": map[string]any{"command": "MARKER-input"}}))
	o.call(o.recorded("post-tool-use.json", map[string]any{"tool_response": map[string]any{"output": "MARKER-result"}}))
	o.call(o.recorded("unknown-event.json", map[string]any{"extra": "MARKER-unknown"}))
	o.call(o.recorded("stop.json", map[string]any{"last_assistant_message": "KEPT-message", "background_tasks": "MARKER-tasks"}))
	files, err := os.ReadDir(o.h.dir)
	if err != nil {
		t.Fatal(err)
	}
	kept := false
	for _, f := range files {
		b, err := os.ReadFile(filepath.Join(o.h.dir, f.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if i := bytes.Index(b, []byte("MARKER")); i >= 0 {
			t.Errorf("%s holds %q", f.Name(), b[i:min(i+20, len(b))])
		}
		kept = kept || bytes.Contains(b, []byte("KEPT-message"))
	}
	if !kept {
		t.Error("the agent's last message is in no file, so the search finds nothing")
	}

	// A permission that was answered goes with its answer.
	o.call(o.recorded("permission-request-bash.json", nil))
	o.call(o.recorded("post-tool-use.json", nil))
	if got := o.one(); strings.Contains(string(got.Events)+string(got.Waiting), "node_modules") {
		t.Errorf("after the answer the row still holds the request: %s %s", got.Events, got.Waiting)
	}
}

// TestOutsideToolEventsAreQuiet: a busy session doesn't reload the TUI at each
// tool, although its transcript grows. It also holds a recorded call to
// statusBudget, in this process and with a made-up process table, so that CI
// times one too: TestOutsideBinaryIsFast records nothing without a terminal.
func TestOutsideToolEventsAreQuiet(t *testing.T) {
	o := newOutside(t, "claude")
	transcript := filepath.Join(o.dir, "transcript.jsonl")
	say := func(text string) map[string]any {
		if err := os.WriteFile(transcript, []byte(`{"type":"assistant","message":{"content":"`+text+`"}}`+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return map[string]any{"transcript_path": transcript}
	}
	o.call(o.recorded("user-prompt-submit.json", say("one")))
	before := o.h.changes()
	var times []time.Duration
	for i := range 100 {
		in := o.recorded([]string{"pre-tool-use.json", "post-tool-use.json"}[i%2], say(strings.Repeat("x", i+1)))
		start := time.Now()
		o.call(in)
		times = append(times, time.Since(start))
	}
	if moved := o.h.changes() - before; moved > 1 {
		t.Errorf("100 tool events moved the change counter %d times, want at most once", moved)
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	took := times[len(times)/2]
	t.Logf("median call in this process %v", took)
	if budget := statusBudget(); took > budget {
		t.Errorf("median recorded call took %v, want under %v", took, budget)
	}
	if got := o.one(); got.State != core.StateName(rules.Working) || !strings.Contains(string(got.Events), core.KindName(rules.KindToolStarted)) {
		t.Errorf("state %q from %s, want the tool events recorded", got.State, got.Events)
	}
	o.call(o.recorded("stop.json", say("done now")))
	if got := o.one(); got.Summary != "done now" {
		t.Errorf("summary %q at the turn's end", got.Summary)
	}
}

// TestOutsideBinaryIsFast runs the built binary against a database, as an
// agent does. Run from a terminal, this test is the agent, and the calls must
// be recorded. With no terminal, as in CI, a call ends at the process look-up;
// that is timed, and the test then skips, to say that nothing was recorded.
func TestOutsideBinaryIsFast(t *testing.T) {
	o := newOutside(t, "claude")
	env := append(environWithout(SessionEnv), "FOCUS_HOME="+o.h.dir)
	timeRuns(t, 1, env, o.recorded("user-prompt-submit.json", nil), "hook", "claude") // the first run of a new binary is slower on macOS
	for _, f := range []string{"post-tool-use.json", "stop.json"} {
		took := timeRuns(t, 5, env, o.recorded(f, nil), "hook", "claude")
		t.Logf("%s: median run %v, %d recorded", f, took, len(o.h.outside()))
		if budget := statusBudget(); took > budget {
			t.Errorf("%s: median run took %v, want under %v", f, took, budget)
		}
	}
	for _, l := range o.h.logLines() {
		// The tests' lsappinfo fails, so whether the tab is in front isn't known.
		if strings.Contains(l, "error=") && !strings.Contains(l, " notify error=") {
			t.Errorf("logged %s", l)
		}
	}
	// As the hooks looked it up, from their parent, which is this process.
	if p, err := process.Agent(process.System{}, os.Getpid()); err != nil || p.TTY == 0 {
		t.Skip("no terminal, so only calls that record nothing were timed; TestOutsideToolEventsAreQuiet times recorded ones")
	}
	o.one()
}
