# Teach the fake agent to make Codex's hook calls, for integration tests

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Testing strategy ("A fake agent that makes the same hook calls as the real ones"; Integration), Source layout (`test/fakeagent/`); `specs/001-focus-v1/spec.md`, SC-005. References: `test/fakeagent/` as built in Phase 1, and the Codex payloads and hooks file from `codex-driver`.

## What to build

`test/fakeagent` today stands in for Claude Code. Give it a Codex mode, so the same scripts drive a fake Codex session through the real `focus hook codex`.

- **Mode:** chosen by the name it runs under (`codex` when a stub named `codex` execs it) or an explicit `--agent codex` flag; record which in the package comment. Claude mode stays the default and unchanged.
- **Arguments:** accept the ones `codex-driver`'s `LaunchCommand` and `ResumeCommand` build, and `--version` printing a version of 0.124 or later, and the login status command answering "logged in", so `Check` passes against it.
- **Hooks:** read Codex's hooks file from `FAKEAGENT_SETTINGS`, else `$CODEX_HOME/hooks.json`, else `~/.codex/hooks.json`, and run every command hook for each event with Codex's payload shapes (from `internal/agent/codex/testdata/`), with the same rules as Claude mode: through the shell, in its working directory, payload on stdin, its environment plus `FOCUS_SESSION`, in parallel, killed at the hook's timeout. The payload's `session_id` is the fake agent's own ID, generated at start when Codex's launch carries none.
- **Script steps:** every existing step (`prompt`, `wait`, `tool`, `ask`, `permission`, finishing, crashing, limits) maps onto Codex's events. Add a `nohooks` mode or step that runs no hooks at all, to stand for Codex's untrusted hooks (R6).
- **Transcript:** write a transcript in Codex's format at the path the payloads name, so `Summary` has something to read.

## Acceptance criteria

- [ ] Tests run each step in Codex mode against a recording hook command and check the payloads parse with `codex.ParseHook` to the expected kinds.
- [ ] The answer to a `permission` step is read in Codex's shape; release shows the fake's own dialog, as in Claude mode.
- [ ] `nohooks` runs no hook command.
- [ ] Claude mode's existing tests pass unchanged.
- [ ] `scripts/check.sh --unit` passes.
