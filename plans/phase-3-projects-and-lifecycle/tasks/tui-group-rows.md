# Show a ticket group as one row in its group state, opened to its sessions, and name grouped sessions by repo

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, FR-014 ("A ticket group shows as one row, placed by its group state"), FR-015, FR-038, FR-040, US10.2, US10.3, SC-003. Plan decisions 13, 15, 16 and 17.

## What it builds on

- `rules.GroupState` and the `group_id` column. This task can be built and tested on sessions put in the store with a group ID, before anything dispatches one.
- `internal/tui/project.go`: `orderSessions` and `setRows`, whose lists rows can span lines. `internal/tui/attach.go`: `OpenSession`, which `b` and `focus open` both use.
- #144's alert texts in `internal/core/alerts.go`, which name a session by project and ticket. That is the same for every session of a group.

## What to build

- **One row for a group** of two or more unarchived sessions of a project: the group state from `GroupState`, with the reason and wait when Blocked or Failed; the ticket; and a second line with each repo's own state, such as `api Blocked: question 4m · web Ready for review`. A session not yet recomputed counts as Working. When the line is too long, the sessions that need the developer come first and the rest are counted.
- **Its place** is by its group state among the other sessions (FR-014). Inside Needs you, its wait is the longest among its sessions that are Blocked or Failed. Otherwise its time is the latest change among them. The headings count it once.
- **Enter opens and closes the group.** Open, its sessions follow it, indented, in the config's repo order, with the usual session rows. They stay with the group whatever their own state. A group stays open across reloads until it is closed or the project changes.
- **Every session key works on those rows** as on any other. On the group's own row, dispatch again works on its ticket, once every session is Stopped or Done; the other session keys say to open the group with Enter and choose a session. The hints show only what works.
- **The peek panel on the group's row** lists its sessions with their states and what each waits on. When the group is Done and its ticket is still open, it says that no pull request closes the ticket, so the developer closes it on GitHub.
- **`b` and `focus open`** open the group they need and select the session itself, with its panel open. `b` still goes from session to session (SC-003).
- **Search** finds a closed group by its sessions' branches and repos too.
- **A group with one unarchived session left** shows as a plain row.
- **Names:** wherever a message, question or notification names a grouped session, it says the repo as well, such as `#7 in acme/api`. That covers `label` in the TUI and the alert's title in core.
- Counts in the status line and the Projects view stay counts of sessions.

## Acceptance criteria

- [ ] Table tests of the group's place, state and wait: Blocked with Ready; Failed with Working; both ready; ready with Done; all Done; Stopped with Done, which is Working (decision 16); one not yet recomputed.
- [ ] teatest: open and close; a session moving from Working to Blocked moves the whole group and keeps the selection on the same session; closing a group with one of its sessions selected selects the group; archiving one of two leaves a plain row that is still selected.
- [ ] `b` reaches a Blocked session inside a closed group, opens the group and the panel, and goes on to the group's next Blocked session. `focus open` does the same.
- [ ] Each session key on a group's row calls nothing and says what to do.
- [ ] Two groups of one ticket (dispatched again) are two rows.
- [ ] The counts for a group of two Blocked sessions say Blocked 2.
- [ ] An alert for a grouped session names its repo; one for a plain session reads as before.
- [ ] Golden tests: a closed and an open group, and its panel, at 80 and 200 columns.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
