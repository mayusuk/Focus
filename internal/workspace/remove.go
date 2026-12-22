package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// RemoveOptions is what the caller of Remove knows and the repository
// doesn't.
type RemoveOptions struct {
	// MergedHead is the head commit of the branch's pull request when that
	// has merged, and empty otherwise. Commits in it are not unpushed, so a
	// squash-merged branch goes without a question.
	MergedHead string
	// LoseCommit is the branch's commit the developer agreed to lose, as
	// RemovalCheck.BranchHead gave it: the full commit ID. It allows deleting
	// a branch with unpushed commits only while the branch is still there.
	LoseCommit string
}

// Removed says what Remove did.
type Removed struct {
	// Worktree and Branch say what this call removed. Each is false for one
	// that was already gone, or that stays.
	Worktree bool
	Branch   bool
	// BranchKept says why the branch stays although the caller asked for it
	// to go: another worktree has it checked out. Empty otherwise.
	BranchKept string
	// OtherBranches are the other local branches that were checked out in the
	// worktree, such as ones the agent made. They are left alone.
	OtherBranches []string
}

// UncommittedError is Remove refusing because the worktree has work that is
// committed on no branch. Nothing was removed.
type UncommittedError struct{ Check RemovalCheck }

func (e *UncommittedError) Error() string {
	return "the worktree has " + e.Check.UncommittedText() + ", so it was not removed"
}

// UncommittedText names the work HasUncommitted finds: "3 uncommitted files, a
// merge in progress". Empty when there is none.
func (c RemovalCheck) UncommittedText() string {
	var what []string
	if n := len(c.Uncommitted); n > 0 {
		what = append(what, count(n, "uncommitted file"))
	}
	if n := c.DetachedCommits; n > 0 {
		loose := count(n, "commit") + " on no branch"
		if c.DetachedCantTell != nil {
			loose = fmt.Sprintf("%s on a detached HEAD that may be on no branch (%v)", count(n, "commit"), c.DetachedCantTell)
		}
		what = append(what, loose)
	}
	for _, op := range c.InProgress {
		what = append(what, "a "+op+" in progress")
	}
	return strings.Join(what, ", ")
}

// UnpushedError is Remove refusing to delete a branch because its commits
// are, or may be, nowhere else. Nothing was removed.
type UnpushedError struct {
	Check  RemovalCheck
	Branch string
	// Agreed is the LoseCommit the caller passed, which is not the branch's
	// commit now. Empty when it passed none.
	Agreed string
}

func (e *UnpushedError) Error() string {
	msg := fmt.Sprintf("the branch %s has %s on no remote", e.Branch, count(e.Check.Unpushed, "commit"))
	if e.Check.CantTell != nil {
		msg = fmt.Sprintf("can't tell whether the branch %s has unpushed commits: %v", e.Branch, e.Check.CantTell)
	}
	if e.Agreed != "" {
		msg += fmt.Sprintf(" (it is at %s now, not at %s as agreed)", e.Check.BranchHead, e.Agreed)
	}
	return msg + ", so nothing was removed"
}

// NotRemovableError is a refusal because of what the path is, rather than
// the work in it: not a worktree of the session's repository under Root, or
// one that git or Focus won't remove. Nothing was removed.
type NotRemovableError struct{ Path, Reason string }

func (e *NotRemovableError) Error() string {
	return fmt.Sprintf("won't remove %s: %s", e.Path, e.Reason)
}

// Refusal is the error Remove gives for worktree w when it finds check c, or
// nil when it would go ahead. A caller that has something to do before the
// removal, such as stopping the agent, asks it first.
func (c RemovalCheck) Refusal(w Worktree, withBranch bool, loseCommit string) error {
	if withBranch && w.Branch == w.Repo.Base {
		return fmt.Errorf("won't delete %s: it is the repo's base branch", w.Branch)
	}
	if c.HasUncommitted() {
		return &UncommittedError{Check: c}
	}
	deleteBranch := withBranch && c.BranchHead != "" && c.CheckedOutAt == ""
	if deleteBranch && !c.Pushed() && loseCommit != c.BranchHead {
		return &UnpushedError{Check: c, Branch: w.Branch, Agreed: loseCommit}
	}
	return nil
}

func count(n int, what string) string {
	if n == 1 {
		return "1 " + what
	}
	return fmt.Sprintf("%d %ss", n, what)
}

