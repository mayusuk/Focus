package workspace

import (
	"errors"
	"path/filepath"
	"strings"
	"time"
)

// Place is where in git a folder is. It is zero for a folder outside git.
type Place struct {
	// Worktree is the top folder of the worktree the folder is in.
	Worktree string
	// Checkout is the main checkout that worktree belongs to: Worktree itself
	// when it is the main one, or when the repository is bare and has none.
	Checkout string
	// Branch is the branch checked out there; empty when HEAD is detached.
	Branch string
}

// placeTimeout bounds each git call of Place, which an agent's hook waits
// for.
const placeTimeout = time.Second

// Place finds where in git dir is, from local files only. A folder outside
// git, or inside a git folder rather than a worktree, is a zero Place and no
// error.
func (g *Git) Place(dir string) (Place, error) { return g.place(dir, placeTimeout) }

// place is Place with timeout for each git call.
func (g *Git) place(dir string, timeout time.Duration) (Place, error) {
	// All in one call where it can be: starting git is most of what this costs.
	out, err := g.run(dir, timeout, "rev-parse", "--show-toplevel", "--git-dir", "--git-common-dir",
		"--symbolic-full-name", "HEAD")
	var ge *gitError
	if errors.As(err, &ge) && (strings.Contains(ge.stderr, "not a git repository") ||
		strings.Contains(ge.stderr, "must be run in a work tree")) {
		return Place{}, nil
	}
	ls := lines(string(out))
	head := ""
	switch {
	case err == nil && len(ls) == 4:
		head = ls[3]
	case err != nil && ge.exitCode() == 128 && len(ls) >= 3 && filepath.IsAbs(ls[0]):
		// On a branch with no commit, HEAD names nothing yet; its name is
		// there all the same.
		name, err := g.run(dir, timeout, "symbolic-ref", "--quiet", "HEAD")
		if err != nil {
			return Place{}, err
		}
		head = strings.TrimSpace(string(name))
	case err != nil:
		return Place{}, err
	default:
		return Place{}, errors.New("git rev-parse printed no worktree, git folder, common folder and HEAD")
	}
	p := Place{Worktree: ls[0], Checkout: ls[0]}
	// A detached HEAD is just "HEAD".
	if branch, ok := strings.CutPrefix(head, "refs/heads/"); ok {
		p.Branch = branch
	}
	if !sameFolder(absolute(dir, ls[1]), absolute(dir, ls[2])) {
		// A linked worktree: git lists the main one first.
		list, err := g.run(dir, timeout, "worktree", "list", "--porcelain")
		if err != nil {
			return Place{}, err
		}
		first, _, _ := strings.Cut(string(list), "\n\n")
		if main, ok := strings.CutPrefix(lines(first)[0], "worktree "); ok && !strings.Contains(first, "\nbare") {
			p.Checkout = main
		}
	}
	return p, nil
}

// absolute is p, which git printed in dir and may be relative to it, as an
// absolute path.
func absolute(dir, p string) string {
	if filepath.IsAbs(p) {
		return p
	}
	return filepath.Join(dir, p)
}
