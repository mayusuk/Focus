# Hold a PermissionRequest hook for the panel, answer it by request ID, and release it

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-017, US3.2, US3.3, Edge cases (a permission prompt with more choices); `specs/001-focus-v1/plan.md`, Key decisions K7 and K12, Risk R1. References: `spikes/FINDINGS.md` (proposed change 5; Inputs for Phase 1), `spikes/r1-permission-hold/` (`hold.go`, `store.go`, `FINDINGS.md`, Recommendation for Phase 1).

## What to build

In `focus hook claude`, for a PermissionRequest from a session Focus started (`FOCUS_SESSION` set and known):

- Record the event and a `requests` row with status `held`, keyed by the request ID (not the session, since one session can hold several at once), then recompute, so the session shows Blocked: permission.
- **Wait** for an answer, checking the store's change counter at least four times a second. The answer is claimed atomically: one conditional `UPDATE … WHERE status = 'held'` moves the row to `allowed` or `denied`. Then the hook prints the driver's `PermissionAnswer` and exits 0.
- **Release** means exit 0 with no output, so the agent shows its own dialog. Release happens:
  - on attach (the TUI marks every held request of that session `released` before it attaches);
  - at the hold deadline, 5 minutes before the hook's 3600-second timeout;
  - on SIGINT, SIGTERM or SIGHUP;
  - when the parent agent goes away (`os.Getppid` changes, checked every second).
  On any release, the hook withdraws the row before its last look, so a racing panel answer either was claimed and printed, or is refused. It never denies by accident.
- **Panel side** (`internal/core`): `Answer(requestID, allow, note)` succeeds only if the claim succeeds, and otherwise returns "this request is no longer waiting; attach to answer it". A late answer can never approve the session's next request.
- **What the panel can answer.** A request whose payload offers choices beyond approve or deny (Claude Code's `permission_suggestions`, such as "always allow") is still held, so approve and deny still work. The panel says the other choices need attach (US3.3).
- An outside session (no `FOCUS_SESSION`) is never held (plan.md decision 8).

## Acceptance criteria

- [ ] Unit tests with a temporary store: allow, deny with a note and deny without one each print the right JSON. A held request survives at least 2 seconds with no answer and no CPU spin (the wait uses the counter, not a busy loop).
- [ ] Race tests: an answer racing the deadline is either printed or refused, never lost silently; two answers racing on one request, exactly one wins; an answer for a request that was released is refused.
- [ ] Two requests held at once for one session are each answered on their own.
- [ ] Release on attach, deadline (with the deadline shortened for the test), each signal, and parent exit all exit 0 with no output, and leave the row `released`.
- [ ] Integration (with `-tags integration`): `test/fakeagent` in real tmux asks for permission, a panel answer through `core.Answer` reaches it ("approved" in the pane), and the session goes back to Working; on release, the fake agent's own dialog appears.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
- [ ] The PR says whether the owner's R1 manual check for Claude Code (`spikes/r1-permission-hold/FINDINGS.md`) has been run. If it has failed, stop and flag it for the owner (plan.md decision 4).