// Remove deletes a session's worktree and, when withBranch is set, its local
// branch (FR-048, FR-049). It makes CheckRemoval's check again itself, and
// refuses before it changes anything:
//
//   - with an UncommittedError, when the worktree has uncommitted work;
//   - with an UnpushedError, when withBranch is set and the branch has
//     unpushed commits, or that can't be told, and opts.LoseCommit isn't the
//     commit the branch is at;
//   - with a NotRemovableError, when the path isn't a worktree it may remove.
//
// The worktree goes with `git worktree remove`, never with --force, so git
// checks once more that it is clean, and Focus deletes no folder itself. The
// branch goes only while it is still at the commit just checked, and stays
// when another worktree has it checked out.
//
// Without withBranch a remote is asked only when a detached HEAD holds commits
// on no local branch, since no other commit is at stake.
//
// It can be run again: a worktree or branch that is already gone counts as
// removed. An error after the worktree went comes with Removed.Worktree set,
// and another call finishes the job.
func (g *Git) Remove(w Worktree, withBranch bool, opts RemoveOptions) (Removed, error) {
	var done Removed
	check, target, err := g.checkRemoval(w, opts.MergedHead, withBranch)
	if err != nil {
		return done, err
	}
	if err := check.Refusal(w, withBranch, opts.LoseCommit); err != nil {
		return done, err
	}
	done.OtherBranches = check.OtherBranches

	if target != nil {
		// git's own check runs git status, which leaves untracked files out
		// when status.showUntrackedFiles says so; this makes it look.
		_, err := g.run(w.Repo.Path, 0, "-c", "status.showUntrackedFiles=all", "-c", "core.fsmonitor=false",
			"worktree", "remove", "--", target.path)
		if err != nil {
			// The agent may have written since the check.
			if again, _, checkErr := g.checkRemoval(w, opts.MergedHead, false); checkErr == nil && again.HasUncommitted() {
				return Removed{}, &UncommittedError{Check: again}
			}
			return Removed{}, err
		}
		done.Worktree = true
	}
	if !withBranch {
		return done, nil
	}

	if check.BranchHead != "" {
		// Asked again, since someone may have checked it out meanwhile.
		trees, err := g.worktrees(w.Repo.Path)
		if err != nil {
			return done, err
		}
		if at := checkedOutAt(trees, w.Branch, nil); at != "" {
			done.BranchKept = "it is checked out in " + at
			return done, nil
		}
		if _, err := g.run(w.Repo.Path, 0, "update-ref", "--no-deref", "-d", "refs/heads/"+w.Branch, check.BranchHead); err != nil {
			return done, fmt.Errorf("the branch %s stays: %w", w.Branch, err)
		}
		done.Branch = true
	}
	return done, g.removeBranchConfig(w.Repo.Path, w.Branch)
}

// removeBranchConfig drops the branch's own section, such as its upstream,
// from the repository's config, as git branch -d does.
func (g *Git) removeBranchConfig(dir, branch string) error {
	_, err := g.run(dir, 0, "config", "--local", "--remove-section", "branch."+branch)
	var ge *gitError
	if errors.As(err, &ge) && strings.Contains(strings.ToLower(ge.stderr), "no such section") {
		return nil
	}
	return err
}

// linkedTree is one entry of `git worktree list`: the main worktree or a
// linked one.
type linkedTree struct {
	path     string // as git lists it
	head     string // the commit; empty on a branch with no commit
	branch   string // the full ref; empty when HEAD is detached
	detached bool
	main     bool
	locked   bool
	// admin is the worktree's own git folder: .git/worktrees/<id>, or the
	// repository's for the main worktree. Empty when it wasn't found.
	admin string
}

