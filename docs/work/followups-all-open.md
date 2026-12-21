# Work plan: resolve every open follow-up finding

**Issues:** #129 #127 #125 #123 #121 #119 #116 #112 #110 #108 #107 #104 #103 #101 #99 #97 #95 #93 #91 #88 #86 #34 #33 #31 #27 (label `follow-up`)
**Branch:** `followups/all-open`
**Base:** `main @ 953a5fe` (`scripts/check.sh --unit` green before branching; tmux is not installed locally, so the integration tier runs in CI)
**Status:** Done

## Summary

Each follow-up issue lists review findings (score 1–3) left open when an earlier PR merged. This branch goes through all 42 of them: it fixes each one that is still valid against the specs, with tests, and records a reason for each one that later code already fixed or that the specs rule out.

## Context

- Specs are the source of truth: `specs/001-focus-v1/spec.md`, then `specs/001-focus-v1/plan.md`. Phase 1 decisions live in `plans/phase-1-core-loop/plan.md` ("Decisions the source of truth leaves open").
- The finding texts come from the review threads (`PRRT_…`) and, for rows without a thread, from the review bodies of #124, #115, #111 and #29.

## Approach

Group the findings by area and fix each group in its own commit(s):

1. **Spikes and docs** — #27 F3, #31 F1–F3, #33 F1, #34 F1 (spike FINDINGS wording), #95 F3 (duplicate decision number), #112 F2–F3 (CI timeout and stress count), #121 F1 (comment wrap).
2. **core** — #129 F1 (summary read cost), #86 F1–F2 (release event, Hold.Wait retry), #93 F1 and #95 F1 (a session's ticket repo), #95 F2 (off-list open tickets re-read), #104 F1 (prompting a Working session), #91 F1 (doctor agent-check timeout), #123 F1–F2 (finish-signal timestamp, unfetched pushed head).
3. **cmd/focus, workspace, agent** — #88 F1–F3 (status log, stderr, timing budget), #103 F1 (picker models), #108 F2 and F4 (pane-read reachability, error prefix), #107 F1 (`--no-optional-locks`), #116 F1 (`inside` case), #119 F1 (relative link under a linked folder), #125 F1–F2 (sparse worktrees, untracked listing).
4. **tui** — #97 F1–F2, #99 F1–F2, #101 F1 + #108 F1 (control characters), #103 F2, #107 F2, #108 F3, #110 F1, #127 F1.

## Steps

- [x] Spikes and docs findings.
- [x] core findings.
- [x] cmd/focus, workspace and agent findings.
- [x] tui findings.
- [x] `scripts/check.sh --unit` and `go test ./...` green; Outcome filled in.

## Acceptance criteria

- Every finding in the 25 issues is either fixed with tests (positive, negative and edge cases where they apply) or recorded with a concrete reason it is already fixed or invalid.
- `scripts/check.sh` passes (CI runs the integration tier).

## Decisions

Decision numbers are `plans/phase-1-core-loop/plan.md`'s, after this branch made them unique (Dispatch 26 to Attach and jump 33).

