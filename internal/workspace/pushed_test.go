package workspace

import (
	"path/filepath"
	"testing"
)

func TestPushedHeadReadsOnlyLocalRefs(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	first := commit(t, w.Path, "a.go", "package a\n")
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != "" {
		t.Errorf("before a push: PushedHead = %q, %v; want nothing pushed", pushed, err)
	}

	// The agent pushes as the fake agent does; git updates the tracking ref.
	runGit(t, w.Path, "push", "--quiet", "--set-upstream", "origin", "HEAD")
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != first {
		t.Errorf("after a push: PushedHead = %q, %v; want %q", pushed, err, first)
	}
	commit(t, w.Path, "b.go", "package b\n")
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != first {
		t.Errorf("after an unpushed commit: PushedHead = %q, %v; want still %q", pushed, err, first)
	}

	// It never asks the remote: a push from elsewhere is not seen until a
	// fetch, and an unreachable origin changes nothing.
	runGit(t, f.other, "fetch", "--quiet", "origin")
	runGit(t, f.other, "checkout", "--quiet", "-b", "pr-#42", "origin/pr-#42")
	theirs := f.pushOther("pr-#42", "theirs.go", "package theirs\n")
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != first {
		t.Errorf("after a push from elsewhere: PushedHead = %q, %v; want the last seen %q, not %q", pushed, err, first, theirs)
	}
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != first {
		t.Errorf("with origin unreachable: PushedHead = %q, %v; want the last seen %q", pushed, err, first)
	}
}

func TestPushedHeadFollowsTheUpstream(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	head := commit(t, w.Path, "a.go", "package a\n")
	runGit(t, w.Path, "push", "--quiet", "--set-upstream", "origin", "HEAD:refs/heads/feature/x")
	if pushed, err := f.g.PushedHead(w); err != nil || pushed != head {
		t.Errorf("PushedHead = %q, %v; want the upstream's %q", pushed, err, head)
	}
}

func TestPushedHeadOfAMissingWorktree(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := Worktree{Repo: f.repo, Path: filepath.Join(t.TempDir(), "gone"), Branch: "pr-#42"}
	if _, err := f.g.PushedHead(w); err == nil {
		t.Error("PushedHead of a worktree that doesn't exist: no error")
	}
}

func TestLocalHeads(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#42")
	first := commit(t, w.Path, "a.go", "package a\n")
	if local, pushed, err := f.g.LocalHeads(w); err != nil || local != first || pushed != "" {
		t.Errorf("before a push: LocalHeads = %q, %q, %v; want %q and nothing pushed", local, pushed, err, first)
	}

	runGit(t, w.Path, "push", "--quiet", "--set-upstream", "origin", "HEAD")
	second := commit(t, w.Path, "b.go", "package b\n")
	if local, pushed, err := f.g.LocalHeads(w); err != nil || local != second || pushed != first {
		t.Errorf("after a push and a commit: LocalHeads = %q, %q, %v; want %q, %q", local, pushed, err, second, first)
	}

	// Like PushedHead, it never asks the remote.
	runGit(t, f.dev, "remote", "set-url", "origin", filepath.Join(t.TempDir(), "gone.git"))
	if local, pushed, err := f.g.LocalHeads(w); err != nil || local != second || pushed != first {
		t.Errorf("with origin unreachable: LocalHeads = %q, %q, %v; want %q, %q", local, pushed, err, second, first)
	}

	gone := Worktree{Repo: f.repo, Path: filepath.Join(t.TempDir(), "gone"), Branch: "pr-#42"}
	if _, _, err := f.g.LocalHeads(gone); err == nil {
		t.Error("LocalHeads of a worktree that doesn't exist: no error")
	}
}
