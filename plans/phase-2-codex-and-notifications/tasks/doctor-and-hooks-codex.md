# focus doctor and focus hooks install and remove for Codex, with the /hooks trust step

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Commands (`focus doctor`, `focus hooks install`, `focus hooks remove`), Key decisions K12, Risks R6, R7 and R8; `specs/001-focus-v1/spec.md`, J0 steps 2 to 4, FR-032, FR-043, FR-044, US5.3, US12.1, US12.2. Plan decisions 13 and 15.

## What to build

- **`focus doctor`:** the Codex row group, beside Claude Code's, from `codex.Driver.Check`: installed, version (0.124 or later, else the upgrade fix), logged in, Focus's hooks installed and pointing at this binary, and hook trust. Trust shows as unknown with the `/hooks` instructions until a Focus-started Codex session has sent a hook event (read from the `events` table); then it shows as seen. A missing Codex is a warning, not a failure, when Claude Code is ready, since a developer may use one agent only; with neither agent ready, doctor fails. The doctor timeout bounds Codex's check as it bounds Claude's (follow-up decision D6 in #131).
- **`focus hooks install`:** shows and asks for each installed agent's patch in turn (Claude Code's `settings.json`, then Codex's `hooks.json`, and any Codex config change the patch carries), applying only what the developer accepts. `--yes` accepts all. Skipped agents are named in the output with how to install later. After Codex's hooks are written, it says: "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries." An agent that isn't installed is skipped with a line saying so.
- **`focus hooks remove`:** the same for removal, for both agents.
- **The Projects view's `focus hooks install` path** (the first-run screen) offers the same per-agent choice, through the same code.
- **Backups:** each changed file gets the same backup beside it that Claude's settings get today.

## Acceptance criteria

- [ ] Doctor tests with fake runners and a temporary `CODEX_HOME`: Codex missing with Claude ready (warning, exit 0), neither ready (failure), Codex 0.123 (refused with the fix), logged out, hooks missing, hooks for another binary, trust unknown, trust seen.
- [ ] Hooks command tests: install both, accept one and decline the other, `--yes`, a second install changes nothing, remove takes out only Focus's entries from both files and leaves the developer's own, Codex not installed is skipped and named.
- [ ] The trust message is printed after Codex's hooks are installed, and not when they were declined.
- [ ] TUI test: the first-run screen's hooks install offers both agents.
- [ ] `scripts/check.sh --unit` passes.
