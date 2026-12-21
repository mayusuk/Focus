# R1 findings: hold, answer late and release a PermissionRequest hook

Status: **built and unit-tested; the live-agent checks are not done yet.** The
environment that built the spike could not run either agent (see Setup and
versions), so every live-agent answer below is marked as either *documented*
(from the agent's docs) or *to confirm* (the owner's manual check settles it).

## Question

Can a hook command hold Claude Code's and Codex's PermissionRequest hook for
minutes (10 or more), then answer allow or deny, with the agent carrying on
correctly? Can Focus release a held hook when the developer attaches, so the
agent's own permission dialog appears instead? (plan.md R1 and K7; spec.md
FR-017, US3.2, US3.3)

## Setup and versions

| Tool | Version | Notes |
| --- | --- | --- |
| macOS | 26.6.2 (25G83), Apple silicon | |
| Go | 1.25.3 | |
| tmux | not installed | not needed by this spike |
| Claude Code | 2.1.351 | installed, but its sign-in is hidden from the build sandbox, so it could not run a session |
| Codex | 0.116.0 (npm) | below the 0.124 the plan needs, and its native binary was missing, so it did not start |

Docs read: the Claude Code hooks reference and guide
(code.claude.com/docs/en/hooks.md, hooks-guide.md). The Codex hooks page
(developers.openai.com/codex/hooks) and the Codex repository were not
reachable from the build sandbox, so the Codex details below are the plan's
reading of them and must be confirmed by the manual check.

## What was tried

The spike is one Go program, `r1-permission-hold`, with three commands:

- `hook claude|codex`: what the agent calls. It reads the payload on stdin,
  saves a raw copy to `$FOCUS_SPIKE_DIR/captured/`, parses it, writes the held
  request to `pending/<request>.json` under a fresh request ID, and polls four
  times a second for `answers/<request>.json`. Files are keyed by request,
  not session, so two requests held at once in one session (parallel tool
  calls, or subagents sharing it) each wait for their own answer.
  - allow or deny: prints the decision JSON, exits 0;
  - release, the hold deadline (`FOCUS_SPIKE_HOLD`, default 55 minutes), a
    signal (SIGINT, SIGTERM, SIGHUP), or its parent process going away: exits
    0 with no output, so the agent carries on with its own permission flow;
  - a payload it cannot parse: one error line on stderr, exit 1, nothing held.
  It takes an answer by creating its verdict file, `verdicts/<request>-<answered>`,
  exclusively, with the text `delivered` (kept, like `hook.log`, as a record). Before it gives up on a deadline or a signal it
  removes its pending file and then looks for an answer one last time. It
  removes its pending and answer files on every way out.
- `answer <request|session> allow|deny|release [note...]`: stands in for the
  peek panel (allow, deny) and for attach (release). It takes a request ID,
  or a session ID when that session has only one request held; with more than
  one held it fails and names their request IDs. It answers only a request
  that is held right now, bound to its request ID. An answer that comes after
  a release or a deadline fails with "no held permission request", so it can
  never answer the session's next request. `answer` succeeds exactly when the
  hook gets the answer: if the request is gone once the answer is written, it
  tries to create the same verdict file with the text `refused`. Only one of
  the two exclusive creates can succeed. If Answer's does, it removes the
  answer and fails; if the hook's came first, the answer went through. Each
  side reads the outcome from its own create, never from a later look at the
  other's files. An earlier version moved the answer to `delivered/` and had
  `answer` look there, and on a loaded macOS CI runner that look missed an
  answer the hook had just taken. So an answer the hook took just before
  exiting is not reported as failed, and one it never saw is not reported as
  sent. This holds for one answer per request. Two answers that race (a
  second panel, or `answer` from the CLI) can both succeed: the later write
  replaces `answers/<id>.json` before the hook's next poll, so the hook takes
  only one of them, and the other caller was told its answer went through.
  The spike has one answerer, so it does not guard this. Phase 1 must make
  the answer exclusive, and does: `store.ClaimRequest` settles a request
  with `UPDATE ... WHERE status = 'held'`, so only the first answer wins and
  the second is refused.
- `pending`: lists held requests (request ID, session, agent, summary, time
  held), as the panel would.

Files rather than SQLite keep the spike free of dependencies; Phase 1 uses the
`requests` table (plan.md K10). `setup.sh` builds the binary into the spike
directory and makes a throwaway `CODEX_HOME`; it writes nothing else.

Hook settings, for throwaway use only:

