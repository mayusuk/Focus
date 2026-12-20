package main

import (
	"context"
	"crypto/rand"
	"encoding/hex"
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

// TestDispatchToFakeAgentInTmux dispatches a ticket to test/fakeagent in
// Focus's own tmux server, with Focus's hooks in its settings: the session
// shows Working within 10 seconds with the agent's own turn started, its
// pane runs in the new worktree, and the agent got the rendered first
// prompt.
func TestDispatchToFakeAgentInTmux(t *testing.T) {
	integrationOnly(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "focus-home")
	claudeDir := filepath.Join(root, "claude")
	userHome := filepath.Join(root, "home")
	for _, d := range []string{home, claudeDir, userHome} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	scriptFile := filepath.Join(root, "script.txt")
	if err := os.WriteFile(scriptFile, []byte("prompt\ncommit\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The tmux server starts with this environment, and the agent and its
	// hooks inherit it; Dispatch adds FOCUS_SESSION and PATH.
	for _, k := range []string{"TMUX", "TMUX_PANE", SessionEnv, "FAKEAGENT_FOCUS", "FAKEAGENT_SETTINGS",
		"GIT_DIR", "GIT_WORK_TREE", "GIT_INDEX_FILE"} {
		t.Setenv(k, "")
		os.Unsetenv(k)
	}
	for k, v := range map[string]string{
		"HOME":                userHome,
		"CLAUDE_CONFIG_DIR":   claudeDir,
		"FOCUS_HOME":          home,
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
	dev := filepath.Join(root, "dev")
	runGit(t, root, "init", "--quiet", "--bare", "--initial-branch=main", origin)
	runGit(t, root, "clone", "--quiet", origin, dev)
	if err := os.WriteFile(filepath.Join(dev, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, dev, "checkout", "--quiet", "-b", "main")
	runGit(t, dev, "add", ".")
	runGit(t, dev, "commit", "--quiet", "-m", "first")
	runGit(t, dev, "push", "--quiet", "origin", "main")

	var b [6]byte
	_, _ = rand.Read(b[:])
	srv, err := tmux.New("focus-it-"+hex.EncodeToString(b[:]), filepath.Join(root, "tmux.conf"),
		tmux.Settings{Focus: focusBin, DetachWindowMS: 500, DetachKey: config.DefaultDetachKey})
	if err != nil {
		t.Fatal(err)
	}
	tmuxCmd := func(args ...string) (string, error) {
		out, err := exec.Command("tmux", append([]string{"-L", srv.Socket(), "-f", srv.ConfigPath()}, args...)...).CombinedOutput()
		return strings.TrimSpace(string(out)), err
	}

	st, err := store.Open(context.Background(), filepath.Join(home, "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { st.Close() })

	ticket := tracker.Ticket{Repo: "acme/demo", Number: 7, Title: "Add the store", Body: "Keep sessions in SQLite.",
		Comments: []tracker.Comment{{Author: "ana", Body: "Use WAL mode."}}}
	project := config.Project{Name: "demo", Agent: claude.Name, Workflow: config.DefaultWorkflow(),
		Repos: []config.Repo{{Path: dev, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "demo"}}}}
	d := &core.Dispatcher{
		Store:      st,
		Drivers:    core.Drivers{claude.Name: readyFakeAgent{&claude.Driver{Bin: fakeagentBin}}},
		Tracker:    oneTicket{ticket},
		Workspaces: workspace.New(filepath.Join(home, "worktrees")),
		Host:       srv,
		FocusBin:   focusBin,
	}

	var id string
	t.Cleanup(func() {
		if t.Failed() && id != "" {
			if out, err := tmuxCmd("capture-pane", "-p", "-t", "="+id+":", "-S", "-200"); err == nil {
				t.Logf("pane:\n%s", out)
			}
			if b, err := os.ReadFile(filepath.Join(home, "focus.log")); err == nil {
				t.Logf("focus.log:\n%s", b)
			}
		}
		_, _ = tmuxCmd("kill-server")
		time.Sleep(300 * time.Millisecond) // let a last hook finish its log line
	})

	start := time.Now()
	out, err := d.Dispatch(context.Background(), core.DispatchRequest{Project: project, Ticket: ticket.ID(), Note: "Keep it small."})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	s := out.Session
	id = s.ID
	want := config.DefaultWorkflow().Render(config.Ticket{Repo: "acme/demo", Number: 7, Title: "Add the store",
		Body: "Keep sessions in SQLite.", Comments: []config.Comment{{Author: "ana", Body: "Use WAL mode."}}}, "Keep it small.")

	// Working, with the agent's own turn started on the first prompt.
	for {
		got, err := st.GetSession(context.Background(), id)
		if err != nil {
			t.Fatal(err)
		}
		evs, err := st.EventsSince(context.Background(), id, time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		status, _ := core.ParseStatus(got.State, got.Reason)
		prompt, ok := agentPrompt(evs)
		if status == (rules.Status{State: rules.Working}) && ok {
			if prompt != want {
				t.Errorf("the agent got the first prompt\n%q\nwant\n%q", prompt, want)
			}
			t.Logf("Working with the agent's turn started %v after dispatch", time.Since(start).Round(time.Millisecond))
			break
		}
		if time.Since(start) > stateDeadline {
			t.Fatalf("no Working with the agent's turn started within %v: %q %q, events %d", stateDeadline, got.State, got.Reason, len(evs))
		}
		time.Sleep(20 * time.Millisecond)
	}

	// The pane runs in the worktree: the agent's commit step, which works
	// in its own folder, lands on the session's branch there, and the
	// developer's checkout is left as it was (SC-006).
	wantDir := filepath.Join(home, "worktrees", "demo", "demo", "pr-7")
	if s.WorktreePath != wantDir || s.TmuxTarget != id || s.Branch != "pr-#7" {
		t.Errorf("worktree %q, tmux target %q, branch %q; want %q, %q, pr-#7", s.WorktreePath, s.TmuxTarget, s.Branch, wantDir, id)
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
	if _, err := os.Stat(filepath.Join(dev, "fakeagent.txt")); err == nil {
		t.Errorf("the agent wrote to the developer's checkout")
	}
	if status, _ := exec.Command("git", "-C", dev, "status", "--porcelain").Output(); len(status) != 0 {
		t.Errorf("the developer's checkout changed: %s", status)
	}
}

// agentPrompt is the prompt of the agent's first turn-started event.
func agentPrompt(evs []store.Event) (string, bool) {
	for _, e := range evs {
		if e.Source == store.SourceAgent && e.Kind == "turn-started" {
			var d core.Details
			if err := json.Unmarshal(e.Details, &d); err != nil {
				return "", false
			}
			return d.Message, true
		}
	}
	return "", false
}

func runGit(t *testing.T, dir string, args ...string) {
	t.Helper()
	if out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput(); err != nil {
		t.Fatalf("git %s: %v\n%s", strings.Join(args, " "), err, out)
	}
}
