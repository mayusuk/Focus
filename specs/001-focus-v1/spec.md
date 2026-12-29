# Focus — Product Spec

Nov 6, 2026 · @Mayur

Focus is a keyboard-driven terminal app that keeps a developer's agent work (backlog, running sessions, diffs) in one place. This spec covers version 1: what it must do and why. How it is built belongs in the plan. Source brainstorm: [Pain points, use cases and MVP](brainstorm.md)

## Problem statement

A developer running several coding agents keeps switching between terminal tabs, the tracker and GitHub just to learn what needs them, and loses focus each time. Version 1 gives them one terminal app to pick a project, see its backlog and every agent's state, unblock or steer an agent, and read what it changed.

The goal: a full day of agent work without opening a browser tab or hunting for a terminal tab. Version 1 reaches it for the loop in SC-001; the pull request review and merge loop comes later, from a separate project.

| # | Pain point | Version 1 answer |
| --- | --- | --- |
| P1 | Switching tabs or opening the browser breaks focus | One app for backlog, sessions and diffs |
| P2 | I can't tell which session is doing what | A live state and summary per session |
| P3 | I have to poll agents for progress | States update without a refresh |
| P4 | Agents sit blocked on me without my noticing | Blocked sessions listed first, and a blocked count visible in every view |
| P5 | My backlog lives in a tracker, away from the work | The project's backlog, read from its tracker |
| P6 | Steering an agent means hunting for its tab | Peek, reply and attach from the Project view |
| P7 | Seeing what an agent changed means opening the repo or GitHub | A diff view for every session |
| P8 | Each agent has its own tool, so I stick to one | Claude Code and Codex side by side |
| P9 | Editing code means leaving for another editor | Open the file at the right line in the editor |

The other pain points from the brainstorm (P10 to P17) are out of scope for version 1.

## Actors

One person uses Focus; everything else it talks to is a system that person already uses.

| Actor | Kind | Role in version 1 |
| --- | --- | --- |
| Developer | Person, the only user | Picks projects and tickets, dispatches agents, answers and steers them, reviews their changes |
| Coding agent | External: Claude Code or Codex | Works one ticket in its own worktree, reports progress, and asks the developer questions or permissions |
| Tracker | External: GitHub Issues now, Jira later | Holds each project's backlog; Focus reaches it through a connector |
| Code host | External: GitHub | Holds branches and pull requests, with their checks and reviews |
| Editor | External: the developer's editor, Neovim by default | Opens a file at a line for hand edits |
| Workflow | Automated, configured by the developer per project | Decides what happens on dispatch and when an agent finishes, such as opening a pull request or updating the ticket. It may also start sessions on its own, within limits (FR-035). Focus itself never writes to the tracker |

## User journeys

Five journeys make up one loop: a ticket goes in, an agent works it, and the developer steps in only to unblock, steer or review. A one-time setup journey, J0, comes before them.

![Core loop: ticket to review](images/core-loop.png)

The developer acts at four points: dispatching, unblocking, steering and reviewing. Status updates on its own the rest of the time.

### J0 · Set up Focus

1. The developer installs Focus and opens it for the first time.
2. Focus checks for Claude Code, Codex, the GitHub CLI login and its other tools, and says what's missing and how to fix it.
3. Focus asks before adding its hooks to the global Claude Code and Codex settings. It adds them beside any existing hooks; if the developer declines, Focus says Blocked may show late or not at all.
4. Codex asks the developer once, in its /hooks screen, to trust Focus's hooks. Focus says how, and warns if a Codex session reports nothing through them.
5. With no projects yet, Focus shows how to add one to its configuration file and offers to open that file in the editor. Once saved, the project appears with its counts.
6. A project with an empty backlog says it is empty, not loading.

### J1 · Start the day

1. The developer opens Focus and sees every project with its working, blocked, ready for review and backlog counts.
2. They open a project. It opens on the Running tab, or on Backlog when nothing is in Running. In Running, blocked and failed sessions sit at the top, then ones ready for review, then working ones, then stopped ones, then Done ones. The Outside, Backlog and Archived tabs are one key away, and badges on Running and Outside show how many of their sessions need the developer.

### J2 · Dispatch a ticket

1. In the Backlog tab, the developer selects a ticket, reads its details if they need to, and dispatches it.
2. Focus offers the project's default agent, model and the ticket's own repository, and lets them add more of the project's repositories; the developer keeps the defaults or picks others.
3. Focus starts the agent in a new worktree with the ticket, and any note they typed, as its first prompt.
4. The session appears in the Running tab under Working, linked to its ticket and branch. The developer stays in Backlog, and Focus says the session started.

### J3 · Unblock an agent

1. A session starts waiting on the developer, and the blocked count rises in every view.
2. The developer jumps to it and peeks: the panel shows the exact question or permission.
3. They answer, approve or deny from the panel, and the session goes back to Working.
4. If the request offers choices beyond approve or deny, they attach and answer it there.

### J4 · Steer an agent

1. The developer attaches to a working session and talks to the agent in its own interface.
2. Two quick Ctrl-C presses, or the detach key, return them to Focus; the session keeps running.

### J5 · Review the work

1. The agent finishes, the project's workflow acts on it, such as by opening a pull request, and the session shows as Ready for review, with any pull request's status on its row.
2. The developer opens its diff: the worktree's changes, or the pull request's once one exists, switching between the two.
3. They open a file at a line in their editor to make a fix, and return to Focus when they quit.
4. If the work needs changes, they reply from the peek panel or attach, and the session goes back to Working.
5. If a pull request check fails, they send the failure to the agent, and the session goes back to Working.
6. Once its pull request merges, or the developer marks it done, the session shows as Done. Focus offers to clean up its worktree, and the session stays in the list until the developer archives or removes it.

