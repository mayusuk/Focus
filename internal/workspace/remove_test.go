package workspace

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
)

// newRemoveFixture is newFixture with a developer at work: on a branch of
// their own, with changed, staged, untracked and ignored files, a worktree of
// their own beside the checkout, and another whose folder isn't there, as on
// a disk that isn't mounted. When the test ends, all of that must be as it
// was (SC-006).
func newRemoveFixture(t *testing.T) *fixture {
	t.Helper()
	f := fixtureIn(t, "main", fromTemplate(t, "remove", func(dir string) {
		buildRepos(t, "main", dir)
		f := fixtureIn(t, "main", dir)
		runGit(t, f.dev, "checkout", "--quiet", "-b", "my-feature")
		writeFile(t, filepath.Join(f.dev, "README.md"), "# Demo, edited\n")
		writeFile(t, filepath.Join(f.dev, "staged.go"), "package main\n")
		runGit(t, f.dev, "add", "staged.go")
		writeFile(t, filepath.Join(f.dev, "notes.txt"), "mine\n")
		writeFile(t, filepath.Join(f.dev, "debug.log"), "ignored\n")
		runGit(t, f.dev, "worktree", "add", "--quiet", "-b", "mine", f.mine())
		unmounted := filepath.Join(dir, "unmounted")
		runGit(t, f.dev, "worktree", "add", "--quiet", "-b", "away", unmounted)
		if err := os.RemoveAll(unmounted); err != nil {
			t.Fatal(err)
		}
		writeFile(t, filepath.Join(f.mine(), "wip.txt"), "wip\n")
	}))

	dev, mine, own := snapshot(t, f.dev), snapshot(t, f.mine()), f.ownWorktrees()
	t.Cleanup(func() {
		if after := snapshot(t, f.dev); after != dev {
			t.Errorf("the developer's checkout changed.\nbefore:\n%s\n\nafter:\n%s", dev, after)
		}
		if after := snapshot(t, f.mine()); after != mine {
			t.Errorf("the developer's worktree changed.\nbefore:\n%s\n\nafter:\n%s", mine, after)
		}
		if after := f.ownWorktrees(); after != own {
			t.Errorf("the developer's worktrees changed.\nbefore:\n%s\n\nafter:\n%s", own, after)
		}
	})
	return f
}

// mine is the developer's own worktree, outside Root.
func (f *fixture) mine() string { return filepath.Join(filepath.Dir(f.dev), "mine") }

// addFork gives the developer's repository a second remote, "fork", which is
// empty, and returns its path.
func (f *fixture) addFork() string {
	f.t.Helper()
	fork := filepath.Join(filepath.Dir(f.dev), "fork.git")
	runGit(f.t, filepath.Dir(f.dev), "init", "--quiet", "--bare", "--initial-branch=main", fork)
	runGit(f.t, f.dev, "remote", "add", "fork", fork)
	return fork
}

// ownWorktrees is git's list of worktrees without those under Root and the
// ones a test adds for itself, whose folders start with "test-".
func (f *fixture) ownWorktrees() string {
	f.t.Helper()
	var own []string
	for _, e := range strings.Split(runGit(f.t, f.dev, "worktree", "list", "--porcelain"), "\n\n") {
		if !strings.Contains(e, "/focus-home/worktrees/") && !strings.Contains(e, "/test-") {
			own = append(own, e)
		}
	}
	return strings.Join(own, "\n\n")
}

// state is every ref, git's list of worktrees, and the worktree's own files,
// index and HEAD.
func (f *fixture) state(w Worktree) string {
	f.t.Helper()
	s := runGit(f.t, f.dev, "for-each-ref") + "\n" + runGit(f.t, f.dev, "worktree", "list", "--porcelain") + "\n" +
		runGit(f.t, f.dev, "config", "--local", "--list")
	if exists(filepath.Join(w.Path, ".git")) {
		s += "\n" + snapshot(f.t, w.Path) + "\n" + runGit(f.t, w.Path, "ls-files", "--stage", "-v")
	}
	return s
}

func (f *fixture) check(w Worktree, mergedHead string) RemovalCheck {
	f.t.Helper()
	c, err := f.g.CheckRemoval(w, mergedHead)
	if err != nil {
		f.t.Fatalf("CheckRemoval: %v", err)
	}
	return c
}

func (f *fixture) hasBranch(name string) bool {
	f.t.Helper()
	return runGit(f.t, f.dev, "for-each-ref", "refs/heads/"+name) != ""
}

// wantGone fails unless the worktree's folder and entry are gone, and the
// branch is or isn't there.
func (f *fixture) wantGone(w Worktree, branchStays bool) {
	f.t.Helper()
	if exists(w.Path) {
		f.t.Errorf("the worktree %s is still there", w.Path)
	}
	if list := runGit(f.t, f.dev, "worktree", "list", "--porcelain"); strings.Contains(list, w.Path+"\n") {
		f.t.Errorf("git still lists the worktree:\n%s", list)
	}
	if got := f.hasBranch(w.Branch); got != branchStays {
		f.t.Errorf("the branch exists: %v, want %v", got, branchStays)
	}
}

// tryGit runs a git that may fail, such as a merge with a conflict.
func tryGit(dir string, args ...string) {
	_ = exec.Command("git", append([]string{"-C", dir}, args...)...).Run()
}

// conflict gives the worktree's branch and a branch "side" different changes
// to the same line of README.md.
func conflict(t *testing.T, w Worktree) {
	t.Helper()
	runGit(t, w.Path, "checkout", "--quiet", "-b", "side")
	commit(t, w.Path, "README.md", "# Side\n")
	runGit(t, w.Path, "checkout", "--quiet", w.Branch)
	commit(t, w.Path, "README.md", "# Session\n")
}

