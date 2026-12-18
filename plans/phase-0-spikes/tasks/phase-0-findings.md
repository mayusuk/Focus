# Summarise the Phase 0 spike findings

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Delivery phases ("Phase 0 · Spikes: each spike has a working throwaway demo, or the plan changes") and Risks and spikes.

## What to build

`spikes/FINDINGS.md`, one page that collects the five spikes' results for the owner:

- A table with one row per risk R1 to R5: the question, the result (works, works with changes, doesn't work), whether the owner's manual check has been run (from each spike's checkbox), and a link to the spike's own `FINDINGS.md`.
- **Proposed plan changes:** each change a spike calls for, written as the section of `specs/001-focus-v1/plan.md` it touches (Key decisions K5, K7, K9, K11; Risks; Technical context; Configuration; Testing strategy), what it says now, and what it should say. Do not edit `plan.md` or `spec.md`; the owner decides and edits them.
- **Inputs for Phase 1:** the config lines, commands, payload shapes and versions from the spikes that Phase 1's packages (`internal/host/tmux`, `internal/agent/claude`, `internal/agent/codex`, `internal/tracker/github`, `internal/notify`, `internal/terminal`) should start from.
- **Open items:** any manual check not yet run, and any question a spike couldn't answer, each with who needs to act.

Also update `spikes/README.md` to link the summary, and the repository README's Contents table to list `spikes/FINDINGS.md`.

## Acceptance criteria

- [ ] `spikes/FINDINGS.md` has a row for each of R1 to R5, each linking to that spike's FINDINGS and stating its result.
- [ ] Every recommendation in a spike's FINDINGS that changes the plan appears under Proposed plan changes, with the plan section named; if none do, the summary says the plan stands as written.
- [ ] Every manual check that hasn't been ticked is listed under Open items.
- [ ] `specs/` is unchanged by this task.
- [ ] CI passes.
