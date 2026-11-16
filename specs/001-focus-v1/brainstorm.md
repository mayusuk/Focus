# Focus — Pain Points, Use Cases and MVP

Nov 4, 2026 · @Mayur

## Summary

Focus is a terminal app that keeps agent work in one place, so checking on agents, tickets and code stops costing you your focus. It ships on macOS first, and every design choice keeps Linux and Windows open (D6). Version 1 is small: pick a project, see its backlog and the work in flight, jump into any agent session to steer or unblock it, and read what it changed.

It drives both Claude Code and Codex, and uses vim keys from day one so it can grow into an AI-first editor. Everything else from our brainstorm is parked under Future improvements.

What already exists, and what Focus can plug in: [Market research](market-research.md)

## Pain points

You've raised 15 pain points, and version 1 takes on the 9 about tracking, steering and checking agent work. P16 and P17 came from the research rather than from you, so keep or cut them.

| \#  | Pain point                                                    | When it bites                                     | Scope     | Covered by                                 |
|-----|---------------------------------------------------------------|---------------------------------------------------|-----------|--------------------------------------------|
| P1  | Switching tabs or opening the browser breaks my focus         | Checking on an agent, a ticket or a PR            | Version 1 | The whole app                              |
| P2  | I can't tell which session is doing what                      | Running several Claude sessions at once           | Version 1 | 3 · In progress                            |
| P3  | I have to poll agents for progress                            | Any task longer than a few minutes                | Version 1 | 3 · live status                            |
| P4  | Agents sit blocked on me without my noticing                  | A question or permission prompt in a hidden tab   | Version 1 | 3 · Blocked, 4 · unblock                   |
| P5  | My backlog lives in a tracker, away from the work             | Picking the next task                             | Version 1 | 2 · Backlog                                |
| P6  | Steering an agent means hunting for its tab                   | Correcting an agent mid-task                      | Version 1 | 4 · attach and steer                       |
| P7  | Seeing what an agent changed means opening the repo or GitHub | Every finished task                               | Version 1 | 5 · diff                                   |
| P8  | Each agent has its own tool, so I stick to one                | Wanting Codex for one task and Claude for another | Version 1 | 7 · any agent                              |
| P9  | Editing code means leaving for another editor                 | Small fixes after an agent finishes               | Version 1 | 6 · editor, first step                     |
| P10 | PR reviews pull me into the browser                           | Review requests and my own PRs                    | Later     | PR list and review screen                  |
| P11 | Checking branches across the repo is tedious                  | Finding where work lives, cleaning up             | Later     | Branch radar                               |
| P12 | Spec and brainstorm work clutters coding sessions             | Improving a spec while agents code                | Later     | Spec lane with a pinned brainstorm session |
| P13 | Research for an idea sends me to the browser                  | Starting a feature or a project                   | Later     | Research lane                              |
| P14 | Bugs and missed work I spot get lost                          | Reviewing agent output                            | Later     | One-key capture to a ticket or note        |
| P15 | Agents repeat the same mistakes                               | The same correction across sessions               | Later     | Lessons ledger                             |
| P16 | Getting back into a task after a switch is slow               | After every interruption                          | Later     | Park note and resume card                  |
| P17 | Pings land in the middle of deep work                         | Agents finishing while I code                     | Later     | Deep mode and a ranked inbox               |

## Use cases

Version 1 covers eleven use cases, from picking a project to choosing which agent runs a ticket. Each one starts and ends inside Focus.

### Version 1

1.  **Pick a project.** Open Focus, see every project with its running, blocked and backlog counts, and enter one.

2.  **See the backlog.** Inside a project, see open tickets from its tracker in the tracker's order, filtered by label or assignee.

3.  **Start work from a ticket.** Pick a ticket, choose Claude or Codex and a model, and dispatch it. The ticket text becomes the prompt, and the ticket moves to In progress. (Superseded: Focus never changes tickets; see the product spec, FR-006.)

4.  **Watch work in flight.** See each running session's ticket, agent, branch, state and a one-line summary, without polling.

5.  **Spot blocked work.** Blocked sessions rise to the top, showing the question or permission they wait on and for how long.

6.  **Unblock without attaching.** Answer the question or approve the permission from a peek panel, then move on. (Version 1: approve or deny only; other choices need attach. See spec US3.)

