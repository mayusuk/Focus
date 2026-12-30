# Phase 3 · Projects and lifecycle

This plan covers the next part of the source of truth that no plan covers yet: **Phase 3 · Projects and lifecycle** in `specs/001-focus-v1/plan.md`, under Delivery phases. Phase 1 (`plans/phase-1-core-loop/`) is built. Phase 2 (`plans/phase-2-codex-and-notifications/`) is planned and nearly built: #143, #144, #146 and #147 are still open.

## Goal

| Story | What the developer can do at the end of Phase 3 |
| --- | --- |
| US13 · Resume and clean up sessions | Resume a Failed or Stopped session in its own worktree with its earlier conversation, also after the Mac restarts; archive a session and find it on the Archived page; remove a session with its worktree and local branch; get a cleanup offer when a session becomes Done; never lose uncommitted work, and be asked before unpushed commits go |
| US10 · Work one ticket across repositories | Pick several of the project's repositories at dispatch and get one session in each, shown as one grouped row with the group's state |
| US6 · Move between projects | See every project with its counts, see blocked sessions of other projects in the status line, and reach them with the jump key |

Phase 3 is done when two projects, one spanning two repos, work end to end (plan.md, Delivery phases).

The spec requirements in scope are FR-040 and FR-046 to FR-049, the "MAY add others" of FR-007, and the group clause of FR-014. FR-002, FR-015 and FR-038 are built, and get tests and gap fixes.

## Before this phase starts

Only the owner can do these.

- **Phase 2's open issues.** Three tasks here build on them: `tui-repo-picker` on #143, `tui-group-rows` on #144, and `phase-3-acceptance` on #147. #143, #144 and #146 have pull requests open (#161, #160 and #162). #146 is labelled `needs-owner`: agent-loop asks there about a cancelled CI run. No task here needs #146, but Phase 2 can't finish without it.
- **Issue #132 ("Fixes #N" names the wrong issue): don't mark it `ready`.** The task `workflow-ticket-ref` builds it, and its pull request closes #132. It changes plan.md's example workflow (Configuration), so please accept decision 13 into plan.md.
- **Issue #131 (`spec`): rule on D4** (a session's ticket repo can differ from the repo it works in). All of US10 rests on it. If you reject it, `group-dispatch-core`, `tui-repo-picker` and `workflow-ticket-ref` change. Its other entries don't change this plan.
- **Follow-ups #153 and #157 (findings left open on the Codex driver and on the front state): mark them `ready`.** #153 first, since resume runs the Codex driver. The run that wrote this plan could not read the findings themselves, only the issues, so no task depends on them; add a dependency if one of them touches `ResumeCommand`.
- **Try resuming with a prompt by hand,** in a scratch folder: `claude --resume <id> "go on"` and `codex resume <id> "go on"`. Decision 1 relies on both. `claude --help` lists a prompt argument beside `--resume`; Codex could not be checked, since the Codex on the planning machine doesn't start. If one refuses the prompt, `resume-core` starts that agent without one, and the developer replies once it is up.
- **Unticked manual checks this phase relies on:**
  - `docs/release-check-phase-1.md`: none of its boxes is ticked. SC-006 (your checkout is untouched) and SC-007 (sessions outlive Focus) matter most here. If either fails, fix it before `workspace-remove` and `resume-core`.
  - `spikes/r1-permission-hold`, for both agents: a resumed session holds permission requests the same way. If it fails for Codex, the fix is Phase 2's (its decision 5), and nothing here changes.
  - `spikes/r2-ctrl-c-detach`, in both terminals: attaching to a resumed session works as for any other. A failure changes nothing here.
  - R3, R4 and R5 don't affect this phase.

## Approach

