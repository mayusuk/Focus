# focus hook codex: the shared hook path, held permissions, the agent's session ID and the untrusted-hooks hint

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/plan.md`: Commands (`focus hook claude`, `focus hook codex`), Session state engine, Key decisions K7 and K13, Risks R1 and R6.
- `specs/001-focus-v1/spec.md`: FR-012, FR-013, FR-017, US5.2, J0.4.

References: `cmd/focus/hook.go`, `internal/core/hook.go`, `internal/core/permission.go` and `internal/core/recompute.go` as Phase 1 built them; Phase 1 plan decisions 8, 20 and 21; this plan's decisions 6 and 7.

## What to build

- **`focus hook codex`** reads the hook's JSON on stdin and goes through the same path as `focus hook claude`: record the event, check the finish signal on Stop and on exit, recompute, and hold a PermissionRequest for the panel. The path picks its driver from `core.Drivers` by the command's agent name. Replace the `claude.Name` special cases in `cmd/focus/hook.go`, including the hold deadline (each driver's PermissionRequest timeout less `core.HoldMargin`) and the answer printed (`Drivers[<agent>].PermissionAnswer`). Update the usage line.
- **Outside sessions do nothing** (Phase 1 decision 8): with `FOCUS_SESSION` unset, `focus hook codex` exits 0 at once with no output. The same holds when the session in `FOCUS_SESSION` belongs to another agent: the hook logs it and records nothing.
- **The agent's session ID from the first hook** (decision 6). If the session row has no agent session ID, the first event that names one stores it, in the same transaction as the event. A later event naming a different ID is recorded and logged as a problem, and never replaces the stored one.
- **The untrusted-hooks hint** (decision 7). When `Recompute` decides Blocked: unclear for a Codex session that has no agent hook event since its first prompt, the waiting hint is "Codex hasn't reported through Focus's hooks: trust them in Codex's /hooks". Other Blocked: unclear hints don't change. A Claude session in the same position keeps Phase 1's no-hooks hint.
- **Exit codes and log** are as Phase 1 decision 20 sets them: a failed hook exits 1, never 2. The log line names `hook codex`.

## Acceptance criteria

- [ ] Unit tests drive `focus hook codex` with each Codex payload and check:
  - the event stored and the state after recompute, for working, Blocked: question, Blocked: permission, Blocked: limit or login, Ready for review after a `pr` signal, Stopped after a clean exit, and Failed after a crash;
  - the agent session ID filled from the first event, and kept when a later event names another.
- [ ] A held Codex PermissionRequest is answered from `core.Answer` with Codex's allow and deny output, and released on attach with exit 0 and no output. The hold deadline comes from the Codex driver's timeout.
- [ ] With `FOCUS_SESSION` unset, or naming a Claude session, `focus hook codex` exits 0 and writes nothing.
- [ ] A Codex session with no hook events shows Blocked: unclear with the trust hint once the prompt window ends. A Claude session in the same position still shows its own hint.
- [ ] `focus hook claude`'s tests pass unchanged.
- [ ] An integration test (`-tags integration`) runs the fake agent in Codex mode in real tmux through ask, permission (approved from `core.Answer`), push and exit, and checks each state.
- [ ] `scripts/check.sh --unit` passes.
