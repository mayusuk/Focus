# Work plan: Show counts and badges on the tabs, and choose the first tab

**Issue:** [#227](https://github.com/mayusuk/Focus/issues/227) (feature)
**Branch:** `issue/227-show-counts-and-badges-on-the-tabs-and`
**Base:** `origin/main @ 264b994` (checked before branching)
**Status:** Done

## Summary

The Project view's page bar shows each tab with its key and count, and on Running and Outside an amber `◆n` for the sessions that are blocked or failed. Where the bar doesn't fit, the counts go first and then the names of the tabs that don't show, never a badge. A project opened from the Projects view shows Running, or Backlog when Running is empty.

## Context

- Spec: FR-051, FR-014, FR-047, US1.10, US1.11. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T3, with D3, D4, D5 and D11. Work plan #226 leaves the keys, counts and badges (its D3) and the first tab (its D9) to this issue. This issue replaces both: #226's D3, a bar with only Archived's count and no keys, by D1 and D2 below, and its D9, by which opening the project that showed last kept its tab, by D4 and D5.
- `Pane.titles` in `internal/tui/view.go` draws every pane's page titles, and `statusRoom` is what they leave for the filter, the stale text and the workflow's text. Only Archived has a count today, written into its page's title.
- `ProjectsView.openProject` calls `ShowProject` and then opens the view, which reads the store. `openRow`, which the jump key, notifications and `focus open` use, calls `ShowProject` too.
- A read started before the project was opened again can come back after it, for the same project. The first tab must not be chosen from it (plan D3).
- `core.NeedYou` and `core.OutsideNeedYou` are the sessions the jump key goes through, and the status line counts the same ones.
- At 80 columns with the panel open, the bar has 44 columns.

## Approach

- A page can have a `Tab`: its key, name, short name, count and badge, read as the bar is drawn, so they follow every read of the store. The pane draws the widest form of the bar that fits. Other views' pages keep their titles.
- `ShowProject` is only for opening a project from the Projects view, and asks for the first tab. `openRow` switches project without that. Each opening has a number, which `Load` takes along, so that `Show` knows the read made on opening.
- Showing a tab, or opening a row, before that read is back settles the question.

## Steps

- [x] Keys, counts and badges in the page bar, with the forms for a narrow one, and their tests.
- [x] The first tab, and its tests.
- [x] Snapshots, with the bar at 80 and 200 columns and the panel open and closed.
- [x] End-to-end tests.
- [x] `README.md`, the release checks, and the note on the plan's D5.

## Acceptance criteria

- Running and Outside show how many of their sessions are blocked or failed, in amber, and show no badge at zero. The count updates without a key being pressed.
- The badge can be read without colour.
- A project with anything in Running opens on Running; one with nothing there opens on Backlog.
- Archived never shows a badge, even with a Failed session in it.
- Opening the same project again from the Projects view chooses the tab afresh, counting a session that started while Projects showed; coming back from Diff, Help, an attach or the editor keeps it.
- A session starting, ending or being archived never changes the tab that shows.
- The jump key and notifications override the first tab.
- At 80 columns with peek open, all four tabs, their keys and their badges fit, and the active tab shows its full name.
- Snapshots cover the bar at 80 and 200 columns with peek open and closed, and `scripts/check.sh` passes.

## Decisions

- **D1** [gap] FR-051, plan D5: A tab reads `1 Running (9) ◆5`: its key, name, count and badge. A tab whose action has no key shows none. Why: the count is written as in the headings, and `◆` is the mark of a blocked session's row, so the badge reads without colour.
- **D2** [ambiguity] FR-051, plan D5: A narrow bar drops every count at once, then shortens the tabs that don't show to `Run`, `Out`, `Back` and `Arch`, then to their key and badge, and then leaves out the spaces beside the lines between tabs. That keeps `Ctrl-1` to `Ctrl-4` at 80 columns with the panel open. Only when remapped keys are too wide even for that do the keys go, with the short names back. This changes plan D5, which says that keys and badges always stay: where both can't fit, the badges stay. Why: fixed short names read better than names cut anywhere, and D5 says the badge matters most.
- **D3** [gap] FR-051, plan D11: Backlog's count is all of its tickets, also while a filter hides some. There is no count while the project loads, for a backlog never fetched, and for a project that isn't in the config. Why: a zero there would be wrong, and the heading leaves it out too.
- **D4** [gap] FR-051, plan D3: Until the read made on opening is back, Running shows. A tab the developer goes to meanwhile stands. Why: the first tab isn't known yet, and one that changes under them would take their place away.
- **D5** [gap] FR-051, plan D13: Opening a project from the Projects view closes the panel, also when it is the project that showed last. Each tab's selection and the filter stay. Why: the list has the full width until the developer opens the panel.
- **D6** [ambiguity] FR-051: A ticket that is still being dispatched doesn't count as something in Running. Why: there is no session yet, and its row, which says Starting…, is on Backlog.

## Verification

The whole `scripts/check.sh`, without `--unit`, as the issue asks.

## Risks and open questions

- Tests and end-to-end tests that open a project with nothing in Running now start on Backlog.
- Every snapshot of the Project view changes in its first line. Read `TestProjectGolden/states-80x30` and `states-200x30`, then check that the rest changed the same way.

## Outcome

Done as planned. `internal/tui/tab_bar_test.go` has the tests for the bar and the first tab, with 14 new snapshots in `TestTabBarGolden`: each tab at 80 and 200 columns, with the panel closed and open.

121 snapshots changed, almost all in their first line only. In 12 of `TestWorkflowHeaderGolden` the project now opens on Backlog, so the list and the hints changed too. To review them, start with `TestTabBarGolden`, then `TestProjectGolden/states-80x30` and `states-200x30`.

The bar always names Backlog and its count at 200 columns, so the end-to-end tests now tell the Backlog tab by its heading. SC-008's path is one key shorter: the project opens on its backlog.

The whole `scripts/check.sh` passed, with the integration tests. No deviations from the approach, and no follow-up issues.

Review round 1: R1 led to a tighter last form of the bar, which keeps `Ctrl-1` to `Ctrl-4` at 80 columns with the panel open, and to a note on the plan's D5 for the keys that still don't fit (D2). R2 and R3 added tests: opening the same project again keeps the selections and the filter (D5), and a ticket being dispatched leaves Running empty (D6). The notes in #226's work plan are taken back, and Context says what this issue replaces there. Nothing was pushed back on.
