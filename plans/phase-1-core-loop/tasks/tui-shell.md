# TUI shell: action registry, Normal and Insert modes, motions, command line, key hints, status line

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-015, FR-025 to FR-028, FR-033, US2.8, US11.2 to US11.4, SC-004, Views, Edge cases (Focus inside the developer's own tmux; a second Focus); `specs/001-focus-v1/plan.md`, Technical context (Terminal UI), Architecture (TUI), Key decisions K10, Commands (`focus`), Configuration (keymap defaults), Testing strategy (TUI). Reference: `spikes/FINDINGS.md`, Inputs for Phase 1, `internal/tui`.

## What to build

Package `internal/tui` on `charm.land/bubbletea/v2`, with Lip Gloss and Bubbles v2, and `focus` with no arguments starting it.

- **Start-up guards:** with `$TMUX` set, print "Focus can't run inside your own tmux in this version" and exit 1 (FR-033). A lock file in the data directory, holding the pid and taken with `flock`, stops a second Focus: "Focus is already open (pid N)". A lock left by a dead process is taken over. Write the `ui` row (pid, heartbeat every 5 seconds).
- **Action registry:** every action has a name (as in plan.md's keymap: `jump-next-blocked`, `command-line`, `peek`, `attach`, `diff`, `dispatch`, `mark-done`, `approve`, `deny`, and so on), the views it works in, a default key, a one-line hint, and a handler. Keys and the command line both go through it. Phase 4 adds the help overlay and `keymap.toml` on top, so the registry keeps keys as data.
- **Quitting:** a `quit` action (`:quit`, and `q` on the Projects view) leaves Focus and leaves every session running (SC-007).
- **Modes:** Normal, and Insert while typing a reply, search, filter or command. Esc returns to Normal. The mode shows in the status line (FR-026).
- **Motions on any list:** `j`, `k`, `gg`, `G`, and `/` to search the list, with `n` and `N` for the next and previous match. `:` opens the command line, which runs any action by name and completes names with Tab (plan.md decision 12).
- **Layout:** each view has a fixed pane layout. Tab and Shift-Tab move between a pane's pages, and `z` zooms the focused pane (FR-027). The mouse may select rows and scroll, and nothing needs it (FR-025).
- **Key hints:** a bottom line shows the current view's most-used actions with their keys, from the registry (FR-028).
- **Status line** on every view: the counts from `core.Counts` (`Blocked 3 (1 failed) · Review 2`), the mode, and a short message area for errors and confirmations (FR-015).
- **Store watching:** check the change counter four times a second, and reload the current view's data on a change (K10, FR-013). The Poller from `core-polling` is started here once it exists; until then, a no-op hook point.
- **Views as pages of one router:** Projects, Project (with the peek panel beside it), Diff. Each later task fills one in. This task ships the router with placeholder views.
- Window focus reporting (`View.ReportFocus`) is Phase 2's, but the shell leaves the message unhandled rather than breaking on it.

## Acceptance criteria

- [ ] teatest tests: `j`, `k`, `gg`, `G` and `/` on a list; Insert mode on typing and Esc back; `:` with a valid action runs it, and with an unknown one shows an error; key hints match the registry for the view.
- [ ] A test lists every registered action and checks it has a default key (SC-004).
- [ ] The status line shows the counts from a seeded store, and updates within a second of a store change, without a key press.
- [ ] Start-up refuses with `$TMUX` set, and refuses a second instance; a stale lock is taken over.
- [ ] Golden snapshots of the shell at 80×24 and 160×48.
- [ ] `scripts/check.sh --unit` passes.
