# Work plan: Open a session's ticket with one key

**Issue:** [#230](https://github.com/mayusuk/Focus/issues/230) (feature)
**Branch:** `issue/230-open-a-session-s-ticket-with-one-key`
**Base:** `origin/main @ 5263bcb` (checked before branching)
**Status:** Done

## Summary

`t` on a session, or while its peek panel is open, shows the session's ticket on the page that #229 built. Esc goes back to the same tab and row, with the panel as it was. The panel names the key beside the ticket, and `d` on the page asks before a second session, as on the session's row.

## Context

- Spec: FR-052, US3.7, US1.5, FR-007, FR-028. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T6, with D2, D7, D13 and D15.
- `internal/tui/ticket_page.go` (#229) is a pane over the others, which keep their tab, selection, panel, focus and zoom under it. `TestTicketPageKeepsThePanel` covers that already.
- Each session's row has its ticket as stored (`sessionData.ticket`), or only the number, repository and title that the session kept. The poller keeps the tickets of unarchived sessions, also closed ones; an archived session's can go.
- The session under the page is still the selected row, so every key that acts on the selection has to be stopped there.
- #229's decisions stand. Its D8 and D9 are about a page opened from the backlog; D4, D6, D7 and D9 here say what differs for a session's. D9 replaces what #229's D9 says of `f`, for such a page only. #225 to #228 are unchanged.

## Approach

- The page remembers the row it was opened from, and follows that row and the ticket each time the lists are rebuilt. A page opened from the backlog works as before.
- The rules of a dispatch again move to `againRefusal`, which takes a row, so the row's key, the page's key and the page's hints share them.
- `peekTicket` draws the ticket's line in the panel for all three kinds of row.

## Steps

- [x] The page of a session's ticket, with its key in the panel, the hints and Help, its tests and the snapshots.
- [x] End-to-end tests.
- [x] `README.md`, the release check, and the note on the earlier plan.

## Acceptance criteria

- `t` works on Running and Archived sessions, ticket groups and linked outside sessions.
- Esc returns to the same tab and row, with peek open or closed as before.
- A session with no ticket says so, and an unlinked outside session names the link key.
- A ticket no longer in the stored list shows what the session kept, and says the description isn't available.
- `]` and `[` don't move between tickets when the page was opened from a session.
- A session that becomes blocked while the page is open raises the counts and leaves the page open.
- `d` from here follows the dispatch-again rules, with the warning, and a dispatch goes back to the tab the page was opened from (D15).
- Peek, hints, Help and `README.md` show the key, snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes.

## Decisions

- **D1** [gap] FR-052, plan T6: The action is called `ticket`. The panel shows `t ticket` after the ticket's title, and cuts the title before the key; under about 21 columns the key goes. Why: the plan gives the key and its place, not the words, and the title is on the row too.
- **D2** [gap] FR-028: On a session's row the hint comes after what its state calls for (answer, attach, dispatch, mark done, stop, close group), and before archive, remove and the tabs. On other rows it follows the next blocked session, or the diff. Why: at 80 columns the hints that move the work on keep their places, and the open panel names the key too.
- **D3** [gap] FR-052: On a ticket's row in Backlog `t` opens the ticket, as Enter does. On the Done line it says to open the line first. Why: a key works or says why not.
- **D4** [gap] FR-052: On a session's ticket page, the keys that work on the session (reply, approve, deny, stop, mark done, resume, attach, archive, remove, clean up, link, diff, close group) do nothing and say to go back first. What was being prepared for the session when `t` was pressed doesn't interrupt the page either: an attach, or a question about archiving, removing, cleaning up, or starting over when it couldn't be resumed. Why: the session isn't in sight, so approving or stopping it from there would be blind.
- **D5** [ambiguity] FR-052: What Focus doesn't have of a ticket shows as `not known`, also its labels and assignees, and the description's place says that only what the session kept is there. An outside session keeps no title, so that shows as not known too. Why: "none" would say that the ticket has no labels.
- **D6** [gap] FR-052, #229 D7: A ticket that leaves the stored ones while its page is open stays as last read, and a line at the top says so. Opened again, it shows what the session kept. Why: the text in front of the developer shouldn't vanish while they read it.
- **D7** [gap] FR-052: The page's header says `closed` for a closed ticket, and has no place in a list. Why: a session's ticket is often closed, its row says so, and a backlog's never is.
- **D8** [ambiguity] plan T6: Esc goes back to the row of the session the page was opened from, also when a dispatch again that was under way has selected its new session meanwhile. When the row has left the tab, as when the session was archived elsewhere, Esc goes to the row that took its place, and `d` says that the session has left. Why: "the same row" is the one the developer left.
- **D9** [gap] FR-051, FR-052, #229 D9: On a session's ticket page `f` says that the filter is on the Backlog tab and which key goes there. #229's D9, by which `f` says that Esc goes back to the list, holds only for a page opened from the backlog. Why: Esc goes back to the session here, where there is nothing to filter.
- **D10** [gap] FR-051, FR-038, plan D3: Opening a session's ticket counts as choosing its tab. If the project's first tab isn't chosen yet, it stays the one shown, and a session that the jump key, a notification or `focus open` is still waiting to read doesn't take the developer to it later. Why: Esc has to go back to the same tab, and going to another tab by its key does the same.
- **D11** [gap] FR-049: While a ticket's page is open, the message that a merge made a session Done says `c on its row cleans up`, also when that session is the selected row under the page. In the same way `d` on an archived session's page says `A on its row brings it back first`. Why: `c` and `A` don't work on the page (D4).

## Verification

The whole `scripts/check.sh`, without `--unit`, as the issue asks.

## Risks and open questions

- About 50 snapshots change, in the hint line and the panel's ticket line only.

## Outcome

Done as planned. The page and its key are in `internal/tui/ticket_page.go`, with tests in `session_ticket_test.go`, and the panel's line in `peek.go`.

About 50 snapshots changed, in the hint line, the panel's ticket line and Help only, and 6 are new, `TestSessionTicketGolden` at 80 and 200 columns. `TestReadTickets` goes on to a session's ticket at 80 columns, and `TestSC004EveryActionByItsKey` runs the new action by its key. `TestKeymapRules` used `t` as a free key, and now uses `T`.

At 80 columns the status line cuts long messages, so those of this page start with what matters. The question of a dispatch again is cut there too, as it was on the session's row.

The whole `scripts/check.sh` passed, with the integration tests, on its second run. The first failed only in `TestQuestionsNotifyWithFocusClosed`, which is known to be flaky under load. The first baseline failed only in `TestCodexCrash`, which this work doesn't touch: like the test in #244, it writes empty input to a process that may have exited. It passed 15 times out of 15 alone, and in the three later runs.

Review round 1: R1 completed D4 and added D9 to D11, R2 added `TestSessionTicketWhileStarting`, and R3 rewrapped a comment. A check of the coverage added `TestSessionTicketChoosesItsTab` and two cases to other tests. Nothing was pushed back on.

Review round 2: R4 changed what `d` says on an archived session's page, and completed D11. Nothing was pushed back on.
