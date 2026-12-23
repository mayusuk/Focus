# Record Claude Code and Codex sessions started outside Focus from their hooks, with state, output and terminal

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US8.1, US8.2, FR-011, FR-012, FR-036, Session state rules, What works per session origin; `specs/001-focus-v1/plan.md`, K4, K13, K14, Data and state (`outside_sessions`). Plan decisions 5, 6, 7, 8 and 10.

## What it builds on

- `focus hook <agent>` returns at once when `FOCUS_SESSION` is unset (`hookAgent` in `cmd/focus/hook.go`; Phase 1 plan, decision 8). This task replaces that.
- The drivers' `ParseHook` and `Summary` work without a Focus session. `rules.FactsFrom` and `rules.Decide` take plain events.
- Table `outside_sessions` exists and is empty; no code reads it. The `events` table belongs to `sessions`, so it can't be used here.

## What to build

- **Record a call with no `FOCUS_SESSION`,** when Focus's database exists; otherwise do nothing and create nothing. A call with a `FOCUS_SESSION` Focus doesn't know stays ignored, as now.
- **Never in the way.** Such a call prints nothing on stdout or stderr, exits 0 even on an error (which goes to `focus.log`), holds no permission request, uses no network, and gives up when the database stays locked for more than a second.
- **The agent's process and terminal,** in a package of its own behind an interface. From the hook's parent upwards, find the agent's process, past any shell that ran the hook, and its tty. No tty means no record (decision 6). Store the process ID with its start time, so that a reused ID isn't taken for it, the tty, the terminal's name and bundle ID, and iTerm2's session ID, as `tui.DetectTerminal` reads them from the environment. Read them when the row is made and when the agent's process changes, not at every call.
- **The folder** the session works in, its git worktree's top folder, the main checkout that worktree belongs to, and the branch: read from git when the folder changes, and the branch again when a turn ends. A folder outside git is recorded too.
- **The state,** recomputed from facts by the same rules as any session (K14). Keep the events the rules need since the latest turn began, and prune older ones. There is no finish signal, no stop and no mark-done, so only Working, Blocked and its reasons can show. Store what it waits on, its summary from the transcript, and the agent's last message as its latest output. Don't store raw payloads, tool results or earlier prompts (decision 10).
- **The end.** A `SessionEnd` that is an exit deletes the row (decision 8). `/clear` and `/resume` give the same process a new session ID: the new row replaces the old one, and keeps its link to a ticket.
- **Store functions** to upsert, read, list and delete, each moving the change counter only when something the developer sees changed: tool events in a busy session must not reload the TUI each time.
- The hooks installed stay as they are. No `SessionStart` (decision 5).

## Acceptance criteria

- [ ] From one table, for both agents' recorded payloads: a prompt, tools, a question, a permission and its answer, a limit, an interrupt and an exit give the right state, reason and waiting text.
- [ ] No tty among the ancestors: no row. Tested with made-up process trees, one with a login shell between the hook and the agent included, and with a process that ends while it is being read.
- [ ] A permission request outside Focus is recorded, and the hook returns at once with no output.
- [ ] Every failure exits 0 with empty stdout and stderr: a missing, locked, damaged or newer database, a payload that isn't JSON, git failing, and the process look-up failing.
- [ ] Without a database, no file or folder is made.
- [ ] A call for a session Focus started is handled exactly as before, and no outside row is made for it, nor for a call whose `FOCUS_SESSION` is unknown.
- [ ] `/clear` and `/resume` leave one row, with the link.
- [ ] The database holds no more of the payloads than decision 10 lists: a marker put in a tool's result is nowhere in the file.
- [ ] A hundred tool events in a row move the change counter at most once, and a call takes under 100 ms in the median on a developer's machine, measured as `focus status`'s test does, with its allowance for CI.
- [ ] The migration keeps every row of an existing database.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
