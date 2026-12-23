# Open the diff of an outside session, with a warning when it works in the developer's own checkout

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, What works per session origin (Diff), FR-021, FR-024, Edge cases (own checkout), SC-006. Plan decisions 1, 9 and 11.

## What it builds on

`DiffView.Open` takes a `store.Session` and reads its worktree through `workspace.Git.Diff`, against the merge base with the session's base branch. That read uses a copy of the index and takes no lock (#107), so it is safe in a checkout someone works in. `tui-outside` gives the rows, and `tui-edit-file` the editor.

## What to build

- **`D` on an outside session** opens the Diff view on its worktree or checkout, against the base branch its project's config gives the repo. It has no pull request side: `w` and `S` say why.
- **In the developer's own checkout,** the header says that the diff also shows their own changes.
- **On the base branch itself,** as in a checkout on `main`, the diff is what isn't in the base branch as last fetched, plus uncommitted work. The header says what it is compared with.
- **Under Other sessions** no base branch is configured: use `origin/HEAD` when the repo has it, and otherwise show uncommitted changes only, and say so. A folder outside git says that it has no diff.
- **`e`** opens the file as for any session, read-only while it is Working.
- **A session that ends** while its diff is open keeps the diff shown and says that it ended; `R` still reloads from the folder.

## Acceptance criteria

- [ ] An outside session in its own worktree shows only its own changes after the base branch moved on. In the checkout it also shows changes that were there before, with the warning.
- [ ] Each case above has a test on real git repositories in temporary folders: own worktree, checkout on a branch, checkout on the base branch, a detached HEAD, no `origin/HEAD`, no commits yet, and no git.
- [ ] Opening, reloading and closing the diff changes nothing in the checkout: branch, `git status`, index and files are the same, and no lock file appears (SC-006).
- [ ] The warning and the "compared with" text show at 80 columns.
- [ ] `e` opens read-only for a Working outside session, and writable otherwise.
- [ ] The diff of Focus's own sessions is unchanged.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
