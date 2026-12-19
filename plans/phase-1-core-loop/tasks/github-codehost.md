# GitHub code host: PR for a branch, its diff, checks, review state and failed-check logs

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, FR-010, FR-022, FR-023, FR-042, US2.6, US4.2, US4.7; `specs/001-focus-v1/plan.md`, Interfaces (`CodeHost`), Finish signals (the `pr` signal), Key decisions K8 and K9, Risk R9, Source layout (`internal/codehost/github/`).

## What to build

`internal/codehost` holds the `CodeHost` interface exactly as plan.md writes it, plus `PullRequest` (repo, number, URL, state (open, closed or merged), draft, head SHA, head branch, review decision, checks with name, state, conclusion and URL, and fetched-at). `internal/codehost/github` implements it with `internal/ghcli` from `github-tracker`.

- **`PRForBranch(ctx, repo, branch)`:** `gh pr list --repo R --head <branch> --state all --json number,url,state,isDraft,headRefOid,reviewDecision,statusCheckRollup,mergedAt`. It prefers an open PR, then the most recently merged one. With no PR, it returns nil and no error.
- **`PRDiff(ctx, pr)`:** `gh pr diff <n> --repo R`, parsed by `internal/diff`.
- **`FailedCheckLog(ctx, pr, check)`:** for a GitHub Actions check, the failed steps' log through `gh run view <run> --log-failed --repo R`. The run ID comes from the check's details URL. The log keeps its last 200 lines (enough for an agent, and small enough to paste), prefixed with the check's name and URL. A check that isn't from Actions returns its name, conclusion and URL, with a line saying its log isn't available from Focus.
- Every call takes a context. Callers inside `focus hook` give it a 5-second limit (plan.md, Finish signals).

## Acceptance criteria

- [ ] Contract tests replay recorded `gh` JSON for: no PR; an open draft PR; an open PR with passing, failing and pending checks and each review decision; a merged PR; a branch with a closed PR and a newer open one (the open one wins).
- [ ] `PRDiff` replays a recorded diff and returns its files.
- [ ] `FailedCheckLog` replays a recorded `--log-failed` output and trims it to the last 200 lines, and a non-Actions check gives the fallback text.
- [ ] A cancelled or timed-out context returns a typed timeout error that callers can tell apart from "no PR".
- [ ] `scripts/check.sh --unit` passes.
