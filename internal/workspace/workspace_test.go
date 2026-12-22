package workspace

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
)

func TestBranchName(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(f *fixture)
		want  string
	}{
		{"free", func(*fixture) {}, "pr-#42"},
		{"taken locally", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
		}, "pr-#42-2"},
		{"taken only on the remote", func(f *fixture) {
			f.pushOther("pr-#42", "a.txt", "a\n")
		}, "pr-#42-2"},
		{"the first two taken, one locally and one on the remote", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			f.pushOther("pr-#42-2", "a.txt", "a\n")
		}, "pr-#42-3"},
		{"a gap is not filled past a taken name", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			runGit(f.t, f.dev, "branch", "pr-#42-3")
		}, "pr-#42-2"},
		{"only a remote-tracking ref left after the remote branch was deleted", func(f *fixture) {
			f.pushOther("pr-#42", "a.txt", "a\n")
			runGit(f.t, f.dev, "fetch", "--quiet", "origin")
			runGit(f.t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
		}, "pr-#42-2"},
		{"a branch under pr-#42/ takes pr-#42", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42/spike")
		}, "pr-#42-2"},
		{"a branch under pr-#42/ only on the remote takes pr-#42", func(f *fixture) {
			f.pushOther("pr-#42/spike", "a.txt", "a\n")
		}, "pr-#42-2"},
		{"a branch under pr-#42-2/ takes pr-#42-2", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			runGit(f.t, f.dev, "branch", "pr-#42-2/spike")
		}, "pr-#42-3"},
		{"a branch under pr-#42-2/ only on the remote takes pr-#42-2", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			f.pushOther("pr-#42-2/spike", "a.txt", "a\n")
		}, "pr-#42-3"},
		{"only a remote-tracking ref under pr-#42-2/ left", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			f.pushOther("pr-#42-2/spike", "a.txt", "a\n")
			runGit(f.t, f.dev, "fetch", "--quiet", "origin")
			runGit(f.t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42-2/spike")
		}, "pr-#42-3"},
		{"another issue's branches don't count", func(f *fixture) {
			runGit(f.t, f.dev, "branch", "pr-#4")
			runGit(f.t, f.dev, "branch", "pr-#420")
			runGit(f.t, f.dev, "branch", "pr-#422/spike")
			f.pushOther("pr-#421", "a.txt", "a\n")
			f.pushOther("pr-#423/spike", "b.txt", "b\n")
		}, "pr-#42"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "main")
			tt.setup(f)
			got, err := f.g.BranchName(f.repo, 42)
			if err != nil {
				t.Fatal(err)
			}
			if got != tt.want {
				t.Errorf("BranchName = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestBranchNameRemoteOnlyIsNotFetched(t *testing.T) {
	t.Parallel()
	// The remote's branch must be found by asking origin, not from refs the
	// developer happens to have fetched.
	f := newFixture(t, "main")
	f.pushOther("pr-#42", "a.txt", "a\n")
	if out := runGit(t, f.dev, "for-each-ref", "refs/remotes/origin/pr-#42"); out != "" {
		t.Fatalf("the checkout already knows the remote branch: %s", out)
	}
	if got, err := f.g.BranchName(f.repo, 42); err != nil || got != "pr-#42-2" {
		t.Errorf("BranchName = %q, %v; want pr-#42-2", got, err)
	}
}

func TestBranchNameNoOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "remote", "remove", "origin")
	runGit(t, f.dev, "branch", "pr-#7")
	if got, err := f.g.BranchName(f.repo, 7); err != nil || got != "pr-#7-2" {
		t.Errorf("BranchName = %q, %v; want pr-#7-2", got, err)
	}
}

func TestBranchNameUnreachableOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "branch", "pr-#42")
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	got, err := f.g.BranchName(f.repo, 42)
	if !errors.Is(err, ErrStale) {
		t.Errorf("err = %v, want ErrStale", err)
	}
	if got != "pr-#42-2" {
		t.Errorf("BranchName = %q, want pr-#42-2 from the local refs", got)
	}
}

func TestBranchNameRejectsBadIssue(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	for _, n := range []int{0, -3} {
		if _, err := f.g.BranchName(f.repo, n); err == nil {
			t.Errorf("BranchName(%d) gave no error", n)
		}
	}
}

