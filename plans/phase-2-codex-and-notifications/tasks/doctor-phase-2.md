# focus doctor for Codex, notifications and the terminal; focus hooks for both agents; the first-run screen

Part of plan `phase-2-codex-and-notifications`. Sources:

- `specs/001-focus-v1/spec.md`: J0 (steps 2 to 4), US5.3, US12.1 and US12.2, FR-032, FR-043, FR-044.
- `specs/001-focus-v1/plan.md`: Commands (`focus doctor`, `focus hooks install`, `focus hooks remove`), Key decision K12, Risks R6, R7 and R10.

References:

- `internal/core/doctor.go`, `cmd/focus/doctor.go`, `cmd/focus/hooks.go` and `internal/tui/projects.go` as Phase 1 built them, and Phase 1 plan decisions 25 and 29.
- `spikes/FINDINGS.md`: changes 4 and 7.
- This plan's decisions 2, 3, 7, 8, 15 and 16.

## What to build

- **`core.Doctor` rows.** Phase 1's rows stay in their order. Then come:
  - **Codex rows**, through `codex.Driver.Check` as Claude's come through its own: `Codex`, `Codex login` (only when installed) and `Codex hooks`. The hooks row says how to trust the hooks in `/hooks` when Focus can't tell (decision 7). A version before 0.124 is missing, with the update fix.
  - **Required agents.** Whether an agent's problems are missing or warnings follows decision 8, which replaces Phase 1's "Claude Code always required". So does the exit code.
  - **`Notifications`**: terminal-notifier found (with its path and version), or a warning that Focus falls back to notifications with no click action and no grouping, with the fix `brew install terminal-notifier` (decision 15).
  - **`Terminal`**: the configured terminal and whether it is installed. iTerm2 configured but missing is a warning that clicks open Terminal.app (decision 3).
  - **`Automation`**: `terminal.CheckAutomation` for the terminal Focus runs in (from `TERM_PROGRAM`), or the configured one when run elsewhere. `focus doctor` first prints that macOS may ask for permission. -1743 is a warning with the System Settings fix (decision 2). The check is skipped, with a row saying so, when stdout isn't a terminal, so CI and scripts never trigger a prompt.
- **`focus doctor --notify`** posts the test alert (`notify.Test`) and asks "Did a notification from Focus appear? [y/N]". A no names the fix: allow terminal-notifier in System Settings, Notifications, and check Do Not Disturb. Without the flag, no alert is posted.
- **`focus hooks install` and `remove`** work for both agents (decision 16). Each agent's change is shown and asked about in turn, `--yes` answers both, and `--agent claude|codex` picks one. An agent that isn't installed is skipped with a line saying so. Codex's `hooks.json` gets the same backup, symbolic-link and refusal handling as Claude's `settings.json`. After a Codex install, print "Open Codex and run /hooks once to trust Focus's hooks."
- **First run** (J0, US12.1, US5.3). The Projects view's first-run lines come from the same `core.Doctor`. They name a missing or logged-out agent the config uses, and Codex's trust step. Its "install hooks" action installs both agents' hooks with the same confirmation, as `focus hooks install` does.

## Acceptance criteria

- [ ] `core.Doctor` table tests, with fake runners, cover:
  - Codex missing, too old, logged out, hooks missing and trust unknown;
  - only Claude installed with no Codex in the config (exit 0), and Codex named in the config but missing (exit 1);
  - terminal-notifier present and missing;
  - iTerm2 configured and missing;
  - Automation allowed, denied (-1743), and skipped with no terminal.
- [ ] `focus hooks install` and `remove` tests in a temporary `HOME` and `CODEX_HOME`: both agents; `--agent codex`; declining one and taking the other; Codex not installed; Codex's backup file; applied twice.
- [ ] `focus doctor --notify` with a stub notifier: y, n and end of input.
- [ ] teatest snapshots of the first-run screen with Codex rows.
- [ ] `scripts/check.sh --unit` passes.
