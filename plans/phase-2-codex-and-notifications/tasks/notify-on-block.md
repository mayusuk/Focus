# Notify once when a session becomes Blocked or Failed, unless Focus is in front, grouping what blocks within 5 seconds

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: FR-039, US9 (all five criteria), FR-015, the edge case "macOS Do Not Disturb or a Focus mode is on", and the 2026-11-06 clarifications on notifications.
- `specs/001-focus-v1/plan.md`: Architecture (`focus hook` "posts notifications, so a blocked or crashed agent alerts you even while the TUI is closed"), What changed from the first plan ("Failed", "Notifications"), Key decisions K3 and K11.

References:

- `internal/core/recompute.go` and `internal/store/sessions.go` (`UpdateSessionReading`) as Phase 1 built them, and Phase 1 plan decisions 20 and 22.
- This plan's decisions 2 and 10 to 12.

## What to build

- **Recording the move** (decision 10). `core.Recompute` sets a `notify` mark on the session when the new state is Blocked or Failed and the stored one wasn't, or when it goes from Blocked to Failed. It does this inside the transaction that stores the state, so only the process that stored the move sees it.
  - It returns that mark to its caller (for example `Recomputed.Notify`).
  - The store keeps the session's `blocked_at` (when it last moved into Blocked or Failed), which grouping and "longest waiting" read. Add a migration if Phase 1's columns don't already give it.
  - Only sessions with origin Focus or workflow notify in Phase 2.
- **Posting.** `core.NotifyBlocked(ctx, deps, session)` runs after the transaction, from every caller of `Recompute` that can see a move: `focus hook claude`, `focus hook codex`, `focus hook tmux pane-died`, and the TUI's own recomputes (the prompt window ending, polling).
  1. **Front check.** If `core.InFront` (from `ui-front-state`) says Focus is in front, post nothing; the status line shows the count (US9.3). The fallback is `terminal.FrontWindow`, and it is asked only at this point (FINDINGS change 2).
  2. **Grouping** (decision 11). Count the other sessions whose `blocked_at` is within 5 seconds before this one and that are still Blocked or Failed. With none, the title is the session's name (`<project> #<ticket> <title>`, as its row shows it), and the body is what it waits on, in one line: the question's text, "wants to run <tool>", or "failed: <last output line>". With some, the title is "Focus: n sessions need you", and the body starts with the longest-waiting of them, then its text.
  3. **Click.** The click is `notify.ClickCommand(<focus>, <data dir>, <data dir>/focus.log, "open", <session the body starts with>)`, sent to group `focus`.
  4. **Failures.** A notify failure, a front-check failure or a missing terminal-notifier is a `problem="…"` on the hook's log line (Phase 1 decision 20). It never changes the exit code, and never delays the permission hold: post before holding, and with a 3-second limit.
- **Mark done, archive, answering.** Nothing withdraws a notification already posted. A later notification in the group replaces it (K11).

## Acceptance criteria

- [ ] `Recompute` tests:
  - the mark is set for Working → Blocked, Ready for review → Blocked, Working → Failed and Blocked → Failed;
  - it is not set for Blocked: question → Blocked: permission, nor for a recompute that changes nothing;
  - two concurrent recomputes of one move (a hook and the TUI) produce exactly one mark.
- [ ] `NotifyBlocked` tests with a fake notifier, a fake fallback and a seeded store:
  - in front, so no post;
  - stale heartbeat, so a post;
  - editor open, so a post (US9.4);
  - reporting unavailable, with the fallback saying in front, not in front, and app-only (post, decision 2);
  - one session (title and body);
  - three sessions within 5 seconds, giving one "Focus: 3 sessions need you" whose click opens the longest-waiting (US9.5);
  - a session that blocked 6 seconds earlier, which isn't counted;
  - a failed post, logged with the hook still exiting 0.
- [ ] An integration test (`-tags integration`) with a `terminal-notifier` stub on `PATH` that records its arguments, and no TUI running:
  - a fake-agent Claude session that asks posts one notification naming it;
  - a Codex session that asks posts one notification naming it;
  - a crash (pane-died) posts "failed: …";
  - the recorded `-execute` command, run through `/bin/sh` with an empty environment, reaches `focus open <session>`.
- [ ] No argument list ever has `-ignoreDnD`.
- [ ] `scripts/check.sh --unit` passes.
