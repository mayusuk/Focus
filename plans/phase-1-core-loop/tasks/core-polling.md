# Poll GitHub in the background while the TUI runs, for tickets, PR state and merges

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-003, FR-010, FR-013, FR-016, US2.6, US2.7, US2.9, Edge cases (tracker unreachable; ticket closed or edited; machine sleeps or restarts; network drops); `specs/001-focus-v1/plan.md`, Architecture ("The TUI adds what only polling can tell"), Data and state (the `tickets` and `pull_requests` tables), Key decisions K3 and K9, Open questions Q1, Risk R9.

## What to build

`internal/core`: a `Poller` that the TUI starts and stops. It runs in its own goroutines and never blocks a keypress.

- **Tickets:** every 60 seconds, and at once on request (the TUI's refresh key), `Tracker.List` for each project, written with the store's atomic replace. On failure, the last list stays, marked stale with the error and the time (Edge cases). A ticket with a session that isn't archived stays in the table, but the backlog query (in this task) leaves it out of the list and the count (FR-003).
- **Ticket state on rows:** for each session's ticket that is no longer in the open list, one `Tracker.Get` to read its state, so a closed ticket shows on its row (US2.7). The ticket's state never changes the session's state.
- **Pull requests:** every 30 seconds, for every session that is not archived, `PRForBranch`, stored per branch. On a change (a new PR, a merge, a new head, new checks), it calls `Recompute`, so rule 3 (merged → Done) and the `pr` finish signal apply (US2.6). This is also how a session left at Blocked: unclear by a timed-out `pr` check gets resolved.
- **Time-based facts:** every 5 seconds, `Recompute` for every session in the 30-second mid-turn window, so it leaves Working on time.
- **Start-up reconcile (US2.9, FR-016):** on start, for every session not Done or archived, it checks `SessionHost.Exit`. A pane lost in a restart is recorded as a clean exit, so the session shows Stopped (Edge cases: machine restarts). Then it recomputes. Sessions that are still running keep their state.
- A `gh` rate-limit error backs off (doubling, up to 10 minutes) and shows stale, never failing.
- Polling runs only while the TUI runs (K3). A merged PR is noticed the next time Focus opens (Q1).

## Acceptance criteria

- [ ] Unit tests with a fake tracker, code host, host and clock: tickets are replaced; a failure keeps the old list, marked stale with the error; a dispatched ticket leaves the backlog query and count; a closed ticket shows its state on its session.
- [ ] A merge turns a Ready for review session into Done, and does not change a mid-turn one (rule 3).
- [ ] A session left at Blocked: unclear by a `pr` timeout becomes Ready for review on the next poll once the PR is found.
- [ ] The start-up reconcile turns a session with a lost pane into Stopped, and leaves running ones alone.
- [ ] Back-off doubles and caps, and the error shows as stale.
- [ ] `Stop` ends every goroutine; the test checks with a leak check or a wait group.
- [ ] `scripts/check.sh --unit` passes.
