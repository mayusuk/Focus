package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
)

// RemovalCheck is what removing a worktree and its branch would lose: what
// Focus asks the developer from, and what Remove refuses on.
type RemovalCheck struct {
	// WorktreeGone says the worktree's folder no longer exists.
	WorktreeGone bool
	// Uncommitted are the staged, unstaged and untracked files, relative to
	// the worktree. An untracked repository is one entry, its folder.
	Uncommitted []string
	// DetachedCommits counts the commits a detached HEAD holds that are on no
	// local branch, and on no remote branch that its remote has just confirmed.
	DetachedCommits int
	// DetachedCantTell says why some of DetachedCommits may be on a remote
	// after all: it wraps ErrStale when one could not be reached. Nil when
	// they are known to be on none.
	DetachedCantTell error
	// InProgress names what git is in the middle of: merge, rebase, am,
	// cherry-pick, revert or bisect.
	InProgress []string
	// Ignored counts the files git ignores. They go with the worktree and
	// don't block its removal.
	Ignored int

	// BranchHead is the branch's commit; empty when the branch is gone.
	BranchHead string
	// Unpushed counts the branch's commits that are on no remote-tracking
	// branch, not in the base branch and not in the merged pull request's
	// head. When CantTell is set it is only the count from what was last
	// fetched, and 0 doesn't mean there are none.
	Unpushed int
	// CantTell says why Unpushed can't be relied on; nil when it can. It
	// wraps ErrStale when a remote could not be reached.
	CantTell error
	// CheckedOutAt is another worktree that has the branch checked out, so
	// Remove keeps the branch. Empty when there is none.
	CheckedOutAt string
	// OtherBranches are the other local branches that were checked out in the
	// worktree, except the base branch. Remove leaves them alone.
	OtherBranches []string
}

// HasUncommitted says whether the worktree has work that is committed on no
// branch, which Remove never deletes.
func (c RemovalCheck) HasUncommitted() bool {
	return len(c.Uncommitted) > 0 || c.DetachedCommits > 0 || len(c.InProgress) > 0
}

// Pushed says whether every commit of the branch is known to be elsewhere,
// so deleting the branch loses nothing.
func (c RemovalCheck) Pushed() bool { return c.CantTell == nil && c.Unpushed == 0 }

// errNotAsked is why a check that asked no remote can't tell.
var errNotAsked = errors.New("the remote was not asked")

// CheckRemoval says what removing the worktree and its branch would lose. It
// changes nothing in the worktree or in any local branch; it may fetch the
// branch and the base branch, within FetchTimeout in all. mergedHead is the
// head of the branch's pull request when that has merged, and empty
// otherwise. A path Remove would refuse gives a NotRemovableError.
func (g *Git) CheckRemoval(w Worktree, mergedHead string) (RemovalCheck, error) {
	check, _, err := g.checkRemoval(w, mergedHead, true)
	return check, err
}

