# Notify when an outside session becomes Blocked, unless its own tab is in front

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US9, FR-039, What works per session origin (Notifications: yes). Plan decisions 7 and 12.

## What it builds on

`core.Alerts` (`internal/core/alerts.go`): the wait key, `inFront`, the 10-second group and the click command, all on `sessions` rows; `notify_group` holds session IDs. `terminal.Mac.Front` says whether a given window and tab is in front. `focus open <session>` and `OpenSession` bring Focus up at a session.

## What to build

- **The same rules as for any session** (Phase 2 plan, decisions 6 and 7): one notification for each new wait, none for a wait that goes on, and sessions that block within seconds of each other share one, Focus's own and outside ones together.
- **Quiet when it is in sight:** none while Focus is in front, nor while the outside session's own tab is (decision 7). When macOS can't say, notify. The check is bounded as Focus's own is, and the agent never waits longer for its hook than a session of Focus's does.
- **An ID for an outside session** that `focus open`, the group and the open request can carry, and that can't be mistaken for a session's or for an option.
- **The text** names the project or folder, the agent, and the question or permission, and says that it runs outside Focus, in which terminal.
- **The click** opens Focus with that session selected and its panel open: in its project, or under Other sessions on the Projects view. The TUI's part is in `tui-outside`; whichever of the two merges second connects them. A session that has ended by then says so.

## Acceptance criteria

- [ ] A question, a permission and a usage limit each notify once; more events in the same wait don't, and the next wait does.
- [ ] Nothing is posted with Focus in front, or with the session's own tab in front in iTerm2 and in Terminal.app. Another tab of the same window, another app, a locked screen and a failed check do post.
- [ ] Two outside sessions and one of Focus's that block within 10 seconds leave one notification that says three.
- [ ] A session that ends before the group's next post isn't counted in it.
- [ ] The click command for an outside session is quoted safely, whatever the agent's session ID holds.
- [ ] A notifier that hangs or fails doesn't make the hook print anything or exit other than 0.
- [ ] Notifications about Focus's own sessions are unchanged.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
