# Work plan: A view can miss a change when the developer switches views during a refresh

**Issue:** [#251](https://github.com/mayusuk/Focus/issues/251) (bug)
**Branch:** `issue/251-a-view-can-miss-a-change-when-the`
**Base:** `origin/main @ 5b3a067` (checked before branching)
**Status:** Done

## Summary

When the developer switched views while the store was being read, the view they went to could stay out of date until something else changed. A read made for another view no longer counts as having shown a change, so the current view loads it at the next tick. This also fixes the flaky `TestProjectNotInTheConfig`.

## Context

- FR-013: states update without the developer refreshing. K10: the TUI checks the store's change counter four times a second, and loads the current view when it moved. The code is `readStore` and `applyRead` in `internal/tui/model.go`.
- **Root cause**, as the issue supposed: `applyRead` skips the data of a read made for another view, but still records the counter that read found (`m.changes, m.read = r.changes, true`). The next ticks find the counter unchanged and load nothing. There are two ways to get there:
  - The current view loaded, the store changed, and then a late read for the view before it found that change. This is the issue's scenario.
  - The current view's own load failed, which asks for another at the next tick (`m.read = false`), and a late read for the view before it cancelled that.
- **The flaky test** takes the second way. It goes back with `m.Back()`, drops the load that this returns, and sets `m.read = false` instead. A read for the Project view may still be running then, such as the one after the reply. When it arrives after the switch, the Projects view never loads. With each read outside the tick delayed by 300 ms, the test failed 20 of 20 times with CI's message, `switching_test.go:436: after 5s: the rows ["api" "Not in the config" "docs"]`.

## Approach

In `applyRead`, a read for a view that isn't the current one sets `m.read = false`, as a failed load does, so the next tick loads the current view. Its counts are still taken in, as before. The cost is at most one more load after a switch.

## Steps

- [x] Add a test that puts both ways in order, without timing, and fails.
- [x] Don't count a read for another view as read.

## Acceptance criteria

- The cause is confirmed by a test that puts the issue's steps in order without relying on timing, and that fails before the fix.
- A read for a view that is no longer current never stops the current view from loading a change.
- `TestProjectNotInTheConfig` keeps its assertions and its time limit.
- `scripts/check.sh` passes.

## Decisions

None.

## Verification

The whole `scripts/check.sh`, without `--unit`, and `TestProjectNotInTheConfig` with the delay above, before and after the fix.

## Risks and open questions

- Loading over and over: only a read that started before a switch asks for another, and the next one is for the current view, so it ends there. The test checks it.
- Left as it is: a late read for one project, when the developer went to another project within the Project view, still counts as read. Its data isn't shown either. That matters only if the new project's own load also failed: a load that succeeds is always at least as new as the late read's counter.

## Outcome

Done as planned. The issue's cause was right. It names the first way to lose a change; the flaky test took the second, where no change after the switch is needed.

- `TestALateReadForAnotherViewHidesNoChange` puts both ways in order by running each read by hand. Both cases failed before the fix and pass after it.
- `TestProjectNotInTheConfig`, unchanged, with each read outside the tick delayed by 300 ms (not committed): 20 of 20 runs failed before the fix, at line 436 with CI's message, and 20 of 20 passed after it.
- The whole `scripts/check.sh`, with the integration tests, passed on its first run.

No follow-up issues.
