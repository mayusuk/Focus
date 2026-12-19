# Phase 1 · Core loop, Claude

This plan covers the next part of the source of truth that no plan covers yet: **Phase 1 · Core loop, Claude** in `specs/001-focus-v1/plan.md`, under Delivery phases. Phase 0 (`plans/phase-0-spikes/`) is merged, and its findings are in `spikes/FINDINGS.md`.

## Goal

A usable Focus for Claude Code that covers every Must story in `specs/001-focus-v1/spec.md`:

| Story | What the developer can do at the end of Phase 1 |
| --- | --- |
| US12 · Get started on a new Mac | Run `focus doctor`, see what is missing and how to fix it, install Focus's Claude Code hooks after seeing the change, and open the config file from an empty Projects view |
| US1 · Dispatch a ticket | See a project's backlog across its repos in board order, filter it, and dispatch a ticket to Claude Code in a new worktree on branch `pr-#<n>`, with an optional note |
| US2 · See work in flight, blocked first | See sessions in state order, with states that update without a refresh, a status line with the counts in every view (attached included), and sessions that come back after Focus restarts |
| US3 · Unblock or steer | Peek, reply, approve or deny a permission prompt, attach in place, detach with Ctrl-C Ctrl-C or Ctrl-], stop a session, and jump to the next blocked or failed session with one key |
| US4 · Review what changed | Open a session's worktree diff or its PR diff with checks and review status, switch between them, see when the worktree is ahead, mark done, send a follow-up, and send a failing check to the agent |

Phase 1 is done when SC-001 to SC-004, SC-006 and SC-007 pass with Claude Code (plan.md, Delivery phases).

## Approach

- **Build the packages in the plan's Source layout,** bottom up. Each interface in plan.md, Interfaces, gets its own package and its own task, so most of the work can run in parallel. The rule function, the diff parser, config and the store depend on nothing.
- **Leave out what later phases deliver.** That means Codex, notifications, `focus open`, more than one repo per ticket, resume, archive, remove and the cleanup offer, the editor at a line, outside sessions, the help overlay, the keymap file and workflow starts. Each interface still has the shape the plan gives it, so those phases add code without reshaping what exists. Where a Phase 1 screen would mention a later feature (for example "a way to resume" on a Failed row), it leaves it out rather than showing a key that does nothing.
- **Use the Phase 0 findings as the reference.** Spike code stays throwaway and is not imported. Each task names the spike files and the `spikes/FINDINGS.md` sections it rebuilds from (Inputs for Phase 1).
- **Test as plan.md, Testing strategy, says:** table tests for `Decide` (one case per rule row); contract tests against recorded hook payloads and recorded `gh` JSON; integration tests on real tmux with `test/fakeagent`; and teatest for the TUI. Integration tests are built with `-tags integration`. CI runs them. An agent-loop run can't, because its sandbox denies pseudo-terminals and Unix sockets, so it uses `scripts/check.sh --unit`.
- **Tests never touch the developer's real state.** Every package that reads or writes the data directory, the tmux server or the agents' settings takes its location as a parameter. Tests use a temporary directory and a unique tmux socket name.
- **Close with an acceptance task.** It runs the success criteria end to end with the fake agent, and writes the owner's release check with real Claude Code.

## Tasks