func TestRemoveRefusesUncommittedWork(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, w Worktree)
		files []string // want Uncommitted; nil when the case is about something else
		op    string
		loose int
	}{
		{name: "modified", setup: func(t *testing.T, w Worktree) {
			writeFile(t, filepath.Join(w.Path, "README.md"), "# Edited\n")
		}, files: []string{"README.md"}},
		{name: "staged", setup: func(t *testing.T, w Worktree) {
			writeFile(t, filepath.Join(w.Path, "new.go"), "package main\n")
			runGit(t, w.Path, "add", "new.go")
		}, files: []string{"new.go"}},
		{name: "a staged rename", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "mv", "main.go", "cmd.go")
		}, files: []string{"cmd.go", "main.go"}},
		{name: "untracked", setup: func(t *testing.T, w Worktree) {
			writeFile(t, filepath.Join(w.Path, "docs", "a b.txt"), "x\n")
			writeFile(t, filepath.Join(w.Path, "docs", "ü.txt"), "x\n")
		}, files: []string{"docs/a b.txt", "docs/ü.txt"}},
		{name: "untracked, with status.showUntrackedFiles=no", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "config", "status.showUntrackedFiles", "no")
			writeFile(t, filepath.Join(w.Path, "new.txt"), "x\n")
		}, files: []string{"new.txt"}},
		{name: "deleted", setup: func(t *testing.T, w Worktree) {
			if err := os.Remove(filepath.Join(w.Path, "main.go")); err != nil {
				t.Fatal(err)
			}
		}, files: []string{"main.go"}},
		{name: "modified, but marked assume-unchanged", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "update-index", "--assume-unchanged", "README.md")
			writeFile(t, filepath.Join(w.Path, "README.md"), "# Edited in secret\n")
		}, files: []string{"README.md"}},
		{name: "modified, but marked skip-worktree", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "update-index", "--skip-worktree", "README.md")
			writeFile(t, filepath.Join(w.Path, "README.md"), "# Edited in secret\n")
		}, files: []string{"README.md"}},
		{name: "a repository of its own", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "init", "--quiet", "nested")
			commit(t, filepath.Join(w.Path, "nested"), "x.txt", "x\n")
		}, files: []string{"nested/"}},
		{name: "a commit on a detached HEAD", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "checkout", "--quiet", "--detach")
			commit(t, w.Path, "loose.txt", "x\n")
		}, loose: 1},
		{name: "a merge", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			tryGit(w.Path, "merge", "side")
		}, op: "merge"},
		{name: "a merge with nothing left to commit but itself", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			tryGit(w.Path, "merge", "side")
			runGit(t, w.Path, "checkout", "--quiet", "--ours", "README.md")
			runGit(t, w.Path, "add", "README.md")
		}, op: "merge"},
		{name: "a rebase", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			tryGit(w.Path, "rebase", "side")
		}, op: "rebase"},
		{name: "a rebase with the apply backend", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			tryGit(w.Path, "rebase", "--apply", "side")
		}, op: "rebase"},
		{name: "a cherry-pick", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			tryGit(w.Path, "cherry-pick", "side")
		}, op: "cherry-pick"},
		{name: "a cherry-pick between two commits", setup: func(t *testing.T, w Worktree) {
			conflict(t, w)
			runGit(t, w.Path, "checkout", "--quiet", "side")
			commit(t, w.Path, "more.txt", "x\n")
			runGit(t, w.Path, "checkout", "--quiet", w.Branch)
			tryGit(w.Path, "cherry-pick", "side~1", "side")
			writeFile(t, filepath.Join(w.Path, "README.md"), "# Both\n")
			runGit(t, w.Path, "add", "README.md")
			runGit(t, w.Path, "commit", "--quiet", "-m", "resolved")
		}, op: "cherry-pick"},
		{name: "a revert", setup: func(t *testing.T, w Worktree) {
			commit(t, w.Path, "README.md", "# One\n")
			commit(t, w.Path, "README.md", "# Two\n")
			tryGit(w.Path, "revert", "--no-edit", "HEAD~1")
		}, op: "revert"},
		{name: "a bisect", setup: func(t *testing.T, w Worktree) {
			runGit(t, w.Path, "bisect", "start")
		}, op: "bisect"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			tt.setup(t, w)
			before := f.state(w)

			for _, withBranch := range []bool{true, false} {
				done, err := f.g.Remove(w, withBranch, RemoveOptions{LoseCommit: runGit(t, f.dev, "rev-parse", "refs/heads/pr-#42")})
				var ue *UncommittedError
				if !errors.As(err, &ue) {
					t.Fatalf("Remove(%v) = %+v, %v; want an UncommittedError", withBranch, done, err)
				}
				if done.Worktree || done.Branch {
					t.Errorf("Remove(%v) refused, but says it removed %+v", withBranch, done)
				}
				c := ue.Check
				if tt.files != nil && !slices.Equal(c.Uncommitted, tt.files) {
					t.Errorf("Uncommitted = %q, want %q", c.Uncommitted, tt.files)
				}
				if tt.op != "" && !slices.Equal(c.InProgress, []string{tt.op}) {
					t.Errorf("InProgress = %q, want %q", c.InProgress, tt.op)
				}
				if tt.op == "" && len(c.InProgress) > 0 {
					t.Errorf("InProgress = %q, want nothing", c.InProgress)
				}
				if tt.loose != 0 && c.DetachedCommits != tt.loose {
					t.Errorf("DetachedCommits = %d, want %d", c.DetachedCommits, tt.loose)
				}
			}
			if after := f.state(w); after != before {
				t.Errorf("a refused Remove changed something.\nbefore:\n%s\n\nafter:\n%s", before, after)
			}
		})
	}
}