- **Resume first.** A crashed or restarted session is what the developer needs back most, and it depends on nothing. Both drivers already have `ResumeCommand`, the rules already read `KindResume`, and the start-up check already turns a pane lost in a restart into Stopped. What is missing is the command that ties them together, and its key.
- **The guards live in `internal/workspace`, below every caller.** `Remove` is a stub today. It checks for itself and never passes `--force` to git, so no caller can delete uncommitted work by leaving out a check. Core decides what to ask and when to stop the agent; the TUI only asks.
- **A group is a shared `group_id`, not a new table.** The column and `rules.GroupState` exist. Each session keeps its own state, worktree, branch and pull request, and everything that works on a session keeps working on it.
- **US6 is mostly built.** Its task adds the tests that prove it, and fixes the gaps found while planning (decision 18).
- **Test as plan.md, Testing strategy, says.** Removal is tested on real git repositories in temporary folders, so those tests run in `scripts/check.sh --unit`. Anything with tmux runs in CI.
- **Close with an acceptance task:** end-to-end tests of the "Done when", and `docs/release-check-phase-3.md` for the owner's Mac and real agents.

## Tasks

| Key | What | Depends on |
| --- | --- | --- |
| `resume-core` | Resume a Stopped or Failed session in its worktree, with an optional prompt, or start it again when there is no conversation to go back to | — |
| `tui-resume` | The resume key, its question and hints, and the messages that now point to it | resume-core |
| `workspace-remove` | Guarded removal of a worktree and its local branch in `internal/workspace` | — |
| `lifecycle-core` | Archive, bring back, remove and clean up in `internal/core` and the store | workspace-remove |
| `tui-lifecycle` | The keys and questions for those, the Archived page, and the offer when a session becomes Done | lifecycle-core |
| `workflow-ticket-ref` | #132: the prompt names the right ticket from another repo, and several pull requests don't close it early | — |
| `group-dispatch-core` | One dispatch into several repos, one session each, and what happens when some don't start | resume-core, workflow-ticket-ref |
| `tui-repo-picker` | Choose several repos in the dispatch picker | group-dispatch-core, #143 |
| `tui-group-rows` | A ticket group as one row in its group state, opened to its sessions; grouped sessions named by repo | #144 |
| `project-switching` | US6's tests, and the gaps in moving between projects | — |
| `phase-3-acceptance` | End-to-end tests for the "Done when", and the owner's release check | all of the above, #147 |

`resume-core`, `workspace-remove`, `workflow-ticket-ref` and `project-switching` can start at once.

## Decisions the source of truth leaves open

These are the planner's choices. **Please check 3, 4, 6, 12, 13 and 15 first.**

### Resume

