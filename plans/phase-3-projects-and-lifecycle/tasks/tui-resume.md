# A key resumes the selected Stopped or Failed session, with an optional prompt

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, US13.1, FR-046, FR-025, FR-028, Session state rules 4 and 9 ("with a way to resume"), SC-004 and SC-008. Plan decisions 1, 2, 3 and 11.

## What it builds on

`internal/tui/peek.go`: the `Steer` interface, `peekActions`, `refusal`, `peekHints` and the panel's texts for each state. `resume-core` gives `tuiSteer` its `Resume`.

## What to build

- **Action `resume`, key `u`,** in the Project view, with the panel open or closed. It works on a Stopped or Failed session; on any other, the message says what state it is in.
- **The question** is one line in Insert mode: `resume #42, and tell it (optional): `. Enter resumes, with the text as the prompt when there is any; Esc resumes nothing and says so.
- **No conversation to go back to:** when core refuses with `ErrNoConversation`, ask `Focus can't continue #42's conversation. Start the agent again in the same worktree with its first prompt? [y/N]`. Only y or yes starts over, and it keeps the text already typed. The refusal comes back from a command, so ask only if the Project view still shows that session in Normal mode with no overlay, as `stillWantsAttach` checks for attach; otherwise say in the status line that nothing was resumed.
- **Hints and texts:** `resume` comes first in the hints of a Stopped or Failed row, after `peek`. The Failed panel, and a Stopped session's, say that `u` resumes it. The refusals of reply and attach on such a session name `u`.
- **After a resume** the session stays selected as it moves to its new place, and the panel, if open, shows the new pane's output and not the old agent's.

## Acceptance criteria

- [ ] teatest: `u` with text, with none, and with Esc, on a Failed and on a Stopped session; the right command is called with the right text.
- [ ] On a Working, Blocked, Ready for review or Done session and on a backlog ticket, `u` calls nothing and says why.
- [ ] The start-over question: y starts over, with the typed text; n and Esc don't; a refusal that comes back after the developer moved on or started typing asks nothing.
- [ ] A failed resume shows its error, and the row shows the session as the store has it.
- [ ] Golden tests: the hints and the panel of a Failed and of a Stopped session, at 80 and 200 columns.
- [ ] SC-004's registry check in `test/e2e/zz_suite_test.go` presses `u`. Its tour has to resume a session without replaying the first run's script; give the harness a script for resumed sessions if `resume-core` hasn't.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
