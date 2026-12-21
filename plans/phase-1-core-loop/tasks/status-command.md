# focus status and the shared blocked and review counts

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-002, FR-015, US2.8, Views (the status line "shows in each of them and while attached"); `specs/001-focus-v1/plan.md`, What changed from the first plan ("Status line"), Commands (`focus status`).

## What to build

- **`internal/core`: `Counts(store)`**: blocked (including failed), of which failed, ready for review, and working, across all projects; plus the same per project with the backlog count (FR-002). It reads stored states only, so it is fast enough to run every second. Archived sessions don't count (no session is archived until Phase 3, but the query already leaves them out).
- **`focus status`** prints one line for tmux's status bar, such as `Blocked 3 (1 failed) · Review 2`. It leaves out "(n failed)" when no session has failed, and prints `Blocked 0 · Review 0` when there is nothing. With no database yet, it prints the same zeros and exits 0. It never prints an error into the status bar: errors go to the log, and it prints `Focus: status unavailable`.
- It must finish in well under a second, since tmux runs it every second while a session is attached.

## Acceptance criteria

- [ ] Table tests over a seeded store: no sessions; blocked only; failed only; blocked and failed; ready for review; several projects; archived sessions ignored.
- [ ] Golden tests of the printed line for each case.
- [ ] `focus status` with a missing data directory prints zeros and exits 0; with an unreadable database, it prints `Focus: status unavailable` and logs the error.
- [ ] A test runs `focus status` against a store with 500 sessions and checks it takes under 100 ms (400 ms where the `CI` variable is set: decision 22).
- [ ] `scripts/check.sh --unit` passes.
