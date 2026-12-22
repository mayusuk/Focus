package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// readyFakeAgent is Claude Code's driver pointed at test/fakeagent, with
// Check answering installed and logged in.
type readyFakeAgent struct{ *claude.Driver }

func (readyFakeAgent) Check(context.Context) (agent.AgentStatus, error) {
	return agent.AgentStatus{Installed: true, LoggedIn: true, HooksInstalled: true}, nil
}

// oneTicket is a tracker with one ticket.
type oneTicket struct{ t tracker.Ticket }

func (o oneTicket) List(context.Context, config.Project) ([]tracker.Ticket, error) {
	return []tracker.Ticket{o.t}, nil
}

func (o oneTicket) Get(_ context.Context, _ config.Project, id tracker.TicketID) (tracker.Ticket, error) {
	if id != o.t.ID() {
		return tracker.Ticket{}, errors.New("no such ticket")
	}
	return o.t, nil
}

// tmuxDispatch is a Dispatcher on Focus's own tmux server, with Focus's
// hooks in Claude Code's settings and test/fakeagent as Claude Code, a bare
// origin and the developer's checkout of it, and one ticket.
type tmuxDispatch struct {
	t       *testing.T
	st      *store.Store
	d       *core.Dispatcher
	project config.Project
	ticket  tracker.Ticket
	home    string // FOCUS_HOME
	dev     string // the developer's checkout
	tmux    func(args ...string) (string, error)
	// id is the session dispatched, whose pane and log a failed test shows.
	id string
}

