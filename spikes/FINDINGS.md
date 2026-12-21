# Phase 0 findings: R1 to R5

This page summarises the five Phase 0 spikes for the owner. Each spike's own `FINDINGS.md` has the full evidence. Phase 0 is done when "each spike has a working throwaway demo, or the plan changes" ([plan.md, Delivery phases](../specs/001-focus-v1/plan.md#delivery-phases)). Each spike has a working demo, and all five call for changes to the plan, listed below for the owner to accept or reject. R1, R3 and R4 work only with those changes. R2 and R5 work as the plan describes, but their changes (6 and 8, and parts of 9) still add detail to the plan, and each of 6 and 8 carries an owner decision. This task does not edit `plan.md` or `spec.md`.

Collected on 2026-12-17 from the spikes as merged (PRs #12, #14, #16, #18 and #19). Every spike PR passed the CI `test` job.

## Results

None of the owner's manual checks has been run yet. So for R1, R3 and R4, which need real agents, notifications or GUI terminals, the result is **provisional**: it rests on unit tests, documentation and CI, not on a live run.

| Risk | Question | Result | Manual check run | Findings |
| --- | --- | --- | --- | --- |
| R1 | Can `focus hook` hold an agent's PermissionRequest hook for minutes, answer it late with allow or deny, and release it on attach so the agent's own dialog appears? | **Works with changes** (provisional). Hold, answer, release and clean-up work in tests. K7 stands, but the hook must be installed with an explicit long `timeout`. No live agent has been run, and Codex's side is undocumented here. | No (0 of 2: Claude Code, Codex) | [r1-permission-hold/FINDINGS.md](r1-permission-hold/FINDINGS.md) |
| R2 | Can a tmux key table on a private server pass the first Ctrl-C to the agent and turn a second one within 500 ms into a detach the agent never sees? Does Ctrl-] detach? | **Works.** tmux's repeat timer plus a one-shot key table does it, with no helper process. CI proves it with a real `tmux attach` on a pty and a fake agent. | No (0 of 2: iTerm2, Terminal.app) | [r2-ctrl-c-detach/FINDINGS.md](r2-ctrl-c-detach/FINDINGS.md) |
| R3 | Does a terminal-notifier click run `focus open`, raising the TUI's window at the right session in iTerm2 and Terminal.app, or opening Focus in a new iTerm2 window? | **Works with changes** (provisional). Raise and open logic, argument building and quoting are tested, and the Terminal.app scripts compile. Nothing was clicked or raised on screen. Changes: a Terminal.app fallback when iTerm2 is missing, more `ui` fields, and an Automation permission check. | No (0 of 5) | [r3-notification-click/FINDINGS.md](r3-notification-click/FINDINGS.md) |
| R4 | Does focus reporting tell Focus when its window is in front, in iTerm2, in Terminal.app and through tmux? If not, can macOS say which window is in front? | **Works with changes** (provisional). Through tmux, focus events reach the program and the client hooks (CI). The macOS fallback works for the front app (about 10 ms, no permission). Changes: Bubble Tea v2 needs Go 1.26, and the fallback becomes a requirement unless Terminal.app turns out to report focus. | No (0 of 2: iTerm2, Terminal.app) | [r4-focus-events/FINDINGS.md](r4-focus-events/FINDINGS.md) |
| R5 | Does `gh api graphql` return a Projects board's items in the order the board shows them? | **Works** (pending one live run). `items(orderBy: {field: POSITION, direction: ASC})` is the board's manual order. A view with a sort shows a different order, which no API returns. The plan stands, with small additions to configuration and `focus doctor`. | No (0 of 1) | [r5-board-order/FINDINGS.md](r5-board-order/FINDINGS.md) |

## Proposed plan changes

Each change names the section of [`specs/001-focus-v1/plan.md`](../specs/001-focus-v1/plan.md) it touches, what that section says now, and what the spikes suggest it should say. They are proposals: the owner decides, and edits `plan.md` (and `spec.md`, where noted). Items marked **owner decision** need a choice, not just wording.

### 1. Go 1.26 for Bubble Tea v2 (R4) — owner decision, decided