| Key | What | Depends on |
| --- | --- | --- |
| `config` | `config.toml` and `workflows/<name>.md` loading, validation, the data directory | — |
| `store` | SQLite in WAL mode: schema, queries, change counter | — |
| `rules` | `Decide`, the ticket group state and the finish-signal comparisons, as pure functions | — |
| `diff-parser` | One unified-diff parser: file list first, hunks on demand | — |
| `tmux-host` | Private tmux server, its rendered config, `SessionHost` | — |
| `claude-driver` | `AgentDriver` for Claude Code: launch, hook patch, hook parsing, permission answers, summary | — |
| `github-tracker` | Read-only `Tracker` for GitHub Issues: board order, newest-first fallback, comments | config |
| `workspace-git` | `Workspaces`: worktrees from the base branch, `pr-#<n>` branch names, heads, diffs | config, diff-parser |
| `github-codehost` | `CodeHost`: the PR for a branch, its diff, checks, review state, failed-check logs | github-tracker, diff-parser |
| `fakeagent` | `test/fakeagent`, a scriptable agent that makes Claude Code's hook calls | claude-driver |
| `hook-pipeline` | `focus hook claude`, `focus hook tmux`, `focus done`, facts, recompute, finish signals | config, store, rules, claude-driver, workspace-git, github-codehost |
| `permission-hold` | Hold a PermissionRequest for the panel, answer it by request ID, release it | hook-pipeline |
| `status-command` | `focus status` and the shared counts query | store |
| `doctor-and-hooks` | `focus doctor`, `focus hooks install`, `focus hooks remove` for Claude Code | config, claude-driver, tmux-host, github-tracker |
| `core-dispatch` | Dispatch a ticket: worktree, first prompt from the workflow, session row, tmux start | config, store, workspace-git, tmux-host, claude-driver, github-tracker, hook-pipeline |
| `core-steer` | Reply and follow-up, approve and deny, stop, mark done, send a failing check | core-dispatch, permission-hold, github-codehost |
| `core-polling` | Background GitHub polling while the TUI runs: tickets, PR state, merges, stale caches | store, github-tracker, github-codehost, hook-pipeline |
| `tui-shell` | Bubble Tea v2 app: action registry, modes, motions, `:` command line, key hints, status line, single instance | config, store, status-command |
| `tui-projects-view` | Projects view with counts; first run: what's missing, and no projects | tui-shell, doctor-and-hooks |
| `tui-project-view` | Project view: sessions in state order and the backlog, filters, empty and stale states | tui-shell, core-polling |
| `tui-dispatch` | The dispatch picker, and dispatching again from a session's row | tui-project-view, core-dispatch |
| `tui-peek` | The peek panel: output, question or permission; reply, approve, deny, stop, mark done | tui-project-view, core-steer |
| `tui-attach-and-jump` | Attach in place and come back; the jump key to the next blocked or failed session | tui-peek, tmux-host |
| `tui-diff-view` | Worktree and PR diffs, checks, the ahead flag, sending a failing check | tui-project-view, core-steer, workspace-git, github-codehost |
| `phase-1-acceptance` | End-to-end tests of SC-001 to SC-004, SC-006 and SC-007 with the fake agent, and the owner's release check | all of the above |

## Decisions the source of truth leaves open

These are the planner's choices. The owner should check them, and in particular decisions 1 to 4, which settle owner questions that `spikes/FINDINGS.md` left open.

