# Record the TUI's terminal, tab and front state in the ui row, from focus events, tmux focus hooks and the editor

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, What changed from the first plan ("Notifications" and "Status line" rows), Technical context ("Terminal UI"), Data and state (`focus.db` table `ui`), Commands (`focus hook tmux`), Risks R4; `specs/001-focus-v1/spec.md`, FR-039, US9.3 and US9.4. References: `spikes/FINDINGS.md` (changes 2 and 3; Inputs for Phase 1, `internal/host/tmux` and `internal/tui`), `spikes/r4-focus-events/`. Plan decisions 2 and 8.

## What to build

Whatever posts a notification, and `focus open`, must be able to read from the store whether Focus is running, whether it is in front, and which window and tab it lives in.

- **Store:** a migration adds the `ui` fields FINDINGS change 3 lists: the terminal app (`TERM_PROGRAM`) and its bundle ID; the TUI's tty; for iTerm2, the session UUID (the part of `ITERM_SESSION_ID` after the colon, and never read from inside tmux); whether focus reporting is available (yes, no, unknown); and the front state with its source (`focus-event`, `tmux`, `editor`, or none yet) and when it last changed. `store.UI`, `PutUI` and `GetUI` carry them. A new `SetFront(ctx, pid, front, source)` changes only the front fields, only if the row is still that pid's, and bumps the change counter only when something changed.
- **TUI start:** fill the terminal fields at start. Set `View.ReportFocus = true`; send the DECRQM request for mode 1004 and record the answer (`tea.ModeReportMsg`): not recognised, or no answer within a second, means focus reporting is unavailable. "No focus event yet" is never in front.
- **TUI focus events:** `tea.FocusMsg` and `tea.BlurMsg` call `SetFront` at once, not at the next heartbeat.
- **While attached:** the private tmux server's config adds `client-focus-in` and `client-focus-out` hooks that run `focus hook tmux client-focus-in <client tty>` and `… client-focus-out <client tty>` with `run-shell`, without the `-b` of FINDINGS' Inputs so that they run in order (#157). `focus hook tmux` records them with `SetFrontAt` (source `tmux`) when the client's tty is the TUI's, dated by the hook's start, so that a late hook doesn't replace a newer state from the TUI (#157). The rendered config still loads without errors on tmux 3.3 and later (the existing config test covers it).
- **While the editor runs:** before the TUI hands the terminal to the editor (today, `e` on the Projects view opening `config.toml`; the diff view's editor comes in Phase 4), it calls `SetFront(false, "editor")`; when the editor exits, the next focus event, or failing that the row's front state from just before (tmux's, after an attach), is put back. Put this in the one place the TUI runs the editor, so Phase 4's diff editor gets it for free.
- **Helper for readers:** `store.UI.InFront(now, heartbeatEvery)` reports whether the TUI is running (heartbeat within twice the interval) and in front, per plan decision 8, so `core-notify` and `focus-open` share one reading.

## Acceptance criteria

- [ ] Store tests: the migration on a Phase 1 database keeps its row; `SetFront` changes only the front fields, refuses another pid's row, and bumps the counter only on a change; `InFront` with a fresh and a stale heartbeat, front true and false.
- [ ] TUI tests (teatest): `FocusMsg` and `BlurMsg` update the row; a DECRQM answer that is not recognised, and no answer, record focus reporting as unavailable; opening the config file's editor sets front false with source `editor` and restores it after.
- [ ] `ITERM_SESSION_ID` parsing tests: `w0t1p0:<UUID>` gives the UUID; inside tmux (`$TMUX` set) it is never read.
- [ ] An integration test (`-tags integration`) attaches a real `tmux attach` client on a pty, sends focus-in and focus-out sequences, and sees `focus hook tmux` record them.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
