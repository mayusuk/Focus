# The first prompt names the right ticket from another repo, and several pull requests don't close it early (#132)

Part of plan `phase-3-projects-and-lifecycle`. Source: issue #132; `specs/001-focus-v1/spec.md`, FR-006, FR-009, US10; `specs/001-focus-v1/plan.md`, Configuration (the example workflow, and "The ticket closes because the agent's PR says 'Fixes', not because Focus edits it"). Plan decisions 13 and 14. This task's pull request also closes #132.

## What it builds on

`internal/config/workflow.go`: the built-in template, the known fields and `Render`. `internal/core/dispatch.go`: `workflowTicket`, and the repo a session works in, which can differ from its ticket's.

Today the built-in prompt says `Fixes #{{ticket.number}}`. For `acme/web#7` worked on in `acme/api`, that names and closes `acme/api#7`, another issue.

## What to build

- **Two template fields,** filled in for the repo the session works in:
  - `{{ticket.ref}}`: `#7` in the ticket's own repo, and `acme/web#7` in any other. Repo names compare without case.
  - `{{ticket.closing}}`: the line a pull request's body should have: `Fixes ` and the reference, or `Part of ` and the reference when the pull request must not close the ticket.
- **When it must not close the ticket:** the dispatch covers more than one repo, or the ticket already has an unarchived session in a different repo. `Render`'s caller says which; the config package reads no store. This task gives `Dispatch` the second case, and `group-dispatch-core` the first.
- **The built-in prompt** uses `{{ticket.closing}}`. Don't edit `specs/001-focus-v1/plan.md`, whose example the owner updates (see the plan, Before this phase starts).
- **A warning for custom workflows:** when a project has more than one repo and its workflow writes one of GitHub's closing words (close, fix, resolve and their forms) before `#{{ticket.number}}`, the config gives a warning with the fix: use `{{ticket.closing}}`. It shows where a workflow's other warnings show, and doesn't stop the config from loading.
- **The paragraph for a group** (decision 14), as a function beside `Render` for `group-dispatch-core`: given the session's repo and the others, it says that this session does only this repo's part, which repos have sessions of their own, and that the pull request must say `Part of acme/web#7` and use no closing word for the ticket.
- The example config and `README.md` name the new fields wherever they list the others.

## Acceptance criteria

- [ ] The built-in prompt, for a ticket worked on in its own repo, says `Fixes #7`, and is otherwise the same text as before.
- [ ] In another repo it says `Fixes acme/web#7`. With an unarchived session of the ticket in a different repo it says `Part of …`. With an earlier session in the same repo, or an archived one elsewhere, it says `Fixes …`.
- [ ] `acme/Web` and `acme/web` count as the same repo.
- [ ] Existing custom workflows render exactly as before.
- [ ] A field name written inside a ticket's body is still not filled in.
- [ ] The warning shows for `Fixes #{{ticket.number}}`, `closes #{{ ticket.number }}` and `Resolved #{{ticket.number}}` in a project with two repos. It doesn't show in one with one repo, or for `{{ticket.closing}}`.
- [ ] A core test dispatches `acme/web#7` into `acme/api` and checks the agent's first prompt.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
