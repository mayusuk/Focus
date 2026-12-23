package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/tui"
)

// endingTable is a process table whose agent can end while the poller reads
// it.
type endingTable struct {
	processTree
	mu    sync.Mutex
	ended bool
}

func (t *endingTable) Process(pid int) (process.Process, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.ended {
		return process.Process{}, process.ErrGone
	}
	return t.processTree.Process(pid)
}

// TestOutsideSessionWhileFocusIsOpen follows one session of another terminal
// through the real hook, poller and focus status: it is in its project soon
// after its first prompt, moves with the config but not with a broken one,
// takes its linked ticket out of the backlog, shows that ticket closed, and is
// gone with its process. Nothing Focus asks of gh writes (FR-006).
func TestOutsideSessionWhileFocusIsOpen(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	t.Setenv(SessionEnv, "")
	a.focusBin = func() (string, error) { return "", os.ErrNotExist } // no tmux server
	a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) { return nil, nil }}
	src := t.TempDir()
	api, web := projectBlock(t, src, "api"), projectBlock(t, src, "web")
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.Config(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(api)

	var mu sync.Mutex
	closed := false
	a.gh = ghcli.RunnerFunc(func(_ context.Context, args []string) (ghcli.Result, error) {
		mu.Lock()
		defer mu.Unlock()
		const issue = `{"number":1,"title":"One","state":%q,"url":"https://github.com/acme/api/issues/1"}`
		switch line := strings.Join(args, " "); {
		case strings.HasPrefix(line, "issue list") && (closed || !strings.Contains(line, "acme/api")):
			return ghcli.Result{Stdout: []byte("[]")}, nil
		case strings.HasPrefix(line, "issue list"):
			return ghcli.Result{Stdout: []byte("[" + fmt.Sprintf(issue, "OPEN") + "]")}, nil
		case strings.HasPrefix(line, "issue view") && closed:
			return ghcli.Result{Stdout: []byte(fmt.Sprintf(issue, "CLOSED"))}, nil
		}
		t.Errorf("gh was run with %v, want only lists, and a view of the closed ticket", args)
		return ghcli.Result{}, fmt.Errorf("unexpected gh %v", args)
	})

	caller := &outsideCaller{t: t, h: &home{t: t, dir: paths.Dir}, agent: "claude", dir: filepath.Join(src, "api"), env: map[string]string{},
		tree: processTree{
			shellPID: {PPID: agentPID, Name: "sh"},
			agentPID: {PPID: 1, Name: "claude", TTY: testTTY, Started: agentStarted},
		}}
	table := &endingTable{processTree: caller.tree}
	a.processes = table

	fake.during = func() {
		st := fake.opts.Store
		ctx := context.Background()
		m, err := tui.New(tui.Options{Views: fake.opts.Views})
		if err != nil {
			t.Fatal(err)
		}
		view := fake.opts.Views[0].(*tui.ProjectsView)
		read := func() { view.Receive(m, view.Start(m)()) }
		poll := fake.opts.Background.(*background)
		if err := poll.Start(ctx); err != nil {
			t.Fatal(err)
		}
		defer poll.Stop()
		read()
		counts := func() core.Totals {
			t.Helper()
			totals, err := core.Counts(ctx, st)
			if err != nil {
				t.Fatal(err)
			}
			return totals
		}
		// sameStatus checks that focus status prints the TUI's totals.
		sameStatus := func(want string) {
			t.Helper()
			code, out, _ := runStatus(t)
			if line := counts().StatusLine(); code != exitOK || out != line+"\n" || line != want {
				t.Errorf("focus status prints %q, the TUI %q; want %q", out, line, want)
			}
		}

		caller.call(caller.recorded("user-prompt-submit.json", nil))
		waitUntil(t, "the session in api", func() bool { return counts().Project("api").Working == 1 })
		sameStatus("Blocked 0 · Review 0")
		caller.call(caller.recorded("stop.json", nil))
		if c := counts(); c.Project("api").Blocked != 1 || c.Other.Sessions != 0 {
			t.Errorf("counts %+v, want one Blocked in api", c)
		}
		sameStatus("Blocked 1 · Review 0")

		write(api + "[[project]\n")
		read()
		write(web)
		read()
		waitUntil(t, "the session in Other sessions", func() bool { return counts().Other.Blocked == 1 })
		sameStatus("Blocked 1 · Review 0")
		write(api + web)
		read()
		waitUntil(t, "the session back in api, with its backlog", func() bool {
			p := counts().Project("api")
			return p.Blocked == 1 && p.Backlog == 1
		})
		write(api + web + "[[project]\n")
		read()

		id := caller.one().AgentSessionID
		if _, err := st.LinkOutside(ctx, "claude", id, "acme/api", 1); err != nil {
			t.Fatal(err)
		}
		if n := counts().Project("api").Backlog; n != 0 {
			t.Errorf("a backlog of %d with its ticket linked, want 0", n)
		}
		mu.Lock()
		closed = true
		mu.Unlock()
		poll.Refresh()
		waitUntil(t, "the linked ticket to show closed", func() bool {
			tk, err := st.Ticket(ctx, "api", "acme/api", 1)
			return err == nil && tk.State == "CLOSED"
		})
		if p := caller.one().Project; p != "api" {
			t.Errorf("a config that doesn't load moved the session to %q", p)
		}

		table.mu.Lock()
		table.ended = true
		table.mu.Unlock()
		waitUntil(t, "the row to go with its process", func() bool { return counts().Blocked == 0 })
		sameStatus("Blocked 0 · Review 0")
	}
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
}

// TestBuildPollerWithABrokenConfig: such a poller moves no outside session.
func TestBuildPollerWithABrokenConfig(t *testing.T) {
	a, paths, st, _ := pollApp(t)
	if p := a.buildPoller(paths, st, a.drivers(nil)); !p.Configured || p.Processes == nil {
		t.Errorf("configured %v, processes %v with no config.toml; want both", p.Configured, p.Processes)
	}
	if err := os.WriteFile(paths.Config(), []byte("[[project]\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := a.buildPoller(paths, st, a.drivers(nil)); p.Configured {
		t.Error("a config that doesn't load counts as one that did")
	}
}
