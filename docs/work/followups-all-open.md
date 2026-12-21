# Work plan: resolve every open follow-up finding

**Issues:** #129 #127 #125 #123 #121 #119 #116 #112 #110 #108 #107 #104 #103 #101 #99 #97 #95 #93 #91 #88 #86 #34 #33 #31 #27 (label `follow-up`)
**Branch:** `followups/all-open`
**Base:** `main @ 953a5fe` (`scripts/check.sh --unit` green before branching; tmux is not installed locally, so the integration tier runs in CI)
**Status:** Done
**Spec follow-up:** #131 (lists D1 to D26; asks the owner to rule on D7 and confirm D1, D2, D3, D8, D9)

## Summary

Each follow-up issue lists review findings (score 1–3) left open when an earlier PR merged. This branch goes through all 42 of them: it fixes each one that is still valid against the specs, with tests, and records a reason for each one that later code already fixed or that the specs rule out.

## Context

- Specs are the source of truth: `specs/001-focus-v1/spec.md`, then `specs/001-focus-v1/plan.md`. Phase 1 decisions live in `plans/phase-1-core-loop/plan.md` ("Decisions the source of truth leaves open").
- Decision numbers below ("decision 21") are `plans/phase-1-core-loop/plan.md`'s, after this branch made them unique (Dispatch 26 to Attach and jump 33). Entries that change what a plan decision said (D1, D2, D3, D8, D9) are tagged `[open]` and the plan decision is edited to match, pointing back here: the code does what the edited plan says, and the owner is asked to confirm each change in the spec follow-up issue.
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