## User stories

The Must stories make the smallest Focus worth using; Should and Could stories complete version 1. Each story can be built and tested on its own.

### US1 · Dispatch a ticket to an agent (Must)

**Why:** without it, Focus is only a viewer. **Independent test:** with one project and one ticket, dispatch it and see a working session in a new worktree.

1. **Given** an open ticket in the backlog, **when** the developer dispatches it, **then** an agent starts in a new worktree with the ticket as its first prompt.
2. **Given** a note typed at dispatch, **then** the agent's first prompt includes it after the ticket.
3. **Given** a ticket just dispatched, **then** it leaves the backlog list and count and shows under its session.
4. **Given** a session that is Stopped or Done, **then** its ticket still shows under it, not in the backlog.
5. **Given** a ticket whose session is Stopped or Done, **when** the developer dispatches it again from the session's row, **then** Focus warns and starts a second session in a new worktree.
6. **Given** a project with a default agent, **when** the developer dispatches without choosing, **then** that agent and model are used.
7. **Given** a ticket from one of the project's repositories, **when** the developer dispatches without choosing, **then** the session works in that repository.
8. **Given** a backlog, **when** the developer filters by label or assignee, **then** only matching tickets show.
9. **Given** a session just started, **then** its row shows the ticket, agent, model and branch.
10. **Given** a ticket in the backlog, **when** the developer opens it, **then** its details show at full width, and going back returns to the same row.
11. **Given** a ticket dispatched from the Backlog tab, **then** the developer stays in Backlog and Focus says the session started.

### US2 · See work in flight, blocked first (Must)

**Why:** knowing what needs you is the core pain (P2 to P4). **Independent test:** run two sessions, make one ask a question, and see it move to Blocked without a refresh.

1. **Given** running sessions, **when** one starts waiting on the developer, **then** it moves to the top as Blocked, with its question and how long it has waited.
2. **Given** running sessions, **when** one crashes, **then** it moves to the top as Failed with its last output, and the blocked count includes it.
3. **Given** an agent that ends its turn with a question and no finish signal, **then** its session shows as Blocked.
4. **Given** an agent that goes idle after its workflow's finish signal, such as opening a pull request, **then** its session shows as Ready for review.
5. **Given** a session that got a follow-up, **when** the agent ends its turn with a question and no new finish signal, **then** it shows as Blocked, even though its pull request is still open.
6. **Given** a session ready for review, **when** its pull request merges, **then** it shows as Done.
7. **Given** a session whose ticket closes without a merge, **then** it keeps its state and its row shows the ticket as closed.
8. **Given** any view, **when** any session is blocked, **then** the blocked count shows in the status line.
9. **Given** Focus was closed, **when** it reopens, **then** running sessions reappear with their current state.
10. **Given** a project with sessions in Running, **when** the developer opens it, **then** the Running tab shows; with none, the Backlog tab shows.
11. **Given** any tab of a project, **when** a session in Running or Outside becomes blocked or fails, **then** that tab's badge counts it.

### US3 · Unblock or steer an agent (Must)

**Why:** a fast answer keeps agents working. **Independent test:** answer a blocked session's question from the peek panel and see it resume.

1. **Given** a blocked session, **when** the developer peeks and replies, **then** the reply reaches the agent and the session returns to Working.
2. **Given** a session blocked on a permission prompt, **when** the developer approves or denies it from the peek panel, **then** the agent gets the answer and the session returns to Working.
3. **Given** a permission prompt the panel can't answer, **when** the developer peeks, **then** Focus says to attach. In version 1 the panel only approves or denies.
4. **Given** an attached session, **when** the developer presses Ctrl-C twice quickly, or the detach key, **then** they are back in Focus and the session keeps running.
5. **Given** an attached agent that is working, **when** the developer presses Ctrl-C once, **then** the agent is interrupted, not detached.
6. **Given** a running session, **when** the developer stops it, **then** the agent ends, the session shows as Stopped and its worktree stays.
7. **Given** a session with a ticket, **when** the developer presses the ticket key on its row or in its peek panel, **then** the ticket's details show, and going back returns to where they were.

### US4 · Review what a session changed (Must)

**Why:** checking an agent's work without leaving the terminal (P7). **Independent test:** open a finished session's diff and step through its hunks.

1. **Given** a working session, **when** the developer opens its diff, **then** they see its files and hunks so far.
2. **Given** a session with a pull request, **when** they open its diff, **then** they see the PR's diff and checks, labelled as the PR.
3. **Given** a project whose workflow opens no PRs, **when** a session finishes, **then** its worktree diff is still available.
4. **Given** a project whose workflow opens no PRs, **when** the agent gives the workflow's own finish signal, **then** the session shows as Ready for review.
5. **Given** a session ready for review, **when** the developer marks it done, **then** it shows as Done and Focus offers cleanup.
6. **Given** a session ready for review, **when** the developer replies with a change request, **then** the agent gets it and the session returns to Working.
7. **Given** a session whose pull request has a failing check, **when** the developer sends that check to the agent, **then** the agent gets the check's name and failure log and the session returns to Working.
8. **Given** a worktree with commits or changes not yet in its PR, **when** the developer opens the diff, **then** Focus flags that the worktree is ahead and lets them switch to the worktree diff.

### US5 · Pick Claude Code or Codex per ticket (Should)

**Why:** different tickets suit different agents (P8). **Independent test:** dispatch one ticket to each agent in one project and see both work end to end.

