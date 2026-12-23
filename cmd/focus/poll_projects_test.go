package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/tui"
)

// waitUntil waits for cond, failing after a generous while.
func waitUntil(t *testing.T, what string, cond func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); !cond(); time.Sleep(10 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
	}
}

// projectBlock is a [[project]] called name, on a git checkout under src
// whose origin is acme/<name>, made when there is none yet.
func projectBlock(t *testing.T, src, name string) string {
	t.Helper()
	dir := filepath.Join(src, name)
	if _, err := os.Stat(dir); err != nil {
		for _, args := range [][]string{{"init", "-q", dir}, {"-C", dir, "remote", "add", "origin", "https://github.com/acme/" + name + ".git"}} {
			if out, err := exec.Command("git", args...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
	}
	return fmt.Sprintf("[[project]]\nname = %q\ntracker = { kind = \"github\" }\nrepos = [{ path = %q }]\n", name, dir)
}

// TestPollerFollowsTheConfig: the poller polls the projects of the config
// the Projects view last read, through a stubbed gh. One added while Focus
// runs gets its backlog without a restart, one taken out is asked about no
// more, and a config with an error leaves the last good one's polled.
func TestPollerFollowsTheConfig(t *testing.T) {
	a, fake, paths := tuiApp(t, "")
	a.focusBin = func() (string, error) { return "", os.ErrNotExist } // no tmux server
	a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) { return nil, nil }}
	var mu sync.Mutex
	listed := map[string]int{}
	a.gh = ghcli.RunnerFunc(func(_ context.Context, args []string) (ghcli.Result, error) {
		i := slices.Index(args, "--repo")
		if len(args) < 2 || args[0] != "issue" || args[1] != "list" || i < 0 {
			return ghcli.Result{}, fmt.Errorf("unexpected gh %v", args)
		}
		repo := args[i+1]
		mu.Lock()
		defer mu.Unlock()
		listed[repo]++
		return ghcli.Result{Stdout: []byte(`[{"number":1,"title":"One","state":"OPEN","url":"https://github.com/` + repo + `/issues/1"}]`)}, nil
	})
	count := func(repo string) int {
		mu.Lock()
		defer mu.Unlock()
		return listed[repo]
	}
	src := t.TempDir()
	write := func(text string) {
		t.Helper()
		if err := os.MkdirAll(paths.Dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.Config(), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	api, web := projectBlock(t, src, "api"), projectBlock(t, src, "web")

	write(api)
	fake.during = func() {
		m, err := tui.New(tui.Options{Views: fake.opts.Views})
		if err != nil {
			t.Fatal(err)
		}
		view := fake.opts.Views[0].(*tui.ProjectsView)
		// read has the Projects view read the config, as it does at the start
		// and when the editor exits.
		read := func() { view.Receive(m, view.Start(m)()) }
		backlog := func(name string) int {
			totals, err := core.Counts(context.Background(), fake.opts.Store)
			if err != nil {
				t.Fatal(err)
			}
			return totals.Project(name).Backlog
		}
		poll := fake.opts.Background.(*background)
		if err := poll.Start(context.Background()); err != nil {
			t.Fatal(err)
		}
		defer poll.Stop()
		read()
		waitUntil(t, "api's backlog", func() bool { return backlog("api") == 1 })
		if n := count("acme/api"); n != 1 {
			t.Errorf("api was listed %d times at the start, want once: the view read the config the poller has", n)
		}

		write(api + web)
		read()
		waitUntil(t, "the added project's backlog", func() bool { return backlog("web") == 1 })

		write(web)
		read()
		waitUntil(t, "a pass without api", func() bool { return count("acme/web") == 2 })
		before := count("acme/api")

		write(web + "[[project]\n")
		read()
		poll.Refresh()
		waitUntil(t, "web to stay polled", func() bool { return count("acme/web") == 3 })
		if n := count("acme/api"); n != before {
			t.Errorf("api was listed %d times after it was taken out", n-before)
		}
	}
	if code := a.run(nil); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
}

// TestPollerTakesProjectsWhileItIsBuilt: projects the Projects view reads
// before the poller is built still reach it.
func TestPollerTakesProjectsWhileItIsBuilt(t *testing.T) {
	a, paths, st, calls := pollApp(t)
	b := a.newPoller(paths, st, a.drivers(nil))
	build, release := b.build, make(chan struct{})
	b.build = func() (*core.Poller, error) {
		<-release
		return build()
	}
	if err := b.Start(context.Background()); err != nil {
		t.Fatal(err)
	}
	defer b.Stop()
	b.SetProjects([]config.Project{{Name: "web", Tracker: config.Tracker{Kind: config.TrackerGitHub},
		Repos: []config.Repo{{GitHub: config.GitHubRepo{Owner: "acme", Name: "web"}}}}})
	close(release)
	waitUntil(t, "gh to be asked about web", func() bool { return calls.Load() > 0 })
}
