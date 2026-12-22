# Remove a worktree and its local branch, refusing uncommitted work and reporting unpushed commits

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, FR-048, FR-049, US13.3, SC-006, Edge cases ("A session is stopped or removed while its worktree has uncommitted changes"); `specs/001-focus-v1/plan.md`, Interfaces (`Workspaces.Remove`, "refuses uncommitted work"), Testing strategy (Safety). Plan decisions 4, 5 and 6.

This is the one place in Focus that deletes the developer's files. When in doubt, it refuses.

## What it builds on

`internal/workspace`: `Remove` is a stub that returns `ErrNotInThisPhase`. `Create`, `Heads`, `baseRef`, `inside` and `resolve` are there, and so is the package's rule that nothing writes to the developer's checkout.

## What to build

- **A check that changes nothing in the worktree or its branches,** for the questions to be asked from: the uncommitted files, whether HEAD is detached with commits on no branch, any merge, rebase, cherry-pick, revert or bisect in progress, how many ignored files there are, the branch's commit, and how many of its commits are unpushed. It may fetch the session's branch and the base branch, within `FetchTimeout`.
  - **Uncommitted** (decision 5): staged, unstaged and untracked files, whatever `status.showUntrackedFiles` says. Ignored files are counted but don't block.
  - **Unpushed** (decision 6): commits on the branch that are on no remote-tracking branch, not in the base branch (local or origin's), and not in the head of the branch's pull request when that has merged. The caller passes that head, since this package doesn't read the store. When the head isn't in the repository, or origin can't be reached, the check says it can't tell; it never says there are none.
- **`Remove(w, withBranch)`** makes the check again itself.
  - It refuses with a typed error that carries the check's findings when there is uncommitted work.
  - It refuses a path that is not a worktree under `Root`, that git doesn't list as a linked worktree of the session's repo, that is the repo's main worktree, that is locked, or that has submodules git won't remove without force.
  - It runs `git worktree remove` and never passes `--force`, so git's own refusal of an unclean worktree is a second guard. Focus never deletes the folder itself.
  - With `withBranch`, it refuses when there are unpushed commits, or when it can't tell, unless the caller names the commit the developer agreed to lose. How the caller passes that is this task's choice. It must be a commit ID, so commits made after the question are never deleted on an old yes.
  - It deletes the branch only while it is still at the commit just checked (`git update-ref -d` with the old value does this in one step), and never while another worktree has it checked out. The branch's own section in the repository's config goes too.
- **It can be run again.** A worktree folder deleted by hand, and a branch already gone, count as removed. Don't run `git worktree prune`, which would also drop the entries of the developer's own worktrees, such as ones on a disk that isn't mounted.
- **A branch the agent made besides the session's own is left alone,** and named in the result.
- Update the package comment, which says what this package writes to the developer's repository. Remove `ErrNotInThisPhase`, and the removal helper that `diff_test.go` uses until this exists.

## Acceptance criteria

Tests run on real git repositories in temporary folders, with a bare remote, so they run in `--unit`.

- [ ] Refuses, and leaves every file and ref as it was, for each of: a modified file; a staged one; an untracked one, also with `status.showUntrackedFiles=no`; a deleted tracked file; a commit on a detached HEAD; a rebase and a merge in progress; a locked worktree.
- [ ] A clean worktree with ignored files is removed, and the check counted them first.
- [ ] Unpushed commits are found, with the right number, when: nothing was pushed; two commits came after the last push; the remote branch was deleted without a merge; the repo has no origin. None is reported when: everything is pushed; the branch has no commits of its own; its pull request was squash-merged and the remote branch deleted; the base branch has moved on.
- [ ] An unreachable origin gives "can't tell", within the fetch timeout.
- [ ] With unpushed commits, the branch stays unless the current commit is named. A yes for an earlier commit is refused after a new commit.
- [ ] A branch checked out in another worktree is kept.
- [ ] Never removes: the developer's checkout, a worktree of theirs outside `Root`, or a folder under `Root` that isn't a worktree of the repo, also when reached through a symbolic link.
- [ ] A second `Remove` succeeds after a first, after the folder was deleted by hand, and after a first that stopped between the worktree and the branch.
- [ ] The developer's checkout keeps its branch, `git status` and files in every test (SC-006), and the list of their own worktrees is unchanged.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