func TestCreateStartsFromOriginBase(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"main", "master"} {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, base)
			// The base moves on at origin; the developer hasn't fetched.
			tip := f.pushOther(base, "new.txt", "new\n")
			w := f.create("pr-#42")

			if want := filepath.Join(f.root, "Demo-project", "api", "pr-42"); w.Path != want {
				t.Errorf("Path = %q, want %q", w.Path, want)
			}
			if w.Start != "origin/"+base {
				t.Errorf("Start = %q, want origin/%s", w.Start, base)
			}
			if got := runGit(t, w.Path, "rev-parse", "HEAD"); got != tip {
				t.Errorf("worktree HEAD = %s, want origin/%s's tip %s", got, base, tip)
			}
			if got := runGit(t, w.Path, "symbolic-ref", "--short", "HEAD"); got != "pr-#42" {
				t.Errorf("worktree branch = %q, want pr-#42", got)
			}
			if _, err := os.Stat(filepath.Join(w.Path, "new.txt")); err != nil {
				t.Errorf("the worktree lacks origin's new file: %v", err)
			}
			// No upstream, so the base branch is never taken for the push.
			if out, err := f.g.run(w.Path, 0, "config", "--get", "branch.pr-#42.merge"); err == nil {
				t.Errorf("the branch has an upstream: %s", out)
			}
		})
	}
}

func TestCreateLeavesTheCheckoutAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "checkout", "--quiet", "-b", "my-feature")
	writeFile(t, filepath.Join(f.dev, "README.md"), "# Demo, edited\n") // unstaged
	writeFile(t, filepath.Join(f.dev, "staged.go"), "package main\n")
	runGit(t, f.dev, "add", "staged.go")                         // staged
	writeFile(t, filepath.Join(f.dev, "notes.txt"), "mine\n")    // untracked
	writeFile(t, filepath.Join(f.dev, "debug.log"), "ignored\n") // ignored
	f.pushOther("main", "new.txt", "new\n")
	before := snapshot(t, f.dev)

	w := f.create("pr-#42")
	writeFile(t, filepath.Join(w.Path, "agent.go"), "package main\n")
	runGit(t, w.Path, "add", ".")
	runGit(t, w.Path, "commit", "--quiet", "-m", "agent work")

	if after := snapshot(t, f.dev); after != before {
		t.Errorf("the developer's checkout changed.\nbefore:\n%s\n\nafter:\n%s", before, after)
	}
	if inside(w.Path, f.dev) {
		t.Errorf("the worktree %s is inside the checkout %s", w.Path, f.dev)
	}
}

func TestCreateWithoutOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "remote", "remove", "origin")
	writeFile(t, filepath.Join(f.dev, "local.txt"), "local\n")
	runGit(t, f.dev, "add", ".")
	runGit(t, f.dev, "commit", "--quiet", "-m", "local only")
	w := f.create("pr-#1")
	if w.Start != "main" {
		t.Errorf("Start = %q, want the local main", w.Start)
	}
	if got, want := runGit(t, w.Path, "rev-parse", "HEAD"), runGit(t, f.dev, "rev-parse", "main"); got != want {
		t.Errorf("worktree HEAD = %s, want local main %s", got, want)
	}
}

func TestCreateWhenTheFetchFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	known := runGit(t, f.dev, "rev-parse", "origin/main")
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	w, err := f.g.Create(f.repo, "pr-#42")
	if err != nil {
		t.Fatal(err)
	}
	if len(w.Warnings) != 1 || !strings.Contains(w.Warnings[0], "could not fetch main") {
		t.Errorf("Warnings = %q, want one about the fetch", w.Warnings)
	}
	if got := runGit(t, w.Path, "rev-parse", "HEAD"); got != known {
		t.Errorf("worktree HEAD = %s, want the last fetched origin/main %s", got, known)
	}
}

func TestCreateFromASingleBranchClone(t *testing.T) {
	t.Parallel()
	// A single-branch clone's fetch refspec leaves other branches out; the
	// explicit destination still updates origin/<base>.
	f := newFixture(t, "main")
	tip := f.pushOther("release", "r.txt", "r\n")
	dir := filepath.Join(t.TempDir(), "single")
	runGit(t, filepath.Dir(dir), "clone", "--quiet", "--single-branch", "--branch", "main", f.origin, dir)
	repo := Repo{Project: "p", Name: "api", Path: dir, Base: "release"}
	w, err := f.g.Create(repo, "pr-#3")
	if err != nil || len(w.Warnings) > 0 {
		t.Fatalf("Create: %v, warnings %q", err, w.Warnings)
	}
	if got := runGit(t, w.Path, "rev-parse", "HEAD"); got != tip {
		t.Errorf("worktree HEAD = %s, want origin/release %s", got, tip)
	}
}

