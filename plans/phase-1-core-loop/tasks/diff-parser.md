# One unified-diff parser for worktree and pull request diffs

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Key decisions K8, Source layout (`internal/diff/`), Testing strategy (Unit: the diff parser); `specs/001-focus-v1/spec.md`, FR-021, FR-022, US4.1, Edge cases ("A diff is very large").

## What to build

Package `internal/diff`, pure Go, standard library only.

- `UnifiedDiff` holds a list of `File`: old and new path, status (added, deleted, modified, renamed, copied, mode change, binary), added and removed line counts, and the byte range of the file's hunks in the raw text.
- **The file list comes first.** `Parse(raw []byte)` scans the headers and counts without building hunk lines. `File.Hunks()` parses that file's hunks when they are first asked for, and caches them. Each `Hunk` has its header (old start and count, new start and count, section text) and lines (context, added, removed, and "\ No newline at end of file"), each with its old and new line numbers. The editor in Phase 4 needs the new line number.
- Input is what `git diff --merge-base <base>` prints (with `--no-color`, `--no-ext-diff`, and rename detection) and what `gh pr diff` prints. Both are git's format, so one parser serves them.
- Handles: renames and copies with and without content changes, binary files ("Binary files … differ"), mode-only changes, new and deleted files, paths with spaces and quoted paths with escapes, empty diffs, and CRLF content.

## Acceptance criteria

- [ ] Recorded diffs in `testdata/` cover every case above. At least one comes from `gh pr diff` and one from `git diff --merge-base`, and each has a golden test.
- [ ] Line numbers in hunks are right across several hunks in a file, including a hunk at line 1 and one at the end without a trailing newline.
- [ ] A benchmark or test with a diff of at least 5,000 files and 200,000 lines shows `Parse` doesn't build hunk lines: it allocates only per file, and `Hunks()` parses one file.
- [ ] Malformed input returns an error that names the line, and never panics (a fuzz test seeded with the testdata).
- [ ] `scripts/check.sh --unit` passes.
