# Raise Focus's window or open Focus in iTerm2 or Terminal.app, and ask macOS which app and tab are in front

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Interfaces (`Terminal`), Technical context ("Platforms"), Configuration (`terminal`), Source layout (`internal/terminal/`), Risks R3 and R4; `specs/001-focus-v1/spec.md`, FR-033, FR-039, US9.2. References: `spikes/FINDINGS.md` (changes 2, 4 and 7; Inputs for Phase 1, `internal/terminal`), `spikes/r3-notification-click/terminal.go`, `spikes/r4-focus-events/probe.go`. Plan decisions 2, 3 and 4.

## What to build

Package `internal/terminal` implements plan.md's `Terminal` interface for iTerm2 and Terminal.app, plus the front-window probe the notifier needs when the terminal doesn't report focus. Every macOS call goes through a command runner, so tests stub `osascript` and `lsappinfo`.

- **`WindowRef`:** what the `ui` row records (terminal app, bundle ID, tty, iTerm2 session UUID).
- **`Raise(w)`:** iTerm2 by session UUID (walk windows, tabs and sessions; unminimise in a `try`; select window, tab and session; `activate`). Terminal.app by tty (walk windows and tabs; unminimise; `set selected tab`; `set index of w to 1`; `activate`). Not found is its own error.
- **`OpenFocus(args)`:** iTerm2: a new window that runs the command with `write text`, reusing the window iTerm2 opens at launch if it wasn't running. Terminal.app: `do script`. Which one comes from `config.Defaults.Terminal`: `"iterm2"` (default) or `"terminal"`. With `"iterm2"` and no `/Applications/iTerm.app` or `~/Applications/iTerm.app`, use Terminal.app (decision 4). Check that iTerm2 is installed before running any script that names it, since such a script fails to compile without it.
- **Values never go into script text.** Scripts take them through `on run argv`. The command for `OpenFocus` is one shell-quoted line.
- **`Front(ctx, w)`, the fallback (FINDINGS change 2):** `lsappinfo front`, then `lsappinfo info -only bundleid -only name -only pid <ASN>`. If the front app isn't Focus's terminal, the answer is "not in front". If it is, ask that terminal for its current tab (iTerm2: `unique id` and `tty` of the current session of the current window; Terminal.app: `tty of selected tab of front window`) and compare by UUID or tty. `com.apple.loginwindow` in front (locked screen) is "not in front". The result is one of: in front, not in front, or "app in front, tab unknown" when the tab can't be read.
- **Automation errors:** an AppleScript failure with -1743 is returned as `ErrAutomationDenied`, with the fix: System Settings, Privacy & Security, Automation, allow the app that ran Focus to control the terminal.
- **Config:** `terminal` accepts `"iterm2"` and `"terminal"`; anything else is a config problem with a fix (`internal/config`).

## Acceptance criteria

- [ ] Unit tests with a stubbed runner check the scripts and their `argv` for raise and open in both terminals, including values with quotes, spaces and newlines, which never appear in the script text.
- [ ] The no-iTerm2 fallback opens in Terminal.app, and no iTerm2 script runs when iTerm2 is missing.
- [ ] `Front` tests on recorded `lsappinfo` output: another app in front, the terminal in front with the same tab, with another tab, with the tab unreadable (Automation denied), and the login window.
- [ ] -1743 maps to `ErrAutomationDenied` with its fix.
- [ ] Config tests for `terminal`: default, both values, an unknown value.
- [ ] Every AppleScript in the package compiles with `osacompile` in CI on macOS (iTerm2 scripts only where iTerm2 is installed; otherwise the test says it skipped them).
- [ ] A live test, run only with `FOCUS_LIVE=1`, raises the terminal running the test.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
