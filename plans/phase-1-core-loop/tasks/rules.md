# Session state rules: Decide, ticket group state and finish-signal checks as pure functions

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, Session state rules (rules 1 to 11 and the paragraph after them), FR-012, FR-040; `specs/001-focus-v1/plan.md`, Session state engine, Finish signals, Key decisions K14 and K15, Testing strategy (Unit).

## What to build

Package `internal/rules`, with no I/O and no imports beyond the standard library.

- **Types:** `State` (Working, Blocked, ReadyForReview, Done, Failed, Stopped), `Reason` (Permission, LimitOrLogin, Question, Unclear, and none), and `Status{State, Reason}` with a `String()` that the TUI and `focus status` use ("Blocked: permission", and so on).
- **`Facts`** as plan.md's engine table lists them: `StoppedByUser`, `MarkedDone`, `PRMerged`, `MidTurn`, `Exit` (none, clean, crashed with status), `Permission` (pending, or nil), `LimitOrLogin` (kind, or nil), `TurnEnded`, `FinishSignal`. Plus `Idle()` (the turn ended, or the agent ended cleanly) and `Exit.Crashed()` and `Exit.Clean()` as plan.md defines them.
- **`Decide(Facts) Status`**, one `case` per rule row, in the spec's order, exactly as plan.md's code block shows it. Each case has a comment naming its rule number.
- **`GroupState([]Status) Status`** for FR-040: Blocked if any session is Blocked, or Failed if any has failed (Blocked wins when both); otherwise Ready for review once every session is ready or Done, and Done once all are Done; otherwise Working. Phase 1 has no groups yet, but the function is pure and specified, so it lands here.
- **`FactsFrom(events, mark, now)`**: builds `Facts` from a session's events and its prompt mark. Only events after the latest prompt count for turn, permission, limit and finish-signal facts. A resume or follow-up clears the stop and exit facts. A prompt sent by Focus counts as mid-turn for 30 seconds, or until the first agent hook event after it, whichever comes first. A permission is pending from PermissionRequest until it is answered, released, or the next tool event. Event kinds are an enum in this package that `hook-pipeline` maps agent events into, so the rules never see agent-specific names.
- **Finish-signal comparisons**, pure, against the prompt mark (plan.md, Finish signals):
  - `pr`: a PR exists for the branch and its head differs from the pushed head at the mark. At the first prompt nothing was pushed, so any PR counts.
  - `push`: the pushed head differs from the mark.
  - `done`: a `focus done` event after the mark.
  - There is no commit signal.

## Acceptance criteria

- [ ] A table test has at least one case per rule row 1 to 11, and cases that show the order matters: a crashed agent with a pending permission is Failed (4 before 5); a merged PR while mid-turn is Working (3 needs not mid-turn); a finish signal with a clean exit is Ready for review (8 before 9); no facts at all is Blocked: unclear (11).
- [ ] `FactsFrom` tests cover: events before the latest prompt are ignored; a follow-up after Ready for review returns to Working and needs a new finish signal (spec US2.5); the 30-second mid-turn window opens on a prompt and closes on the first hook event or at 30 s; a permission clears on the next tool event; an `idle_prompt` notification after an interrupt counts as the turn ending.
- [ ] Each finish signal has true and false cases, including "PR opened before the latest prompt, with no new commits" (false) and "nothing pushed at the first prompt, any PR" (true).
- [ ] `GroupState` has a case for each sentence of FR-040.
- [ ] The package imports nothing outside the standard library.
- [ ] `scripts/check.sh --unit` passes.
