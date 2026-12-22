package main

import (
	"context"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/store"
)

// scriptedHost gives the fake agent in each repo's worktree a script of its
// own, by the repo's folder under worktrees/.
type scriptedHost struct {
	host.SessionHost
	scripts map[string]string
}

func (h scriptedHost) Start(id, dir string, argv []string, env map[string]string) (host.Target, error) {
	env = maps.Clone(env)
	env["FAKEAGENT_SCRIPT"] = h.scripts[filepath.Base(filepath.Dir(dir))]
	return h.SessionHost.Start(id, dir, argv, env)
}

// TestDispatchIntoTwoReposInTmux: one ticket goes into two repos in Focus's
// own tmux server. The agent in one pushes and ends Ready for review, the one
// in the other asks and ends Blocked, and neither checkout changes (US10.1).
func TestDispatchIntoTwoReposInTmux(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush // needs no gh
	r := newTmuxDispatch(t, "prompt\n", wf)

	root := filepath.Dir(r.home)
	origin, web := filepath.Join(root, "web.git"), filepath.Join(root, "web")
	runGit(t, root, "clone", "--quiet", "--bare", filepath.Join(root, "origin.git"), origin)
	runGit(t, root, "clone", "--quiet", origin, web)
	r.project.Repos = append(r.project.Repos,
		config.Repo{Path: web, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "web"}})

	scripts := map[string]string{}
	for repo, script := range map[string]string{
		"demo": "prompt\ncommit\npush\nask Pushed it.\nwait\n",
		"web":  "prompt\nask Which endpoint?\nwait\n",
	} {
		scripts[repo] = filepath.Join(root, repo+"-script.txt")
		if err := os.WriteFile(scripts[repo], []byte(script), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r.d.Host = scriptedHost{r.d.Host, scripts}

	out, err := r.d.Dispatch(context.Background(), core.DispatchRequest{Project: r.project, Ticket: r.ticket.ID(), Repos: r.project.Repos})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	if len(out.Repos) != 2 || out.GroupID == "" {
		t.Fatalf("result %+v, want a group of two", out)
	}
	for i, want := range []struct{ repo, dir, what string }{{"acme/demo", r.dev, "Ready for review"}, {"acme/web", web, "Blocked: question"}} {
		r.id = out.Repos[i].Session.ID
		status := itReady
		if i == 1 {
			status = itQuestion
		}
		s, _ := r.waitFor(want.repo+" "+want.what, status, func(evs []store.Event) bool {
			p, ok := agentPrompt(evs)
			return ok && strings.Contains(p, "This session works in "+want.repo+":")
		})
		if s.Repo != want.repo || s.GroupID != out.GroupID || s.Branch != "pr-#7" {
			t.Errorf("session %+v, want one in %s on pr-#7 in group %s", s, want.repo, out.GroupID)
		}
		if status, err := exec.Command("git", "-C", want.dir, "status", "--porcelain").CombinedOutput(); err != nil || len(status) != 0 {
			t.Errorf("the checkout of %s changed: %v %s", want.repo, err, status)
		}
	}
}