1. **Given** both agents installed, **when** the developer dispatches, **then** they can choose either agent and a model for it.
2. **Given** a Claude session and a Codex session, **then** status, peek, attach and diff work the same for both.
3. **Given** an agent that isn't installed or is logged out, **when** Focus starts or the developer dispatches, **then** Focus says so and won't dispatch to it.

### US6 · Move between projects (Should)

**Why:** the developer works in more than one project. **Independent test:** configure two projects and switch between them.

1. **Given** two configured projects, **when** Focus opens, **then** both are listed with their counts.
2. **Given** a blocked session in another project, **when** the developer is in a project, **then** the status line's blocked count still includes it.
3. **Given** a blocked session in another project, **when** the developer presses the jump key, **then** Focus opens that session with its peek panel open.

### US7 · Fix code in my editor (Could)

**Why:** a small fix after an agent finishes shouldn't need another app (P9). **Independent test:** from a hunk, open the file at that line, edit, quit, and see the diff update.

1. **Given** a hunk under the cursor, **when** the developer opens it, **then** their editor opens that file at that line.
2. **Given** the editor closes, **then** Focus returns to the same diff, refreshed.
3. **Given** a Working session, **when** the developer opens a file from its diff, **then** it opens read-only from the session's worktree.

### US8 · See sessions started elsewhere (Could)

**Why:** sessions you start in another terminal still need you (P2), though they are rare. **Independent test:** start Claude Code in a project's repository outside Focus and see it appear, marked as started outside Focus.

1. **Given** a Claude Code or Codex session started in another terminal, in a project's repository, **when** Focus is open, **then** it appears in that project, marked as started outside Focus.
2. **Given** a session with no ticket in one of a project's repositories, **then** it shows in that project's Outside tab with its state and summary.
3. **Given** an unlinked session, **when** the developer links it to a ticket, **then** it moves to the Running tab, under that ticket.
4. **Given** an outside session Focus can't attach to, **when** the developer tries, **then** Focus says where it runs.

### US9 · Get told when an agent needs me (Should)

**Why:** a blocked agent shouldn't wait because Focus was in the background (P4). **Independent test:** close Focus, make a session ask a question, and open it from the notification.

1. **Given** Focus is closed or not in front, **when** a session becomes blocked or fails, **then** a system notification names the session and its question or error.
2. **Given** that notification, **when** the developer chooses it, **then** Focus opens on that session with its peek panel open.
3. **Given** Focus's window is in front, **when** a session becomes blocked, **then** no notification is sent and the status line shows it.
4. **Given** the developer's editor is open from Focus, **when** a session becomes blocked, **then** a system notification names the session and its question.
5. **Given** three sessions that block within a few seconds, **then** one notification says three sessions need the developer.

### US10 · Work one ticket across repositories (Should)

**Why:** some changes span repos, such as an API and its caller. **Independent test:** dispatch one ticket to two repositories and see two grouped sessions.

1. **Given** a ticket, **when** the developer adds a second repository at dispatch, **then** Focus starts one session per repository, each in its own worktree, grouped under the ticket.
2. **Given** a group where one session is Blocked, **then** the group shows Blocked.
3. **Given** a group, **when** every session is ready for review, **then** the group shows Ready for review.

### US11 · Learn and change the keys (Could)

**Why:** an all-keys app hides features unless it shows them (SC-008). **Independent test:** open the help overlay, remap one key in the keymap file, and use it.

1. **Given** any view, **then** key hints for that view show, and one key opens a help overlay listing all its keys.
2. **Given** any list, **then** j, k, gg, G and / move and search, and : opens the command line.
3. **Given** the command line, **when** the developer types an action's name from the help overlay, **then** that action runs.
4. **Given** a reply, search or filter being typed, **then** keys type text until Esc returns to Normal mode.
5. **Given** a keymap file that remaps a key, **when** Focus starts, **then** the new key works and the hints show it.

### US12 · Get started on a new Mac (Must)

**Why:** hooks need the developer's consent, and a first run that fails silently loses them (SC-008). **Independent test:** on a fresh Mac, install Focus, accept the hooks, add one project and see its backlog.

1. **Given** a missing tool or login, **when** Focus opens, **then** it names what's missing and how to fix it.
2. **Given** a first run, **when** Focus wants to add hooks, **then** it asks first, keeps existing hooks, and offers a way to remove its own.
3. **Given** no configured projects, **when** Focus opens, **then** it shows how to add one instead of a blank view.
4. **Given** no configured projects, **when** the developer takes that offer, **then** the configuration file opens in their editor, and the project shows once they save and quit.

### US13 · Resume and clean up sessions (Should)

**Why:** crashed sessions need a way back, and finished ones shouldn't leave worktrees piling up. **Independent test:** crash a session and resume it, then finish one and remove it.

1. **Given** a Failed or Stopped session, **when** the developer resumes it, **then** the agent restarts in the same worktree with its earlier conversation, and the state rules apply again.
2. **Given** a session, **when** the developer archives it, **then** it leaves the project's lists and counts and its worktree stays; its ticket, if still open, returns to the backlog.
3. **Given** a worktree with uncommitted changes, **when** the developer removes its session, **then** Focus keeps the worktree and says why.
4. **Given** a session that just became Done, **then** Focus offers to remove its worktree and local branch.
5. **Given** a Done session, **when** the developer declines cleanup, **then** it stays in the project's list as Done until they archive or remove it.
6. **Given** an archived session, **then** it shows in the project's Archived tab with its state and summary.

### US14 · Let a workflow start sessions (Could)

**Why:** a workflow can keep agents busy on the developer's own tickets without a dispatch for each. **Independent test:** with Focus open and a limit of one, let a workflow take a ticket you created, and see it start no second session until the first finishes.