// sameSecondEdit commits README.md in the worktree, runs mark, and then
// changes the file to other text of the same size, with the times it and the
// index had. Only git's rule for a file as new as its index can tell that it
// changed.
func sameSecondEdit(t *testing.T, w Worktree, mark func()) {
	t.Helper()
	readme := filepath.Join(w.Path, "README.md")
	index := filepath.Join(runGit(t, w.Path, "rev-parse", "--absolute-git-dir"), "index")
	at := time.Now().Add(-time.Minute).Truncate(time.Second)
	setTime := func(path string) {
		t.Helper()
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	// The change time can't be set, so git is told to leave it out.
	runGit(t, w.Path, "config", "core.trustctime", "false")
	writeFile(t, readme, "# AAAA\n")
	setTime(readme)
	runGit(t, w.Path, "commit", "--quiet", "-am", "AAAA")
	mark()
	writeFile(t, readme, "# BBBB\n")
	setTime(readme)
	setTime(index)
}

func TestRemoveSeesAnEditInTheSecondOfTheCommit(t *testing.T) {
	t.Parallel()
	for _, tt := range []struct{ name, flag, file string }{
		{"assume-unchanged", "--assume-unchanged", "README.md"},
		{"skip-worktree", "--skip-worktree", "README.md"},
		{"another file is marked", "--assume-unchanged", "main.go"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			sameSecondEdit(t, w, func() { runGit(t, w.Path, "update-index", tt.flag, tt.file) })
			done, err := f.g.Remove(w, false, RemoveOptions{})
			var ue *UncommittedError
			if !errors.As(err, &ue) || !slices.Equal(ue.Check.Uncommitted, []string{"README.md"}) {
				t.Errorf("Remove = %+v, %v; want an UncommittedError naming README.md", done, err)
			}
			if !exists(filepath.Join(w.Path, "README.md")) {
				t.Error("the edit is gone")
			}
		})
	}
}

// TestRemoveRefusesAFolderGitCantRead: git only warns about one, and would
// delete the rest of the worktree before failing on it.
func TestRemoveRefusesAFolderGitCantRead(t *testing.T) {
	t.Parallel()
	if os.Getuid() == 0 {
		t.Skip("root can read every folder")
	}
	for name, dir := range map[string]string{"untracked": "secret", "ignored": "secret.log"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			secret := filepath.Join(w.Path, dir)
			writeFile(t, filepath.Join(secret, "data.txt"), "x\n")
			before := f.state(w)
			if err := os.Chmod(secret, 0); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = os.Chmod(secret, 0o755) })
			_, checkErr := f.g.CheckRemoval(w, "")
			_, removeErr := f.g.Remove(w, true, RemoveOptions{})
			for call, err := range map[string]error{"CheckRemoval": checkErr, "Remove": removeErr} {
				var ne *NotRemovableError
				if !errors.As(err, &ne) || !strings.Contains(ne.Reason, dir) {
					t.Errorf("%s = %v; want a NotRemovableError naming %s", call, err, dir)
				}
			}
			if err := os.Chmod(secret, 0o755); err != nil {
				t.Fatal(err)
			}
			if after := f.state(w); after != before {
				t.Errorf("a refused Remove changed something.\nbefore:\n%s\n\nafter:\n%s", before, after)
			}
		})
	}
}

// TestRemoveSeesAFileWrittenAfterItsCheck: git's own check is the second
// guard, also when the developer's config hides untracked files from it.
func TestRemoveSeesAFileWrittenAfterItsCheck(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	runGit(t, f.dev, "config", "status.showUntrackedFiles", "no")
	t.Cleanup(func() { runGit(t, f.dev, "config", "--unset", "status.showUntrackedFiles") })
	late := filepath.Join(w.Path, "late.txt")
	f.g.Bin, _ = wrapGit(t, fmt.Sprintf(`case " $* " in *" worktree remove "*) echo late > '%s' ;; esac`, late))
	done, err := f.g.Remove(w, true, RemoveOptions{})
	var ue *UncommittedError
	if !errors.As(err, &ue) || !slices.Equal(ue.Check.Uncommitted, []string{"late.txt"}) {
		t.Errorf("Remove = %+v, %v; want an UncommittedError naming late.txt", done, err)
	}
	if !exists(late) || !f.hasBranch("pr-#42") {
		t.Error("the late file or the branch is gone")
	}
}

func TestRemoveNeverForces(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	bin, log := wrapGit(t, "")
	f.g.Bin = bin
	if _, err := f.g.Remove(w, true, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "worktree remove") {
		t.Fatalf("no git worktree remove in:\n%s", data)
	}
	for _, line := range lines(string(data)) {
		if strings.Contains(line, "--force") || strings.Contains(line, " -f ") || strings.Contains(line, "prune") {
			t.Errorf("Remove ran git %s", line)
		}
	}
}

func TestRemoveACleanWorktreeWithIgnoredFiles(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	writeFile(t, filepath.Join(w.Path, "build.log"), "x\n")
	writeFile(t, filepath.Join(w.Path, "out", "a.log"), "x\n")
	writeFile(t, filepath.Join(w.Path, "out", "b.log"), "x\n")
	runGit(t, w.Path, "config", "branch.pr-#42.description", "about it")

	before := f.state(w)
	c := f.check(w, "")
	if c.HasUncommitted() || c.Ignored != 3 || !c.Pushed() || c.WorktreeGone {
		t.Errorf("CheckRemoval = %+v; want 3 ignored files and nothing else", c)
	}
	if want := runGit(t, w.Path, "rev-parse", "HEAD"); c.BranchHead != want {
		t.Errorf("BranchHead = %q, want %q", c.BranchHead, want)
	}
	if after := f.state(w); after != before {
		t.Errorf("CheckRemoval changed something.\nbefore:\n%s\n\nafter:\n%s", before, after)
	}

	done, err := f.g.Remove(w, true, RemoveOptions{})
	if err != nil || !done.Worktree || !done.Branch || done.BranchKept != "" || len(done.OtherBranches) > 0 {
		t.Errorf("Remove = %+v, %v; want both removed", done, err)
	}
	f.wantGone(w, false)
	if cfg := runGit(t, f.dev, "config", "--local", "--list"); strings.Contains(cfg, "pr-#42") {
		t.Errorf("the branch's config section is still there:\n%s", cfg)
	}
}

func TestRemoveKeepsTheBranchWhenNotAsked(t *testing.T) {
	t.Parallel()
	// No remote is asked either: no commit is at stake.
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	head := commit(t, w.Path, "a.go", "package a\n")
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	bin, log := wrapGit(t, "")
	f.g.Bin = bin
	done, err := f.g.Remove(w, false, RemoveOptions{})
	if err != nil || !done.Worktree || done.Branch {
		t.Errorf("Remove = %+v, %v; want only the worktree removed", done, err)
	}
	f.wantGone(w, true)
	if got := runGit(t, f.dev, "rev-parse", "refs/heads/pr-#42"); got != head {
		t.Errorf("the branch is at %s, want %s", got, head)
	}
	if data, _ := os.ReadFile(log); strings.Contains(string(data), "ls-remote") {
		t.Errorf("Remove asked the remote:\n%s", data)
	}
}

