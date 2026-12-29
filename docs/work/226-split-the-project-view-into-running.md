# Work plan: Split the Project view into Running, Outside, Backlog and Archived tabs

**Issue:** [#226](https://github.com/mayusuk/Focus/issues/226) (feature)
**Branch:** `issue/226-split-the-project-view-into-running`
**Base:** `origin/main @ 1b5feb3` (checked before branching)
**Status:** Done

## Summary

The Project view's one list becomes four tabs, each with a list of its own: Running, Outside, Backlog and Archived, on the keys `1` to `4` as well as Tab and Shift-Tab. The jump key, notifications and `focus open` go to the tab that holds the session. A dispatch from Backlog, a link and an unlink leave the developer on the tab they are on, and say what happened.

## Context

- Spec: FR-051, FR-014, FR-036, FR-045, FR-047, US1.11, US8.2, US8.3. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T2, with D1, D5, D10, D12 and D13.
- `internal/tui/project.go` builds one list in `setRows`; Archived is the pane's second page. `shown()` already is the list of the page shown, and the actions, hints and panel go by it.
- `selectKey` is the row to select once it shows. The jump key, `focus open` and a dispatch all set it.
- `turnPage` in `actions.go` turns the focused pane's page, and the view doesn't hear of it. D13 needs it to.
- `standingText` in `started.go` lights a text when something is wrong and mutes it otherwise, which is the difference D12 asks for.
- Counts, badges, the keys in the page bar and the first tab are T3 (#227); a ticket's page is T5 (#229).

## Approach

- `ProjectView.lists` holds one `List` per page, in tab order. `setRows` builds each, and each keeps its selection by itself.
- `openRow` shows the page the row should be on and sets `selectKey` with `showKey`; `setRows` selects the row in the list that has it, and shows that page when `showKey` is set. A dispatch again from a session's row sets `selectKey` alone, and a dispatch from Backlog neither.
- A view can hear of a turned page (`PageTurner`). The Project view then closes the panel.
- `Status` and `Above` are per page: Running has the workflow's standing; Backlog has the filter, the stale text, and the standing while it is a problem.

## Steps

- [x] Split the list into four pages with their rows, notes and headers, and the actions `tab-running`, `tab-outside`, `tab-backlog` and `tab-archived`.
- [x] Route selections: jump and open, dispatch, link and unlink, outside sessions that go, ticket groups.
- [x] Hints, messages and empty states for each tab, and the test over every action on every tab.
- [x] Update the unit tests and snapshots.
- [x] Update the end-to-end tests.
- [x] Update `README.md`, the release checks, and the earlier plans' decisions.

## Acceptance criteria

- Each kind of row shows in its own tab only, and state order holds in Running and Outside.
- `1` to `4`, Tab and Shift-Tab reach every tab, the keys can be remapped, and the hints and Help name them.
- The jump key, a notification and `focus open` show the tab that holds the session, select it and open peek.
- Linking an outside session moves it to Running, and unlinking moves it to Outside. The tab that shows doesn't change, the selection goes to a neighbouring row, and a message says where the session went (D10).
- Archived keeps its order, the latest first.
- The panel closes when the tab changes (D13), and the workflow's standing shows on Running, and on Backlog while a problem holds it up (D12).
- The Backlog tab names the active filter in its list as well as in the header (D5).
- After a dispatch from Backlog, Backlog still shows, a message says the session started, and the selection stays near the dispatched ticket. A failed dispatch still says why.
- Each empty tab says so and what to do next (FR-045), including for a project that isn't in the config.
- The filter applies to Backlog; asking for it on another tab says where it works.
- A test goes over every action of the Project view on every tab: each works or says why not.
- Each tab keeps its own selection when the developer leaves it and comes back.
- `README.md` and `docs/release-check-phase-4.md` describe the tabs instead of the Archived page and Unlinked.
- Snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes.

## Decisions

- **D1** [gap] FR-051, plan D1: The actions are `tab-running`, `tab-outside`, `tab-backlog` and `tab-archived`. Why: `archived` alone would clash with `archive` when the command line completes it.
- **D2** [gap] FR-051, FR-014: Outside groups its sessions under the same state headings as Running, in place of the one heading Unlinked. Why: the tab already says what they are, and the plan asks for state order there.
- **D3** [gap] FR-051, plan D5: The page bar keeps only Archived's count, and shows the tabs without their keys. Why: counts, keys and badges are #227; until then Help names the keys, and so does the hint line where it has room: at 80 columns that is on an empty tab, on a ticket and on a few sessions' rows, since a session's own keys come first. **Changed by #227** (`docs/work/227-show-counts-and-badges-on-the-tabs-and.md`, D1 and D2)**:** the bar shows each tab's key and count, and a badge on Running and Outside.
- **D4** [ambiguity] FR-004, plan D5: The filter and the stale text show only in Backlog's header, and the filter stays while another tab shows. Esc clears it on Backlog and goes back on the others. Why: it narrows nothing else, and clearing what doesn't show would surprise.
- **D5** [gap] FR-051, FR-052: Until a ticket has a page of its own (#229), Enter on one says it has no session to peek at yet and names the key that dispatches it, or that it is already starting. Enter on an empty tab says there is no session there. Why: Backlog has nothing to peek at (plan D13), and a key has to work or say why not.
- **D6** [gap] FR-017, plan D13: The panel also closes when the last session leaves the tab that shows. Why: it would stay open on nothing.
- **D7** [ambiguity] FR-051, US1.4: A dispatch from the backlog selects nothing on Running. A dispatch again, from a session's row, selects the new session there, and doesn't change the tab if the developer has gone to another. Why: the first stays in Backlog, and the second already is on Running, next to what it made.
- **D8** [gap] FR-038, FR-039: When b or a click opens a session that hasn't been read yet and the developer goes to another tab first, the tab stays. Why: a tab that changes by itself would take their place away (plan D3).
- **D9** [gap] FR-051: Opening the project that showed last keeps its tab, as it keeps its selection. Another project opens on Running. Why: the first tab is #227. **Changed by #227** (`docs/work/227-show-counts-and-badges-on-the-tabs-and.md`, D4 and D5)**:** each opening from the Projects view chooses Running, or Backlog when Running is empty, and closes the panel. The selections stay.
- **D10** [gap] FR-051: Tab with the focus in the open panel still says the panel has one page, while `1` to `4` go to their tab from there too. Why: Tab turns the focused pane's pages in every view, and the numbers name a tab.
- **D11** [ambiguity] plan D12: A problem is what the workflow's text shows in amber today. Having no ticket left, or waiting for the first backlog, isn't one. Why: those say nothing is wrong.
- **D12** [gap] FR-028: On a ticket the hints offer Running before the filter, and on an empty tab the other tabs come first. Why: Running is where a dispatched ticket goes, and an empty tab has nothing else to do.
- **D13** [ambiguity] FR-051, FR-026: The key of the tab that already shows does nothing and says nothing, and leaves the panel open. So do `j`, `k`, `gg` and `G` with nowhere to go, as on an empty tab. The issue asks that each action works or says why not; these are the exceptions. Why: the developer already is where the key goes, and a motion with nowhere to go is silent in vim too.

## Verification

The whole `scripts/check.sh`, without `--unit`, because the end-to-end tests change.

## Risks and open questions

- Actions that assumed one list may do nothing on another tab. A test goes over every action on every tab.
- Many snapshots change. Read `TestProjectGolden/states-80x30` and `states-200x30`, then check that the rest changed the same way.

## Outcome

Done as planned: the four tabs with a list and a selection each, the keys `1` to `4`, and every way to a session ending on the tab that holds it. `internal/tui/tabs_test.go` has the tests for the tabs, with one that goes over every action on every tab, with rows and without. The README, the four release checks and the plans of phases 1, 3 and 4 say what changed.

115 snapshots changed and 8 are new: the backlog, an empty Outside, and Outside and Backlog of a project that isn't in the config. The snapshots about the backlog now show its tab. To review them, start with `TestProjectGolden/states-80x30` and `states-200x30`.

Help on the Project view is four lines longer, so two end-to-end tests now press `G` to see its end.

The whole `scripts/check.sh` passed, with the integration tests. No deviations from the approach, and no follow-up issues: counts, badges, the keys in the bar and the first tab are #227, and a ticket's page is #229.

Review round 1: R1 led to D13 and to a check that the silent keys change nothing. R2 and R3 were bugs, now fixed: an outside session that ends during a dispatch again is followed, also when Running's selection was on one, and a failed dispatch names the project once another shows. R4 corrected the requirements D8 and D12 cite, and R5 what D3 says about the hint line at 80 columns. The coverage check found that `TestOpenShowsTheTab` didn't reach D8's case; it does now. Nothing was pushed back on.

Review round 2: R6 and R7 were misleading messages, now fixed: `d` in a project that isn't in the config says that it has no backlog, and Enter on a ticket being dispatched says that it is already starting. Nothing was pushed back on.
