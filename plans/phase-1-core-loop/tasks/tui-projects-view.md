# Projects view with counts, and the first-run screen for missing tools and no projects

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J0, J1.1, US12.1, US12.3, US12.4, FR-001, FR-002, FR-043, FR-045, Views (Projects); `specs/001-focus-v1/plan.md`, Technical context (Editor), Commands (`focus doctor`). See plan.md decision 11.

## What to build

- **Projects view:** every configured project, one row each, with its counts of working, blocked (with failed shown, such as `3 (1 failed)`), ready for review, and backlog (FR-002). The backlog count says "loading" until the first fetch, and "stale" with the error's age when the last fetch failed. Enter opens the Project view. The "Other sessions" section for outside sessions is Phase 4; nothing shows for it now.
- **First run and on request:** when `Doctor` reports anything missing, a panel above the projects lists each problem with its fix (FR-043). The `doctor` action reruns the checks. A missing hook install offers the `hooks-install` action, which shows the same change and question as `focus hooks install` inside the TUI. Declining shows that Blocked may show late or not at all.
- **No projects** (no `config.toml`, or no `[[project]]`): the view shows a short example of one `[[project]]` block and the file's path, and offers `e` to open it in the editor (FR-045, US12.3). If the file doesn't exist, Focus creates it with a commented example first.
- **`internal/editor`:** `Open(file, line, readOnly)` runs `$EDITOR` (from the config's `editor`, then `$EDITOR`, then `nvim`). It adds `+<line>` and `-R` for editors that take them (vim, nvim). Bubble Tea is suspended (`tea.ExecProcess`) while the editor runs. When the editor exits, the config is reloaded, and the new project shows with its counts (US12.4). A config with errors shows them in the panel instead of the projects.

## Acceptance criteria

- [ ] teatest snapshots: two projects with counts (one with failed sessions, one with a stale backlog); a doctor panel with two problems; the no-projects screen.
- [ ] Taking the editor offer with `EDITOR` set to a test script that writes a project block brings the project into the list after the script exits.
- [ ] A config error after editing shows the error rows, not a blank view.
- [ ] `editor.Open` tests check the argv for nvim, vim and an unknown editor, with and without a line and read-only.
- [ ] `scripts/check.sh --unit` passes.
