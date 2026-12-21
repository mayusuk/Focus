# Work plan: resolve every open follow-up finding

**Issues:** #129 #127 #125 #123 #121 #119 #116 #112 #110 #108 #107 #104 #103 #101 #99 #97 #95 #93 #91 #88 #86 #34 #33 #31 #27 (label `follow-up`)
**Branch:** `followups/all-open`
**Base:** `main @ 953a5fe` (`scripts/check.sh --unit` green before branching; tmux is not installed locally, so the integration tier runs in CI)
**Status:** Draft

## Summary

Each follow-up issue lists review findings (score 1–3) left open when an earlier PR merged. This branch goes through all 42 of them: it fixes each one that is still valid against the specs, with tests, and records a reason for each one that later code already fixed or that the specs rule out.

## Context

- Specs are the source of truth: `specs/001-focus-v1/spec.md`, then `specs/001-focus-v1/plan.md`. Phase 1 decisions live in `plans/phase-1-core-loop/plan.md` ("Decisions the source of truth leaves open").
- The finding texts come from the review threads (`PRRT_…`) and, for rows without a thread, from the review bodies of #124, #115, #111 and #29.

## Approach

Group the findings by area and fix each group in its own commit(s):

1. **Spikes and docs** — #27 F3, #31 F1–F3, #33 F1, #34 F1 (spike FINDINGS wording), #95 F3 (duplicate decision number), #112 F2–F3 (CI timeout and stress count), #121 F1 (comment wrap).
2. **core** — #129 F1 (summary read cost), #86 F1–F2 (release event, Hold.Wait retry), #93 F1 and #95 F1 (a session's ticket repo), #95 F2 (off-list open tickets re-read), #104 F1 (prompting a Working session), #91 F1 (doctor agent-check timeout), #123 F1–F2 (finish-signal timestamp, unfetched pushed head).
3. **cmd/focus, workspace, agent** — #88 F1–F3 (status log, stderr, timing budget), #103 F1 (picker models), #108 F2 and F4 (pane-read reachability, error prefix), #107 F1 (`--no-optional-locks`), #116 F1 (`inside` case), #119 F1 (relative link under a linked folder), #125 F1–F2 (sparse worktrees, untracked listing).
4. **tui** — #97 F1–F2, #99 F1–F2, #101 F1 + #108 F1 (control characters), #103 F2, #107 F2, #108 F3, #110 F1, #127 F1.

## Steps

- [ ] Spikes and docs findings.
- [ ] core findings.
- [ ] cmd/focus, workspace and agent findings.
- [ ] tui findings.
- [ ] `scripts/check.sh --unit` and `go test ./...` green; Outcome filled in.

## Acceptance criteria

- Every finding in the 25 issues is either fixed with tests (positive, negative and edge cases where they apply) or recorded with a concrete reason it is already fixed or invalid.
- `scripts/check.sh` passes (CI runs the integration tier).

## Decisions

None yet.

## Verification

`scripts/check.sh --unit --stress 2` locally (no tmux here); CI runs the full script with the integration tier.

## Risks and open questions

- #123 F2 asks the owner to choose between keeping the prompt hook off the network and a bounded fetch.
- #112 F3 asks to edit the description of a PR that has already been squash-merged.

## Outcome

_Filled in before shipping._
