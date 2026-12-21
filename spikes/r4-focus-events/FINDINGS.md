# Spike R4: tell whether Focus's window is in front

## Question

Does terminal focus reporting, as Bubble Tea v2 uses it, tell Focus reliably when its window or tab gains and loses focus, in iTerm2 and in Terminal.app? While the developer is attached to a session through the private tmux server, can tmux's focus hooks carry the same signal? If a terminal doesn't report focus, can macOS say which window is in front instead? (plan.md R4, Technical context "Terminal UI", What changed "Notifications"; spec.md FR-039, US9.3.)

## Setup and versions

- Go 1.25 (`go.mod`); the spike was built with go1.25.3 darwin/arm64. Standard library only.
- macOS 26.6.2 (25G83) on the machine the spike was written on.
- Bubble Tea v2: import path `charm.land/bubbletea/v2`, latest release **v2.4.1** (checked on proxy.golang.org on 2026-12-17). The spike does not import it; see "What was tried".
- tmux: not installed where the spike was written. CI installs the current Homebrew tmux. `TestTmuxPassesFocusEvents` records the exact version (`tmux: tmux X.Y (path)`) in the GitHub Actions job summary, but it is not written down here yet; see "What CI proves" below. `client-focus-in` and `client-focus-out` need tmux 3.3 or later.
- iTerm2 and Terminal.app versions: the owner records them in the manual check (iTerm2 > About iTerm2; Terminal > About Terminal).
- **What the coding agent could and could not do.** The agent that wrote this spike ran headless in a sandbox with no GUI terminal, no tmux, no `/dev/ptmx` and no Apple Events (`osascript` is blocked). It could run `lsappinfo`. So:
  - the unit tests ran locally, and the pty and tmux tests run in **CI**, which is the evidence for the tmux part of the Result;
  - **every cell of the terminal matrix below is filled in by the owner** with the manual check, because only a person switching real windows can produce those events.
- Files in this folder:
  - `decode.go`: decoder for focus-in (`CSI I`), focus-out (`CSI O`) and the DECRPM mode report, across chunk boundaries.
  - `program.go`, `term_darwin.go`: the focus program, with raw mode through the standard library.
  - `tmux.conf`, `tmux.go`: the private tmux server with `focus-events on` and the four focus hooks.
  - `probe.go`: the macOS fallback.
  - `eventlog.go`: the shared event log, one tab-separated line per event.
  - `main.go`: subcommands `direct`, `tmux` and `probe` (and `program` and `hooklog`, used inside tmux).
  - `*_test.go`, `testdata/`: the tests and recorded `lsappinfo` output.

## What was tried

### Focus reporting, and why the spike does not import Bubble Tea v2

Focus reporting is xterm's private mode 1004. A program writes `CSI ? 1004 h`. From then on the terminal sends `CSI I` when the window or tab gains focus and `CSI O` when it loses it. `CSI ? 1004 $ p` (DECRQM) asks whether the terminal knows the mode, and the answer is `CSI ? 1004 ; Ps $ y` (DECRPM), where Ps 0 means "not recognized".

Bubble Tea v2 does exactly this. From the v2.4.1 source:

- Turn it on per view: `v.ReportFocus = true` on the `tea.View` returned by `View()`. The renderer writes `ansi.SetModeFocusEvent` (`CSI ? 1004 h`) when the flag turns on, and `ResetModeFocusEvent` when it turns off.
- Events arrive in `Update` as `tea.FocusMsg` and `tea.BlurMsg`, which are decoded from the same `CSI I` and `CSI O`.
- Support can be detected with `tea.Raw(ansi.RequestModeFocusEvent)`. The answer arrives as a `tea.ModeReportMsg`; check `msg.Mode == ansi.ModeFocusEvent && !msg.Value.IsNotRecognized()` (the documented example in `screen.go`).
- Its own doc comment warns: "while most terminals and multiplexers support focus reporting, some do not. Also note that tmux needs to be configured to report focus events."

