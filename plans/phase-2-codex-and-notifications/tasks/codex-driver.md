# Codex AgentDriver: check, launch, hooks.json patch, hook parsing, permission answers and summary

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/plan.md`: Interfaces (`AgentDriver`), Session state engine (the Codex column of the fact table), Technical context ("Agents", "Agent state"), Key decisions K4, K7 and K12, Risks R6 and R8, Source layout (`internal/agent/codex/`).
- `specs/001-focus-v1/spec.md`: FR-030 to FR-032, US5, J0.3 and J0.4, and the 2026-11-14 clarifications (Codex 0.124 or later; the `/hooks` trust step).

References:

- `internal/agent/claude`, which this driver mirrors, and Phase 1 plan decision 16.
- `spikes/FINDINGS.md`: change 5, and Inputs for Phase 1, `internal/agent/claude` and `internal/agent/codex`.
- `spikes/r1-permission-hold/settings/` and `testdata/codex-permission-request.json`.
- This plan's decisions 5 to 9.

## What to build

Package `internal/agent/codex` implements `agent.AgentDriver` and `agent.HookRemover` for the Codex CLI, with `Name()` `"codex"` (config's agent name). First read Codex's hooks reference (developers.openai.com/codex/hooks) and `codex --help` for 0.124 or later. Write down in the PR every place where they differ from plan.md or from this plan's decision 5.

- **`Check`** reports the following. Each problem carries its `Area` and a fix, as Claude's do.
  - Installed and version, from `codex --version`. A version before 0.124 is a problem in the install area: "Codex <v> is too old: Focus needs 0.124 or later, for its hooks", with the update command as the fix.
  - Logged in, from `codex login status`, with its exit code and output. When Focus can't tell, the problem is a warning, as for Claude.
  - Models: the config's Codex models through a `ModelsFrom` hook, as `claude.Driver` has (decision 9).
  - Hooks installed: every event below has Focus's entry in `$CODEX_HOME/hooks.json` (`~/.codex/hooks.json` by default), running this focus binary.
  - Hook trust (decision 7): if Codex records trust in a file the driver can read, report untrusted hooks as a hooks-area problem. Otherwise report a hooks-area warning, "Focus can't tell whether Codex trusts its hooks", with "Open Codex, run /hooks and trust Focus's hooks" as the fix.
- **`LaunchCommand(spec, firstPrompt)`**: `codex [--model <model>] -- <firstPrompt>`, or what `codex --help` shows instead. `--model` is left out when the model is empty. If Codex accepts a session ID at launch, pass `spec.AgentSessionID` (decision 6); if not, say so in a doc comment and in the PR.
- **`ResumeCommand(s)`**: `codex resume <id>` with `--model` when the session has one. It is unit-tested now and first used in Phase 3.
- **`HookPatch(focusBin)` and `RemoveHooksPatch(focusBin)`** change `hooks.json` as Claude's patch changes `settings.json` (Phase 1 decision 16).
  - Focus's entry is `'<focus>' hook codex`.
  - It covers every Codex event the fact table reads, plus any that `codex-hook-pipeline` needs: the first event of a session, if Codex has one, to learn its session ID.
  - PermissionRequest gets `"timeout": 3600` (FINDINGS change 5), or Codex's maximum if that is lower. A lower maximum also sets the hold deadline that `codex-hook-pipeline` uses: record it as a constant beside Claude's `PermissionTimeout`.
  - The patch adds beside the developer's own hooks, is idempotent and is removable. It keeps unrelated keys, follows symbolic links, writes through a rename, refuses a file changed since it was read, and carries `Err` for a file that isn't valid JSON. Reuse `internal/agent`'s shared patch code; don't copy it.
- **`ParseHook(event, payload)`** maps Codex's payloads onto `rules` kinds, per the fact table:
  - UserPromptSubmit, PreToolUse and PostToolUse: mid-turn.
  - Stop and Interrupt: turn ended.
  - PermissionRequest: permission pending, with the request ID from the payload if Codex sends one, and otherwise a random `focus-<24 hex>` as for Claude.
  - PostModelRequest with an error: limit or login, with the error's kind mapped to `rules.LimitKind`. Other errors end the turn, as Claude's StopFailure does.
  - SessionEnd: exit.

  The event comes from the payload's event name when the argument is empty. `Event.AgentSessionID` is set from the payload. Unknown events and fields are kept raw and never fail; a truncated payload is an error.
- **`PermissionAnswer(allow, note)`** prints the shape Codex's docs give for a PermissionRequest decision (FINDINGS: the same `hookSpecificOutput` shape as Claude, kept as its own case). A deny always carries a message.
- **`Summary(transcriptPath)`** gives one line from the latest assistant text in Codex's transcript (its rollout JSONL, which the payload's `transcript_path` names, if it does). It is read from the end, cut at 119 characters plus "…", and skips partial last lines.

## Acceptance criteria

- [ ] Contract tests run every payload in `internal/agent/codex/testdata/hooks/` through `ParseHook`, one or more per event above, plus malformed ones. The testdata README says each one is hand-built from the docs, until the owner's R1 Codex check captures real ones (R8).
- [ ] `HookPatch` and `RemoveHooksPatch` tests cover: an empty or missing `hooks.json`, beside the developer's own hooks, applied twice, removed, unrelated keys kept, a symbolic link, invalid JSON, and `CODEX_HOME`.
- [ ] `PermissionAnswer` golden tests: allow, deny with a note, deny without one.
- [ ] `LaunchCommand` and `ResumeCommand` tests cover a model, no model, and a prompt starting with `-` that holds quotes and newlines.
- [ ] `Check` tests with a fake runner: missing, too old (0.123), 0.124, logged out, can't tell, hooks missing, hooks pointing at another focus.
- [ ] `Summary` tests on a recorded transcript, an empty one and a missing one.
- [ ] A live test runs only with `FOCUS_LIVE=1` and `codex` on `PATH`.
- [ ] The PR lists each place where Codex's docs or `--help` differ from plan.md's fact table or this plan's decision 5, and the plan's decision is updated to match.
- [ ] `scripts/check.sh --unit` passes.
