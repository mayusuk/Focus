# Choose several of the project's repositories in the dispatch picker

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, J2.2, US1.7, US10.1, FR-007, FR-025. Plan decisions 12 and 17.

## What it builds on

The dispatch picker in `internal/tui/dispatch.go`, as #143 leaves it. Its Repo field holds one repo: the ticket's own to start with, and `h` and `l` change it. `group-dispatch-core` takes a list of repos.

## What to build

- **The Repo field takes several repos** in a project with more than one. Each repo has a mark for chosen or not, and the ticket's own is chosen to start with. With the field focused, `h` and `l` move between the repos and Space chooses or drops the one under the cursor. The last chosen repo can't be dropped; the message says at least one is needed. Working in another repo instead of the ticket's own still works: choose it, then drop the ticket's own.
- **A project with one repo** looks and works as it does now.
- **Enter at once** still dispatches into the ticket's own repo (US1.7).
- **The footer** says what will happen: with one repo, today's text; with several, that one session starts in each, naming the repos, and that their pull requests won't close the ticket when they merge (decision 13).
- **The hints** show Space while the Repo field is focused in a project with several repos.
- **While it starts,** the ticket's row shows Starting… until every session is in the view's data, so it doesn't flash back into the backlog between two of them.
- **Afterwards** the status line says how many started and where. When some didn't, it names those repos with the first error, and says the group's row shows them. The new group's row is selected, or the session's when there is one. Until `tui-group-rows` is merged, the sessions show as plain rows; select the first.
- **The dispatch's time limit** in the TUI grows with the number of repos.

## Acceptance criteria

- [ ] teatest: Enter at once dispatches into the ticket's own repo; choosing a second one dispatches both, in the config's order; choosing another and dropping the ticket's own dispatches only that; dropping the last one is refused.
- [ ] Changing the agent, model or note keeps the chosen repos, and Esc dispatches nothing.
- [ ] All start, some start, and none starts: the row, the selection and the message for each. After "none", the ticket is back in the backlog and can be dispatched again.
- [ ] The ticket's row shows Starting… until the last session arrives.
- [ ] Golden tests: the picker with two repos, one and both chosen, and with one repo, at 80 and 200 columns; with six repos at 80 columns, the one under the cursor is in sight.
- [ ] Every key is reachable without the mouse and shown in the hints (SC-004, SC-008).
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