1. **Given** a session the project's workflow started, **then** it looks and behaves like a dispatched one.
2. **Given** a ticket someone else created, **then** the workflow never starts a session for it on its own.
3. **Given** Focus is closed, **then** no workflow starts a session.
4. **Given** a workflow whose sessions reach its limit, **then** it starts no more until one of them finishes or ends.

## Functional requirements

Each requirement is testable and says what, not how.

| ID | Area | Requirement |
| --- | --- | --- |
| FR-001 | Projects | Focus MUST list the developer's projects from a configuration they edit, each naming its repositories and their base branches, tracker connector, default agent and model, and workflow, with the most sessions that workflow may start at once. |
| FR-002 | Projects | Focus MUST show each project's counts of working, blocked, ready for review and backlog items. |
| FR-003 | Backlog | Focus MUST show a project's open tickets, read through its tracker connector, in the tracker's order, from all of the project's repositories, each marked with its repository. All of a project's repositories share its one tracker. With GitHub Issues, the order comes from the project's Projects board, or newest first when it has none. A ticket with a session that hasn't been archived or removed MUST show under that session instead, and MUST NOT count toward the backlog. |
| FR-004 | Backlog | Focus MUST let the developer filter the backlog by label and assignee. |
| FR-005 | Backlog | Focus MUST support GitHub Issues in version 1, through a connector design that lets other trackers, Jira first, be added without changing the rest of Focus. |
| FR-006 | Backlog | Focus MUST NOT change tickets in the tracker; it only reads them. Ticket updates come from the developer's workflow, such as the agent's own instructions or the repository's automation. |
| FR-007 | Dispatch | Focus MUST let the developer dispatch a selected ticket to an agent, defaulting to the project's agent and model and letting them pick others. The repository MUST default to the ticket's own, and the developer MAY add others. Focus MUST also let the developer dispatch a ticket again from its session's row; it warns, then starts a second session in a new worktree. |
| FR-008 | Dispatch | Focus MUST start every session in its own new git worktree, never in the developer's checkout. The worktree MUST start from its repository's base branch, main by default and set per repository in the configuration. Its branch MUST be named pr-#\<issue number> by default. If that branch already exists, Focus MUST add a suffix, such as pr-#42-2, rather than reuse it. |
| FR-009 | Dispatch | Focus MUST give the agent the ticket's title and body, plus its comments, as its first prompt or context, shaped by the project's workflow. The developer MAY add a note at dispatch, which Focus adds to that first prompt. |
| FR-010 | Dispatch | Focus MUST link each session to its ticket and branch, and to its pull request once one exists. |
| FR-011 | Sessions | Focus MUST show every session in a project: ones Focus started, ones the project's workflow started on its own, and Claude Code or Codex sessions started outside Focus, even with no ticket. Each shows its ticket (if any), repository, agent, model, branch, state, one-line summary, origin (Focus, workflow or outside), wait time while Blocked, and pull request state once one exists. This is the one definition of a session row; other sections refer to it. |
| FR-012 | Sessions | Each session MUST be in one state: Working, Blocked, Ready for review, Done, Failed or Stopped. Blocked means the agent is waiting on the developer: a permission prompt is pending, or it is idle with no finish signal. That covers a question asked in its reply and an error only they can clear. When Focus can't tell why an agent stopped, the session is Blocked. Ready for review means the agent is idle after its workflow's finish signal, a pull request opened by default. Done means the agent is idle and its pull request has merged, or the developer has marked it done. A closed ticket shows on its row but doesn't make it Done. A ticket marked blocked in the tracker doesn't count. Session state rules, below, lists every rule in order. |
| FR-013 | Sessions | Focus MUST update states without the developer refreshing. |
| FR-014 | Sessions | In the Running and Outside tabs (FR-051), Focus MUST list blocked and failed sessions first, with the question, permission or error each waits on and how long it has waited. Sessions ready for review MUST come next, then working ones, then stopped ones, then Done ones. A ticket group shows as one row, placed by its group state (FR-040). The Archived tab lists the latest archived first. |
| FR-015 | Sessions | Focus MUST show the counts of blocked sessions and of sessions ready for review, across all projects, in every view, including while attached. Every blocked count, here and in FR-002, includes failed sessions and shows how many, such as 'Blocked 3 (1 failed)'. |
| FR-016 | Sessions | Sessions MUST keep running when Focus closes, and reappear with their state when it reopens. |
| FR-017 | Steering | Focus MUST let the developer peek at a session's latest output or pending question, and reply, without attaching. The panel MUST also approve or deny a permission prompt; a prompt with other choices sends the developer to attach. |
| FR-018 | Steering | Focus MUST let the developer attach to a session in the agent's own interface. Attaching MUST happen in place, in the same terminal window, never in a new tab or window. |
| FR-019 | Steering | While attached, Ctrl-C MUST still interrupt the agent, and a second Ctrl-C within a short window, or a dedicated detach key, MUST return to Focus with the session left running. |
| FR-020 | Steering | Focus MUST let the developer stop a session. |
| FR-021 | Diff and PR | Focus MUST show a session's own changes as a file list and hunks, while it works and after it finishes, even if the base branch has moved on. |
| FR-022 | Diff and PR | Once a session's pull request exists, Focus MUST show the PR's diff and check status in the same viewer, labelled as the PR, with its review status. The developer MUST be able to switch between the PR and worktree diffs, and Focus MUST flag when the worktree is ahead of the PR. |
| FR-023 | Diff and PR | Focus MUST work the same whether or not the project's workflow opens pull requests. A workflow that opens none MUST name its own finish signal, such as pushing the session's branch. |
| FR-024 | Editor | Focus MUST open the file under the cursor at its line in the developer's editor, and return to the same place when the editor exits. The file MUST open from the session's worktree. While the session is Working it MUST open read-only, so the developer's edits can't race the agent's. |
| FR-025 | Keys | Every action MUST be reachable from the keyboard; the mouse MAY select rows, switch panes and scroll. |
| FR-026 | Keys | Focus MUST have Normal and Insert modes, vim motions (`j` `k` `gg` `G` `/`) and a `:` command line that runs any action by its name in the help overlay. Insert mode applies only while the developer types text, such as a reply, a search, a filter or a command; Esc returns to Normal mode. |
| FR-027 | Keys | Each view MUST use a fixed pane layout; Tab and Shift-Tab MUST move between a pane's pages, and one key MUST zoom a pane. |
| FR-028 | Keys | Focus MUST show key hints for the current view and a help overlay listing all its keys. |
| FR-029 | Keys | Every key MUST be remappable in a keymap file. |
| FR-030 | Agents | Focus MUST support Claude Code and Codex in version 1, using the developer's own logins and subscriptions. |
| FR-031 | Agents | Focus MUST NOT call model APIs itself; agents choose and call their models. |
| FR-032 | Agents | Focus MUST tell the developer which agents are missing or logged out, at startup and when dispatching. |
| FR-033 | Platform | Version 1 MUST run on macOS in iTerm2 and Terminal.app, and MUST NOT need the developer to learn tmux. Running Focus inside the developer's own tmux is not supported in version 1. Only one Focus may be open at a time; opening a second one says Focus is already open. |
| FR-034 | Platform | Focus MUST record where each session runs (this machine in version 1), so other machines and cloud agents can be added later. |
| FR-035 | Sessions | A project's workflow MAY start sessions on its own, such as taking the next ticket; those sessions MUST look and behave like dispatched ones. A workflow MUST only take tickets the developer created. It MAY start sessions only while Focus is open, and never more at once than its own limit, one by default. |
| FR-036 | Sessions | Sessions started outside Focus MUST show their state and summary, in their project's Outside tab while they have no ticket and in its Running tab once linked to one (FR-037). Those in no configured project show under Other sessions in the Projects view. Where Focus can't attach to one, it MUST say where the session runs. |
| FR-037 | Sessions | Focus MUST let the developer link an unlinked session to a ticket. |
| FR-038 | Steering | In every view, one key MUST jump to the next blocked or failed session, in any project, with its peek panel open. While attached, keys go to the agent, so the developer detaches first. From a session's row, peek, attach and diff MUST take one key each. |
| FR-039 | Sessions | When a session becomes blocked or fails, Focus MUST send a system notification (Notification Center on macOS) naming the session and its question or error, even when Focus isn't open; choosing it MUST open that session in Focus. If Focus isn't running, choosing it MUST open Focus in the developer's main terminal, iTerm2 by default. Focus MUST NOT notify while its window is in front, since the status line already shows the count. While the developer's editor is open from Focus (FR-024), Focus counts as not in front, since its status line is hidden. Sessions that block within a few seconds of each other MUST share one notification that says how many. Focus MUST NOT bypass the system's Do Not Disturb or Focus settings. |
| FR-040 | Dispatch | When the developer picks several of a project's repositories for a ticket, Focus MUST start one session per repository, each with its own worktree, and group those sessions under the ticket. The group MUST show Blocked if any session is Blocked, or Failed if any has failed. Otherwise it is Ready for review once every session is ready or Done, and Done once all are Done; until then it is Working. Each session keeps its own state inside the group. |
| FR-041 | Steering | Focus MUST let the developer send a follow-up prompt to a session that is Ready for review, from the peek panel or by attaching; the session then returns to Working. |
| FR-042 | Diff and PR | Focus MUST let the developer send a failing pull request check, with its name and failure log, to the session's agent as a prompt. |
| FR-043 | Setup | On first run and on request, Focus MUST check its required tools and logins and say what's missing and how to fix it. |
| FR-044 | Setup | Focus MUST ask before changing the developer's global agent settings, MUST add its hooks beside existing ones rather than replace them, and MUST offer a way to remove them. |
| FR-045 | Setup | With no projects, no backlog tickets or no sessions, Focus MUST say so and what to do next, never show a blank view. With no projects, it MUST offer to open its configuration file in the developer's editor. |
| FR-046 | Sessions | Focus MUST let the developer resume a Stopped or Failed session in its own worktree, keeping the agent's earlier conversation where the agent supports it. |
| FR-047 | Sessions | Focus MUST let the developer archive a session: it leaves the project's lists and counts, stays findable in the project's Archived tab, and keeps its worktree. |
| FR-048 | Sessions | Focus MUST let the developer remove a session, deleting its worktree and local branch. It MUST NOT delete a worktree with uncommitted changes, and MUST ask before deleting a branch with unpushed commits. |
| FR-049 | Sessions | When a session becomes Done, Focus MUST offer to remove its worktree and local branch, under the same guard as FR-048. Until the developer archives or removes it, a Done session MUST stay in the project's list, after stopped sessions (FR-014). Done sessions fold into one line with their count, which the developer can open. |
| FR-050 | Sessions | Focus MUST let the developer mark a session done. It then shows as Done, and FR-049's cleanup offer follows. |
| FR-051 | Sessions | The Project view MUST have four tabs, in this order: Running, Outside, Backlog and Archived. Running holds every unarchived session that Focus or a workflow started, whatever its state, and outside sessions linked to a ticket. Outside holds the project's outside sessions with no ticket. Each tab MUST be reachable with one key of its own as well as Tab and Shift-Tab (FR-027). Running and Outside MUST each show how many of their sessions are blocked or failed in a badge, which includes failed ones as every blocked count does (FR-015); Archived shows none, since an archived session leaves the counts (FR-047). A project opened from the Projects view MUST show Running, or Backlog when Running is empty, unless the jump key (FR-038) or a notification (FR-039) opens a session. After a dispatch from Backlog, the developer MUST stay in Backlog. |
| FR-052 | Backlog | Focus MUST let the developer read a ticket's details, read-only and at full width: its title, description, repository, labels, author, assignees and age. Where Focus no longer has some of these for a session's ticket, it MUST say so. They open from the ticket's row in Backlog, and with one key from the row or peek panel of a session that has a ticket. Going back MUST return to the same place. Version 1 doesn't show comments there, and says that the agent gets them at dispatch (FR-009). |

