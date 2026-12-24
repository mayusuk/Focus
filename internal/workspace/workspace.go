// Package workspace gives each session its own git worktree, started from
// its repository's base branch, and reads back what the session did there:
// its branch heads and its diff against the merge base (plan.md, Interfaces,
// Workspaces; K8 and K15). It drives the git CLI, 2.30 or later for
// `git diff --merge-base`, and 2.34 or later for `git add --sparse` when a
// worktree is a sparse checkout.
//
// Nothing here writes to the developer's checkout (SC-006). Worktrees live in
// the data directory, never inside a repository, and the developer's branch,
// index and files are never touched. The only writes to their repository are:
//
//   - remote-tracking refs, by `git fetch`;
//   - the session's branch and the worktree's entry under .git/worktrees, made
//     by `git worktree add`;
//   - the same two taken away again by Remove, with `git worktree remove` and
//     `git update-ref -d`, and the branch's own section in .git/config;
//   - git's well-known empty blob, which Diff's intent-to-add may store.
//
// Remove is the one place in Focus that deletes the developer's files. When in
// doubt, it refuses: it never forces git, never deletes a folder itself, and
// never runs `git worktree prune`, which would also drop the entries of the
// developer's own worktrees, such as ones on a disk that isn't mounted.
package workspace

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/diff"
)

// Workspaces is the contract the rest of Focus uses: worktrees, branch
// names, branch heads, diffs and guarded removal. Git is version 1's
// implementation.
type Workspaces interface {
	// BranchName returns the first of pr-#<issue>, pr-#<issue>-2, pr-#<issue>-3
	// and so on that is used neither locally nor on origin, and isn't one of
	// used (FR-008).
	BranchName(repo Repo, issue int, used ...string) (string, error)
	// Create makes a new worktree on a new branch from the repo's base branch.
	Create(repo Repo, branch string) (Worktree, error)
	// Heads returns the worktree's HEAD and its pushed head: the prompt marks
	// (K15). pushed is empty when nothing has been pushed.
	Heads(w Worktree) (local, pushed string, err error)
	// Ahead says whether the worktree has commits not in prHead, or
	// uncommitted changes (US4.8).
	Ahead(w Worktree, prHead string) (bool, error)
	// Diff is the session's own changes: against the merge base with the base
	// branch, uncommitted and untracked files included (K8).
	Diff(w Worktree) (*diff.UnifiedDiff, error)
	// CheckRemoval says what removing the worktree and its branch would lose,
	// and changes neither. mergedHead is the head of the branch's pull request
	// when that has merged, and empty otherwise.
	CheckRemoval(w Worktree, mergedHead string) (RemovalCheck, error)
	// Remove deletes a worktree, and its branch when withBranch is set. It
	// refuses uncommitted work always, and unpushed commits unless opts names
	// the commit the developer agreed to lose (FR-048, FR-049).
	Remove(w Worktree, withBranch bool, opts RemoveOptions) (Removed, error)
}

// Repo is a repository as the workspace sees it.
type Repo struct {
	Project string // the project's name, the first folder under worktrees/
	Name    string // the repo's name, the second folder
	Path    string // the developer's checkout
	Base    string // the branch worktrees start from, such as main
}

// RepoFrom makes a Repo from the configuration. The repo's name is its
// GitHub name, or its folder's name when it has none.
func RepoFrom(p config.Project, r config.Repo) Repo {
	name := r.GitHub.Name
	if name == "" {
		name = filepath.Base(r.Path)
	}
	return Repo{Project: p.Name, Name: name, Path: r.Path, Base: r.Base}
}

// Worktree is one session's worktree. Repo, Path and Branch are all the
// methods need, so a worktree can be rebuilt from a stored session.
type Worktree struct {
	Repo   Repo
	Path   string
	Branch string
	// Start is the ref Create started the branch from: origin/<base>, or
	// <base> when there is no origin. Informational.
	Start string
	// Warnings are problems Create carried on past, such as a failed fetch.
	Warnings []string
}

// ErrStale marks an answer that used what was last fetched, because the
// remote could not be reached. The values that come with it are still the
// best known.
var ErrStale = errors.New("the remote could not be reached, so this uses what was last fetched")

// DefaultFetchTimeout bounds each fetch and ls-remote, so a slow or
// unreachable remote never holds Focus up for long.
const DefaultFetchTimeout = 10 * time.Second