func TestCheckRemovalCountsUnpushedCommits(t *testing.T) {
	t.Parallel()
	push := func(t *testing.T, w Worktree) {
		t.Helper()
		runGit(t, w.Path, "push", "--quiet", "origin", "HEAD:refs/heads/"+w.Branch)
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture) (w Worktree, mergedHead string)
		want  int
	}{
		{"nothing was pushed", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			commit(t, w.Path, "c.go", "package c\n")
			return w, ""
		}, 3},
		{"two commits after the last push", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			push(t, w)
			commit(t, w.Path, "b.go", "package b\n")
			commit(t, w.Path, "c.go", "package c\n")
			return w, ""
		}, 2},
		{"the remote branch was deleted without a merge", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			push(t, w)
			runGit(t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
			return w, ""
		}, 2},
		{"pushed under another name, deleted there", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "origin", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "push", "--quiet", "origin", "--delete", "feature/x")
			return w, ""
		}, 1},
		{"the remote branch was reset to an earlier commit", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			push(t, w)
			runGit(t, f.other, "push", "--quiet", "--force", "origin", "main:refs/heads/pr-#42")
			return w, ""
		}, 1},
		{"pushed under another name, reset there", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			runGit(t, w.Path, "push", "--quiet", "origin", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "push", "--quiet", "--force", "origin", "main:refs/heads/feature/x")
			return w, ""
		}, 2},
		{"pushed under another name, reset there to the first commit", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			first := commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			runGit(t, w.Path, "push", "--quiet", "origin", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "fetch", "--quiet", "origin")
			runGit(t, f.other, "push", "--quiet", "--force", "origin", first+":refs/heads/feature/x")
			return w, ""
		}, 1},
		{"pushed to another remote under another name, deleted there", func(t *testing.T, f *fixture) (Worktree, string) {
			fork := f.addFork()
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "fork", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "push", "--quiet", fork, "--delete", "feature/x")
			return w, ""
		}, 1},
		{"pushed to another remote under another name, reset there", func(t *testing.T, f *fixture) (Worktree, string) {
			fork := f.addFork()
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			runGit(t, w.Path, "push", "--quiet", "fork", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "push", "--quiet", "--force", fork, "main:refs/heads/feature/x")
			return w, ""
		}, 2},
		{"pushed to two other remotes, deleted on both", func(t *testing.T, f *fixture) (Worktree, string) {
			fork := f.addFork()
			runGit(t, f.dev, "remote", "add", "fork2", fork)
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "fork", "HEAD:refs/heads/feature/x")
			runGit(t, w.Path, "push", "--quiet", "fork2", "HEAD:refs/heads/feature/y")
			runGit(t, f.other, "push", "--quiet", fork, "--delete", "feature/x", "feature/y")
			return w, ""
		}, 1},
		{"no origin", func(t *testing.T, f *fixture) (Worktree, string) {
			runGit(t, f.dev, "remote", "remove", "origin")
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			return w, ""
		}, 1},
		{"commits after the merged pull request's head", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			head := commit(t, w.Path, "a.go", "package a\n")
			commit(t, w.Path, "b.go", "package b\n")
			return w, head
		}, 1},
		{"everything is pushed", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			push(t, w)
			return w, ""
		}, 0},
		{"pushed to an upstream of another name", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "--set-upstream", "origin", "HEAD:refs/heads/feature/x")
			return w, ""
		}, 0},
		{"pushed to another remote under another name", func(t *testing.T, f *fixture) (Worktree, string) {
			f.addFork()
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "fork", "HEAD:refs/heads/feature/x")
			return w, ""
		}, 0},
		{"pushed to origin, with another remote that is gone and has none of it", func(t *testing.T, f *fixture) (Worktree, string) {
			fork := f.addFork()
			runGit(t, f.dev, "push", "--quiet", "fork", "main")
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			push(t, w)
			if err := os.RemoveAll(fork); err != nil {
				t.Fatal(err)
			}
			return w, ""
		}, 0},
		{"pushed under another name, which has moved on", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "origin", "HEAD:refs/heads/feature/x")
			runGit(t, f.other, "fetch", "--quiet", "origin")
			runGit(t, f.other, "checkout", "--quiet", "-b", "x", "origin/feature/x")
			commit(t, f.other, "b.go", "package b\n")
			runGit(t, f.other, "push", "--quiet", "origin", "HEAD:refs/heads/feature/x")
			return w, ""
		}, 0},
		{"no commits of its own", func(t *testing.T, f *fixture) (Worktree, string) {
			return f.create("pr-#42"), ""
		}, 0},
		{"no origin and no commits of its own", func(t *testing.T, f *fixture) (Worktree, string) {
			runGit(t, f.dev, "remote", "remove", "origin")
			return f.create("pr-#42"), ""
		}, 0},
		{"squash-merged, and the remote branch deleted", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			head := commit(t, w.Path, "b.go", "package b\n")
			push(t, w)
			runGit(t, f.other, "fetch", "--quiet", "origin")
			runGit(t, f.other, "merge", "--quiet", "--squash", "origin/pr-#42")
			runGit(t, f.other, "commit", "--quiet", "-m", "squashed")
			runGit(t, f.other, "push", "--quiet", "origin", "main")
			runGit(t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
			return w, head
		}, 0},
		{"merged on origin, not fetched yet, and the remote branch deleted", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			commit(t, w.Path, "a.go", "package a\n")
			push(t, w)
			runGit(t, f.other, "fetch", "--quiet", "origin")
			runGit(t, f.other, "merge", "--quiet", "--no-ff", "-m", "merge", "origin/pr-#42")
			runGit(t, f.other, "push", "--quiet", "origin", "main")
			runGit(t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
			return w, ""
		}, 0},
		{"the base branch has moved on", func(t *testing.T, f *fixture) (Worktree, string) {
			w := f.create("pr-#42")
			f.pushOther("main", "new.txt", "new\n")
			return w, ""
		}, 0},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			// Every remote answers here, however busy the machine is.
			f.g.FetchTimeout = time.Minute
			w, mergedHead := tt.setup(t, f)
			c := f.check(w, mergedHead)
			if c.CantTell != nil || c.Unpushed != tt.want {
				t.Fatalf("Unpushed = %d, CantTell = %v; want %d", c.Unpushed, c.CantTell, tt.want)
			}
			// Remove draws the same line.
			_, err := f.g.Remove(w, true, RemoveOptions{MergedHead: mergedHead})
			var ue *UnpushedError
			if tt.want == 0 {
				if err != nil {
					t.Fatalf("Remove: %v", err)
				}
				f.wantGone(w, false)
			} else if !errors.As(err, &ue) || ue.Check.Unpushed != tt.want || !exists(w.Path) || !f.hasBranch(w.Branch) {
				t.Errorf("Remove = %v; want an UnpushedError with %d commits, and nothing removed", err, tt.want)
			}
		})
	}
}