### Session state rules

Focus checks these rules in order, and the first that matches sets the session's state. A Blocked row also shows its reason.

| # | When | State shown |
| --- | --- | --- |
| 1 | The developer stopped it from Focus | Stopped |
| 2 | The developer marked it done | Done |
| 3 | Its pull request merged, and the agent isn't mid-turn | Done |
| 4 | The agent exited with an error or crashed | Failed, with its last output and a way to resume |
| 5 | A permission prompt is waiting | Blocked: permission |
| 6 | The agent hit a usage limit or its login expired | Blocked: limit or login |
| 7 | The agent is mid-turn, producing output or running tools | Working |
| 8 | The agent finished its turn, or ended cleanly, after its workflow's finish signal (a pull request opened by default) | Ready for review |
| 9 | The agent ended without an error and with no finish signal, such as after a restart | Stopped, with a way to resume |
| 10 | The agent finished its turn with no finish signal, such as after asking a question | Blocked: question |
| 11 | Focus can't tell what the agent is doing | Blocked: unclear |

Resuming a Stopped or Failed session, or sending a follow-up, starts the rules again. Only a finish signal given since the latest prompt counts. After a follow-up, the workflow's finish signal must come again: by default, new commits pushed to the open pull request; for a workflow that opens no PRs, its own signal (FR-023). One exception: a prompt that follows a turn cut short before its finish signal, by an interrupt or a usage limit, or typed over it, carries that turn on, so commits the agent pushed in it count. There is no Unknown state: rule 11 covers it.

