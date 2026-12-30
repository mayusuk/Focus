# Work plan: Fix two flaky tests: the closed-Focus notification and the malformed fake-agent script

**Issue:** [#244](https://github.com/mayusuk/Focus/issues/244) (bug)
**Branch:** `issue/244-fix-two-flaky-tests-the-closed-focus`
**Base:** `origin/main @ 5263bcb` (checked before branching)
**Status:** Done

## Summary

Three tests fail now and then for reasons that have nothing to do with the change being tested. `TestQuestionsNotifyWithFocusClosed` timed the first start of programs it had just written, and `TestMalformedScriptFailsWithLine` and `TestCodexCrash` wrote to a process that may have exited. Only test code changes.

## Context

- SC-002 gives a session 10 seconds to show as Blocked once it waits on the developer. FR-039 and US9.1 require the notification, but give it no time. The notification test checks both with the built binary, and applies SC-002's 10 seconds to both (`stateDeadline`).
- macOS checks a new executable the first time it runs. Six new two-line scripts took 0.8 to 2.2 s to start the first time, and 11 to 45 ms after that.
- `internal/notify` stops `terminal-notifier` 1.6 s into its 2 s limit, and a post that failed is not sent again. So when the stub's first start takes longer, no notification comes, whatever the test waits. All nine failures whose logs were kept, the last from this issue's first baseline run, have `terminal-notifier did not finish within 2s` in `focus.log`.
- The same test is the first in its package to start the `focus` and `fakeagent` binaries that `TestMain` builds. Their first starts count towards the 10 s of its first step, which took 1.8 to 4 s in those runs. It has not failed there, but it does depend on it.
- `fixture.run` writes its input even when it is empty. The fake agent exits at once on a malformed script, and macOS refuses even an empty write to a pipe that nobody reads (`broken pipe`), so the test fails if the agent is faster. `TestCodexCrash`, which failed once in the baseline run of #230, has the same cause: its agent crashes by itself, and the test calls `run` without input too. The issue doesn't name it; the same fix covers it.

## Approach

- `cmd/focus/main_test.go`: `runOnce` runs a program to its end, untimed. `TestMain` does so with the two binaries it builds.
- `cmd/focus/alerts_test.go`: the test runs its `terminal-notifier` stub once before the agent starts, checks that the stub recorded the call, and removes that record, so the check for exactly one post stays as it is.
- `test/fakeagent/fakeagent_test.go`: `fixture.run` types only when there is something to type.

## Steps

- [x] Reproduce both failures.
- [x] Start the programs of the notification test once before anything is timed.
- [x] Don't write empty input to the fake agent.
- [x] Break what each test checks, and run them repeatedly on a busy machine.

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

Done as planned, with `TestCodexCrash` added. The issue's diagnosis was right for both tests. One thing it doesn't mention: the first starts of the `focus` and `fakeagent` binaries were timed too, so `TestMain` now makes them.

The runs, on a 12-core Mac, before and after the fix under the same load. "New executables" are loops that keep writing and starting new scripts, beside 6 busy loops; busy loops alone did not make the notification test fail.

| Test | Load | Before | After |
|---|---|---|---|
| `TestQuestionsNotifyWithFocusClosed`, pipes | 5 loops of new executables | 10 of 10 passed, notified after 1.2 to 1.3 s | 16 of 16 passed, after 0.14 to 0.18 s |
| the same | 12 loops of new executables | 8 of 8 failed, `did not finish within 2s` | 20 of 20 passed, after 0.14 to 0.19 s |
| the same, pipes and tmux | 12 loops of new executables | not run | 20 of 20 passed, after 0.14 to 0.22 s |
| `TestMalformedScriptFailsWithLine` | 16 copies at once, 12 busy loops | 18 of 960 failed | 960 of 960 passed |
| `TestCodexCrash` | 16 copies at once, 12 busy loops | 1 of 640 failed | 640 of 640 passed |

The first step of the notification test, which holds the first starts of the binaries, took up to 5.4 s of its 10 s before, and at most 0.08 s after.

With the cause made certain instead of likely, the old tests fail and the fixed ones pass: a stub whose first start takes 4 s, and input written a second late.

Each test still fails when what it checks is broken, tried one at a time and not committed:

- `TestQuestionsNotifyWithFocusClosed`: the notifier is never started; the post has no click command; the post has the wrong text.
- `TestMalformedScriptFailsWithLine`: the exit code is 1; the malformed script is ignored; the error names the wrong line.
- `TestCodexCrash`: the exit code is another; the crash fires SessionEnd.

The first baseline run failed, only in `TestQuestionsNotifyWithFocusClosed/claude/pipes`, the failure this issue is about. The branch was created after a second full baseline run passed.

The whole `scripts/check.sh`, with the integration tests, passed on its first run with the fixes.

Review round 1: R1 corrected the Context, which credited the test's 10-second limit on the notification to FR-039. Nothing was pushed back on.
