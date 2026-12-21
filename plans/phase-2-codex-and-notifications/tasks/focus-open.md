# focus open and focus --open: bring Focus up at a session, raising the running TUI or opening a new window

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: FR-039 ("choosing it MUST open that session in Focus. If Focus isn't running, choosing it MUST open Focus in the developer's main terminal, iTerm2 by default"), US9.2, FR-033 (one Focus at a time; attach in place), FR-038.
- `specs/001-focus-v1/plan.md`: Commands (`focus open <session>`), Data and state (table `requests`: "`focus open` requests"), Interfaces (`Terminal`), Risks R3.

References:

- `spikes/r3-notification-click/` (`main.go`, `state.go`, `FINDINGS.md`, Recommendation for Phase 2).
- `internal/tui/attach.go`, `startup.go` and `run.go`, and `internal/store/requests.go`, as Phase 1 built them, and Phase 1 plan decisions 28 and 33.
- This plan's decisions 3, 13 and 14.

## What to build

- **`focus open <session>`.** It reads the `ui` row.
  - **TUI running** (a heartbeat under 15 seconds old, and the pid alive). Write a `requests` row of kind `open` with the session ID. Then `Terminal.Raise` the TUI's window from the row, and exit 0. A failed raise is logged with its AppleScript error (-1743 named as Automation denied), and the request stays, so the TUI still opens the session when the developer gets there.
  - **No TUI.** `Terminal.OpenFocus([]string{"--open", session})` opens it in the configured terminal (decision 3). Then wait up to 2 seconds for a `ui` row to appear, so a second click meanwhile sends a request rather than opening another window (decision 14).
  - **Nothing to open.** An unknown session ID still opens or raises Focus, which then says the session is gone.
  - It never runs inside tmux. With `$TMUX` set it behaves as with no TUI.
  - It always exits 0 after logging, since nothing reads its exit status but launchd.
- **`focus --open <session>`** starts the TUI as usual (same checks, same lock). Its first view is the session's project, with that session selected and its peek panel open, as the jump key lands (FR-038). A session that is gone or archived opens the Projects view with "Session <id> is no longer in Focus".
- **The TUI takes `open` requests.** On each change-counter tick, the TUI claims any pending `open` request (marks it done in one transaction, so it acts once) and acts on the newest.
  - **Attached.** Detach the attached client first (`tmux detach-client` for the TUI's tty on Focus's server, through `SessionHost`), so the TUI's attach returns (decision 13).
  - **Editor open.** Leave the request pending until the editor exits; never kill the developer's editor.
  - **Overlay or Insert mode.** Close the overlay, or leave Insert mode keeping the text typed, as Esc does. Then open the session's peek panel.
  - Requests older than 5 minutes are dropped unread, so a stale click never moves the developer later.

## Acceptance criteria

- [ ] Unit tests with a fake `Terminal` and a seeded store:
  - TUI running: one request is written and one raise is made;
  - stale heartbeat or dead pid: `OpenFocus` with `--open <session>`;
  - two quick calls with no TUI: one `OpenFocus`, then a request once the row appears;
  - a failed raise is logged and the request is kept;
  - `$TMUX` set.
- [ ] teatest:
  - an `open` request moves the TUI from the Projects view (and from the Diff view) to the session's peek panel;
  - a request while an overlay or Insert mode is open lands the same way;
  - a request older than 5 minutes is ignored;
  - `focus --open <id>` starts at the peek panel;
  - a gone session shows the message.
- [ ] An integration test (`-tags integration`) attaches to a fake-agent session through a real `tmux attach` on a pty, then runs `focus open <other session>`. The TUI comes back from the attach and shows the other session's peek panel, and the first session's pane is still alive.
- [ ] `scripts/check.sh --unit` passes.
