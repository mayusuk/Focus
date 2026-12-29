# Phase 4 · Could stories and release

This plan covers the next part of the source of truth that no plan covers yet: **Phase 4 · Could stories and release** in `specs/001-focus-v1/plan.md`, under Delivery phases. It is the last phase of version 1. Phases 1 to 3 are built; the owner's manual checks for all of them are still to run.

## Goal

| Story | What the developer can do at the end of Phase 4 |
| --- | --- |
| US7 · Fix code in my editor | Open the file under the cursor in the Diff view at its line, read-only while the session is Working, and come back to the same place in a refreshed diff |
| US8 · See sessions started elsewhere | See Claude Code and Codex sessions started in another terminal, in their project or under Other sessions, with their state and latest output; be notified about them; link one to a ticket; read its diff; and be told which terminal it runs in |
| US11 · Learn and change the keys | Press `?` in any view for all its keys, and change any of them in `keymap.toml` |
| US14 · Let a workflow start sessions | Let a workflow take the developer's own tickets, one after another, within its limit, while Focus is open |
| Release | Install Focus with `brew install` from a tap, which also installs tmux and terminal-notifier |

Phase 4 is done when SC-008 passes on a fresh Mac (plan.md, Delivery phases): a first-time user who knows vim, with one project configured, dispatches and unblocks an agent using only the on-screen key hints.

The spec requirements in scope are FR-024, FR-028, FR-029, FR-035, FR-036 and FR-037, and the parts of FR-011, FR-015, FR-038 and FR-039 that are about sessions Focus didn't dispatch. FR-026's modes, motions and command line are built (Phase 1, decision 12) and only need tests here.

## Before this phase starts

Only the owner can do these.

- **Mark issues `ready` first:** none. No follow-up or bug issue is open.
- **Issue #131 (`spec`):** please rule on D7 and confirm the rest. Nothing here depends on D7. D4 (a session's ticket can be in another repo than its work) also shapes linking an outside session to a ticket; if you reject it, `outside-lists` and `workflow-starts-core` change.
- **For the release** (decision 20):
  - make a public repository `mayusuk/homebrew-tap`, with a README;
  - add a fine-grained token that can write to that repository only, as the secret `HOMEBREW_TAP_TOKEN` of `mayusuk/Focus`. Without it the release still works, and you copy the formula over by hand;
  - choose a licence: the repository is public and has none, so nobody else has permission to use the code. The formula names one once `LICENSE` exists;
  - check that agent-loop's coder app may push changes under `.github/workflows/`. If not, `homebrew-release` can't push its workflow, and you add the file from its pull request yourself.
- **Try in a scratch folder what outside sessions rest on:** start `claude` and `codex` in an ordinary terminal tab, with a temporary hook that runs `ps -o pid,ppid,tty,command -p $PPID`, and send a prompt. Decision 6 needs the hook's ancestors to lead to the agent and its tty. If one agent detaches its hooks from itself, `outside-hooks` must find that agent's terminal another way.
- **Unticked manual checks this phase relies on.** No box in `docs/release-check-phase-1.md`, `-2.md` or `-3.md`, nor in `spikes/`, is ticked.
  - SC-006 and SC-007 (your checkout is untouched, sessions outlive Focus): fix a failure before `workflow-starts-core`, which starts sessions with nobody watching.
  - Phase 2's US9.4 (notified while the editor is open): `tui-edit-file` makes that common. A failure is a Phase 2 bug to file; nothing here changes.
  - Phase 2's US9.2 and R4, and `spikes/r3` and `r4` (raising and recognising the right tab): `outside-notify` uses the same check to stay quiet about a tab you are looking at. Where it can't tell tabs apart, you get extra notifications.
  - `spikes/r2` (double Ctrl-C and the detach key, in both terminals): `keymap-file` moves these settings but not how they work.
  - `spikes/r1` and `r5` don't affect this phase.

## Approach

- **The registry already is the keymap.** Actions, keys and scopes are data. What is missing: the dispatch picker's own keys, some 40 texts that name a key literally, the file, and the overlay. `registry-keys` does the first two, so that a remapped key is right wherever it is shown.
- **Outside sessions stay a separate entity,** as the spec says, in the `outside_sessions` table that exists and is empty. The hooks that are already installed report them, so nobody installs anything again (decision 5). They share the rules, the drivers and the row's look, not the steering commands.
- **A hook in the developer's own terminal must never get in the way.** For an outside session it prints nothing, holds nothing and always exits 0.
- **A workflow start is an ordinary dispatch** by another caller. The scheduler decides only when and which ticket.
- **The release builds from source,** so nothing has to be signed, and one formula serves Apple Silicon and Intel.
- **Close with an acceptance task:** end-to-end tests, and `docs/release-check-phase-4.md` for a fresh Mac.

