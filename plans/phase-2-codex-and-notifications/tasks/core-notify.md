# Notify when a session becomes Blocked or Failed and Focus isn't in front, grouped within seconds

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Architecture (`focus hook` "posts notifications"), What changed ("Notifications"), Key decisions K3 and K11; `specs/001-focus-v1/spec.md`, FR-039, US9.1, US9.3 to US9.5, SC-002, Edge cases ("macOS Do Not Disturb or a Focus mode is on"), Clarifications 2026-11-06. Plan decisions 3, 6, 7, 8 and 11.

## What to build

One function in `internal/core` decides and posts notifications, called after every recompute that stores a state: from `focus hook <agent>`, from `focus hook tmux pane-died`, and from the TUI's poller and steering commands.

- **A new wait (decision 6):** the stored state moved into Blocked or Failed from neither, or Blocked became Failed, the Blocked reason changed, or a new permission request is held. Only sessions Focus started. Each notified wait is recorded on the session (when, and its wait key), so a repeat recompute or a second process never notifies twice for the same wait.
- **Front check (decision 8):** read the `ui` row with `UI.InFront`. In front from a focus event or tmux hook: don't notify, and record that the wait was seen. Focus reporting unavailable: ask `terminal.Front` at send time; "app in front, tab unknown" (Automation denied) sends (decision 3). Editor open, not in front, or no TUI running: send.
- **Grouping (decision 7):** a small `notify_group` record in the store keeps the current group's start, last post and member sessions. A new wait within 10 seconds of the last post joins it; otherwise a new group starts. Every post uses terminal-notifier group `focus` (one per data directory, such as `focus-<hash of FOCUS_HOME>` when `FOCUS_HOME` is set, so tests and real use never replace each other's), so it replaces the last alert. The read, update and post decision happen in one store transaction, so hooks for three sessions racing each other produce a final alert that counts all three.
- **Text:** one session: title `<project> · #<n> <ticket title>` (trimmed), message its question, permission (tool and a short input) or error, first line, made safe the way the TUI shows outside text (follow-up decision D13 in #131). Several: title "Focus: n sessions need you", message starting with the session the click opens (the longest-waiting member still waiting), then "and n-1 more". Failed counts as needing the developer (spec Clarifications 2026-11-06).
- **Click:** `notifier`'s click command for `focus open <that session>`.
- **Off the critical path (decision 11):** the post is bounded to 2 seconds; any error goes to the data directory's log and never changes a hook's exit status, its output, or a held permission request. The PermissionRequest hook notifies before it starts holding.
- **No Do Not Disturb bypass:** nothing here may override the system's settings; the TUI's counts stay current either way.

## Acceptance criteria

- [ ] Unit tests of the decision with a fake notifier and fake terminal probe: each new-wait case notifies once; a repeat recompute doesn't; front from a focus event suppresses; editor open sends; no TUI sends; stale heartbeat sends; reporting unavailable asks the probe, and "tab unknown" sends.
- [ ] Grouping tests with a fake clock: three waits within 10 seconds give a final post titled "Focus: 3 sessions need you" whose click opens the longest-waiting; a fourth after 11 seconds starts a new group; a member that stopped waiting is not counted.
- [ ] A race test: three processes (or goroutines on separate store connections) recording new waits at once leave a final post counting three.
- [ ] Hook tests: a failing or slow notifier changes neither the hook's exit status nor its output, and a held permission request still holds and answers.
- [ ] Integration test (`-tags integration`) with a stub `terminal-notifier` on `PATH` and no TUI running: a fake Claude and a fake Codex session each asking a question produce posts within SC-002's 10 seconds, with the right group, text and click command.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
