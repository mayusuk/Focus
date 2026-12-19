# SQLite state store in WAL mode with the Phase 1 schema and a change counter

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Data and state, Key decisions K10 and K14, Source layout (`internal/store/`); `spikes/r1-permission-hold/store.go` as the reference for the requests table.

## What to build

Package `internal/store`, using `modernc.org/sqlite` (pure Go, no cgo).

- **Open** `focus.db` in write-ahead mode, with a busy timeout (at least 5 s) and foreign keys on. Short-lived `focus hook` processes and the TUI write at the same time, so every write is one short transaction.
- **Migrations:** a numbered list applied in order, recorded in `PRAGMA user_version`. A newer database than the binary knows is refused with a clear error, not opened.
- **Tables** as plan.md's Data and state lists them, with the columns Phase 1 needs. Later phases add columns through migrations.
  - `sessions`: id (Focus's own, also `FOCUS_SESSION`), project, repo path, repo `owner/name`, ticket number and title, group id (nullable; Phase 3), agent, model, the agent's own session ID, origin (`focus` in Phase 1), host, tmux target, worktree path, branch, base branch, state, reason, last output, summary, prompt mark (time, pushed head, local head), PR number and URL, stopped flag, done flag, archived flag (Phase 3), created, updated.
  - `events`: id, session, time, source (`agent`, `tmux` or `focus`), kind, details as JSON.
  - `tickets`: project, repo, number, title, body, author, labels, assignees, state, URL, created, position, fetched-at, error.
  - `pull_requests`: repo, branch, number, URL, state, head SHA, merged, checks as JSON, review state, fetched-at, error.
  - `requests`: id (the agent's request or tool-use ID), session, kind (`permission`), payload, status (`held`, `allowed`, `denied`, `released`), answer note, held-at, answered-at.
  - `ui`: the running TUI's pid, a heartbeat time, and whether it is in front. Phase 2 adds the other fields FINDINGS change 3 lists.
  - `outside_sessions`: create the table now, empty, so Phase 4 needs no reshaping.
- **Change counter:** one integer that every write bumps in the same transaction. `Changes()` reads it cheaply, and the TUI polls it four times a second (K10).
- **Queries** that later tasks need, kept small and named: insert and update a session; append an event; events for a session since a time; list sessions by project, not archived; upsert tickets for a project (replacing that project's set atomically, and keeping the old set with an error on failure); upsert a PR by branch; request insert, conditional claim (`UPDATE … WHERE status = 'held'`), withdraw, and list held requests by session.

## Acceptance criteria

- [ ] Tests open a database in `t.TempDir()`, apply the migrations, and check `user_version`. A database from a newer binary is refused.
- [ ] A concurrency test writes from several goroutines with separate connections (as separate processes would) and loses no rows and no counter bumps. It passes under `-race`.
- [ ] Every write bumps the change counter exactly once, and reads don't bump it.
- [ ] The request claim is atomic: of two claims racing on one held request, exactly one succeeds.
- [ ] A failed ticket refresh keeps the previous tickets and records the error and the time.
- [ ] `go build` needs no cgo (`CGO_ENABLED=0 go build ./...` passes).
- [ ] `scripts/check.sh --unit` passes.