7.  **Attach and steer.** Open the full session, redirect it, and detach back to the list while it keeps running.

8.  **Read the diff.** See the files and hunks a session changed, while it works and after it finishes.

9.  **Follow it to the PR.** Once the session opens a PR, see its checks and diff in the same viewer.

10. **Move and edit with vim keys.** Use vim motions everywhere, open a file from the diff at that line, fix it, and save.

11. **Pick the agent per task.** Run Claude Code on one ticket and Codex on another in the same project.

### Later

- See all my PRs, and those waiting on my review, across projects.

- Get a pre-read and an acceptance-criteria check before reviewing an agent's PR, and send comments back to that agent.

- Hold pings during deep work and release them at natural breaks.

- Park a task with a note and get a resume card when I return.

- Research an idea in the background, with findings landing in its spec.

- Brainstorm and edit specs beside the code, then turn a section into tickets.

- Capture a bug or missed work with one key, with file, branch and session attached.

- Track repeated agent mistakes and turn them into rules, skills, hooks or tests.

- See agents on my other machines, and cloud agents, next to local ones.

- Track branches and worktrees, and clean up stale ones.

## MVP scope

Version 1 is four screens on one path: Workspaces, Project, Session and Diff, with the editor one key away from each. It runs on macOS inside your existing terminal (iTerm2 first), needs no server or account, and keeps its state in local files.

![screen flow · 5 screens, 4 keys](images/screen-flow.png)

screen flow · 5 screens, 4 keys

`D` and `o` also work straight from the project screen, on the selected row.

### What each item must do

| \#  | Capability              | Done when                                                                                                                                                                                |
|-----|-------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| 1   | Workspace of projects   | Lists projects from a config file (repo path, tracker connector, default agent, workflow) with working, blocked and backlog counts; `enter` opens one                                    |
| 2   | Backlog                 | Shows the project's open tickets through its tracker connector (GitHub Issues in version 1); `d` dispatches the selected ticket to an agent in its own git worktree, never your checkout |
| 3   | In progress and blocked | Each session shows ticket, agent, model, branch, state and a one-line summary; blocked sessions sort first with the question they wait on; states update without a refresh               |
| 4   | Attach, steer, unblock  | `space` peeks at the last output or pending question and takes a reply inline; `enter` attaches the full session; one key detaches while it keeps running                                |
| 5   | Diff                    | Shows the session's changes against its base branch as a file list and hunks, live while it works; switches to the PR's diff once a PR exists                                            |
| 6   | Editor, first step      | Vim motions work everywhere (`j` `k` `gg` `G` `/` `:`); `o` opens the file under the cursor at that line in `$EDITOR` (Neovim by default); quitting it returns to Focus                  |
| 7   | Any agent               | Claude Code and Codex both work end to end: dispatch, status, attach, diff; the agent is chosen per ticket, with a per-project default                                                   |

### The project screen

A sketch with example data; the tracker and ticket names are placeholders.

```
 FOCUS  acme-checkout                         2 working · 1 blocked · 1 done
 ──────────────────────────────────────────────────────────────────────────
 BLOCKED
 ◆ DB-7    Orders v2 migration    claude  db-migrate      asks: keep v1 API?   6m
 IN PROGRESS
 ● PAY-3   Coupon stacking        claude  coupon-stack    writing tests       12m
 ● CHK-14  Guest checkout         codex   guest-checkout  fixing CI           25m
 ✓ UI-9    Empty-cart state       claude  ui-empty-cart   PR #490 · green     1h
 BACKLOG                                                  GitHub Issues · 12
 ○ DOC-2   Webhook retries
 ○ AUTH-15 Session timeout config
 ○ PAY-6   Refund partial orders
 ──────────────────────────────────────────────────────────────────────────
 space peek  enter attach  d dispatch  D diff  o open  / filter  : command
```

### Out of scope for version 1

- Cloud and remote agents

- PR lists across projects, and review comments inside Focus

- Inbox ranking, deep mode and held notifications

- Capture, the lessons ledger and the research lane

- Connectors other than GitHub Issues, and more than one tracker per project

- An embedded editor pane; `$EDITOR` opens full-screen instead

## Debates

Six decisions shape version 1. Each has a recommendation to argue with.

### D1 · The agents view: build on Claude's, or own the sessions?

