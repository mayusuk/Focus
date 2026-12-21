# Phase 2 end-to-end tests for SC-005 with Codex and for notifications, and the owner's release check

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Delivery phases (Phase 2: "SC-005 passes; a blocked Codex session notifies with Focus closed"), Testing strategy (Integration, Release check); `specs/001-focus-v1/spec.md`, Success criteria SC-002, SC-005, US5, US9, J0. References: `test/e2e/` and `docs/release-check-phase-1.md` from Phase 1.

## What to build

- **End-to-end tests** in `test/e2e/`, built with `-tags integration`, on the Phase 1 harness. The harness adds a `codex` stub on `PATH` that runs `test/fakeagent` in Codex mode, a temporary `CODEX_HOME`, and Codex's hooks installed with `focus hooks install --yes`. A `terminal-notifier` stub on `PATH` records each call to a file; `osascript` and `lsappinfo` stubs answer as a test sets them.
  - **SC-005:** in one project, dispatch one ticket to Claude Code and one to Codex from the picker. For both: the row shows the agent, model and branch; a question shows Blocked: question; peek shows it and a reply sends the session back to Working; a permission prompt is approved and another denied from the panel; attach and detach with Ctrl-C Ctrl-C and Ctrl-]; a push and a PR show Ready for review; the diff view shows the worktree and the PR diff. The test runs the same steps for each agent from one table, so any difference is a failure.
  - **Notifies with Focus closed:** quit Focus, let the Codex session ask; within 10 seconds the stub has one call naming the session and its question, with a click command for `focus open`. Run that click command as launchd would (empty environment, `/` as working directory): Focus opens (the `OpenFocus` stub records the command) and `focus --open` starts at the session with its peek panel open.
  - **No notification while in front:** with Focus running and a focus-in event sent to its pty, a session that asks shows in the status line and the stub gets no call. After a focus-out, the next one notifies.
  - **Grouped:** three sessions that ask within a few seconds leave a last call titled "Focus: 3 sessions need you".
  - **Click with Focus running:** run the last click command; the running TUI shows the longest-waiting session with its peek panel open.
  - **Untrusted Codex hooks:** a Codex session in `nohooks` mode shows Blocked: unclear with the `/hooks` hint.
- **The owner's release check:** `docs/release-check-phase-2.md`, in the style of Phase 1's, with real Codex 0.124 or later and real Claude Code on a sample repo, in iTerm2 and in Terminal.app: J0 for Codex (doctor, hooks install, the `/hooks` trust step); SC-005 by hand; a Codex permission held for more than 10 minutes, then approved, and another released by attaching (settles R1 for Codex); notifications with Focus closed, behind another window, in front (none), with the config file open in the editor, three at once, and under Do Not Disturb; clicks that raise the right tab among several windows and that open Focus when closed (settles R3); Terminal.app's focus reporting and the fallback (settles R4). A checkbox per item, and a place for versions (macOS, iTerm2, Terminal.app, tmux, Claude Code, Codex, terminal-notifier) and anything that differed. It names the `spikes/` manual checks each step settles, and asks the owner to record the results there too.
- **`README.md`:** the Contents table gains the release check; "Try Focus" mentions Codex (install, log in, `focus hooks install`, trust in `/hooks`) and `brew install terminal-notifier`.

## Acceptance criteria

- [ ] The tests above pass in CI's `test` job, and the whole e2e suite still finishes inside the job's time limit.
- [ ] Each test cleans up its tmux server, temp dirs and stubs even on failure.
- [ ] The SC-004 check (every registry action reached by its key) still passes with any actions Phase 2 adds.
- [ ] The release-check document exists and its steps work from a fresh clone (reviewed by reading; the owner runs it).
- [ ] `README.md` is updated as above.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
