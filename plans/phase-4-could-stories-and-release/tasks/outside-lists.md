# Match outside sessions to projects, count them, link them to tickets, and drop those that ended

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US8.1 to US8.3, FR-002, FR-003, FR-011, FR-015, FR-036, FR-037, Views (Other sessions), Edge cases. Plan decisions 7, 8, 9, 11 and 12.

## What it builds on

`outside-hooks` stores the sessions with their folder and main checkout. `core.Counts` and `store.Tallies` give the counts to the views, `focus status` and tmux's status bar. `inBacklog` in `store/tickets.go` decides what is in the backlog. The poller reads the tickets of sessions that left the open list.

## What to build

- **Which project a session is in:** its main checkout's folder against the projects' repo paths, compared as files, so links and letter case don't matter. The first project in the config wins; none means Other sessions. Store the match on the row, since `focus status` and the hook don't read the config: work it out when Focus reads its config and when a new row shows up. Until then a new row counts as Other sessions.
- **How it is isolated:** in a worktree of its own, or in the developer's checkout.
- **Counts.** Outside sessions count as Working or Blocked in their project and in the totals; those in no project have a count of their own. `focus status` prints the same totals as the TUI's status line. It must stay as cheap as it is.
- **Links.** Link a session to one ticket of its project, by the ticket's repo and number, or unlink it. A session in no project can't be linked. A linked ticket leaves the backlog list and count, like a dispatched one, and the poller keeps its state for the row when it closes. A ticket can have a link and sessions of Focus at once. A link ends with its session, and when the session moves to another project.
- **Ended sessions.** While Focus runs, the poller's time pass checks each outside session's process by its ID and start time, and deletes the row of one that is gone (a crash, a closed tab, a restart of the Mac). It never signals the process.
- **The jump order:** the list `b` goes through has the outside Blocked sessions after all others, longest wait first.

## Acceptance criteria

- [ ] Matching: a checkout, a worktree of it elsewhere on disk, a subfolder, a path through a symbolic link, a repo in two projects, a folder outside git, and a repo in no project.
- [ ] A project added to or taken out of the config moves its sessions, without a new hook call.
- [ ] The projects' counts and Other sessions add up to the totals, and `focus status` prints the same.
- [ ] A linked ticket leaves the backlog and its count and returns on unlink, on exit, and when the process is gone; not while another session works on it.
- [ ] Linking a ticket that was dispatched meanwhile works, and both sessions show.
- [ ] A linked ticket that closes in the tracker shows as closed.
- [ ] The process check: running, gone, and an ID used again by another process. A failure to read processes deletes nothing.
- [ ] No tracker or `gh` call writes anything (FR-006).
- [ ] The scheduler of `workflow-starts-core` doesn't take a linked ticket; whichever of the two merges second adds the test.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
