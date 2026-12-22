# Keys to archive, remove and clean up sessions, the Archived page, and the offer when a session becomes Done

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, J5.6, US4.5, US13.2 to US13.6, FR-047 to FR-049, FR-027 (Tab moves between a pane's pages), FR-045, Views ("Archived sessions have a page of their own"). Plan decisions 4 to 11.

## What it builds on

`internal/tui/peek.go` (`Steer`, `refusal`, the `[y/N]` questions of `stop`), `internal/tui/project.go` (the first pane has one page today; Tab and Shift-Tab already turn a pane's pages), and `lifecycle-core`'s commands.

## What to build

- **The Archived page:** a second page of the Project view's first pane, reached with Tab. It lists the project's archived sessions with the same row as the others (state and summary, US13.6), and says so when there are none. Search, the motions, peek and diff work there. `selectedSession`, `SelectedSession`, the hints and the peek panel follow the page shown. Its title gives the number archived.
- **Archive, key `A`:** at once for a session whose agent doesn't run; for a running one, after `Archive #42? This stops its agent; its worktree and branch stay. [y/N]`. The message says when the ticket is back in the backlog. On the Archived page, `A` brings the session back.
- **Remove, key `X`,** on both pages: checks off the UI goroutine, then:
  - with uncommitted work, says how many files there are, that nothing was removed, and that `A` archives it instead (US13.3);
  - otherwise asks `Remove #42 with its worktree and branch pr-#42? [y/N]`, and adds that its agent will stop, or that ignored files go too, when that applies;
  - with unpushed commits, then asks `pr-#42 has 3 commits that are on no remote. Delete the branch too? [y/N]`, or says that Focus couldn't check. n keeps the branch and removes the rest. Esc cancels everything.
- **Clean up, key `c`,** on a Done session that still has its worktree: the same check and questions, in its own words.
- **The offer (decision 8):**
  - After `m`, the clean-up question follows once the session is Done, if the developer is still in the Project view in Normal mode with no overlay. Uncommitted work turns it into a message instead of a question.
  - A session that becomes Done by a merge while Focus runs gives a status line message naming the session and `c`. It never opens a question and never interrupts typing. Several at once make one message. Sessions already Done when Focus starts give none.
  - `clean-up` comes first in the hints of a Done row that has a worktree.
- **A session that has been cleaned up** says so in its panel. Its PR diff still opens.
- **The Archived page refuses** resume, reply, approve, deny, stop, mark done, attach and dispatch, with a message that `A` brings the session back first.
- **A check that comes back late,** after the developer moved to another row, view or mode, asks nothing, as for attach.

## Acceptance criteria

- [ ] teatest for each key: yes, no, Esc, and a session it doesn't apply to; the right command is called with the right options, and with none on a no.
- [ ] Remove: the four paths (clean; uncommitted; unpushed with yes, with no and with Esc; origin unreachable).
- [ ] The offer: after `m` the question shows, and n leaves the session in the list as Done; a merge found by a reload shows the message in Normal mode and never while text is being typed; nothing shows at start.
- [ ] After a remove, an archive or a cleanup, the selection stays on a sensible row, and an open panel shows that row.
- [ ] Late results: a check that returns after the view, the row or the mode changed asks nothing.
- [ ] Golden tests: the Archived page with sessions and empty, a Done row's hints and panel before and after cleanup, at 80 and 200 columns.
- [ ] SC-004's registry check in `test/e2e/zz_suite_test.go` presses `A`, `X` and `c`.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