func TestCheckRemovalCantTell(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture)
		stale bool
		head  string
	}{
		{"origin is gone", func(t *testing.T, f *fixture) {
			runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
		}, true, ""},
		{"origin is too slow", func(t *testing.T, f *fixture) {
			runGit(t, f.dev, "config", "remote.origin.uploadpack", "sleep 30; git-upload-pack")
			f.g.FetchTimeout = 300 * time.Millisecond
		}, true, ""},
		{"only another remote had it, and that is gone", func(t *testing.T, f *fixture) {
			fork := f.addFork()
			runGit(t, f.dev, "push", "--quiet", "fork", "pr-#42:refs/heads/feature/x")
			runGit(t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
			if err := os.RemoveAll(fork); err != nil {
				t.Fatal(err)
			}
		}, true, ""},
		{"the merged head is not in the repository", func(*testing.T, *fixture) {}, false, strings.Repeat("a", 40)},
		{"the merged head is no commit ID", func(*testing.T, *fixture) {}, false, "--all"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			head := commit(t, w.Path, "a.go", "package a\n")
			runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
			tt.setup(t, f)

			start := time.Now()
			c := f.check(w, tt.head)
			if took := time.Since(start); took > 25*time.Second { // the slow origin sleeps 30
				t.Errorf("the check took %v", took)
			}
			if f.g.FetchTimeout > 0 {
				// The error names the time the call was given: what was left of
				// the configured timeout, never the default.
				m := regexp.MustCompile(`deadline exceeded after ([0-9.]+[a-zµ]+)`).FindStringSubmatch(fmt.Sprint(c.CantTell))
				if m == nil {
					t.Fatalf("CantTell = %v; want it to say after how long", c.CantTell)
				}
				if d, err := time.ParseDuration(m[1]); err != nil || d <= 0 || d > f.g.FetchTimeout {
					t.Errorf("the remote was given %s (%v); want at most %v", m[1], err, f.g.FetchTimeout)
				}
			}
			if c.CantTell == nil || c.Pushed() || errors.Is(c.CantTell, ErrStale) != tt.stale {
				t.Errorf("CantTell = %v, Pushed = %v; want that it can't tell (ErrStale: %v)", c.CantTell, c.Pushed(), tt.stale)
			}
			_, err := f.g.Remove(w, true, RemoveOptions{MergedHead: tt.head})
			var ue *UnpushedError
			if !errors.As(err, &ue) || !exists(w.Path) || !f.hasBranch("pr-#42") {
				t.Errorf("Remove = %v; want an UnpushedError and nothing removed", err)
			}
			if _, err := f.g.Remove(w, true, RemoveOptions{MergedHead: tt.head, LoseCommit: head}); err != nil {
				t.Errorf("Remove with a yes: %v", err)
			}
			f.wantGone(w, false)
		})
	}
}

// TestRemoveChecksWhereDetachedCommitsArePushed: commits on a detached HEAD
// go with the worktree, with or without the branch, so an out-of-date
// remote-tracking ref is no proof that they are on a remote.
func TestRemoveChecksWhereDetachedCommitsArePushed(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name   string
		remote string
		after  func(t *testing.T, f *fixture, url string) // once feature/x is pushed
		loose  int
		stale  bool
	}{
		{"deleted on origin", "origin", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "push", "--quiet", url, "--delete", "feature/x")
		}, 2, false},
		{"reset on origin", "origin", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "push", "--quiet", "--force", url, "main:refs/heads/feature/x")
		}, 2, false},
		{"reset on origin to the first commit", "origin", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "fetch", "--quiet", url, "feature/x")
			runGit(t, f.other, "push", "--quiet", "--force", url, "FETCH_HEAD~1:refs/heads/feature/x")
		}, 1, false},
		{"deleted on another remote", "fork", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "push", "--quiet", url, "--delete", "feature/x")
		}, 2, false},
		{"reset on another remote", "fork", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "push", "--quiet", "--force", url, "main:refs/heads/feature/x")
		}, 2, false},
		{"origin is gone", "origin", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.dev, "remote", "set-url", "origin", url+"-gone")
		}, 2, true},
		{"the other remote is gone", "fork", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.dev, "remote", "set-url", "fork", url+"-gone")
		}, 2, true},
		{"still on origin", "origin", func(*testing.T, *fixture, string) {}, 0, false},
		{"still on another remote", "fork", func(*testing.T, *fixture, string) {}, 0, false},
		{"still on another remote, with origin gone", "fork", func(t *testing.T, f *fixture, _ string) {
			runGit(t, f.dev, "push", "--quiet", "origin", "refs/remotes/fork/feature/x:refs/heads/feature/x")
			runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
		}, 0, false},
		{"moved on, on origin", "origin", func(t *testing.T, f *fixture, url string) {
			runGit(t, f.other, "fetch", "--quiet", url, "feature/x")
			runGit(t, f.other, "checkout", "--quiet", "--detach", "FETCH_HEAD")
			commit(t, f.other, "more.go", "package more\n")
			runGit(t, f.other, "push", "--quiet", url, "HEAD:refs/heads/feature/x")
		}, 0, false},
	}
	for _, tt := range tests {
		for _, withBranch := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, withBranch=%v", tt.name, withBranch), func(t *testing.T) {
				t.Parallel()
				f := newRemoveFixture(t)
				f.g.FetchTimeout = time.Minute
				url := f.origin
				if tt.remote == "fork" {
					url = f.addFork()
				}
				w := f.create("pr-#42")
				runGit(t, w.Path, "checkout", "--quiet", "--detach")
				commit(t, w.Path, "a.go", "package a\n")
				commit(t, w.Path, "b.go", "package b\n")
				runGit(t, w.Path, "push", "--quiet", tt.remote, "HEAD:refs/heads/feature/x")
				tt.after(t, f, url)

				// Remove goes first, so that no earlier check has fetched for it.
				// The yes keeps a remote that is gone from being about the branch.
				lose := runGit(t, f.dev, "rev-parse", "refs/heads/pr-#42")
				done, err := f.g.Remove(w, withBranch, RemoveOptions{LoseCommit: lose})
				if tt.loose == 0 {
					if err != nil || !done.Worktree || done.Branch != withBranch {
						t.Fatalf("Remove = %+v, %v; want it removed", done, err)
					}
					f.wantGone(w, !withBranch)
					return
				}
				var ue *UncommittedError
				if !errors.As(err, &ue) || !exists(w.Path) || !f.hasBranch("pr-#42") {
					t.Fatalf("Remove = %+v, %v; want an UncommittedError and nothing removed", done, err)
				}
				for call, c := range map[string]RemovalCheck{"Remove": ue.Check, "CheckRemoval": f.check(w, "")} {
					if c.DetachedCommits != tt.loose || errors.Is(c.DetachedCantTell, ErrStale) != tt.stale || !tt.stale && c.DetachedCantTell != nil {
						t.Errorf("%s: DetachedCommits = %d, DetachedCantTell = %v; want %d (ErrStale: %v)",
							call, c.DetachedCommits, c.DetachedCantTell, tt.loose, tt.stale)
					}
				}
				if says := strings.Contains(err.Error(), "could not be reached"); says != tt.stale {
					t.Errorf("Remove = %q; want it to name the remote it couldn't reach: %v", err, tt.stale)
				}
			})
		}
	}
}

