# Spike R5: read a Projects board in board order

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Risks and spikes R5, Key decision K9, Configuration (`tracker = { kind = "github", board = "acme/7" }`); `specs/001-focus-v1/spec.md`, FR-003.

## Question

Can Focus read a GitHub Projects (v2) board's issues, through `gh api graphql` and the developer's existing `gh` login, in the order the board shows them, across all of a project's repositories? When there is no board, does newest-first work as the fallback?

## What to build

In `spikes/r5-board-order/` (see `spikes/README.md`):

- A command `board <owner>/<number> [--repo owner/name ...]` that:
  1. runs `gh api graphql` with a query over the ProjectV2's items (paginated), taking each item's content when it is an Issue: repository, number, title, state, author, labels, assignees;
  2. keeps only open issues from the given repositories (all repositories if none given), in the order returned, and checks whether that order matches the board's manual order;
  3. prints one line per issue: position, `repo#number`, title.
- Board owner can be a user or an organisation; handle both.
- A `--no-board` mode that lists open issues of the given repositories newest first (`gh issue list --json` or GraphQL), merged across repositories by creation time.
- Unit tests against recorded GraphQL responses in `testdata/` (at least two pages, a draft item, a pull request item, a closed issue, and issues from two repositories), and against a recorded `gh` error (not logged in; board not found).

## What to find out and record in FINDINGS.md

- Whether the GraphQL items order equals the board's manual order (in the table layout and in a board column layout), or which field or ordering argument gives it; what happens to items in a view with a sort or filter applied.
- Which `gh` auth scopes are needed (for example `read:project`) and the error when they are missing, so `focus doctor` can name the fix (FR-043).
- Rate-limit cost per call for a board of about 100 items.
- `gh` version tested.
- Recommendation for Phase 1's `internal/tracker/github`, including the config shape for the board (the plan's `board = "acme/7"`).

## Acceptance criteria

- [ ] The spike builds and its unit tests pass in CI without network access; the live command skips in tests unless `FOCUS_SPIKE_LIVE=1` is set.
- [ ] Tests prove: pagination joins pages in order; draft and pull-request items are dropped; closed issues are dropped; issues outside the given repositories are dropped; the newest-first fallback merges two repositories correctly; `gh` errors become clear messages.
- [ ] `FINDINGS.md` answers the questions above and has a manual check for the owner: reorder a few items on a real board, run the command, and compare with what the board shows.