The spike was meant to be a minimal Bubble Tea v2 program, but it uses the same sequences with the standard library instead, for two reasons:

1. **Every Bubble Tea v2 release needs Go 1.26.** The `go.mod` of v2.0.10, v2.2.0, v2.3.0, v2.4.0 and v2.4.1 all say `go 1.26.0`. This repository's `go.mod` says `go 1.25`, so importing Bubble Tea v2 would raise the module, and CI, to Go 1.26. That is a project decision, so the spike does not make it.
2. The sandbox could not add the module anyway, because the checksum database cache was not writable.

What a terminal sends is the same whichever library reads it, so the answers below hold for Bubble Tea v2. What the spike does not show is Bubble Tea's own decoding. That is covered by Bubble Tea's own tests.

### The program (`direct`)

The program puts the terminal in raw mode and writes `CSI ? 1004 h` and the DECRQM request. It then shows **IN FRONT**, **in background** or **no focus event yet**, the DECRQM answer, and the event count. It logs every focus and blur with a nanosecond UTC timestamp. On exit (`q` or Ctrl-C) it writes `CSI ? 1004 l`. With `-probe-every 1s` it also runs the fallback and logs each change of its verdict, so the two can be compared in one log.

### Through tmux (`tmux`)

This mode starts a private server (`tmux -L focus-r4-demo`, its own config) with `set -g focus-events on` and hooks on `client-focus-in`, `client-focus-out`, `pane-focus-in` and `pane-focus-out`. Each hook runs `run-shell -b`, which calls the spike binary's `hooklog`, a stand-in for `focus hook tmux`. The program runs in the session's pane, and the client attaches in place. The program and the hooks append to the same log. The demo passes the terminal's tty, `TERM_PROGRAM` and `ITERM_SESSION_ID` to the program in the pane, because inside tmux those describe tmux, not the terminal.

### The fallback (`probe`)

- **Front app:** `lsappinfo front` gives the ASN of the front app, and `lsappinfo info -only bundleid -only name -only pid <ASN>` gives its bundle ID. This needs no permission.
- **Front tab:** only when the front app is Focus's terminal, the probe asks that terminal through `osascript`:
  - iTerm2: `unique id` and `tty` of `current session of current window`. The unique ID is the part of `$ITERM_SESSION_ID` after the colon.
  - Terminal.app: `tty of selected tab of front window`.

  It never asks a terminal that isn't in front, because `tell application` would launch it.
- **Comparison (`decide`):** a different front app means background. The same app with the same tty (or the same iTerm2 session ID) means in front. The same app with another tty means background. The same app with the tab unknown (Automation denied, prompt pending, no window) means unknown.
- An alternative to Automation is System Events (`name of front window of first process whose frontmost is true`). It needs the Accessibility permission, and it gives only a window title, which cannot tell two tabs apart reliably. The spike did not use it.

## Result

### What CI proves (pty and tmux tests)

| Question | Test | Asserted |
| --- | --- | --- |
| The decoder handles focus, blur and DECRPM, split at any byte | `TestDecoderWholeChunks`, `TestDecoderSplitAnywhere`, `TestDecoderPending` | Every split of a mixed input decodes the same; an unfinished sequence is held; an overlong one is passed through |
| The program asks for focus reports and acts on them | `TestProgramOnPTY` | On a pseudo-terminal it writes `CSI ? 1004 h` and the DECRQM request. Sent `CSI O` then `CSI I`, it logs `start mode-report blur focus stop` and shows IN FRONT, and it writes `CSI ? 1004 l` on `q` |
| tmux passes the terminal's focus to the program and to the hooks | `TestTmuxPassesFocusEvents` | A real `tmux attach` client on a pty, `TERM=xterm-256color`. tmux writes `CSI ? 1004 h` to the client's terminal. When the "terminal" sends `CSI O`, the program in the pane logs `blur`, and `client-focus-out` fires with the client's tty. `CSI I` does the same for `focus` and `client-focus-in`. The test records the latencies, the tmux version, and whether each client and pane hook fired (`focus-out: hook pane-focus-out fired: true/false`). It logs every hook line too |

