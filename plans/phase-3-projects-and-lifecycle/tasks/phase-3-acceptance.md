# Phase 3 end-to-end tests with two projects, one spanning two repos, and the owner's release check

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/plan.md`, Delivery phases (Phase 3: "Two projects, one spanning two repos, work end to end"), Testing strategy (Integration, Safety, Release check); `specs/001-focus-v1/spec.md`, US6, US10, US13, SC-003, SC-004, SC-006. References: `test/e2e/`, `docs/release-check-phase-1.md`, and `docs/release-check-phase-2.md` from #147.

## What to build

- **The harness.** An agent that resumes must not replay its first run's script, so the agent stubs run a second script for a resumed session. Pull request recordings gain a merged state that a test can switch to while Focus runs. Codex sessions use the stub that #147 adds.
- **End-to-end tests** in `test/e2e/`, built with `-tags integration`:
  - **The "Done when":** two projects, `shop` with the repos `api` and `web`, and one with a single repo. From the picker, dispatch one of `shop`'s tickets into both repos, and one ticket in the other project. See the grouped row; `api` asks, and the group shows Blocked; `b` from the other project reaches that session, and a reply answers it. Both push and open pull requests, and the group shows Ready for review. Both pull requests merge, and the group shows Done. Clean up both sessions, then archive them. Check the prompts each agent got: `Part of acme/…`, and `Fixes #…` for the single dispatch.
  - **Resume:** for Claude Code and for Codex, from one table: crash a session and resume it with a prompt; stop one and resume it without. Then kill the tmux server with Focus closed, as a restart does, open Focus, see Stopped, and resume.
  - **Remove:** a worktree with an uncommitted file is refused, and the file is still there. With unpushed commits, n keeps the branch and its commits, and y deletes it. A clean, pushed one goes without a second question.
  - **Archive:** the ticket is back in the backlog with its count; the session is on the Archived page with its state and summary; bringing it back takes the ticket out of the backlog again.
  - **Some don't start:** one of the two repos can't make its worktree. The group shows Failed, the other session works on, and once the cause is fixed, resume starts the missing one.
  - **SC-004 and SC-006:** the registry check covers the new keys, and the check that no checkout changed runs over all the new tests, removals included.
- **`docs/release-check-phase-3.md`,** in the style of Phase 1's, with real Claude Code and Codex, two throwaway repos and GitHub:
  - resume after a crash, after a stop, and after a real restart of the Mac, for both agents, checking that the agent remembers the conversation, and that a prompt given at resume arrives;
  - one ticket across the two repos: GitHub shows both pull requests on the ticket, and merging the first leaves the ticket open. A single dispatch into the other repo closes the right ticket when it merges;
  - cleanup after a squash merge where GitHub deleted the branch: no question about unpushed commits;
  - remove with an uncommitted file, and with an unpushed commit;
  - a project added while Focus runs.
  - A checkbox per item, a place for versions and for what differed, and the steps to clean up afterwards.
- **`README.md`:** the Contents table gains the plan and the release check, "Try Focus" gains the new keys and a project with two repos, and the status column is brought up to date.

## Acceptance criteria

- [ ] The tests above pass in CI's `test` job, and the whole suite still finishes inside the job's time limit, `--stress 3` included.
- [ ] Each test cleans up its tmux server, temporary folders and stubs, even on failure.
- [ ] No test waits a fixed time where it can wait for text or a state.
- [ ] The release-check document exists, and its steps work from a fresh clone (reviewed by reading; the owner runs it).
- [ ] `README.md` is updated as above.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
