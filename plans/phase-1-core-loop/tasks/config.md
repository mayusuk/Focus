# Load config.toml and workflow files, and resolve the data directory

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Configuration, Data and state, Source layout (`internal/config/`); `specs/001-focus-v1/spec.md`, FR-001, FR-008 (base branch per repo), FR-009, FR-023, FR-034, FR-045.

## What to build

Package `internal/config`.

- **Data directory.** `Dir()` returns `$FOCUS_HOME` when set, otherwise `~/Library/Application Support/Focus` (on Linux, `$XDG_CONFIG_HOME/focus`, so the code stays portable). Helpers give the paths of `config.toml`, `workflows/`, `focus.db`, `worktrees/` and a log file. Nothing is ever written inside a repository.
- **`config.toml`** as plan.md's Configuration example shows it, parsed with `github.com/BurntSushi/toml`:
  - `[defaults]`: `agent` (default `claude`), `model`, `editor` (default `$EDITOR`, then `nvim`), `terminal` (kept for Phase 2; parsed, not used).
  - `[attached]`: `detach_window_ms` (default 500) and `detach_key` (default `ctrl-]`). These live here until Phase 4's `keymap.toml` takes them over.
  - `[[project]]`: `name` (unique), `agent` and `model` (fall back to `[defaults]`), `workflow` (optional), `tracker = { kind = "github", board = "..." }`, `repos = [{ path, base }]`. `path` expands `~`; `base` defaults to `main`. `board` accepts `owner/number` or the board's full URL (`https://github.com/orgs/<org>/projects/<n>` or `https://github.com/users/<login>/projects/<n>`); the parsed form records the owner, the number, and whether the owner is known to be an organisation or a user.
  - Each repo's GitHub `owner/name` is not in the file; it comes from the repo's `origin` remote, read through `git remote get-url origin`, and is cached on the loaded value. Both SSH and HTTPS remote URLs parse.
- **Workflow files** `workflows/<name>.md`: TOML front matter between `---` lines (`finish` = `pr` (default), `push` or `done`; `auto_start` default false; `max_sessions` default 1), then the first-prompt template. Fields: `{{ticket.repo}}`, `{{ticket.number}}`, `{{ticket.title}}`, `{{ticket.body}}`, `{{ticket.comments}}`, `{{note}}`. An unknown field is a load error. `Render(ticket, note)` fills them in. An empty note removes its line rather than leaving a blank paragraph. A project with no `workflow` uses a built-in default: plan.md's `ship-feature` example text, with `finish = "pr"`. A workflow with `finish = "done"` must contain `focus done` in its text, or loading warns (plan.md: its prompt "ends with 'When finished, run `focus done`.'").
- **Validation** returns every problem at once, each with the file, the project and what to fix: a missing repo path, a path that isn't a git repo, a duplicate project name, an unknown agent, an unknown workflow, a bad board value, or a bad `finish` value. A missing `config.toml` is not an error: it is "no projects", which the Projects view handles (FR-045).
- **Where sessions run** (FR-034): a constant `Host = "this Mac"` used by later tasks, in one place.

## Acceptance criteria

- [ ] Table tests load plan.md's two example projects (from `testdata/`, with temporary git repos in place of the paths) and check every field, including defaults.
- [ ] Both board forms parse, and a bad one gives an error that names the project.
- [ ] Every validation case above has a test. Errors are collected, not returned one at a time.
- [ ] Workflow tests cover front-matter defaults, every template field, an empty note, an unknown field, and the built-in default.
- [ ] `FOCUS_HOME` is honoured, and no test reads or writes the real data directory.
- [ ] `scripts/check.sh --unit` passes.
