# Plan: Project tabs and ticket details

**Status:** Issues created
**Base:** `origin/main @ f26c240`
**Tracking issue:** #224

## Goal

The Project view shows running work, outside sessions, the backlog and archived sessions in tabs of their own, gives its list the full width until the developer opens peek, and lets them read a ticket without leaving Focus. This implements FR-051 and FR-052 and the changes to FR-014, FR-036, FR-047 and FR-049 in `specs/001-focus-v1/spec.md`, which this plan's pull request also carries.

## Context

- `internal/tui/project.go` builds one list, `v.list`, in `setRows`: session groups in state order, then Unlinked, then Backlog. Archived is the pane's second page (`sessionsPage`, `archivedPage`). Many actions, tests and end-to-end tests assume that one list.
- `internal/tui/view.go` has what tabs need: a `Pane` with `Pages`, `Turn` for Tab and Shift-Tab, a `Status` for the header, and `Pane.Hidden` for a closed panel.
- `internal/tui/peek.go` keeps the panel's state in `v.peek.open`, but its pane always shows. `openRow` in `attach.go` opens a session for the jump key, notifications and `focus open`.
- `internal/store/tickets.go` already keeps each ticket's body, author, labels, assignees, URL and creation date, so ticket details need no network.
- No action uses a digit or `t`. `]` and `[` are bound in the Diff view only.
- `plans/phase-1-core-loop/plan.md` chose "One list, not two pages" because of FR-014's "all above the backlog". The changed FR-014 replaces that decision.
- Issue #216 asks for a ticket panel with comments and an open-in-browser key.

## Approach

The Project view's first pane gets four pages, each with its own `List`: Running, Outside, Backlog and Archived. `shown()` stays the one way to ask what is selected, so actions follow the page shown. Anything that opens a row (the jump key, notifications, `focus open`) first finds the page that holds it.

The peek pane is hidden through `Pane.Hidden` while the panel is closed. Ticket details are a state of the Project view rather than a sixth view: while they show, they take the whole body, and Esc returns to the page, row and panel they were opened from.

The tasks build on each other in `project.go`, so each depends on the one before it, and they are worked one at a time.

## Decisions

- **D1** [gap] FR-051: The tab keys are `1` to `4`, as actions of their own that can be remapped. Why: the owner chose number keys; no action uses digits.
- **D2** [gap] FR-052: `t` opens a session's ticket, and `]` and `[` move to the next and previous ticket on the ticket page. Why: the keys are free there, and `]` and `[` already mean next and previous in the Diff view.
- **D3** [ambiguity] FR-051: The first tab is chosen once, when a project is opened from the Projects view and the read made on opening it is back, not from data left over from last time. That includes opening the same project again. Coming back from Diff, Help, an attach or the editor keeps the tab, and a later refresh never changes it. Why: a tab that moves by itself would take the developer's place away.
- **D4** [ambiguity] FR-051: With Running empty and an outside session blocked, the project opens on Backlog, and Outside's badge shows. Why: it follows the rule as the owner chose it.
- **D5** [gap] FR-051: When the bar doesn't fit, the tabs' counts go first, then inactive tabs shorten their names. Keys and badges always stay. The filter, stale and workflow texts take what room is left, and none is lost when it is cut: Backlog's heading names the filter and its stale note says the error, and the workflow's text shows above the list when there is room. Why: at 80 columns with peek open the bar has about 44 columns, and the badge matters most. **Changed by #227** (`docs/work/227-show-counts-and-badges-on-the-tabs-and.md`, D2)**:** keys remapped to ones too wide for the narrowest bar go, so that the badges stay.
- **D6** [gap] FR-052: A ticket's description shows as rendered Markdown, using Glamour v2 (`charm.land/glamour/v2`). Why: the owner asked for it. In a trial, v2.2.0 built with this repository's Bubble Tea and Lip Gloss versions and wrapped to the width given. It adds dependencies such as goldmark and chroma, and raises a few that exist. **Changed by #229** (`docs/work/229-read-a-ticket-s-details-from-the-backlog.md`, D1 and D4)**:** it is v2.3.0, and a description that takes over a second to render shows as plain text.
- **D7** [gap] FR-052: Comments and an open-in-browser key are left to issue #216. Why: the owner asked for no comments for now.
- **D8** [gap] FR-049: The Done line starts folded each time a project is opened, in D3's sense, and shows `✓ Done (n)`. Why: Done sessions need the least attention.
- **D9** [gap] FR-040, FR-017: Enter on a ticket group's row keeps opening and closing the group. The note that a finished group's ticket is still open, which only the group's panel showed, moves to a line under the group's row. Why: with the panel hidden, no key would reach it.
- **D10** [ambiguity] US8.3: After linking an outside session, the developer stays in Outside, and a message says the session moved to Running. Unlinking from Running stays in Running in the same way. Why: it matches staying in Backlog after a dispatch.
- **D11** [gap] FR-051, FR-049: Tab counts, badges and the Done line count sessions, so a group of two counts as two. Backlog's count is its tickets. State headings keep counting rows. Why: the status line counts sessions, and the badges must agree with it.
- **D12** [gap] FR-035: How the project's workflow stands shows on the Running tab, and also on Backlog while a problem keeps the workflow from starting sessions. Why: it is about Running's sessions, but a project with none opens on Backlog, where the problem would go unseen.
- **D13** [gap] FR-017: The peek panel closes when the developer goes to another tab. Why: Backlog has nothing to peek at, and each tab then starts at full width.
- **D14** [gap] FR-026: Search finds a folded Done session only while the Done line is open, unlike a closed ticket group, whose row matches its sessions. Why: one line for many finished sessions would match almost anything.
- **D15** [gap] FR-052: A dispatch from a session's ticket page goes back to the tab the page was opened from. Why: dispatching never moves the developer to another tab.