## Tasks

| Key | What | Depends on |
| --- | --- | --- |
| `tui-edit-file` | US7: open the file under the cursor at its line, read-only while Working | — |
| `registry-keys` | The picker's keys in the registry, and every text takes its keys from there | — |
| `help-overlay` | US11.1: `?` lists every key of the view, and is always in the hints | registry-keys |
| `keymap-file` | US11.5: `keymap.toml` remaps any key, and takes over `[attached]` | registry-keys |
| `workflow-starts-core` | US14: the scheduler, its limit, and sessions of origin workflow | — |
| `workflow-starts-ui` | Run it while Focus is open, and say what it does | workflow-starts-core |
| `outside-hooks` | US8: record outside sessions from the hooks, with state, output and terminal | — |
| `outside-lists` | Their project, counts, links to tickets, and ends | outside-hooks |
| `outside-notify` | Notifications about them | outside-lists |
| `tui-outside` | Unlinked, Other sessions, peek, link, the jump key, and where one runs | outside-lists, registry-keys |
| `outside-diff` | Their diff, with a warning in your own checkout | tui-outside, tui-edit-file |
| `homebrew-release` | The formula, the release workflow and the version | — |
| `phase-4-acceptance` | End-to-end tests, SC-008 on a fresh Mac, and the README | all of the above |

`tui-edit-file`, `registry-keys`, `workflow-starts-core`, `outside-hooks` and `homebrew-release` can start at once. `workflow-starts-core` and `outside-hooks` each add a database migration: whichever merges second takes the next number.

## Decisions the source of truth leaves open

These are the planner's choices. **Please check 5, 7, 8, 13, 15 and 20 first.**

### The editor

1. **The key is `e`, action `edit-file`,** in the Diff view. On a line of a hunk it opens that line of the new file; on a removed line, the next line that is still there; on a hunk's header, its first changed line; in the file list, the file's first change. From a pull request's diff it opens the worktree's file at the same number, and says so when the worktree is ahead, since the line may have moved. A deleted or binary file is refused with a reason.
2. **Editors other than vim.** Today only vi, vim and nvim get a line. Focus also learns nano, emacs, emacsclient, kak, micro, hx, code, cursor, zed and subl. An unknown editor gets the file alone. An editor for which Focus knows no read-only flag gets a read-only copy while the session is Working, since FR-024 is a MUST; the message says it is a copy.

### Keys

3. **What `keymap.toml` means.** Sections are `[global]`, `[projects]`, `[project]`, `[diff]`, `[picker]`, `[link]`, `[help]` and `[attached]`; `[peek]`, which plan.md's example uses, means the same as `[project]`, where the panel's keys live. A line is `"key" = "action"`. An action named in a section has there only the keys the file gives it, so its default key is free; a key given to another action is taken from its old one. `"key" = ""` turns a key off. A clash or a mistake is a problem with its fix on the Projects view, and Focus then runs on the default keys, never on half a file. The file is read when Focus starts (US11.5).
4. **What can't be remapped:** Esc, Enter, Tab and Ctrl-C while typing (FR-026 names Esc), and double Ctrl-C while attached (FR-019). The command line and help must each keep a key. `[attached]` in `config.toml` still works, with a warning that it moved; `keymap.toml` wins.

### Outside sessions

