# Spike R1: hold, answer late and release a PermissionRequest hook

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Risks and spikes R1, Key decision K7, Session state engine (Permission pending); `specs/001-focus-v1/spec.md`, FR-017, US3.2 and US3.3.

## Question

Can a hook command hold Claude Code's and Codex's PermissionRequest hook for minutes, then answer allow or deny, with the agent carrying on correctly? Can Focus release a held hook when the developer attaches, so the agent's own permission dialog appears instead?

## What to build

In `spikes/r1-permission-hold/` (see `spikes/README.md`):

- A small hook program (`go run` or a built binary) that both agents can call for PermissionRequest, reading the hook's JSON on stdin. It:
  1. writes the pending request (session ID, tool, input summary) to a file or a tiny SQLite DB in a temp spike directory;
  2. waits, polling a few times a second, for an answer record: `allow`, `deny` with an optional note, or `release`;
  3. on `allow` or `deny`, prints the JSON each agent expects for that decision and exits 0;
  4. on `release`, exits in the way that makes the agent fall back to its own interactive permission dialog (find out which exit code and output does that for each agent).
- A small `answer` command (`answer <session> allow|deny|release [note]`) that writes the answer record, standing in for the peek panel and for attach.
- Hook settings snippets for Claude Code (`settings.json` PermissionRequest hook, with a raised `timeout`) and Codex (`hooks.json`), for a throwaway config, not the developer's global settings. Do not edit `~/.claude/settings.json` or `~/.codex/hooks.json` from the spike; document how to point each agent at a throwaway config, or how the owner should add and remove the snippet by hand.
- Unit tests for the parts that don't need a live agent: parsing recorded PermissionRequest payloads for both agents (save samples under the spike's `testdata/`), the allow and deny output for each agent, and the wait loop (answer arrives late, answer arrives after a release, no answer before a deadline).

## What to find out and record in FINDINGS.md

- Each agent's default and maximum hook timeout, and whether a per-hook `timeout` can be set high enough for a hold of 10 minutes or more. What the agent does when the timeout is hit.
- Whether the agent's UI stays usable while a hook is held (does it show a spinner, can the developer still interrupt with Ctrl-C).
- The exact allow and deny outputs, with a deny note reaching the model.
- How `release` works for each agent and whether the native dialog then appears.
- What happens to a held hook when the agent is interrupted or exits (the hook process must not leak).
- Agent versions tested (Claude Code version; Codex 0.124 or later).
- Recommendation: keep K7 as is, keep it with a changed timeout setup, or move to the plan's fallback (sending the dialog's keys through the pane). Moving to the fallback is a plan change for the owner to approve, not something the spike adopts.

## Acceptance criteria

- [ ] `spikes/r1-permission-hold/` builds with `go build ./...` and its unit tests pass in CI; tests that need a live agent skip with a reason unless `FOCUS_SPIKE_LIVE=1` is set.
- [ ] Recorded PermissionRequest payloads for both Claude Code and Codex are in `testdata/`, with a note on how they were captured. If one agent's payload can't be captured in this environment, the FINDINGS says so and the owner's manual check captures it.
- [ ] Tests cover: allow output per agent, deny with a note per agent, release, an answer that arrives after 2 or more poll intervals, and a malformed payload (clean error, non-zero exit, nothing held).
- [ ] `FINDINGS.md` answers every question above and has a manual check the owner can run in under 15 minutes: start each agent with the throwaway hook config, trigger a permission prompt, wait at least 5 minutes, answer allow, then trigger another and answer deny, then trigger a third and release it.
- [ ] No global agent settings are changed by any code or script in the spike.
