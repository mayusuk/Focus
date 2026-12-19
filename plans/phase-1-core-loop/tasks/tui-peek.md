# Peek panel: latest output, question or permission, with reply, approve, deny, stop and mark done

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J3.2 to J3.4, J5.4, US3.1 to US3.3, US3.6, US4.5, US4.6, FR-017, FR-020, FR-038 (one key from a row), FR-041, FR-050, Views (Peek panel), Edge cases (a permission prompt with more choices); `specs/001-focus-v1/plan.md`, Configuration (keymap: `enter = peek`, `y = approve`, `n = deny`, `m = mark-done`).

## What to build

The peek panel in `internal/tui`, beside the Project view's list. It opens on Enter and follows the cursor while open (the prototype's "panel beside the list" choice; the spec leaves this to the build).

- **What it shows:**
  - Blocked: question shows the question's text in full.
  - Blocked: permission shows each held request (tool and input), one under another, each with approve and deny. A request with more choices also says "More choices: attach with a".
  - Blocked: limit or login shows the kind and what to do.
  - Blocked: unclear shows "Focus can't tell what the agent is doing" and the hint to check `focus doctor` (plan.md, rule 11).
  - Failed shows its last output.
  - Otherwise it shows the latest output from `Capture` (the last 40 lines), refreshed while open.
- **Actions from the panel:** `r` starts a reply in Insert mode (Enter sends, Esc cancels): `Reply` for Blocked, `FollowUp` for Ready for review (US4.6). `y` and `n` approve or deny the selected request, and `n` lets the developer type an optional note first. `s` stops the session after a confirmation. `m` marks it done. Each result shows at once; a refused answer ("no longer waiting; attach to answer it") shows in the message area.
- The panel's keys work on the selected row with the panel closed too, so peek, reply and the rest are one key from a row (FR-038).
- An action that doesn't apply to the session's state is hidden from the hints and refused with a message, never silently ignored.

## Acceptance criteria

- [ ] teatest with a fake core and a seeded store: a snapshot of the panel for each Blocked reason, Failed, Working and Ready for review.
- [ ] Reply sends the typed text to `Reply`, follow-up to `FollowUp`, approve and deny to the right request ID with the note; stop asks first; mark done calls `MarkDone`.
- [ ] Two held requests are listed and answered one at a time.
- [ ] A request with more choices shows the attach hint (US3.3).
- [ ] A refused answer shows its message.
- [ ] `scripts/check.sh --unit` passes.
