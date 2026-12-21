# Choose Claude Code or Codex and a model in the dispatch picker, and name missing or logged-out agents

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Architecture (TUI), Delivery phases (Phase 2); `specs/001-focus-v1/spec.md`, J2 step 2, FR-007, FR-011, FR-032, US1.6, US1.9, US5.1 to US5.3, Edge cases ("An agent isn't installed or isn't logged in"). Plan decision 14.

## What to build

- **Picker:** the dispatch picker gets an agent field with Claude Code and Codex, defaulting to the project's agent. Changing the agent reloads the model list from that agent's driver and resets the model to the project's model when it belongs to that agent, else to the agent's default. Every field is reachable from the keyboard as the Phase 1 fields are, and the key hints say how.
- **Unavailable agents:** an agent that is missing, logged out or too old shows in the picker with its problem and fix (for example "Codex 0.118 is too old: upgrade to 0.124 or later") and can't be chosen; dispatching with it is refused with that text (US5.3). The check runs when the picker opens, bounded like Phase 1's Claude check, and never blocks a keypress.
- **At start:** the Projects view's first-run area lists each agent that is missing or logged out, with its fix (FR-032), using the doctor's checks. When at least one agent is ready this is a notice, not the full first-run screen.
- **Session rows:** the row already shows the agent; check that Codex shows by its label ("Codex") everywhere the TUI names an agent: rows, peek header, diff header, status messages.
- **Dispatch again** from a session's row offers the same agent choice, defaulting to the session's own agent.

## Acceptance criteria

- [ ] Golden tests of the picker with both agents ready, Codex missing, Codex logged out and Codex too old.
- [ ] teatest: switch the agent, see the model list change, dispatch with Codex and see the dispatcher called with `codex` and the chosen model; an unavailable agent can't be chosen and the refusal text shows.
- [ ] teatest: the Projects view lists a missing agent with its fix at start.
- [ ] Golden tests of a Codex session row and peek header.
- [ ] `scripts/check.sh --unit` passes.
