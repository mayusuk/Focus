# The ui row's terminal fields and front state, from focus reports, the editor and tmux's client-focus hooks

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: FR-039 ("MUST NOT notify while its window is in front"; the editor counts as not in front), US9.3 and US9.4.
- `specs/001-focus-v1/plan.md`: What changed from the first plan ("Notifications"), Technical context ("Terminal UI"), Data and state (table `ui`), Commands (`focus hook tmux`), Risks R4.

References:

- `spikes/FINDINGS.md`: changes 2 and 3, and Inputs for Phase 1, `internal/tui` and `internal/host/tmux`.
- `spikes/r4-focus-events/` (`decode.go`, `program.go`, `tmux.conf`, `FINDINGS.md`, Recommendation).
- `spikes/r3-notification-click/state.go` (`WindowRef`, `ParseITermSessionID`).
- `internal/store/ui.go`, `internal/tui/startup.go` and `internal/host/tmux/tmux.conf.tmpl` as Phase 1 built them, and Phase 1 plan decision 28.
- This plan's decision 12.

## What to build

- **Store (a new migration).** The `ui` row gains the following (FINDINGS change 3):
  - the terminal app (`TERM_PROGRAM`) and its bundle ID (`__CFBundleIdentifier`, or by app name);
  - the TUI's tty;
  - for iTerm2, the session UUID: the part of `ITERM_SESSION_ID` after the colon, upper-cased, and never taken while `$TMUX` is set (the TUI refuses to start there anyway);
  - whether focus reporting is available (unknown, yes or no);
  - the front flag with its source (focus event, tmux hook or none) and the time it was set.

  `store.SetFront(ctx, pid, front, source)` changes only the front fields, and only while the row is still that pid's, so a late hook never writes over a newer TUI. `GetUI` returns everything.
- **The TUI's front state.**
  - Set `View.ReportFocus = true`. At start, send DECRQM for mode 1004 (`ansi.RequestModeFocusEvent`). An answer of "not recognized", or no answer within a second, records reporting as unavailable.
  - `tea.FocusMsg` and `tea.BlurMsg` set the front flag. Until the first focus event, the flag is false (R4: never "in front" by default).
  - Opening the editor (the config file in Phase 2; hunks in Phase 4) clears the flag until the editor exits. The next focus event then sets it again.
  - The heartbeat goroutine keeps renewing the row while attached and while the editor is open.
- **While attached.** The private tmux server's config adds the `client-focus-in` and `client-focus-out` hooks from FINDINGS (Inputs, `internal/host/tmux`). Each runs `<focus> hook tmux client-focus-in|client-focus-out <client tty>` with `run-shell -b`. `focus hook tmux client-focus-*` sets the front flag with source `tmux`, but only when the client's tty is the TUI's recorded tty, so another client never changes it. Detaching back to the TUI leaves the next focus event to set it again.
  - Update `internal/host/tmux/config_test.go`, which now forbids focus hooks.
  - Keep the rendered config loading cleanly on tmux 3.3 and later (Phase 1 decision 24). The hook arguments are quoted the way `pane-died`'s are.
- **`core.InFront(ctx, store, now, fallback)`** is the one place that decides "in front" for the notifier, per decision 12. When reporting is unavailable it calls a `fallback func(ui store.UI) (bool, error)`, which `terminal-control` provides. This task passes a stub, so it doesn't depend on that task. When the fallback can tell only that the terminal app is in front, not which tab, `InFront` is false, so the notification goes out (decision 2). A fallback error is false too, and the caller logs it.

## Acceptance criteria

- [ ] Store tests: the migration from Phase 1's schema; `PutUI` and `GetUI` round-trip every field; `SetFront` refuses another pid's row and bumps the change counter only on a change.
- [ ] TUI tests (teatest): a `FocusMsg` then a `BlurMsg` set the flag on and off in the store. With no focus event the flag stays false. An "unrecognized" DECRQM answer, or none, records reporting unavailable. Opening the editor clears the flag.
- [ ] `focus hook tmux client-focus-in /dev/ttysNNN` sets the flag only for the TUI's tty, and does nothing when no TUI row exists.
- [ ] `core.InFront` table tests: stale heartbeat; flag set; flag unset; reporting unavailable with the fallback saying in front, not in front, app-only (decision 2) and an error.
- [ ] An integration test (`-tags integration`) attaches through a real `tmux attach` on a pty and sends the focus-in and focus-out sequences (`ESC [ I`, `ESC [ O`). It sees the flag follow them through the tmux hooks. The rendered config loads with no `show-messages` errors.
- [ ] `scripts/check.sh --unit` passes.
