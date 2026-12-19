# Phase 1 end-to-end tests for SC-001 to SC-004, SC-006 and SC-007, and the owner's release check

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Delivery phases (Phase 1: "SC-001 to SC-004, SC-006 and SC-007 pass with Claude Code"), Testing strategy (Integration, Safety, Release check); `specs/001-focus-v1/spec.md`, Success criteria, US1 to US4, US12.

## What to build

- **An end-to-end suite** in `test/e2e/`, built with `-tags integration`, so CI runs it. It builds `focus` and `test/fakeagent`, sets `FOCUS_HOME` and `HOME` to temp dirs, creates a project with two local repos and bare remotes, and installs the hooks with `focus hooks install --yes`. The tracker and code host are replaced by recorded `gh` output through a `gh` stub on `PATH`, a script that replays files by argument list. Then it drives the real `focus` TUI on a pty. Each criterion is one test:
  - **SC-001:** dispatch a ticket (`d`, Enter), let the fake agent ask, answer from the peek panel, let it push and open a PR (the stub starts returning one), and open the diff. All of it happens inside the one pty, with no other process started by the test after `focus`.
  - **SC-002:** a session that asks shows Blocked, and one that crashes shows Failed, within 10 seconds, measured from the fake agent's step to the TUI's screen.
  - **SC-003:** with Blocked sessions in two projects and the cursor in a third view, one `b` lands on the longest-waiting one with its question open, and typing a reply works from there.
  - **SC-004:** every action in the registry is run by its key in some test of the suite, checked against the registry's list. No test uses the mouse.
  - **SC-006:** after the whole suite, each repo's own checkout has the same branch, the same `git status --porcelain` output, and no new files.
  - **SC-007:** quit Focus (`:quit`) with two sessions running; the tmux panes are still alive; reopen Focus, and both show with their current state (US2.9).
- **The owner's release check:** `docs/release-check-phase-1.md` with the exact steps for a run with real Claude Code on a sample repo and a real GitHub board, covering J0 to J5 for Phase 1's stories. It has a checkbox per success criterion, and a place to record versions (macOS, iTerm2, Terminal.app, tmux, Claude Code, gh) and anything that differed. It names the open Phase 0 manual checks this run also settles (R1 for Claude Code, R2, R5).
- **`README.md`:** update the Contents table and add a short "Try Focus" section: install tmux, build, `focus doctor`, `focus hooks install`, add a project, run `focus`.

## Acceptance criteria

- [ ] The six tests above pass in CI's `test` job, and the suite runs in under 5 minutes there.
- [ ] Each test cleans up its tmux server and temp dirs even on failure.
- [ ] The release-check document exists, and its steps work from a fresh clone (reviewed by reading; the owner runs it).
- [ ] `README.md` is updated as above.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