// checkRemoval is CheckRemoval, and also returns git's entry for the
// worktree, nil when it has none. The remotes are asked when askRemote is set
// and the branch exists, and always when a detached HEAD holds commits on no
// local branch, since those go with the worktree. They are asked first, so
// that the worktree is read as late as possible.
func (g *Git) checkRemoval(w Worktree, mergedHead string, askRemote bool) (RemovalCheck, *linkedTree, error) {
	var c RemovalCheck
	fail := func(err error) (RemovalCheck, *linkedTree, error) { return RemovalCheck{}, nil, err }
	repo := w.Repo.Path

	if name, err := g.runString(repo, "check-ref-format", "--branch", w.Branch); err != nil {
		return fail(fmt.Errorf("%q is not a branch name: %w", w.Branch, err))
	} else if name != w.Branch { // such as @{-1}
		return fail(fmt.Errorf("%q is not a branch name", w.Branch))
	}
	if err := g.underRoot(w.Path); err != nil {
		return fail(err)
	}
	target, _, err := g.findTarget(w)
	if err != nil {
		return fail(err)
	}
	branches, err := g.refs(repo, "refs/heads")
	if err != nil {
		return fail(err)
	}
	// Nothing is at stake when the branch is gone.
	var stakes []stake
	if branch, ok := branches["refs/heads/"+w.Branch]; ok {
		st := stake{tip: branch.commit}
		if base, ok := branches["refs/heads/"+w.Repo.Base]; ok {
			st.held = []string{base.commit}
		}
		stakes = append(stakes, st)
	} else {
		askRemote = false
	}
	if target != nil && target.detached && target.head != "" {
		st := stake{tip: target.head, held: commitsOf(branches)}
		loose, err := g.countCommits(repo, st.tip, st.held)
		if err != nil {
			return fail(err)
		}
		if loose > 0 {
			stakes = append(stakes, st)
			askRemote = true
		}
	}
	var heads remoteHeads
	stale := errNotAsked
	if askRemote {
		if heads, stale, err = g.askRemotes(w, stakes); err != nil {
			return fail(err)
		}
	}
	c.CantTell = stale

	target, trees, err := g.findTarget(w)
	if err != nil {
		return fail(err)
	}
	if branches, err = g.refs(repo, "refs/heads"); err != nil {
		return fail(err)
	}
	remote, err := g.liveTracking(repo, heads)
	if err != nil {
		return fail(err)
	}

	c.WorktreeGone = !exists(w.Path)
	if target != nil {
		if err := g.checkWork(w, target, branches, heads, &c); err != nil {
			return fail(err)
		}
		if c.DetachedCommits > 0 {
			c.DetachedCantTell = stale
		}
	}

	branch, ok := branches["refs/heads/"+w.Branch]
	if !ok {
		c.CantTell = nil
		return c, target, nil
	}
	if branch.symbolic {
		return fail(fmt.Errorf("the branch %s is a symbolic ref to another branch", w.Branch))
	}
	c.BranchHead = branch.commit
	c.CheckedOutAt = checkedOutAt(trees, w.Branch, target)
	not := remote
	if base, ok := branches["refs/heads/"+w.Repo.Base]; ok {
		not = append(slices.Clone(remote), base.commit)
	}
	if mergedHead != "" {
		known := false
		if isHex(mergedHead) {
			if known, err = g.refExists(repo, mergedHead); err != nil {
				return fail(err)
			}
		}
		if known {
			not = append(slices.Clone(not), mergedHead)
		} else if c.CantTell == nil {
			c.CantTell = fmt.Errorf("the merged pull request's head %s is not in the repository", mergedHead)
		}
	}
	if c.Unpushed, err = g.countCommits(repo, c.BranchHead, not); err != nil {
		return fail(err)
	}
	return c, target, nil
}

// checkWork fills in what the worktree itself holds.
func (g *Git) checkWork(w Worktree, target *linkedTree, branches map[string]ref, heads remoteHeads, c *RemovalCheck) error {
	var err error
	if target.detached && target.head != "" {
		// Only what a remote has just confirmed counts: nobody is asked before
		// these commits go, and HEAD may have moved since the remotes were.
		tracking, err := g.refs(w.Repo.Path, "refs/remotes")
		if err != nil {
			return err
		}
		not := append(commitsOf(branches), heads.confirmed(tracking)...)
		if c.DetachedCommits, err = g.countCommits(w.Repo.Path, target.head, not); err != nil {
			return err
		}
	}
	visited := []string{strings.TrimPrefix(target.branch, "refs/heads/")}
	if !c.WorktreeGone {
		c.InProgress = inProgress(target.admin)
		if c.Uncommitted, err = g.uncommitted(w.Path, target.admin); err != nil {
			return err
		}
		out, warned, err := g.runWarn(w.Path, 0, nil, nil, "ls-files", "--others", "--ignored", "--exclude-standard", "-z")
		if err != nil {
			return err
		}
		if err := unreadable(w.Path, warned); err != nil {
			return err
		}
		c.Ignored = bytes.Count(out, []byte{0})
		visited = append(visited, g.checkedOutBefore(w.Path)...)
	}
	for _, name := range visited {
		if _, ok := branches["refs/heads/"+name]; ok && name != w.Branch && name != w.Repo.Base {
			c.OtherBranches = append(c.OtherBranches, name)
		}
	}
	slices.Sort(c.OtherBranches)
	c.OtherBranches = slices.Compact(c.OtherBranches)
	return nil
}

