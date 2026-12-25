# Focus — Technical Plan

Nov 14, 2026 · @Mayur

How Focus will be built to meet the product spec: [Focus — Product Spec](spec.md). Revised on 2026-11-14 against the product spec as of 2026-11-06; the first version is in this doc's history.

## Summary

Focus is one Go binary. The `focus` TUI is what the developer drives; `focus hook` is what Claude Code, Codex and tmux call. Sessions run in a private, hidden tmux server, each in its own git worktree, so they outlive Focus with no daemon.

Focus learns about agents through one door: their hooks, which Claude Code and Codex now both offer with the same events. One pure function turns those events, plus a few git and GitHub facts, into each session's state, with one case per rule in the spec. Every agent, tracker, host and system piece sits behind a small interface, so Jira, other machines and Linux slot in later.

## What changed from the first plan

The product spec gained a Ready for review state, ordered state rules, panel approvals and a session lifecycle, and Codex gained stable hooks. Each row is one change to this plan.

| Area             | Product spec now says                                                                              | Change in this plan                                                                                                          |
|------------------|----------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------------------------|
| States           | Six states with Ready for review; 11 ordered rules; no Unknown state                               | The transition table becomes one rule function that mirrors the spec's table (Session state engine)                          |
| Finish signal    | Ready for review needs the workflow's finish signal, given since the latest prompt                 | New: Focus marks the branch heads at each prompt and checks pr, push or done signals against them                            |
| Peek panel       | Approve or deny a permission prompt from the panel                                                 | Focus answers the agent's own PermissionRequest hook; other choices release it and send you to attach                        |
| Failed           | Sits with Blocked, counts in the blocked count, notifies, and the jump key reaches it              | tmux's pane-died hook records the exit status, so a crash notifies even with Focus closed                                    |
| Codex            | Status, peek, attach and diff work the same as for Claude (SC-005)                                 | Codex hooks are stable since v0.124, so the pane watcher and `notify` go; both agents share one hook path                    |
| Outside sessions | Rare; a separate entity with fewer guarantees                                                      | Found through the same global hooks; `claude agents --json` and the process scan go                                          |
| Lifecycle        | Resume, mark done, archive, remove, a cleanup offer, dispatch again                                | New session fields and commands; worktree removal is guarded in Workspaces                                                   |
| Projects         | Several repos, a base branch each, one tracker, board order                                        | Each repo carries its base branch; the tracker reads all repos and orders by the Projects board                              |
| Workflows        | May start sessions while Focus is open, on your own tickets, within a limit                        | A small scheduler in the TUI process; the limit and finish signal live in the workflow file                                  |
| Notifications    | None while Focus is in front; the editor counts as not in front; grouped; Do Not Disturb respected | A front-state flag from terminal focus events, cleared while the editor is open; one notification group that replaces itself |
| Status line      | Counts in every view, attached included                                                            | tmux's own status bar runs `focus status` while attached                                                                     |
| Platform         | One Focus at a time; not inside your own tmux; attach in place                                     | A lock file; Focus refuses to start when `$TMUX` is set; attach runs in the same window                                      |
| Editor           | Opens from the worktree, read-only while Working                                                   | The editor launcher passes a read-only flag                                                                                  |

## Technical context

Focus is built in Go with the Charm libraries, decided on 2026-11-05.

