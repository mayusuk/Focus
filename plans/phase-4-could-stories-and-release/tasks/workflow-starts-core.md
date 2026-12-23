# A scheduler that takes the developer's next ticket for an auto-start workflow, within its limit

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US14, FR-035, FR-011 (origin), SC-005, SC-006; `specs/001-focus-v1/plan.md`, K16, Configuration (`auto_start`, `max_sessions`). Plan decisions 13 to 17.

## What it builds on

- `config.Workflow` already reads and checks `AutoStart` and `MaxSessions`; nothing uses them.
- `core.Dispatcher.Dispatch` starts a ticket, and refuses one that has a session. `store.Backlog` gives the tickets in order, with their author and how fresh they are.
- `sessions.origin` exists, but everything assumes `focus`: `ours` in `steer.go`, `waitsUnnotified` in `alerts.go`, `NeverHadWorktree` in `resume.go` and `AgentEventSeen` in `store/events.go` compare with it.

## What to build

- **Origin `workflow`.** `DispatchRequest` takes the origin, and the session stores it with the workflow's name, in a new column. Replace each comparison above by one test for "a session of ours", so these sessions can be steered, resumed, archived, removed and notified about like any other (US14.1).
- **The developer's login,** from `gh`, behind a small interface that a test can fake. Read it once, and again after a failure.
- **A record of tickets already taken:** every dispatch, by hand or by a workflow, records its project and ticket, and archiving or removing the session doesn't clear it. The migration adds the tickets of the sessions there are.
- **`core.Scheduler`.** Given the projects, it decides what to start now, and starts it through the Dispatcher: for each workflow with `auto_start`, while fewer sessions hold a slot than `max_sessions` allows (decision 13), the first ticket in backlog order that the developer created and that isn't recorded as taken. In the ticket's own repo, on the project's agent and model, with no note.
  - The choice is a pure function of the projects, sessions, tickets and login, apart from the starting.
  - Nothing starts for a project whose last ticket refresh failed or hasn't happened, with no known login, or while a start of the same workflow is still under way.
  - An agent that is missing or logged out starts nothing and records nothing as taken, and is checked again no more than once a minute.
  - A dispatch that gets past that check and fails counts as taken. Its Failed session, if there is one, holds its slot.
- **One start per ticket.** A dispatch by hand and one by the scheduler at the same moment make one session: they share a lock for each ticket in the process, held from the check until the session is stored. Only one Focus runs at a time (FR-033).
- **Stopping:** once its context ends the scheduler starts nothing. A start under way gets a few seconds to finish, and otherwise ends as a cancelled dispatch does.

## Acceptance criteria

- [ ] Table test of the choice: someone else's ticket is never chosen (US14.2), and the login compares without letter case; backlog order; a ticket with a session; one taken before whose session was archived, and one whose session was removed; a stale backlog; an unknown login; `auto_start = false`.
- [ ] Table test of the slots, one case for each state, archived included. With a limit of 1, a second ticket starts only once the first session is Ready for review, Stopped, Done or archived (US14.4). With a limit of 2 across two projects that share the workflow, two run in all.
- [ ] A follow-up that takes a Ready for review session back to Working can put the workflow over its limit: nothing is stopped, and nothing new starts until it is under it again.
- [ ] An agent that crashes at launch leads to one start, not a run through the backlog.
- [ ] A session of origin workflow can be replied to, approved, attached to, stopped, resumed, marked done, archived, removed and notified about: the existing tests run for both origins from one table.
- [ ] A dispatch by hand racing the scheduler for one ticket makes one session, under `-race`.
- [ ] After the context ends, no start begins (US14.3), and stopping returns within its limit.
- [ ] The migration keeps every session, with origin `focus` and its ticket recorded as taken.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
