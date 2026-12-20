# GitHub code host test data

Recorded `gh` output for the contract tests in `../github_test.go`. Each `*.json` is what `gh pr list --repo acme/api --head pr-#42 --state all --json …` prints, newest first, as gh lists them.

| File | What it stands for |
| --- | --- |
| `none.json` | The branch has no pull request. |
| `draft.json` | An open draft, `#42`, with a review required and no checks yet. |
| `open_checks.json` | Open `#42`, approved, with checks of every kind: Actions jobs that passed (`test`), failed (`lint`), are running (`build (macos)`) and were skipped (`docs`); commit statuses that failed (`ci/circleci: integration`) and are pending (`codecov/project`); and a failed check run from an app that isn't Actions (`security-scan`). |
| `review_changes_requested.json`, `review_required.json` | Open `#42` with changes requested, and with a review required. |
| `review_none.json` | Open `#42` in a repository that requires no review: `reviewDecision` is `null`. |
| `merged.json` | Closed `#44`, merged `#43` (merged 2026-12-10) and merged `#41` (merged 2026-12-12): `#41` is the latest merge. |
| `closed_then_open.json` | Open `#45` and an older closed `#40`. |
| `fork.json` | An open `#46` from a fork's branch of the same name, and the branch's own merged `#43`. |
| `fork_only.json` | Only the fork's `#46`. |
| `closed_only.json` | Closed `#38` and `#40`. |
| `pr_diff_24.diff` | `gh pr diff 24` on this repository, copied from `internal/diff/testdata/gh-pr-24.diff`. |
| `log_failed_lint.txt` | `gh run view --job 9002 --log-failed` for the failed `lint` job: 260 lines of `job<TAB>step<TAB>time line`, starting with a byte-order mark, with a coloured line near the end. |

The pull request JSON and the log are hand-written from `gh`'s documented fields (gh 2.86.0) and GitHub's `statusCheckRollup` shapes (`CheckRun` and `StatusContext`), not captured from a live call, since the sandbox these were written in has no gh login. `TestLivePR` with `FOCUS_LIVE=1` is where real ones come from.
