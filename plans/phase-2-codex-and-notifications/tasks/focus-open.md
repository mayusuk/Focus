# focus open brings Focus up at a session with its peek panel, raising the running TUI or opening a new one

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Commands (`focus open <session>`), Data and state (`requests` "and `focus open` requests"), Interfaces (`Terminal`), Risks R3; `specs/001-focus-v1/spec.md`, FR-033 (one Focus at a time), FR-038, FR-039, US6.3, US9.2. Plan decisions 3, 4, 8, 9 and 10.

## What to build

- **`focus open <session>`**, run by a notification click (from launchd, with only `FOCUS_HOME` set; see `notifier`):
  - An unknown session: log it and exit 0; with Focus running, raise it anyway. `focus open` with no session (the test notification of `doctor-notifications`) only raises a running Focus, and does nothing when none runs.
  - **Focus running** (`ui` heartbeat fresh, decision 8): write an `open` request for the session in the `requests` table; if the TUI's tty has a client attached to the private tmux server, detach that client (decision 9); then `terminal.Raise` the TUI's window. A raise that fails with `ErrAutomationDenied` is logged, and the TUI's status line says how to allow Automation (decision 3).
  - **Focus not running:** `terminal.OpenFocus` with `<abs focus> --open <session>` and `FOCUS_HOME` carried over, in the configured terminal, falling back to Terminal.app when iTerm2 isn't installed (decision 4).
- **`focus --open <session>`:** starts the TUI as `focus` does, with all its start-up checks (single instance, not inside the developer's tmux), then opens the session as below. If another Focus is already running, it hands over as `focus open` does instead of failing.
- **The TUI handles open requests** at its next counter tick: it marks the request done, leaves Insert mode as Esc would (decision 10), closes any overlay, opens the session's project, selects the session and opens its peek panel, exactly as the jump key lands on a session (FR-038). A request for a session that no longer exists says so in the status line.
- **Store:** the `open` request kind in `requests`, with a claim that lets only one TUI take a request, and requests older than a minute ignored.

## Acceptance criteria

- [ ] Unit tests with a fake terminal and store: running TUI (request written, raise called with its window, attached client detached); stale heartbeat (open called with the right command and terminal); iTerm2 missing (Terminal.app); Automation denied (request still written, status line message).
- [ ] TUI tests (teatest): an open request in Normal mode, in Insert mode with text typed, with the help overlay or picker open, and for a session in another project, each end on that session with its peek panel open; an unknown session shows the status line message; an old request is ignored.
- [ ] `focus --open` tests: starts at the session; with Focus already running, hands over and exits.
- [ ] An integration test (`-tags integration`) runs the TUI on a pty, attaches to a session, runs `focus open <another session>`, and sees the TUI come back with that session's peek panel open while the first session keeps running.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