### What works per session origin

Version 1 covers sessions on this Mac only; other machines and cloud agents come later. What Focus can do with a session depends on who started it.

| Action | Started by Focus or a workflow | Started outside Focus, in another terminal |
| --- | --- | --- |
| Status and summary | Yes | Yes |
| Notifications | Yes | Yes |
| Peek | Yes | Latest output only |
| Reply, approve or deny | Yes | No; Focus says which terminal it runs in |
| Attach | Yes | No; Focus says which terminal it runs in |
| Diff | Yes | Yes in its own worktree; in your checkout, it also shows your own changes |

### Views

Version 1 has five views, and 'every view' in this spec means all five. The status line, with its counts (FR-015), shows in each of them and while attached.

| View | What it shows |
| --- | --- |
| Projects | Every project with its counts, and Other sessions: outside sessions in repositories that aren't a configured project. On first run, what's missing and what to do next |
| Project | One project in four tabs: Running, Outside, Backlog and Archived (FR-051), with the sessions in Running and Outside in state order (FR-014). A ticket's details open in this view, at full width (FR-052) |
| Peek panel | Beside the Project view, hidden until the developer opens it: a session's latest output, or the question or permission it waits on, with reply, approve and deny |
| Diff | A session's worktree or pull request diff, with its files, hunks and checks |
| Help | Every key of the view it was opened from |

## Key entities

A session is the centre of the model: it ties one ticket to one agent, one worktree and, later, one pull request. Sessions started outside Focus are rare, so they are a separate entity with fewer guarantees.

| Entity | What it is | Key attributes | Relates to |
| --- | --- | --- | --- |
| Project | One or more git repositories the developer works on together | Name, repositories, tracker connector, default agent and model, workflow | Has tickets and sessions |
| Ticket | A backlog item from the tracker | ID, title, body, comments, author, labels, assignee, tracker state | Worked by zero or more sessions |
| Session | One agent run on one ticket, started by Focus or a workflow | Agent, model, repository, origin (Focus or workflow), state, summary, what it waits on, start time, where it runs | Belongs to a project; works one ticket in one repository; has one worktree; may have one pull request; may belong to a ticket group |
| Outside session | A Claude Code or Codex run on this Mac that Focus found but didn't start; rare | Agent, folder, terminal it runs in, state, summary | Shows in a project when its folder is one of the project's repositories; may be linked to one ticket (FR-037); has no worktree of Focus's own |
| Ticket group | The sessions one ticket started across several repositories (FR-040) | Ticket, group state | Holds one session per repository |
| Agent | A coding agent the developer has installed | Name (Claude Code or Codex), available models, logged in or not | Runs sessions |
| Worktree | A separate checkout for one session | Path, branch, base branch | Belongs to one session |
| Pull request | The code host's review of a session's branch | Number, state, checks, review status | Comes from one session's branch |
| Workflow | The developer's instructions for agent work on a project; it, not Focus, opens PRs and updates tickets | Name, first-prompt template or skill, what the agent does when it finishes, how many sessions it may start at once, and its finish signal (a pull request opened by default) | Belongs to a project |
| Tracker connector | How Focus reaches a tracker | Kind (GitHub Issues; Jira later), credentials | Belongs to a project |

