# Focus

Focus is a keyboard-driven terminal app for macOS that keeps a developer's coding-agent work in one place: each project's backlog, every Claude Code and Codex session with its live state, and what each session changed. The goal is a full day of agent work without hunting for a terminal tab or opening a browser.

The project follows spec-driven development: the product spec says what version 1 must do, the technical plan says how it is built, and each phase has a work plan with its tasks. All of version 1's phases are built; the owner's release checks come before `v1.0.0`.

## Contents

| Path | What it is | Status |
| --- | --- | --- |
| [specs/001-focus-v1/brainstorm.md](specs/001-focus-v1/brainstorm.md) | Pain points, use cases, MVP scope and the early design debates | Source material |
| [specs/001-focus-v1/market-research.md](specs/001-focus-v1/market-research.md) | The closest existing tools, and what Focus plugs in or borrows | Source material, Nov 2026 |
| [specs/001-focus-v1/spec.md](specs/001-focus-v1/spec.md) | Product spec: problem, actors, journeys, user stories, requirements, state rules, success criteria | Ready |
| [specs/001-focus-v1/plan.md](specs/001-focus-v1/plan.md) | Technical plan: architecture, state engine, finish signals, interfaces, config, phases, risks | Ready |
| [prototype/index.html](prototype/index.html) | Interactive interaction prototype of version 1 | For agreeing the interaction |
| [spikes/](spikes/README.md) | Phase 0 throwaway spikes for risks R1 to R5, and their conventions | Built; owner's manual checks pending |
| [spikes/FINDINGS.md](spikes/FINDINGS.md) | Summary of the five spikes: results, proposed plan changes, Phase 1 inputs, open items | For the owner to decide |
| [plans/](plans) | The work plans, one per phase, each with one task file per issue | Phases 0 to 4 built, with the owner's manual checks pending |
| [plans/phase-3-projects-and-lifecycle/](plans/phase-3-projects-and-lifecycle/plan.md) | Phase 3's plan: resume, archive, remove and clean up sessions, one ticket across several repos, and moving between projects | Built; the owner's release check pending |
| [plans/phase-4-could-stories-and-release/](plans/phase-4-could-stories-and-release/plan.md) | Phase 4's plan, the last of version 1: editing from the diff, sessions started outside Focus, help and the keymap, workflow starts, and the Homebrew release | Built; the owner's release check pending |
| [cmd/focus/](cmd/focus) and [internal/](internal) | Focus itself: the `focus` binary, its TUI, the state rules, the Claude Code and Codex drivers, notifications, tmux, git worktrees and GitHub | Phases 1 to 4 |
| [packaging/](packaging) | The Homebrew formula's template, and the scripts and workflows of a release | Waiting for the owner's set-up |
| [docs/releasing.md](docs/releasing.md) | How the owner sets up, makes, checks and takes back a release | For the owner to run |
| [test/fakeagent/](test/fakeagent) | A stand-in for Claude Code or Codex that runs a script of steps and makes the same hook calls | Used by the integration tests |
| [test/e2e/](test/e2e) | The end-to-end tests: the real `focus` TUI on a pseudo-terminal, one test per success criterion (SC-001 to SC-008), notifications with their clicks, two projects, one across two repos, with resume, remove and archive, editing from the diff, sessions started outside Focus, help and `keymap.toml`, and workflow starts | Runs in CI |
| [docs/release-check-phase-1.md](docs/release-check-phase-1.md) | The owner's manual release check for Phase 1, with real Claude Code and GitHub | For the owner to run |
| [docs/release-check-phase-2.md](docs/release-check-phase-2.md) | The owner's manual release check for Phase 2, with real Codex, Claude Code and macOS notifications | For the owner to run |
| [docs/release-check-phase-3.md](docs/release-check-phase-3.md) | The owner's manual release check for Phase 3, with both real agents, two repos, GitHub merges and a restart of the Mac | For the owner to run |
| [docs/release-check-phase-4.md](docs/release-check-phase-4.md) | The owner's manual release check for Phase 4 and version 1: a first-time user on a fresh Mac (SC-008), outside sessions, workflow starts, an upgrade and an uninstall, and what is still open before `v1.0.0` | For the owner to run |

## Try Focus

Focus runs Claude Code and Codex on GitHub issues, on macOS, and notifies you when a session needs you.