## Out of scope

- Ticket comments, showing images, and opening a ticket in the browser (#216).
- Any change to the Projects and Diff views, or to what peek can answer.
- Any change to the state rules, the counts or notifications.

## Risks and open questions

- Actions that assumed one list may do nothing on another tab. T2 has to test every Project view action on every tab.
- About 110 snapshots show today's page bar, so T1 and T2 have large diffs. Reviewers should read the snapshots for one state at both widths, then check that the rest changed the same way.
- Ticket text comes from other people. T5 must stop it moving the cursor or changing colours, by cleaning the text before Glamour renders it rather than relying on Glamour.

## Tasks

### T1: Hide the peek panel until the developer opens it (#225)
Give the Project view's peek pane (`NewProjectView` in `internal/tui/project.go`) a `Hidden` function that is true while `v.peek.open` is false, so the list takes the full width. Enter, the jump key, a notification and `focus open` show it as they do now. Remove the placeholder text the closed panel showed. Focus and zoom must stay right when the panel closes while it has them. A ticket group's row needs care: today its panel text shows even while the panel is closed (`peekAbove`), and Esc on it closes the panel and also leaves the project (`ProjectView.Clear`). Follow D9. Spec: Views table, Peek panel; FR-017; FR-038.

**Depends on:** —

**Acceptance criteria:**
- With the panel closed, the list takes the whole width at 80 and 200 columns, and no peek pane shows.
- Enter on a session opens the panel beside the list, and Enter again closes it.
- The jump key, a notification and `focus open` open a session with the panel showing.
- Closing the panel while it is focused or zoomed gives the focus back to the list, unzoomed.
- A finished ticket group whose ticket is still open says so under its row, without the panel (D9).
- With the panel open, one Esc closes only the panel, on every kind of row.
- Next-pane and zoom do nothing harmful while only one pane shows, and the hints leave out what doesn't apply.
- Snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes.

### T2: Split the Project view into Running, Outside, Backlog and Archived tabs (#226)
Replace the single list in `internal/tui/project.go` with one `List` per page, in this order: Running, Outside, Backlog, Archived (FR-051). Running holds unarchived Focus and workflow sessions, ticket groups and linked outside sessions, in state order with today's headings (FR-014). Outside holds the project's outside sessions with no ticket, in state order. Backlog holds the tickets, with its filter, stale and loading notes. Add an action per tab, on `1` to `4` (D1). Route everything that selects a row to the page that holds it: `openRow` in `attach.go`, `selectKey`, `followOutside` in `outside.go`, and the ticket group code in `ticket_group.go`. A dispatch from Backlog stays there and says the session started. Until T3, a project opens on Running.

**Depends on:** T1

**Acceptance criteria:**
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

### T3: Show counts and badges on the tabs, and choose the first tab (#227)
Show each tab's count in the page bar (D11), and an amber `◆n` on Running and Outside for their blocked and failed sessions (FR-051). When a project is opened, show Running, or Backlog when Running is empty (D3, D4). `ShowProject` does nothing when the project is the same one, so opening it again needs its own handling. When the bar doesn't fit, follow D5. The code is in `internal/tui/project.go` and the pane header in `internal/tui/view.go`.

**Depends on:** T2

**Acceptance criteria:**
- Running and Outside show how many of their sessions are blocked or failed, in amber, and show no badge at zero. The count updates without a key being pressed.
- The badge can be read without colour.
- A project with anything in Running opens on Running; one with nothing there opens on Backlog.
- Archived never shows a badge, even with a Failed session in it.
- Opening the same project again from the Projects view chooses the tab afresh, counting a session that started while Projects showed; coming back from Diff, Help, an attach or the editor keeps it.
- A session starting, ending or being archived never changes the tab that shows.
- The jump key and notifications override the first tab.
- At 80 columns with peek open, all four tabs, their keys and their badges fit, and the active tab shows its full name.
- Snapshots cover the bar at 80 and 200 columns with peek open and closed, and `scripts/check.sh` passes.

### T4: Fold Done sessions into one line (#228)
In the Running tab, show Done sessions and Done ticket groups as one line, `✓ Done (n)`, after the stopped ones (FR-049, D11). Enter opens and closes it, as it does a ticket group. It starts folded each time a project is opened (D8). See `openGroups` and `groupRow` in `internal/tui/ticket_group.go` for the pattern.

**Depends on:** T3

**Acceptance criteria:**
- With one or more Done sessions, one line shows their count; with none, no line shows.
- Enter opens and closes the line, and the hint says which it will do.
- Selecting a Done session from elsewhere, such as `focus open`, opens the line.
- When the selected session becomes Done, it stays selected and visible, and the cleanup offer still follows.
- Actions on the folded line that need a session say to open it first.
- Search finds a Done session only while the line is open (D14).
- While a Done ticket group's ticket is still open, the folded line says how many, such as `✓ Done (2) · 1 ticket still open`, and the group's own note (D9) shows once the line is open.
- Opening the same project again from the Projects view folds the line.
- Snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes. `test/e2e/zz_suite_test.go` and `projects_test.go` look for Done rows.

### T5: Read a ticket's details from the backlog (#229)
Enter on a ticket in the Backlog tab opens its details over the whole body of the Project view (FR-052): title, repository, labels, author, assignees, age and description, from the stored ticket (`internal/store/tickets.go`). It is a state of the Project view, not a new view. `j`, `k`, `gg` and `G` scroll, `]` and `[` move to the next and previous ticket in the list as filtered, `d` dispatches, and Esc returns to the ticket's row. A last line says that comments aren't shown and that the agent gets them at dispatch (FR-009). The description shows as rendered Markdown through Glamour v2 (D6), in a style that uses the palette in `internal/tui/style.go`, and is rendered again only when the ticket or the width changes.

**Depends on:** T4

**Acceptance criteria:**
- Enter opens the details at full width without a network call, and Esc returns to the row of the ticket last shown.
- `]` and `[` follow the filtered order and stop at the ends with a message.
- `d` opens the dispatch picker for the ticket shown, and a dispatch returns to Backlog.
- A ticket with no description says so.
- Headings, emphasis, lists, task lists, links, quotes, tables and code blocks show rendered; an image shows its alternative text and link. If rendering fails, the plain text shows.
- A long description scrolls to its end at 80x24, and long lines, code, tables and wide characters stay inside the page.
- Control characters and escape sequences in any ticket field can't move the cursor or change colours, including ones written as HTML entities; a test covers each field.
- A ticket that leaves the backlog while it is open stays readable, and the page says it is gone from the list.
- The jump key and notifications leave the page and open their session.
- Snapshots at 80 and 200 columns are added, the hints, Help and `README.md` list the keys, the end-to-end tests are updated, and `scripts/check.sh` passes.

### T6: Open a session's ticket with one key (#230)
`t` on a session's row, on a ticket group's row, or while peek is open shows that session's ticket on the page from T5 (FR-052). Esc returns to the same tab and row, with peek as it was. Peek's header names the ticket with the key beside it. `d` keeps the existing dispatch-again rules and warning (US1.5).

**Depends on:** T5

**Acceptance criteria:**
- `t` works on Running and Archived sessions, ticket groups and linked outside sessions.
- Esc returns to the same tab and row, with peek open or closed as before.
- A session with no ticket says so, and an unlinked outside session names the link key.
- A ticket no longer in the stored list shows what the session kept, and says the description isn't available.
- `]` and `[` don't move between tickets when the page was opened from a session.
- A session that becomes blocked while the page is open raises the counts and leaves the page open.
- `d` from here follows the dispatch-again rules, with the warning, and a dispatch goes back to the tab the page was opened from (D15).
- Peek, hints, Help and `README.md` show the key, snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes.
