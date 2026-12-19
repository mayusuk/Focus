# Dispatch a ticket to Claude Code in a new worktree, with the workflow's first prompt

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J2, US1.1 to US1.7, US1.9, FR-007 to FR-010, FR-032, SC-006, Edge cases (dispatching a ticket that already has a session); `specs/001-focus-v1/plan.md`, Architecture (Core), Finish signals (the prompt mark), Configuration (workflow files).

## What to build

`internal/core`: `Dispatch(ctx, DispatchRequest)`, where the request holds the project, the ticket, the agent (Claude only in Phase 1), the model, one repo, an optional note, and whether this dispatches again.

1. **Check the agent** with the driver's `Check`. If it is missing or logged out, refuse with the fix (FR-032).
2. **Check for an existing session.** If a session (not archived) already works this ticket and this isn't a dispatch again, refuse with "this ticket already has a session". A dispatch again goes ahead (FR-007, US1.5); the warning is the TUI's job.
3. **Fetch the ticket** with comments through `Tracker.Get`, and render the project's workflow template with the ticket and the note (FR-009).
4. **Create the worktree** with `BranchName` and `Create`, from the repo's base branch.
5. **Insert the session row:** origin `focus`, host from `Where()`, a new Focus session ID, the agent's session UUID, the worktree, branch, base, and the prompt mark (now, plus the pushed and local heads from `Heads`). Append a `focus` prompt event so the session counts as mid-turn for 30 seconds, then recompute.
6. **Start the agent** with `SessionHost.Start(id, worktree, driver.LaunchCommand(...), env)`, where `env` has `FOCUS_SESSION` and the absolute path of `focus`, so the agent's `focus done` works. Store the tmux target.
7. **On any failure after step 4,** record the session as Failed with the error as its last output, keep the worktree (never delete work), and return the error. A failure before step 4 leaves nothing behind.

Also in `internal/core`: `Prompt(sessionID, text)` takes a new prompt mark (time and heads) and appends a prompt event. `core-steer` uses it for every reply and follow-up.

## Acceptance criteria

- [ ] Unit tests with fakes for the tracker, host and driver, and real git in temp repos: the right worktree path, branch (`pr-#n`, then `pr-#n-2` on a dispatch again), base branch, argv, environment and stored row; the first prompt contains the ticket's title, body and comments, then the note.
- [ ] A missing or logged-out agent is refused with its fix, and nothing is created.
- [ ] A second dispatch without the dispatch-again flag is refused, and with it, a second session and worktree are created.
- [ ] A host `Start` failure leaves a Failed session with the error, and the worktree in place.
- [ ] The developer's checkout is unchanged after every test (SC-006): same branch, same status, no new files.
- [ ] Integration (with `-tags integration`): dispatching to `test/fakeagent` in real tmux shows Working within 10 seconds, the pane runs in the worktree, and the fake agent received the rendered first prompt.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
