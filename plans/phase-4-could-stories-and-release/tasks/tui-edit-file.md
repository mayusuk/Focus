# Open the file under the cursor from the Diff view in the developer's editor, at its line and read-only while Working

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US7, J5.3, FR-024, FR-039 (the editor counts as not in front), SC-006; `specs/001-focus-v1/plan.md`, Technical context (Editor). Plan decisions 1 and 2.

## What it builds on

- `internal/editor`: `Resolve`, `Argv` and `Cmd`, with a line and a read-only flag. Only vi, vim and nvim get either today.
- `Model.RunEditor` (`internal/tui/front.go`), which every editor goes through: it records Focus as not in front and restores it. Don't start an editor any other way.
- `internal/tui/diff.go`: `lineRow` has each line's old and new number, `refresh` reads the diff again, and `openPath` keeps the opened file across a reload.

## What to build

- **Action `edit-file`, key `e`,** in the Diff view, and in its hints. It opens the worktree's file, as an absolute path, at the line decision 1 gives for the selected row: a hunk's line, a removed line, a hunk's header, or a file in the list. On the Checks page it says what to select.
- **From the pull request's diff** it opens the worktree's file at the same line number. When the worktree is ahead of the PR, a message after the editor closes says that the line may have moved.
- **Read-only while Working.** Read the session from the store when the key is pressed, not from what the view last showed.
- **More editors** in `internal/editor`, from one table: how each takes a line, how it opens read-only, and what makes it wait until the file is closed (`--wait` for code, cursor, zed and subl, added only when the developer's command lacks it). Check each editor's own documentation. An unknown editor gets the file alone.
- **No read-only flag known:** while Working, open a copy with no write permission in a temporary folder, under the file's own name, and delete it when the editor exits. The message says that it was a read-only copy.
- **Coming back:** the same diff, reloaded, on the same file and page, with the selection on the same line, or the nearest one when the edit moved it.
- **Refusals, each with its reason:** a deleted file, a binary file, a submodule, a file no longer in the worktree, a session with no worktree, and a path that resolves through a symbolic link to outside the worktree, which could be the developer's own checkout.

## Acceptance criteria

- [ ] Table test for the line opened: context, added and removed lines, a removed line at the end of a file, "no newline" markers, a hunk header, an added file, a renamed file, and the file list.
- [ ] Table test for `Argv` for every editor in the table, with and without a line, writable and read-only, with the developer's own flags, and for an unknown one. File names with spaces, and ones starting with `-`, arrive whole.
- [ ] A session that became Working after the view loaded opens read-only. Blocked, Ready for review, Done, Stopped and Failed open writable.
- [ ] The read-only copy can't be written, and it is gone after the editor exits, also when the editor fails.
- [ ] An edit made in the editor shows in the diff on return, with the same file open and the selection kept.
- [ ] Every refusal above starts no editor. The symbolic link case is tested with a link into another checkout.
- [ ] An editor that isn't installed or exits with an error is reported, and Focus's screen comes back.
- [ ] While the editor is open, the `ui` row says Focus is not in front (US9.4); afterwards it has the state from before.
- [ ] SC-004's tour in `test/e2e/zz_suite_test.go` presses `e` in the Diff view.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
