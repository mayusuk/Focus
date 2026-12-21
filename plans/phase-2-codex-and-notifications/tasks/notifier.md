# terminal-notifier with one replacing group and a safe click command, and an AppleScript fallback

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Interfaces (`Notifier`), Technical context ("Notifications"), Key decisions K11, Source layout (`internal/notify/`), Risks R3 and R10; `specs/001-focus-v1/spec.md`, FR-039, US9.5, Edge cases (Do Not Disturb). References: `spikes/FINDINGS.md` (change 7; Inputs for Phase 1, `internal/notify`), `spikes/r3-notification-click/notify.go`. Plan decisions 1 and 11.

## What to build

Package `internal/notify` implements plan.md's `Notifier` interface: `Notify(group, title, body, onClick string) error`. It only posts; deciding when and what is `core-notify`'s.

- **terminal-notifier:** `terminal-notifier -group <group> -title <title> -message <body> -execute <onClick>`, found on `PATH`, run with a context bound of 2 seconds (decision 11). Never pass `-ignoreDnD`, `-sender` or `-activate`, so Do Not Disturb and Focus modes stay the system's job. A message that starts with `-`, `[` or `\` is escaped as terminal-notifier needs.
- **The click command:** a helper builds `onClick` for `focus open <session>`: `env FOCUS_HOME=<abs data dir> <abs focus> open <session> >> <abs log> 2>&1`, every word shell-quoted, because terminal-notifier's `-execute` runs from launchd with no useful `PATH`, working directory or `TMPDIR` (FINDINGS change 7). The log is `<data dir>/notify.log`.
- **Fallback:** when terminal-notifier is not on `PATH`, `osascript -e 'display notification …'`, with the text passed through `on run argv`. It has no click and no grouping. A successful fallback post is not an error; the notifier records that it used the fallback (for example through `Available()` below), so `focus doctor` and the log can say so.
- **`Available()`:** reports which of the two will be used, for `focus doctor`.

## Acceptance criteria

- [ ] Unit tests with a stub `terminal-notifier` on `PATH` that records its argv: group, title and message as given; no forbidden flags; a message starting with `-` arrives intact.
- [ ] The click command, run through `sh -c` in a test with an empty environment and a different working directory, runs a stub `focus` with the right `FOCUS_HOME` and session, for paths with spaces and quotes, and appends its output to the log.
- [ ] With no terminal-notifier, the AppleScript fallback is used with the text in `argv`, never in the script.
- [ ] A stub that sleeps past the bound returns an error within the bound.
- [ ] A live test, run only with `FOCUS_LIVE=1`, posts one notification in a test group.
- [ ] `scripts/check.sh --unit` passes.