5. **A session appears at its first prompt, not when the agent opens** (check first). None of the installed hooks fires before it. Adding `SessionStart` would make every developer install the hooks again, and trust the new one in Codex, and an agent nobody has asked anything has nothing to show. US8.1, read strictly, wants it at once.
6. **Only sessions in a terminal count.** An agent with no tty among the hook's ancestors, such as `claude -p` in a background script, an editor's extension or agent-loop's own runs, is not recorded: nobody can go to it and answer.
7. **Idle outside sessions show Blocked: question, and count** (check first). They have no workflow, so no finish signal, and rule 10 applies; Ready for review and Done never show. The status line's count includes them, as FR-015 says "across all projects". Focus doesn't notify about one whose own tab is in front, since you are looking at it. If this is too noisy, the change is to leave outside sessions out of the counts and notifications, which needs a spec change.
8. **A session that ends leaves the list** (check first), linked or not, and its linked ticket returns to the backlog. The spec has no way to resume, archive or remove one, so a Stopped row could never go away. Focus notices a killed agent by its process while it is open.
9. **Which project.** The folder's repository, a worktree included, is matched to the projects' repos; the first in the config wins. Any other shows under Other sessions on the Projects view.
10. **What Focus stores** is what it shows: state, summary, the question or permission, the agent's last message, the folder and the terminal. Not the raw payloads, unlike for its own sessions, since these conversations may have nothing to do with Focus.
11. **Linking is `L`,** in the Project view, with a list of the project's open tickets to search; choosing "No ticket" unlinks. One ticket per session, as the spec's entity has it. It then shows in state order among the sessions, not under Unlinked. Its pull request isn't looked up. **Changed by #226** (`docs/work/226-split-the-project-view-into-running.md`, D2)**:** a session with no ticket is on the Outside tab, in state order, and a linked one on Running. The developer stays on the tab they are on, and the message says where the session went.
12. **The jump key reaches them too,** after every session Focus can answer for, and the panel says where to go. SC-003 promises an answer only for Focus's own; a count that `b` can't reach would look broken.

### Workflow starts

13. **What frees a slot** (check first). Working and Blocked sessions the workflow started take one, and so does a Failed one, until it is resumed and finishes, or is archived or removed. The spec says "until one of them finishes or ends", and a crash is an end; but an agent that fails at launch would otherwise run through your whole backlog. Ready for review, Stopped, Done and archived free it. The limit holds across all projects that use the workflow.
14. **"Tickets the developer created"** means the issue's author is the login `gh` uses. When Focus can't tell the login, or the last ticket refresh failed, nothing starts.
15. **A workflow takes a ticket once** (check first). A ticket that ever had a session, started by hand or by a workflow, is not taken again, even after that session is archived or removed and the ticket is back in the backlog. Otherwise archiving would start it over at once. Dispatch it by hand to try again.
16. **It starts in the ticket's own repo, on the project's agent and model,** in backlog order. A change to the workflow file counts once Focus reads its config again: after `e`, or at the next start.
17. **Comments by others reach these agents** as they do any other (FR-009, and the clarification of 2026-11-05), though nobody reads them first. On a public repository that is text from strangers. The README says so beside `auto_start`.

### Help and hints

18. **Help is an overlay,** as FR-028 calls it, opened by `?` with `j`, `k`, `gg`, `G` and `/` working in it. It lists the view's keys, then those of every view, then the attached ones, each with its action's name for the command line.
19. **The hint line always ends with `? help`,** however narrow the terminal; other hints give way.

### Release

20. **A formula that builds from source** (check first), in `mayusuk/homebrew-tap`: `brew install mayusuk/tap/focus`. It depends on Go to build, and on tmux, terminal-notifier and, beyond plan.md, gh, without which Focus has no backlog to show. A cask with ready-made binaries would install faster, but macOS blocks one that isn't signed and notarised, which needs a paid Apple developer account. Pushing a tag `v*` makes the release; you choose the first version, and this plan suggests `v0.9.0` for the fresh-Mac check and `v1.0.0` once it passes.

### While building

21. **The workflow scheduler (`workflow-starts-core`).** These came up while building `internal/core/scheduler.go`. The owner decided the first four on issue #197.
    - **After a start that fails, the workflow waits a minute, and a start that got no worktree leaves a Failed session.** The wait alone would still use up the backlog at one ticket a minute while a fault lasts, such as a full disk or a base branch that doesn't exist. The Failed session holds the slot, says why, and Resume can try again. A dispatch by hand into one repo that gets no worktree still leaves nothing. A failure before that point, such as a ticket that can't be read, leaves no session, but the ticket counts as taken.
    - **A backlog older than 5 minutes counts as not refreshed,** so opening Focus doesn't start a ticket from last week's list. Tickets are listed every minute, which allows for a few lists missed. A last refresh that failed stops starts at once, whatever its age.
    - **A ticket taken in one project counts as taken in all,** since two projects can share a repository. The match is on the repository, without letter case, and the number together, never on the number alone.
    - **A login that can't be read is tried again after a minute.** Once read, it is kept until Focus closes.
    - **A dispatch by hand counts as taking the ticket once it is past the agent's check,** even when it then fails and leaves no session.
    - **An agent that can't run holds up only the projects that use it.** After the minute, one start tries it again. A project on another agent goes on.
    - **At most one start per agent is under way,** so workflows that share an agent start one after another, in later passes. Otherwise each would check an agent that just became unavailable, and each would report it. The cost is that a slow start, of up to 2 minutes, holds up the other workflows on its agent.
    - **At most one start per workflow and pass,** so a limit of 2 fills over two passes. Projects that share a workflow go in the config's order.
    - **When Focus closes, a start under way has 4 seconds to finish,** and is then cancelled. `Stop` returns within 5 seconds, whatever happens. A start cancelled before it had a worktree is a Failed session too.