func TestCreateRefuses(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		setup  func(f *fixture) (Repo, string)
		errHas string
	}{
		{"a branch that exists", func(f *fixture) (Repo, string) {
			runGit(f.t, f.dev, "branch", "pr-#42")
			return f.repo, "pr-#42"
		}, "already exists"},
		{"a worktree folder that exists", func(f *fixture) (Repo, string) {
			writeFile(f.t, filepath.Join(f.root, "Demo-project", "api", "pr-42", "x"), "x")
			return f.repo, "pr-#42"
		}, "already exists"},
		{"a bad branch name", func(f *fixture) (Repo, string) {
			return f.repo, "pr #42..x"
		}, "not a branch name"},
		{"a base that doesn't exist", func(f *fixture) (Repo, string) {
			r := f.repo
			r.Base = "develop"
			return r, "pr-#42"
		}, "base branch"},
		{"a worktrees folder inside the checkout", func(f *fixture) (Repo, string) {
			f.g.Root = filepath.Join(f.dev, ".focus", "worktrees")
			return f.repo, "pr-#42"
		}, "inside the checkout"},
		{"a relative worktrees folder", func(f *fixture) (Repo, string) {
			f.g.Root = "worktrees"
			return f.repo, "pr-#42"
		}, "not an absolute path"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "main")
			repo, branch := tt.setup(f)
			before := snapshot(t, f.dev)
			_, err := f.g.Create(repo, branch)
			if err == nil || !strings.Contains(err.Error(), tt.errHas) {
				t.Fatalf("err = %v, want one containing %q", err, tt.errHas)
			}
			if after := snapshot(t, f.dev); after != before {
				t.Errorf("the checkout changed:\n%s\n\nwas:\n%s", after, before)
			}
			if out := runGit(t, f.dev, "worktree", "list", "--porcelain"); strings.Count(out, "worktree ") != 1 {
				t.Errorf("a worktree was added:\n%s", out)
			}
		})
	}
}

func TestSafeName(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"pr-#42":       "pr-42",
		"pr-#42-2":     "pr-42-2",
		"Demo project": "Demo-project",
		"a/b\\c":       "a-b-c",
		"api.v2_x":     "api.v2_x",
		"":             "_",
		".":            "_",
		"..":           "_",
		"#":            "_",
		"naïve":        "na-ve",
	} {
		if got := safeName(in); got != want {
			t.Errorf("safeName(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRepoFrom(t *testing.T) {
	t.Parallel()
	p := config.Project{Name: "Shop"}
	r := config.Repo{Path: "/code/shop-api", Base: "master", GitHub: config.GitHubRepo{Owner: "acme", Name: "api"}}
	if got, want := RepoFrom(p, r), (Repo{Project: "Shop", Name: "api", Path: "/code/shop-api", Base: "master"}); got != want {
		t.Errorf("RepoFrom = %+v, want %+v", got, want)
	}
	r.GitHub = config.GitHubRepo{}
	if got := RepoFrom(p, r).Name; got != "shop-api" {
		t.Errorf("Name without GitHub = %q, want the folder's name", got)
	}
}

// TestInside covers a path in, under, beside and above a folder, one that
// doesn't exist yet, a link, and a folder named in other letter case, which
// is the same folder only on a case-insensitive file system.
func TestInside(t *testing.T) {
	t.Parallel()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	app := filepath.Join(root, "Code", "app")
	if err := os.MkdirAll(filepath.Join(app, ".focus"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root, "Code", "other"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(app, filepath.Join(root, "link")); err != nil {
		t.Fatal(err)
	}
	_, err = os.Stat(filepath.Join(root, "code", "APP"))
	caseless := err == nil
	for _, tc := range []struct {
		name, path, dir string
		want            bool
	}{
		{"the folder itself", app, app, true},
		{"a new folder under it", filepath.Join(app, ".focus", "worktrees", "p", "r", "pr-1"), app, true},
		{"a sibling", filepath.Join(root, "Code", "other", "x"), app, false},
		{"a sibling whose name starts the same", filepath.Join(root, "Code", "app2", "x"), app, false},
		{"its parent", filepath.Join(root, "Code"), app, false},
		{"under it through a link", filepath.Join(root, "link", ".focus", "x"), app, true},
		{"the folder named in other case", filepath.Join(root, "code", "APP", ".focus", "x"), app, caseless},
		{"under it, named in other case", filepath.Join(app, ".focus", "x"), filepath.Join(root, "code", "App"), caseless},
		{"a folder that doesn't exist", filepath.Join(app, "x"), filepath.Join(root, "missing"), false},
	} {
		if got := inside(tc.path, tc.dir); got != tc.want {
			t.Errorf("%s: inside(%s, %s) = %v, want %v (case-insensitive file system: %v)", tc.name, tc.path, tc.dir, got, tc.want, caseless)
		}
	}
}

func TestBranchNamePassesOverUsedNames(t *testing.T) {
	f := newFixture(t, "main")
	got, err := f.g.BranchName(f.repo, 42, "pr-#42", "pr-#42-3", "pr-#42-2/spike", "pr-#4")
	if err != nil || got != "pr-#42-4" {
		t.Errorf("BranchName = %q, %v; want pr-#42-4", got, err)
	}
}