// uncommitted lists the staged, unstaged and untracked files, whatever the
// developer's config leaves out of git status. It also finds changes in files
// the index marks assume-unchanged or skip-worktree, which git status, and
// so git worktree remove, passes over.
func (g *Git) uncommitted(dir, admin string) ([]string, error) {
	out, err := g.run(dir, 0, "ls-files", "-v", "--stage", "-z")
	if err != nil {
		return nil, err
	}
	var hidden []byte
	for _, e := range strings.Split(string(out), "\x00") {
		// "H 100644 <object> <stage>\t<path>"
		info, path, ok := strings.Cut(e, "\t")
		if !ok || len(info) < 2 {
			continue
		}
		if strings.HasPrefix(info[2:], "160000 ") {
			return nil, &NotRemovableError{Path: dir, Reason: "it has submodules, which git won't remove without force"}
		}
		// A skip-worktree file that isn't there is a sparse checkout's.
		assumed := info[0] >= 'a' && info[0] <= 'z'
		skipped := info[0] == 'S' || info[0] == 's'
		if assumed && !skipped || skipped && exists(filepath.Join(dir, path)) {
			hidden = append(append(hidden, path...), 0)
		}
	}

	var env []string
	if len(hidden) > 0 {
		tmp, err := os.MkdirTemp("", "focus-remove-")
		if err != nil {
			return nil, err
		}
		defer os.RemoveAll(tmp)
		index := filepath.Join(tmp, "index")
		if err := copyIndex(filepath.Join(admin, "index"), index); err != nil {
			return nil, err
		}
		env = []string{"GIT_INDEX_FILE=" + index}
		for _, flag := range []string{"--no-assume-unchanged", "--no-skip-worktree"} {
			if _, err := g.runWith(dir, 0, env, hidden, "-c", "core.splitIndex=false", "update-index", flag, "-z", "--stdin"); err != nil {
				return nil, err
			}
		}
	}
	out, warned, err := g.runWarn(dir, 0, env, nil, "-c", "core.fsmonitor=false", "status", "--porcelain", "-z",
		"--untracked-files=all", "--ignore-submodules=none", "--no-renames")
	if err != nil {
		return nil, err
	}
	if err := unreadable(dir, warned); err != nil {
		return nil, err
	}
	var files []string
	for _, e := range strings.Split(string(out), "\x00") {
		if len(e) > 3 { // "XY <path>"
			files = append(files, e[3:])
		}
	}
	return files, nil
}

// unreadable refuses the worktree at dir when git warned that it could not
// look into one of its folders. Git leaves such a folder out of its listing
// and still succeeds, and git worktree remove would delete everything else
// before it failed on it.
func unreadable(dir, warned string) error {
	for _, line := range lines(warned) {
		if _, what, ok := strings.Cut(line, "could not open directory "); ok {
			return &NotRemovableError{Path: dir, Reason: "git can't read a folder in it: " + what}
		}
	}
	return nil
}

// inProgress names what git is in the middle of in the worktree whose git
// folder is admin.
func inProgress(admin string) []string {
	has := func(name string) bool { return exists(filepath.Join(admin, name)) }
	var ops []string
	if has("MERGE_HEAD") {
		ops = append(ops, "merge")
	}
	switch {
	case has("rebase-apply/applying"):
		ops = append(ops, "am")
	case has("rebase-merge"), has("rebase-apply"):
		ops = append(ops, "rebase")
	}
	pick, revert := has("CHERRY_PICK_HEAD"), has("REVERT_HEAD")
	if !pick && !revert && has("sequencer") {
		// Several commits, stopped between two of them.
		todo, _ := os.ReadFile(filepath.Join(admin, "sequencer", "todo"))
		revert = bytes.HasPrefix(todo, []byte("revert"))
		pick = !revert
	}
	if pick {
		ops = append(ops, "cherry-pick")
	}
	if revert {
		ops = append(ops, "revert")
	}
	if has("BISECT_LOG") {
		ops = append(ops, "bisect")
	}
	return ops
}

// checkedOutBefore lists what the worktree's reflog says was checked out in
// it: branches and commits. It is only for telling the developer, so a reflog
// that can't be read gives none.
func (g *Git) checkedOutBefore(dir string) []string {
	out, err := g.runString(dir, "log", "--walk-reflogs", "--format=%gs", "HEAD", "--")
	if err != nil {
		return nil
	}
	var names []string
	for _, line := range lines(out) {
		if move, ok := strings.CutPrefix(line, "checkout: moving from "); ok {
			from, to, _ := strings.Cut(move, " to ")
			names = append(names, from, to)
		}
	}
	return names
}

// ref is what a branch or remote-tracking ref points at.
type ref struct {
	commit   string
	symbolic bool
}

// refs reads the refs under prefix, by full name.
func (g *Git) refs(dir, prefix string) (map[string]ref, error) {
	out, err := g.runString(dir, "for-each-ref", "--format=%(refname) %(objectname) %(symref)", prefix)
	if err != nil {
		return nil, err
	}
	refs := map[string]ref{}
	for _, line := range lines(out) {
		if f := strings.Fields(line); len(f) >= 2 {
			refs[f[0]] = ref{commit: f[1], symbolic: len(f) > 2}
		}
	}
	return refs, nil
}

