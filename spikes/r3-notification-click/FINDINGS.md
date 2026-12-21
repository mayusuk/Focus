# R3 findings: a notification click brings up Focus at the right session

Status: **built and unit-tested; the live GUI checks are not done yet.** The
machine that built the spike has neither iTerm2 nor terminal-notifier, and its
sandbox blocks Apple Events to other apps, so nothing here was clicked,
raised or opened on screen. Each answer below is marked *shown here* (by
tests or a smoke run), *documented* (from a tool's docs), or *to confirm*
(the owner's manual check settles it).

## Question

Can a terminal-notifier notification, clicked, run a command that brings Focus
up at a named session? It should raise the running TUI's own window and tab in
iTerm2 or Terminal.app, or open Focus in a new iTerm2 window when it isn't
running. And does one notification group make a newer alert replace the last?
(plan.md R3, K11, `focus open <session>`, table `ui`; spec.md FR-039, US9)

## Setup and versions

| Tool | Version | Notes |
| --- | --- | --- |
| macOS | 26.6.2 (25G83), Apple silicon | |
| Go | 1.25.3 | |
| terminal-notifier | not installed | Homebrew's formula data on this Mac: `terminal-notifier: stable 3.1.0 (bottled)`; not installed by the spike |
| iTerm2 | not installed | |
| Terminal.app | the one shipped with macOS 26.6.2 | its AppleScript compiles; driving it was blocked by the sandbox |
| osascript, osacompile | shipped with macOS | |

## What was tried

The spike is one Go program, `r3-notification-click`, with four commands:

- `tui [session]` is the stand-in for Focus's TUI. It records where it runs to
  `$FOCUS_SPIKE_DIR/tui.json` (standing in for the `ui` table):
  - its pid;
  - the terminal app, from `TERM_PROGRAM`;
  - iTerm2's session UUID, the part of `ITERM_SESSION_ID` after the colon.
    The `w0t1p0` part goes stale when tabs move; the UUID is what
    AppleScript's `id of session` returns;
  - the tty from `tty(1)`, which is how Terminal.app's tabs are found;
  - whether it runs inside tmux. Inside tmux it records neither the tty nor
    `ITERM_SESSION_ID` as a way to find its tab (see Result), so `open`
    starts a new window instead of raising.

  It touches the file every second as a heartbeat, and polls
  `requests.jsonl` (standing in for the `requests` table) four times a
  second. It prints each `open session X` it finds. It skips requests made
  before it started, and removes its state file when it quits.
- `notify [-count n] [-fallback] <session> [text...]` posts through
  terminal-notifier with these arguments:
  - `-group focus`, one group for every alert (K11);
  - a title naming the session, or "Focus: n sessions need you";
  - a message that always starts with the session the click opens;
  - `-execute` with the click command.

  The click command is
  `env FOCUS_SPIKE_DIR=<abs dir> <abs binary> open <session> >><dir>/click.log 2>&1`,
  with every word shell-quoted. It never passes `-ignoreDnD`, `-sender` or
  `-activate`. When terminal-notifier is missing, or with `-fallback`, it
  posts through AppleScript's `display notification` instead, with no click
  action and no group.
- `open <session>` is what a click runs. It first logs its own cwd, `PATH`,
  `TERM_PROGRAM`, `TMPDIR` and parent pid to `click.log`, which answers where
  `-execute` runs. Then it decides:
  - **raise**, when a valid window is recorded, its pid is alive and its
    heartbeat is under 5 seconds old (the heartbeat guards against a reused
    pid). It raises the window by AppleScript and, only if that succeeds,
    appends the request, so the stand-in's `open session X` line means the
    raise worked:
    - iTerm2 by session UUID: unminimise the window, `select` the window,
      tab and session, `activate`;
    - Terminal.app by tty: unminimise, `set selected tab`, `set index of w
      to 1`, `activate`.
  - **open** otherwise. It starts `tui <session>` in a new iTerm2 window by
    typing the command into the window's login shell (`write text`). If
    iTerm2 was not running, it reuses the window iTerm2 opens at launch
    rather than adding a second. If iTerm2 is not installed, it opens a
    Terminal.app window with `do script` instead (see Result).
- `where` prints the recorded window and what `open` would do, without
  touching any terminal.

Every AppleScript takes its values through `on run argv` rather than pasting
them into the script text. A session name therefore can never change the
script, and the click command is shell-quoted for the same reason.

Tried and changed: the first version of `open` always used the iTerm2 script.
On a Mac without iTerm2 that script does not even compile (see Result), so
`open` now checks for `/Applications/iTerm.app` or `~/Applications/iTerm.app`
first.

Nothing in the spike changes a system setting, installs anything or grants a
permission. The only files it writes are in `$FOCUS_SPIKE_DIR`.

## Result

### What was shown here

| Check | Evidence |
| --- | --- |
| `ITERM_SESSION_ID` parsing (with and without the `w0t1p0:` prefix, lower case, malformed) | `TestParseITermSessionID` |
| Window detection: iTerm2, Terminal.app, tmux inside iTerm2 or Terminal.app (the iTerm2 ID is ignored), no tty, another terminal | `TestDetectWindow` |
| Recorded state accepted or refused (truncated, no pid, missing UUID or tty, anything inside tmux, unknown app) | `TestParseWindowRef` |
| Raise versus open: running, nothing recorded, bad state, dead pid, stale heartbeat | `TestChoose` |
| osascript argument lists for raise (both apps), open (both apps) and the fallback notification | `TestRaiseArgs`, `TestOpenArgs`, `TestFallbackArgs` |
| The open command survives `/bin/sh` unchanged with spaces and quotes | `TestOpenArgs` |
| terminal-notifier argument list; never `-ignoreDnD`, `-sender`, `-activate` | `TestTerminalNotifierArgs` |
| A hostile session name is quoted in the click command | `TestClickCommandQuotesSession`, `TestShellQuote` |
| `notify` picks terminal-notifier, falls back to AppleScript, logs failures | `TestNotifyCommand` |
| `open` raises a live stand-in, then writes the request; opens a new window (iTerm2, or Terminal.app without iTerm2) and writes no request when it is gone; reports a failed raise and writes no request for it | `TestOpenRaisesRunningStandIn`, `TestOpenStartsNewWindowWhenNotRunning`, `TestOpenReportsRaiseFailure` |
| The stand-in records its window, prints new requests, skips old ones and cleans up | `TestTUIRecordsAndPrintsRequests` |
| The Terminal.app scripts and the fallback compile (`osacompile`, no events sent) | `TestScriptsCompile` (the iTerm2 cases skip where iTerm2 is in neither `/Applications` nor `~/Applications`, the same check `open` makes) |

Smoke run of the built binary in the sandbox. The stand-in ran with no tty,
so `open` correctly chose to open rather than raise:

```text
open would open: state file: Terminal.app tty "" is not a /dev/tty path
... open session=api-fix action=open: state file: Terminal.app tty "" is not a /dev/tty path
```

The first `open`, which always used the iTerm2 script, failed on this Mac
(no iTerm2) at **compile** time, before it could check anything:

```text
186:192: syntax error: Expected "," but found class name. (-2741)
```

After the change, `open` used Terminal.app, which compiled and then failed
only because the sandbox refuses Apple Events:

```text
open session=api-fix iTerm2 installed=false
osascript after 138ms: err=exit status 1 ... execution error: Terminal got an error: Application isn't running. (-600)
```

`notify -fallback` exited 0 in the sandbox. Whether a banner appeared could
not be seen from here.

### Answers to the spike's questions

**Does `-execute` run reliably on click, and in what environment?** *To
confirm.* From terminal-notifier's README (*documented*), `-execute COMMAND`
runs a shell command when the user clicks the notification. The process that
runs it is terminal-notifier's app, started by launchd when the click arrives,
not the developer's shell. So the spike assumes the worst: a minimal `PATH`,
an unknown working directory and maybe no `TMPDIR`. That is why the click
command names the binary by absolute path and passes `FOCUS_SPIKE_DIR`
explicitly. If `TMPDIR` were unset, Go's `os.TempDir()` would fall back to
`/tmp` and the click would look in the wrong state directory. The first line
`open` writes to `click.log` records the real cwd, `PATH`, `TMPDIR` and parent
pid; step 3 of the manual check copies it here. Reliability, meaning whether
every click runs the command and how long it takes, is also checked there.
terminal-notifier still uses the `NSUserNotification` API, which Apple
deprecated in macOS 11 (from memory, not checked here). That makes this the
main risk of the spike.

**Does a second notification in the same group replace the first?**
*Documented*: the README says that for any `-group` only one notification is
ever shown, replacing the ones posted before. *To confirm* on macOS 26 (step
6; `TestLiveNotifyTwiceInOneGroup` posts the pair). The AppleScript fallback
has no group, so with it every alert stays.

**Raising the right window and tab.** *To confirm* (steps 3 and 4). What the
scripts do:

- iTerm2 walks every window, tab and session for the recorded UUID, so the
  window and tab order does not matter. It selects all three and activates
  iTerm2.
- Terminal.app walks every window and tab for the recorded tty, selects the
  tab, makes the window frontmost and activates Terminal.app.
- Minimised windows are unminimised first. For iTerm2 that step is inside a
  `try`, because whether its windows take `miniaturized` is part of the check.
- For a window in another Space, `activate` switches to it only when System
  Settings, Desktop & Dock, "When switching to an application, switch to a
  Space with open windows for the application" is on, which is the default.
  The manual check notes what happens with it off; the spike does not change
  it.
- Inside tmux the spike does not raise at all; a click opens a new window
  instead. The pane's tty is tmux's, not the terminal's, so it cannot find a
  Terminal.app tab. iTerm2's `ITERM_SESSION_ID` does survive into the pane,
  but it cannot be trusted: a pane inherits the environment of the client
  that *created* the tmux session, and `ITERM_SESSION_ID` is not in tmux's
  default `update-environment` list. After `tmux new` in tab A, a detach and
  a re-attach from tab B (or from Terminal.app), the pane still carries tab
  A's UUID, so a raise would select the wrong tab, or fail if A is closed.
  This matters only when the stand-in is run inside the developer's own
  tmux. The window a click raises is Focus's own TUI, not an agent pane, and
  `specs/001-focus-v1/plan.md` (the Platform row) has the TUI refuse to start
  when `$TMUX` is set. So the TUI's `ITERM_SESSION_ID` comes from the tab it
  was started in, and R2's private `tmux -L` server re-attaching agent panes
  never makes it stale. If that rule were ever dropped, a sounder way, *not
  built or checked here*, is to ask tmux for the attached client's tty
  (`tmux display-message -p '#{client_tty}'`) and look that tty up in the
  terminal (iTerm2's sessions and Terminal.app's tabs both have a `tty`
  property).

**Opening Focus when it isn't running.** With iTerm2 running, `open` creates a
new window and types the command into its login shell. *To confirm*, step 5.
With iTerm2 installed but not running, `tell application "iTerm2"` launches
it. iTerm2 may open its own default window (or restore old ones) at launch,
so the script reuses the current window if one exists. There is a race: if
the launch window appears after the count, the developer sees two windows.
*To confirm*, step 7. With iTerm2 **not installed**, any script that uses
iTerm2's terms fails to compile (*shown here*, -2741). That is why `open`
checks the install paths first and falls back to Terminal.app's `do script`.

**Permission prompts.** *To confirm* (steps 2 to 5).

- *Automation.* The first `osascript` that drives iTerm2 or Terminal.app
  makes macOS ask whether the *responsible app* may control it. From a
  terminal, that is the terminal itself. From a click, it is expected to be
  terminal-notifier, so the first click is expected to prompt
  "terminal-notifier wants access to control iTerm2". When access is denied,
  the script fails with error -1743 (errAEEventNotPermitted), which
  `click.log` records. The choices are in System Settings, Privacy &
  Security, Automation. The spike never changes them.
- *Notifications.* terminal-notifier appears in System Settings,
  Notifications, after its first post. Its alert style (Banners or Alerts)
  and whether it is allowed at all are the developer's settings.

How `focus doctor` could check them:

- **Automation**: run one harmless event, for example
  `osascript -e 'tell application "Terminal" to get name'`. Exit 0 means
  allowed, and -1743 means denied (print where to change it). Doctor should
  say it may prompt before running it. Reading the TCC database needs Full
  Disk Access, so doctor should not try. Asking without prompting needs
  `AEDeterminePermissionToAutomateTarget` from cgo or a helper; that is not
  worth it for v1.
- **Notifications**: macOS offers no command-line query. Doctor can check
  that terminal-notifier is on `PATH`, post a test alert in the `focus`
  group, and ask the developer whether it appeared.

**Do Not Disturb.** The spike never passes `-ignoreDnD`
(`TestTerminalNotifierArgs`), so a Focus mode should hold the notification in
Notification Center without a banner, as the system decides. *To confirm*,
step 8.

**terminal-notifier version and maintenance.** These need a check with
network access that this run did not have:

- Homebrew's local formula data reports stable 3.1.0, bottled, which
  suggests an Apple silicon bottle. *To confirm* with
  `brew install terminal-notifier` and `terminal-notifier -version`.
- From memory, not checked: the GitHub project (julienXX/terminal-notifier)
  has had little activity for years. Step 1 records what the owner finds.

## Manual check

About 20 minutes. It needs iTerm2, Terminal.app and terminal-notifier
(`brew install terminal-notifier`, done by the owner; the spike installs
nothing).

1. From the repository root, build the binary at a stable path. Do not use
   `go run`, whose temporary binary is gone before the click:

   ```sh
   export FOCUS_SPIKE_DIR="$HOME/focus-r3-spike"
   mkdir -p "$FOCUS_SPIKE_DIR"
   go build -o "$FOCUS_SPIKE_DIR/r3" ./spikes/r3-notification-click
   tail -f "$FOCUS_SPIKE_DIR/click.log"
   ```

   Record `sw_vers -productVersion`, `terminal-notifier -version`, the iTerm2
   version, and the terminal-notifier project's latest release and commit
   date. Leave the `tail` running in a spare terminal.
2. **Notification permission.** Run `"$FOCUS_SPIKE_DIR/r3" notify demo
   hello`. Note any prompt, then check System Settings, Notifications,
   terminal-notifier.
3. **iTerm2, two windows.** Open two iTerm2 windows with two tabs each. In
   the second tab of the first window run `export
   FOCUS_SPIKE_DIR="$HOME/focus-r3-spike"; "$FOCUS_SPIKE_DIR/r3" tui`. Switch
   to a tab in the other window, then run `"$FOCUS_SPIKE_DIR/r3" notify
   api-fix needs approval` and click the notification. Expect:
   - an Automation prompt on the first click (note who asks);
   - the stand-in's tab in front, printing `open session api-fix` (it prints
     this only after a successful raise);
   - `click.log` showing `action=raise` and `osascript ... err=<nil>`, plus
     the cwd, `PATH` and `TMPDIR` the click ran with. Copy that line into
     this file. Judge the step by the tab coming to the front; an error such
     as -1743 in `click.log` means the raise failed.

   Repeat with the stand-in's window minimised, then with it in another
   Space.
4. **Terminal.app.** Quit the iTerm2 stand-in (Ctrl-C). Open two Terminal.app
   windows with two tabs each, run the stand-in in one of the background
   tabs as in step 3, bring another window to the front, then notify and
   click. Expect the stand-in's tab in front and `open session api-fix`.
   Repeat minimised.
5. **Not running, iTerm2 running.** Quit the stand-in and run `"$FOCUS_SPIKE_DIR/r3"
   where`, which should say `open would open`. Then notify and click.
   Expect a new iTerm2 window running the stand-in, which prints `opened at
   session api-fix`.
6. **Replacement.** Run `"$FOCUS_SPIKE_DIR/r3" notify first-session one; sleep 2;
   "$FOCUS_SPIKE_DIR/r3" notify -count 2 second-session two`. Open
   Notification Center and expect only "Focus: 2 sessions need you". Click it
   and expect `open session second-session`.
7. **iTerm2 not running.** Quit the stand-in and quit iTerm2. Notify and click
   from Terminal.app's shell. Note whether iTerm2 starts with one window or
   two, and whether the stand-in runs in it.
8. **Do Not Disturb.** Turn on Do Not Disturb, then notify. Expect no banner.
   Then turn it off and expect the alert waiting in Notification Center.
   Click it and expect it still to work.
9. **Fallback.** Run `"$FOCUS_SPIKE_DIR/r3" notify -fallback api-fix fallback`.
   Expect a banner, attributed to Script Editor, and note what a click does.
10. Optional: `FOCUS_SPIKE_LIVE=1 go test -run Live -v
    ./spikes/r3-notification-click/` posts the step 6 pair and the fallback,
    and raises the terminal running the test.
11. Record any result that differed in this file, then `rm -rf
    "$FOCUS_SPIKE_DIR"`. Any Automation or notification permission granted
    above can be removed in System Settings.

- [ ] Click raised the right iTerm2 tab among at least two windows (step 3)
- [ ] Click raised the right Terminal.app tab (step 4)
- [ ] Click with the stand-in not running opened it in a new iTerm2 window at the session (step 5)
- [ ] Two notifications in a row left one in Notification Center (step 6)
- [ ] Owner recorded the click environment, versions and permission prompts above

## Recommendation for Phase 2

**Provisional: keep K11 and the `Notifier` and `Terminal` interfaces as
planned.** The live checks decide whether terminal-notifier holds up on
macOS 26. If clicks do not run reliably (step 3 or 5 fails), that is a plan
change for the owner to approve. The likely replacement is a small signed
notification helper on `UNUserNotificationCenter`, shipped by the Homebrew
tap. This spike does not adopt it.

For `internal/notify`:

- Post with `-group focus`, a title that names the session or counts them,
  and a message that always starts with the session the click opens.
- Build the click command from the absolute path of the running `focus`
  binary and absolute data paths, shell-quoted, so it never depends on the
  click's `PATH`, cwd or `TMPDIR`. Send its output to a log file.
- Never pass `-ignoreDnD`, `-sender` or `-activate`; test that.
- Keep the `display notification` fallback, and say in `focus doctor` that it
  has no click action and no grouping.

For `internal/terminal` and the `ui` table:

- Record the pid and the terminal app. For iTerm2 record the session UUID
  (not the `wNtNpN` index); for Terminal.app record the tty. Add a heartbeat,
  so a dead or reused pid never sends a raise to the wrong place.
- Keep refusing to start the TUI inside tmux (plan.md's Platform row). That
  is what keeps the recorded `ITERM_SESSION_ID` or tty trustworthy, so no
  `#{client_tty}` lookup is needed. If a raise is ever made from inside
  tmux, do not trust `ITERM_SESSION_ID` or the pane's tty there: open a new
  window, as the spike does.
- Tell the TUI to switch session only after the raise succeeded, and report
  a failed raise (with its AppleScript error) rather than hiding it.
- Pass values to AppleScript through `on run argv`, never by pasting them
  into the script.
- Check that iTerm2 is installed before running any script that names it.
  Without iTerm2 such a script fails to compile, not just to run.
- *Proposed, for the owner to accept*: when `terminal = "iterm2"` but iTerm2
  is not installed, open Focus in Terminal.app rather than failing. FR-039
  only says "iTerm2 by default". The spike does this already.
- Surface -1743 (Automation denied) as a clear message, and have `focus
  doctor` run the harmless check described above.