## Edge cases

| Situation | What Focus does |
| --- | --- |
| An agent process crashes | Shows the session as Failed with its last output, and offers to resume it |
| The machine sleeps or restarts | Reconnects to surviving sessions on open; shows the rest as Stopped, with a way to resume |
| The tracker is unreachable or its login expired | Shows the last backlog it fetched, marked stale, with the error; sessions keep working |
| A ticket is closed or edited while an agent works on it | The session keeps going; its row shows the ticket's new state |
| A ticket that already has a session is dispatched again, from its session's row | Warns, then lets the developer start a second session |
| A session is stopped or removed while its worktree has uncommitted changes | Keeps the worktree and says so; never deletes uncommitted work |
| An agent isn't installed or isn't logged in | Says so at startup and in the dispatch picker, and won't dispatch to it |
| A permission prompt offers choices beyond approve or deny | Says to attach, and attaches on one key |
| The base branch moves on while a session works | The diff still shows only the session's own changes |
| A diff is very large | Shows the file list first and loads hunks as the developer opens them |
| The network drops | Local sessions continue; tracker and pull request details are marked stale |
| An outside session runs in a repository that isn't a configured project | Lists it under Other sessions in the Projects view |
| An outside session lives in another terminal window | Shows its state and summary, and says where it runs instead of attaching |
| An outside session works in the developer's own checkout | Shows it with a warning that it isn't isolated; Focus never moves it |
| Focus is started inside the developer's own tmux | Says this isn't supported in version 1 |
| Focus is opened while another Focus is open | Says Focus is already open |
| macOS Do Not Disturb or a Focus mode is on | Notifications wait in Notification Center; the blocked count in Focus stays current |

## Success criteria

Version 1 is done when all of these hold.

| ID | Outcome |
| --- | --- |
| SC-001 | The developer can dispatch a ticket, unblock its agent and read its diff without opening a browser or another terminal tab. |
| SC-002 | A session that starts waiting on the developer shows as Blocked, and one that crashes shows as Failed, within 10 seconds. |
| SC-003 | From any view, one key takes the developer to the next blocked or failed session, in any project, with its question or error open, ready for their answer. This applies to sessions Focus or a workflow started. |
| SC-004 | Every version 1 action can be done without the mouse. |
| SC-005 | Dispatch, status, peek, attach and diff work the same with Claude Code and with Codex, for sessions Focus or a workflow started. |
| SC-006 | No session that Focus or a workflow starts ever writes to the developer's own checkout. |
| SC-007 | Closing Focus never stops a running session. |
| SC-008 | A first-time user who knows vim, with one project configured, can dispatch and unblock an agent using only the on-screen key hints. |

## Out of scope for version 1

These stay in the brainstorm's Future improvements; the design must not rule them out.

- Agents on other machines, and cloud agents
- Pull request lists across projects, and writing review comments inside Focus, and merging; a separate project will add this review loop
- A ranked inbox, deep mode and held notifications
- One-key capture of findings, the lessons ledger, and the research and spec lanes
- Trackers other than GitHub Issues, more than one tracker per project
- An embedded editor pane, Neovim-style free splits, and Visual or Ask modes
- Linux and Windows builds
- A plan workflow that turns a spec into issues and work, including tasks that have no ticket yet

### Must revisit

- **One session across several repositories, with a worktree in each.** It will be needed for changes that span repos, such as an API and its caller. To think through: how each agent works in several folders, how the related PRs get reviewed and merged together, and how Focus shows one change spread over repos.
- **More answers from the peek panel.** Version 1 approves or denies only. Prompts with other choices, such as 'always allow' or picking from a list, need attach until this is revisited.

## Assumptions and constraints

- One developer, on their own Mac; no accounts, server or team features.
- Each project is one or more git repositories, hosted on GitHub.
- The developer has Claude Code, Codex or both installed and logged in, on their own subscriptions.
- iTerm2 is the main terminal, and version 1 also supports Terminal.app.
- The developer doesn't use tmux and must never need to learn it.
- Agents always work in their own worktree.
- macOS ships first; every choice must keep Linux and Windows possible.

## Clarifications

### Session 2026-11-04, from the brainstorm

- Q: Which tracker? → A: A connector design; GitHub Issues first, Jira later.
- Q: Which terminal? → A: iTerm2. tmux isn't used today; fine if hidden.
- Q: Worktree or checkout? → A: Always a worktree.
- Q: Do agents open pull requests? → A: The project's configurable workflow decides.
- Q: Remote agents? → A: Other machines and cloud agents, both later.
- Q: Key back to Focus? → A: Revised: Ctrl-C twice within a short window, or the detach key; one Ctrl-C still interrupts.
- Q: Blocked count while attached? → A: Visible in every view.
- Q: Modes? → A: Normal and Insert only; Tab moves between a pane's pages.
- Q: Layouts? → A: Fixed per view; free splits later.
- Q: Mouse? → A: A fallback; keys stay primary.
- Q: Key mappings? → A: Configurable.
- Q: Other systems? → A: macOS first; choices must keep Linux and Windows open.

### Session 2026-11-05

