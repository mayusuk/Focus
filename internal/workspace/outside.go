package workspace

import (
	"errors"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/diff"
)

// Compared says what the diff of an outside session is compared with.
type Compared struct {
	// With is the base branch: "origin/main", or "main" when origin doesn't
	// have it. It is empty when the diff has only uncommitted changes, and Why
	// then says why.
	With string
	// Fetched says that With is origin's, as last fetched.
	Fetched bool
	// OnBase says that the base branch itself is checked out.
	OnBase bool
	Why    Uncommitted
	// Base is the base branch's own name; empty when none is known.
	Base string
}

// Uncommitted is why a diff has only uncommitted changes.
type Uncommitted int

const (
	// NotOnly: it has the commits since the base branch too.
	NotOnly Uncommitted = iota
	// NoCommits: the branch has no commit yet, so every file is new.
	NoCommits
	// NoBase: no base branch is configured, and the repository has no
	// origin/HEAD.
	NoBase
	// BaseMissing: the configured base branch isn't in the repository.
	BaseMissing
	// BaseIsLocal: the base branch itself is checked out, and origin doesn't
	// have it.
	BaseIsLocal
	// Unrelated: the branch shares no commit with the base branch, as can be
	// in a shallow clone.
	Unrelated
)

// outsidePlaceTimeout bounds each git call of OutsidePlace. Nothing waits for
// it as an agent's hook does for Place.
const outsidePlaceTimeout = 10 * time.Second

// OutsidePlace is Place for the Diff view, which can wait longer.
func (g *Git) OutsidePlace(dir string) (Place, error) { return g.place(dir, outsidePlaceTimeout) }

// OutsideDiff returns the changes in p, where a session started outside Focus
// works, and what they are compared with: the merge base with base, or with
// the branch origin/HEAD names when base is empty. Where there is nothing to
// compare with, it has the uncommitted changes alone. Like Diff, it includes
// untracked files, and leaves the worktree and its index alone (SC-006).
func (g *Git) OutsideDiff(p Place, base string) (*diff.UnifiedDiff, Compared, error) {
	c, from, err := g.compare(p, base)
	if err != nil {
		return nil, Compared{}, err
	}
	d, err := g.diffFrom(p.Worktree, from)
	if err != nil {
		return nil, Compared{}, err
	}
	return d, c, nil
}

// compare works out what to compare p with, and the commit or tree that is.
func (g *Git) compare(p Place, base string) (c Compared, from string, err error) {
	dir := p.Worktree
	hasCommit, err := g.refExists(dir, "HEAD")
	if err != nil {
		return c, "", err
	}
	if !hasCommit {
		// The empty tree, whose ID depends on the repository's hash. Without
		// -w this only prints it.
		out, err := g.runWith(dir, 0, nil, []byte{}, "hash-object", "-t", "tree", "--stdin")
		return Compared{Why: NoCommits}, strings.TrimSpace(string(out)), err
	}
	ref := ""
	if base != "" {
		ref, err = g.findBase(dir, base)
	} else if ref, err = g.originHead(dir); err == nil && ref == "" {
		return Compared{Why: NoBase}, "HEAD", nil
	}
	if err != nil {
		return c, "", err
	}
	if base == "" {
		base = strings.TrimPrefix(ref, "refs/remotes/origin/")
	}
	c = Compared{Base: base, OnBase: p.Branch == base}
	switch {
	case ref == "":
		c.Why = BaseMissing
		return c, "HEAD", nil
	case c.OnBase && ref == "refs/heads/"+base:
		c.Why = BaseIsLocal
		return c, "HEAD", nil
	}
	from, err = g.runString(dir, "merge-base", ref, "HEAD")
	var ge *gitError
	if errors.As(err, &ge) && ge.exitCode() == 1 {
		c.Why = Unrelated
		return c, "HEAD", nil
	}
	if err != nil {
		return c, "", err
	}
	c.With = base
	if strings.HasPrefix(ref, "refs/remotes/") {
		c.With, c.Fetched = "origin/"+base, true
	}
	return c, from, nil
}

// originHead is the full ref of the branch origin/HEAD names, or empty when it
// isn't set or names a branch that is gone.
func (g *Git) originHead(dir string) (string, error) {
	ref, err := g.runString(dir, "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	var ge *gitError
	if errors.As(err, &ge) && ge.exitCode() == 1 {
		return "", nil
	}
	if err != nil || !strings.HasPrefix(ref, "refs/remotes/origin/") {
		return "", err
	}
	ok, err := g.refExists(dir, ref)
	if err != nil || !ok {
		return "", err
	}
	return ref, nil
}
