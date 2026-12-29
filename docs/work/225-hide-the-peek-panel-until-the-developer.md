# Work plan: Hide the peek panel until the developer opens it

**Issue:** [#225](https://github.com/mayusuk/Focus/issues/225) (feature)
**Branch:** `issue/225-hide-the-peek-panel-until-the-developer`
**Base:** `origin/main @ 79f6362` (checked before branching)
**Status:** In progress

## Summary

The Project view's peek panel is hidden until the developer opens it, so the list has the whole width. Closing it gives the list the focus back, unzoomed, and one Esc closes only the panel on every kind of row. The note that a Done ticket group's ticket is still open moves from the panel to a line under the group's row, where it shows without the panel.

## Context

- Spec: the Views table's Peek panel row ("hidden until the developer opens it"), FR-017, FR-038. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T1 and decision D9.
- `Pane.Hidden` (`internal/tui/view.go`) already leaves a pane out of the layout, the focus, `next-pane` and `zoom`. The Projects view's panel uses it, with `resetPanes` in `outside.go` for the focus and zoom.
- Two closes have no `Model` at hand: `ShowProject`, and `followOutside` when the selected outside session ends. `Shown` runs after both, once the view has its data.
- `groupPeek` in `ticket_group.go` is the only place that shows the still-open note.

## Approach

- `NewProjectView`'s peek pane gets `Hidden: v.peekHidden`, and `PeekClosedText` goes.
- `resetPanes` takes the view's ID and serves both views. The Project view calls it where the panel opens or closes, and in `Shown` while the panel is closed.
- `Clear` returns true after closing the panel, on every kind of row.
- `Hints` offers zoom only while the panel is open.
- `groupRow` draws the note under its repos' line, wrapped, and `groupPeek` no longer does.

## Steps

- [ ] Hide the closed panel, with focus, zoom, Esc and hints, and their tests and snapshots.
- [ ] Move the still-open note under the ticket group's row, with its tests and snapshots.
- [ ] Update the end-to-end tests and `README.md`.

## Acceptance criteria

- With the panel closed, the list takes the whole width at 80 and 200 columns, and no peek pane shows.
- Enter on a session opens the panel beside the list, and Enter again closes it.
- The jump key, a notification and `focus open` open a session with the panel showing.
- Closing the panel while it is focused or zoomed gives the focus back to the list, unzoomed.
- A finished ticket group whose ticket is still open says so under its row, without the panel (D9).
- With the panel open, one Esc closes only the panel, on every kind of row.
- Next-pane and zoom do nothing harmful while only one pane shows, and the hints leave out what doesn't apply.
- Snapshots and the end-to-end tests are updated, and `scripts/check.sh` passes.

## Decisions

- **D1** [gap] FR-028, FR-027: While the panel is closed the hints leave out zoom, and Ctrl-W and `z` answer "This view has one pane", as on the Projects view. Why: both need a second pane.
- **D2** [gap] FR-017: However the panel was left, it opens beside the list, with the list focused and nothing zoomed. Why: the Projects view's panel already works this way, and so do the jump key and notifications.

## Verification

The whole `scripts/check.sh`, without `--unit`, because the end-to-end tests change.

## Risks and open questions

- Many snapshots change because the list is wider. Read one state at both widths, then check that the rest changed the same way.

## Outcome

_Filled in before shipping._