- **D1** [gap] decision 21: no release records an event. A release before an attach leaves the session Blocked: permission with `held: false`, like the hook's own releases, because the agent's own dialog still waits (spec rule 5); the tool event after the answer clears it. Older `permission-released` events are still read. (#86 F1)
- **D2** [gap] decision 21: `Hold.Wait` reads the request again at the next tick after a failed read, even if the change counter has not moved. (#86 F2)
- **D3** [gap] decision 27: a reply, follow-up or failed check sent to a Working session is refused (`ErrStillWorking`); a new mark mid-turn would let that turn's own finish count for the new prompt. Attach to type into a running turn. (#104 F1)
- **D4** [ambiguity] FR-007, FR-010, decision 26: a session stores its ticket's repo (`sessions.ticket_repo`, migration 5) apart from the repo its worktree and PR are in; empty means `repo`, for rows stored earlier. The duplicate check, backlog, poller and session row name the ticket by it. Reading: "the developer MAY add others" means the work repo can differ from the ticket's. (#93 F1, #95 F1)
- **D5** [gap] decision 23: a session's ticket that is off the list and was last read OPEN is read again every pass; one read CLOSED is kept; a failed read keeps the previous row. (#95 F2)
- **D6** [gap] decision 25: each agent's whole driver check in `focus doctor` is bounded by the doctor timeout (15 s by default); running out shows one warning row for that agent. (#91 F1)
- **D7** [open] decision 20: the typed-prompt mark does not fetch, so a push to the PR branch from elsewhere makes the `pr` signal fire at the next Stop, and the session can show Ready for review instead of Blocked: question. Left as is (the hook stays off the network); the owner should confirm or ask for a bounded fetch. (#123 F2)
- **D8** [gap] decision 22: `focus status` logs a failure only when its text differs from the last one logged, or a minute or more after it (kept in `<data dir>/status-error`, removed on success), and writes nothing to stderr even when the log can't be written. (#88 F1, F2)
- **D9** [gap] decision 22 and the `status-command` task's "under 100 ms": the 500-session test of the built binary allows a 400 ms median on CI, still well under tmux's 1 s interval; the median is logged (about 17 ms locally). The task's 100 ms target is unchanged as a goal. (#88 F3)
- **D10** [gap] plan K8, Workspaces: every git Focus runs gets `GIT_OPTIONAL_LOCKS=0`, so reading a live agent's worktree never takes its `index.lock`. (#107 F1)
- **D11** [gap] Workspaces: the diff of a sparse-checkout worktree needs git 2.34 or later (`add --sparse` on the index copy); 2.30 stays the floor otherwise. (#125 F1)
- **D12** [gap] decision 32: reading a pane refuses a session on another host, one started outside Focus, or one with no tmux target, the same way steering does (`ErrUnreachable`). (#108 F2)
- **D13** [gap] decisions 30 and 32: text from outside Focus keeps line breaks, turns tabs into 4 spaces, and shows other control characters as `\xNN` and bidi marks as `\uNNNN`, so the permission panel shows exactly what `y` approves. (#101 F1, #108 F1)
- **D14** [gap] decision 28: a view's multi-key binding wins over a shorter key bound in every view; that shorter key can't be reached in that view. (#97 F2)
- **D15** [gap] decision 28: after a failed read of the counter or the counts, the next tick reads everything again whether or not the counter moved. (#97 F1)
- **D16** [gap] decision 33: `a` is ignored while an attach check runs, and a result attaches only if the Project view still shows the same session in Normal mode with no overlay; otherwise the status line says it didn't attach. (#110 F1)
- **D17** [gap] decision 31: a dispatched ticket's row stays Starting… until the view's data holds the new session. (#103 F2)
- **D18** [gap] US4.8: a PR diff fetched for another PR number or head than the store now holds is marked out of date and loses its ahead flag; `R` fetches it again. (#107 F2)
- **D19** [gap] Diff view: when a failed check's log isn't ready yet, `S` shows one short line instead of the error chain. (#127 F1)
- **D20** [gap] CI: `timeout-minutes: 45` and `--stress 3`, as the owner answered on #63. (#112 F2)

## Verification

`scripts/check.sh --unit --stress 2` locally (no tmux here); CI runs the full script with the integration tier.

## Risks and open questions

- #123 F2 asks the owner to choose between keeping the prompt hook off the network and a bounded fetch.
- #112 F3 asks to edit the description of a PR that has already been squash-merged.

## Outcome

Every one of the 42 findings was handled: 37 fixed with tests or doc corrections, and 5 not changed in code, each for a reason given in the PR's table (#123 F1 was already fixed by #128; #112 F3 is about the text of an already-merged PR, whose squash commit already records the reversal; #31 F1 was already fixed on main; #31 F2 needs measured figures from a CI run's job summary page, which neither the API nor this machine, which has no tmux, can provide, so it stays in `spikes/FINDINGS.md`'s open items; #123 F2 is an owner choice, recorded as D7).

Deviation: the findings were split across three parallel coding agents by area (core; cmd/focus, workspace and agent; tui) and merged here. #108 F2 needed `tui.ProjectOptions.Capture` to take a session instead of a tmux target.

Not filed, for the owner: the default workflow prompt says `Fixes #{{ticket.number}}` (`internal/config/workflow.go`), which names the wrong issue when a ticket is dispatched into another repo (D4). It is plan.md's own example, so it was left alone.
