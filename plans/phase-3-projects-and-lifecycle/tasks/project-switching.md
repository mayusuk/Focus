# Moving between projects: tests for US6, polling of projects added while Focus runs, and projects no longer in the config

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, US6.1 to US6.3, J0.5, J1, FR-002, FR-015, FR-038, SC-003. Plan decision 18.

## What it builds on

US6 mostly works. The Projects view lists each project with its counts (`core.Counts`), the status line counts across projects, and `b` jumps across them. `test/e2e/sc003_test.go` covers one jump between projects. Don't rebuild any of that: test what has no test, and fix the gaps below.

## What to build

- **Projects added or changed while Focus runs are polled.** `cmd/focus/poll.go` reads the config once, so a project added with `e` shows "Backlog loading" until Focus restarts, though J0.5 says it appears with its counts once saved. When the Projects view reads a config that loads, the poller takes its projects and lists their tickets at once. A pass that is running ends as it started. A config with problems leaves the poller on the last good one, and an unchanged one starts no extra pass. The start-up check of the sessions' panes doesn't run again.
- **Sessions of a project that isn't in the config.** After a project is renamed or taken out, its sessions still count in the status line, but the Projects view has no row for them, so only `b` reaches them, and only when they need the developer. List each such project that still has unarchived sessions below the configured ones, under "Not in the config", with its counts. Enter opens it: its sessions can be steered as usual, and in place of its backlog it says that the project isn't in the config. Dispatch already refuses there with a reason. While the config doesn't load at all, the view keeps showing its problems, as now.
- **Going back selects where the developer was.** Esc from a Project view selects that project in the Projects view, also when `b` or a notification click brought them there from another project.
- **Tests for US6 as it stands,** where there are none:
  - US6.1: two projects, one with two repos, each with its own counts, including failed sessions and a backlog that is still loading or stale.
  - US6.2: a session that becomes Blocked in another project raises the count in the Projects, Project and Diff views without a key being pressed.
  - US6.3: `b` from the Projects view, from another project's view, from a Diff view and with a filter on; `b` going round three projects and back to the first; and `b` with nothing blocked.
  - The view of one project never shows another's sessions or tickets, also when both have the same repo or a ticket of the same number.

## Acceptance criteria

- [ ] A project added through `e` shows its backlog count without a restart. Tested in the TUI, and in `cmd/focus` with a stubbed `gh`.
- [ ] A project removed from the config is no longer polled. A config with an error keeps the old projects polled.
- [ ] Changing the projects while a pass runs is free of races (`-race`), and `Stop` still returns promptly.
- [ ] A renamed project's sessions show under "Not in the config" with their counts, can be opened, and the row goes once its last session is archived or removed.
- [ ] The rows' counts add up to the status line's.
- [ ] Esc selects the right project after an ordinary open and after a jump.
- [ ] The US6 tests above pass.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
