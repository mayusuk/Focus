# Show outside sessions in the TUI: Unlinked, Other sessions, peek, linking, the jump key and where each runs

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US8, FR-011, FR-014, FR-036, FR-037, FR-038, Views, What works per session origin, Edge cases (the three about outside sessions). Plan decisions 7, 8, 11 and 12.

## What it builds on

`outside-lists` gives the sessions by project, their isolation, links, counts and place in the jump order. In `internal/tui`: `setRows` and `orderEntries` in `project.go`, the session row's columns, `refusal` and the panel's texts in `peek.go`, `jump` in `attach.go`, and the Projects view's list. `registry-keys` gives the way to name a key in a text.

## What to build

- **In a project:** a section Unlinked between the sessions and the backlog, in state order, only when there are any. A linked session shows in state order among the project's sessions, with its ticket (US8.3). A row has the session row's columns, with origin `outside`, and a mark when it works in the developer's own checkout.
- **Other sessions** on the Projects view, below the projects, with their counts: sessions in no configured project, each with its folder. Enter peeks at one there.
- **Peek:** state, summary, what it waits on, its latest message, and where it runs: the terminal, its tty and the folder. In the developer's checkout it adds that the session isn't isolated and that Focus never moves it.
- **What Focus can't do says where to go.** Reply, approve, deny and attach answer with, for example, "It runs in iTerm2 (ttys004), in ~/code/shop: answer it there" (US8.4). Stop, resume, mark done, archive, remove, clean up and dispatch say that Focus didn't start it. None of these keys shows in its hints.
- **`link`, key `L`:** an overlay with the project's open tickets, to move through and search with `/`, and "No ticket" first when it is linked. Enter links, Esc cancels. On any other row it says what it works on. Under Other sessions it says that the repo must be in a project first.
- **`b`** reaches outside sessions last, with the panel open.
- **Opening one from a notification** selects it, in its project or under Other sessions; `outside-notify` sends the ID, and whichever of the two merges second connects them.
- **An outside session that ends** while selected or peeked at closes the panel, moves the selection as for a removed session, and says that it ended.

## Acceptance criteria

- [ ] A row appears, changes state and goes without a key being pressed (FR-013).
- [ ] Golden tests at 80 and 200 columns: a project with Unlinked sessions, one linked, one in the checkout; Other sessions; and the panel for a question, a permission and a Working session.
- [ ] Every action of the Project view on an outside row either works or gives a refusal, and calls no steering or lifecycle command. The test goes over the registry, so an action added later is covered.
- [ ] Link, change the link, unlink, cancel, search with no match, a project with no open tickets, and a session that ends while the list is open.
- [ ] After linking, the ticket is gone from the backlog and its count; after unlinking it is back at its place.
- [ ] `b` with only an outside session Blocked opens it. With others Blocked too, they come first.
- [ ] A project with only outside sessions doesn't say it has none; one with neither still says what to do next (FR-045).
- [ ] Text from an outside agent can't move the cursor or change colours.
- [ ] SC-004's tour presses `L`.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
