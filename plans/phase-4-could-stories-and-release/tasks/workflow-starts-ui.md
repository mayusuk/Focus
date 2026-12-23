# Run the workflow scheduler while Focus is open, and show what it starts and why it waits

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US14.1, US14.3, FR-011, FR-035, FR-045. Plan decisions 13, 16 and 17.

## What it builds on

`core.Scheduler` (`workflow-starts-core`). `cmd/focus/poll.go` runs the poller as the TUI's background work and gives it the projects the Projects view last read; `SetProjects` is the pattern to follow. The session row has an origin column.

## What to build

- **Wiring.** The scheduler runs beside the poller, from the TUI's start to its end: after each ticket refresh, and on the poller's 5-second time pass, so a freed slot is used soon. It takes the config the Projects view last read. It shares the Dispatcher's set-up with the TUI's own dispatch, and never blocks a keypress. It keeps running while the developer is attached or in the editor.
- **What the developer sees:**
  - a message when it starts a session, naming the ticket, the workflow and the project, and one when a start failed, with the reason. As for a merge (`merged.go`), a message waits while the developer types or another one shows;
  - the row's origin reads `workflow`;
  - the Project view of a project with `auto_start` says in its header how it stands: `ship-feature starts your tickets · 1 of 1 running`, or why it waits: a Failed session holding the slot, no ticket of yours left, a stale backlog, the agent logged out, or a login that can't be read.
- **`focus doctor`** names the workflows with `auto_start`, and warns when the `gh` login can't be read.
- **`README.md`:** how to turn it on, what frees a slot, that a ticket is taken once, and decision 17's warning about comments by others on a public repository.

## Acceptance criteria

- [ ] In `cmd/focus`, with a stubbed `gh` and a fake host: opening the TUI starts the developer's ticket, someone else's isn't started, and after the TUI quits nothing starts (US14.3).
- [ ] `focus hook`, `focus status`, `focus open` and `focus doctor` never start a session themselves.
- [ ] A workflow whose `auto_start` is turned on starts once the config is read again after `e`, without a restart of Focus; one turned off starts nothing more, and its sessions keep running. A config with a problem keeps the last good one.
- [ ] Golden tests of the row's origin and of each header text, at 80 and 200 columns.
- [ ] The start message waits while a reply is being typed, and shows afterwards.
- [ ] CI integration test with real tmux and the fake agent: with a limit of 1 and two tickets, the second starts once the first is Ready for review.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