**The first CI run hung and the second failed, each with a test bug that explains it.** On the first head of the pull request, `TestProgramOnPTY` ran into Go's 10-minute test timeout on the headless macOS runner, blocked in its cleanup on `<-exited` after `Kill`. The program had not got stuck. The test's body had already received the one value `cmd.Wait` sent on `exited` when the program quit on `q`, so the cleanup found the channel empty, killed a process that had already exited, and waited for a second value that never came. So the test body most likely passed. The first fix guessed that the program was stuck in the kernel and added the bounded stop below. That turned the hang into a quick failure, from a new test bug: `exitedWithin(0)` used a select between the done channel and a zero-length timer. Both are ready at once, and Go picks one at random, so `TestPTYProcessStopKillsTheGroup` failed about half the time with "stop returned with the shell still running". `exitedWithin` now checks the done channel on its own first, and `TestExitedWithinZeroAfterExit` reproduces the bug without a pty. The CI logs could not be read where these fixes were written, so the second failure's cause was found by reading the code and reproducing it, not from the log. The first run hung before `TestTmuxPassesFocusEvents` started, and whether it passed in the second is not known. It passed in the third run, described below. The tests now start every pty process through one helper (`startOnPTY`) that:

- runs the program in its own process group, not as a session leader with a controlling terminal, which it does not need (the tmux client still gets its own session, as in a terminal window);
- keeps the test's copy of the pty open until the process is gone, so the process never closes the terminal for the last time;
- never waits without a limit: on cleanup it sends SIGKILL to the whole process group and waits 5 s. If the process is still there, it flushes the pty and waits 5 s more, then fails the test with the process's `ps` state (`stat` and `wchan`) and leaves it rather than hang. Each `waitFor` was already limited to 5 s, and a program that does not quit on `q` now also reports its `ps` state.

The pty and tmux tests need `/dev/ptmx` (and tmux for the second). They are built only with `-tags integration`, and plain `go test` skips them. With the tag, which `scripts/check.sh` and CI use, a missing tmux or pty fails them instead of skipping them. To run them by hand in any terminal: `go test -tags integration -race -count=1 -v -run 'TestProgramOnPTY|TestTmuxPassesFocusEvents|TestPTYProcessStop' ./spikes/r4-focus-events`.

**The CI result.** Run 50233117985, on the pull request's last head (`61401c3`), passed in 56 s on `macos-latest` with Homebrew's tmux. These tests could not skip there: at the time a set `CI` made a missing tmux or pty fail them, and now `-tags integration` does. So `TestProgramOnPTY`, `TestTmuxPassesFocusEvents` and `TestPTYProcessStopKillsTheGroup` ran and passed, and every assertion in the table above held. The run on the merge commit on `main` (50236354254) failed in `go test`. The next commit on `main` (`eed3e29`) fixed a flaky `TestTmuxPassesFocusEvents` by answering tmux's device attributes query, and every completed run on `main` since has passed.

So: **inside tmux, with `focus-events on`, the program still gets focus events, and the client hooks fire with the client's tty**, provided the outer terminal reports focus to the tmux client. tmux cannot create a focus event the terminal never sent. If a terminal doesn't report focus, neither the program nor the hooks learn anything.

**Whether the pane hooks fired is not recorded yet.** The test logs it, but `go test` prints `t.Logf` output only with `-v` or for a failing test, and CI runs without `-v`. So the log of run 50233117985 does not show it, and neither does it show the tmux version or the latencies. The agents that wrote this spike and followed up its review could not read CI logs or run tmux in their sandbox, so they could not record these values either. Focus does not depend on this result: it uses the client hooks (see the recommendation). To fill it in, replace this paragraph with the tmux version, the two latencies and the four `fired:` lines, from either source:

- **CI job summary.** In GitHub Actions the tests append each value to `$GITHUB_STEP_SUMMARY` (`evidence` in `terminal_test.go`). So the summary page of any passing run lists lines of the form `R4 spike: TestTmuxPassesFocusEvents: focus-out: hook pane-focus-out fired: true`. Prefer a run from a push to `main`, which runs the test once and so lists one set: the tmux version, two latencies and four `fired:` lines. A pull request run that changes this spike lists more, because `scripts/check.sh --stress 3` runs the test 3 more times: four sets of latencies and `fired:` lines, and the tmux version twice (once per `go test` run; `versionOnce` keeps it to one line within a run). From such a run, record the range of each latency, and if a hook fired in some runs and not in others, record that disagreement as the result for that hook, since it is a finding in itself.
- **Locally**, on a Mac with tmux: `go test -tags integration -count=1 -v -run TestTmuxPassesFocusEvents ./spikes/r4-focus-events`.

### What was measured here

- **Fallback, front app:** `lsappinfo front` plus `lsappinfo info` took **9 to 18 ms** per run (5 runs, `go run ./spikes/r4-focus-events probe -ask-tab=false -count 5`) and needed no permission. During that run the screen was locked and the front app was `com.apple.loginwindow`. That is worth knowing: on a locked screen the fallback sees loginwindow in front, so it says "background", and a notification would be shown.
- **Fallback, front tab:** not measured here, because Apple Events are blocked in the sandbox. The owner's manual check records the time and the permission prompt.

### The terminal matrix (owner fills in)

Each cell holds what the program showed and logged when the switch was made away from its window and back: **Y** if both blur and focus arrived, **N** if neither did, or **partial** with a note. For the tmux rows, write the program's result and the hooks that fired, for example `Y; client+pane`.