1. **Which Phase 0 changes Phase 1 builds in.** `plan.md` has not yet taken in FINDINGS' proposed changes, apart from change 1 (Go 1.27.5). Phase 1 builds in the ones that add detail without contradicting plan.md: change 5 (the PermissionRequest hook installed with `"timeout": 3600`, held requests keyed by request ID, release rules), change 6's mechanism (tmux's repeat timer and a one-shot key table), change 8's additions (a board URL is accepted, and `focus doctor` checks the `read:project` scope), and change 9 (tests through a real `tmux attach` on a pty, and a check of the rendered tmux config). Changes 2, 3, 4 and 7 concern notifications and window raising, so they belong to Phase 2. Please accept these into plan.md, or say which to leave out.
2. **Double Ctrl-C (FINDINGS change 6, owner decision).** `detach_window_ms` stays at 500 ms, as plan.md says, and is settable in `config.toml` under `[attached]` until Phase 4 brings `keymap.toml`. After the first Ctrl-C, the tmux status bar shows "Ctrl-C again to return to Focus" for the length of the window. FINDINGS names both options; this plan takes the hint and keeps the default. If Claude Code's own double-Ctrl-C window turns out to be longer than 500 ms, the default is a one-line change.
3. **Backlog scope with a board (FINDINGS change 8, owner decision).** FR-003 says the backlog holds the open tickets "from all of the project's repositories" and that the board sets the order. Phase 1 follows that as written: the board's open issues from the project's repos come first, in board position order; then the repos' open issues that are not on the board, newest first. Drafts and pull requests on the board are dropped. The other reading in FINDINGS hides issues that are not on the board. That would be a one-function change in `github-tracker`, and it may need a spec edit.
4. **The R1 manual check is still open.** The panel's approve and deny rest on K7, which no live Claude Code run has confirmed yet (FINDINGS, Open items). `permission-hold` builds K7 as FINDINGS change 5 describes and is fully tested with the fake agent. If the owner's R1 check fails for Claude Code, approve and deny fall back to sending the dialog's keys, which is a plan change and a new task. Running the R1 Claude Code check before `permission-hold` merges would remove the risk.
5. **Libraries.** These are `charm.land/bubbletea/v2` with Lip Gloss and Bubbles v2 (FINDINGS: v2.4.1); `modernc.org/sqlite`, which is pure Go, so cross-compiling needs no cgo (plan.md says SQLite but names no driver); `github.com/BurntSushi/toml` for `config.toml` and for the workflow file's front matter; `github.com/creack/pty` for integration tests (FINDINGS change 9); and the standard library for everything else.
6. **The workflow file's front matter is TOML.** plan.md's example puts `finish = "pr"` between `---` lines. That is TOML syntax, so Focus parses it as TOML. Template fields are the ones the example uses: `{{ticket.repo}}`, `{{ticket.number}}`, `{{ticket.title}}`, `{{ticket.body}}`, `{{ticket.comments}}` and `{{note}}`. An unknown field is a load error, not silent text. A project without a `workflow` uses a built-in default: the example's text, with `finish = "pr"`.
7. **Data directory override.** `FOCUS_HOME` replaces `~/Library/Application Support/Focus`, for tests and for trying Focus without touching real state. Its tmux socket name is derived from it, so two data directories never share a server.
8. **Hooks outside Focus in Phase 1.** Focus's hooks are global, so they fire for every Claude Code session on the Mac. Until Phase 4 adds outside sessions, `focus hook` exits 0 at once, with no output and nothing recorded, when `FOCUS_SESSION` is unset. It never holds an outside session's permission request.
9. **Claude Code launch.** Focus generates the session's UUID and passes it with `--session-id`, so it knows the agent's session ID before any hook fires. It passes the model with `--model` and the first prompt as the positional argument. The `claude-driver` task confirms these flags against the installed CLI's `--help`, and records any difference in its PR.
10. **One repo per dispatch, Claude only.** The picker in Phase 1 shows the agent (Claude Code only), the model and one repo, defaulting to the ticket's own. Adding repos (US10) comes in Phase 3, and choosing Codex (US5) in Phase 2.
11. **A minimal editor launch.** US12.4 needs the config file opened in the developer's editor in Phase 1. `internal/editor` gets `Open(file, line, readOnly)` now, used only for the config file. Opening a hunk's file from the diff view is US7, in Phase 4.
12. **The `:` command line and `/` search are in Phase 1.** FR-026 is a Phase 4 story (US11), but the plan's TUI is "one action registry behind keys and the command line", and SC-004 needs every action from the keyboard. Both are cheap once the registry exists. The help overlay and the keymap file stay in Phase 4.
13. **Store details (`store`).** These came up while building `internal/store`:
    - **A refresh record per project.** A failed ticket refresh must keep the old set and record the error and the time, but a project's first refresh can fail with no tickets cached to carry the error. So a small `ticket_refreshes` table keeps, per project, when its tickets were last fetched and the last failure since then. The `tickets` rows keep their own fetched-at and error columns too, as plan.md lists them. `pull_requests` likewise keeps the time of the last failure (`failed_at`) beside the last good fetch.
    - **Session updates are read-modify-write in one transaction.** `UpdateSession` takes a function that edits the stored row, inside one transaction that holds the write lock, so a hook process and the TUI updating one session never lose each other's changes. Every transaction begins `IMMEDIATE` for the same reason.
    - **A write that changes nothing does not bump the counter.** A claim or withdrawal that finds the request no longer held, or an update of a missing session, rolls back and leaves the change counter alone, so the TUI isn't woken for nothing.
    - **Times are Unix nanoseconds** in `INTEGER` columns, NULL when unset, so "since the latest prompt" is a plain comparison.
    - **`modernc.org/sqlite` v1.62.0.**
14. **Rules details (`rules`).** These came up while building `internal/rules`:
    - **A prompt or a resume starts every fact again.** `FactsFrom` ignores events before the mark, and resets all its facts on each prompt or resume event after it, so a caller that passes an older mark still gets "since the latest prompt". A resume opens no mid-turn window, since no prompt went in; if it carries one, Focus records a prompt event too.
    - **A new turn clears the last turn's facts.** A turn-started event (the developer typing while attached, say) clears turn-ended, a pending permission and a limit; a turn ending clears a pending permission. A crash is never downgraded by a later clean exit event, since SessionEnd and pane-died can both report one exit.
    - **Any idle prompt ends the turn**, not only one after an interrupt: the agent says it waits for input either way.
    - **The prompt window closes on any agent or tmux event**, not on Focus's own (answering or releasing a permission). With a mark but no prompt event, the window opens at the mark's time.
    - **A passed finish-signal check is recorded as an event.** `focus hook` checks the signal on Stop and on exit; when it is given, it appends a finish-signal event, and `FactsFrom` sets `FinishSignal` from it, so a later recompute (such as the TUI's) needs no second `gh` call. `PRSignal`, `PushSignal` and `DoneSignal` are the comparisons the hook makes.
    - **`FactsFrom` leaves `MarkedDone` and `PRMerged` to the caller**, who reads them from the session row and its pull request. It sets `StoppedByUser` from stop events; the caller may also OR in the session's stopped flag.
    - **A group with no sessions is Blocked: unclear**, and a Blocked group takes its first blocked session's reason. A group with a Stopped session and the rest Done is Working, as FR-040's "until then" reads.
15. **Diff parser details (`diff-parser`).** These came up while building `internal/diff`:
    - **Binary is a flag, not a status.** A binary file can also be added, deleted or renamed, so `File.Binary` sits beside `Status` (modified, added, deleted, renamed, copied, mode changed). A file whose content and mode both changed is modified, with both modes set; "mode changed" means only the mode did.
    - **`Parse` checks every hunk.** It counts each hunk's lines against its header while it scans, so malformed input fails in `Parse` with the line named, and `Hunks()` only builds lines. `Hunks()` still returns an error rather than hiding an impossible one.
    - **Text keeps a CRLF file's `\r`.** A hunk line's text is the content without git's marker and `\n`, so a file with CRLF line ends has lines ending in `\r`, and a change of line ends alone shows as a change. The diff view decides how to draw it. "\ No newline at end of file" is a line of its own kind with no line numbers.
    - **Callers pin git's flags.** A developer's gitconfig can change what `git diff` prints, so `workspace-git` passes `--src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff --submodule=short -M`. The prefixes override `diff.noprefix` and `diff.mnemonicPrefix`; `--submodule=short` overrides `diff.submodule=log` or `diff`, which print `Submodule …` lines with no `diff --git` header. Copies show only with `-C`.
    - **Only `a/` and `b/` are prefixes.** An old path must start `a/` and a new one `b/`; any other first element is an error, so a diff printed without prefixes fails instead of losing each path's first directory.
    - **Unknown header lines are errors,** not skipped, so a diff the parser doesn't understand says so instead of showing a wrong file list.
16. **Claude Code driver details (`claude-driver`).** These came up while building `internal/agent` and `internal/agent/claude`, against Claude Code 2.1.353 and its hooks reference (code.claude.com/docs/en/hooks), read on 2026-12-19:
    - **Logged in comes from `claude auth status --json`,** Claude Code's own status command, which prints `{"loggedIn": …}` and exits 1 when logged out. When it prints no such field (an older CLI), `Check` says it can't tell, with "update Claude Code" as the fix.
    - **The launch has a `--` before the first prompt:** `claude --session-id <uuid> [--model <model>] -- <prompt>`. Without it, a prompt starting with `-` is read as an option; `claude` 2.1.353 takes `--` as the end of options. `--model` is left out when the model is empty, so Claude Code uses its default. `ResumeCommand` is `claude --resume <id>`, with `--model` when the session has one, since a resume otherwise starts on the default model.
    - **A PermissionRequest's ID is made by Focus.** Claude Code sends PermissionRequest "like PreToolUse, but without `tool_use_id`", and with no other ID for the request. `ParseHook` takes `tool_use_id` if a later version sends one, and otherwise gives each call a random `focus-<24 hex>` ID. Each call is held by its own `focus hook` process, so two identical parallel requests still get two IDs.
    - **`ParseHook("", payload)` takes the event from `hook_event_name`.** The installed command is `<focus> hook claude` with no event argument; when a caller does pass an event, it must match the payload's.
    - **Three mappings the facts table doesn't spell out.** A StopFailure with an error type other than `rate_limit`, `authentication_failed` or `billing_error` (a server error, say) ends the turn, so the session shows Blocked rather than a Working that never changes (K4). A SessionEnd for `/clear` or `/resume` is no exit, since Claude Code goes on running. Notifications other than `idle_prompt` are kept as events with no kind, as are unknown hooks.
    - **Focus's hook entry is `'<focus>' hook claude`,** the absolute path in single quotes. Tool events and PermissionRequest get `"matcher": "*"`; the others take none, which matches everything. An entry is Focus's when its command is `hook claude` run by this focus binary or by any binary named `focus`, so a hook left by a focus that moved is updated in place, not duplicated, and `remove` still finds it.
    - **Removing is `HookRemover.RemoveHooksPatch`,** an interface beside `AgentDriver`, since plan.md's interface has no remove. A matcher group, an event or a `hooks` object that the removal leaves empty goes too.
    - **`SettingsPatch` carries `Err`,** since `HookPatch` returns no error: a settings file that isn't valid JSON, or whose `hooks` isn't shaped as documented, gives a patch that writes nothing. `Write` replaces the file through a rename, keeps its mode, and refuses when the file changed after it was read. The settings file is `$CLAUDE_CONFIG_DIR/settings.json` when that is set, as Claude Code reads it.
    - **`agent.Session` is the driver's own small type** (Focus's ID, the agent's session ID, the model), not `store.Session`, so drivers don't depend on the store.
    - **The summary reads only the session's own `"assistant"` entries,** skipping subagents' (`isSidechain`), other entry types that carry an assistant message (such as `api-request-blob`), non-text blocks and a last line still being written. It takes the last text block of the latest such entry, and cuts at 119 characters plus "…".
    - **Every hook payload in `testdata/hooks/` is hand-built** from the hooks reference and the R1 spike's samples. Claude Code can't sign in in the sandbox where they were written, so none is captured yet; the R1 manual check is where real ones come from (`testdata/hooks/README.md`).
17. **GitHub tracker details (`github-tracker`).** These came up while building `internal/ghcli`, `internal/tracker` and `internal/tracker/github`:
    - **`Tracker` takes a `config.Project`.** plan.md's interface names a `Project`; the tracker needs only its board and its repos' GitHub names, which `config` already holds, so there is no second project type.
    - **A ticket's repo is spelled as the config spells it,** not as GitHub returns it, so a ticket's repo always matches one of the project's repos (for dispatch, say). Repos still compare without case.
    - **A renamed repo keeps its board items.** A repo whose origin remote has its old name gets the new name from the board, so a board item also counts as the project's when the repo's own `gh issue list`, which GitHub redirects, returned its URL.
    - **The board query reads no views and no Status.** The spike read them to report sorted views; nothing in Phase 1 shows them, so each page costs less. `body` is read with the rest, since the store keeps it. Labels are read up to 20 per issue and assignees up to 10, as in the spike.
    - **`gh issue list` reads up to 500 open issues per repo** (`Tracker.Limit`), with the board or without.
    - **The single `repositoryOwner … on ProjectV2Owner` query is not used.** FINDINGS left it unconfirmed, so an owner given as `owner/number` is asked about as an organisation, then as a user, and the answer is kept for the life of the `Tracker`. A board URL saves the lookup.
    - **Errors carry their kind and their fix.** `ghcli.Error` has a `Kind` (not installed, not logged in, bad credentials, insufficient scopes, not found, rate limited, network, timeout, other), a fix to show and what gh said. A deadline that passes is `Timeout`, kept apart from `Network`. The tracker wraps each error with what it was reading (`read board acme/7: …`), and `errors.As` still finds the kind.
    - **The read-only rule is enforced, not just tested.** Every argument list goes through `readOnly`, which allows only `gh issue list`, `gh issue view` and `gh api graphql` with no `mutation` and no other method. The test checks every list the tracker built with its own deny list, apart from the guard.
    - **The filter lives in `internal/tracker`,** beside `Ticket`, so it serves any tracker. `Unassigned` is a flag beside the chosen assignees, so a login named "unassigned" can't clash with it.
