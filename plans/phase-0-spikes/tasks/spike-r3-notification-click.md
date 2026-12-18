# Spike R3: a notification click brings up Focus at the right session

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Risks and spikes R3, Key decision K11, Commands (`focus open <session>`), Data and state (table `ui`), Technical context (Notifications); `specs/001-focus-v1/spec.md`, FR-039, US9.

## Question

Can a terminal-notifier notification, clicked, run a command that brings Focus up at a named session: raising the running TUI's own window or tab in iTerm2 or Terminal.app, or opening Focus in a new iTerm2 window when it isn't running? Does one notification group make a newer alert replace the last?

## What to build

In `spikes/r3-notification-click/` (see `spikes/README.md`):

- A `tui` stand-in: a small program that runs in a terminal, records where it runs (terminal app, from `TERM_PROGRAM`; iTerm2's session ID from `ITERM_SESSION_ID`; the tty for Terminal.app) to a state file, and prints any "open session X" requests it receives by polling a request file (standing in for the `requests` table).
- A `notify` command that posts a notification through terminal-notifier with a fixed group (`-group`), a title and body naming a session, and a click action (`-execute`) that runs the spike's `open <session>`.
- An `open <session>` command that:
  1. if the stand-in is running, writes the request and raises its window and tab: iTerm2 by session ID, Terminal.app by tty (AppleScript through `osascript` is fine for the spike);
  2. if not, opens a new iTerm2 window running the stand-in with the session as an argument.
- An AppleScript fallback `notify` without click actions (`display notification`), as the plan names, for when terminal-notifier is missing.
- Unit tests for what doesn't need a GUI: building the terminal-notifier and osascript argument lists, parsing the recorded window identity, and choosing raise versus open.

## What to find out and record in FINDINGS.md

- Whether `-execute` runs reliably on click on the current macOS, and in which environment (PATH, working directory) it runs.
- Whether a second notification in the same group replaces the first in Notification Center.
- Raising the right window and tab in iTerm2 and in Terminal.app, with several windows and tabs open, and with the stand-in in a background Space or minimised.
- Opening Focus in a new iTerm2 window when it isn't running, and what happens when iTerm2 itself isn't running.
- Permission prompts macOS shows (Automation access for osascript to control iTerm2 and Terminal.app, notification permission for terminal-notifier) and how `focus doctor` could check them.
- Do Not Disturb: confirm notifications wait rather than being forced through.
- terminal-notifier version and macOS version tested; whether terminal-notifier is still maintained and installs from Homebrew on Apple Silicon.
- Recommendation for Phase 2's `internal/notify` and `internal/terminal`.

## Acceptance criteria

- [ ] The spike builds and its unit tests pass in CI; anything that posts a notification or drives a terminal skips unless `FOCUS_SPIKE_LIVE=1` is set.
- [ ] `FINDINGS.md` answers every question above.
- [ ] `FINDINGS.md` has a manual check for the owner covering: click raises the right iTerm2 tab among at least two windows; click raises the right Terminal.app tab; click with the stand-in not running opens it in a new iTerm2 window at the session; two notifications in a row leave one in Notification Center.
- [ ] Nothing in the spike changes system settings or grants permissions on its own.