// commitsOf lists the commits that refs point at.
func commitsOf(refs map[string]ref) []string {
	var commits []string
	for _, r := range refs {
		commits = append(commits, r.commit)
	}
	return commits
}

// countCommits counts the commits reachable from head and from none of not.
// They go through standard input, since a repository can have thousands of
// remote branches.
func (g *Git) countCommits(dir, head string, not []string) (int, error) {
	out, err := g.runWith(dir, 0, nil, revs(head, not), "rev-list", "--count", "--stdin")
	if err != nil {
		return 0, err
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("git rev-list --count printed %q", out)
	}
	return n, nil
}

// revs is rev-list's standard input for the commits reachable from head and
// from none of not.
func revs(head string, not []string) []byte {
	in := []byte(head + "\n")
	for _, n := range not {
		in = append(in, "^"+n+"\n"...)
	}
	return in
}

// remoteHeads is, for each remote that answered, the branches it has now,
// with their commits.
type remoteHeads map[string]map[string]string

// confirmed lists the commits of the remote-tracking refs that are where the
// remote has just said its branch is.
func (h remoteHeads) confirmed(tracking map[string]ref) []string {
	var commits []string
	for remote, has := range h {
		for name, commit := range has {
			if r, ok := tracking["refs/remotes/"+remote+"/"+name]; ok && !r.symbolic && r.commit == commit {
				commits = append(commits, commit)
			}
		}
	}
	return commits
}

// stake is commits the removal could lose: those reachable from tip and from
// none of held, the local commits that stay.
type stake struct {
	tip  string
	held []string
}

// askRemotes asks the remotes that may hold the session's branch, or other
// commits at stake, which branches they have, and fetches that branch and the
// base branch where they moved: origin, the branch's upstream, any remote it
// was seen on, and any whose remote-tracking refs, of whatever name, hold
// commits at stake that the others are not known to have. Another branch that
// moved there is fetched too, when its remote-tracking ref holds commits at
// stake that are nowhere else. All of it together takes FetchTimeout at most.
// stale is set, and wraps ErrStale, when a remote didn't answer.
func (g *Git) askRemotes(w Worktree, stakes []stake) (heads remoteHeads, stale, err error) {
	repo := w.Repo.Path
	out, err := g.runString(repo, "remote")
	if err != nil {
		return nil, nil, err
	}
	tracking, err := g.refs(repo, "refs/remotes")
	if err != nil {
		return nil, nil, err
	}
	at := w
	if !exists(w.Path) {
		at.Path = repo
	}
	upRemote, upName := g.upstream(at)

	heads = remoteHeads{}
	deadline := time.Now().Add(g.fetchTimeout())
	ask := func(args ...string) ([]byte, error) {
		left := time.Until(deadline)
		if left <= 0 {
			return nil, fmt.Errorf("%w after %v", context.DeadlineExceeded, g.fetchTimeout())
		}
		return g.run(repo, left, args...)
	}
	askRemote := func(remote string) {
		prefix := "refs/remotes/" + remote + "/"
		raw, err := ask("ls-remote", "--heads", remote)
		if err != nil {
			stale = fmt.Errorf("%w: %v", ErrStale, err)
			return
		}
		has := map[string]string{}
		for _, line := range lines(string(raw)) {
			if commit, name, ok := strings.Cut(line, "\t"); ok {
				has[strings.TrimPrefix(name, "refs/heads/")] = commit
			}
		}
		heads[remote] = has

		want := []string{w.Branch}
		if remote == upRemote {
			want = append(want, upName)
		}
		if remote == "origin" {
			want = append(want, w.Repo.Base)
		}
		slices.Sort(want)
		fetch := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-auto-gc", remote}
		n := len(fetch)
		for _, name := range slices.Compact(want) {
			if commit, ok := has[name]; ok && tracking[prefix+name].commit != commit {
				fetch = append(fetch, "+refs/heads/"+name+":"+prefix+name)
			}
		}
		if len(fetch) > n {
			if _, err := ask(fetch...); err != nil {
				stale = fmt.Errorf("%w: %v", ErrStale, err)
			}
		}
	}
	var others []string
	for _, remote := range lines(out) {
		_, seen := tracking["refs/remotes/"+remote+"/"+w.Branch]
		if remote == "origin" || remote == upRemote || seen {
			askRemote(remote)
		} else {
			others = append(others, remote)
		}
	}

	// What was last fetched from the others is no proof that they still have
	// the commits, so each one that would count is asked as well.
	holding, err := g.doubtfulHolders(repo, stakes, heads, others)
	if err != nil {
		return nil, nil, err
	}
	for _, remote := range others {
		if len(holding[remote]) > 0 {
			askRemote(remote)
		}
	}

	moved, err := g.doubtfulHolders(repo, stakes, heads, nil)
	if err != nil {
		return nil, nil, err
	}
	for remote, names := range moved {
		fetch := []string{"fetch", "--quiet", "--no-tags", "--no-write-fetch-head", "--no-auto-gc", remote}
		for _, name := range names {
			fetch = append(fetch, "+refs/heads/"+name+":refs/remotes/"+remote+"/"+name)
		}
		if _, err := ask(fetch...); err != nil {
			stale = fmt.Errorf("%w: %v", ErrStale, err)
		}
	}
	return heads, stale, nil
}