22. **What the TUI says of workflow starts (`workflow-starts-ui`).** These came up while building `cmd/focus/schedule.go` and `internal/tui/started.go`.
    - **At 80 columns the header has no room for how a workflow stands,** so the text then goes on lines of its own, right under the header. **Changed by #226** (`docs/work/226-split-the-project-view-into-running.md`, D11)**:** the text shows on Running, and on Backlog only while a problem keeps the workflow from starting sessions.
    - **A failure that repeats is said once** for each workflow and project, until it changes or a start works there. An agent that is logged out fails again every minute; the header goes on saying so.
    - **The first reason that applies shows:** the limit is reached, a Failed session holds the slot, the login can't be read, the backlog is stale, the last start failed less than a minute ago, no ticket is left, the agent can't run.
    - **A start that fails without a session leaves a trace.** No row shows it, and its ticket isn't taken again (decision 15). So `focus.log` keeps every start that failed and may have used up its ticket, and every warning of a start. Once no ticket is left, the header names the project's last such ticket, while it is in the backlog and has had no session since.
    - **`focus.log` has a failure that uses up no ticket once,** until it changes or is mended: an agent that can't run, for each workflow and project, and a login that can't be read. Both are tried every minute, and would bury the tickets that were used up.
    - **Nothing starts until the Projects view has read a config,** and a pass asks for the projects again after it has read the login, so a workflow turned off meanwhile starts nothing.
23. **The keymap (`keymap-file`).** These came up while building `internal/tui/keymap.go`.
    - **A view's own key wins over the same key in `[global]`,** as it does among the default keys. `"a" = "zoom"` under `[global]` leaves `a` as attach in the Project view.
    - **An action named in `[global]` loses its default keys in every view,** unless a view's section names it too: `"Q" = "quit"` there frees `q` on the Projects view. One named in a view's section loses, in that view, the keys it has everywhere.
    - **A key that starts a longer one is a problem across the two as well,** such as `"g" = "diff"` under `[project]`, which would hide `g g`.
    - **Ctrl-C can't be given to an action in a view,** where it says how to leave Focus, nor can Esc come later in a longer key, since it drops the keys typed before it. The picker's own Ctrl-C can move.
    - **The rule that `help` and `command-line` keep a key holds in the overlays too:** `help` in the picker and in help, and `command-line` in help. A line under `[global]` doesn't reach an overlay.
    - **Each overlay keeps a key that closes it,** since it takes every key while it is open. In the picker that is `picker-cancel`. In help, the key `help` must keep closes it, so `close-help` may lose all of its own.
    - **Problems are warnings in `focus doctor`,** which still exits 0: Focus works without the file.
    - **With a problem anywhere in the file, its `[attached]` doesn't count either,** and `config.toml`'s does.
24. **Recording outside sessions (`outside-hooks`).** These came up while building `cmd/focus/outside.go`, `internal/core/outside.go` and `internal/process`.
    - **The agent is the hook's first ancestor that isn't a shell,** whatever its name: an agent can run under node, or from a file named after its version. The tty that counts is the agent's own.
    - **An agent that a script runs from a terminal tab is recorded,** as it has that tab's tty. That includes agent-loop's own runs when agent-loop itself was started in a tab: decision 6 leaves out only an agent with no tty, and the process table can't tell the two apart.
    - **A session Focus first hears of in the middle of a turn is recorded at that event,** as when the hooks are installed while an agent works, and not only at a prompt.
    - **After `/clear` or `/resume` the old row stays until the next prompt,** since no installed hook tells the new session ID before it. An exit before that prompt names the new ID, so an exit deletes the row of the agent's process, whatever session ID the row has. A late hook of the old conversation doesn't bring its row back.
    - **At most three events are kept:** the turn's start, a limit it hit, and the latest event. The rules need no more, and an answered permission's input goes with its answer. No prompt is stored, not even the latest.
    - **The summary isn't read at tool events,** though it is for Focus's own sessions. It changes with each message between two tools, which would reload the TUI all through a turn.
    - **Claude Code's idle reminder doesn't replace the question** of a turn that has ended.
    - **The log gets a line only when the row changes in sight, or something went wrong,** since these calls come from every agent on the Mac.
