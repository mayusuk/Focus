# Phase 4 end-to-end tests, and the owner's release check of SC-008 on a fresh Mac

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/plan.md`, Delivery phases (Phase 4: "SC-008 passes on a fresh Mac"), Testing strategy; `specs/001-focus-v1/spec.md`, US7, US8, US11, US14, J0, Success criteria. References: `test/e2e/`, `docs/release-check-phase-3.md`.

## What to build

- **The harness.** It can run an agent outside Focus: the fake agent as `claude` and as `codex`, on a pseudo-terminal of its own, without `FOCUS_SESSION`, in a checkout or a worktree. The recorded issues gain an author, and the `gh` stub a login. A world can have a workflow file and a `keymap.toml`.
- **End-to-end tests** in `test/e2e/`, built with `-tags integration`:
  - **SC-008, as far as a test can:** an 80 by 24 terminal, one project, and no key pressed that isn't on the screen at that moment. Open the project, dispatch, see the session block, answer a question, approve a permission.
  - **US7:** open a line from a hunk with a scripted editor that edits the file, and see the change in the diff; and read-only while Working.
  - **US8,** for both agents from one table: a session in the checkout appears under Unlinked, asks, raises the count and notifies; `b` reaches it and attach says where it runs; link it; open its diff; it exits and is gone, and the ticket is back. One in a repo of no project shows under Other sessions. An agent killed without a last hook call goes too. An agent with no terminal never appears.
  - **US11:** every view's help, and a `keymap.toml` that moves `attach`, `detach_key` and a picker key.
  - **US14:** a limit of one and two of the developer's tickets, with someone else's in front of them. The first starts, the second only after the first is Ready for review, the other never. With Focus closed, nothing starts.
  - **SC-004 and SC-006** cover the new keys, and the checkouts outside sessions worked in: nothing in them changed but what the test's own agent and editor did.
- **`docs/release-check-phase-4.md`,** in the style of Phase 3's, for version 1 as a whole:
  - **SC-008 on a fresh Mac** or a new virtual machine: `brew install` from the tap, the first run, the question about hooks for both agents, adding a project, then dispatching and unblocking by the on-screen hints only, by someone who hasn't used Focus if possible. Note every moment they had to guess. A new user account on the same Mac is second best, since Homebrew and the tools are already there; say which was used.
  - US7 with the owner's own editor, and with one that isn't vim.
  - US8 with real Claude Code and Codex, in iTerm2 and Terminal.app: that a tab in front stays quiet, how often it notifies in a normal hour (decision 7), and that the agents feel no slower.
  - US14 on a throwaway repository, watching it take two tickets.
  - An upgrade with `brew upgrade` while a session runs, and an uninstall that leaves the agents' settings as they were.
  - The boxes still unticked in the earlier release checks and spikes, to finish before `v1.0.0`.
- **`README.md`:** the Contents table gains the plan and the release check; "Try Focus" gains the new keys, `keymap.toml`, outside sessions and workflow starts; the status column is brought up to date.

## Acceptance criteria

- [ ] The tests above pass in CI's `test` job, and the whole suite still finishes inside the job's time limit, `--stress 3` included.
- [ ] Each test cleans up its agents, tmux server, temporary folders and stubs, even on failure.
- [ ] No test waits a fixed time where it can wait for text or a state. A check that something never happens waits for a later event that proves the moment has passed.
- [ ] The release-check document exists, and its steps work from a fresh clone and a fresh Mac (reviewed by reading; the owner runs it).
- [ ] `README.md` is updated as above.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