- Q: Which sessions does Focus show and manage? → A: All of them: ones Focus starts, ones a workflow starts on its own, and Claude Code or Codex sessions started outside Focus, even with no ticket.
- Q: What counts as Blocked? → A: Revised: only an agent waiting on the developer: a question, a permission prompt, a usage limit or expired login, or an error only they can clear. When Focus can't tell what an agent is doing, it shows Blocked too.
- Q: Which ticket changes may Focus make? → A: None. Focus only reads the tracker; the workflow behind the work updates tickets.
- Q: Is a project one repository? → A: Revised: a project can span several repositories.
- Q: Success targets? → A: Blocked can show more slowly (within 10 seconds); keys to reach a session must be as few as possible, so one key jumps to the next blocked session. Revised: the jump reaches blocked or failed sessions in all projects, and peek, attach and diff take one key from a session's row.
- Q: How does Focus alert you when you're elsewhere? → A: A system notification naming the session and its question; clicking it opens that session in Focus.
- Q: A ticket that spans repos? → A: One session per repository in version 1, grouped under the ticket. One session across repos is a must-revisit.
- Q: Detaching, given Focus can't see the agent's prompt? → A: Two Ctrl-C presses within a short window, plus a dedicated detach key as a backup (from the technical plan).
- Q: How does Focus tell a question from finished work? → A: By what the agent is doing. Idle with no finish signal is Blocked; idle after the workflow's finish signal is Ready for review; a merged PR is Done. Revised: a closed ticket only shows on the row; the developer can mark the session done.
- Q: What can the peek panel answer? → A: A typed reply, or approve or deny on a permission prompt. Other choices need attach in version 1; revisit when more actions are supported.
- Q: Does a dispatched ticket stay in the backlog? → A: No. Revised: until its session is archived or removed, it shows under that session and leaves the backlog count.
- Q: Do several repositories mean several trackers? → A: No. A project's repositories share one tracker; with GitHub Issues, its Projects board sets the order.
- Q: How are session branches named? → A: pr-#\<issue number>, with a suffix if the branch already exists.
- Q: Which base branch does a session start from? → A: The repository's base branch, main by default, configurable per repository (e.g. master).
- Q: Which tickets may a workflow start on its own? → A: Only ones the developer created. Ticket comments go into the agent's prompt or context.

### Session 2026-11-06

- Q: How is each state decided, and is a usage limit Blocked or Failed? → A: By the ordered rules in Session state rules; a usage limit or expired login is Blocked, and there is no Unknown state.
- Q: How does a session end? → A: The developer resumes, archives or removes it. Removing never deletes uncommitted work, and a Done session offers cleanup.
- Q: Local or remote sessions? → A: Local only in version 1, on this Mac. Other machines and cloud agents come later.
- Q: Terminals, tmux and windows? → A: iTerm2 and Terminal.app. Focus inside your own tmux isn't supported in version 1. One Focus at a time, and attach opens in place.
- Q: How do notifications behave? → A: None while Focus is in front; several blocks at once share one; a click opens Focus in iTerm2 if it isn't running; Do Not Disturb is respected.
- Q: Does a failed session need the developer? → A: Yes. It sits at the top with blocked ones, counts in the blocked count, notifies, and the jump key reaches it.
- Q: How does a session finish without a pull request? → A: Its workflow names its own finish signal. Any session reaches Done when its PR merges or the developer marks it done.
- Q: When may a workflow start sessions on its own? → A: Only while Focus is open, only on tickets the developer created, and never more at once than the workflow's own limit, one by default.
- Q: How much does version 1 do for outside sessions? → A: They're rare, so they get their own entity, a Could story (US8), and only what What works per session origin lists.
- Q: Does an earlier finish signal still count after a follow-up? → A: No. Only a signal since the latest prompt counts; it must come again: by default, new commits pushed to the open PR, or a no-PR workflow's own signal.
- Q: Does Focus notify while its editor is open? → A: Yes. The editor opened from Focus counts as not in front, since the status line is hidden.

### Session 2026-11-14, from the technical plan

- Q: Does a merged PR show as Done while Focus is closed? → A: No daemon runs in version 1, so a merged PR is noticed when Focus next opens.
- Q: Do Focus's hooks need a setup step in Codex? → A: Yes. Codex asks once, in its /hooks screen, to trust them (J0).
- Q: Which Codex versions? → A: 0.124 or later, which has stable hooks; Focus refuses older versions with a message.
- Q: Which finish signals can a workflow name? → A: A pull request opened (the default), the branch pushed, or the agent running a Focus command as its last step. A commit doesn't count, since agents commit mid-task.
- Q: Do outside Codex sessions show Blocked? → A: Yes. Codex now reports permission prompts through the same hooks, so What works per session origin no longer has a Codex caveat.

### Session 2026-12-29, from the UI review

- Q: One list, or separate lanes for running work, outside sessions and the backlog? → A: Tabs in the Project view: Running, Outside, Backlog and Archived. This replaces the single list with sessions above the backlog.
- Q: How does a tab that isn't showing say it needs the developer? → A: A badge with its count of blocked and failed sessions. The jump key still reaches them from anywhere.
- Q: What does Running hold? → A: Every session Focus or a workflow started, until it is archived or removed, and outside sessions once linked to a ticket. Done sessions fold into one line.
- Q: Which tab opens first, and where does a dispatch leave the developer? → A: Running, or Backlog when Running is empty. A dispatch stays in Backlog.
- Q: Is the peek panel always visible? → A: No, it opens on demand, so the list has the full width.
- Q: How does the developer read a ticket? → A: At full width, from the backlog or from its session, without comments for now. Peek still opens on the agent, since checking the agent matters more at that moment.

### Open questions, all resolved on 2026-11-05

- [x] Who starts sessions: only Focus, the workflow on its own, or also sessions started outside Focus? (FR-011)
- [x] What counts as Blocked: an agent waiting on you, a ticket blocked in the tracker, or both? (FR-012)
- [x] Which ticket changes can a workflow make in version 1? (FR-006)
- [x] Is a project always exactly one repository?
- [x] Are the proposed targets in SC-002 and SC-003 right?