25. **The release (`homebrew-release`).** These came up while building `packaging/`. The owner decided the first on issue #204.
    - **The workflows are in `packaging/workflows/`,** since agent-loop's app may not push files under `.github/workflows/`. The owner copies them there, and a unit test fails when the copies differ.
    - **The formula downloads an archive the workflow made,** not GitHub's own source archive, whose checksum GitHub doesn't promise to keep.
    - **A release is a draft until it has its archive and checksum.** A second run keeps an uploaded archive, and refuses to go on when it was made from another commit, as after a tag was moved.
    - **The tests of a release run in a job that can't write.** Only the job that publishes can, and it runs on GitHub's Ubuntu machine.
    - **The release refuses a tap with formulae at its root,** which Homebrew would no longer find once the release adds `Formula/`.
    - **The formula names the licence by its SPDX identifier.** The script knows MIT and Apache 2.0 by their text; another needs an `SPDX-License-Identifier` line in `LICENSE`.
    - **Installing the formula in CI is a job of its own,** `formula.yml`, which also runs when `go.mod` changes, since Homebrew builds with its own Go.
26. **Outside sessions in projects, links and ends (`outside-lists`).** These came up while building `internal/core/outsidelist.go` and `internal/store/outsidelinks.go`. The owner accepted the first two on issue #200.
    - **A linked ticket counts as taken for good,** so no workflow starts on it, even after the link ends and the ticket is back in the backlog: someone has already worked on it. A ticket linked by mistake has to be dispatched by hand.
    - **Focus looks for a new or moved session every second** while it is open, and at once when its config changes. With nothing new, that reads one number. A config that doesn't load moves nothing.
    - **A project whose repo path is itself a linked worktree** has the sessions in that worktree, beside those whose main checkout it names. That worktree is then the developer's checkout too, so a session in it shows as not isolated.
    - **A link ends when its session leaves the project,** also for a moment, as when the agent changes to a folder of another repository, or the project is renamed in the config. Linking again takes one step.
    - **A git look-up that fails moves nothing and ends no link.** The session's row says that git couldn't be read in its folder, and the session stays in its project, while the config has one of that name, until a look-up works: at the end of the turn, or when the agent changes folder again.
    - **After `/clear` the new session takes over the old one's project with its link,** so it doesn't pass through Other sessions.
    - **Only a ticket Focus has cached can be linked,** which is every ticket in the project's list. The link itself writes nothing to the tracker.
    - **A worktree of a bare repository counts as the developer's checkout,** since there is no other, so it shows as not isolated.
    - **A failure to read processes goes to `focus.log` once,** until it changes or a check works, since the check runs every 5 seconds.