// Git implements Workspaces with the git CLI.
type Git struct {
	// Root is the folder that holds every worktree, worktrees/ in the data
	// directory: config.Paths.Worktrees().
	Root string
	// FetchTimeout bounds each call to the remote; DefaultFetchTimeout when
	// it is zero.
	FetchTimeout time.Duration
	// Bin is the git binary; "git" when it is empty.
	Bin string
}

var _ Workspaces = (*Git)(nil)

// New returns a Git that keeps its worktrees under root.
func New(root string) *Git { return &Git{Root: root} }

func (g *Git) fetchTimeout() time.Duration {
	if g.FetchTimeout > 0 {
		return g.FetchTimeout
	}
	return DefaultFetchTimeout
}

// gitError is a git command that failed, with what it printed.
type gitError struct {
	args   []string
	err    error
	stderr string
}

func (e *gitError) Error() string {
	msg := fmt.Sprintf("git %s: %v", strings.Join(e.args, " "), e.err)
	if e.stderr != "" {
		msg += ": " + e.stderr
	}
	return msg
}

func (e *gitError) Unwrap() error { return e.err }

// exitCode is the exit status of a failed git, or -1 when it didn't run or
// was killed.
func (e *gitError) exitCode() int {
	var ee *exec.ExitError
	if errors.As(e.err, &ee) {
		return ee.ExitCode()
	}
	return -1
}

// run runs git in dir and returns its standard output. A zero timeout means
// none.
func (g *Git) run(dir string, timeout time.Duration, args ...string) ([]byte, error) {
	return g.runWith(dir, timeout, nil, nil, args...)
}

// runWith is run with extra environment variables, which win over the
// process's own, and with stdin as git's standard input when it isn't nil.
func (g *Git) runWith(dir string, timeout time.Duration, env []string, stdin []byte, args ...string) ([]byte, error) {
	out, _, err := g.runWarn(dir, timeout, env, stdin, args...)
	return out, err
}

// runWarn is runWith, and also returns what git printed on standard error,
// which can hold warnings when it succeeds.
func (g *Git) runWarn(dir string, timeout time.Duration, env []string, stdin []byte, args ...string) (stdout []byte, stderr string, err error) {
	ctx := context.Background()
	if timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	bin := g.Bin
	if bin == "" {
		bin = "git"
	}
	cmd := exec.CommandContext(ctx, bin, append([]string{"-C", dir}, args...)...)
	cmd.Env = append(config.GitEnv(), env...)
	if stdin != nil {
		cmd.Stdin = bytes.NewReader(stdin)
	}
	cmd.WaitDelay = time.Second
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err = cmd.Run()
	stderr = strings.TrimSpace(errOut.String())
	if err != nil {
		if ctx.Err() != nil {
			err = fmt.Errorf("%w after %v", ctx.Err(), timeout)
		}
		return out.Bytes(), stderr, &gitError{args: args, err: err, stderr: stderr}
	}
	return out.Bytes(), stderr, nil
}

// runString runs git and returns its output with the trailing newline cut.
func (g *Git) runString(dir string, args ...string) (string, error) {
	out, err := g.run(dir, 0, args...)
	return strings.TrimRight(string(out), "\n"), err
}

// refExists says whether the full ref name resolves to a commit.
func (g *Git) refExists(dir, ref string) (bool, error) {
	_, err := g.run(dir, 0, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
	var ge *gitError
	if errors.As(err, &ge) && ge.exitCode() == 1 {
		return false, nil
	}
	return err == nil, err
}

// hasRemote says whether the repository has a remote of that name.
func (g *Git) hasRemote(dir, name string) (bool, error) {
	out, err := g.runString(dir, "remote")
	if err != nil {
		return false, err
	}
	for _, r := range strings.Split(out, "\n") {
		if r == name {
			return true, nil
		}
	}
	return false, nil
}

// baseRef is the full ref a repo's worktrees start from and diff against:
// origin/<base> when the repository has it, otherwise the local <base>.
func (g *Git) baseRef(dir, base string) (string, error) {
	ref, err := g.findBase(dir, base)
	if err == nil && ref == "" {
		err = fmt.Errorf("the base branch %q is neither on origin nor a local branch in %s", base, dir)
	}
	return ref, err
}

// findBase is baseRef, but empty with no error when the repository has neither.
func (g *Git) findBase(dir, base string) (string, error) {
	for _, ref := range []string{"refs/remotes/origin/" + base, "refs/heads/" + base} {
		ok, err := g.refExists(dir, ref)
		if err != nil {
			return "", err
		}
		if ok {
			return ref, nil
		}
	}
	return "", nil
}