// newTmuxDispatch sets everything up for the fake agent to run script, in a
// project whose workflow is wf.
func newTmuxDispatch(t *testing.T, script string, wf *config.Workflow) *tmuxDispatch {
	t.Helper()
	integrationOnly(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &tmuxDispatch{t: t, home: filepath.Join(root, "focus-home"), dev: filepath.Join(root, "dev")}
	claudeDir := filepath.Join(root, "claude")
	userHome := filepath.Join(root, "home")
	for _, d := range []string{r.home, claudeDir, userHome} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scriptFile := filepath.Join(root, "script.txt")
	if err := os.WriteFile(scriptFile, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	// The tmux server starts with this environment, and the agent and its
	// hooks inherit it; Dispatch adds FOCUS_SESSION and PATH.
	for _, k := range []string{"TMUX", "TMUX_PANE", SessionEnv, "FAKEAGENT_FOCUS", "FAKEAGENT_SETTINGS", "CODEX_HOME",
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	for k, v := range map[string]string{
		"HOME":                userHome,
		"CLAUDE_CONFIG_DIR":   claudeDir,
		"FOCUS_HOME":          r.home,
		"FAKEAGENT_SCRIPT":    scriptFile,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Focus Test",
		"GIT_AUTHOR_EMAIL":    "test@example.com",
		"GIT_COMMITTER_NAME":  "Focus Test",
		"GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		t.Setenv(k, v)
	}

	settings := filepath.Join(claudeDir, "settings.json")
	after, _, err := claude.InstallHooks(nil, settings, focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(settings, after, 0o644); err != nil {
		t.Fatal(err)
	}

	// A bare origin with one commit on main, and the developer's checkout.
	origin := filepath.Join(root, "origin.git")
	runGit(t, root, "init", "--quiet", "--bare", "--initial-branch=main", origin)
	runGit(t, root, "clone", "--quiet", origin, r.dev)
	if err := os.WriteFile(filepath.Join(r.dev, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, r.dev, "checkout", "--quiet", "-b", "main")
	runGit(t, r.dev, "add", ".")
	runGit(t, r.dev, "commit", "--quiet", "-m", "first")
	runGit(t, r.dev, "push", "--quiet", "origin", "main")

	// The data directory's own server, as the focus TUI run with this
	// FOCUS_HOME reaches it; the temporary directory makes its socket the
	// test's alone.
	srv, err := tmux.ForDataDir(r.home,
		tmux.Settings{Focus: focusBin, DetachWindowMS: config.DefaultDetachWindowMS, DetachKey: config.DefaultDetachKey})
	if err != nil {
		t.Fatal(err)
	}
	r.tmux = func(args ...string) (string, error) {
		out, err := exec.Command("tmux", append([]string{"-L", srv.Socket(), "-f", srv.ConfigPath()}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	r.st, err = store.Open(context.Background(), filepath.Join(r.home, "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { r.st.Close() })

	r.ticket = tracker.Ticket{Repo: "acme/demo", Number: 7, Title: "Add the store", Body: "Keep sessions in SQLite.",
		Comments: []tracker.Comment{{Author: "ana", Body: "Use WAL mode."}}}
	r.project = config.Project{Name: "demo", Agent: claude.Name, Workflow: wf,
		Repos: []config.Repo{{Path: r.dev, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "demo"}}}}
	r.d = &core.Dispatcher{
		Store:      r.st,
		Drivers:    core.Drivers{claude.Name: readyFakeAgent{&claude.Driver{Bin: fakeagentBin}}},
		Tracker:    oneTicket{r.ticket},
		Workspaces: workspace.New(filepath.Join(r.home, "worktrees")),
		Host:       srv,
		FocusBin:   focusBin,
	}

	t.Cleanup(func() {
		if t.Failed() && r.id != "" {
			if out, err := r.tmux("capture-pane", "-p", "-t", "="+r.id+":", "-S", "-200"); err == nil {
				t.Logf("pane:\n%s", out)
			}
			if b, err := os.ReadFile(filepath.Join(r.home, "focus.log")); err == nil {
				t.Logf("focus.log:\n%s", b)
			}
		}
		_, _ = r.tmux("kill-server")
		time.Sleep(300 * time.Millisecond) // let a last hook finish its log line
	})
	return r
}

// dispatch dispatches the ticket with note.
func (r *tmuxDispatch) dispatch(note string) store.Session {
	r.t.Helper()
	out, err := r.d.Dispatch(context.Background(), core.DispatchRequest{Project: r.project, Ticket: r.ticket.ID(), Note: note})
	if err != nil {
		r.t.Fatalf("Dispatch: %v", err)
	}
	r.id = out.Session.ID
	return out.Session
}

// waitFor waits until the session's stored status is want and, when ok is
// not nil, ok says its events are as wanted too. It fails the test after
// stateDeadline, and returns the session and its events.
func (r *tmuxDispatch) waitFor(what string, want rules.Status, ok func(evs []store.Event) bool) (store.Session, []store.Event) {
	r.t.Helper()
	start := time.Now()
	for {
		got, err := r.st.GetSession(context.Background(), r.id)
		if err != nil {
			r.t.Fatal(err)
		}
		evs, err := r.st.EventsSince(context.Background(), r.id, time.Time{})
		if err != nil {
			r.t.Fatal(err)
		}
		status, _ := core.ParseStatus(got.State, got.Reason)
		if status == want && (ok == nil || ok(evs)) {
			r.t.Logf("%s after %v", what, time.Since(start).Round(time.Millisecond))
			return got, evs
		}
		if time.Since(start) > stateDeadline {
			r.t.Fatalf("not %s within %v: %q %q, events %d", what, stateDeadline, got.State, got.Reason, len(evs))
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestDispatchToFakeAgentInTmux dispatches a ticket to test/fakeagent in
// Focus's own tmux server, with Focus's hooks in its settings: the session
// shows Working within 10 seconds with the agent's own turn started, its
// pane runs in the new worktree, and the agent got the rendered first
// prompt.
func TestDispatchToFakeAgentInTmux(t *testing.T) {
	r := newTmuxDispatch(t, "prompt\ncommit\n", config.DefaultWorkflow())
	start := time.Now()
	s := r.dispatch("Keep it small.")
	want := config.DefaultWorkflow().Render(config.Ticket{Repo: "acme/demo", Number: 7, Title: "Add the store",
		Body: "Keep sessions in SQLite.", Comments: []config.Comment{{Author: "ana", Body: "Use WAL mode."}}}, "Keep it small.")

	// Working, with the agent's own turn started on the first prompt.
	_, evs := r.waitFor("Working with the agent's turn started", rules.Status{State: rules.Working}, func(evs []store.Event) bool {
		_, ok := agentPrompt(evs)
		return ok
	})
	if prompt, _ := agentPrompt(evs); prompt != want {
		t.Errorf("the agent got the first prompt\n%q\nwant\n%q", prompt, want)
	}

	// The pane runs in the worktree: the agent's commit step, which works
	// in its own folder, lands on the session's branch there, and the
	// developer's checkout is left as it was (SC-006).
	wantDir := filepath.Join(r.home, "worktrees", "demo", "demo", "pr-7")
	if s.WorktreePath != wantDir || s.TmuxTarget != s.ID || s.Branch != "pr-#7" {
		t.Errorf("worktree %q, tmux target %q, branch %q; want %q, %q, pr-#7", s.WorktreePath, s.TmuxTarget, s.Branch, wantDir, s.ID)
	}
	for {
		subject, _ := exec.Command("git", "-C", wantDir, "log", "-1", "--format=%s", "pr-#7").Output()
		if strings.TrimSpace(string(subject)) == "fake agent commit 1" {
			break
		}
		if time.Since(start) > stateDeadline {
			t.Fatalf("the agent's commit is not on pr-#7 in the worktree within %v; its last commit is %q", stateDeadline, subject)
		}
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := os.Stat(filepath.Join(wantDir, "fakeagent.txt")); err != nil {
		t.Errorf("the agent's file is not in the worktree: %v", err)
	}
	if _, err := os.Stat(filepath.Join(r.dev, "fakeagent.txt")); err == nil {
		t.Errorf("the agent wrote to the developer's checkout")
	}
	if status, _ := exec.Command("git", "-C", r.dev, "status", "--porcelain").Output(); len(status) != 0 {
		t.Errorf("the developer's checkout changed: %s", status)
	}
}

// agentPrompt is the prompt of the agent's first turn-started event.
func agentPrompt(evs []store.Event) (string, bool) {
	prompts := agentPrompts(evs)
	if len(prompts) == 0 {
		return "", false
	}
	return prompts[0], true
}

// agentPrompts are the prompts of the agent's turn-started events, in order.
func agentPrompts(evs []store.Event) []string {
	var out []string
	for _, e := range evs {
		if e.Source == store.SourceAgent && e.Kind == "turn-started" {
			var d core.Details
			if err := json.Unmarshal(e.Details, &d); err != nil {
				continue
			}
			out = append(out, d.Message)
		}
	}
	return out
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