1. Install Focus with [Homebrew](https://brew.sh):

   ```sh
   brew install mayusuk/tap/focus
   ```

   It builds Focus on your Mac, and also installs tmux, the GitHub CLI and terminal-notifier. If there is no release yet, or to run the newest code, [build it from source](#build-from-source) instead.
2. Log in to GitHub with `gh auth login`, and install the agents you use, either or both:
   - Claude Code: run `claude` once to log in.
   - Codex, 0.124 or later: `npm install -g @openai/codex`, then `codex login`. Before 0.164 its hooks don't tell Focus about a usage limit or an expired login, nor, before 0.150, about an interrupted turn, and `focus doctor` warns about it.
3. Run `focus doctor`. It checks git, tmux, the GitHub CLI login, Claude Code, Codex, terminal-notifier and the terminal a notification opens Focus in, and says how to fix what's missing. One of the two agents is enough. macOS may ask whether your terminal may control iTerm2 or Terminal: allow it, so that Focus can bring its window to the front. `focus doctor --notify` also posts a test notification and asks whether it appeared.
4. Run `focus hooks install`. For each agent you have, it shows the change to its settings (`~/.claude/settings.json`, and `~/.codex/hooks.json` for Codex) and asks before it adds Focus's hooks beside your own. Codex then asks once to trust them: open Codex, run `/hooks` and trust Focus's entries. `focus hooks remove` takes them out.
5. Add a project. Run `focus` and press `e` on the Projects view to open `config.toml` in your editor (`$EDITOR`, or else `nvim` or `vim`, whichever is installed; or edit it yourself: it lives in `~/Library/Application Support/Focus/`, or in `$FOCUS_HOME` when that is set). Add a block like this, then save and quit:

   ```toml
   [[project]]
   name    = "my-app"
   tracker = { kind = "github" }              # add board = "owner/number" for a Projects board's order
   repos   = [{ path = "~/code/my-app" }]     # a checkout with a GitHub remote; base = "main" by default

   [[project]]
   name    = "shop"                           # a project can have several repos
   tracker = { kind = "github" }
   repos   = [{ path = "~/code/shop-api" }, { path = "~/code/shop-web" }]
   ```

   A project you add with `e` while Focus runs gets its backlog without a restart.

6. Run `focus`. `?` lists every key of the view you are in, or of the dispatch picker, with each action's name, which `:` runs. Enter opens a project, which has four tabs: `1` Running, the sessions Focus or a workflow started; `2` Outside, [sessions you start yourself](#sessions-you-start-yourself); `3` Backlog, the open tickets, which `f` filters; and `4` Archived. Tab and Shift-Tab go through them too. Each tab shows its count, and `◆2` on Running or Outside says that two of its sessions are blocked or failed. A project opens on Running, or on Backlog when nothing is in Running. On Backlog, Enter opens a ticket at full width, with its description but not its comments, which the agent gets at dispatch: `j`, `k`, `gg` and `G` scroll, `]` and `[` go to the next and the previous ticket, `d` dispatches it, and Esc goes back to the list. `t` on a session, or in its peek panel, opens its ticket in the same way, and Esc goes back to the session. `d` then Enter dispatches a ticket to the project's agent in a new worktree: you stay there for the next one, and its session is on Running; before Enter, `h` and `l` choose Claude Code or Codex, and `j` then `h` and `l` its model. In a project with several repos, `j` again reaches them: `h` and `l` move, and Space chooses or drops one, for a session in each. Those sessions share one row: Enter opens it to them and `h` closes it, and since their pull requests don't close the ticket, you close it once all have merged: the row says so while it is still open. `b` jumps to the next session that needs you and shows its peek panel beside the list, which Enter opens and closes on any session, `r` replies, `y` and `n` approve and deny, `a` attaches (two quick Ctrl-C or Ctrl-] come back), `D` shows the diff, where `e` opens the file under the cursor in your editor at its line, read-only while the session is Working, and `q` on the Projects view quits. `s` stops a session, and `u` resumes a Stopped or Failed one with its earlier conversation, also after the Mac restarted, with a prompt if you type one. `m` marks a session done and offers to clean up its worktree and branch, as `c` does later. Done sessions are behind one line at the end of Running, `✓ Done (2)`, which Enter opens and `h` closes, and which is closed each time you open the project; `A` archives a session, which then shows on the Archived tab, where `A` brings it back; `X` removes a session with its worktree and branch. None of them deletes uncommitted work, and Focus asks before it deletes a branch with unpushed commits. Sessions keep running when Focus is closed.

### Sessions you start yourself

Claude Code and Codex sessions you start in your own terminal show in Focus too, from their first prompt, once the hooks are installed. Focus only watches them. Enter shows what one is doing or waiting for, and which terminal and folder to go to; replying, approving, attaching and stopping happen there.

- **In a project's repo,** a session shows on the project's Outside tab. `L` links it to one of the project's open tickets: it then moves to Running, among the project's sessions, and the ticket leaves the backlog. You stay on the tab you are on. `L` again changes the link, and "No ticket" removes it, which moves the session back to Outside.
- **Anywhere else,** it shows under Other sessions, below the projects.
- **`!` marks one that works in your own checkout,** beside your own changes, rather than in a worktree.
- **`D` shows its diff,** and `e` there opens a file, as for Focus's own sessions. In your own checkout the diff has your own changes too, and says so. It says what it is compared with: the base branch from the config, or under Other sessions the one `origin/HEAD` names. Without either, only uncommitted changes show. Focus doesn't look up its pull request.
- `b` reaches the ones that wait on you, after Focus's own sessions. A session leaves the list when it ends, and its ticket returns to the backlog.

### Build from source

With Go installed, in a clone of this repository:

```sh
brew install tmux gh terminal-notifier
go install ./cmd/focus
```

This puts `focus` in `$(go env GOPATH)/bin`, which must be on your `PATH`. Do it before `focus hooks install`, since the hooks name the binary by its path. Without terminal-notifier Focus still notifies, but a click doesn't open Focus and a new notification doesn't replace the last.

If you change from one way to the other, run `focus hooks install` again: it points the hooks at the new binary.

### Update and uninstall

- **Update:** `brew update && brew upgrade focus`. The hooks stay as they are, and sessions keep running. From source, pull and run `go install ./cmd/focus` again.
- **Uninstall:** run `focus hooks remove` first, which takes Focus's hooks out of the agents' settings, then `brew uninstall focus`, or delete the binary you built. Your config and sessions' history stay in `~/Library/Application Support/Focus/`.

### Change the keys

Put a file `keymap.toml` beside `config.toml`, with only the keys you want to change. Focus reads it when it starts.

```toml
[project]                   # the Project view and its peek panel; [peek] means the same
"x"         = "attach"      # x attaches, and a does nothing
"g d"       = "diff"        # g, then d
"ctrl-r"    = "refresh"
"X"         = ""            # turns a key off

[attached]                  # while you are attached to a session
detach_key       = "ctrl-o" # beside two quick Ctrl-C, which always return to Focus
detach_window_ms = 400      # how quick they must be; one Ctrl-C alone reaches the agent this much later
```

- The sections are `[global]` for every view, `[projects]`, `[project]`, `[diff]`, `[picker]` for the dispatch picker, `[link]` for the list of tickets that `L` opens, `[help]` and `[attached]`. A view's own key wins over the same key in `[global]`.
- The names are the command line's: press `:` in a view, then Tab, to list them. The picker's are `picker-start`, `picker-cancel`, `picker-next-field`, `picker-prev-field`, `picker-next-choice`, `picker-prev-choice`, `picker-toggle-repo` and `picker-type`; the ticket list's are `link-choose` and `link-cancel`.
- An action you name in a section has only the keys you give it there. A key you give to one action is taken from the one that had it.
- Keys are written `x`, `X`, `enter`, `space`, `up`, `f5`, `ctrl-w`, `alt-x`, `shift-tab` or, one after another, `g g`.
- The command line and help must each keep a key in every view and in help itself, and help in the picker and the ticket list too. `picker-cancel` must keep one in the picker, and `link-cancel` in the ticket list, so that you can always leave them. While you type, Esc, Enter, Tab and Ctrl-C can't be changed.

With any mistake in the file, Focus starts on the default keys and lists what to fix on the Projects view, as `focus doctor` does. `[attached]` in `config.toml` still works, but `keymap.toml` wins.

### Let a workflow start sessions

A project's workflow can take your tickets on its own, one after another, while Focus is open. Write it in `workflows/ship-feature.md`, beside `config.toml`, with `auto_start` between the `---` lines, and name it in the project with `workflow = "ship-feature"`:

```
---
finish       = "pr"      # or "push", or "done"
auto_start   = true
max_sessions = 1         # how many of its sessions may run at once; 1 by default
---
Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

{{ticket.body}}

{{ticket.comments}}

When done, commit, push the branch and open a draft PR whose body says "{{ticket.closing}}".
```

Focus reads the file with the config: when it starts, and after `e` on the Projects view. Turning `auto_start` off starts nothing more, and leaves the sessions there are running. `focus doctor` names the workflows that start sessions.

- **Which tickets.** Only those created by the login `gh` uses, in backlog order, each in its own repo, on the project's agent and model.
- **Each ticket once.** A workflow never takes a ticket that was dispatched before, by you or by a workflow, even after you archive or remove its session. Dispatch it by hand to try again.
- **What frees a slot.** A session that is Ready for review, Stopped, Done, archived or removed. A Working or Blocked one holds its slot, and so does a Failed one, until you resume it and it finishes, or you archive or remove it. The limit counts all projects that use the workflow.
- **What you see.** A message when a session starts or can't, `workflow` as the origin on its row, and at the top of the project's Running tab how the workflow stands: how many run, or why it waits. While a problem holds it up, Backlog says so too. A start that fails before it has a session leaves no row, and its ticket is usually used up: `focus.log`, beside `config.toml`, keeps each failed start with its ticket and the reason. An agent that can't run uses up no ticket, and is logged once, not at every try.
- **With Focus closed** nothing starts. Sessions that already run go on.

**Take care on a public repository.** The agent gets the ticket's comments too, whoever wrote them, and with `auto_start` nobody reads them first: that is text from strangers in your agent's prompt. There, leave `{{ticket.comments}}` out of the workflow, or leave `auto_start` off.

### Try it apart from your own work

Set `FOCUS_HOME` to a folder of its own to try Focus without touching any other Focus state.

## The interaction prototype

Open `prototype/index.html` in a browser, click the terminal and use only the keyboard. Scripted agents block, fail and finish on their own, and a side rail counts your keystrokes and how long agents waited on you. Three interaction choices can be switched and compared across saved runs:

- whether the peek panel opens on Enter or stays beside the list,
- whether Focus stays on a session or jumps to the next one after you answer,
- whether replying to a question needs `r` first or starts as you type.

## In short

- **One Go binary.** The `focus` TUI is what you drive; `focus hook` is what Claude Code, Codex and tmux call.
- **Sessions outlive Focus.** Each agent runs in a hidden tmux server, in its own git worktree, with no daemon.
- **One door for state.** Both agents' hooks feed a single rule function that mirrors the spec's session state rules.
- **Read-only tracker.** GitHub Issues now, Jira later, behind a connector interface; the workflow, not Focus, updates tickets.

## Running the checks

Before you push, run the checks CI runs:

```sh
brew install tmux           # once: the integration tests drive real tmux
scripts/check.sh            # gofmt, vet, build, and all tests with -race
scripts/check.sh --stress 3 # also reruns your changed packages' tests 3 times, as CI does on a PR
scripts/check.sh --unit     # everything but the integration tests, for sandboxed agent runs
```

The integration tests drive real tmux on pseudo-terminals and are built only with `-tags integration`. Plain `go test ./...` skips them and says so. With the tag, which the script and CI use, a missing tmux or pseudo-terminal fails the test instead of skipping it.

The end-to-end suite in `test/e2e/` is part of them: `go test -tags integration -v ./test/e2e/` runs it alone, in a few minutes. Like any other package, a pull request that changes it gets it rerun by `--stress`, since its pseudo-terminal and tmux timing is where a flaky test is most likely.

Use `--unit` in an agent-loop run. Its Claude Code sandbox denies pseudo-terminals and Unix sockets, so tmux can't run there even when it's installed. CI runs the integration tests on every pull request.

When tests fail in CI, `scripts/check.sh` also reports their output as error annotations on the `test` job. The sandbox can't reach the hosts that store job logs, but it can read the annotations through the API: `gh api repos/mayusuk/Focus/check-runs/<job id>/annotations`, where `gh run view <run id> --json jobs` gives the job ID.

The specs were exported from their working copies in Claude Docs on 2026-11-15.