| Item                  | Choice                                                                                                                                                                                                                          |
|-----------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Language              | Go 1.27.5, pinned in `go.mod` (owner's choice, 2026-12-18); Bubble Tea v2 needs Go 1.26 or later                                                                                                                                |
| Terminal UI           | [Bubble Tea v2](https://newreleases.io/project/github/charmbracelet/bubbletea/release/v2.0.0) with Lip Gloss and Bubbles; its focus reporting tells Focus when its window is in front                                           |
| Session host          | tmux on a private socket (`tmux -L focus`) with Focus's own config: no prefix to learn, a status bar with the counts, and dead panes kept for their exit status                                                                 |
| Agents                | The developer's Claude Code and Codex CLIs with their own logins; Codex 0.124 or later, for stable hooks                                                                                                                        |
| Agent state           | Each agent's own hooks, installed globally: [Claude Code hooks](https://code.claude.com/docs/en/hooks-guide.md) in `~/.claude/settings.json`, [Codex hooks](https://developers.openai.com/codex/hooks) in `~/.codex/hooks.json` |
| Tracker and code host | The GitHub CLI (`gh`) for issues, the Projects board, PRs, checks and their logs, using the existing login                                                                                                                      |
| Git                   | The git CLI for worktrees, branch heads and diffs against the merge base                                                                                                                                                        |
| Notifications         | [terminal-notifier](https://github.com/julienxx/terminal-notifier) with one replacing group; a click runs `focus open`                                                                                                          |
| Editor                | `$EDITOR`, Neovim by default, opened at the file and line; read-only while the session is Working                                                                                                                               |
| Storage               | SQLite in write-ahead mode; config, keymap and workflows as plain files                                                                                                                                                         |
| Platforms             | macOS on Apple Silicon and Intel, in iTerm2 and Terminal.app; Linux and Windows kept possible                                                                                                                                   |
| Distribution          | One binary through a Homebrew tap, which also installs tmux and terminal-notifier                                                                                                                                               |
| Performance           | Blocked and Failed show within 10 seconds (SC-002) because hooks fire at once; no keypress waits on the network                                                                                                                 |

## Architecture

Two entry points share one state store: the `focus` TUI the developer drives, and the short-lived `focus hook` that agents and tmux call. Neither has to run for sessions to keep working, because tmux owns the agent processes.

![Architecture: components and calls](images/architecture.png)

`focus hook` records each event, recomputes that session's state and posts notifications, so a blocked or crashed agent alerts you even while the TUI is closed. The TUI adds what only polling can tell, such as a merged PR.

| Component                     | Owns                                                                                                                                                           | Spec requirements                                                          |
|-------------------------------|----------------------------------------------------------------------------------------------------------------------------------------------------------------|----------------------------------------------------------------------------|
| TUI                           | Five views, Normal and Insert modes, one action registry behind keys and the command line, key hints, the status line                                          | FR-002, FR-014, FR-015, FR-025 to FR-029, FR-038                           |
| Core                          | The state store, the rule function, every command (dispatch, reply, approve, stop, resume, mark done, archive, remove), GitHub polling, the workflow scheduler | FR-001, FR-007, FR-011 to FR-016, FR-035, FR-040, FR-041, FR-046 to FR-050 |
| `focus hook`                  | Turning agent and tmux hook calls into events, recomputing state, notifying, holding permission requests for the panel                                         | FR-013, FR-017, FR-039                                                     |
| Agent drivers (Claude, Codex) | Launch and resume commands, the first prompt, hook setup and parsing, permission answers, summaries from transcripts                                           | FR-009, FR-030 to FR-032, FR-046                                           |
| Session host (tmux)           | Start, paste, capture, attach in place, stop, exit status, the status bar                                                                                      | FR-016, FR-018 to FR-020, FR-033                                           |
| Workspaces (git)              | Worktrees from the base branch, branch names, diffs, branch heads, guarded removal                                                                             | FR-008, FR-021, FR-048, FR-049                                             |
| Tracker (GitHub Issues)       | Read-only tickets across a project's repos, in board order, with comments                                                                                      | FR-003 to FR-006, FR-009                                                   |
| Code host (GitHub)            | The PR for a branch, its diff, checks, review state and failed-check logs                                                                                      | FR-010, FR-022, FR-023, FR-042                                             |
| Notifier and Terminal         | Notifications; raising Focus's window, or opening Focus in the main terminal                                                                                   | FR-039                                                                     |
| Editor launcher               | Opening `$EDITOR` at a file and line, read-only while Working                                                                                                  | FR-024                                                                     |
| Config                        | Projects, repos and base branches, workflows, keymap, where sessions run                                                                                       | FR-001, FR-029, FR-034                                                     |

## Session state engine

Focus never stores a transition. It recomputes each session's state from facts with one function whose cases are the spec's Session state rules, in order; the first match wins.

``` go
// One case per row of the spec's Session state rules.
func Decide(f Facts) Status {
    switch {
    case f.StoppedByUser:            return Stopped                // 1
    case f.MarkedDone:               return Done                   // 2
    case f.PRMerged && !f.MidTurn:   return Done                   // 3
    case f.Exit.Crashed():           return Failed                 // 4
    case f.Permission != nil:        return Blocked(Permission)    // 5
    case f.LimitOrLogin != nil:      return Blocked(LimitOrLogin)  // 6
    case f.MidTurn:                  return Working                // 7
    case f.Idle() && f.FinishSignal: return ReadyForReview         // 8
    case f.Exit.Clean():             return Stopped                // 9
    case f.TurnEnded:                return Blocked(Question)      // 10
    default:                         return Blocked(Unclear)       // 11
    }
}
// Idle: the turn ended, or the agent ended cleanly.
// Clean: exited without an error, or vanished in a restart.
```

Turn, permission, limit and finish-signal facts count only since the latest prompt. A resume also clears the stop and exit facts, so a reply, follow-up or resume starts the rules again. `focus hook` runs `Decide` after every event and stores the result with its reason, so the status line and notifications stay right with the TUI closed.

| Fact                 | Claude Code                                                               | Codex                          | Focus itself                                                                         |
|----------------------|---------------------------------------------------------------------------|--------------------------------|--------------------------------------------------------------------------------------|
| Mid-turn             | UserPromptSubmit, PreToolUse, PostToolUse                                 | The same events                | Sending a prompt; it counts for 30 seconds before the first hook event arrives       |
| Turn ended           | Stop; an `idle_prompt` notification after an interrupt                    | Stop, Interrupt                |                                                                                      |
| Permission pending   | PermissionRequest, until answered or the next tool event                  | PermissionRequest              | Approve or deny from the panel                                                       |
| Limit or login       | StopFailure with `rate_limit`, `authentication_failed` or `billing_error` | PostModelRequest with an error |                                                                                      |
| Exit                 | SessionEnd                                                                | SessionEnd                     | tmux's pane-died hook with the exit status; a pane lost in a restart counts as clean |
| Finish signal        |                                                                           |                                | Checked on Stop and on exit (Finish signals)                                         |
| PR merged            |                                                                           |                                | GitHub polling while the TUI runs                                                    |
| Stopped, marked done |                                                                           |                                | Focus commands                                                                       |

Rule 11 is also what an agent with missing or untrusted hooks shows, so a setup gap surfaces as Blocked: unclear with a hint, never as a silent Working. A ticket group's state comes from a second small function over its sessions' states, as FR-040 lists it.

## Finish signals

A finish signal counts only if it came after the latest prompt. So whenever a prompt goes in, Focus marks the time and the session branch's pushed head, and each signal compares against that mark. Two things don't move the pushed head: a turn the agent starts by itself, such as when a background task of Claude Code's finishes, takes no mark at all; and a prompt after a turn that was cut short (interrupted, typed over or stopped by a limit) before the finish signal was given keeps the old pushed head, so what the agent pushed in that turn still counts. That includes a turn the agent started by itself. After an exit or a resume the rules start again, with the pushed head as it is then.

| Signal                 | In the workflow file | Given when                                                                                                                                                                                       |
|------------------------|----------------------|--------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|
| Pull request (default) | `finish = "pr"`      | A PR exists for the branch and its head differs from the pushed head at the mark. At the first prompt nothing is pushed, so any PR counts; after a follow-up, new commits must reach the open PR |
| Branch pushed          | `finish = "push"`    | The pushed head differs from the mark                                                                                                                                                            |
| Agent says done        | `finish = "done"`    | The agent ran `focus done` after the mark; the workflow's prompt tells it to run that as its last step                                                                                           |

There is no commit signal: agents often commit mid-task and then ask a question, which would show a waiting agent as Ready for review. A missed signal is cheap, since the session shows Blocked: question and you mark it done; a false one hides an agent that needs you.

`focus hook` checks the signal on Stop and on exit. Push is a local git read and done is an event already in the store; pr is one `gh` call with a 5-second limit, and if that fails the state stays Blocked: unclear until the TUI's next poll. A new kind of signal is one more `FinishSignal` implementation.

## Key decisions

Each row is a small decision record. K1 to K12 come from the first plan, revised where the spec moved; K13 to K16 are new.

| \#  | Decision              | Choice                                                                                                                                                                                      | Why                                                                                                        | Instead of                                                                                      |
|-----|-----------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------|-------------------------------------------------------------------------------------------------|
| K1  | Language              | Go with Bubble Tea v2 (*decided*)                                                                                                                                                           | Fast to build, one binary, easy cross-compiling, and an official Neovim client for a later embedded editor | Rust with ratatui: faster at runtime, slower to build                                           |
| K2  | Session host          | Hidden tmux on a private socket, with Focus's own config                                                                                                                                    | Sessions outlive Focus; attaching shows the agent's real screen; a proven pattern                          | Claude's own background service (Claude only); Focus's own terminal daemon (later, for Windows) |
| K3  | Background process    | None. Agent and tmux hooks call `focus hook`; GitHub polling runs only while the TUI is open                                                                                                | Blocked and Failed notify with Focus closed, with nothing resident                                         | A login service, if more must happen while Focus is closed                                      |
| K4  | Status sources        | Agent hooks for what the agent does, tmux for exits, git and GitHub for finish signals and merges. No screen reading; anything unexplained is Blocked: unclear                              | One reliable path per fact; Focus never guesses silently                                                   | Pane-output patterns, `claude agents --json`, Codex's `notify`                                  |
| K5  | Attach and detach     | Focus pauses its UI and attaches in place. A second Ctrl-C within half a second detaches, and the agent sees neither; a single one reaches the agent when that time is up, or at once when another key follows (on tmux 3.4 and 3.5, pasted text overtakes it). Mouse events are not keys. Ctrl-\] also detaches                                                | Focus can't see whether the agent's prompt is empty, so it times the second press                          | tmux's own prefix keys, which you'd have to learn                                               |
| K6  | Reply                 | Text goes into the pane through a tmux paste buffer, then Enter                                                                                                                             | Long replies and failed-check logs arrive intact, for any agent                                            | Typing key by key with send-keys                                                                |
| K7  | Approve and deny      | `focus hook` holds the PermissionRequest hook of a session Focus started until you answer in the panel, then prints allow or deny. Attaching releases it, so the agent's own dialog appears | The agents' official answer path: exact, and the same for both                                             | Sending the dialog's keys, which change between versions                                        |
| K8  | Diffs                 | `git diff --merge-base <base>` in the worktree, `gh pr diff` once a PR exists, one parser; file list first, hunks on demand                                                                 | Only the session's own changes, uncommitted work included; large diffs stay fast                           | Two separate viewers                                                                            |
| K9  | GitHub access         | `gh` with `--json`, and `gh api graphql` for board order; cached                                                                                                                            | Reuses your login; no tokens to manage                                                                     | Calling the REST API directly                                                                   |
| K10 | Storage and messaging | SQLite in write-ahead mode. Processes talk only through it: the TUI checks its change counter four times a second                                                                           | No sockets and no daemon; hook processes and the TUI write at the same time safely                         | JSON files, which race; a local socket server                                                   |
| K11 | Notifications         | terminal-notifier with one group, so a newer alert replaces the last and says how many sessions need you                                                                                    | Grouping comes free; Do Not Disturb stays the system's job                                                 | AppleScript notifications, kept as a fallback without click actions                             |
| K12 | Hook setup            | Focus shows the exact change, asks, adds beside your hooks, and `focus hooks remove` takes them out. Codex then asks you to trust them once in `/hooks`                                     | Your agent settings stay yours                                                                             | Editing them silently                                                                           |
| K13 | Outside sessions      | The same global hooks report them: a session without Focus's `FOCUS_SESSION` variable is outside. The hook records its folder, terminal and process                                         | No setup in other terminals, no polling                                                                    | A process scan                                                                                  |
| K14 | State                 | Recomputed from facts by one rule function, never stored as transitions                                                                                                                     | Mirrors the spec's table case for case; a missed event is fixed by the next                                | A state machine of transitions                                                                  |
| K15 | Finish signals        | The time and the pushed head, marked at each prompt; pr, push or done compared against the mark                                                                                             | "Since the latest prompt" becomes a simple comparison                                                      | Reading the agent's reply for "done"; counting commits, which agents make mid-task              |
| K16 | Workflow starts       | A scheduler in the TUI process takes your next ticket while Focus is open, within the workflow's limit                                                                                      | FR-035 holds by construction: a closed Focus starts nothing                                                | A background service                                                                            |

## Data and state

Configuration is what the developer edits; state is what Focus writes. Both live under `~/Library/Application Support/Focus` on macOS, never inside a repository.

| Where                                            | Holds                                                                                                                                                                                                         | Written by                 |
|--------------------------------------------------|---------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|----------------------------|
| `config.toml`                                    | Projects, their repos and base branches, tracker, default agent and model, workflow; editor and main terminal                                                                                                 | The developer              |
| `keymap.toml`                                    | Key overrides                                                                                                                                                                                                 | The developer              |
| `workflows/<name>.md`                            | First-prompt template, finish signal, auto-start and session limit                                                                                                                                            | The developer              |
| `focus.db`, table `sessions`                     | Project, repo, ticket, group, agent, model, the agent's own session ID, origin, host, tmux target, worktree, branch, state and reason, summary, prompt mark, PR link, stopped, done and archived flags, times | Core and `focus hook`      |
| `focus.db`, table `events`                       | Session, time, source (agent hook, tmux, Focus), kind, details                                                                                                                                                | `focus hook` and Core      |
| `focus.db`, table `outside_sessions`             | Agent, its session ID, folder, terminal and process, state, summary, project, linked ticket                                                                                                                   | `focus hook` and Core      |
| `focus.db`, tables `tickets` and `pull_requests` | Cached tickets per project and PR state per branch, each with when it was fetched and any error                                                                                                               | Core's polling             |
| `focus.db`, table `requests`                     | Panel answers to held permission hooks, and `focus open` requests                                                                                                                                             | TUI and `focus open`       |
| `focus.db`, table `ui`                           | The running TUI's process, its window, and whether it is in front                                                                                                                                             | TUI and tmux's focus hooks |
| `worktrees/<project>/<repo>/<branch>`            | One git worktree per session                                                                                                                                                                                  | Workspaces                 |

A ticket counts toward the backlog only while no unarchived session, and no session started outside Focus, links to it (FR-003). A stale cache shows with its error rather than blocking the view.

## Interfaces

Everything that differs by agent, tracker, host or system sits behind one of these contracts, written here in Go. Version 1 ships one implementation of each, plus two agent drivers.

``` go
// One driver per agent CLI: Claude Code and Codex in version 1.
type AgentDriver interface {
    Name() string
    Check(ctx context.Context) (AgentStatus, error)        // installed, logged in, models, hooks trusted
    LaunchCommand(s SessionSpec, firstPrompt string) []string
    ResumeCommand(s Session) []string                      // keeps the earlier conversation
    HookPatch(focusBin string) SettingsPatch               // shown to the developer before it is applied
    ParseHook(event string, payload []byte) (Event, error) // input to `focus hook <agent>`
    PermissionAnswer(allow bool, note string) []byte       // what the held hook prints
    Summary(transcriptPath string) (string, error)         // one line, from the transcript
}

// tmux in version 1; a ConPTY host for Windows and remote hosts later.
type SessionHost interface {
    Where() string                                          // "this Mac" in version 1 (FR-034)
    Start(id, dir string, argv []string, env map[string]string) (Target, error)
    Paste(t Target, text string) error                      // paste buffer, then Enter
    Capture(t Target, lines int) (string, error)
    Attach(t Target) error                                  // returns when the developer detaches
    Stop(t Target) error
    Exit(t Target) (*Exit, error)                           // nil while running
}

// Worktrees, branch heads and diffs.
type Workspaces interface {
    Create(repo Repo, branch string) (Worktree, error)      // from the repo's base branch
    Heads(w Worktree) (local, pushed string, err error)     // prompt marks, "ahead of the PR"
    Diff(w Worktree) (UnifiedDiff, error)                   // against the merge base
    Remove(w Worktree, withBranch bool) error               // refuses uncommitted work
}

// GitHub Issues in version 1, Jira later. Read-only by design.
type Tracker interface {
    List(ctx context.Context, p Project) ([]Ticket, error)  // all repos, tracker order
    Get(ctx context.Context, p Project, id TicketID) (Ticket, error) // with comments
}

// GitHub in version 1.
type CodeHost interface {
    PRForBranch(ctx context.Context, repo Repo, branch string) (*PullRequest, error) // state, head, checks, review
    PRDiff(ctx context.Context, pr PullRequest) (UnifiedDiff, error)
    FailedCheckLog(ctx context.Context, pr PullRequest, check string) (string, error)
}

type FinishSignal interface{ Given(ctx context.Context, s Session) (bool, error) } // pr, push, done
type Notifier interface{ Notify(group, title, body, onClick string) error }
type Terminal interface{ Raise(w WindowRef) error; OpenFocus(args []string) error } // iTerm2, Terminal.app
type Editor interface{ Open(file string, line int, readOnly bool) error }
```

| Later addition               | What gets added                                               | What stays untouched     |
|------------------------------|---------------------------------------------------------------|--------------------------|
| Jira                         | A `Tracker`                                                   | Everything else (FR-005) |
| Another agent CLI            | An `AgentDriver` and its hook mapping                         | Rules, TUI, store        |
| Other machines, cloud agents | A `SessionHost` per place; `Where()` fills the session's host | Rules, drivers           |
| Linux                        | A `Terminal` and a `Notifier`; tmux works as is               | The rest                 |
| Windows                      | A ConPTY `SessionHost` as well                                | The rest                 |
| A new finish signal          | A `FinishSignal`                                              | Rules                    |

### Commands

| Command                                     | Used by                              | What it does                                                                                           |
|---------------------------------------------|--------------------------------------|--------------------------------------------------------------------------------------------------------|
| `focus`                                     | The developer                        | Opens the TUI; refuses inside your own tmux or when Focus is already open                              |
| `focus hook claude`, `focus hook codex`     | Agent hooks                          | Reads the hook's JSON, records an event and recomputes state; holds a permission request for the panel |
| `focus hook tmux`                           | tmux hooks                           | Records pane exits, and focus changes while attached                                                   |
| `focus done`                                | The agent, when its workflow says so | Records the finish signal for the session named by `FOCUS_SESSION`; does nothing outside Focus         |
| `focus status`                              | tmux status bar                      | Prints the counts, such as "Blocked 3 (1 failed) · Review 2"                                           |
| `focus open <session>`                      | Notification clicks                  | Brings Focus up at that session, opening it in the main terminal if needed                             |
| `focus hooks install`, `focus hooks remove` | The developer                        | Adds or removes Focus's hooks, after showing the change                                                |
| `focus doctor`                              | The developer, and the first run     | Checks agents and logins, `gh`, tmux, terminal-notifier and hook trust                                 |

## Configuration

Three kinds of plain-text file cover version 1. The examples use placeholder names.

``` toml
# config.toml
[defaults]
agent    = "claude"
model    = "opus"
editor   = "nvim"     # opened read-only while a session is Working
terminal = "iterm2"   # where a notification click opens Focus

[[project]]
name     = "acme-checkout"
workflow = "ship-feature"
tracker  = { kind = "github", board = "acme/7" }   # the Projects board sets the order
repos = [
  { path = "~/code/acme-checkout" },                # base branch main by default
  { path = "~/code/acme-api", base = "master" },
]

[[project]]
name     = "focus"
agent    = "codex"
workflow = "local-only"
tracker  = { kind = "github" }                       # no board: newest first
repos    = [{ path = "~/code/focus" }]
```

``` markdown
---
finish       = "pr"    # pr (default), push or done
auto_start   = false   # true: take my next ticket while Focus is open
max_sessions = 1       # most sessions this workflow may start at once
---
<!-- workflows/ship-feature.md: Focus fills in the ticket, the agent does the rest -->
Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

{{ticket.body}}

{{ticket.comments}}

{{note}}

When done, commit, push the branch and open a draft PR whose body says "Fixes #{{ticket.number}}".
```

``` toml
# keymap.toml: only overrides; defaults ship built in
[global]
"b" = "jump-next-blocked"   # FR-038: one key from any view
":" = "command-line"
"?" = "help"

[project]
"enter" = "peek"
"a"     = "attach"
"D"     = "diff"
"d"     = "dispatch"
"m"     = "mark-done"

[peek]
"y" = "approve"
"n" = "deny"

[attached]
detach           = "ctrl-c ctrl-c"
detach_window_ms = 500
detach_key       = "ctrl-]"   # backup that never reaches the agent
```

The workflow file holds what the spec gives the workflow: the first prompt, the finish signal and the session limit. The ticket closes because the agent's PR says "Fixes", not because Focus edits it.

A workflow with `finish = "done"` ends its prompt with "When finished, run `focus done`."

## Source layout

One Go module; each interface is one package, so a new agent, tracker or host is a new folder. The rules sit apart from all I/O, so they test as plain functions.

    focus/
    ├── cmd/focus/              the TUI and subcommands: hook, done, status, open, hooks, doctor
    ├── internal/
    │   ├── tui/                views, modes, action registry, keymap, status line
    │   ├── core/               commands, GitHub polling, workflow scheduler
    │   ├── rules/              Decide, group state, finish signals: pure functions
    │   ├── store/              SQLite schema and queries
    │   ├── agent/claude/       driver, hook mapping, transcript summary
    │   ├── agent/codex/        driver, hook mapping, transcript summary
    │   ├── host/tmux/          private server, its config, status bar, pane hooks
    │   ├── workspace/          worktrees, branch heads, diffs
    │   ├── tracker/github/     read-only issues and board order
    │   ├── codehost/github/    PRs, checks, logs
    │   ├── diff/               one unified-diff parser for worktree and PR diffs
    │   ├── notify/             terminal-notifier, AppleScript fallback
    │   ├── terminal/           iTerm2 and Terminal.app window control
    │   ├── editor/
    │   └── config/             config, keymap and workflow loading
    ├── test/fakeagent/         a scriptable agent that makes the same hook calls
    ├── testdata/               recorded hook payloads for both agents, gh JSON, diffs
    └── specs/001-focus-v1/     spec.md, plan.md, tasks.md

## Testing strategy

A fake agent that makes the same hook calls as the real ones makes most behaviour testable without model calls. Real Claude Code and Codex are needed only for the release check.

| Layer         | How                                                                                                                             | Proves                                   |
|---------------|---------------------------------------------------------------------------------------------------------------------------------|------------------------------------------|
| Unit          | Table tests for `Decide`: one case per spec rule row, plus prompt resets and group state; finish-signal marks; the diff parser  | FR-012, FR-013, FR-040, the state rules  |
| Contract      | One shared suite per interface; both drivers against recorded hook payloads; the GitHub connector against recorded `gh` JSON    | FR-003 to FR-006, FR-022, SC-005         |
| Integration   | Real tmux on a throwaway socket running `test/fakeagent`, which asks, asks permission, finishes, crashes or hits a limit on cue | FR-016 to FR-021, FR-039, SC-002, SC-007 |
| TUI           | Bubble Tea's teatest: snapshot each view, and replay key sequences such as `b` jumping to the next blocked session              | FR-025 to FR-029, FR-038, SC-003, SC-004 |
| Safety        | Sessions never touch the main checkout; removal refuses uncommitted work and asks before deleting unpushed commits              | FR-008, FR-048, SC-006                   |
| Release check | A manual run with real Claude Code and Codex on a sample repo, from a fresh Mac                                                 | SC-001, SC-005, SC-008                   |

## Delivery phases

Phase 1 alone is a usable Focus for Claude Code and covers every Must story; each later phase adds one story group from the spec.

| Phase                         | Delivers                                                                                                                                                                                                                                | Spec stories            | Done when                                                         |
|-------------------------------|-----------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------------|-------------------------|-------------------------------------------------------------------|
| 0 · Spikes                    | Proof of R1 to R5 under Risks                                                                                                                                                                                                           | none                    | Each spike has a working throwaway demo, or the plan changes      |
| 1 · Core loop, Claude         | Setup and `focus doctor`, config, backlog, dispatch into worktrees, hidden tmux, Claude hooks, the rules, peek with reply, approve and deny, attach and detach, stop, mark done, worktree and PR diffs, counts, the jump key, key hints | US1 to US4, US12 (Must) | SC-001 to SC-004, SC-006 and SC-007 pass with Claude Code         |
| 2 · Codex and notifications   | Codex driver, notifications with click to open                                                                                                                                                                                          | US5, US9                | SC-005 passes; a blocked Codex session notifies with Focus closed |
| 3 · Projects and lifecycle    | Counts across projects, one session per repo under its ticket, resume, archive, remove, cleanup                                                                                                                                         | US6, US10, US13         | Two projects, one spanning two repos, work end to end             |
| 4 · Could stories and release | Editor, outside sessions, help overlay and keymap file, workflow starts, Homebrew tap                                                                                                                                                   | US7, US8, US11, US14    | SC-008 passes on a fresh Mac                                      |

## Risks and spikes

R1 to R5 are Phase 0's spikes: each one works in a throwaway demo, or the plan changes before Phase 1.

| \#  | Risk                                                                                      | Why it matters                              | Spike or mitigation                                                                                                               |
|-----|-------------------------------------------------------------------------------------------|---------------------------------------------|-----------------------------------------------------------------------------------------------------------------------------------|
| R1  | An agent may time out or misbehave while its PermissionRequest hook is held for minutes   | Approve and deny from the panel (FR-017)    | Spike: hold the hook in both agents, answer late, and release it on attach. Fallback: send the dialog's keys through the pane     |
| R2  | Two Ctrl-C presses may make the agent quit before Focus can detach                        | Detaching could end the session             | Spike: a tmux key table that turns two quick Ctrl-C into a detach. The spike passed the first to the agent; tmux now holds it, so the agent sees neither |
| R3  | A notification click must bring up Focus at the right session, in iTerm2 and Terminal.app | FR-039                                      | Spike: `focus open` raises the TUI's window by its recorded terminal session, or opens a new iTerm2 window                        |
| R4  | Terminal.app may not report focus changes                                                 | Notifications while Focus is in front       | Spike: check Bubble Tea's focus events in both terminals. Fallback: ask macOS which window is in front                            |
| R5  | The board order may not be readable as the board shows it                                 | Backlog order (FR-003)                      | Spike: read Projects items through `gh api graphql`, sorted by position. Fallback: newest first                                   |
| R6  | Codex skips hooks until they are trusted in `/hooks`                                      | Codex sessions would show Blocked: unclear  | `focus doctor` and the first Codex session check for hook events and say how to trust them                                        |
| R7  | Focus edits the developer's global agent settings                                         | Trust, and clashes with their own hooks     | Show the change, ask first, add rather than replace, and offer `focus hooks remove`                                               |
| R8  | Agent CLIs change hook fields often                                                       | Drivers break silently                      | Recorded payloads in contract tests; `focus doctor` flags untested versions; parsing lives in one place per driver                |
| R9  | `gh` calls are slow or hit rate limits                                                    | The UI stalls, or a finish signal is missed | Cache in SQLite, poll in the background, a 5-second limit inside hooks; never block a keypress                                    |
| R10 | tmux or terminal-notifier is missing on a new Mac                                         | First run fails                             | The Homebrew formula depends on both; `focus doctor` checks                                                                       |

## Open questions

None are open. The five questions from the first plan are recorded in Key decisions; these were answered on 2026-11-14.

| \#  | Question                                                                                                                 | Answer                                                                                                           |
|-----|--------------------------------------------------------------------------------------------------------------------------|------------------------------------------------------------------------------------------------------------------|
| Q1  | With no daemon, a merged PR is noticed only while Focus is open, so its session turns Done when you next open Focus (K3) | Accepted for version 1                                                                                           |
| Q2  | Should J0 in the product spec name Codex's one-time `/hooks` trust step? (K12)                                           | Yes; J0 now names it                                                                                             |
| Q3  | May Focus refuse Codex older than 0.124, with a message?                                                                 | Yes                                                                                                              |
| Q4  | Are three finish signals (pr, push, commit) enough? (K15)                                                                | pr by default, push, and a new `focus done` the agent runs last; commit is dropped, since agents commit mid-task |
| Q5  | Should the product spec drop its Codex caveat in What works per session origin?                                          | Yes; dropped                                                                                                     |

## Sources

- [Automate actions with hooks](https://code.claude.com/docs/en/hooks-guide.md), Claude Code docs

- [Hooks](https://developers.openai.com/codex/hooks), Codex docs

- [Codex CLI hooks graduate to stable in v0.124](https://codex.danielvaughan.com/2026/04/23/codex-cli-hooks-graduate-stable-v0124-mcp-observation-inline-config/), Daniel Vaughan, Apr 2026

- [tmux hooks](https://www.mintlify.com/tmux/tmux/configuration/hooks), tmux docs mirror

- [terminal-notifier](https://github.com/julienxx/terminal-notifier), GitHub

- [Bubble Tea v2.0.0 release](https://newreleases.io/project/github/charmbracelet/bubbletea/release/v2.0.0), Charm
