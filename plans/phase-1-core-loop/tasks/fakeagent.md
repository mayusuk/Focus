# Scriptable fake agent that makes Claude Code's hook calls, for integration tests

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Testing strategy ("A fake agent that makes the same hook calls as the real ones"; Integration), Source layout (`test/fakeagent/`, `testdata/`). Reference: `spikes/r2-ctrl-c-detach/fakeagent.go`.

## What to build

A `package main` program in `test/fakeagent/` that stands in for `claude` inside a tmux pane. Tests and the end-to-end suite point the Claude driver's binary at it.

- It takes the same arguments the Claude driver's `LaunchCommand` builds (`--session-id`, `--model`, the first prompt), so the real launch path runs.
- It reads Claude Code's hook settings from a settings file it is given (`FAKEAGENT_SETTINGS`, defaulting to `$HOME/.claude/settings.json` with `HOME` pointed at a temp dir in tests). For each event, it runs every configured command for that event as Claude Code would: the payload on stdin, `FOCUS_SESSION` and the rest of its environment passed through, and the configured `timeout` honoured. For PermissionRequest, it uses the hook's stdout decision (allow, deny with message, or no output = show its own dialog).
- **Script.** A small line-based script (from `FAKEAGENT_SCRIPT`, a file path) says what to do, with each step's payload built from the recorded payloads in `internal/agent/claude/testdata/`. Steps: `prompt` (fires UserPromptSubmit for the first prompt or for each line typed into the pane), `tool <name>` (PreToolUse then PostToolUse), `ask <text>` (prints a question, fires Stop), `permission <tool>` (fires PermissionRequest; on no answer, prints a dialog and waits for `y` or `n` on the pane), `limit <kind>` (StopFailure), `crash <code>` (exits non-zero with no SessionEnd), `exit` (SessionEnd, exit 0), `commit`, `push` (runs git in its cwd), `done` (runs `focus done`), `sleep <ms>`, and `wait` (waits for a line typed into the pane, then fires UserPromptSubmit and goes on).
- It prints what it does to the pane in plain lines, so `Capture` can assert on them, and counts SIGINTs as the R2 spike's fake agent does (the first interrupts the current step and fires Notification `idle_prompt`).

## Acceptance criteria

- [ ] Unit tests (no tmux) run the fake agent as a subprocess with a settings file whose hook is a recording script, and check the exact events, payloads and environment for each script step.
- [ ] A PermissionRequest hook that prints an allow, a deny, or nothing leads to "approved", "denied (message)" and the agent's own dialog, respectively.
- [ ] A hook that runs past its `timeout` is killed, and the fake agent shows its own dialog, as Claude Code does.
- [ ] Malformed scripts fail with the line number.
- [ ] `scripts/check.sh --unit` passes.