27. **Notifying about outside sessions (`outside-notify`).** These came up while building `internal/core/alerts.go` and `internal/store/notifygroup.go`.
    - **An outside session's ID is `outside:<agent>:<the agent's session ID>`,** with both names escaped as in a URL's query. It is one plain word whatever the agent's ID holds, and no ID of Focus's own has a colon.
    - **Its own tab is recognised by the tty alone,** not by iTerm2's session UUID. The UUID comes from the environment, and a tmux started in a tab hands it on to panes the tab may not show. A session in such a pane always notifies.
    - **The checks for Focus and for the tab share one second,** so an outside agent waits no longer for its hook than one of Focus's own. A terminal Focus can't ask, such as Ghostty, notifies, without a line in `focus.log` each time.
    - **In a shared notification, Focus's own sessions come first,** as `b` takes them (decision 12): the message names the one that has waited longest, and a click opens it. An outside one is named and opened only when no session of Focus's own in the group waits.
    - **With Focus closed, the text usually names the folder,** since Focus works out the project only while it is open.
    - **A session whose process is gone isn't counted,** though its row stays until Focus is open.
    - **While Focus is open it also notifies about a wait whose hook was killed** before it could, as for its own sessions.
    - **Waits from before the update stay quiet** (migration 14).
    - **A click on a session that has ended opens Focus, which says so,** also when Focus was closed, and when the agent was killed and its row is still there. For a session of Focus's own that was removed, a closed Focus stays closed.
    - **A click on a session that still runs opens it in Focus,** in its project or under Other sessions. `tui-outside` connected this, since no view listed these sessions before it (decision 28).
28. **Showing outside sessions (`tui-outside`).** These came up while building `internal/tui/outside.go`.
    - **A session with no ticket shows its summary where the ticket would be,** and one under Other sessions its folder. At 80 columns there is no room for both an empty ticket column and the summary.
    - **The mark for the developer's own checkout is `!`,** in the row and before the panel's line that explains it.
    - **An outside row is a type of its own,** not a Focus session with a flag, so no command that steers a session or changes its life can take one. A test goes over the registry, and fails for an action added later that does nothing and says nothing.
    - **The Projects view has a second pane only while it peeks at one of the Other sessions.** Enter opens and closes it. On a project there is nothing to peek at, so the pane goes. The panel always opens beside the list, which has the focus: a focus or zoom from the last time doesn't come back.
    - **The list of tickets is an overlay with a section of its own in the keymap, `[link]`.** `link-cancel` must keep a key there, as `picker-cancel` does in the picker.
    - **The list has every open ticket of the project, also one that has a session.** Two sessions can work on one ticket.
    - **`D` refused on an outside row** until `outside-diff` (decision 29).
    - **`b` goes through Focus's own Blocked sessions first, then the outside ones, the longest waiting first in each,** and starts again after the last.
    - **After `/clear` the selection and the open panel stay on the session,** since it is the same agent in the same tab. A session that moves to another project or out of all of them closes the panel, and the message says where it went, not that it ended. This also holds when a new config takes in the repo of the session selected under Other sessions.
    - **A click on a notification opens its session as `b` does,** with the panel open: `answer` in `internal/tui/open.go` calls `OpenOutside`. When the click starts Focus and the session has no project yet, it opens once the config is read, since only the config tells which project it is in.
    - **An outside row's key is made of the session's ID** as decision 27 has it, so a notification and a row name a session the same way.
29. **The diff of an outside session (`outside-diff`).** These came up while building `internal/workspace/outside.go` and `internal/tui/diffoutside.go`.
    - **On the Projects view `D` shows the diff of one of the Other sessions,** and checks again on any other row, as before. The hint line and help say which. With the cursor on one of the Other sessions, `:doctor` still checks again. In `keymap.toml` the key goes with `doctor` there.
    - **Where the session works is read from git each time the diff is,** not taken from the session's last turn: the branch may have changed since, or a repository been made.
    - **The diff stays on the folder it was read in** when the session moves to another. The header then says where the session works, and `R` goes there. A repository made in the session's folder is no move. If the folder wasn't in git when it was read, the header still names that folder, and points to `R` once the session works in another folder or the folder is in a repository.
    - **It shows only uncommitted changes, and says why,** also when the configured base branch isn't in the repo, when the base branch itself is checked out and origin doesn't have it, and when the two branches share no commit. For Focus's own sessions a missing base branch stays an error.
    - **On a branch with no commits every file is new,** compared with nothing.
    - **After `/clear` the diff goes on with the same agent's new session.**
    - **A session that has ended opens files writable,** whatever state it was in, since no agent is left to race.
30. **The end-to-end tests (`phase-4-acceptance`).** These came up while building `test/e2e/`.
    - **SC-006 now compares each file's content and the commit,** not only the branch, `git status` and the names of the files. A test whose own agent or editor works in a checkout says exactly what that changed, and any other change fails it.
    - **In the SC-008 test every key pressed is in the hint line at that moment,** the Enter that sends an answer included. For that, the line where you type a reply, a follow-up, a denial's note or a resume's prompt now ends with `Enter send  Esc cancel`, or what Enter does there. Short of room, Esc goes first, then Enter. The other typed lines have no such hint.
    - **With no editor in the config or `$EDITOR`, Focus opens the first of `nvim`, `vim` and `vi` that is installed.** plan.md says Neovim by default, which a fresh Mac doesn't have, so `e` couldn't add the first project (J0). An editor the developer names is taken as it is.
    - **"Never" is proved by a later event:** someone else's ticket by the header saying that none of the developer's is left, an agent with no terminal by the next one showing alone, and a closed Focus by the first session finishing a whole turn more with no other beside it, and the next ticket starting only once Focus is open again.

## Left out

Not in version 1: answering or attaching to outside sessions, and raising their window; workflow starts across several repos; reloading the keymap while Focus runs; and everything in spec.md's Out of scope, such as Linux and Windows builds.
