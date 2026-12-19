# focus doctor, and focus hooks install and remove for Claude Code

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J0, US12.1, US12.2, FR-032, FR-043, FR-044, US5.3, Edge cases (an agent isn't installed or isn't logged in); `specs/001-focus-v1/plan.md`, Commands (`focus doctor`, `focus hooks install`, `focus hooks remove`), Key decisions K12, Risks R7, R8 and R10. Reference: `spikes/FINDINGS.md` (proposed change 8, the `read:project` scope).

## What to build

- **`internal/core`: `Doctor(ctx, cfg)`** returns a list of checks, each with a name, status (ok, warning or missing), detail and the exact fix:
  - git installed;
  - tmux installed and 3.3 or later (`brew install tmux`);
  - `gh` installed and logged in (`gh auth login`), and, when any project has a board, the `read:project` scope: from the `Token scopes:` line of `gh auth status`, or a probe query when there is no such line (`gh auth refresh -s read:project`);
  - Claude Code installed and logged in, through the driver's `Check`;
  - Focus's hooks present in `~/.claude/settings.json` (`focus hooks install`), and pointing at this binary's path, so a moved binary is caught;
  - a config file that loads, with each validation error from `config` as a row.
  It leaves out Codex, terminal-notifier and the Automation permission, which come in Phase 2.
- **`focus doctor`** prints the checks as a table and exits 1 if any is missing. The TUI's first-run screen shows the same list.
- **`focus hooks install`** shows the driver's `SettingsPatch` (the file, what is added, and that existing hooks stay), asks `Add Focus's hooks? [y/N]`, then writes the file through a temporary file and a rename, after saving a backup beside it (`settings.json.focus-backup`). `--yes` skips the question for scripts. If the user declines, it says that Blocked may show late or not at all (J0.3).
- **`focus hooks remove`** shows what goes, asks, and removes only Focus's entries.
- The settings path is a parameter (from `HOME`), so tests never touch the real file.

## Acceptance criteria

- [ ] `Doctor` tests with a fake command runner cover each check's ok, warning and missing case, and the fix text for each.
- [ ] The scope check is tested with recorded `gh auth status` output that has `read:project`, output without it, and output with no scopes line (probe).
- [ ] `focus hooks install` tests: a decline writes nothing and prints the warning; acceptance writes the patch and the backup; running it again changes nothing and says so; the user's own hooks for the same events stay.
- [ ] `focus hooks remove` removes only Focus's entries, and a file with none says so.
- [ ] A settings file that isn't valid JSON is never overwritten; the command says what is wrong.
- [ ] `scripts/check.sh --unit` passes.
