# Phase 2 end-to-end tests for SC-005 and a blocked Codex session notifying with Focus closed, and the owner's release check

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/plan.md`: Delivery phases (Phase 2: "SC-005 passes; a blocked Codex session notifies with Focus closed"), Testing strategy (Integration, Release check).
- `specs/001-focus-v1/spec.md`: SC-005, US5, US9, J0.

References: `test/e2e/` as Phase 1 built it (its harness and `gh` stub), `docs/release-check-phase-1.md`, and `spikes/FINDINGS.md` (Open items: R1 Codex, R3, R4).

## What to build

- **End-to-end tests** in `test/e2e/` (`-tags integration`), on the Phase 1 harness. The harness also puts a `codex` fake agent (Codex mode) and a `terminal-notifier` stub on `PATH`. The stub records each call's arguments in a file. `focus hooks install --yes` installs both agents' hooks into the temporary `HOME` and `CODEX_HOME`.
  - **SC-005:** in one project, dispatch one ticket to Claude Code and one to Codex from the picker. For each session in turn, check that:
    - status shows Working, then Blocked: question;
    - peek shows the question, and a reply resumes it;
    - a permission is approved from the panel;
    - attach and the double Ctrl-C detach both work;
    - the diff opens with its files and hunks.

    The same assertions run for both agents, from one table, so a difference fails the test.
  - **A blocked Codex session notifies with Focus closed:** dispatch to Codex, then `:quit`. Let the fake agent ask, and within 10 seconds the stub has one call: group `focus`, a title naming the session, a body with the question, and an `-execute` command. Run that command as launchd would (`/bin/sh -c`, empty environment): Focus opens (through a stub `OpenFocus` runner, or by checking the `--open` argument it was given) at that session's peek panel.
  - **No notification while in front:** with the TUI running and a focus-in sequence sent on its pty, a session that blocks posts nothing. After a focus-out, the next one posts.
  - **Grouping:** three sessions that block within 5 seconds leave a last call titled "Focus: 3 sessions need you".
- **The owner's release check.** `docs/release-check-phase-2.md` gives the exact steps for a run with real Codex (0.124 or later) and real notifications, in iTerm2 and in Terminal.app:
  - J0 for Codex: `focus doctor`, `focus hooks install`, and trusting the hooks in `/hooks`;
  - dispatch to Codex, unblocking it from the panel, approve and deny, attach and detach, diff;
  - a notification with Focus closed, then clicking it;
  - a notification while Focus is in another app, while the editor is open, and none while Focus is in front;
  - three at once;
  - Do Not Disturb on.

  It has a checkbox for SC-005 and for each US9 criterion, and a place for versions (macOS, iTerm2, Terminal.app, tmux, Codex, Claude Code, terminal-notifier) and anything that differed. It names the Phase 0 manual checks it also settles (R1 for Codex, R3 steps 3 to 6, R4 in both terminals), and says to copy their results into each spike's `FINDINGS.md`. It also says which plan decision changes if one fails (this plan's decision 4).
- **`README.md`:** the Contents table adds the Phase 2 release check, and "Try Focus" mentions Codex (0.124 or later, `focus hooks install`, `/hooks` trust) and `brew install terminal-notifier`.

## Acceptance criteria

- [ ] The tests above pass in CI's `test` job, and the whole e2e suite still runs within the job's time limit.
- [ ] Every test cleans up its tmux server, stubs and temporary directories, even on failure.
- [ ] Nothing in the suite posts a real notification or runs `osascript` (checked by a test that puts failing `osascript` and `lsappinfo` stubs first on `PATH`).
- [ ] `docs/release-check-phase-2.md` exists and its steps read correctly from a fresh clone (the owner runs it).
- [ ] `README.md` is updated.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
