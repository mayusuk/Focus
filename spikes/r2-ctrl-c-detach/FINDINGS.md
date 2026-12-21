# Spike R2: one Ctrl-C to the agent, a quick second one detaches

## Question

On a private tmux server (`tmux -L <socket>`) with its own config and no prefix key, can a key table pass the first Ctrl-C to the agent and turn a second Ctrl-C within 500 ms into a detach that the agent never receives, leaving the session running? Does Ctrl-] detach without ever reaching the agent? (plan.md R2, K5; spec.md FR-019.)

## Setup and versions

- Go 1.27.5 (`go.mod`), macOS. CI: `macos-latest`, tmux from Homebrew (`brew install tmux`, the current stable release; 3.5a or later at the time of writing). The exact version is not recorded yet; see **Measured results** below. The integration tests log it (`using tmux X.Y (path)`), but `go test` prints that only with `-v` or for a failing test, and CI runs without `-v`. So the tests also write it to the GitHub Actions job summary.
- Files in this folder:
  - `tmux.conf`: the private server's config, rendered with the detach window and the status script path.
  - `status.sh`: the stand-in for `focus status`, which prints fixed counts.
  - `fakeagent.go`: the fake agent. It counts SIGINTs, raw Ctrl-C bytes, Ctrl-] bytes and other bytes, prints each change and writes it to a state file.
  - `main.go`: the demo.
  - `r2_test.go`: the integration tests, which drive a real tmux client through a pseudo-terminal.
  - `pty_darwin.go`: opens a pseudo-terminal with the standard library only.
- The coding agent that wrote this spike could not run tmux or open a pseudo-terminal in its sandbox: tmux was not installed, it could not install it, and `/dev/ptmx` was denied. So the **CI run on the pull request is the evidence** for the Result section, and the owner's manual check confirms it in real terminals. Locally only the unit tests ran (state format, config rendering), plus `gofmt`, `go vet` and `go build`.

## What was tried

The issue named three candidate mechanisms:

1. **A one-shot key table, with no timer.** In the root table, `C-c` sends `C-c` to the pane and switches the client to a `focus-ctrl-c` table whose `C-c` detaches. On its own this fails in two ways. The client stays in that table until the next key, however late it comes, so a slow second Ctrl-C would detach. And when a key is not bound in a non-root table, tmux tries the root table, and if the key is not bound there either it **drops the key** ("If this wasn't the first table tried, don't pass the key to the application", `server_client_key_callback`). So the first letter typed after a Ctrl-C would be lost.
2. **A `run-shell` helper that compares timestamps.** This works, but every Ctrl-C forks a shell. Without `-b` the client's command queue blocks while the shell runs, which delays keys. With `-b` the check runs after the next key has already been handled. Rejected.
3. **tmux's repeat timer (`repeat-time`) combined with the one-shot table.** This is the one used. Both `C-c` bindings are repeatable (`-r`). Pressing the root `C-c` sends `C-c` to the agent, starts the client's repeat timer and switches it to `focus-ctrl-c`:
   - A second `C-c` before the timer runs out matches the repeatable `C-c` in `focus-ctrl-c` and detaches.
   - When the timer runs out, tmux puts the client back in the root table itself (`server_client_repeat_timer`), so a slow second press is an ordinary first press.
   - Any other key while repeating falls back to the root table with `first` reset, so tmux passes it to the agent instead of dropping it. This is the difference from approach 1.
   - The second `C-c` must be `-r` too. A key without `-r` takes the client out of repeat mode and is looked up again in the root table, so it would just be sent to the agent.

The exact config lines (from `tmux.conf`, with the 500 ms default):

```tmux
set -g prefix None
set -g prefix2 None
unbind -a -T prefix
unbind -a -T root
set -g remain-on-exit on
set -s escape-time 10
set -g status-interval 1
set -g status-right "#(sh '/path/to/status.sh')"

set -g repeat-time 500
set -gq initial-repeat-time 500   # tmux 3.5+; -q keeps older versions quiet
bind -r -n C-c send-keys C-c \; switch-client -T focus-ctrl-c
bind -r -T focus-ctrl-c C-c detach-client
bind -n C-] detach-client
```

