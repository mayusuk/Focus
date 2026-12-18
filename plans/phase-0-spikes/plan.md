# Phase 0 · Spikes

Plan for the first part of the source of truth that nothing yet covers: **Phase 0 · Spikes** in `specs/001-focus-v1/plan.md` (Delivery phases, and Risks and spikes R1 to R5). No plans, issues or code exist yet, so this is where the build starts.

## Goal

Prove, with a small working demo for each, the five technical bets that Phase 1 rests on, or find out early that the plan must change:

| Risk | Bet | Spec requirement at stake |
| --- | --- | --- |
| R1 | `focus hook` can hold an agent's PermissionRequest hook for minutes, answer it late with allow or deny, and release it on attach so the agent's own dialog appears | FR-017, K7 |
| R2 | A tmux key table on a private socket passes the first Ctrl-C to the agent and turns a second one within 500 ms into a detach the agent never sees; Ctrl-] also detaches | FR-019, K5 |
| R3 | A terminal-notifier click runs `focus open`, which raises the TUI's window at the right session in iTerm2 and Terminal.app, or opens Focus in a new iTerm2 window | FR-039, K11 |
| R4 | Bubble Tea v2 focus reporting tells Focus when its window is in front, in iTerm2 and Terminal.app, and while attached through tmux | FR-039 |
| R5 | `gh api graphql` returns a GitHub Projects board's items in the order the board shows them | FR-003, K9 |

Phase 0 is done when each spike has a working throwaway demo and a written finding, or a proposed change to the plan (plan.md, Delivery phases: "Each spike has a working throwaway demo, or the plan changes").

## Approach

- **Bootstrap the Go module first.** CI (`.github/workflows/ci.yml`) does nothing until `go.mod` exists; once it does, it runs gofmt, vet, build and `go test -race` on macOS with tmux installed. The first task creates the module, a stub `cmd/focus`, and the `spikes/` folder convention, so every spike PR is checked by CI from the start.
- **One task per risk.** Each spike lives in `spikes/<risk>-<name>/`, is a small `package main` program (plus whatever helper scripts it needs), and has a `FINDINGS.md` that records what was tried, on which versions, what worked, what didn't, and the recommendation for Phase 1. The spikes are independent of each other and can run in parallel.
- **Automate what CI can run, script the rest.** R2 and R5's parsing can be tested in CI (real tmux on a throwaway socket; recorded `gh` JSON). R1, R3 and R4 need real agents, a logged-in `gh`, Notification Center or a real terminal window, which CI and a headless coding agent don't have. For those, the spike ships the demo plus a short, exact manual check in `FINDINGS.md` that the owner runs on their Mac; tests that need those tools skip cleanly when the tool is missing, so CI stays green.
- **A closing task gathers the findings** into one summary with the proposed plan changes, so the owner can amend `plan.md` before Phase 1 is planned. Agents don't edit `spec.md` or `plan.md` themselves.
- **Spike code is throwaway.** It stays under `spikes/` and is not imported by `cmd/` or `internal/`. Phase 1 rebuilds the parts it keeps inside the real packages (`internal/host/tmux`, `internal/agent/...`, and so on), with the spike as the reference.

## Tasks

| Key | What | Depends on |
| --- | --- | --- |
| `go-module-bootstrap` | `go.mod`, stub `focus` binary with a version flag, `spikes/README.md`, first test | — |
| `spike-r1-permission-hold` | Hold, answer late and release a PermissionRequest hook in Claude Code and Codex | bootstrap |
| `spike-r2-ctrl-c-detach` | Private tmux server with a key table for Ctrl-C, Ctrl-C detach and Ctrl-] | bootstrap |
| `spike-r3-notification-click` | terminal-notifier group plus `open` that raises or opens the right window | bootstrap |
| `spike-r4-focus-events` | Focus and blur events in iTerm2, Terminal.app and through tmux; macOS front-window fallback | bootstrap |
| `spike-r5-board-order` | Read a Projects board's items in board order through `gh api graphql`; newest-first fallback | bootstrap |
| `phase-0-findings` | One summary of the five findings and the plan changes they call for | all five spikes |

## Decisions the source of truth leaves open

These are the planner's choices; the owner should check them.

1. **Spike code is merged, under `spikes/`, in the main Go module.** The alternative is to keep spikes on unmerged branches, but agent-loop works through merged PRs and CI gates, and a merged demo is easier to rerun when the plan changes. Phase 1 may delete `spikes/` once the real packages exist.
2. **Module path `github.com/mayusuk/focus`,** matching the repository. The Go version is the latest stable release at the time of the bootstrap task, pinned in `go.mod`.
3. **The owner runs the manual checks.** R1, R3 and R4 cannot be proven in CI or by a headless agent: they need real Claude Code and Codex logins, Notification Center and real iTerm2 and Terminal.app windows. Those PRs merge with the demo, automated tests for what can be automated, and a manual checklist; the finding's "verified" box is ticked by the owner. If that's not acceptable, these spikes need a different acceptance bar.
4. **R5 needs a real board to read.** The spike's live check uses a Projects board the owner names (any board with a handful of items reordered by hand). The automated part uses recorded GraphQL JSON.
5. **R1 also measures the hook timeouts.** Both agents put a time limit on hooks; the spike records the defaults and maximums and whether a per-hook `timeout` can be raised enough for minutes-long holds. If it can't, the fallback named in the plan (sending the dialog's keys) becomes a plan change for the owner, not something the spike adopts on its own.
6. **Phase 1 is planned after this plan's findings land,** since any of them can change it.
