# focus doctor checks terminal-notifier and the Automation permission, and sends a test notification on request

Part of plan `phase-2-codex-and-notifications`. Source: `specs/001-focus-v1/plan.md`, Commands (`focus doctor`: "terminal-notifier"), Risks R3, R4 and R10; `specs/001-focus-v1/spec.md`, J0 step 2, FR-039, FR-043, US12.1. References: `spikes/FINDINGS.md` (changes 4 and 7). Plan decisions 1, 3 and 11.

## What to build

- **terminal-notifier row:** found on `PATH` with its version, or a warning: "Notifications will have no click action and won't group. Install with `brew install terminal-notifier`." Missing terminal-notifier is a warning, not a failure, since Focus still works and the AppleScript fallback still notifies.
- **Automation row:** run one harmless Apple event against the configured terminal (for example `tell application "Terminal" to get name`, or iTerm2's equivalent when it is installed), saying first that macOS may ask. On -1743, a warning with the fix: System Settings, Privacy & Security, Automation. This row is skipped with a line saying why when doctor runs without a GUI session (as in CI or over SSH), so doctor never hangs on a prompt.
- **Main terminal row:** which terminal a click opens Focus in, and "iTerm2 isn't installed: Focus will open in Terminal.app" when that fallback applies.
- **`focus doctor --notify`:** posts one test notification in Focus's group through the real notifier, with a click that runs `focus open` for no session (which only raises a running Focus), and asks the developer whether it appeared; a "no" prints where to allow notifications for terminal-notifier (System Settings, Notifications) and that Do Not Disturb holds them back. Plain `focus doctor` never posts.
- **The Projects view's first-run checks** show the same rows through the same code.

## Acceptance criteria

- [ ] Doctor tests with fake runners: terminal-notifier present and missing; Automation allowed, denied (-1743) and skipped without a GUI session; iTerm2 configured but missing.
- [ ] `--notify` tests with a stub notifier: posts once with the right group, asks, and prints the right advice for yes and no; plain doctor posts nothing.
- [ ] Missing terminal-notifier alone doesn't make doctor fail.
- [ ] `scripts/check.sh --unit` passes.
