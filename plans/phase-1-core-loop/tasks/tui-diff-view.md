# Diff view for worktree and PR diffs, with checks, the ahead flag and sending a failing check

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J5.2, J5.5, US4.1 to US4.4, US4.7, US4.8, FR-021 to FR-023, FR-042, Views (Diff), Edge cases (a very large diff; the base branch moves on; network drops); `specs/001-focus-v1/plan.md`, Key decisions K8, Configuration (keymap `D = diff`).

## What to build

The Diff view in `internal/tui`, opened with `D` from a session's row or the peek panel.

- **Layout:** a file list pane (path, status, `+n −m`) and a hunk pane. Hunks load when a file is opened (`File.Hunks()`), so a large diff shows its file list at once (Edge cases). `j` and `k` move by line, `]` and `[` by hunk, and Tab moves between the file list, hunks and (for a PR) checks pages. `q` or Esc returns to the Project view on the same session.
- **Source:**
  - Before a PR exists, the worktree diff from `Workspaces.Diff`, labelled "Worktree" (US4.1, US4.3). It works while the session runs and after it finishes.
  - Once a PR exists, it opens on the PR diff from `PRDiff`, labelled "PR #n" with its state and review decision, and a checks page listing each check with its state (US4.2, FR-022).
  - `w` switches between the PR and worktree diffs.
  - When `Ahead` is true, the header flags "Worktree is ahead of the PR" and names `w` (US4.8).
- **Send a failing check (FR-042, US4.7):** on the checks page, `S` on a failed check calls `core.SendFailedCheck`, then returns to the Project view, where the session shows Working.
- **Refresh:** the worktree diff reloads when the view opens and on `R`. The PR diff and checks come from the poller's cache, with a fetch on open. A fetch that fails shows the cached diff marked stale with the error, or the worktree diff if nothing is cached.
- Diff loading never blocks keys: it runs as a `tea.Cmd`, with "Loading…" until it is done.

## Acceptance criteria

- [ ] teatest with fake workspaces and code host: a worktree diff with three files; a PR diff with its label, review state and checks; switching with `w`; the ahead flag; a stale PR diff.
- [ ] A diff of 2,000 files shows its file list without parsing any hunks (checked through a counting fake or the parser's lazy hook).
- [ ] `S` on a failed check calls `SendFailedCheck` with that check, and on a passing check is refused with a message.
- [ ] Snapshots of hunks with additions, deletions, a rename and a binary file.
- [ ] `scripts/check.sh --unit` passes.