func TestRemoveUnpushedNeedsTheCurrentCommit(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	first := commit(t, w.Path, "a.go", "package a\n")
	agreed := f.check(w, "").BranchHead
	if agreed != first {
		t.Fatalf("BranchHead = %q, want %q", agreed, first)
	}
	second := commit(t, w.Path, "b.go", "package b\n")
	before := f.state(w)
	for _, lose := range []string{"", agreed, "pr-#42", "HEAD", second[:12]} {
		done, err := f.g.Remove(w, true, RemoveOptions{LoseCommit: lose})
		var ue *UnpushedError
		if !errors.As(err, &ue) || ue.Agreed != lose || ue.Check.BranchHead != second || done.Worktree {
			t.Errorf("Remove with a yes for %q = %+v, %v; want an UnpushedError", lose, done, err)
		}
	}
	if after := f.state(w); after != before {
		t.Errorf("a refused Remove changed something.\nbefore:\n%s\n\nafter:\n%s", before, after)
	}
	if done, err := f.g.Remove(w, true, RemoveOptions{LoseCommit: second}); err != nil || !done.Branch {
		t.Errorf("Remove with a yes for the current commit = %+v, %v", done, err)
	}
	f.wantGone(w, false)
}

// TestRemoveKeepsABranchThatMoved: a commit made between the check and the
// deletion keeps the branch.
func TestRemoveKeepsABranchThatMoved(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	moved := runGit(t, f.dev, "commit-tree", "-p", "main", "-m", "late", "main^{tree}")
	f.g.Bin, _ = wrapGit(t, fmt.Sprintf(`case " $* " in *" update-ref "*) git -C '%s' branch -f 'pr-#42' %s ;; esac`, f.dev, moved))
	done, err := f.g.Remove(w, true, RemoveOptions{})
	if err == nil || !done.Worktree || done.Branch {
		t.Errorf("Remove = %+v, %v; want the worktree gone and an error about the branch", done, err)
	}
	if got := runGit(t, f.dev, "rev-parse", "refs/heads/pr-#42"); got != moved {
		t.Errorf("the branch is at %s, want the late commit %s", got, moved)
	}
}

func TestRemoveKeepsABranchCheckedOutElsewhere(t *testing.T) {
	t.Parallel()
	for name, use := range map[string]func(t *testing.T, dir string){
		"checked out": func(*testing.T, string) {},
		"being rebased": func(t *testing.T, dir string) {
			commit(t, dir, "README.md", "# Session\n")
			runGit(t, dir, "checkout", "--quiet", "-b", "side", "main")
			commit(t, dir, "README.md", "# Side\n")
			runGit(t, dir, "checkout", "--quiet", "pr-#42")
			tryGit(dir, "rebase", "side")
		},
		"being bisected": func(t *testing.T, dir string) {
			runGit(t, dir, "bisect", "start")
			runGit(t, dir, "checkout", "--quiet", "--detach")
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			runGit(t, w.Path, "checkout", "--quiet", "--detach")
			elsewhere := filepath.Join(filepath.Dir(f.dev), "test-elsewhere")
			runGit(t, f.dev, "worktree", "add", "--quiet", elsewhere, "pr-#42")
			use(t, elsewhere)
			before := snapshot(t, elsewhere)
			if c := f.check(w, ""); !sameFolder(c.CheckedOutAt, elsewhere) {
				t.Errorf("CheckedOutAt = %q, want %q", c.CheckedOutAt, elsewhere)
			}
			done, err := f.g.Remove(w, true, RemoveOptions{LoseCommit: runGit(t, f.dev, "rev-parse", "refs/heads/pr-#42")})
			if err != nil || !done.Worktree || done.Branch || !strings.Contains(done.BranchKept, "test-elsewhere") {
				t.Errorf("Remove = %+v, %v; want the branch kept, and why", done, err)
			}
			f.wantGone(w, true)
			if after := snapshot(t, elsewhere); after != before {
				t.Errorf("the other worktree changed.\nbefore:\n%s\n\nafter:\n%s", before, after)
			}
		})
	}
}