- **Sections:** Technical context ("Language", "Terminal UI"); Key decisions K1.
- **Now:** "Go" and "Go with Bubble Tea v2 (*decided*)". `go.mod` says `go 1.25`.
- **Should say:** Go 1.26 or later. Every Bubble Tea v2 release up to v2.4.1 (import path `charm.land/bubbletea/v2`) declares `go 1.26.0`. K1 itself stands. Phase 1 raises `go.mod`, and with it CI's Go version (CI reads it from `go.mod`), before importing Bubble Tea.
- **Decided (2026-12-18):** the owner chose Go 1.27.5 ([#11](https://github.com/mayusuk/Focus/issues/11)). `go.mod` now says `go 1.27.5`, so CI builds with it too, and `plan.md`'s "Language" row says so. Phase 1 no longer needs to raise `go.mod` before importing Bubble Tea.

### 2. The front-window fallback is a requirement (R4)

- **Sections:** What changed from the first plan, "Notifications" row; Technical context, "Terminal UI"; Risks, R4.
- **Now:** "A front-state flag from terminal focus events"; "its focus reporting tells Focus when its window is in front"; R4's fallback is "ask macOS which window is in front".
- **Should say:** "A front-state flag from terminal focus events where the terminal reports them (checked at start with DECRQM for mode 1004), and otherwise from macOS's front app and tab: `lsappinfo` for the app, and `osascript` for the tab, with the Automation permission. The fallback is checked just before a notification is sent, not polled." This holds unless the owner's R4 check shows that Terminal.app reports focus for app, window, tab and Space switches. While attached, the private tmux server sets `focus-events on`, and `focus hook tmux` records `client-focus-in` and `client-focus-out` (tmux 3.3 or later).

### 3. More fields in the `ui` table (R3, R4)

- **Section:** Data and state, `focus.db` table `ui`.
- **Now:** "The running TUI's process, its window, and whether it is in front".
- **Should say:** the TUI's pid; a heartbeat time, so a dead or reused pid never gets a raise; the terminal's app (`TERM_PROGRAM`) and bundle ID; its tty; for iTerm2, the session UUID (the part of `ITERM_SESSION_ID` after the colon, not the `wNtNpN` index, and never taken from inside tmux, where it can be left over from another tab); whether focus reporting is available; and the front state with its source (focus event, tmux hook or fallback).

### 4. The Automation permission (R3, R4) — owner decision

- **Sections:** Risks (a new row); Interfaces, Commands, `focus doctor`; K12 or onboarding.
- **Now:** not mentioned. `focus doctor` "checks agents and logins, `gh`, tmux, terminal-notifier and hook trust".
- **Should say:** raising a window (R3) and the front-tab fallback (R4) both drive iTerm2 or Terminal.app through AppleScript. On first use macOS asks whether the responsible app may control the terminal. From a notification click that is expected to be terminal-notifier; from the TUI it is the terminal itself. A denial fails with error -1743. `focus doctor` runs one harmless event (for example `osascript -e 'tell application "Terminal" to get name'`), says first that it may prompt, and on -1743 says where to change it (System Settings, Privacy & Security, Automation). Onboarding mentions the prompt.
- **Owner decision:** what Focus does when Automation is denied and the fallback knows only that the terminal app is in front, not which tab. The R4 spike suggests sending the notification, since a missed notification is worse than an extra one.

### 5. Install the PermissionRequest hook with a long timeout (R1)

- **Sections:** Key decisions K7 and K12; Risks, R1.
- **Now:** K7: "`focus hook` holds the PermissionRequest hook … until you answer in the panel, then prints allow or deny. Attaching releases it". K12 says nothing about timeouts. R1's fallback is "send the dialog's keys through the pane".
- **Should say:** K12 installs the PermissionRequest hook with an explicit `"timeout": 3600` (seconds). Claude Code's documented default for command hooks is 600 s, which is too short for a hold of more than 10 minutes. `focus hook` releases the request itself a few minutes before the timeout, so the agent never kills the hook and the developer gets the native dialog, not a lost request. Held requests are keyed by request ID, not session, because one session can hold several at once (parallel tool calls, subagents). Each panel answer is bound to a request ID, and an answer is refused when nothing is held, so a late answer can never approve the session's next request. Release is exit 0 with no output: on attach, on the hold deadline, on a signal, or when the parent agent goes away. A payload the hook cannot read exits non-zero without holding anything. A deny always carries a message, because that is what the model sees. R1 stays open for Codex until its manual check is run: if Codex cannot hold for minutes, or a release does not bring its dialog back, the dialog-keys fallback becomes a plan change for the owner.

### 6. Attach and detach through tmux's repeat timer (R2) — owner decision

- **Sections:** Key decisions K5; Configuration, `keymap.toml` `[attached]`; Risks, R2.
- **Now:** K5: "The first Ctrl-C reaches the agent; a second within half a second detaches. Ctrl-] also detaches." Configuration: `detach = "ctrl-c ctrl-c"`, `detach_window_ms = 500`, `detach_key = "ctrl-]"`.
- **Should say:** the private server's config sets `prefix None`, unbinds the prefix and root tables, and binds the first Ctrl-C as a repeatable root key (`bind -r -n C-c send-keys C-c \; switch-client -T focus-ctrl-c`) and the second as a repeatable `focus-ctrl-c` key that detaches. `repeat-time` (and `initial-repeat-time` on tmux 3.5+) comes from `detach_window_ms`, and `bind -n <detach_key> detach-client` from `detach_key`. No helper process, shell or timestamps are involved. `repeat-time` is used for nothing else. `detach_key` stays configurable because on some keyboard layouts (German, French) Ctrl-] is hard to type.
- **Owner decision:** the agents' own double Ctrl-C. Claude Code exits on two Ctrl-C presses within its own window. Two presses further apart than 500 ms, but within Claude's window, both reach Claude and may make it quit. The spike did not measure Claude's or Codex's window. Options: raise the `detach_window_ms` default above the agents' windows, or show "Ctrl-C again to return to Focus" in the status bar after the first press, or both.

### 7. terminal-notifier and the notification click (R3) — owner decision

- **Sections:** Key decisions K11; Technical context, "Notifications"; Risks, R3 and R10; Configuration, `terminal`.
- **Now:** K11: "terminal-notifier with one group … AppleScript notifications, kept as a fallback without click actions". Configuration: `terminal = "iterm2"   # where a notification click opens Focus`.
- **Should say:**
  - The click command names the `focus` binary and the data paths by absolute path, shell-quoted, with its output sent to a log file. terminal-notifier's `-execute` runs from launchd, so its `PATH`, working directory and `TMPDIR` cannot be relied on. Focus never passes `-ignoreDnD`, `-sender` or `-activate`.
  - Add a risk: terminal-notifier still uses `NSUserNotification`, which Apple deprecated in macOS 11, and the project appears little maintained (not checked; see Open items). If the owner's check shows clicks don't run reliably on macOS 26, the likely replacement is a small signed helper on `UNUserNotificationCenter`, shipped by the Homebrew tap. That would be a plan change; the spike did not adopt it.
  - `focus doctor` cannot query notification permission from the command line. It checks that terminal-notifier is on `PATH`, posts a test alert in the `focus` group, and asks whether it appeared.
- **Owner decision:** when `terminal = "iterm2"` but iTerm2 is not installed, open Focus in Terminal.app instead of failing. FR-039 says only "iTerm2 by default", and the spike already does this. Any AppleScript that names iTerm2 fails to *compile* where iTerm2 is not installed, so Focus must check `/Applications/iTerm.app` and `~/Applications/iTerm.app` before running one.

### 8. Board configuration, scope and filtering (R5) — owner decision

- **Sections:** Key decisions K9; Configuration, `tracker`; Interfaces, Commands, `focus doctor`.
- **Now:** K9: "`gh` with `--json`, and `gh api graphql` for board order; cached". Configuration: `tracker = { kind = "github", board = "acme/7" }   # the Projects board sets the order`.
- **Should say:**
  - Board order is the project's manual order (`items(orderBy: {field: POSITION, direction: ASC})`, 100 items a page). A view that is sorted shows a different order, and no API returns a view's order. A grouped or board view keeps position order within each group or column.
  - `board` also accepts the board's full URL (`https://github.com/orgs/<org>/projects/<n>` or `…/users/<login>/projects/<n>`). The URL says whether the owner is an organisation or a user, which saves a lookup.
  - Reading a board needs the `read:project` scope, which `gh auth login` does not grant by default. `focus doctor` checks the `Token scopes:` line of `gh auth status`, or sends one probe query when there is no such line (fine-grained or app tokens), and names the fix: `gh auth refresh -s read:project`. The no-board fallback, `gh issue list` merged newest first, needs no extra scope.
- **Owner decision:** FR-003's "from all of the project's repositories" becomes "the board's open issues, limited to the project's repos". Issues in a project repo that are not on the board don't show, and drafts and pull requests on the board are dropped. This matches "the board sets the order", but it is a reading of `spec.md` that the owner should confirm.

### 9. Testing strategy (R1, R2, R4, R5)

- **Section:** Testing strategy.
- **Now:** Contract tests use "recorded hook payloads" and "recorded `gh` JSON"; Integration runs "real tmux on a throwaway socket running `test/fakeagent`"; TUI tests use teatest.
- **Should say (additions):**
  - Integration tests attach a real `tmux attach` client through a pseudo-terminal, so keys and focus events pass through tmux's key tables as a developer's do (R2, R4). `github.com/creack/pty` can replace the spikes' standard-library pty code. Every pty process runs in its own process group, and its clean-up never waits without a limit (the R4 spike's first CI run hung on exactly this).
  - A test loads the rendered tmux config and checks `show-messages` for errors on the supported tmux versions, since a config error opens a message pane on attach that swallows keys (R2).
  - The hook payloads and `gh` JSON in the spikes' `testdata/` were written by hand from documentation. The owner's manual checks capture real ones, which replace them before Phase 1's contract tests rely on them (R1, R5, and R8 in Risks).

## Inputs for Phase 1

What each Phase 1 package should start from. Spike code stays throwaway: Phase 1 rebuilds it in the real package, with the spike as the reference.

### `internal/host/tmux` (R2, R4)

Private server config, merged from [r2-ctrl-c-detach/tmux.conf](r2-ctrl-c-detach/tmux.conf) and [r4-focus-events/tmux.conf](r4-focus-events/tmux.conf). `<focus>` stands for the absolute path of the `focus` binary, where the spikes call their own stand-ins (`status.sh`, the R4 hook script); the arguments to `focus hook tmux` are illustrative:

```tmux
set -g prefix None
set -g prefix2 None
unbind -a -T prefix
unbind -a -T root
set -g remain-on-exit on
set -s escape-time 10
set -g status-interval 1
set -g status-right "#(<focus> status)"
set -g focus-events on

set -g repeat-time 500                 # detach_window_ms
set -gq initial-repeat-time 500        # tmux 3.5+; -q keeps older versions quiet
bind -r -n C-c send-keys C-c \; switch-client -T focus-ctrl-c
bind -r -T focus-ctrl-c C-c detach-client
bind -n C-] detach-client              # detach_key

set-hook -g client-focus-in  "run-shell -b \"<focus> hook tmux client-focus-in '#{client_name}' '#{pane_id}'\""
set-hook -g client-focus-out "run-shell -b \"<focus> hook tmux client-focus-out '#{client_name}' '#{pane_id}'\""
```

- Both Ctrl-C bindings must be `-r`. Without the repeat timer, a key typed after one Ctrl-C would be dropped by tmux, and a late second Ctrl-C would still detach.
- Use `client-focus-*`, which carry the client's tty (`#{client_name}`); `pane-focus-*` also fire on pane and window switches inside tmux. Both need tmux 3.3 or later.
- Guard options newer than the oldest supported tmux with `set -q`.

### `internal/agent/claude` and `internal/agent/codex` (R1)

Hook entry, from [r1-permission-hold/settings/](r1-permission-hold/settings/). The shape is the same for both agents; only the `focus hook` argument differs. In `~/.claude/settings.json`:

```json
{"hooks":{"PermissionRequest":[{"matcher":"*","hooks":[{"type":"command","command":"<focus> hook claude","timeout":3600}]}]}}
```

In `~/.codex/hooks.json`:

```json
{"hooks":{"PermissionRequest":[{"matcher":"*","hooks":[{"type":"command","command":"<focus> hook codex","timeout":3600}]}]}}
```

- Payload fields read: `session_id`, `hook_event_name`, `tool_name`, `tool_input` (plus `cwd`, `transcript_path`; Claude Code adds `permission_mode` and `permission_suggestions`, Codex adds `turn_id` and `model`). Samples: [r1-permission-hold/testdata/](r1-permission-hold/testdata/) (hand-built, not captured).
- Answers (`PermissionAnswer`), kept as one case per driver even while the shapes match:

  ```json
  {"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}
  {"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"<note>"}}}
  ```

  A deny without a note sends "The developer denied this from Focus." Release is exit 0 with no output. Exit code 2 is not a decision for this event in Claude Code.
- The hook exits on SIGINT, SIGTERM and SIGHUP, and when `os.Getppid` changes (checked every second), which covers an agent killed with SIGKILL.
- Versions: Claude Code 2.1.351 was installed where the spike was built but could not run a session; Codex needs 0.124 or later (0.116 was installed). Neither has been run live.

### `internal/tracker/github` (R5)

- Query shape, from [r5-board-order/board.go](r5-board-order/board.go): `organization(login:)` or `user(login:)` → `projectV2(number:)` → `items(first: 100, after: $cursor, orderBy: {field: POSITION, direction: ASC})`, reading `type`, `isArchived`, `fieldValueByName(name: "Status")`, and for `Issue` content: repository, number, title, state, URL, `createdAt`, author, labels (first 20) and assignees (first 10). Views (first 20, with `sortByFields`, `groupByFields`, `verticalGroupByFields`, filter) only on the first page.
- `projectV2` is not on `RepositoryOwner`, so try `organization` and, on `NOT_FOUND` at path `owner`, `user`; remember which. A single `repositoryOwner(login:) { ... on ProjectV2Owner { projectV2(number:) … } }` query may avoid this (unconfirmed).
- Pass numbers and booleans with `gh api graphql -F`, strings (including the cursor) with `-f`.
- Keep open, unarchived `Issue` items from the project's repos, compared without case; drop drafts, pull requests and `REDACTED` items.
- No board: `gh issue list --repo R --state open --limit N --json number,title,state,url,createdAt,author,labels,assignees` per repo, merged by `createdAt` descending, ties by repo name, then higher number first. Read a repo named twice (in any case) once, and list an issue returned under two repo names (a redirected old name) once, matched by URL.
- Errors: `gh api graphql` exits 1 and prints the body on stdout, so read the `errors` array before stderr. Reuse the error table in [r5-board-order/FINDINGS.md](r5-board-order/FINDINGS.md#what-was-tried) (not installed, not logged in, 401, `INSUFFICIENT_SCOPES`, board or owner `NOT_FOUND`).
- Cost: about 3 rate-limit points for the first 100 items and 2 for each 100 after (estimated from GitHub's formula, not measured).
- Version seen: gh 2.86.0.

### `internal/notify` (R3)

Adapted from [r3-notification-click/notify.go](r3-notification-click/notify.go), where the spike passes its state directory as `FOCUS_SPIKE_DIR`. `<abs focus>`, `<abs data dir>` and `<abs log>` stand for absolute paths, and `FOCUS_DATA_DIR` is a placeholder name for however Phase 1 passes the data directory:

```sh
terminal-notifier -group focus -title "<session>" -message "<session>: <text>" \
  -execute "env FOCUS_DATA_DIR=<abs data dir> <abs focus> open <session> >><abs log> 2>&1"
```

- Title names the session, or "Focus: n sessions need you"; the message always starts with the session the click opens.
- Every word of the `-execute` command is shell-quoted. Never `-ignoreDnD`, `-sender` or `-activate`.
- Fallback: AppleScript `display notification`, with no click action and no grouping.
- Version: Homebrew lists terminal-notifier 3.1.0 (not installed or run).

### `internal/terminal` (R3, R4)

- Raise: iTerm2 by session UUID (walk windows, tabs and sessions; unminimise in a `try`; `select` window, tab and session; `activate`). Terminal.app by tty (walk windows and tabs; unminimise; `set selected tab`; `set index of w to 1`; `activate`).
- Open: iTerm2 new window with `write text`, reusing the launch window if iTerm2 was not running; Terminal.app `do script` when iTerm2 is not installed.
- Pass values through `on run argv`, never into the script text. Check iTerm2 is installed before any script that names it.
- Front-window fallback: `lsappinfo front`, then `lsappinfo info -only bundleid -only name -only pid <ASN>` (9 to 18 ms, no permission). Only when Focus's terminal is in front, ask it for the current tab: iTerm2 `unique id` and `tty` of `current session of current window`; Terminal.app `tty of selected tab of front window`. Compare by tty or session UUID. On a locked screen the front app is `com.apple.loginwindow`, so the verdict is "background".
- Scripts are in [r3-notification-click/terminal.go](r3-notification-click/terminal.go) and [r4-focus-events/probe.go](r4-focus-events/probe.go).

### `internal/tui` (R4)

- Set `View.ReportFocus = true`; treat `tea.FocusMsg` and `tea.BlurMsg` as the front state.
- At start send `tea.Raw(ansi.RequestModeFocusEvent)`; on a `tea.ModeReportMsg` with `msg.Mode == ansi.ModeFocusEvent`, `msg.Value.IsNotRecognized()` (or no answer) means focus reporting is unavailable. Never treat "no focus event yet" as "in front".
- Bubble Tea v2.4.1 (`charm.land/bubbletea/v2`), Go 1.27.5 (`go.mod`; Bubble Tea needs 1.26 or later).

## Open items

### Manual checks not yet run

All are for the **owner**, on their Mac. Each spike's `FINDINGS.md` has the steps, and the owner ticks its boxes there and records the results.

| Spike | Unticked check | Settles |
| --- | --- | --- |
| R1 | Owner ran the steps for Claude Code and saw the expected result | That `timeout: 3600` is accepted; a hold past 10 minutes; the UI while held; that release brings the dialog back; Ctrl-C and Esc while held; a captured payload |
| R1 | Owner ran the steps for Codex and saw the expected result | Codex's hook timeout default and maximum, its answer and release shapes, its UI while held; a captured payload. Whether K7 holds for Codex at all |
| R2 | Owner ran the steps in iTerm2 and saw the expected result | Real-terminal Ctrl-C, double Ctrl-C and Ctrl-]; any setting needed |
| R2 | Owner ran the steps in Terminal.app and saw the expected result | The same in Terminal.app |
| R3 | Click raised the right iTerm2 tab among at least two windows (step 3) | Raise by session UUID, minimised and in another Space |
| R3 | Click raised the right Terminal.app tab (step 4) | Raise by tty |
| R3 | Click with the stand-in not running opened it in a new iTerm2 window (step 5) | Open in a new window |
| R3 | Two notifications in a row left one in Notification Center (step 6) | Group replacement on macOS 26 |
| R3 | Owner recorded the click environment, versions and permission prompts | `-execute`'s `PATH`, cwd and `TMPDIR`; who asks for Automation |
| R4 | Owner ran the steps in iTerm2 and filled in its cells | iTerm2's focus reporting, direct and through tmux; fallback timing |
| R4 | Owner ran the steps in Terminal.app and filled in its cells | **Whether Terminal.app reports focus at all**, which decides proposed change 2 |
| R5 | Owner ran the steps and saw the printed order match the board's manual order | Live board order; real rate-limit cost; real error messages |

### Questions the spikes could not answer

| Question | Spike | Who acts |
| --- | --- | --- |
| Codex's hook docs (developers.openai.com/codex/hooks) were unreachable from the build sandbox; Codex's timeout, decision output and release behaviour rest on the plan's reading | R1 | Owner, through the Codex manual check |
| How long are Claude Code's and Codex's own double-Ctrl-C windows? If longer than 500 ms, two slow presses may quit the agent (proposed change 6) | R2 | Owner measures; then decides the default and the status hint |
| The tmux version CI used, the measured Ctrl-C latency, and whether `pane-focus-*` hooks fired. The CI runs on PRs #14 and #18 passed but used `go test` without `-v`, so their logs don't show these values. The tests now write them to the GitHub Actions job summary | R2, R4 | Owner, or the next agent that can read a run's summary page: copy the `R2 spike:` and `R4 spike:` lines into each spike's FINDINGS.md (R2, Measured results; R4, Result), preferably from a run on a push to `main`, which lists each value once; a pull request run's stress step repeats them, and each spike's FINDINGS.md says what to record then |
| Is terminal-notifier maintained, and does its `NSUserNotification` path still work on macOS 26? (proposed change 7) | R3 | Owner, in the R3 check step 1 |
| Does iTerm2, launched by the click, open one window or two? | R3 | Owner, R3 check step 7 |
| Does a terminal report a Space switch as blur? Does the tab fallback tell two tabs of one window apart? | R4 | Owner, R4 check |
| What should Focus do when the Automation permission is denied? (proposed change 4) | R3, R4 | Owner decision |
| Do a board column and the table layout share one position, so dragging a card and dragging a row agree? | R5 | Owner, R5 check step 5 |
| Is the single `repositoryOwner … on ProjectV2Owner` query valid? | R5 | Phase 1, `internal/tracker/github` |
| What does an organisation with OAuth app restrictions return for a board? | R5 | Owner, if they have such an organisation |
| Should issues in a project repo that are not on the board stay hidden? (proposed change 8, FR-003) | R5 | Owner decision; may need a `spec.md` edit |
| Open Focus in Terminal.app when iTerm2 is missing? (proposed change 7) | R3 | Owner decision |
