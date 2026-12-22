# Dispatch one ticket into several repositories, one grouped session each, and handle those that don't start

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, US10.1, FR-007, FR-008, FR-040, SC-006, Key entities (Ticket group); `specs/001-focus-v1/plan.md`, Data and state (`sessions`: group). Plan decisions 12, 14 and 17.

## What it builds on

- `core.Dispatcher.Dispatch`: one ticket into one repo, which may not be the ticket's own (`DispatchRequest.Repo`, `sessions.ticket_repo`). A failure after the session's row exists already records it as Failed.
- The `group_id` column, unused so far, and `rules.GroupState`.
- `workflow-ticket-ref`: the closing line and the group's paragraph. `resume-core`: `Resume` and `StartOver`.

## What to build

- **A dispatch into several repos.** The request takes a list of repos; none means the ticket's own, as today. A repo named twice, or one that isn't the project's, is refused.
- **Once for the whole dispatch,** before any worktree is made: the agent's check, the check that the ticket has no session yet (unless this dispatches again), and reading the ticket with its comments. A failure here leaves nothing behind.
- **For each repo:** its own branch (`pr-#7`, or the first free suffix in that repo), its own worktree from that repo's base branch, a first prompt rendered for that repo with the group's paragraph, a session with its own row and prompt mark, and its agent. All get the same new group ID, agent, model and note.
- **One repo** goes exactly as it does today, with no group ID and no paragraph.
- **When some don't start (decision 12):**
  - The other repos still go ahead, and those that started keep running.
  - A repo that failed before it had a row (no free branch name, or no worktree) gets one too, in the group, Failed, with the error as its last output and no worktree.
  - If nothing started and no worktree was made, no row is stored and the errors are returned, so the ticket stays in the backlog. If a worktree was made, its session is stored as Failed, as today.
- **Trying a repo again:** `Resume` with `StartOver`, on a session that never had a worktree, makes one, with its branch, and then launches with the first prompt. Keep that prompt with the failed session, so it is the one the group's agents got. A session whose worktree was there and is gone is still refused.
- **The result** gives every repo's session, warnings and error, so the TUI can say which started and which didn't.
- **Time:** each repo gets the time a single dispatch has, and a repo that hangs doesn't use up the others' time.

## Acceptance criteria

- [ ] Two repos: two sessions with one group ID, each with its own worktree, branch, base branch and prompt mark; `Repo` differs, and the ticket and its repo are the same; both prompts have the note and say `Part of …`.
- [ ] One repo: the same row and the same prompt as before this change, with no group ID.
- [ ] Refusals before any worktree (agent logged out, ticket can't be read, ticket already has a session, unknown repo, repo named twice) leave no row, worktree or branch in any repo.
- [ ] The second of three repos fails at its branch name, at its worktree and at its start: the other two run, the failed one is Failed with its error, and `rules.GroupState` over the three is Failed.
- [ ] Every repo fails before it has a worktree: no rows, and the ticket is still in the backlog.
- [ ] `Resume` with `StartOver` on the repo that never got a worktree makes it, starts the agent with the same prompt, and the session keeps its ID and group.
- [ ] A dispatch again of a grouped ticket makes a new group with branches of its own, and leaves the first alone.
- [ ] Neither checkout changes (SC-006).
- [ ] Integration test (`-tags integration`): a ticket into two repos on real tmux with the fake agent, one session ending Ready for review and the other Blocked.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
