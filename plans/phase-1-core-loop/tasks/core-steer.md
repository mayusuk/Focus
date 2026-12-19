# Reply, follow up, approve, deny, stop, mark done and send a failing check

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, US3.1, US3.2, US3.6, US4.5 to US4.7, FR-017, FR-020, FR-041, FR-042, FR-050, Session state rules (rules 1 and 2, and the paragraph after them); `specs/001-focus-v1/plan.md`, Key decisions K6, K7 and K15.

## What to build

Commands in `internal/core`. Each one changes the store, then calls `Recompute`.

- **`Reply(sessionID, text)`** for a Blocked session, and **`FollowUp(sessionID, text)`** for one that is Ready for review (FR-041). Both call `Prompt` (a new mark, so the finish signal must come again), then `SessionHost.Paste`. Empty text is refused. A Failed or Stopped session is refused with "resume comes in a later version" (resume is Phase 3).
- **`Approve(requestID)` and `Deny(requestID, note)`** call `Answer` from `permission-hold`, and pass on its "no longer waiting; attach to answer it" error.
- **`Stop(sessionID)`** sets the stopped flag first (rule 1 wins at once), then `SessionHost.Stop`. The worktree stays (US3.6). Stopping a session that has already exited still sets the flag.
- **`MarkDone(sessionID)`** sets the done flag (rule 2) (FR-050). Phase 3 adds the cleanup offer.
- **`SendFailedCheck(sessionID, check)`** gets the session's PR and `FailedCheckLog` for that check. It sends a prompt through `Prompt` and `Paste`: "The pull request check <name> failed. Fix it and push again." followed by the log. The session returns to Working (FR-042, US4.7).
- Every command refuses a session from another host or one with no tmux target with a clear message. Outside sessions are Phase 4, but the guard is cheap.

## Acceptance criteria

- [ ] Unit tests with fake host and code host: each command's store changes, the pasted text, and the state after `Recompute` (Reply → Working; FollowUp from Ready for review → Working and a new mark; Stop → Stopped; MarkDone → Done; SendFailedCheck → Working, with the check's name and log in the pasted text).
- [ ] Refusals are tested: empty text, a reply to a Failed or Stopped session, an answer to a released request, a failed check that doesn't exist.
- [ ] After a follow-up, an old PR alone doesn't make the session Ready for review again (the finish signal must come after the new mark).
- [ ] Integration (with `-tags integration`) with `test/fakeagent`: a reply reaches the agent and the session returns to Working; Stop ends the pane and the worktree stays.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
