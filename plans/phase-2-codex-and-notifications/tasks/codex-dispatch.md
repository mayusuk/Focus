# Dispatch, steer and stop Codex sessions, and offer Codex in the picker

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: US5 (all three criteria), US1.6, US1.9, FR-007, FR-009, FR-030 to FR-032, SC-005.
- `specs/001-focus-v1/plan.md`: Interfaces (`AgentDriver`), Configuration (`agent = "codex"`), Key decision K6.

References:

- `internal/core/dispatch.go`, `internal/core/steer.go`, `internal/tui/dispatch.go` and `cmd/focus/tui.go` and `dispatch.go` as Phase 1 built them.
- Phase 1 plan decisions 26, 27 and 31.
- This plan's decisions 6 and 9.

## What to build

- **`core.Dispatcher` with Codex.** A dispatch whose agent is `codex` launches through the Codex driver, in a new worktree as for Claude, with `FOCUS_SESSION` and `PATH` set the same way. The session row stores agent `codex` and the model. It stores the agent session ID when the driver knows it at launch, and leaves it empty otherwise (decision 6). What refuses a dispatch is what refuses one to Claude (Phase 1 decision 26), plus a Codex older than 0.124, which `codex-driver` reports in the install area.
- **Steering is agent-neutral.** Reply, follow-up, a failed check sent to the agent, approve, deny, stop, mark done and attach work for a Codex session through the same code. Reply and attach paste and attach through tmux (K6), and approve and deny answer the held hook through the session's own driver. Where Phase 1 named Claude's driver directly, look it up by the session's agent.
- **`cmd/focus` builds both drivers.** The TUI, dispatch, steering and `focus doctor` use a `core.Drivers` with Claude Code and Codex. Each driver reads its models from the config as last loaded (`ModelsFrom`), as Claude's does since Phase 1 (#103).
- **The picker offers Codex** (US5.1). The agents offered are the project's agent first, then the other one. Each is checked when the picker opens, and Enter refuses what `core.Unavailable` refuses, as in Phase 1. Codex's models are its default, then the config's Codex models, plus a typed one (decision 9). A missing, logged-out or too-old Codex shows "✗ can't dispatch" with each problem and its fix (US5.3, FR-032).
- **The session row** shows the agent and model for Codex sessions as it does for Claude (US1.9). Status, peek, attach and diff need no Codex-specific code. If any turns out to, make it agent-neutral rather than adding a Codex case.
- **Start-up** (US5.3, "when Focus starts"): the Projects view's first-run lines name an agent the config uses that is missing, logged out or too old, through the same check that `doctor-phase-2` extends. If `doctor-phase-2` has not merged yet, this task only makes sure the TUI passes both drivers to it.

## Acceptance criteria

- [ ] Unit tests: dispatch to Codex stores agent `codex` and the model; a project with `agent = "codex"` dispatches to Codex without a choice (US1.6); an empty model takes the project's only when the agent is the project's (Phase 1 decision 31); Codex missing, logged out or too old refuses with `*core.AgentUnavailableError`.
- [ ] Unit tests: reply, follow-up, approve, deny and stop on a Codex session reach the Codex driver and the host as on a Claude session.
- [ ] teatest: the picker offers both agents in project order, switches models per agent, and shows "✗ can't dispatch" for an unavailable Codex. Golden snapshots are updated.
- [ ] An integration test (`-tags integration`) dispatches one ticket to Claude Code and one to Codex (the fake agent in each mode) in one project. It drives each through ask, reply, permission and approve, push and Ready for review, and checks the same states, rows and diffs for both.
- [ ] `scripts/check.sh --unit` passes.
