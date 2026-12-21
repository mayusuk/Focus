# Run every agent through its driver: focus hook codex, the hold, the poller and dispatch, and per-agent models

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Architecture ("Agent drivers (Claude, Codex)"), Session state engine, Key decisions K4 and K7, Commands (`focus hook claude`, `focus hook codex`), Configuration; `specs/001-focus-v1/spec.md`, FR-007, FR-030, US5.1, US5.2, SC-005. Plan decisions 5, 12 and 14.

## What to build

Phase 1 named Claude Code directly wherever a driver was needed. Make every such place take the set of drivers, so a Codex session goes through exactly the same code as a Claude one.

- **One driver set.** `cmd/focus` builds the drivers once (`claude` and `codex`, each with its settings location, models and `focus` path) and passes that set to the hook, the poller, the dispatcher, the steering commands and the TUI. Today's single-driver spots (`cmd/focus/hook.go`, `poll.go`, `tui.go`, `doctor.go`) go through it.
- **`focus hook codex`.** The hook command takes the agent's name: `focus hook claude` and `focus hook codex` share one path that parses with that agent's driver, records the event, recomputes and checks finish signals. An agent name Focus doesn't know is a usage error. The usage text lists both.
- **The hold, per driver.** Holding a PermissionRequest answers with the session's own driver's `PermissionAnswer`, and the hold deadline comes from that driver's hook timeout less `core.HoldMargin`, not from Claude's constant. A held request keeps its request ID per FINDINGS change 5, for both agents.
- **A session's agent is fixed.** The hook for one agent never records an event for a session of the other agent: `focus hook codex` called with a `FOCUS_SESSION` whose session is a Claude session (or the other way round) logs it and exits 0 with no output.
- **The agent's session ID.** When the session row has no agent session ID (Codex, decision 12), the first hook event that carries one stores it, in the same transaction as the event. A later event with a different ID is recorded but doesn't change it.
- **Dispatch and steering.** `core.Dispatcher` already looks the driver up by the session's agent; make sure the launch, the first prompt, reply, follow-up, failed-check send, approve, deny and stop work for a Codex session with no Claude-specific step left. Its agent check (`checkAgent`) refuses an agent that is missing, logged out or below its minimum version (US5.3).
- **Per-agent models (decision 14).** In `internal/config`, `[defaults] model` applies only when the project's agent is `[defaults] agent`. A project with another agent and no `model` gets an empty model (the agent's own default). The picker's model list comes from the chosen agent's driver.
- **Untrusted Codex hooks.** Where `recompute` sets `HintNoHooks` for a session that never sent a hook event, a Codex session gets its own hint naming `/hooks` (decision 15). The text lives in the Codex driver or beside `HintNoHooks`, not in the TUI.

## Acceptance criteria

- [ ] Unit tests: `focus hook codex` with each recorded Codex payload records the event and recomputes; an unknown agent is a usage error; a mismatched agent records nothing.
- [ ] A Codex PermissionRequest is held and answered in Codex's shape, and its deadline follows the Codex driver's timeout.
- [ ] The agent session ID is stored from the first Codex event and not overwritten.
- [ ] Config tests for per-agent models: default agent with the default model; another agent with none; another agent with its own model.
- [ ] Integration tests (`-tags integration`) with `fakeagent-codex`'s Codex mode on real tmux: a dispatched Codex session goes Working, Blocked: question, Blocked: permission (approved and denied from core), Failed on a crash, and Ready for review after a push and PR from the stubbed code host; a session in `nohooks` mode shows Blocked: unclear with the `/hooks` hint.
- [ ] Every Phase 1 test still passes.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
