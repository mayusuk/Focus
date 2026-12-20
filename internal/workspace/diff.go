package workspace

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"sync"

	"github.com/mayusuk/focus/internal/diff"
)

// diffFlags pin what git prints, whatever the developer's gitconfig says:
// a/ and b/ prefixes (over diff.noprefix and diff.mnemonicPrefix), no
// colour, no external diff or textconv driver, and submodules as one line
// (over diff.submodule), so internal/diff can read it (plan.md, decision 15).
var diffFlags = []string{"--src-prefix=a/", "--dst-prefix=b/", "--no-color", "--no-ext-diff", "--no-textconv"}

// Diff returns the session's own changes: the worktree against its merge
// base with the base branch (origin/<base>, or <base> without a remote), so
// committed, staged and unstaged work all count and the base moving on
// doesn't (K8). Untracked files that aren't ignored come after, each diffed
// against /dev/null, so a new file the agent hasn't added still shows. The
// file list is parsed at once; hunks wait until they are asked for.
func (g *Git) Diff(w Worktree) (*diff.UnifiedDiff, error) {
	base, err := g.baseRef(w.Path, w.Repo.Base)
	if err != nil {
		return nil, err
	}
	args := append([]string{"diff", "--merge-base", base}, diffFlags...)
	args = append(args, "--submodule=short", "-M", "--")
	raw, err := g.run(w.Path, 0, args...)
	if err != nil {
		return nil, err
	}
	out, err := g.run(w.Path, 0, "ls-files", "--others", "--exclude-standard", "-z")
	if err != nil {
		return nil, err
	}
	var untracked []string
	for _, p := range bytes.Split(out, []byte{0}) {
		// A nested repository shows as its folder, with a trailing slash;
		// its files are its own.
		if len(p) > 0 && p[len(p)-1] != '/' {
			untracked = append(untracked, string(p))
		}
	}
	parts, err := g.untrackedDiffs(w.Path, untracked)
	if err != nil {
		return nil, err
	}
	for _, p := range parts {
		raw = append(raw, p...)
	}
	return diff.Parse(raw)
}

// untrackedDiffs diffs each untracked file against /dev/null, a few at a
// time, and returns the diffs in the files' order. A file that is gone by
// the time it is read is left out: the agent may have deleted it meanwhile.
func (g *Git) untrackedDiffs(dir string, files []string) ([][]byte, error) {
	out := make([][]byte, len(files))
	errs := make([]error, len(files))
	workers := min(runtime.NumCPU(), 8, len(files))
	next := make(chan int)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := range next {
				out[i], errs[i] = g.untrackedDiff(dir, files[i])
			}
		}()
	}
	for i := range files {
		next <- i
	}
	close(next)
	wg.Wait()
	return out, errors.Join(errs...)
}

func (g *Git) untrackedDiff(dir, file string) ([]byte, error) {
	args := append([]string{"diff", "--no-index"}, diffFlags...)
	args = append(args, "--", os.DevNull, file)
	raw, err := g.run(dir, 0, args...)
	// --no-index exits 1 when the files differ, which a new file always does.
	var ge *gitError
	if errors.As(err, &ge) && ge.exitCode() == 1 {
		return raw, nil
	}
	if err != nil {
		if _, statErr := os.Lstat(filepath.Join(dir, file)); errors.Is(statErr, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	return raw, nil
}
