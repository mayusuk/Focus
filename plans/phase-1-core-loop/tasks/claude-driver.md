# Claude Code AgentDriver: launch, hook patch, hook parsing, permission answers and summary

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Interfaces (`AgentDriver`), Session state engine (the Claude Code column of the fact table), Key decisions K4, K7 and K12, Risks R7 and R8, Source layout (`internal/agent/claude/`); `specs/001-focus-v1/spec.md`, FR-009, FR-030 to FR-032, US5.3. References: `spikes/FINDINGS.md` (proposed change 5; Inputs for Phase 1, `internal/agent/claude`), `spikes/r1-permission-hold/agents.go`, `settings/` and `testdata/`.

## What to build

Package `internal/agent` holds the `AgentDriver` interface exactly as plan.md writes it, plus the shared types: `AgentStatus` (installed, version, logged in, models, hooks installed, problems with fixes), `SessionSpec`, `SettingsPatch` (the file, the before and after JSON, and a readable summary), and `Event` (session ID, agent session ID, kind mapped to `rules`' event kinds, request ID, tool name and input, message text, transcript path, cwd, raw payload). Package `internal/agent/claude` implements it for Claude Code.

- **`Check`:** `claude --version` (installed and version); whether it is logged in, through the CLI's own status command or the documented credential check (record which in the PR); and the models Focus offers (the aliases `opus`, `sonnet`, `haiku`, plus any model named in the config). Whether Focus's hooks are present in `~/.claude/settings.json`. Every problem carries a fix to show, such as "Run `claude` once and log in".
- **`LaunchCommand(spec, firstPrompt)`:** `claude --session-id <uuid> --model <model> <firstPrompt>` (plan.md decision 9). Confirm the flags against `claude --help` and record any change. `ResumeCommand` (`claude --resume <id>`) is written and unit-tested now, though Phase 3 is the first to use it.
- **`HookPatch(focusBin)`:** the `hooks` entries for `UserPromptSubmit`, `PreToolUse`, `PostToolUse`, `Stop`, `StopFailure`, `Notification`, `PermissionRequest` and `SessionEnd`, each running `<focusBin> hook claude` (absolute, quoted). `PermissionRequest` gets `"timeout": 3600` (FINDINGS change 5). Applying the patch adds Focus's entries beside existing ones and never replaces them. Applying it twice changes nothing, and `remove` takes out only entries whose command is Focus's (K12). JSON the patch doesn't touch keeps its keys and values. Key order may change, and the summary says so.
- **`ParseHook(event, payload)`** maps Claude Code's payloads onto the fact table: UserPromptSubmit, PreToolUse and PostToolUse are mid-turn; Stop is turn ended; Notification with `idle_prompt` is turn ended; PermissionRequest is permission pending (with `tool_use_id` or an equivalent field as the request ID; record which); StopFailure with `rate_limit`, `authentication_failed` or `billing_error` is limit or login; SessionEnd is exit. Unknown events and unknown fields are kept as raw events and never fail. A truncated or wrong-event payload is an error.
- **`PermissionAnswer(allow, note)`:** the `hookSpecificOutput` JSON from FINDINGS. A deny always carries a message, and an empty note becomes "The developer denied this from Focus."
- **`Summary(transcriptPath)`:** one line from the transcript JSONL: the first line of the latest assistant text, trimmed to 120 characters. Read from the end of the file, so a large transcript stays fast.

## Acceptance criteria

- [ ] Contract tests run every recorded payload in `testdata/` through `ParseHook`. Start from the spike's hand-built payloads and add one per event above. Each file says whether it was captured or hand-built (R8). Malformed payloads give errors.
- [ ] `HookPatch` tests: into an empty file, beside a user's own hooks for the same events, applied twice (no change), then removed (only Focus's entries go, and the user's stay), and against a settings file with unrelated keys (kept).
- [ ] `PermissionAnswer` golden tests for allow, deny with a note, and deny without one.
- [ ] `LaunchCommand` and `ResumeCommand` tests; a long first prompt with quotes and newlines is passed as one argument.
- [ ] `Summary` tests on a recorded transcript, an empty one and a missing one.
- [ ] `Check` is tested with a fake command runner for installed, missing and logged-out cases. A live test runs only with `FOCUS_LIVE=1` and `claude` on `PATH`, and skips otherwise, following `spikes/README.md`.
- [ ] `scripts/check.sh --unit` passes.