1. **Resume takes an optional prompt.** An agent that crashed mid-turn comes back idle at its prompt, so the developer nearly always has something to tell it. The resume question has a text field: with text, the agent resumes on it as a prompt (a new prompt mark, Working at once); empty, it just comes back. The text goes on the agent's command line, not through a paste, which could arrive before the agent's screen is up.
2. **Resumed with no prompt, a session shows Blocked: unclear** (rule 11, since a resume starts the rules again and no event has come yet), with the hint "Resumed with its earlier conversation: tell it what to do next". No rule and no hook is added for it. When its pull request has merged, rule 3 would make it Done at once, so `Resume` refuses with `ErrMergedNeedsPrompt` and asks for a prompt (#180 F3).
3. **No conversation to go back to** (check first). Focus has none when it never learned the agent's session ID, or no hook event ever came from the agent, such as when it never started. Resume then says so and offers to start the agent again in the same worktree with the ticket's first prompt. It never does that without asking, since the agent may have worked without its hooks and would start over.

### Remove, clean up and archive

4. **A removal that would lose uncommitted work does nothing at all** (check first). FR-048 keeps the worktree; the session stays too, so its worktree is never left behind with nothing pointing to it. The message counts the files, and names archive as the way to put the session out of sight.
5. **What counts as uncommitted work:** staged, unstaged and untracked files, commits on no branch (a detached HEAD), and a merge, rebase, cherry-pick or bisect in progress. Files git ignores, such as `node_modules` or `.env`, don't block a removal, since nearly every worktree has some; the question says they go too. Stashes belong to the repository and survive.
6. **What counts as unpushed** (check first). A commit on the branch that is on no remote branch, not in the base branch, and not in the pull request's head once that pull request merged. So a squash-merged branch that GitHub deleted goes without a second question. When origin can't be reached, Focus asks. The question gives the number of commits, and a no keeps the branch while the worktree goes, so the commits stay in the repository.
7. **Clean up and remove are different.** Clean up works on a Done session: its worktree and local branch go, and the session stays in the list as Done (J5.6, FR-049). Remove works in any state: the worktree, the branch, and the session's row and history go, and an open ticket returns to the backlog. Both stop an agent that still runs, but only after the guard has passed, and check again once it has stopped.
8. **The offer never interrupts.** After `m` (mark done), Focus asks at once. A merge is noticed by polling, perhaps while the developer is typing, so then the status line says the session is Done and which key cleans it up, and the row's hints keep offering it. Declining stores nothing: the session stays Done, and the key still works. **Changed by #228** (`docs/work/228-fold-done-sessions-into-one-line.md`, D2 and D9)**:** a session that isn't selected when it becomes Done goes behind the Done line, which opens when the status line offers the cleanup. The message says that the key works on the session's row.
9. **Archiving a session whose agent runs asks first, then stops the agent.** An archived session is in no list and no count, so an agent left running there could wait on the developer unseen. A Done session stays Done; any other shows as Stopped on the Archived page.
10. **An archived session can be brought back** with the same key, on the Archived page. The spec has no such action, but without it one slip would lose sight of a session. There, peek, diff and remove work as well; resume, reply and attach need it back first. **Changed by #226** (`docs/work/226-split-the-project-view-into-running.md`)**:** the Archived page is the Archived tab, on `4`.
11. **Keys:** `u` resume, `c` clean up, `A` archive or bring back, `X` remove. The prototype used `R` for resume, but `R` already refreshes the backlog. All are actions in the registry, so Phase 4's keymap can move them.

### One ticket, several repositories

12. **When some sessions of a group don't start** (check first). The ones that started keep running. Each repo that failed gets a session too, shown as Failed with its error, so the group shows Failed (or Blocked) rather than looking complete, and resume tries that repo again, making its worktree if there is none. If nothing started and no worktree was made, nothing is stored and the ticket stays in the backlog, as for a single dispatch today.
13. **How pull requests name the ticket (#132)** (check first, with #132). One session's pull request says `Fixes #7`, or `Fixes acme/web#7` from another repo. In a group, every one says `Part of acme/web#7`, which closes nothing, because GitHub would otherwise close the ticket when the first pull request merges. The developer closes the ticket once all have merged, since Focus never writes to the tracker (FR-006); the group's panel says so when it is Done with its ticket open. The same form is used when the ticket already has an unarchived session in another repo. **Changed by #225** (`docs/work/225-hide-the-peek-panel-until-the-developer.md`, D3 and D4)**:** a line under the group's row says so, with the panel open or closed, and the panel no longer does.
14. **Agents in a group are told so.** Focus adds a short paragraph after the workflow's prompt: which repo this session works in, which others have sessions of their own, and how to name the ticket. It is added for custom workflows as well, whose "Fixes #…" would otherwise close the ticket.
15. **The grouped row** (check first). A group is one row, placed by its group state (FR-014), with a second line that gives each repo's own state. Enter opens it to show its sessions beneath it, and closes it again. Every session key works on those rows as usual. On the group's own row, the session keys say to open it first, rather than guess which session is meant. `b` and a notification click open the group and land on the session.
16. **A Stopped session keeps its group at Working.** FR-040 lists Blocked, Failed, Ready for review and Done, and "until then it is Working", so a group with one Stopped and one Done session shows Working though nothing runs. This plan follows the spec and shows each session's state on the second line. A Stopped group state would be a spec change; please say if you want it.
17. **What makes a group:** one dispatch into several repos. Dispatching a ticket again makes a session, or a group, of its own. An archived or removed session leaves its group, and a group with one session left shows as a plain row. Counts stay counts of sessions, not of groups (FR-015).

### Moving between projects

18. **Gaps to fix in US6.** The poller reads the config once, so a project added while Focus runs shows "Backlog loading" until a restart, against J0.5; it takes the new config instead. Sessions of a project renamed in or taken out of the config count in the status line but have no row; they get one, under "Not in the config". Going back to the Projects view selects the project the developer was in, also after a jump.

### While building

19. **Group rows (`tui-group-rows`).** These came up while building `internal/tui/ticket_group.go`.
    - **`h` (or the left arrow) closes a group from one of its sessions,** and selects the group's row. Enter on a session's row peeks, so without it the developer would have to go back up to the group's row first. It is the action `close-group`. **Changed by #228** (`docs/work/228-fold-done-sessions-into-one-line.md`, D4)**:** it closes the Done line too, from the line, a Done session or a closed Done group.
    - **The panel's pane lists the group's sessions even while the panel is closed.** Enter on that row opens the group, so there it can't open the panel. The row looks the same with the panel open or closed, so Esc there closes the panel and, in the same press, clears the filter or goes back. **Changed by #225** (`docs/work/225-hide-the-peek-panel-until-the-developer.md`)**:** the pane is hidden while the panel is closed, so it lists the group's sessions only while the panel is open, and Esc there closes only the panel, as on every other row.
    - **A session's row in an open group starts its ticket column with the repo,** as in `api #7 Add rate limits`. At 80 columns the repo column doesn't fit, and the rows would otherwise look the same.
    - **A Blocked group shows the reason of its longest-waiting Blocked session.** Its wait is the longest among its Blocked and Failed sessions, so it can be that of a failure.
    - **A session keeps its repo in messages and alerts after its group is down to one.** The alert knows only the session's group ID, and the ticket may still have other sessions.
    - **An alert's title** reads `<project> · #7 in acme/api · <ticket title>`. The Diff view's title names the repo as well.
    - **Dispatching a group's ticket again** starts the picker on the agent of its first session, in the config's repo order.

20. **Guarded removal (`workspace-remove`).** These came up while building `internal/workspace/remove.go` and `removecheck.go`.
    - **The calls are `CheckRemoval(w, mergedHead)` and `Remove(w, withBranch, opts)`.** `opts` carries the merged pull request's head and the commit the developer agreed to lose, which must be the branch's full commit ID. `Remove` also returns what it removed, since a branch can stay and other branches are named. plan.md's Interfaces still shows `Remove(w, withBranch) error`.
    - **A refusal does nothing at all,** also when only the branch is in doubt. The caller then asks, and calls again with the commit or without the branch. The refusals are `UncommittedError`, `UnpushedError` and `NotRemovableError`.
    - **A branch that another worktree has checked out stays, without an error.** The worktree goes, and the result says where the branch is in use. A worktree in the middle of rebasing or bisecting the branch counts too.
    - **Each remote that may hold the branch is asked which branches it has now** (`git ls-remote`): origin, the branch's upstream, and any remote it was seen on. Any other remote is asked too when its remote-tracking refs, of whatever name, hold commits of the session's branch that the first ones are not known to have. A remote-tracking ref whose branch is gone there doesn't count as pushed, whatever its name. One whose branch has moved there is fetched first when it holds commits of the session's branch that are nowhere else. All of it together takes `FetchTimeout`.
    - **A detached HEAD's commits that are on no local branch get the same questions,** also without `withBranch`, since they go with the worktree. Only a remote-tracking ref that its remote has just confirmed counts as holding them. When the remote can't be reached, the removal is refused, and the error says why: there is no yes for these commits, so the developer puts them on a branch or tries again later. Without `withBranch` and without such commits, no remote is asked.
    - **Can't tell is said even when the last fetch had everything,** and also when the merged head isn't in the repository. That can cost one question too many, never one too few.
    - **More that git's own guard misses is refused:** changes in files marked `assume-unchanged` or `skip-worktree`, and another worktree inside an ignored folder of this one, whose uncommitted work would go with it. A folder git can't read, untracked or ignored, is refused as well: git only warns about it, and would delete the rest before failing on it.
    - **A folder deleted by hand is finished off only while the worktrees folder itself is there,** since otherwise its disk may just not be mounted. Commits on a detached HEAD still block it, as git's entry is all that holds them.
    - **When git fails part-way through deleting the folder,** such as on a file it may not delete, git drops its entry all the same. The next `Remove` then refuses the leftover folder, and the developer deletes it by hand.

21. **The resume key (`tui-resume`).** These came up while building `internal/tui/resume.go`.
    - **While a resume runs, the panel says only "Resuming it…",** and a second `u` on that session starts nothing. What the panel had read of the old pane is dropped, with any read still under way, so the old agent's output never shows as the new one's.
    - **Attach is refused on a Failed session at once,** as on a Stopped one, and names `u`. Before, the key showed in the hints and the check then refused it, since the agent has ended.
    - **A question wider than the line loses its middle, not its end.** At 80 columns the start-over question would hide its `[y/N]` and the answer typed. This holds for every line typed in Insert mode.

22. **Archive, remove and clean up in core (`lifecycle-core`).** These came up while building `internal/core/lifecycle.go`.
    - **A branch name is used once, even after its branch is deleted.** A dispatch passes over every name that a session in the store has, or that a pull request Focus knows of was opened from. GitHub finds a pull request by its branch's name, so a new session under the name of a merged one would show Done as soon as it was idle. git alone doesn't remember such a name once a fetch has pruned it. A removed session that never had a pull request leaves its name free.
    - **Cleaning up marks the session done,** also when its merge had made it Done, so that no late event of the agent can turn a session with no worktree back into Working.
    - **An archived session whose pane is gone though it shows Working or Blocked** is marked stopped, since nothing would correct it later. Failed, Stopped, Done and Ready for review stay as they are when no agent runs.
    - **Remove and clean up also close the pane a dead agent left,** as nothing points to it afterwards. Archive leaves it, so its last output can still be read.
    - **A dispatch holds its session's lock until the agent has started,** so a session can't be archived or removed in between and then get an agent.
    - **A hook call whose session is removed while it runs** ends quietly with exit 0, as one for an unknown session does.

23. **Moving between projects (`project-switching`).** These came up while building decision 18.
    - **What counts as a changed project for polling** is its name, tracker or repos. A new agent, model or workflow starts no pass.
    - **A row under "Not in the config" has no backlog count,** since nothing refreshes that backlog any more. A project with only cached tickets, or only archived sessions, has no row. A project whose sessions are all Stopped or Done has one, with zeros.
    - **In such a project's view, `f` and `R` say why they do nothing,** and the hints leave them and `d` out. `d` on a finished session says why too, before it would ask to dispatch again.
    - **With every project taken out of the config,** one line says how to add one, in place of the example block, so the sessions that are left have room.

24. **A dispatch into several repos (`group-dispatch-core`).** These came up while building `internal/core/dispatch.go`.
    - **The repos start at the same time,** so each has the whole of the dispatch's time, and one that hangs only holds up the result. What happened is still recorded once the time is up, so a worktree always has its session. A repo that got no worktree is recorded as soon as any other has one, not when the last repo finishes.
    - **`Dispatch` returns an error when any repo didn't start,** naming each. `Dispatched.Repos` has every repo's session, warnings and error.
    - **Two chosen repos with the same name, such as `acme/web` and `other/web`, are refused** before anything is made: their worktrees would be the same folder.
    - **A session that never got a worktree has neither a path nor a branch.** That tells it from one whose worktree is gone. Without `StartOver`, `Resume` refuses it with `ErrNoConversation`, so `u` asks whether to make its worktree. When making it carried on past a problem, such as a base it couldn't fetch, `Resume` returns a `ResumeWarning` though the agent started, and the message area shows it as it does a dispatch's.

25. **The keys to archive, remove and clean up (`tui-lifecycle`).** These came up while building `internal/tui/lifecycle.go` and `merged.go`.
    - **`A` asks tmux whether the agent runs, not the session's state.** A session that is Done or Ready for review can still have a running agent, and only then is there something to ask about. `AgentRuns` in core says so.
    - **`c` works on the Archived page too,** as `X` does: neither needs the session back. The other session keys say that `A` brings it back first.
    - **Only the check is dropped when the developer moves on, never a command already confirmed.** A late check after `A`, `X` or `c` says that nothing was done and which key tries again; a late offer after `m` says nothing, since the hints keep offering.
    - **One thing at a time per session.** While a check, an archive, a removal, a cleanup or a resume of a session runs, these keys say so and start nothing.
    - **Enter alone on the branch question keeps the branch and removes the rest,** as n does. Only Esc calls it all off.
    - **A merge is announced whatever view shows,** with the project's name when it isn't the one shown. The message waits while text is typed or another message shows, and merges that come meanwhile share one. A session marked done, brought back, or with no worktree is not announced.
    - **At 80 columns the questions and messages keep what matters.** A removal or cleanup question that doesn't fit gives way to a shorter one, such as `Remove #42: worktree, branch? 12 ignored files go, agent stops. [y/N]`, with the agent last, where it is never cut. In the status line the session and the key come first: `#42 Done: c cleans up`, and `Kept #42: A archives it`. **Changed by #228** (`docs/work/228-fold-done-sessions-into-one-line.md`, D9)**:** the message says `c cleans up` only for the selected session, and otherwise `#42 Done: c on its row cleans up`.
    - **A click on the notification of an archived session** says that it is on its project's Archived page, and moves nothing.
    - **Archiving says that the worktree and branch stay only when the session has a worktree,** so not after a cleanup.
    - **When the last session in the list goes, the selection moves to the session before it,** not on to the backlog. **Changed by #226** (`docs/work/226-split-the-project-view-into-running.md`, D6)**:** the backlog is on a tab of its own, so with no session left nothing is selected and the panel closes. **Changed by #228** (`docs/work/228-fold-done-sessions-into-one-line.md`, D8)**:** with Done sessions behind their closed line, the selection moves to that line.

26. **Choosing several repos (`tui-repo-picker`).** These came up while building the picker in `internal/tui/dispatch.go`.
    - **`h` and `l` move the cursor, and only Space chooses.** Before, `l` on the Repo field changed the repo. Working in another repo now takes Space on it, then Space on the ticket's own to drop it.
    - **The repos stay on one line,** with `[x]` or `[ ]` before each. When they don't all fit, `…` stands for the ones out of sight; the footer names every chosen one, also when it is the only one chosen. In a project with one repo the footer reads as before.
    - **The ticket's row stays in the backlog, at its place, while several repos start,** although the store's backlog drops the ticket with its first session. Sessions that are already there show as well, so for a moment the ticket shows twice. A dispatch into one repo is as before.
    - **The limit is 2 minutes, and 30 seconds more for each further repo.** The repos start at the same time, so the extra is only for what they share: the disk and the network.
    - **When only some repos start, the message begins with those that didn't and the first error,** then says where it started: the status line cuts off the end of a long message.
    - **The message leaves out the group's row** when a repo has no session stored, such as when nothing started and the ticket is back in the backlog. **Changed by #226** (`docs/work/226-split-the-project-view-into-running.md`, D7)**:** the message says that the row is on Running, since the developer stays on Backlog and the row is no longer selected.

27. **The end-to-end tests (`phase-3-acceptance`).** These came up while building `test/e2e/projects_test.go`, `resume_test.go` and `lifecycle_test.go`.
    - **A merge in the tests is GitHub's squash merge with the branch deleted,** made in the test's bare remote, and its pull request then carries the branch's real head. That is the case decision 6 is about: the branch's commits are on no remote, and clean up must not ask about them.
    - **Killing the tmux server with Focus closed stands for a restart of the Mac.** The real restart is in the owner's release check.
    - **The archive test uses Codex,** since the fake Claude Code writes no transcript, so its sessions have no summary to show.

28. **Finish signals in the owner's first real run (2026-12-22).** A session whose pull request was open and finished showed Blocked: question.
    - **A background task's notification isn't a prompt.** Claude Code sends itself a `<task-notification>` through UserPromptSubmit. The driver maps it to `rules.KindTurnContinued`: Working, with the mark and the finish signal kept.
    - **"continue" after an interrupt keeps the old pushed head.** The agent had pushed and opened the pull request just before it was interrupted, so the new mark already held its last commit. The cost: a new request typed over an unfinished turn shows Ready for review if that turn had already opened the pull request.
    - **It holds only until the finish signal is given,** also in a turn a background task started. Codex's Interrupt checks for the signal, so with the pull request already open the session is Ready for review, and the next prompt is an ordinary follow-up.
    - **A resume starts again,** as spec.md's Session state rules say: after a stop, a crash or a quit, the open pull request needs new commits. Otherwise the agent's question after a resume could show as Ready for review.
    - **The idle notification doesn't replace the agent's question.** "Claude is waiting for your input" shows only when the turn ended without a reply.

## Left to later phases

Phase 4: the editor at a line (US7), outside sessions (US8), the help overlay and keymap file (US11), workflow starts (US14) and the Homebrew tap. Not in version 1: one session across several repos (spec.md, Must revisit), adding a repo to a group after its dispatch, and closing tickets from Focus.
