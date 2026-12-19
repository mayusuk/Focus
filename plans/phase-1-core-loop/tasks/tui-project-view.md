# Project view with sessions in state order and the backlog, its filters and empty and stale states

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J1.2, US1.3, US1.4, US1.8, US1.9, US2.1, US2.2, US2.7, FR-003, FR-004, FR-011, FR-012, FR-014, FR-045, Views (Project), Edge cases (tracker unreachable; network drops).

## What to build

The Project view in `internal/tui`.

- **Sessions in state order (FR-014):** Blocked and Failed first, then Ready for review, Working, Stopped, Done, then the backlog. Inside a group, the longest wait comes first for Blocked and Failed, and the newest first otherwise. The view updates as states change, without a key press.
- **One session row (FR-011):** ticket number and title, repo, agent, model, branch, state with its reason (`Blocked: permission`), one-line summary, origin, wait time while Blocked or Failed (`4m`), and the PR's number and state (draft, open, merged, closed) with a checks mark, once one exists. A ticket closed in the tracker shows as `closed` on its row and doesn't change the state (US2.7). Columns drop from the right as the terminal narrows; state and ticket always show.
- **A Blocked or Failed row** shows what it waits on, the question, permission or error, on a second line (US2.1, US2.2).
- **Backlog (FR-003):** the open tickets in tracker order, each marked with its repo, leaving out tickets with a session. A refresh action asks the Poller to fetch now. A stale list shows its error and age in the pane header.
- **Filters (FR-004, US1.8):** `f` opens a filter prompt with the labels and assignees seen in the backlog. The active filter shows in the header, and Esc clears it. The filter uses `github-tracker`'s filter function.
- **Empty states (FR-045):** no sessions says "No sessions yet. Pick a ticket and press d to dispatch."; an empty backlog says "The backlog is empty", not loading (J0.6); a backlog still loading says so.
- **Polling:** wire `core-polling`'s Poller into the shell's hook point, so it starts with the TUI and stops when it quits.
- The peek panel's place beside the list is reserved, and filled by `tui-peek`.

## Acceptance criteria

- [ ] teatest snapshots of a seeded store with one session in each state, a group of Blocked sessions with different waits, a stale backlog, a filtered backlog, and each empty state.
- [ ] A test changes a session's state in the store and sees the row move to its new place within a second, with no key press (US2.1).
- [ ] A dispatched ticket isn't in the backlog list or count (US1.3), and a Stopped or Done session still shows its ticket (US1.4).
- [ ] Narrow (80 columns) and wide (200 columns) snapshots keep state and ticket on every row.
- [ ] `scripts/check.sh --unit` passes.
