package main

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// noPRs is a code host where no branch has a pull request.
type noPRs struct{ codehost.CodeHost }

func (noPRs) PRForBranch(context.Context, config.GitHubRepo, string) (*codehost.PullRequest, error) {
	return nil, nil
}

// resumeInTmux runs test as the fake Claude Code and as the fake Codex, each
// dispatched in Focus's own tmux server with script.
func resumeInTmux(t *testing.T, script string, test func(t *testing.T, r *tmuxDispatch)) {
	for _, name := range []string{claude.Name, codex.Name} {
		t.Run(name, func(t *testing.T) {
			wf := config.DefaultWorkflow()
			wf.Finish = config.FinishPush // needs no gh
			r := newTmuxDispatch(t, script, wf)
			if name == codex.Name {
				root := filepath.Dir(r.home)
				for _, kv := range codexEnv(t, root) {
					k, v, _ := strings.Cut(kv, "=")
					t.Setenv(k, v)
				}
				r.d.Drivers[codex.Name] = readyFakeCodex{fakeAgentDrivers(t, root)[codex.Name].(*codex.Driver)}
				r.project.Agent = codex.Name
			}
			r.dispatch("")
			test(t, r)
		})
	}
}

// resume resumes the session, whose agent then runs script.
func (r *tmuxDispatch) resume(script, prompt string) store.Session {
	r.t.Helper()
	if err := os.WriteFile(os.Getenv("FAKEAGENT_SCRIPT"), []byte(script), 0o644); err != nil {
		r.t.Fatal(err)
	}
	before, err := r.st.GetSession(context.Background(), r.id)
	if err != nil {
		r.t.Fatal(err)
	}
	s, err := r.d.Resume(context.Background(), r.id, core.ResumeOptions{Prompt: prompt})
	if err != nil {
		r.t.Fatalf("Resume: %v", err)
	}
	if s.ID != before.ID || s.WorktreePath != before.WorktreePath || s.AgentSessionID != before.AgentSessionID {
		r.t.Errorf("resumed as %s in %s with agent session %q; was %s in %s with %q",
			s.ID, s.WorktreePath, s.AgentSessionID, before.ID, before.WorktreePath, before.AgentSessionID)
	}
	return s
}

// TestResumeAfterACrashInTmux: the agent crashes, its dead pane is replaced
// by the resumed agent's, and that agent's question shows (US13.1).
func TestResumeAfterACrashInTmux(t *testing.T) {
	resumeInTmux(t, "prompt\ncrash 3\n", func(t *testing.T, r *tmuxDispatch) {
		r.waitFor("Failed", rules.Status{State: rules.Failed}, nil)
		s := r.resume("ask Which database should I use?\nwait\n", "")
		r.waitPane("fake agent: resumed session " + s.AgentSessionID)
		got, _ := r.waitFor("Blocked: question", itQuestion, nil)
		if w, _ := core.ReadWaiting(got.Waiting); w.Question != "Which database should I use?" {
			t.Errorf("waits on %+v", w)
		}
	})
}

// TestResumeAfterAStopInTmux: a stopped session resumes on a prompt, which
// reaches the agent whole.
func TestResumeAfterAStopInTmux(t *testing.T) {
	resumeInTmux(t, "prompt\nask Which database should I use?\nwait\n", func(t *testing.T, r *tmuxDispatch) {
		r.waitFor("Blocked: question", itQuestion, nil)
		if _, err := r.d.Stop(context.Background(), r.id); err != nil {
			t.Fatalf("Stop: %v", err)
		}
		r.waitFor("Stopped", rules.Status{State: rules.Stopped}, nil)

		const prompt = "- Use SQLite.\n- In WAL mode."
		if s := r.resume("prompt\nwait\n", prompt); s.Stopped || s.State != "working" {
			t.Errorf("Resume returned stopped=%v %q, want Working at once", s.Stopped, s.State)
		}
		r.waitFor("Working on the prompt", itWorking, func(evs []store.Event) bool {
			return slices.Contains(agentPrompts(evs), prompt)
		})
	})
}

// TestResumeAfterARestartInTmux: the tmux server goes, as when the Mac
// restarts. The start-up check shows the session Stopped, and it resumes on
// a new server.
func TestResumeAfterARestartInTmux(t *testing.T) {
	resumeInTmux(t, "prompt\nask Which database should I use?\nwait\n", func(t *testing.T, r *tmuxDispatch) {
		r.waitFor("Blocked: question", itQuestion, nil)
		if out, err := r.tmux("kill-server"); err != nil {
			t.Fatalf("kill-server: %v: %s", err, out)
		}

		p := &core.Poller{Store: r.st, Drivers: r.d.Drivers, Host: noPRs{}, Panes: tmuxPanes{r.d.Host.(*tmux.Server)}}
		if err := p.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer p.Stop()
		r.waitFor("Stopped", rules.Status{State: rules.Stopped}, nil)

		s := r.resume("prompt\nwait\n", "go on")
		r.waitPane("fake agent: resumed session " + s.AgentSessionID)
		r.waitFor("Working on the prompt", itWorking, func(evs []store.Event) bool {
			return slices.Contains(agentPrompts(evs), "go on")
		})
	})
}
