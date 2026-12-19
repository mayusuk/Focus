# Read-only GitHub Issues tracker with board order, newest-first fallback and comments

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-003 to FR-006, FR-009, US1.8, Edge cases (tracker unreachable; network drops); `specs/001-focus-v1/plan.md`, Interfaces (`Tracker`), Key decisions K9, Risks R5 and R9, Source layout (`internal/tracker/github/`). References: `spikes/FINDINGS.md` (proposed change 8; Inputs for Phase 1, `internal/tracker/github`), `spikes/r5-board-order/` (`board.go`, `gh.go`, `newest.go`, `testdata/`).

## What to build

- **`internal/ghcli`**, shared with `github-codehost`: runs `gh` with a context deadline, returns stdout, stderr and the exit code, and maps the failures FINDINGS' R5 error table lists to typed errors (not installed, not logged in, 401, `INSUFFICIENT_SCOPES`, `NOT_FOUND`, rate-limited, network). For `gh api graphql`, it reads the `errors` array on stdout before stderr. A `Runner` interface lets tests replay recorded output.
- **`internal/tracker`:** the `Tracker` interface exactly as plan.md writes it, plus `Ticket` (repo `owner/name`, number, title, body, author, labels, assignees, state, URL, created, comments with author, time and body) and `TicketID`.
- **`internal/tracker/github`:**
  - `List(ctx, project)`, with a board: the `projectV2` items query from FINDINGS (100 a page, `orderBy: POSITION ASC`, `-F` for numbers and `-f` for strings). The owner type comes from the board URL when given. Otherwise try `organization`, then on `NOT_FOUND` at `owner` try `user`, and remember which. Keep open, unarchived `Issue` items from the project's repos (compared without case), and drop drafts, PRs and `REDACTED` items. Then add the repos' open issues that are not on the board, newest first (plan.md decision 3). Everything carries a `position` for the store.
  - `List` with no board: `gh issue list --state open --json …` per repo, merged newest first, ties by repo name, then higher number first. A repo named twice is read once, and an issue returned under two names is listed once, matched by URL.
  - `Get(ctx, project, id)` returns the ticket with its comments (`gh issue view --json …,comments`), for the first prompt (FR-009).
  - Nothing in this package can write. It runs no `gh issue edit`, `comment` or `close`, and no GraphQL mutation (FR-006); a test checks every argument list it builds.
- **Filtering** by label and assignee (FR-004) is a pure function over `[]Ticket` here, so the TUI and tests share it: match any of the chosen labels, and any of the chosen assignees, with "unassigned" as an option.

## Acceptance criteria

- [ ] Contract tests replay recorded `gh` JSON (start from the R5 spike's `testdata/`) for: a board with issues from two project repos, a draft, a PR, an archived item, a closed issue, an issue from a repo outside the project, and a second page; no board with two repos; an issue in a repo but not on the board (it appears after the board's items).
- [ ] Each typed error has a test from recorded output, including `INSUFFICIENT_SCOPES` with the fix `gh auth refresh -s read:project`.
- [ ] `Get` returns comments in order.
- [ ] The read-only test fails if any built `gh` argument list contains a write subcommand or `mutation`.
- [ ] Filter tests cover labels, assignees, both together, and "unassigned".
- [ ] A live test, behind `FOCUS_LIVE=1` and a `FOCUS_LIVE_BOARD` value, prints one board's order, and skips otherwise.
- [ ] `scripts/check.sh --unit` passes.