| Terminal | Path | Other app (Cmd-Tab) | Other window of the same app (Cmd-`) | Other tab (Cmd-Shift-]) | Other Space (Ctrl-→) |
| --- | --- | --- | --- | --- | --- |
| iTerm2 | direct | _ | _ | _ | _ |
| iTerm2 | through tmux | _ | _ | _ | _ |
| Terminal.app | direct | _ | _ | _ | _ |
| Terminal.app | through tmux | _ | _ | _ | _ |

| Terminal | DECRQM 1004 answer | Setting needed | Version |
| --- | --- | --- | --- |
| iTerm2 | _ | _ | _ |
| Terminal.app | _ | _ | _ |

| Fallback | Terminal.app | iTerm2 |
| --- | --- | --- |
| Time per probe with `-ask-tab` (after the permission is granted) | _ | _ |
| Permission prompt shown (Automation, for which app) | _ | _ |
| Tells Focus's tab from another tab of the same window (`in front` vs `in background`) | _ | _ |
| Tells Focus's window from another window of the same app | _ | _ |
| After switching Spaces | _ | _ |

**What to expect, not yet observed.** iTerm2 has long supported mode 1004. Terminal.app's support is the open question that R4 names. If Terminal.app answers DECRQM with `not recognized`, or the Terminal.app rows stay at "no focus event yet", it does not report focus, and the fallback is needed there. A Space switch changes the key window, so a terminal that reports focus should send a blur. The Space column checks this.

## Manual check

Run each step on the Mac, outside tmux, first in iTerm2 and then in Terminal.app. Before you start, open a second window and a second tab of the same terminal, set up a second Space (Mission Control, +), and keep another app (Finder, say) open.

1. **Direct.** Run:

   ```sh
   go run ./spikes/r4-focus-events direct -log /tmp/focus-r4.log -probe-every 1s -ask-tab
   ```

   Note the "Focus reporting (DECRQM 1004)" line. Allow the Automation prompt if one appears, and note which app it names. Then, one at a time, switch away and back, waiting about 2 seconds each way:
   - another app with Cmd-Tab;
   - the terminal's other window with Cmd-`;
   - the other tab with Cmd-Shift-] (and back with Cmd-Shift-[);
   - the other Space with Ctrl-→ (and back with Ctrl-←).

   Watch the line change between **IN FRONT** and **in background**, and the "Fallback:" line. Press `q`.
2. **Through tmux.** Install tmux if needed (`brew install tmux`). Then run:

   ```sh
   go run ./spikes/r4-focus-events tmux -log /tmp/focus-r4.log -probe-every 1s -ask-tab
   ```

   Repeat the four switches, then press `q` to end the program. The client detaches when the session ends.
3. **Fallback timing.** Run the probe on its own, from the terminal under test. While it waits, switch to another tab or window and stay there:

   ```sh
   go run ./spikes/r4-focus-events probe -ask-tab -count 3 -delay 3s -log /tmp/focus-r4.log
   ```

   Each line gives the verdict, the app and tab times, and the tty it compared. Run it once more without switching away, to see `in front`.
4. **Read the log.** Each line is `time  source  event  detail`:

   ```sh
   column -t -s $'\t' /tmp/focus-r4.log
   ```

   `program focus/blur` lines are what the terminal reported. `tmux-hook client-focus-*/pane-focus-*` lines are the hooks. `probe change` lines show when the fallback's verdict changed, and how long after the event it took.
5. Fill in the three tables above. Record the iTerm2, Terminal.app (`defaults read /System/Applications/Utilities/Terminal.app/Contents/Info CFBundleShortVersionString`), tmux (`tmux -V`) and macOS (`sw_vers`) versions, and any setting you had to change.
6. Optional: `FOCUS_SPIKE_LIVE=1 FOCUS_SPIKE_ASK_TAB=1 go test -v -run TestLiveProbe ./spikes/r4-focus-events` logs the mean probe time over 10 runs.

- [ ] Owner ran the steps above in iTerm2 and filled in its cells
- [ ] Owner ran the steps above in Terminal.app and filled in its cells

## Recommendation for Phase 1

- **Use focus events as the primary signal, and keep the fallback ready behind them.** Turn on `View.ReportFocus` in the Focus TUI, and treat `FocusMsg` and `BlurMsg` as the front-state flag (plan.md, Notifications). At start, also send the DECRQM request for mode 1004. If the answer is "not recognized", or no answer comes, treat focus reporting as unavailable for that terminal. Do not trust a "no focus event yet" state as "in front".
- **Where focus reporting is unavailable, use the fallback, polled only when a notification is about to be sent.** At about 10 ms for the front-app check, there is no need to poll on a timer. Check right before notifying, which also covers the locked-screen case. Compare the front tab by **tty**, recorded at start in the `ui` table along with the terminal's bundle ID and, for iTerm2, the session ID. This needs the Automation permission for the terminal. Without it, the fallback knows only that the terminal app is in front, not which tab. The default when that happens is a product decision; the spike suggests notifying, since a missed notification is worse than an extra one.
- **While attached through tmux, set `focus-events on` on the private server, and let `focus hook tmux` record focus from `client-focus-in` and `client-focus-out`.** These carry the client's tty (`#{client_name}`), and the private server has one client per attached terminal. `pane-focus-*` also fire when switching panes or windows inside tmux, which Focus does not do. Hooks only carry what the terminal reports, so in a terminal without focus reporting the fallback applies here too.
- **This changes the plan. The findings task should collect these points:**
  1. **Go 1.26.** Bubble Tea v2 (all releases to v2.4.1) needs Go 1.26, and `go.mod` says 1.25. K1 ("Go with Bubble Tea v2") stands, but Phase 1 must raise `go.mod`, and with it CI's Go, to 1.26 before importing Bubble Tea.
  2. **The fallback is a requirement**, unless the owner's check shows that Terminal.app reports focus in every column. plan.md's Notifications row ("a front-state flag from terminal focus events") should read "from terminal focus events where reported, and otherwise from macOS's front app and tab (lsappinfo, plus osascript with the Automation permission)". The `ui` table needs the terminal's bundle ID, tty and iTerm2 session ID.
  3. **Automation permission.** If the fallback is kept, the first run in Terminal.app or iTerm2 shows an Automation prompt. Onboarding should mention it, and the plan should say what Focus does when the permission is denied.
