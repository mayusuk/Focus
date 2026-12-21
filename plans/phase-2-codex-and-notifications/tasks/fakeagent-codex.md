# Fake agent in Codex mode: Codex's arguments, hooks file and payloads

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/plan.md`: Testing strategy ("A fake agent that makes the same hook calls as the real ones"; Integration), Source layout (`test/fakeagent/`).
- `specs/001-focus-v1/spec.md`: SC-005.

References: `test/fakeagent` as Phase 1 built it, and the `codex-driver` task's payloads and launch arguments.

## What to build

`test/fakeagent` gets a Codex mode, so every integration test can run once per agent.

- **Selecting the mode.** `FAKEAGENT_AGENT=codex`, or a binary named `codex` (a symbolic link in the test's `PATH`), picks Codex mode. Claude mode stays the default, and its behaviour doesn't change.
- **Arguments.** In Codex mode, it accepts what `codex.Driver`'s `LaunchCommand` and `ResumeCommand` build. Build them through the driver in a test, so a change to the driver breaks this test and not a later integration run.
- **Hooks.** It reads Codex's hooks from `$CODEX_HOME/hooks.json` (or `~/.codex/hooks.json`), and runs each command hook as Claude mode does: through the shell, in parallel, with the payload on stdin and killed at the hook's timeout. Use Codex's documented default timeout when none is set.
- **Payloads.** Each script step makes Codex's events, in the shapes in `internal/agent/codex/testdata/hooks/`:
  - `prompt` and `wait`: UserPromptSubmit.
  - `tool`: PreToolUse and PostToolUse.
  - `ask`: Stop with the last message.
  - `permission`: PermissionRequest, which reads Codex's answer shape. With no answer, it shows its own dialog.
  - `limit`: PostModelRequest with the matching error.
  - `crash`, `exit`, `commit`, `push`, `done` and `sleep` behave as in Claude mode.

  A step with no Codex equivalent is a script error in Codex mode, not a silent no-op.
- **Session ID.** If Codex takes no session ID at launch (this plan's decision 6), the fake agent makes its own UUID and sends it in every payload, as Codex would. A new step, `interrupt`, sends Codex's Interrupt event.
- **Untrusted hooks.** `FAKEAGENT_HOOKS=off` runs no hooks at all, standing in for hooks that are installed but not yet trusted in `/hooks` (R6), so `codex-hook-pipeline` can test its hint.

## Acceptance criteria

- [ ] Each step in Codex mode makes the expected payloads. Each payload parses through `codex.Driver.ParseHook` to the expected kind, checked in `test/fakeagent`'s own tests.
- [ ] A permission answered with Codex's allow and deny shapes prints "approved" or "denied (<message>)". With no answer, it shows its dialog.
- [ ] Claude mode's existing tests pass unchanged.
- [ ] `FAKEAGENT_HOOKS=off` runs no hook commands.
- [ ] `scripts/check.sh --unit` passes.
