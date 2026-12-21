package workspace

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// Heads returns the worktree's HEAD and its pushed head, the prompt marks
// (K15). The pushed head is where the branch stands on its upstream, or on
// origin/<branch> when it has none, after fetching it from that remote with
// a short timeout. It is empty when the remote has no such branch, or there
// is no remote.
//
// When the remote can't be reached, pushed is the head last fetched and the
// error wraps ErrStale; local is still set.
func (g *Git) Heads(w Worktree) (local, pushed string, err error) {
	local, err = g.runString(w.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", "", err
	}
	remote, name := g.upstream(w)
	ok, err := g.hasRemote(w.Path, remote)
	if err != nil || !ok {
		return local, "", err
	}
	tracking := "refs/remotes/" + remote + "/" + name
	_, err = g.run(w.Path, g.fetchTimeout(), "fetch", "--quiet", "--no-tags", remote,
		"+refs/heads/"+name+":"+tracking)
	var ge *gitError
	if errors.As(err, &ge) && strings.Contains(ge.stderr, "couldn't find remote ref") {
		return local, "", nil
	}
	fetchErr := err
	if ok, err := g.refExists(w.Path, tracking); err != nil {
		return local, "", err
	} else if ok {
		if pushed, err = g.runString(w.Path, "rev-parse", "--verify", tracking+"^{commit}"); err != nil {
			return local, "", err
		}
	}
	if fetchErr != nil {
		return local, pushed, fmt.Errorf("%w: %v", ErrStale, fetchErr)
	}
	return local, pushed, nil
}

// PushedHead returns the branch's pushed head as this machine last saw it:
// the remote-tracking ref that `git push` and `git fetch` update, read
// without asking the remote, so it is a few local git calls. It is empty
// when nothing has been pushed or fetched for the branch. focus hook uses it
// for the push finish signal, which must not wait on the network (plan.md,
// Finish signals: "Push is a local git read").
func (g *Git) PushedHead(w Worktree) (string, error) {
	remote, name := g.upstream(w)
	out, err := g.run(w.Path, 0, "rev-parse", "--verify", "--quiet", "refs/remotes/"+remote+"/"+name+"^{commit}")
	var ge *gitError
	if errors.As(err, &ge) && ge.exitCode() == 1 {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

// LocalHeads returns the worktree's HEAD and its pushed head as this machine
// last saw it, as PushedHead reads it, without asking the remote. focus hook
// takes these as the prompt mark for a prompt the developer typed while
// attached (plan.md K15), since a hook must not wait on the network.
func (g *Git) LocalHeads(w Worktree) (local, pushed string, err error) {
	local, err = g.runString(w.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return "", "", err
	}
	if pushed, err = g.PushedHead(w); err != nil {
		return local, "", err
	}
	return local, pushed, nil
}

// upstream is the remote and branch name the worktree's branch pushes to:
// its configured upstream when that is a branch on a named remote, and
// otherwise origin and the branch's own name.
func (g *Git) upstream(w Worktree) (remote, name string) {
	remote, name = "origin", w.Branch
	r, err1 := g.runString(w.Path, "config", "--get", "branch."+w.Branch+".remote")
	m, err2 := g.runString(w.Path, "config", "--get", "branch."+w.Branch+".merge")
	if err1 != nil || err2 != nil || r == "" || r == "." || strings.ContainsAny(r, ":/") ||
		!strings.HasPrefix(m, "refs/heads/") {
		return remote, name
	}
	return r, strings.TrimPrefix(m, "refs/heads/")
}

// Ahead says whether the worktree has commits that prHead doesn't, or any
// uncommitted change: staged, unstaged or an untracked file that isn't
// ignored (US4.8). With no prHead, it compares with the base branch instead.
// prHead must be in the repository, which Heads makes sure of for the
// branch's own pushed head.
func (g *Git) Ahead(w Worktree, prHead string) (bool, error) {
	status, err := g.runString(w.Path, "status", "--porcelain", "--untracked-files=normal")
	if err != nil {
		return false, err
	}
	if status != "" {
		return true, nil
	}
	target := prHead
	if target == "" {
		if target, err = g.baseRef(w.Path, w.Repo.Base); err != nil {
			return false, err
		}
	} else {
		if !isHex(prHead) {
			return false, fmt.Errorf("PR head %q is not a commit ID", prHead)
		}
		ok, err := g.refExists(w.Path, prHead)
		if err != nil {
			return false, err
		}
		if !ok {
			return false, fmt.Errorf("PR head %s is not in the repository; fetch the branch first", prHead)
		}
	}
	n, err := g.runString(w.Path, "rev-list", "--count", target+"..HEAD")
	if err != nil {
		return false, err
	}
	count, err := strconv.Atoi(n)
	if err != nil {
		return false, fmt.Errorf("git rev-list --count printed %q", n)
	}
	return count > 0, nil
}

// isHex says whether s looks like a full or abbreviated commit ID.
func isHex(s string) bool {
	if len(s) < 4 || len(s) > 64 {
		return false
	}
	for _, c := range s {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f' || c >= 'A' && c <= 'F') {
			return false
		}
	}
	return true
}
