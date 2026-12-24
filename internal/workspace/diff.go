package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"

	"github.com/mayusuk/focus/internal/diff"
)

// diffFlags pin what git prints, whatever the developer's gitconfig says:
// a/ and b/ prefixes (over diff.noprefix and diff.mnemonicPrefix), no
// colour, no external diff or textconv driver, and submodules as one line
// (over diff.submodule), so internal/diff can read it (plan.md, decision 15).
var diffFlags = []string{"--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff", "--no-textconv", "--submodule=short"}

// untrackedTries bounds how often Diff lists the untracked files again when
// one of them is gone before git could add it.
const untrackedTries = 3

// Diff returns the session's own changes: the worktree against its merge
// base with the base branch (origin/<base>, or <base> without a remote), so
// committed, staged and unstaged work all count and the base moving on
// doesn't (K8). The file list is parsed at once; hunks wait until they are
// asked for.
//
// Untracked files that aren't ignored count too, so a new file the agent
// hasn't added still shows. They go in a copy of the worktree's index,
// marked intent-to-add, and one `git diff` reads that copy: the number of
// git processes doesn't grow with the number of untracked files, and the
// worktree's own index is left alone.
func (g *Git) Diff(w Worktree) (*diff.UnifiedDiff, error) {
	base, err := g.baseRef(w.Path, w.Repo.Base)
	if err != nil {
		return nil, err
	}
	return g.diffFrom(w.Path, "--merge-base", base)
}

// diffFrom is the diff of the worktree at dir, untracked files included, from
// the commit or tree that the git diff arguments from name.
func (g *Git) diffFrom(dir string, from ...string) (*diff.UnifiedDiff, error) {
	tmp, err := os.MkdirTemp("", "focus-diff-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmp)
	index := filepath.Join(tmp, "index")
	if err := g.untrackedIndex(dir, index); err != nil {
		return nil, err
	}
	args := slices.Concat([]string{"diff"}, from, diffFlags, []string{"-M", "--"})
	raw, err := g.runWith(dir, 0, []string{"GIT_INDEX_FILE=" + index}, nil, args...)
	if err != nil {
		return nil, err
	}
	return diff.Parse(raw)
}

// untrackedIndex writes to index a copy of the worktree's index with every
// untracked file that isn't ignored added as intent-to-add. The files are
// listed against the copy, so a file the agent adds to the real index in
// between is in one or the other. A file the agent deletes between the
// listing and the add makes git refuse the whole add, so then it starts
// again from a fresh listing, a few times at most.
//
// In a sparse checkout, which git worktree add copies from the developer's
// checkout, git refuses to add a path outside the sparse-checkout
// definition unless told --sparse (git 2.34 or later). The add only
// touches the copy, so it is told.
func (g *Git) untrackedIndex(dir, index string) error {
	src, err := g.runString(dir, "rev-parse", "--git-path", "index")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(src) {
		src = filepath.Join(dir, src)
	}
	add := []string{"--literal-pathspecs", "-c", "core.splitIndex=false",
		"add", "--intent-to-add", "--pathspec-from-file=-", "--pathspec-file-nul"}
	env := []string{"GIT_INDEX_FILE=" + index}
	for try := 1; ; try++ {
		if err := copyIndex(src, index); err != nil {
			return err
		}
		files, err := g.untracked(dir, env)
		if err != nil || len(files) == 0 {
			return err
		}
		if try == 1 {
			sparse, err := g.runString(dir, "config", "--type=bool", "core.sparseCheckout")
			if err == nil && sparse == "true" {
				add = append(add, "--sparse")
			}
		}
		var paths []byte
		for _, f := range files {
			paths = append(append(paths, f...), 0)
		}
		// Literal pathspecs, so a file named *.go is that file alone. The
		// copy is written whole, never as a split index whose shared part
		// would land in the repository.
		_, err = g.runWith(dir, 0, env, paths, add...)
		if err == nil {
			return nil
		}
		if try == untrackedTries || !anyGone(dir, files) {
			return fmt.Errorf("adding the untracked files to a copy of the index: %w", err)
		}
	}
}

// untracked lists the worktree's untracked files that aren't ignored,
// against the index env names.
func (g *Git) untracked(dir string, env []string) ([]string, error) {
	out, err := g.runWith(dir, 0, env, nil, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var files []string
	for _, p := range bytes.Split(out, []byte{0}) {
		// A nested repository shows as its folder, with a trailing slash;
		// its files are its own.
		if len(p) > 0 && p[len(p)-1] != '/' {
			files = append(files, string(p))
		}
	}
	return files, nil
}

// copyIndex replaces dst with a copy of the index at src. A worktree with no
// index yet leaves dst absent, which git reads as an empty index.
//
// The copy keeps the index's modification time. Git compares a file's content
// when the file changed no earlier than the index was written. Under a newer
// index it would miss an edit of the same size, made in the same second as
// git's last write.
func copyIndex(src, dst string) error {
	if err := os.Remove(dst); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	// Before the read: if git replaces the index in between, the copy's time is
	// too old, and git only compares more files.
	fi, err := os.Stat(src)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	data, err := os.ReadFile(src)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dst, data, 0o600); err != nil {
		return err
	}
	return os.Chtimes(dst, fi.ModTime(), fi.ModTime())
}

// anyGone says whether any of the files, relative to dir, no longer exists.
func anyGone(dir string, files []string) bool {
	for _, f := range files {
		if _, err := os.Lstat(filepath.Join(dir, f)); errors.Is(err, fs.ErrNotExist) {
			return true
		}
	}
	return false
}
