# internal/terminal: raise Focus's window, open Focus in a new window, and tell which window is in front

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: FR-039 (choosing the notification opens the session; "open Focus in the developer's main terminal, iTerm2 by default"), FR-033.
- `specs/001-focus-v1/plan.md`: Interfaces (`Terminal`), Technical context, Configuration (`terminal`), Source layout (`internal/terminal/`), Risks R3 and R4.

References:

- `spikes/FINDINGS.md`: changes 2, 4 and 7, and Inputs for Phase 1, `internal/terminal`.
- `spikes/r3-notification-click/terminal.go` and `FINDINGS.md` (Recommendation for Phase 2).
- `spikes/r4-focus-events/probe.go`.
- This plan's decisions 2 and 3.

## What to build

Package `internal/terminal` implements plan.md's `Terminal` (`Raise(w WindowRef) error`, `OpenFocus(args []string) error`), plus the front-window fallback. Every command goes through a runner that tests replace, so no test runs AppleScript.

- **`WindowRef`** is built from `store.UI`: the app, bundle ID, tty and iTerm2 session UUID.
- **`Raise`**:
  - iTerm2, by session UUID: walk windows, tabs and sessions, unminimise in a `try`, `select` the window, tab and session, then `activate`.
  - Terminal.app, by tty: walk windows and tabs, unminimise, `set selected tab`, `set index of w to 1`, then `activate`.
  - Values go through `on run argv`, never into the script's text.
  - A missing window or session is an error that names what was looked for.
  - Another terminal app is an error that says Focus can only raise iTerm2 and Terminal.app.
- **`OpenFocus(args)`** opens a new window of the configured terminal running the absolute focus binary with `args`, every word shell-quoted.
  - iTerm2: a new window with `write text`, reusing the launch window when iTerm2 was not running (R3).
  - Terminal.app: `do script`.
  - `terminal = "iterm2"` with no iTerm2 in `/Applications` or `~/Applications` uses Terminal.app (decision 3). Check this before running any script that names iTerm2, since such a script fails to compile without it.
- **`FrontWindow(ui)`**, the fallback (FINDINGS change 2):
  - `lsappinfo front`, then `lsappinfo info -only bundleid -only name -only pid <ASN>`.
  - If the front app isn't Focus's terminal (by bundle ID), the answer is "not in front". The locked screen (`com.apple.loginwindow`) counts as not in front too.
  - If it is Focus's terminal, ask for the current tab: iTerm2's `unique id` and `tty` of `current session of current window`, or Terminal.app's `tty of selected tab of front window`. Compare by session UUID or tty.
  - If that AppleScript is denied, the answer is "app in front, tab unknown" (decision 2).
- **Automation errors.** AppleScript error -1743 becomes `terminal.ErrAutomationDenied`. Its message says to allow it in System Settings, Privacy & Security, Automation, naming the app that was asked. `doctor-phase-2` uses `CheckAutomation(app)`, which runs one harmless event (`tell application "<app>" to get name`).
- **Config.** `config.Defaults.Terminal` accepts `iterm2` and `terminal` (any case). Anything else is a config error with the fix `use "iterm2" or "terminal"`. Its comment no longer says "Phase 2".

## Acceptance criteria

- [ ] Tests with a fake runner check the exact argument lists and scripts:
  - raise in iTerm2 and in Terminal.app;
  - open in iTerm2 when it is running and when it isn't, and in Terminal.app;
  - iTerm2 configured but not installed (Terminal.app is used, and no iTerm2 script is run);
  - quoting of a path with spaces and quotes.
- [ ] `FrontWindow` table tests over recorded `lsappinfo` output: another app in front; the locked screen; Focus's terminal with the same tab, another tab, and the tab query denied (-1743).
- [ ] -1743 from any script maps to `ErrAutomationDenied` with its fix.
- [ ] Config tests: `iterm2`, `terminal`, `ITerm2`, and an invalid value.
- [ ] Live tests run only with `FOCUS_LIVE=1`, on macOS, and print what they did. Nothing else runs `osascript`.
- [ ] `scripts/check.sh --unit` passes.