Claude Code already ships [agent view](https://code.claude.com/docs/en/agent-view.md) (`claude agents`), which tracks background sessions, their state and their PRs. It only sees Claude sessions, though, and item 7 needs Codex too.

| Option                       | How it works                                                                                                                                                     | Gains                                                                                            | Costs                                                                                                                                              |
|------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------|
| A · Build on agent view      | Read `claude agents --json`, dispatch with `claude --bg`, attach with `claude attach`                                                                            | Worktrees, PR links, row summaries and a supervisor that outlives the terminal, all free         | Claude only; Codex never shows up; a research preview that may change                                                                              |
| B · Own the sessions in tmux | Focus runs each agent's own CLI in a tmux session inside its own worktree; status comes from hooks and session logs                                              | Works for any CLI agent; attaching shows the real Claude or Codex screen; sessions outlive Focus | Focus builds worktrees, status detection and cleanup itself; tmux becomes a dependency, though Focus hides it; Windows needs a different host (D6) |
| C · Host agents over ACP     | Focus speaks the [Agent Client Protocol](https://www.morphllm.com/agent-client-protocol); prompts, permission requests and updates arrive as structured messages | One protocol for many agents; a clean approve or deny screen                                     | Focus draws the conversation itself, with no native screen; Claude Code and Codex need adapters; sessions end with Focus unless it runs a daemon   |

**Recommendation: B**, behind a small driver interface (start, status, peek, reply, attach, diff, stop). It is the only option that gives Claude and Codex the same attach-and-steer experience today. In iTerm2, its tmux integration (tmux -CC) can open each agent's session as a native tab instead of a tmux screen. You never learn tmux: Focus runs its own tmux server (tmux -L focus) with its own config, so starting, attaching and detaching are all Focus keys. Each session also records where it runs (this Mac, another machine over SSH, or a cloud service), so other machines and cloud agents arrive later as new drivers, not a redesign. Add an agent-view driver later to list `claude --bg` sessions too, and an ACP driver when the editor grows (D3).

### D2 · Diff: the session's changes, or the PR?

Your item 5.1 asks whether showing the PR is enough, since the same view could later list every PR you opened or need to review.

| Option                      | Gains                                                                                      | Costs                                                                                      |
|-----------------------------|--------------------------------------------------------------------------------------------|--------------------------------------------------------------------------------------------|
| A · Worktree diff only      | There from the first edit, live, offline, any agent                                        | No checks or review status; a second viewer later for PRs                                  |
| B · PR only                 | One viewer reused later for your PRs and review requests; checks and comments in one place | Nothing to see until the agent pushes; half-done work becomes draft PRs; needs the network |
| C · One viewer, two sources | Worktree diff while the agent works, PR diff once a PR exists; a label says which          | Two sources to keep in step                                                                |

**Recommendation: C.** Both sources produce the same unified diff (`git diff` in the worktree, `gh pr diff` for a PR), so one parser and one viewer serve both. The PR list parked under Later then reuses that viewer unchanged. Whether an agent opens a PR at all is set by the project's workflow, so the viewer works either way.

### D3 · The editor: what "Neovim, but for AI" means

The idea worth keeping is giving AI work vim's grammar (verbs, motions, buffers, registers) instead of bolting on a chat box.

| Vim idea               | What it becomes in Focus                                                                                                   |
|------------------------|----------------------------------------------------------------------------------------------------------------------------|
| Modes                  | An Ask mode: select code in visual mode, press `ga`, type an instruction, and an agent edits that range                    |
| Everything is a buffer | Sessions, the backlog, diffs and specs are all buffers, so the same keys work on each                                      |
| Editable buffers       | Edit the backlog as text: retitle a line to rename a ticket, `dd` to close it, reorder lines to reprioritize, `:w` to sync |
| Diff mode              | `]c` walks an agent's hunks; keep, revert or comment back to the agent per hunk                                            |
| Quickfix list          | Failing tests, agent findings and review comments in one list you jump through                                             |
| Registers              | Context registers: yank code, an error or a hunk into `"a`, then paste it into any prompt                                  |
| Jumplist               | `ctrl-o` and `ctrl-i` move back and forth between sessions, like between files                                             |
| Macros                 | Record a sequence once and save it as a command or skill                                                                   |
| Text objects           | New objects for AI work: a hunk (`ih`), an agent turn (`it`), a ticket (`iT`)                                              |
| Ex commands            | `:dispatch`, `:attach`, `:model`, `:diff`, `:pr`                                                                           |

| Option                                         | Effort          | Gains                                                                                                      | Costs                                                             |
|------------------------------------------------|-----------------|------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------|
| A · Vim keys in Focus, files open in `$EDITOR` | Small           | Ships in version 1; keeps your own Neovim setup                                                            | No AI verbs inside a file yet                                     |
| B · Embed real Neovim as a pane                | Medium          | Your config and plugins inside Focus; AI verbs added through Neovim's RPC API                              | Two UIs to keep in step; Neovim becomes a dependency              |
| C · Make Focus a Neovim plugin                 | Small to medium | Plugins such as [CodeCompanion and avante.nvim](https://zed.dev/acp/editor/neovim) already host ACP agents | Backlog and sessions squeezed into Neovim windows; tied to Neovim |
| D · Write a new modal editor                   | Very large      | Full control                                                                                               | Years of work before it beats Neovim                              |

**Recommendation: A in version 1, B in version 2**, with Ask mode and hunk review as the first AI verbs. Revisit C if most of your day ends up inside the editor.

#### Keys and panes: a first take

Every view keeps one frame: a status line on top that always shows blocked work, the view's panes in the middle, and a key-hint line plus a `:` command line at the bottom. You switch views with one key or a command such as `:backlog`, `:sessions` or `:diff`.

| View       | Panes                                                                                                                                   | Main keys                                                                       |
|------------|-----------------------------------------------------------------------------------------------------------------------------------------|---------------------------------------------------------------------------------|
| Workspaces | Project list                                                                                                                            | `j` `k` move, `enter` open                                                      |
| Project    | Rows of blocked, working and backlog items; a preview of the selected row, with pages for its ticket, peek and diff                     | `space` peek, `d` dispatch, `D` diff, `p` toggle the preview, `tab` next page   |
| Session    | The attached agent at full width; the status line with the blocked count stays on top, and a thin rail shows the other sessions' states | The agent's own keys, plus Ctrl-C twice on an empty prompt to get back to Focus |
| Diff       | File list; hunks                                                                                                                        | `]c` and `[c` between hunks, `o` open in the editor                             |
| Editor     | Neovim at full screen                                                                                                                   | Neovim's own keys                                                               |

Panes move as in Neovim: `ctrl-w` plus `h` `j` `k` `l` to switch, `ctrl-w o` to zoom one pane. The mouse works as a fallback for clicking a row or pane and scrolling a list, but every action keeps a key. Inside a pane, Tab moves to its next page and Shift-Tab goes back, for example from a ticket to its peek or diff. Every key, the leader included, can be remapped in a keymap file.

#### Where I'd push back

1.  **Keys don't help you notice.** Spotting blocked work is the job that hurts most, so the blocked count belongs in the status line of every view, attached sessions included.

2.  **Esc is taken.** Inside Claude Code and Codex, `Esc` already means something to the agent, so Focus needs one key that never reaches the agent, the way tmux has its prefix.

3.  **Modes cost attention.** You glance at Focus between tasks, where mode errors bite hardest. Start with Normal and Insert only, and add Visual and Ask modes with the editor in version 2.

4.  **Free splits are a project of their own.** Neovim-style splits anywhere mean window management to build and to learn. Fixed layouts per view, plus a zoom key, cover most of it.

5.  **Hidden keys hide features.** An all-keys app needs a which-key popup after the leader key and hints on the bottom line, or features go unused.

6.  **Editing the backlog as text is risky.** A stray `dd` that closes a real ticket is costly, so the backlog stays read-only until there's undo or a confirm step.

#### Questions for you

- [x] Fixed pane layouts per view, or Neovim-style free splits? Answer: fixed layouts to start; free splits later.

- [x] Which key should always take you from an attached agent back to Focus? Answer: Ctrl-C. While the agent works, Ctrl-C still interrupts it; twice on an empty prompt, it returns to Focus.

- [x] Should the blocked count stay visible even while you're attached at full screen? Answer: yes, in every view.

- [x] Only Normal and Insert modes in version 1? Answer: yes.

- [x] Reuse your Neovim leader key and mappings, or give Focus its own? Answer: configurable. Focus ships its own defaults, and a keymap file can remap any key, the leader included.

- [x] Keys only, or the mouse as a fallback? Answer: the mouse as a fallback; keys stay primary.

- [ ] Which keyboard-driven tools do you like today, such as lazygit, k9s or yazi?

### D4 · Any agent, any model

Focus should not call model APIs itself. It drives agent CLIs, and each brings its own models, login and subscription.

| Option                       | Gains                                                                       | Costs                                                                               |
|------------------------------|-----------------------------------------------------------------------------|-------------------------------------------------------------------------------------|
| A · One driver per agent CLI | Uses your existing Claude and ChatGPT logins and each agent's full features | A driver to write per agent; status signals differ                                  |
| B · ACP for every agent      | One integration for many agents                                             | Claude Code and Codex depend on adapters; no native screens                         |
| C · Focus calls model APIs   | Any model in one UI                                                         | Focus becomes an agent too, billed by API instead of subscription; far bigger scope |

**Recommendation: A.** The model is picked at dispatch and passed to the agent; each row shows agent and model. Version 1 ships two drivers:

|                      | Claude Code                                      | Codex                                                                                                                                                                                    |
|----------------------|--------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Start                | `claude` in a tmux session, ticket as the prompt | `codex` in a tmux session, ticket as the prompt                                                                                                                                          |
| Status               | Hooks plus the session transcript                | Its session log, JSONL under `~/.codex/sessions/` ([source](https://codex.danielvaughan.com/2026/06/08/codex-cli-session-lifecycle-archive-resume-fork-rollout-persistence-management/)) |
| Resume after a crash | `claude --resume <id>`                           | `codex resume <id>`                                                                                                                                                                      |
| Peek and reply       | Keys sent to its tmux pane                       | Keys sent to its tmux pane                                                                                                                                                               |

### D5 · The tracker connector: GitHub now, Jira later

| Option               | Gains                                                  | Costs                                   |
|----------------------|--------------------------------------------------------|-----------------------------------------|
| GitHub Issues        | Lives beside the PRs; `gh` is already needed for diffs | Light planning features                 |
| Linear               | Clean API and states                                   | Another token to manage                 |
| Jira                 | Common at work                                         | More workflow states to map, more setup |
| Markdown in the repo | Offline, no login, agents can edit it                  | Not shared with a team                  |

**Decided:** trackers plug in as connectors behind one interface. GitHub Issues ships in version 1 and Jira comes next; each project's config names its connector, such as `tracker: github` or `tracker: jira`.

| Operation | What Focus needs                                                                        | GitHub Issues (version 1)                    | Jira (later)                         |
|-----------|-----------------------------------------------------------------------------------------|----------------------------------------------|--------------------------------------|
| List      | Open tickets in the tracker's order, filtered by label or assignee                      | `gh issue list`, or a Projects board's order | A JQL search on the project key      |
| Read      | Title, body, labels, acceptance criteria                                                | `gh issue view`                              | The issue API                        |
| Move      | Start, block and finish a ticket (superseded: Focus only reads tickets; spec FR-006)    | A label or a Projects status field           | A workflow transition                |
| Comment   | Post the session link and a summary (superseded: Focus only reads tickets; spec FR-006) | `gh issue comment`                           | The comment API                      |
| Link work | Tie the branch and PR to the ticket                                                     | `Fixes #N` in the PR body                    | The issue key in branch and PR names |
| Sign in   | Credentials                                                                             | Your existing `gh` login                     | An API token or OAuth                |

Each connector maps its own states onto Focus's four lanes: Backlog, In progress, Blocked and Done. (Superseded: session states come from what the agent is doing, and a ticket blocked in the tracker doesn't count; spec FR-012.) Linear or a markdown backlog would be one more connector, with no change to Focus itself.

### D6 · macOS first, Linux and Windows later

**Decided:** version 1 ships on macOS, and nothing in it may lock out Linux or Windows. The rule: anything tied to one system sits behind an interface, and Focus works without it.

| Choice           | macOS (version 1)             | Linux           | Windows                                               | Rule                                                    |
|------------------|-------------------------------|-----------------|-------------------------------------------------------|---------------------------------------------------------|
| Session host     | Hidden tmux                   | Hidden tmux     | No native tmux: a built-in host on ConPTY, or WSL     | Only the session-host interface ever calls tmux         |
| Terminal extras  | iTerm2's tmux integration     | None needed     | None needed                                           | Optional; Focus runs in any terminal                    |
| Language         | Go or Rust                    | Same            | Same                                                  | Both build for all three; no macOS-only libraries       |
| Keys             | Ctrl and leader keys          | Same            | Same                                                  | No Cmd-key bindings                                     |
| Config and state | ~/Library/Application Support | ~/.config (XDG) | %AppData%                                             | Ask the OS for its config folder; never hardcode a path |
| Notifications    | Notification Center           | notify-send     | Windows toasts                                        | One notifier interface                                  |
| Shell commands   | zsh or bash                   | bash            | PowerShell                                            | No shell-specific syntax in Focus's own commands        |
| Agents and tools | claude, codex, gh, git, nvim  | Same            | Check each CLI's Windows support; WSL as the fallback | Detect them at startup and show what's missing          |

## Future improvements

Everything else from the brainstorm is parked here, grouped by the job it serves. The design canvas already sketches most of it.

### Attention

- Deep mode: hold pings that aren't urgent and release them at a commit, green tests or a timer

- A ranked inbox of everything that needs you: blocked agents, review requests, red CI, mergeable PRs

- Standing answers: a question agents keep asking gets answered from a saved rule

- A park note when you leave a task, and a resume card when you come back

- A morning brief and an end-of-day list of what's in flight and blocked

- A switch log of how often you changed context today

### Review

- A PR list across projects, both mine and those waiting on my review, reusing the D2 viewer

- A pre-read of the risky parts before you open a PR

- An acceptance-criteria check of an agent's PR against its ticket

- Review comments sent back to the agent that wrote the PR

- Branch radar: every branch and worktree with its PR, CI and ticket, plus stale-branch cleanup

### Capture and learning

- One-key capture of a bug or missed work, with file, branch, PR and session attached

- Each finding sorted: a code bug becomes a ticket, an agent bug becomes a lesson

- A scan after each agent PR for unmet criteria, new TODOs and skipped tests

- A lessons ledger that groups repeat mistakes, escalates the fix from a CLAUDE.md line to a skill, hook or test, and retires dead rules

- A weekly retro of mistake patterns and whether repeats dropped

### Research and specs

- A research lane where a background session writes findings into the spec

- A spec lane with a pinned brainstorm session, kept apart from coding sessions

- Turning a spec section into tickets, or dispatching them straight away

- A quick-ask bar for small lookups without leaving the current task

### Editor, version 2 and beyond

- An embedded Neovim pane (D3, option B)

- Ask mode on a selection, hunk-by-hunk review and context registers

- The backlog as an editable buffer that syncs on `:w`

- Macros saved as commands or skills

- Neovim-style free splits, on top of the fixed layouts per view

### Scale

- Agents on your other machines, and cloud agents, beside local ones

- An ACP driver to reach more agents (D1, D4)

- A quota meter per subscription

- A Jira connector, then more than one tracker per project

- A weekly digest of what shipped

## Open questions

- [x] Which tracker do your projects use: GitHub Issues, Jira, Linear or something else? Decided: a connector, GitHub Issues now and Jira later (D5).

- [x] Do you use tmux today, and which terminal app (Ghostty, iTerm2, cmux)? Terminal: iTerm2. Tmux: not used today, and fine as long as Focus hides it (D1).

- [ ] Do you work in Neovim now, and with which AI plugins, if any?

- [x] Should every agent get its own git worktree, or can some work in your checkout? Decided: always a worktree.

- [x] Should agents open a PR when they finish, or leave that to you? Decided: the workflow you configure per project decides; Focus doesn't hardcode it.

- [x] Item 3 ends "in future running the…": did you mean cloud agents, or agents on another machine? Decided: both, later: your other machines and cloud agents.

- [ ] Build it in Go with Bubble Tea, or Rust with ratatui?

## Sources

- [Manage multiple agents with agent view](https://code.claude.com/docs/en/agent-view.md), Claude Code docs

- [What Is the Agent Client Protocol?](https://www.morphllm.com/agent-client-protocol), Morph

- [ACP in Neovim](https://zed.dev/acp/editor/neovim), Zed

- [Codex CLI session lifecycle: archive, resume, fork](https://codex.danielvaughan.com/2026/06/08/codex-cli-session-lifecycle-archive-resume-fork-rollout-persistence-management/), Daniel Vaughan