The window is `repeat-time`, in milliseconds, so it comes straight from `detach_window_ms`. The demo takes `-detach-window-ms`, and the tests take `-detach-window` (default `500ms`). One test also runs at 200 ms to show that the value is honoured.

## Result

The integration tests (`r2_test.go`) each start their own server on a unique socket, `focus-r2-test-<pid>-<n>`. Each server runs the fake agent, and a real `tmux attach` client is attached through a pseudo-terminal, so the keys pass through tmux's key tables exactly as a developer's keys do. Each test kills its server in a `t.Cleanup` registered before the server starts, so the server goes even when a test fails. The tests never touch the default server. In CI, a missing tmux or pty fails the test instead of skipping it.

| Question | Test | Expected and asserted |
| --- | --- | --- |
| A single Ctrl-C reaches the agent with no noticeable delay | `TestTmuxSingleCtrlCReachesAgent` | The agent counts 1 SIGINT within 150 ms (the measured latency is logged), and the client is still attached after the window has passed |
| A quick second Ctrl-C is never delivered | `TestTmuxQuickDoubleCtrlCDetaches` | Second press at about 1/5 of the window: the client detaches, the agent counts exactly 1 SIGINT and no raw Ctrl-C bytes, and the session's pane is alive (`#{pane_dead}` = 0) |
| Slow presses each reach the agent, including a third after a slow second | `TestTmuxSlowCtrlCPressesReachAgent` | Three presses, each the window plus 300 ms apart: 3 SIGINTs, still attached |
| Ctrl-] detaches and the agent never sees it | `TestTmuxCtrlBracketDetaches` | Detached; the agent counts no SIGINT and no 0x1d byte; the session is alive |
| A key typed inside the window is not swallowed | `TestTmuxOtherKeyAfterCtrlCReachesAgent` | `x` reaches the agent, and a Ctrl-C right after it is a new first press (SIGINT 2, still attached) |
| The window is a parameter | `TestTmuxDetachWindowIsConfigurable` | With 200 ms, presses 300 ms apart both reach the agent; presses 50 ms apart detach. The 50 ms gap is timed from the second press, and nothing slow (polling, a tmux fork) runs inside it, so a loaded runner can't push the third press out of the window |

**Latency.** The first Ctrl-C costs one key-table lookup and a `send-keys`, all inside the tmux server, with no shell and no timer in the path. The test measures the time from writing 0x03 on the client's terminal to the agent recording the SIGINT, and logs it. Anything up to 150 ms passes. A figure in the low milliseconds is expected; the measured figure goes in **Measured results** below.

