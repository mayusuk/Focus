# Work plan: Fold Done sessions into one line

**Issue:** [#228](https://github.com/mayusuk/Focus/issues/228) (feature)
**Branch:** `issue/228-fold-done-sessions-into-one-line`
**Base:** `origin/main @ 5ea47d1` (checked before branching)
**Status:** Done

## Summary

In the Running tab, Done sessions and Done ticket groups are behind one line, `✓ Done (n)`, below the others. Enter opens and closes it, and it is closed each time the project is opened from the Projects view. A Done session that is selected, or about to be, opens it.

## Context

- Spec: FR-049, FR-014, FR-026, FR-051. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T4, with D3, D8, D9, D11 and D14.
- `entryRows` in `internal/tui/project.go` builds the rows of Running and Outside, each state under a heading. Done is the last state, so everything below its heading is Done.
- `groupRow` in `internal/tui/ticket_group.go` is a row that opens. Session actions reach it through `SelectedGroup`, whose advice says to open it first.
- `selectKey` is the row to select once it shows: `b`, notifications, `focus open` and a dispatch again set it. `selectRelated` keeps the selection near a row that went.
- `ShowProject` is a project opened from the Projects view, and `projectData.opened` tells the read made on opening it from an earlier one.
- Work plan #227, D5, keeps each tab's selection when the same project is opened again. This issue changes that for a selected Done session (D3 below). #227 is otherwise as it was, and so is #226.

## Approach

- `doneRow`, in a file of its own, takes the place of the Done heading. `setRunning` builds the rows below it whether it is open or not, so that it can tell whether the selection or `selectKey` is among them, and leaves them out when it is closed.
- `SelectedGroup` answers for the Done line too, so every action that needs a session gives its advice.
- `ShowProject` closes the line, and until the read made on opening is back, a selected session that is Done doesn't open it.

## Steps

- [x] The Done line, with its keys, hints, panel and advice, and the tests.
- [x] Snapshots.
- [x] End-to-end tests.
- [x] `README.md`, the release checks, and the notes on earlier plans.

## Acceptance criteria

- With one or more Done sessions, one line shows their count; with none, no line shows.
- Enter opens and closes the line, and the hint says which it will do.
- Selecting a Done session from elsewhere, such as `focus open`, opens the line.
- When the selected session becomes Done, it stays selected and visible, and the cleanup offer still follows.
- Actions on the folded line that need a session say to open it first.
- Search finds a Done session only while the line is open (D14).
- While a Done ticket group's ticket is still open, the folded line says how many, such as `✓ Done (2) · 1 ticket still open`, and the group's own note (D9) shows once the line is open.
- Opening the same project again from the Projects view folds the line.
- Snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes. `test/e2e/zz_suite_test.go` and `projects_test.go` look for Done rows.

## Decisions

- **D1** [gap] FR-049, plan D8: The line takes the place of the heading `Done (n)`, and stays above its sessions while it is open. They aren't indented. Why: a heading and a line would say the same thing twice.
- **D2** [ambiguity] FR-049: When the selected session becomes Done, the line opens and stays open until the developer closes it. The same goes for a ticket group, and for the one session left of a group. Why: it has to stay visible, and a line that closes by itself would hide it later. A session that isn't selected goes behind the line when it becomes Done, and the line stays as it was, unless Focus offers its cleanup (D9).
- **D3** [ambiguity] FR-049, plan D3 and D8: Opening the project again closes the line, and a selected Done session gives way to the line. That includes a session that became Done while the Projects view showed. Going back from Diff, Help, an attach or the editor keeps the line as it was, and so does `b` or a notification that comes back to the same project. This replaces #227's D5 for a selected Done session. Why: D8 says that the line starts folded, and "the project is opened" has D3's sense.
- **D4** [gap] FR-049: `h` closes the line too, from the line, from a Done session, and from a closed Done ticket group, and selects the line. Why: `h` closes a ticket group from its sessions, and otherwise the developer would have to go back up to the line.
- **D5** [ambiguity] FR-049, plan D11: `n tickets still open` counts tickets, so two Done groups on one ticket count once. A Done session on its own doesn't count, and the open line leaves the text out. Why: the issue asks how many tickets there are, and only a group's pull requests leave the ticket open.
- **D6** [gap] FR-017, FR-049: With the panel open, the line shows its text and the key that opens it. Why: the panel follows the selection, as on a ticket group's row.
- **D7** [gap] FR-049: Opening the line scrolls the list, as far as the line can stay in sight, so that its sessions show. Why: the line is the last row, so in a long list they would open below the edge, and Enter would seem to do nothing.
- **D8** [gap] FR-047, FR-049: When the last row above the closed line is archived or removed, the selection goes to the line, not to the session before. Why: the line is the neighbouring row, and opening it is one key.
- **D9** [gap] FR-049: When the status line offers the cleanup of sessions that merges made Done, the Done line opens in the open project, and the selection and the tab stay. It opens once per offer, also when the offer shows over Diff; from the Projects view opening the project still closes it (D3). A session of a group that isn't Done yet opens nothing, since it is in the group's row. The message keeps its key first and then says where it works: `#19 Done: c on its row cleans up`, or `2 Done: c on each row cleans up: #18, #19`, with `on the Running tab: 1 goes there` on another tab. Only for a selected session does it say `c cleans up` alone. Why: `c` works on the selected session, whose row the closed line would hide, and moving the selection would take the developer's place away.

## Verification

The whole `scripts/check.sh`, without `--unit`, as the issue asks.

## Risks and open questions

- Tests that select a Done session on Running now have to open the line first.

## Outcome

Done as planned. The line is in `internal/tui/done_line.go`, and its tests are in `done_line_test.go`.

30 snapshots changed and 2 are new, `TestTicketGroupGolden/done-closed` at 80 and 200 columns. In most of them the heading `Done (1)` and its session became the line `✓ Done (1)`. In `TestTabBarGolden` at 200 columns the pull request column is one narrower too, since a session behind the closed line no longer widens the columns, as with a closed ticket group. To review them, start with `TestProjectGolden/states-80x30`, then `TestTicketGroupGolden/done-80x30` and `done-closed-80x30`.

The test helper `pick` opens the line for a row behind it, so most tests that select a Done session didn't change. `TestSC004EveryActionByItsKey` and `TestTwoProjectsOneAcrossTwoRepos` close and open the line, and the first also opens the project again.

The whole `scripts/check.sh` passed, with the integration tests. One later `--unit` run failed in `TestQuestionsNotifyWithFocusClosed`, which is known to be flaky under load and which this change doesn't touch. No deviations from the approach, and no follow-up issues.

Review round 1: R1 and R4 added tests: `b` and a notification keep an open line open, and a session brought back from Archived shows behind the line. R2 completed D2, and the note in the Phase 3 plan now cites D9. R3 was not taken: #227's work plan stays as it is, because its decisions would count as this pull request's, and Context and D3 here say what is replaced. The coordinator also asked that a cleanup offer open the line, which led to D9.

Review round 2: R5 was a bug, now fixed: an offer for a session of a group that isn't Done yet is forgotten also when nothing else is Done, so the line doesn't open later without an offer (D9). R6 added the note on the merge message in the Phase 3 plan. Nothing was pushed back on.
