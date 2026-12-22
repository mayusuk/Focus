# Archive, bring back, remove and clean up sessions in core and the store

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, FR-003, FR-047 to FR-049, US13.2 to US13.6, US4.5, Edge cases ("A session is stopped or removed while its worktree has uncommitted changes"); `specs/001-focus-v1/plan.md`, Architecture (Core: "archive, remove"), Data and state. Plan decisions 4 to 10.

## What it builds on

- The `archived` column. `ProjectSessions`, `ActiveSessions`, `Tallies` and `Backlog` already leave archived sessions out, so an archived session's open ticket already returns to the backlog and its count. Nothing sets the flag yet.
- `focus hook`, `focus hook tmux` and `focus done` already do nothing for a session with no row, and `focus open` says a session that is gone or archived no longer exists.
- `events` and `requests` rows go with their session (`ON DELETE CASCADE`).
- `workspace-remove` gives the check and the guarded `Remove`.
- An empty `WorktreePath` already means "no worktree" in the prompt mark, the finish signals and the Diff view.

## What to build

- **Store:** `ArchivedSessions(project)`, the latest updated first, and `DeleteSession(id)`.
- **`Archive(id)`:** when the agent still runs, stops it, then sets the flag. The worktree and branch stay. A session that isn't Done is stopped as `Stop` does, so it shows Stopped. A Done one has only its pane stopped, without the stopped flag, which would turn Done into Stopped (rule 1 comes before rule 2). If the stop fails, the session isn't archived.
- **`Unarchive(id)`:** clears the flag and recomputes, so it returns to the lists in its current state, and its ticket leaves the backlog.
- **`CheckRemoval(id)`:** what the TUI asks from: whether the agent still runs, and the workspace's findings, with the cached pull request's head when it merged.
- **`Remove(id, options)`:** in this order: check; refuse on uncommitted work, before anything is stopped; release held permission requests and stop the agent; check again, since the agent may have written while it stopped; remove the worktree and, unless the developer chose to keep it, the branch; delete the row. The options carry the commit the developer agreed to lose, or that the branch stays. A session with no worktree, such as one whose dispatch failed early, only loses its row.
- **`CleanUp(id, options)`:** the same for a Done session, but the row stays Done with an empty `WorktreePath`, and keeps its branch name, so its pull request still shows. It refuses a session that isn't Done, or that was already cleaned up.
- **A failure part-way leaves the row,** with an error that says what is left, and the same command finishes the job when run again. A repository that is no longer where the session says refuses, names the path, and suggests archive.
- **Two commands on one session at once** end with one of them refused or finding nothing left to do, never with a half-removed session.
- **`cmd/focus`:** `tuiSteer` gains these commands, for `tui-lifecycle`.
- Update the comments on `MarkDone`, `Session.Archived` and others that say archive or cleanup is Phase 3's.

## Acceptance criteria

- [ ] Archive: the session leaves its project's list, its counts and the status line; its worktree and branch are untouched; its ticket is back in the backlog and its count if still open, and isn't if closed. Bringing it back undoes each.
- [ ] A ticket with two sessions returns to the backlog only once both are archived or removed.
- [ ] Archiving a Working and a Blocked session stops the agent first, and they show Stopped. A session done by mark and one done by merge stay Done. A stop that fails archives nothing.
- [ ] An event that arrives for an archived session doesn't bring it back into any count, and for a removed one changes nothing and exits 0.
- [ ] Remove with uncommitted changes: refused; the agent still runs; row, worktree and branch are all there.
- [ ] A file written while the agent stops makes the second check refuse. The session is then Stopped, with everything kept, and the error says so.
- [ ] Unpushed commits: refused without a yes; a yes deletes the branch; "keep the branch" removes the worktree and the row and leaves the branch with its commits.
- [ ] CleanUp: the session stays in the list as Done, also after the next poll and after Focus restarts; the prompt mark, finish check and Diff view work with no worktree.
- [ ] Each step of Remove failing in turn (fakes) leaves a row that a second Remove finishes.
- [ ] A ticket dispatched again after a remove or an archive gets a new branch name when the old branch still exists (`pr-#42-2`).
- [ ] Integration tests (`-tags integration`): archive, remove and clean up a session whose fake agent still runs on real tmux; its pane is gone afterwards.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
