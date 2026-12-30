# Work plan: Fix two flaky tests: the closed-Focus notification and the malformed fake-agent script

**Issue:** [#244](https://github.com/mayusuk/Focus/issues/244) (bug)
**Branch:** `issue/244-fix-two-flaky-tests-the-closed-focus`
**Base:** `origin/main @ 5263bcb` (checked before branching)
**Status:** In progress

## Summary

Two tests fail now and then for reasons that have nothing to do with the change being tested. `TestQuestionsNotifyWithFocusClosed` timed the first start of programs it had just written, and `TestMalformedScriptFailsWithLine` wrote to a process that may have exited. Only test code changes.

## Context

- SC-002 and FR-039: a session that waits on the developer shows as Blocked, and is notified about, within 10 seconds. The notification test checks this with the built binary.
- macOS checks a new executable the first time it runs. Six new two-line scripts took 0.8 to 2.2 s to start the first time, and 11 to 45 ms after that.
- `internal/notify` stops `terminal-notifier` 1.6 s into its 2 s limit, and a post that failed is not sent again. So when the stub's first start takes longer, no notification comes, whatever the test waits. All the failures kept from #226 to #229, and the first baseline run of this issue, have `terminal-notifier did not finish within 2s` in `focus.log`.
- The same test is the first in its package to start the `focus` and `fakeagent` binaries that `TestMain` builds. Their first starts count towards the 10 s of its first step, which took 1.8 to 4 s in those runs. It has not failed there, but it does depend on it.
- `fixture.run` writes its input even when it is empty. The fake agent exits at once on a malformed script, and macOS refuses even an empty write to a pipe that nobody reads (`broken pipe`), so the test fails if the agent is faster.

## Approach

- `cmd/focus/main_test.go`: `runOnce` runs a program to its end, untimed. `TestMain` does so with the two binaries it builds.
- `cmd/focus/alerts_test.go`: the test runs its `terminal-notifier` stub once before the agent starts, checks that the stub recorded the call, and removes that record, so the check for exactly one post stays as it is.
- `test/fakeagent/fakeagent_test.go`: `fixture.run` types only when there is something to type.

## Steps

- [x] Reproduce both failures.
- [x] Start the programs of the notification test once before anything is timed.
- [ ] Don't write empty input to the fake agent.
- [ ] Break what each test checks, and run both repeatedly on a busy machine.

## Acceptance criteria

- Neither test depends on how fast a new executable first starts, or on writing to a process that has exited.
- Both tests still fail when the behaviour they check is broken: no assertion is removed, skipped or loosened, and no time limit is raised.
- No code outside tests changes, and `scripts/check.sh` is unchanged.
- Both pass repeatedly while the machine is busy, with the runs recorded in the PR.
- `scripts/check.sh` passes.

## Decisions

None.

## Verification

The whole `scripts/check.sh`, without `--unit`, since the notification test also runs through tmux.

## Risks and open questions

- Whether Focus should send a lost notification again is out of scope, as the issue says.

## Outcome

_Filled in before shipping._