- Claude Code: [`settings/claude-settings.json`](settings/claude-settings.json),
  loaded for one run with `claude --settings <file>` (Claude Code 2.1.351's
  help: "`--settings <file-or-json>` Settings file or JSON string to load more
  settings from"). Nothing is written to `~/.claude/settings.json`.
- Codex: [`settings/codex-hooks.json`](settings/codex-hooks.json), copied by
  `setup.sh` into `$FOCUS_SPIKE_DIR/codex-home/hooks.json` and used with
  `CODEX_HOME=$FOCUS_SPIKE_DIR/codex-home codex`. A throwaway `CODEX_HOME`
  needs its own `codex login`. Nothing is written to `~/.codex/hooks.json`.
  If the owner prefers their real `CODEX_HOME`, add the `PermissionRequest`
  block from the snippet to `~/.codex/hooks.json` by hand and remove it after.

Both snippets call `"$FOCUS_SPIKE_BIN" hook <agent>` with `"timeout": 3600`
(seconds), so `FOCUS_SPIKE_BIN` and `FOCUS_SPIKE_DIR` must be exported in the
terminal that starts the agent.

## Result

### What was shown here

From the unit tests (`go test -race ./spikes/r1-permission-hold/`) and a
shell smoke test that called the built binary the way an agent does (`sh -c
'"$FOCUS_SPIKE_BIN" hook claude' < payload`):

| Check | Evidence |
| --- | --- |
| Both payloads parse (session, tool, one-line summary) | `TestParseRecordedPayloads` |
| allow and deny (with and without a note) per agent, answered after 3 poll intervals | `TestHookAnswers`, 8 cases |
| release: exit 0, no output, nothing left behind | `TestHookAnswers/*/release` |
| An answer after a release is refused and does not answer the next request | `TestAnswerAfterRelease`, `TestWaitIgnoresAnswerToEarlierRequest` |
| An answer racing the hook's exit is reported as sent exactly when the hook took it | `TestSettle`, `TestAnswerAgreesWithHook` |
| No answer before the deadline: silent release | `TestHookDeadlineReleases` |
| Malformed payload: one stderr line, exit 1, nothing held | `TestHookMalformedPayload` |
| Interrupt or exit: the hook releases and cleans up | `TestHookCancelled`; smoke test below |
| Two sessions held at once | `TestTwoSessionsHeldAtOnce` |
| Two requests held at once in one session, each answered by request ID; answering by session is refused as ambiguous | `TestTwoRequestsInOneSession`, `TestFindByRequestOrSession` |

Smoke test log (`hook.log`), a deny answered two seconds late, then a hook
sent SIGTERM, then a hook whose parent shell was killed with SIGKILL:

```text
claude session=abc123 request=5e181e56277d46e8 held: Bash: rm -rf node_modules
claude session=abc123 request=5e181e56277d46e8 answered after 2.002s: deny "use the staging DB"
codex session=019a7c3e-... request=59e42b729edfbc06 cancelled after 1.016s: release ""
codex session=019a7c3e-... request=8572b4db527c7874 cancelled after 2s: release ""
```

The hook printed
`{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"use the staging DB"}}}`
and exited 0. After SIGTERM and after the parent's SIGKILL, `pending` was
empty: the hook noticed it was re-parented within one second and exited.

### Answers to the spike's questions

**Hook timeouts.**
- Claude Code (*documented*): command hooks default to 10 minutes (600 s).
  A per-hook `timeout` in seconds overrides it; the docs state no maximum. On
  timeout Claude Code cancels the hook and discards its output, so the
  request goes on as if the hook gave no decision. The snippets set 3600 s,
  and the hook releases itself at 55 minutes, before the agent would kill it.
  *To confirm*: that 3600 is accepted (step 2 of the manual check holds for
  5 minutes; hold for 11 to test past the default).
- Codex (*to confirm*): the plan reads Codex's hooks as the same shape, with a
  per-hook `timeout` in seconds. The manual check settles the default, whether
  3600 is accepted, and what happens on timeout.

**Is the UI usable while a hook is held?** *To confirm* for both agents. The
Claude Code reference says hooks for an event run in parallel, and its
PostToolUse section says pressing Esc cancels running hooks at once; the check looks for a spinner or status line, typing
ahead, and Ctrl-C.

**Allow and deny outputs** (`PermissionAnswer` in `agents.go`):

```json
{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}
{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"<note>"}}}
```

- Claude Code (*documented*): `decision.behavior` is `allow` or `deny`;
  `message` (deny only) "tells Claude why the permission was denied", so the
  note reaches the model. `interrupt: true` would also stop Claude; the spike
  leaves it out so the agent carries on. A deny with no note sends "The
  developer denied this from Focus." so the model always gets a reason.
  Exit code 2 is *not* a decision for this event.
- Codex (*to confirm*): the spike prints the same JSON. `PermissionAnswer`
  keeps the agents as separate cases so Codex's can change alone.

**Release.** Exit 0 with no output. For Claude Code (*documented*) exit 0
without a decision means "the normal permission flow applies", which in an
interactive session is the agent's own dialog. *To confirm* for both agents
that the dialog then appears, and for Codex that exit 0 with no output is
"no decision". The malformed-payload path exits 1, which Claude Code treats as
a non-blocking error, so a parsing bug also falls back to the dialog rather
than denying.

**Interrupt or exit.** The hook exits on SIGINT, SIGTERM and SIGHUP, and also
when its parent goes away (checked every second through `os.Getppid`), which
covers an agent killed with SIGKILL that never signals its hooks. It removes
its held request either way (shown above). *To confirm*: what each agent does
to a running hook on Ctrl-C and on quit; `tail hook.log` shows `cancelled`
lines when it signals the hook.

**Agent versions tested.** None live yet: Claude Code 2.1.351 is installed but
could not sign in from the build sandbox, and the installed Codex is 0.116.
The manual check records the versions it runs.

**Recorded payloads.** `testdata/` holds a Claude Code payload from the
hooks reference's example and a hand-built Codex payload; neither was
captured live (see [testdata/README.md](testdata/README.md)). The hook saves
every payload it receives under `$FOCUS_SPIKE_DIR/captured/`, so the manual
check captures real ones for both agents.

## Manual check

About 15 minutes; most of it is the 5-minute hold, during which the next steps
can be read. Codex 0.124 or later is needed (`codex --version`).

1. From the repository root: `sh spikes/r1-permission-hold/setup.sh`, then
   paste the two `export` lines it prints into two terminals: the *agent*
   terminal and the *answer* terminal. In the answer terminal run
   `tail -f "$FOCUS_SPIKE_DIR/hook.log" &`.
2. **Claude, hold and allow.** In the agent terminal, in a scratch git repo:
   `claude --settings <path printed by setup.sh>`. Ask: "run `touch r1-a.txt`".
   The agent should wait with no dialog. Note what its UI shows. In the answer
   terminal, `"$FOCUS_SPIKE_BIN" pending` shows the request. Wait at least 5
   minutes, typing a character or two in the agent pane to see whether it
   still responds, then `"$FOCUS_SPIKE_BIN" answer <session> allow`. Expect
   `r1-a.txt` to be created and Claude to carry on.
3. **Claude, deny with a note.** Ask: "run `touch r1-b.txt`". Answer
   `"$FOCUS_SPIKE_BIN" answer <session> deny use r1-c.txt instead`. Expect no
   `r1-b.txt`, and Claude to mention the note or try `r1-c.txt` (deny that one
   too, or allow it).
4. **Claude, release.** Ask: "run `touch r1-d.txt`". Answer
   `"$FOCUS_SPIKE_BIN" answer <session> release`. Expect Claude's own
   permission dialog to appear at once; answer it in the pane.
5. **Claude, interrupt.** Ask once more, and while it is held press Esc, then
   Ctrl-C. Expect `pending` to be empty and a `cancelled` line in `hook.log`;
   if `pending` still lists it, note how long the hook stayed and whether quitting
   Claude cleared it.
6. **Codex.** In the agent terminal: `CODEX_HOME="$FOCUS_SPIKE_DIR/codex-home"
   codex login` (once), then `CODEX_HOME="$FOCUS_SPIKE_DIR/codex-home" codex`
   in the scratch repo, trust the hook in `/hooks`, and repeat steps 2 to 5
   (the 5-minute wait in step 2 too). Codex may ask only for commands outside
   its sandbox, so ask for one that needs approval, for example a network
   command or a write outside the repo.
7. **Payloads.** `ls "$FOCUS_SPIKE_DIR/captured/"`: copy one Claude and one
   Codex file into `spikes/r1-permission-hold/testdata/` as described in
   `testdata/README.md`, and run `go test ./spikes/r1-permission-hold/`.
8. Record in this file: both versions (`claude --version`, `codex --version`),
   what each UI showed while held, whether Ctrl-C worked, and any step whose
   result differed. Then `rm -rf "$FOCUS_SPIKE_DIR"`.

Optional, for Claude only: `FOCUS_SPIKE_LIVE=1 go test -run Live -v
./spikes/r1-permission-hold/` runs a print-mode session that is held 10
seconds and allowed.

- [ ] Owner ran the steps above for Claude Code and saw the expected result
- [ ] Owner ran the steps above for Codex and saw the expected result

## Recommendation for Phase 1

**Provisional: keep K7, with a changed timeout setup.** Nothing found here
argues for the fallback (sending the dialog's keys through the pane), but the
live checks above are what decide it. If the Codex steps fail (it cannot hold
for minutes, or a release does not bring its dialog back), that is a plan
change for the owner to approve, not something this spike adopts.

What Phase 1's `focus hook` should take from the spike:

- Set an explicit, long per-hook `timeout` (3600 s) when installing the
  PermissionRequest hook (K12), and have the hook release itself a few
  minutes before it, so the agent never kills it and the developer gets the
  native dialog rather than a lost request.
- Bind each answer to a request ID, and refuse an answer when nothing is held,
  so a late panel answer can never approve the session's next request.
- Tell the panel the truth about an answer that races the hook's exit: the
  hook claims an answer atomically (in SQLite, one conditional `UPDATE`), withdraws the request before its last look when it gives up,
  and the panel's answer succeeds only if the request was still held or the
  hook claimed that answer.
- Key held requests by request ID, not session: one session can hold several
  requests at once (parallel tool calls, subagents), and the panel must show
  and answer each one.
- Release (exit 0, no output) on attach, on the hold deadline, on a signal and
  when the parent agent goes away; never deny by accident. A payload the hook
  cannot read exits non-zero without holding anything.
- Always send a deny message, since that is what the model sees.
- Keep each agent's output in its own driver case (`PermissionAnswer`), even
  while both agents share one shape, and replace the hand-built payloads in
  `testdata/` with captured ones (R8).
