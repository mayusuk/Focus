# internal/notify: terminal-notifier with one replacing group, and the AppleScript fallback

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: FR-039 (Notification Center; never bypass Do Not Disturb), US9.1 and US9.5.
- `specs/001-focus-v1/plan.md`: Technical context ("Notifications"), Interfaces (`Notifier`), Key decision K11, Source layout (`internal/notify/`), Risks R3 and R10.

References:

- `spikes/FINDINGS.md`: change 7, and Inputs for Phase 1, `internal/notify`.
- `spikes/r3-notification-click/notify.go` and `FINDINGS.md` (Recommendation for Phase 2).
- This plan's decisions 11 and 15.

## What to build

Package `internal/notify` implements plan.md's `Notifier` (`Notify(group, title, body, onClick string) error`). Every command goes through a runner that tests replace.

- **terminal-notifier.** It runs `terminal-notifier -group <group> -title <title> -message <body> -execute <onClick>`, with `-execute` left out when `onClick` is empty.
  - It never passes `-ignoreDnD`, `-sender` or `-activate` (FR-039: Do Not Disturb stays the system's job).
  - A title or body starting with `-` or `[` is passed safely: terminal-notifier reads `-message` values that start with `\[` specially, so check what it does and escape as needed.
  - Text is one line, with control characters removed, and cut to a length Notification Center shows in full.
- **The click command.** `notify.ClickCommand(focusBin, dataDir, logPath string, args ...string) string` builds the `-execute` string. terminal-notifier's `-execute` runs from launchd, so the command can't rely on `PATH`, the working directory or `TMPDIR`:
  - it sets `FOCUS_HOME` to the absolute data directory (Phase 1 decision 7);
  - it runs the absolute focus binary with the arguments, such as `open <session>`;
  - it appends stdout and stderr to the log;
  - every word is shell-quoted.
- **The fallback.** When `terminal-notifier` isn't on `PATH`, `Notify` runs `osascript -e 'display notification …'`. The title and body go through `on run argv`. There is no click action and no grouping, and `Fallback() bool` says so for `focus doctor` (decision 15). It also searches `/opt/homebrew/bin` and `/usr/local/bin`, since a hook's `PATH` may lack them. Record the path found.
- **A test alert.** `notify.Test(n)` posts "Focus: test notification" in the `focus` group, for `focus doctor`.

## Acceptance criteria

- [ ] Tests with a fake runner check the exact argument list for: a plain notification, one with a click, a title and a body that start with `-`, multi-line text, and text with control characters.
- [ ] A test fails if any argument list contains `-ignoreDnD`, `-sender` or `-activate`.
- [ ] `ClickCommand` tests: paths with spaces, quotes and `$`. A test runs the command through `/bin/sh -c` with an empty environment and a stub focus binary, and checks the stub got `open <session>` and `FOCUS_HOME`, with its output in the log.
- [ ] The fallback is used when terminal-notifier is missing, passes the text through `argv`, and reports `Fallback() == true`.
- [ ] `scripts/check.sh --unit` passes. No test posts a real notification; a live test runs only with `FOCUS_LIVE=1`.
