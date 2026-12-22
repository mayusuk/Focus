# focus hook claude, focus hook tmux and focus done: record events, recompute state, check finish signals

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/plan.md`, Architecture (`focus hook`), Session state engine, Finish signals, Commands (`focus hook claude`, `focus hook tmux`, `focus done`), Key decisions K3, K4, K13 and K14; `specs/001-focus-v1/spec.md`, FR-012, FR-013, FR-016, Session state rules, US2.1 to US2.5, SC-002.

## What to build

- **`internal/core`: `Recompute(store, sessionID, now)`**. It loads the session and its events since the prompt mark, builds `Facts` with `rules.FactsFrom`, adds `StoppedByUser`, `MarkedDone` and `PRMerged` from the session and `pull_requests` rows, runs `rules.Decide`, and stores the state, reason and, for Blocked and Failed, what it waits on (the question's text, the permission's tool and input, the limit's kind, the last 40 lines of output). It also updates the one-line summary through the driver's `Summary`. It is one function, used by `focus hook` and by the TUI's polling.
- **`internal/core`: finish signals** as `FinishSignal` implementations (pr, push, done), comparing against the prompt mark with `rules`. They run on Stop and on exit. `pr` calls `PRForBranch` with a 5-second limit and stores the PR. If the call fails, the state stays Blocked: unclear with the reason "couldn't check the pull request", until the TUI's next poll (plan.md, Finish signals).
- **`cmd/focus` subcommands:**
  - `focus hook claude`: reads the payload from stdin and parses it with the driver. With `FOCUS_SESSION` unset or unknown, it exits 0 at once, with no output and nothing written (plan.md decision 8). Otherwise it appends the event, checks the finish signal when the event calls for it, runs `Recompute`, and exits 0. A payload it cannot parse is logged and exits non-zero without writing (FINDINGS change 5). PermissionRequest only records here; `permission-hold` adds the hold.
  - `focus hook tmux pane-died <session> <status> <signal>`: records the exit (crashed or clean), checks the finish signal, recomputes, and captures the last output for a Failed row.
  - `focus done`: with `FOCUS_SESSION` set, records a `done` event and recomputes. Outside Focus, it prints that it does nothing there and exits 0.
- Every hook run appends one line to the log file (time, session, event, resulting state, duration), so the owner can trace a wrong state.
- A hook must never slow the agent down: apart from the `pr` check, it does only local work. The test suite enforces a time budget.

## Acceptance criteria

- [ ] Integration tests (with `-tags integration`) start `test/fakeagent` in real tmux, with the hooks pointing at a freshly built `focus` and a temporary `FOCUS_HOME`, and check the stored state after each script step: prompt → Working; ask → Blocked: question, with its text; permission → Blocked: permission; limit → Blocked: limit or login; crash → Failed with last output (through pane-died); exit with no signal → Stopped; push with `finish = "push"` → Ready for review; `focus done` with `finish = "done"` → Ready for review; a follow-up after Ready for review → Working, then Blocked: question when it asks with no new push (US2.5).
- [ ] Each of those states is stored within 10 seconds of the step (SC-002); the test records the times.
- [ ] Unit tests with a fake `CodeHost`: the `pr` signal with a PR opened after the mark → Ready for review; `PRForBranch` timing out → Blocked: unclear with its reason.
- [ ] A hook call with no `FOCUS_SESSION` writes nothing, prints nothing, exits 0, and takes under 50 ms in a test (200 ms for the built binary where the `CI` variable is set: #188).
- [ ] A hook run with a malformed payload exits non-zero and writes nothing.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