// worktrees lists the repository's worktrees, the main one first.
func (g *Git) worktrees(repo string) ([]linkedTree, error) {
	out, err := g.runString(repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	common, err := g.runString(repo, "rev-parse", "--git-common-dir")
	if err != nil {
		return nil, err
	}
	if !filepath.IsAbs(common) {
		common = filepath.Join(repo, common)
	}
	var trees []linkedTree
	for _, line := range lines(out) {
		key, value, _ := strings.Cut(line, " ")
		if key == "worktree" {
			trees = append(trees, linkedTree{path: value, main: len(trees) == 0})
			continue
		}
		if len(trees) == 0 {
			continue
		}
		t := &trees[len(trees)-1]
		switch key {
		case "HEAD":
			if strings.Trim(value, "0") != "" {
				t.head = value
			}
		case "branch":
			t.branch = value
		case "detached":
			t.detached = true
		case "locked":
			t.locked = true
		}
	}
	if len(trees) == 0 {
		return nil, fmt.Errorf("git lists no worktree in %s", repo)
	}

	trees[0].admin = common
	admins, err := os.ReadDir(filepath.Join(common, "worktrees"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	for _, d := range admins {
		admin := filepath.Join(common, "worktrees", d.Name())
		data, err := os.ReadFile(filepath.Join(admin, "gitdir"))
		if err != nil {
			continue
		}
		dotGit := strings.TrimSpace(string(data))
		if !filepath.IsAbs(dotGit) { // worktree.useRelativePaths
			dotGit = filepath.Join(admin, dotGit)
		}
		for i := range trees[1:] {
			t := &trees[i+1]
			if t.admin == "" && sameFolder(filepath.Dir(dotGit), t.path) {
				t.admin = admin
				// git lists a lock only from 2.31.
				t.locked = t.locked || exists(filepath.Join(admin, "locked"))
				break
			}
		}
	}
	return trees, nil
}

// findTarget finds the session's worktree among the repository's, and
// refuses one that Focus must not remove. It returns nil when the worktree is
// gone: no folder, and no entry in git's list. A folder deleted by hand still
// has its entry.
func (g *Git) findTarget(w Worktree) (target *linkedTree, trees []linkedTree, err error) {
	if err := g.underRoot(w.Path); err != nil {
		return nil, nil, err
	}
	trees, err = g.worktrees(w.Repo.Path)
	if err != nil {
		return nil, nil, err
	}
	refuse := func(format string, args ...any) (*linkedTree, []linkedTree, error) {
		return nil, nil, &NotRemovableError{Path: w.Path, Reason: fmt.Sprintf(format, args...)}
	}
	if sameFolder(w.Path, w.Repo.Path) {
		return refuse("it is the repo's own checkout")
	}
	for i := range trees {
		if sameFolder(w.Path, trees[i].path) {
			target = &trees[i]
			break
		}
	}
	there := exists(w.Path)
	switch {
	case target == nil && there:
		return refuse("git doesn't list it as a worktree of %s", w.Repo.Path)
	case target == nil:
		return nil, trees, nil
	case target.main:
		return refuse("it is the repo's main worktree")
	case target.locked:
		return refuse("the worktree is locked")
	case target.admin == "":
		return refuse("its entry under .git/worktrees was not found")
	case !there && !exists(g.Root):
		// Perhaps on a disk that isn't mounted, rather than deleted.
		return refuse("the worktrees folder %s is not there", g.Root)
	case !there:
		return target, trees, nil
	}

	// Without its .git file, git would look at a repository further up.
	out, err := g.runString(w.Path, "rev-parse", "--absolute-git-dir", "--show-toplevel")
	own, top, _ := strings.Cut(out, "\n")
	if err != nil || !sameFolder(own, target.admin) {
		return refuse("its .git file is missing or belongs to another worktree")
	}
	if !sameFolder(top, w.Path) {
		return refuse("git takes another folder for its top")
	}
	// A worktree made in an ignored folder of this one would go with it,
	// uncommitted work and all.
	for i := range trees {
		if t := &trees[i]; t != target && exists(t.path) && inside(t.path, w.Path) {
			return refuse("another worktree, %s, is inside it", t.path)
		}
	}
	if exists(filepath.Join(target.admin, "modules")) {
		return refuse("it has submodules, which git won't remove without force")
	}
	return target, trees, nil
}

// underRoot refuses a path that isn't below Root, or that is reached through
// a symbolic link below it, which could lead to any other folder. It also
// refuses a path with "..": after a link, the system takes that from where
// the link leads, so the path can name another folder than its text says.
func (g *Git) underRoot(path string) error {
	refuse := func(format string, args ...any) error {
		return &NotRemovableError{Path: path, Reason: fmt.Sprintf(format, args...)}
	}
	if g.Root == "" || !filepath.IsAbs(g.Root) {
		return refuse("the worktrees folder %q is not an absolute path", g.Root)
	}
	if !filepath.IsAbs(path) {
		return refuse("it is not an absolute path")
	}
	root, clean := filepath.Clean(g.Root), filepath.Clean(path)
	through := "" // the last link on the way up
	for p := clean; ; p = filepath.Dir(p) {
		fi, err := os.Lstat(p)
		link := err == nil && fi.Mode()&fs.ModeSymlink != 0
		if p == root || !link && sameFolder(p, root) {
			if p == clean {
				return refuse("it is the worktrees folder itself")
			}
			if through != "" {
				return refuse("%s is a symbolic link", through)
			}
			if slices.Contains(strings.Split(path, string(filepath.Separator)), "..") {
				return refuse("the path has .. in it")
			}
			return nil
		}
		if link {
			through = p
		}
		if p == filepath.Dir(p) {
			return refuse("it is not under the worktrees folder %s", g.Root)
		}
	}
}

// sameFolder says whether two paths name the same folder. When either
// doesn't exist, it compares them with their links resolved.
func sameFolder(a, b string) bool {
	ai, errA := os.Stat(a)
	bi, errB := os.Stat(b)
	if errA == nil && errB == nil {
		return os.SameFile(ai, bi)
	}
	return resolve(a) == resolve(b)
}

// exists says whether something is at path. Anything but a clear no counts
// as yes, since what can't be read may still be there.
func exists(path string) bool {
	_, err := os.Lstat(path)
	return !errors.Is(err, fs.ErrNotExist)
}

// checkedOutAt is the path of a worktree other than except that has the
// branch checked out, or will return to it or move it when its rebase or
// bisect ends. Empty when there is none.
func checkedOutAt(trees []linkedTree, branch string, except *linkedTree) string {
	ref := "refs/heads/" + branch
	for i := range trees {
		t := &trees[i]
		if t == except {
			continue
		}
		if t.branch == ref {
			return t.path
		}
		if t.admin == "" {
			continue
		}
		for _, file := range []string{"rebase-merge/head-name", "rebase-merge/update-refs", "rebase-apply/head-name", "BISECT_START"} {
			data, err := os.ReadFile(filepath.Join(t.admin, filepath.FromSlash(file)))
			if err != nil {
				continue
			}
			for _, line := range lines(string(data)) {
				if line == ref || file == "BISECT_START" && line == branch {
					return t.path
				}
			}
		}
	}
	return ""
}
