package workspace

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func commit(t *testing.T, dir, file, text string) string {
	t.Helper()
	writeFile(t, filepath.Join(dir, file), text)
	runGit(t, dir, "add", ".")
	runGit(t, dir, "commit", "--quiet", "-m", "change "+file)
	return runGit(t, dir, "rev-parse", "HEAD")
}

func TestHeadsBeforeAndAfterAPush(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	first := commit(t, w.Path, "a.go", "package a\n")

	local, pushed, err := f.g.Heads(w)
	if err != nil {
		t.Fatal(err)
	}
	if local != first || pushed != "" {
		t.Errorf("before a push: Heads = %q, %q; want %q and nothing pushed", local, pushed, first)
	}

	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	if local, pushed, err = f.g.Heads(w); err != nil || local != first || pushed != first {
		t.Errorf("after a push: Heads = %q, %q, %v; want %q for both", local, pushed, err, first)
	}

	second := commit(t, w.Path, "b.go", "package b\n")
	if local, pushed, err = f.g.Heads(w); err != nil || local != second || pushed != first {
		t.Errorf("after a new commit: Heads = %q, %q, %v; want %q, %q", local, pushed, err, second, first)
	}
}

func TestHeadsSeesAPushFromElsewhere(t *testing.T) {
	t.Parallel()
	// The pushed head comes from origin, not from the worktree's last
	// fetch: someone pushing to the PR branch moves it.
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	runGit(t, f.other, "fetch", "--quiet", "origin")
	runGit(t, f.other, "checkout", "--quiet", "-b", "pr-#42", "origin/pr-#42")
	theirs := f.pushOther("pr-#42", "theirs.go", "package theirs\n")

	_, pushed, err := f.g.Heads(w)
	if err != nil || pushed != theirs {
		t.Errorf("pushed = %q, %v; want their push %q", pushed, err, theirs)
	}
}

func TestHeadsFollowsTheUpstream(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	head := commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "--set-upstream", "origin", "HEAD:refs/heads/feature/x")
	if _, pushed, err := f.g.Heads(w); err != nil || pushed != head {
		t.Errorf("pushed = %q, %v; want the upstream's %q", pushed, err, head)
	}
}

func TestHeadsAfterTheRemoteBranchIsDeleted(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	runGit(t, f.other, "push", "--quiet", "origin", "--delete", "pr-#42")
	if _, pushed, err := f.g.Heads(w); err != nil || pushed != "" {
		t.Errorf("pushed = %q, %v; want nothing, as origin has no branch", pushed, err)
	}
}

func TestHeadsWhenOriginIsUnreachable(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	head := commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	local, pushed, err := f.g.Heads(w)
	if !errors.Is(err, ErrStale) {
		t.Errorf("err = %v, want ErrStale", err)
	}
	if local != head || pushed != head {
		t.Errorf("Heads = %q, %q; want %q, and the last fetched pushed head", local, pushed, head)
	}
}

func TestHeadsWithoutOrigin(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "remote", "remove", "origin")
	w := f.create("pr-#42")
	local, pushed, err := f.g.Heads(w)
	if err != nil || local == "" || pushed != "" {
		t.Errorf("Heads = %q, %q, %v; want HEAD and nothing pushed", local, pushed, err)
	}
}

func TestHeadsTimesOut(t *testing.T) {
	t.Parallel()
	// A remote that answers too slowly: its upload-pack sleeps first.
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	runGit(t, f.dev, "config", "remote.origin.uploadpack", "sleep 5; git-upload-pack")
	f.g.FetchTimeout = 200 * time.Millisecond
	_, _, err := f.g.Heads(w)
	if !errors.Is(err, ErrStale) || !strings.Contains(err.Error(), "deadline") {
		t.Errorf("err = %v, want ErrStale after the deadline", err)
	}
}

func TestAhead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	ahead := func(prHead string) bool {
		t.Helper()
		got, err := f.g.Ahead(w, prHead)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}

	if ahead("") {
		t.Error("a new worktree is ahead of its base")
	}
	head := commit(t, w.Path, "a.go", "package a\n")
	if !ahead("") {
		t.Error("with a commit and no PR head, not ahead of the base")
	}
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	if ahead(head) {
		t.Error("in step with the PR, but ahead")
	}

	next := commit(t, w.Path, "b.go", "package b\n")
	if !ahead(head) {
		t.Error("a new local commit is not ahead")
	}
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	if ahead(next) {
		t.Error("in step again after the push, but ahead")
	}

	for name, change := range map[string]func(){
		"unstaged": func() { writeFile(t, filepath.Join(w.Path, "a.go"), "package a // edited\n") },
		"staged": func() {
			writeFile(t, filepath.Join(w.Path, "c.go"), "package c\n")
			runGit(t, w.Path, "add", "c.go")
		},
		"untracked": func() { writeFile(t, filepath.Join(w.Path, "d.go"), "package d\n") },
	} {
		change()
		if !ahead(next) {
			t.Errorf("an %s change is not ahead", name)
		}
		runGit(t, w.Path, "reset", "--quiet", "--hard")
		runGit(t, w.Path, "clean", "--quiet", "-fd")
	}

	// An ignored file is not uncommitted work.
	writeFile(t, filepath.Join(w.Path, "debug.log"), "x\n")
	if ahead(next) {
		t.Error("an ignored file counts as ahead")
	}
}

func TestAheadWhenThePRHasMore(t *testing.T) {
	t.Parallel()
	// The PR has a commit the worktree lacks; the worktree is behind, not
	// ahead.
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "origin", "pr-#42")
	runGit(t, f.other, "fetch", "--quiet", "origin")
	runGit(t, f.other, "checkout", "--quiet", "-b", "pr-#42", "origin/pr-#42")
	theirs := f.pushOther("pr-#42", "theirs.go", "package theirs\n")
	if _, _, err := f.g.Heads(w); err != nil { // fetches their commit
		t.Fatal(err)
	}
	if got, err := f.g.Ahead(w, theirs); err != nil || got {
		t.Errorf("Ahead = %v, %v; want false", got, err)
	}
}

func TestAheadRejectsABadPRHead(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	for _, head := range []string{"--all", "main", strings.Repeat("a", 40)} {
		if _, err := f.g.Ahead(w, head); err == nil {
			t.Errorf("Ahead(%q) gave no error", head)
		}
	}
}

// TestAheadLeavesTheIndexAlone: Ahead reads a live agent's worktree, so its
// git status must not refresh and rewrite the index, which takes the
// worktree's index.lock and fails a git add or commit the agent runs at
// the same moment.
func TestAheadLeavesTheIndexAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	commit(t, w.Path, "a.go", "package a\n")
	// The same content with a new time: git status would refresh the
	// index's stat data for it, and write the index.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(w.Path, "a.go"), later, later); err != nil {
		t.Fatal(err)
	}
	index := strings.TrimSpace(runGit(t, w.Path, "rev-parse", "--path-format=absolute", "--git-path", "index"))
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.g.Ahead(w, ""); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("Ahead rewrote the worktree's index")
	}
}