- **D1** [open] decision 21, changed: no release records an event; plan decision 21 ("No release is an event") now says so, replacing its first version, where a release before an attach recorded `permission-released` and showed Working. A release before an attach leaves the session Blocked: permission with `held: false`, like the hook's own releases, because the agent's own dialog still waits (spec rule 5); the tool event after the answer clears it. Older `permission-released` events are still read. (#86 F1)
- **D2** [open] decision 21, changed ("The wait reads the counter" now says so): `Hold.Wait` reads the request again at the next tick after a failed read, even if the change counter has not moved. (#86 F2)
- **D3** [open] decision 27, changed ("What a prompt refuses" now lists Working): a reply, follow-up or failed check sent to a Working session is refused (`ErrStillWorking`); a new mark mid-turn would let that turn's own finish count for the new prompt. Attach to type into a running turn. (#104 F1)
- **D4** [ambiguity] FR-007, FR-010, decision 26: a session stores its ticket's repo (`sessions.ticket_repo`, migration 5) apart from the repo its worktree and PR are in; empty means `repo`, for rows stored earlier. The duplicate check, backlog, poller and session row name the ticket by it. Reading: "the developer MAY add others" means the work repo can differ from the ticket's. (#93 F1, #95 F1)
- **D5** [gap] decision 23: a session's ticket that is off the list and was last read OPEN is read again every pass; one read CLOSED is kept; a failed read keeps the previous row. (#95 F2)
- **D6** [gap] decision 25: each agent's whole driver check in `focus doctor` is bounded by the doctor timeout (15 s by default); running out shows one warning row for that agent. (#91 F1)
- **D7** [open] decision 20: the typed-prompt mark does not fetch, so a push to the PR branch from elsewhere makes the `pr` signal fire at the next Stop, and the session can show Ready for review instead of Blocked: question. Left as is (the hook stays off the network); the owner should confirm or ask for a bounded fetch. (#123 F2)
- **D8** [open] decision 22, changed ("Failure" now says so): `focus status` logs a failure only when its text differs from the last one logged, or a minute or more after it (kept in `<data dir>/status-error`, removed on success), and writes nothing to stderr even when the log can't be written. (#88 F1, F2)
- **D9** [open] decision 22, changed, and the `status-command` task's "under 100 ms": the 500-session test of the built binary holds the median run to 100 ms on a developer's machine and to 400 ms only where the `CI` variable is set (GitHub Actions sets it), still well under tmux's 1 s interval; the median is logged (about 17 ms on the owner's Mac). Why CI only: the specs set no bound (plan.md's Status line row only has tmux run `focus status` every second); the bound is the task's 100 ms, which a developer's machine meets with room, and only CI's shared runner, timing whole process launches beside other packages' race-instrumented tests, needs the headroom. Loosening it everywhere would weaken the task's criterion where it still holds. Decision 22 and the task now say so. (#88 F3)
- **D10** [gap] plan K8, Workspaces: every git Focus runs in a repository or worktree (the workspace package's, and config's `rev-parse` and `remote get-url`, through the shared `config.GitEnv`) gets `GIT_OPTIONAL_LOCKS=0`, so reading a live agent's worktree never takes its `index.lock`; doctor's `git --version` reads no repository and runs with the process environment. (#107 F1; config's calls since review R10)
- **D11** [gap] Workspaces: the diff of a sparse-checkout worktree needs git 2.34 or later (`add --sparse` on the index copy); 2.30 stays the floor otherwise. (#125 F1)
- **D12** [gap] decision 32: reading a pane refuses a session on another host, one started outside Focus, or one with no tmux target, the same way steering does (`ErrUnreachable`). (#108 F2)
- **D13** [gap] decisions 30 and 32: text from outside Focus keeps line breaks, turns tabs into 4 spaces, and shows other control characters as `\xNN` and the marks that reorder text (the embeddings, overrides and isolates, and LRM, RLM and ALM, added by review R6) as `\uNNNN`, so the permission panel shows exactly what `y` approves. (#101 F1, #108 F1)
- **D14** [gap] decision 28: a view's multi-key binding wins over a shorter key bound in every view; that shorter key can't be reached in that view. (#97 F2)
- **D15** [gap] decision 28: after a failed read of the counter or the counts, or a failed load of the open view, the next tick reads everything again whether or not the counter moved. (#97 F1; the view load since review R8)
- **D16** [gap] decision 33: `a` is ignored while an attach check runs, and a result attaches only if the Project view still shows the same session in Normal mode with no overlay; otherwise the status line says it didn't attach. (#110 F1)
- **D17** [gap] decision 31: a dispatched ticket's row stays Starting… until the view's data holds the new session. (#103 F2)
- **D18** [gap] US4.8: a PR diff fetched for another PR number or head than the store now holds is marked out of date and loses its ahead flag; `R` fetches it again. (#107 F2)
- **D19** [gap] Diff view: when a failed check's log isn't ready yet, `S` shows one short line instead of the error chain. (#127 F1)
- **D20** [gap] CI: `timeout-minutes: 45` and `--stress 3`, as the owner answered on #63. (#112 F2)
- **D21** [gap] decision 29: when `focus hooks install` from the Projects view can't make a patch and has no settings file to name (Focus can't find its own binary), the status line says `<error>. Focus changed nothing.`; with a file it says `<error>. Focus left <file> as it is.` (#99 F1)
- **D22** [gap] decision 32: `r` (reply) on a session Blocked: permission whose request Focus isn't holding says `<name> waits on a permission prompt that Focus isn't holding: attach with a to answer it`, not that `y` or `n` answer it. (#108 F3)
- **D23** [gap] decision 31: only the TUI's dispatch prefixes the dispatcher's errors with `can't dispatch:`. Steering, pane reads and failed-check sends, which make the same dispatcher, show its bare error, such as `Focus doesn't know its own path, which its tmux server and the agent's focus done need: …`. (#108 F4)
- **D24** [gap] decision 16: a relative settings.json link is resolved from the folder the link is in, after that folder's own links are resolved (`filepath.EvalSymlinks`), so `focus hooks install` writes the file a link under a linked `~/.claude` points to. Decision 16 now says so. (#119 F1)
- **D25** [gap] decision 18: a worktrees path counts as inside the checkout when its resolved path is under it, or else when any existing folder on the way up from it is the checkout as a file (`os.SameFile`), so other letter case on case-insensitive APFS is caught and `Create` refuses it. Decision 18 now says so. (#116 F1)
- **D26** [gap] decision 31: the TUI's Claude Code driver is made before the config is read and reads the models of the config as last loaded at each `Check` (`claude.Driver.ModelsFrom`), so a model added to the config shows in the next picker without restarting Focus. Decision 31 now says so. (#103 F1)

## Verification

`scripts/check.sh --unit --stress 2` locally (no tmux here); CI runs the full script with the integration tier.

## Risks and open questions

- #123 F2 asks the owner to choose between keeping the prompt hook off the network and a bounded fetch (D7, asked in #131).
- #112 F3 asks to edit the description of a PR that has already been squash-merged.

## Outcome

Every one of the 42 findings was handled: 37 fixed with tests or doc corrections, and 5 not changed in code, each for a reason given in the PR's table (#123 F1 was already fixed by #128; #112 F3 is about the text of an already-merged PR, whose squash commit already records the reversal; #31 F1 was already fixed on main; #31 F2 needs measured figures from a CI run's job summary page, which neither the API nor this machine, which has no tmux, can provide, so it stays in `spikes/FINDINGS.md`'s open items; #123 F2 is an owner choice, recorded as D7).

Deviation: the findings were split across three parallel coding agents by area (core; cmd/focus, workspace and agent; tui) and merged here. #108 F2 needed `tui.ProjectOptions.Capture` to take a session instead of a tmux target.

Filed as #132: the default workflow prompt says `Fixes #{{ticket.number}}` (`internal/config/workflow.go`), which names the wrong issue when a ticket is dispatched into another repo (D4). It is plan.md's own example, so it was left alone here.

Review round 1 (R1 to R7): every finding led to a change, none was pushed back. R1: plan decisions 21, 22 and 27 now say what the code does, D1, D2, D3, D8 and D9 are `[open]` changes for the owner to confirm, and the status test's 400 ms bound applies only where `CI` is set (100 ms otherwise). R2: spec follow-up #131 lists D1 to D26 and asks the owner to rule on D7. R3: the note on decision numbers moved to Context. R4: D21 to D26, with decisions 16, 18 and 31 updated. R5: `TestPollTicketsRateLimitKeepsAnOpenTicketOffTheList`. R6: LRM, RLM and ALM show as `\uNNNN`. R7: filed #132.

Review round 3 (R8 to R10): every finding led to a change, none was pushed back. R8: a failed view load now reads again at the next tick, like a failed counts read (`TestAFailedViewLoadIsRetriedWithoutAChange`), and D15 says so. R9: `TestDispatchAgainUsesTheTicketsRepo` dispatches a cross-repo session's ticket again and fails if `dispatchAgain` names the worktree's repo. R10: config's `git` now runs in the same environment as the workspace package's, moved to `config.GitEnv` (`TestGitRunsWithoutOptionalLocks`), and D10 (here and in #131) names which git calls it covers.
