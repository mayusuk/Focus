# Private tmux server with Focus's config, behind the SessionHost interface

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Technical context (Session host), Key decisions K2, K5 and K6, Interfaces (`SessionHost`), Testing strategy; `specs/001-focus-v1/spec.md`, FR-016, FR-018, FR-019, FR-020, FR-033, FR-034, US3.4, US3.5, SC-007. References: `spikes/FINDINGS.md` (proposed changes 6 and 9; Inputs for Phase 1, `internal/host/tmux`), `spikes/r2-ctrl-c-detach/` and `spikes/r4-focus-events/tmux.conf`.

## What to build

Package `internal/host` (the `SessionHost` interface and `Target`, `Exit` types, exactly as plan.md's Interfaces section writes them) and `internal/host/tmux` (the version 1 implementation).

- **Private server:** every tmux call uses `tmux -L <socket> -f <rendered config>`. The socket name is a constructor parameter. Production derives it from the data directory, and tests use a unique one. It never touches the developer's default tmux server.
- **Rendered config,** from FINDINGS' merged config: no prefix, the prefix and root tables unbound, `remain-on-exit on`, `escape-time 10`, `status-interval 1`, `status-right "#(<focus> status)"`, `focus-events on`, `repeat-time` (and `set -gq initial-repeat-time`) from `detach_window_ms`, the two repeatable Ctrl-C bindings, and `bind -n <detach_key> detach-client`. The `client-focus-*` hooks are left for Phase 2, which uses them. `<focus>` is the absolute path of the running binary, shell-quoted. Also:
  - a `pane-died` hook that runs `<focus> hook tmux pane-died '#{session_name}' '#{pane_dead_status}' '#{pane_dead_signal}'` (`hook-pipeline` consumes it);
  - while the `focus-ctrl-c` table is active, the status bar shows "Ctrl-C again to return to Focus" (plan.md decision 2);
  - `detach_key` is translated from the config form (`ctrl-]`) to tmux's (`C-]`), and an unknown key is an error at render time.
- **`SessionHost` methods:**
  - `Where()` returns "this Mac".
  - `Start(id, dir, argv, env)` makes a new detached session named `id` in `dir`, running `argv` directly (no shell), with `env` set (`FOCUS_SESSION` among it) through `new-session -e`.
  - `Paste(t, text)` loads a named buffer from stdin (`load-buffer -b <name> -`), pastes it with `paste-buffer -p -d` (bracketed paste), then sends Enter (K6).
  - `Capture(t, lines)` returns the last `lines` lines of the pane, joined, without escape codes.
  - `Attach(t)` runs `tmux attach -t <target>` with the process's own stdin, stdout and stderr, and returns when the client detaches.
  - `Stop(t)` sends C-c, waits up to 5 s for the pane to die, then kills the session.
  - `Exit(t)` returns nil while the pane runs, and the exit status or signal once it has died. A missing session (the server restarted, or the machine rebooted) returns an `Exit` marked "lost", which the rules count as clean (plan.md, Fact table).
- `Version()` parses `tmux -V`. The package requires tmux 3.3 or later (FINDINGS), and `focus doctor` uses this.

## Tests

Integration tests are built with `-tags integration`. Each test has its own socket and kills its server in `t.Cleanup`.

## Acceptance criteria

- [ ] Unit tests (no tmux) check the rendered config for a few settings combinations, the `detach_key` translation, and argument quoting for a binary path with spaces.
- [ ] Integration: the rendered config loads with no errors in `show-messages` (FINDINGS change 9).
- [ ] Integration: `Start` runs a program in `dir` with `FOCUS_SESSION` set; `Paste` delivers a 10 KB multi-line text intact, then Enter; `Capture` returns its output.
- [ ] Integration, through a real `tmux attach` on a pty (`github.com/creack/pty`): one Ctrl-C reaches the program and the client stays attached; two Ctrl-C within the window detach it with exactly one SIGINT delivered and the session still alive; two slow presses both reach the program; the detach key detaches with no SIGINT delivered (as the R2 spike proved). Every pty process runs in its own process group, and clean-up waits with a limit.
- [ ] Integration: a program that exits 3 gives `Exit` status 3; one killed by a signal reports the signal; a session whose server was killed reports "lost".
- [ ] Integration: sessions keep running after the Go process that started them exits (SC-007), shown by starting from a child process and checking from the test.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job (with tmux) passes.