// doubtfulHolders lists, by remote, the branches whose remote-tracking ref may
// be out of date and holds commits at stake that no ref a remote has just
// confirmed has. In doubt are the refs of a branch that is at another commit on
// its remote, where only a fetch can say whether the remote still has those
// commits, and every ref of the remotes in unasked.
func (g *Git) doubtfulHolders(repo string, stakes []stake, heads remoteHeads, unasked []string) (map[string][]string, error) {
	tracking, err := g.refs(repo, "refs/remotes")
	if err != nil {
		return nil, err
	}
	type head struct{ remote, name string }
	doubtful := map[string]head{} // by remote-tracking ref
	for remote, has := range heads {
		for name, commit := range has {
			full := "refs/remotes/" + remote + "/" + name
			if r, ok := tracking[full]; ok && !r.symbolic && r.commit != commit {
				doubtful[full] = head{remote, name}
			}
		}
	}
	for _, remote := range unasked {
		for full, r := range tracking {
			if name, ok := strings.CutPrefix(full, "refs/remotes/"+remote+"/"); ok && !r.symbolic {
				doubtful[full] = head{remote, name}
			}
		}
	}
	if len(doubtful) == 0 {
		return nil, nil
	}

	current := heads.confirmed(tracking)
	var contains []string
	for _, st := range stakes {
		not := append(slices.Clone(st.held), current...)
		out, err := g.runWith(repo, 0, nil, revs(st.tip, not), "rev-list", "--parents", "--stdin")
		if err != nil {
			return nil, err
		}
		// Each line is a commit and its parents. A ref that holds any of the
		// commits also holds one whose parents are not among them, so asking
		// about those is enough.
		atStake := map[string]bool{}
		for _, line := range lines(string(out)) {
			commit, _, _ := strings.Cut(line, " ")
			atStake[commit] = true
		}
		for _, line := range lines(string(out)) {
			f := strings.Fields(line)
			if !slices.ContainsFunc(f[1:], func(parent string) bool { return atStake[parent] }) {
				contains = append(contains, "--contains="+f[0])
			}
		}
	}
	if len(contains) == 0 {
		return nil, nil
	}
	args := append([]string{"for-each-ref", "--format=%(refname)"}, contains...)
	holders, err := g.runString(repo, append(args, "refs/remotes")...)
	if err != nil {
		return nil, err
	}
	names := map[string][]string{}
	for _, full := range lines(holders) {
		if h, ok := doubtful[full]; ok {
			names[h.remote] = append(names[h.remote], h.name)
		}
	}
	return names, nil
}

// liveTracking lists the commits of the remote-tracking refs that stand for
// a branch on a remote. It leaves out the refs a remote's deleted branches
// left behind, where the remote answered, and those of a remote the
// repository no longer has.
func (g *Git) liveTracking(repo string, heads remoteHeads) ([]string, error) {
	out, err := g.runString(repo, "remote")
	if err != nil {
		return nil, err
	}
	tracking, err := g.refs(repo, "refs/remotes")
	if err != nil {
		return nil, err
	}
	var commits []string
	for _, remote := range lines(out) {
		has, answered := heads[remote]
		for full, r := range tracking {
			name, ok := strings.CutPrefix(full, "refs/remotes/"+remote+"/")
			if !ok || r.symbolic {
				continue
			}
			if _, there := has[name]; there || !answered {
				commits = append(commits, r.commit)
			}
		}
	}
	return commits, nil
}