func TestRemoveRefusesOtherFolders(t *testing.T) {
	t.Parallel()
	symlink := func(t *testing.T, to, at string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(at), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(to, at); err != nil {
			t.Fatal(err)
		}
	}
	tests := []struct {
		name  string
		setup func(t *testing.T, f *fixture, w Worktree) string // the path to remove
		why   string
	}{
		{"the developer's checkout", func(t *testing.T, f *fixture, w Worktree) string { return f.dev }, "not under"},
		{"the checkout, through a link under Root", func(t *testing.T, f *fixture, w Worktree) string {
			link := filepath.Join(f.root, "link")
			symlink(t, f.dev, link)
			return link
		}, "symbolic link"},
		{"the checkout, with Root around it", func(t *testing.T, f *fixture, w Worktree) string {
			f.g.Root = filepath.Dir(f.dev)
			return f.dev
		}, "own checkout"},
		{"the main worktree, when the repo is a linked one", func(t *testing.T, f *fixture, w Worktree) string {
			f.g.Root = filepath.Dir(f.dev)
			f.repo.Path = f.mine()
			return f.dev
		}, "main worktree"},
		{"the developer's own worktree", func(t *testing.T, f *fixture, w Worktree) string { return f.mine() }, "not under"},
		{"their worktree, by a path with ..", func(t *testing.T, f *fixture, w Worktree) string {
			return f.root + "/../../mine"
		}, "not under"},
		{"their worktree, through a linked parent", func(t *testing.T, f *fixture, w Worktree) string {
			symlink(t, filepath.Dir(f.dev), filepath.Join(f.root, "p"))
			return filepath.Join(f.root, "p", "mine")
		}, "symbolic link"},
		{"their worktree, by .. after a link under Root", func(t *testing.T, f *fixture, w Worktree) string {
			symlink(t, f.dev, filepath.Join(f.root, "link"))
			return f.root + "/link/../mine"
		}, ".. in it"},
		{"another session's worktree, through a link", func(t *testing.T, f *fixture, w Worktree) string {
			link := filepath.Join(f.root, "Demo-project", "api", "pr-7")
			symlink(t, w.Path, link)
			return link
		}, "symbolic link"},
		{"a plain folder under Root", func(t *testing.T, f *fixture, w Worktree) string {
			dir := filepath.Join(f.root, "Demo-project", "api", "stray")
			writeFile(t, filepath.Join(dir, "keep.txt"), "x\n")
			return dir
		}, "doesn't list"},
		{"another repository under Root", func(t *testing.T, f *fixture, w Worktree) string {
			dir := filepath.Join(f.root, "clone")
			runGit(t, f.root, "clone", "--quiet", f.origin, dir)
			return dir
		}, "doesn't list"},
		{"a folder inside a worktree", func(t *testing.T, f *fixture, w Worktree) string {
			return filepath.Join(w.Path, ".git")
		}, "doesn't list"},
		{"Root itself", func(t *testing.T, f *fixture, w Worktree) string { return f.root }, "itself"},
		{"no path", func(t *testing.T, f *fixture, w Worktree) string { return "" }, "absolute"},
		{"a locked worktree", func(t *testing.T, f *fixture, w Worktree) string {
			runGit(t, f.dev, "worktree", "lock", "--reason", "in use", w.Path)
			return w.Path
		}, "locked"},
		{"a worktree without its .git file", func(t *testing.T, f *fixture, w Worktree) string {
			if err := os.Remove(filepath.Join(w.Path, ".git")); err != nil {
				t.Fatal(err)
			}
			return w.Path
		}, ".git file"},
		{"a worktree with a submodule", func(t *testing.T, f *fixture, w Worktree) string {
			runGit(t, w.Path, "-c", "protocol.file.allow=always", "submodule", "--quiet", "add", f.origin, "sub")
			runGit(t, w.Path, "commit", "--quiet", "-m", "sub")
			return w.Path
		}, "submodules"},
		{"a worktree with a submodule not fetched", func(t *testing.T, f *fixture, w Worktree) string {
			runGit(t, w.Path, "update-index", "--add", "--cacheinfo", "160000,"+runGit(t, f.dev, "rev-parse", "main")+",sub")
			runGit(t, w.Path, "commit", "--quiet", "-m", "sub")
			return w.Path
		}, "submodules"},
		{"a worktree with another in an ignored folder", func(t *testing.T, f *fixture, w Worktree) string {
			runGit(t, w.Path, "worktree", "add", "--quiet", "-b", "inner", filepath.Join(w.Path, "inner.log"))
			writeFile(t, filepath.Join(w.Path, "inner.log", "wip.txt"), "wip\n")
			return w.Path
		}, "inside it"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			target := Worktree{Path: tt.setup(t, f, w), Branch: "pr-#42"}
			target.Repo = f.repo
			before := f.state(w)
			_, removeErr := f.g.Remove(target, false, RemoveOptions{})
			_, checkErr := f.g.CheckRemoval(target, "")
			for call, err := range map[string]error{"Remove": removeErr, "CheckRemoval": checkErr} {
				var ne *NotRemovableError
				if !errors.As(err, &ne) || !strings.Contains(ne.Reason, tt.why) {
					t.Errorf("%s = %v; want a NotRemovableError about %q", call, err, tt.why)
				}
			}
			if target.Path != "" && !exists(target.Path) {
				t.Errorf("%s is gone", target.Path)
			}
			if after := f.state(w); after != before {
				t.Errorf("a refused Remove changed something.\nbefore:\n%s\n\nafter:\n%s", before, after)
			}
		})
	}
}

func TestRemoveRefusesBranches(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	runGit(t, f.dev, "symbolic-ref", "refs/heads/alias", "refs/heads/main")
	for _, branch := range []string{"main", "alias", "", "@{-1}", "-d", "a b"} {
		bad := w
		bad.Branch = branch
		if done, err := f.g.Remove(bad, true, RemoveOptions{}); err == nil {
			t.Errorf("Remove with the branch %q = %+v, no error", branch, done)
		}
	}
	if !exists(w.Path) || !f.hasBranch("main") || !f.hasBranch("alias") || !f.hasBranch("pr-#42") {
		t.Error("a refused Remove removed something")
	}
}