**Measured results.** Not recorded yet. The tests have passed in CI (run 50225337297 on PR #14, and the runs on `main` since), so every assertion in the table above held on `macos-latest`. But those runs did not print the tmux version or the timings: `go test` shows `t.Logf` output only with `-v` or for a failing test, and CI runs without `-v`. The coding agents that wrote this spike and followed up its review ran in a sandbox with no tmux and no pseudo-terminals, so they could not measure them either.

To fill this in, take the figures from either source and replace this paragraph with them (tmux version, the single Ctrl-C latency, the three slow-press latencies, the quick-double gap and the 200 ms test's gap, and the list of passing tests):

- **CI job summary.** In GitHub Actions the tests append each measurement to `$GITHUB_STEP_SUMMARY` (`evidence` in `r2_test.go`), so the summary page of any passing run lists lines of the form `R2 spike: TestTmuxSingleCtrlCReachesAgent: Ctrl-C reached the agent in <duration>`. Prefer a run from a push to `main`, which runs each test once. A pull request run that changes this spike runs its tests 3 more times (`scripts/check.sh --stress 3`), so it lists four of each timing, and the tmux version twice (once per `go test` run); from such a run, record the range of each timing.
- **Locally**, on a Mac with tmux: `go test -tags integration -v -count=1 -run 'TestTmux' ./spikes/r2-ctrl-c-detach/`. The tmux tests are built only with `-tags integration`; without it every `TestTmux*` test skips and nothing is measured.

**What the agent receives.** `send-keys C-c` writes 0x03 into the pane. The fake agent keeps its terminal's signal mode on, so 0x03 arrives as a SIGINT, which is what the tests count. Claude Code and Codex put their terminal in raw mode and read 0x03 as a byte. That is the same byte, so the bindings behave the same for them.

**Terminal settings.** iTerm2 and Terminal.app both send Ctrl-C as 0x03 and Ctrl-] as 0x1d by default, and neither app binds either key itself, so no setting should be needed. The owner's manual check below confirms this. On some keyboard layouts (German and French, for example) `]` needs Option, and Ctrl-] may be hard to type or may not send 0x1d. That is a reason to keep `detach_key` configurable, as plan.md already does.

## Manual check

Run this on the Mac, outside tmux, first in iTerm2 and then in Terminal.app:

```sh
go run ./spikes/r2-ctrl-c-detach            # 500 ms window
go run ./spikes/r2-ctrl-c-detach -keep      # leave the session running to reattach
```

Press Enter to attach. The fake agent's screen and the status bar ("Blocked 3 (1 failed) · Review 2") should appear in the same window. Then:

1. Press Ctrl-C once. The agent's line shows `SIGINT 1` at once, and you stay attached.
2. Press Ctrl-C twice slowly (about a second apart). The count goes up by one for each press, and you stay attached.
3. Press Ctrl-C twice quickly. The count goes up by **one** and you are back at the shell. The demo prints `Session still alive: yes`, and its `Fake agent saw:` line shows one more SIGINT than before the pair.
4. Run the demo again and press Ctrl-]. You are detached at once. The demo prints `Session still alive: yes` and `SIGINT 0, Ctrl-C bytes 0, Ctrl-] bytes 0`.
5. Optional: run with `-detach-window-ms 250` and check that a pair of presses about 400 ms apart no longer detaches.

Also note the tmux version (`tmux -V`) and any keyboard or terminal setting you had to change.

- [ ] Owner ran the steps above in iTerm2 and saw the expected result
- [ ] Owner ran the steps above in Terminal.app and saw the expected result

## Recommendation for Phase 1

- **Build K5 in `internal/host/tmux` with the repeat-timer key table above.** Render the config from `[attached]` in `keymap.toml`: `repeat-time` (and `initial-repeat-time`) from `detach_window_ms`, the root `C-c` binding from `detach`, and `bind -n <detach_key> detach-client` from `detach_key`. No helper process, no shell and no timestamps are needed.
- **Keep the config free of errors on every supported tmux version.** A config error opens a message pane on attach, which would swallow keys. Guard newer options with `set -q`, and add a test that loads the rendered config and checks `show-messages` for errors.
- **Keep `repeat-time` for the detach window only.** It is a session-wide setting, so any other `-r` binding Focus adds would share the 500 ms. With `unbind -a` on the prefix and root tables, nothing else repeats.
- **Raise this with the owner: the agent's own double Ctrl-C.** Claude Code exits when Ctrl-C is pressed twice within its own window. Two slow presses, each further apart than 500 ms but within Claude's window, both reach Claude and may make it quit. This is the third-press case above, which reaches the agent by design. The spike did not measure Claude's or Codex's window. If either is longer than `detach_window_ms`, consider raising the default, or have the first Ctrl-C's status bar say "Ctrl-C again to return to Focus".
- **Reuse the test harness.** A real `tmux attach` on a pseudo-terminal, with a fake agent that writes its state to a file, exercises the real key path and runs in CI in a few seconds. Phase 1 can use `github.com/creack/pty` instead of the stdlib-only `pty_darwin.go` written here.
