# A help overlay that lists all keys of the current view, and a hint line that always names it

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US11.1 to US11.4, FR-026, FR-028, FR-038 ("in every view"), Views (Help), SC-008. Plan decisions 18 and 19.

## What it builds on

`internal/tui/overlay.go` (`Overlay`), the registry with its scopes and overlay keys (`registry-keys`), `List` with its motions and search, and the command line, which already runs actions by name and completes them.

## What to build

- **Action `help`, key `?`,** in every view and on the command line, in Normal mode. It opens an overlay over the view; `?`, `q` or Esc closes it.
- **What it lists,** in groups: the current view's own keys, the keys that work in every view, and the keys while attached (Ctrl-C, Ctrl-C twice, and the configured detach key). Each line has all the action's keys, its name as the command line takes it, and its hint. An action with no key is listed as `:<name>`. Everything comes from the registry, so nothing can be missing or stale.
- **It is a list:** `j`, `k`, `gg`, `G`, the arrow keys, `/`, `n` and `N` work in it, as in any list (US11.2). It scrolls when it doesn't fit, and it is usable in an 80 by 24 terminal.
- **`b` works from help** and closes it (FR-038). The status line with its counts stays in sight.
- **From the dispatch picker,** `?` lists the picker's keys, and closing it returns to the picker as it was, with the note typed so far.
- **The hint line always ends with `? help`,** in every view and in the picker. When there is no room, other hints give way first.
- **SC-008's path at 80 columns.** For each step a first-time user takes, the key they need next shows on screen: opening the project, dispatching the first ticket, starting it in the picker, reaching a Blocked session, peeking, replying, and approving or denying. Reorder a view's `Hints()` where it doesn't.

## Acceptance criteria

- [ ] For each view and the picker, the overlay lists exactly the actions the registry has there: checked against the registry, not a fixed list.
- [ ] Any action's name, as the overlay shows it, runs from the command line in that view (US11.3).
- [ ] In Insert mode `?` types a question mark, and Esc returns to Normal mode (US11.4), tested for the reply, search, filter, command and note lines.
- [ ] `j`, `k`, `gg`, `G` and `/` work in every list of every view, the Archived page, Checks and help included (US11.2).
- [ ] A session that blocks while help is open raises the count in the status line, and `b` goes to it.
- [ ] Golden tests of the overlay at 80 by 24 and 200 by 50, and of the hint line of every view at 80 and at 40 columns, each ending with `? help`.
- [ ] A test walks SC-008's path at 80 by 24 and checks, before each key it presses, that the key is on the screen.
- [ ] SC-004's tour presses `?`.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
