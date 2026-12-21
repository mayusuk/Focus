# Git worktrees from the base branch, pr-#<n> branch names, branch heads and diffs

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-008, FR-021, FR-022 (worktree ahead of the PR), US1.1, US4.1, US4.8, SC-006, Edge cases (base branch moves on; a very large diff); `specs/001-focus-v1/plan.md`, Interfaces (`Workspaces`), Key decisions K8 and K15, Data and state (`worktrees/<project>/<repo>/<branch>`), Testing strategy (Safety).

## What to build

Package `internal/workspace`, using the git CLI.

- **`BranchName(repo, issue)`:** `pr-#<n>`, or `pr-#<n>-2`, `pr-#<n>-3` and so on when the name exists locally or on `origin` (FR-008). It never reuses an existing branch.
- **`Create(repo, branch)`:** first `git fetch origin <base>` (if the fetch fails, it goes on from the local ref and records a warning). Then `git worktree add -b <branch> <data dir>/worktrees/<project>/<repo>/<branch> origin/<base>`, falling back to the local `<base>` when there is no remote. The worktree never sits inside the developer's checkout, and their checkout's branch and files are never touched (SC-006). The path is made safe for `#`.
- **`Heads(w)`:** the local `HEAD` SHA, and the pushed head, from the branch's upstream or `origin/<branch>` after a `git fetch origin <branch>` with a short timeout. It is empty when nothing has been pushed. These are the prompt marks (K15), and they also tell whether the worktree is ahead of the PR.
- **`Ahead(w, prHead)`:** true when the worktree has commits not in the PR's head, or uncommitted changes (US4.8).
- **`Diff(w)`:** `git diff --merge-base <base> --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff --submodule=short -M` in the worktree (the pinned flags keep a developer's gitconfig from changing the output; plan.md, decision 15), so uncommitted work counts and the base moving on doesn't (K8). Untracked files are included too, so a new file the agent hasn't added still shows: they are added as intent-to-add to a temporary copy of the worktree's index, which the one `git diff` reads (follow-up #78; it replaced diffing each file against `/dev/null`). Parsed with `internal/diff`.
- **`Remove`** is in the interface but returns "not in this phase". Phase 3 implements it with its guard. Leave a test that pins this, so Phase 3 replaces it on purpose.

## Acceptance criteria

- [ ] Tests build throwaway repos in `t.TempDir()`, each with a bare `origin`, and need no network.
- [ ] `BranchName` gives `pr-#42` when it is free, and `pr-#42-2` when `pr-#42` exists locally or only on the remote.
- [ ] `Create` starts from `origin/main` by default and from a configured base (`master`). The developer's checkout keeps its branch, its uncommitted changes and its untracked files, and has no new files.
- [ ] `Diff` shows committed, staged, unstaged and untracked changes; after new commits land on the base branch, it still shows only the session's own changes.
- [ ] `Heads` returns an empty pushed head before a push, and the SHA after one. `Ahead` is true for a new local commit and for an uncommitted change, and false when in step.
- [ ] `scripts/check.sh --unit` passes.
