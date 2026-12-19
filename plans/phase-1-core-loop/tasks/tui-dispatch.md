# Dispatch picker, and dispatching again from a session's row

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J2, US1.1, US1.2, US1.5 to US1.7, US1.9, US5.3, FR-007, FR-009, FR-032; `specs/001-focus-v1/plan.md`, Configuration (keymap `d = dispatch`). See plan.md decision 10.

## What to build

- **`d` on a backlog ticket** opens a small picker over the Project view, holding:
  - the agent (Claude Code only in Phase 1, shown so Phase 2 adds Codex in place; a missing or logged-out agent shows its fix and can't be picked);
  - the model, defaulting to the project's (US1.6), with the driver's models plus free text;
  - the repo, defaulting to the ticket's own (US1.7), as a single choice among the project's repos in Phase 1;
  - an optional note, typed in Insert mode (US1.2).
  Enter dispatches with the defaults straight away, so dispatching the usual way takes two keys: `d`, then Enter. Esc cancels.
- **While dispatching,** the row shows "Starting…", and the picker closes. On success, the ticket leaves the backlog and the session appears under Working with its ticket, agent, model and branch (US1.9). On failure, the error shows in the status line's message area and on the session's row (Failed).
- **Dispatch again (FR-007, US1.5):** on a Stopped or Done session's row, the `dispatch-again` action warns "This ticket already has a session. Start a second one in a new worktree? [y/N]", then opens the same picker.

## Acceptance criteria

- [ ] teatest with a fake `core.Dispatch`: `d` then Enter dispatches with the project's agent and model and the ticket's repo; changing the model and typing a note passes them on; Esc cancels and dispatches nothing.
- [ ] A missing agent shows its fix in the picker and can't be dispatched to (US5.3).
- [ ] Dispatch again shows the warning; `n` does nothing, and `y` opens the picker and dispatches with the again flag.
- [ ] A dispatch error shows in the message area.
- [ ] `scripts/check.sh --unit` passes.