func TestRemoveCanBeRunAgain(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		first func(t *testing.T, f *fixture, w Worktree)
		want  Removed
	}{
		{"after a first that finished", func(t *testing.T, f *fixture, w Worktree) {
			if _, err := f.g.Remove(w, true, RemoveOptions{}); err != nil {
				t.Fatal(err)
			}
		}, Removed{}},
		{"after the folder was deleted by hand", func(t *testing.T, f *fixture, w Worktree) {
			if err := os.RemoveAll(w.Path); err != nil {
				t.Fatal(err)
			}
		}, Removed{Worktree: true, Branch: true}},
		{"after the project's folder was deleted by hand", func(t *testing.T, f *fixture, w Worktree) {
			if err := os.RemoveAll(filepath.Dir(filepath.Dir(w.Path))); err != nil {
				t.Fatal(err)
			}
		}, Removed{Worktree: true, Branch: true}},
		{"after a first that stopped between the worktree and the branch", func(t *testing.T, f *fixture, w Worktree) {
			bin := f.g.Bin
			f.g.Bin, _ = wrapGit(t, `case " $* " in *" update-ref "*) echo stopped >&2; exit 1 ;; esac`)
			if done, err := f.g.Remove(w, true, RemoveOptions{}); err == nil || !done.Worktree || done.Branch {
				t.Fatalf("the first Remove = %+v, %v; want it to stop at the branch", done, err)
			}
			f.g.Bin = bin
			f.wantGone(w, true)
		}, Removed{Branch: true}},
		{"after the branch was deleted by hand", func(t *testing.T, f *fixture, w Worktree) {
			runGit(t, w.Path, "checkout", "--quiet", "--detach")
			runGit(t, f.dev, "branch", "--quiet", "-D", "pr-#42")
		}, Removed{Worktree: true}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()
			f := newRemoveFixture(t)
			w := f.create("pr-#42")
			tt.first(t, f, w)
			done, err := f.g.Remove(w, true, RemoveOptions{})
			if err != nil || done.Worktree != tt.want.Worktree || done.Branch != tt.want.Branch {
				t.Errorf("Remove = %+v, %v; want %+v", done, err, tt.want)
			}
			f.wantGone(w, false)
			if c := f.check(w, ""); !c.WorktreeGone || c.BranchHead != "" || !c.Pushed() || c.HasUncommitted() {
				t.Errorf("CheckRemoval afterwards = %+v", c)
			}
		})
	}
}

// TestRemoveAfterTheFolderIsGoneKeepsLooseCommits: the entry of a deleted
// folder still holds a detached HEAD's commits.
func TestRemoveAfterTheFolderIsGoneKeepsLooseCommits(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	runGit(t, w.Path, "checkout", "--quiet", "--detach")
	commit(t, w.Path, "loose.txt", "x\n")
	if err := os.RemoveAll(w.Path); err != nil {
		t.Fatal(err)
	}
	var ue *UncommittedError
	if _, err := f.g.Remove(w, true, RemoveOptions{}); !errors.As(err, &ue) || ue.Check.DetachedCommits != 1 {
		t.Errorf("Remove = %v; want an UncommittedError for 1 commit", err)
	}
}

func TestRemoveRefusesWhenRootIsNotThere(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	if err := os.Rename(f.root, f.root+"-away"); err != nil {
		t.Fatal(err)
	}
	var ne *NotRemovableError
	if _, err := f.g.Remove(w, true, RemoveOptions{}); !errors.As(err, &ne) {
		t.Errorf("Remove = %v; want a NotRemovableError", err)
	}
	if err := os.Rename(f.root+"-away", f.root); err != nil {
		t.Fatal(err)
	}
	if got := runGit(t, w.Path, "symbolic-ref", "--short", "HEAD"); got != "pr-#42" {
		t.Errorf("the worktree is on %q", got)
	}
}

func TestRemoveLeavesOtherBranchesAlone(t *testing.T) {
	t.Parallel()
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	runGit(t, w.Path, "checkout", "--quiet", "-b", "spike")
	spike := commit(t, w.Path, "spike.go", "package spike\n")
	runGit(t, w.Path, "checkout", "--quiet", "-b", "try-2", "pr-#42")
	want := []string{"spike", "try-2"}
	if c := f.check(w, ""); !slices.Equal(c.OtherBranches, want) || c.HasUncommitted() || !c.Pushed() {
		t.Errorf("CheckRemoval = %+v; want the other branches %q and nothing to lose", c, want)
	}
	done, err := f.g.Remove(w, true, RemoveOptions{})
	if err != nil || !done.Branch || !slices.Equal(done.OtherBranches, want) {
		t.Errorf("Remove = %+v, %v; want the other branches %q named", done, err, want)
	}
	f.wantGone(w, false)
	if got := runGit(t, f.dev, "rev-parse", "refs/heads/spike"); got != spike || !f.hasBranch("try-2") {
		t.Errorf("spike is at %s, want %s; try-2 exists: %v", got, spike, f.hasBranch("try-2"))
	}
}

func TestRemoveASparseWorktree(t *testing.T) {
	t.Parallel()
	// Its absent files are marked skip-worktree, and are no change.
	f := newRemoveFixture(t)
	w := f.create("pr-#42")
	commit(t, w.Path, "a/one.txt", "one\n")
	head := commit(t, w.Path, "b/two.txt", "two\n")
	runGit(t, w.Path, "sparse-checkout", "set", "--cone", "a")
	if exists(filepath.Join(w.Path, "b", "two.txt")) {
		t.Fatal("b/ is still checked out")
	}
	if c := f.check(w, ""); c.HasUncommitted() {
		t.Errorf("CheckRemoval = %+v; want nothing uncommitted", c)
	}
	if _, err := f.g.Remove(w, true, RemoveOptions{LoseCommit: head}); err != nil {
		t.Error(err)
	}
	f.wantGone(w, false)
}
