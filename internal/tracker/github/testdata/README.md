# GitHub tracker test data

Recorded `gh` output for the contract tests in `../github_test.go`. All of it started from the R5 spike's `spikes/r5-board-order/testdata/`; a `body` was added to each issue, since the backlog keeps it.

| File | What it stands for |
| --- | --- |
| `org_page1.json` | Page 1 of organisation board `acme/7`: `acme/checkout#12`, a draft, `acme/api#40`, a pull request, `acme/checkout#9`. `hasNextPage` is true. (The spike's views and Status fields are still in it; the tracker no longer asks for them, and ignores them.) |
| `org_page2.json` | Page 2: a closed issue (`checkout#7`), an issue from a repo outside the project (`acme/website#3`), an archived issue (`api#41`), a redacted item (no access), and `api#38` with a deleted author. Last page. |
| `user_page1.json` | A one-page board owned by the user `mayusuk`. |
| `org_not_found.json`, `user_not_found.json` | `NOT_FOUND` at `owner` when the login is not an organisation, or not a user. |
| `board_not_found.json` | `NOT_FOUND` at `owner.projectV2`: the owner has no such board, or the login can't see it. |
| `missing_scope.json` | `INSUFFICIENT_SCOPES`: the login lacks `read:project`. |
| `list_api.json`, `list_checkout.json` | `gh issue list --json …` for `acme/api` and `acme/checkout`. `api#44` and `checkout#15` share a creation time; `checkout#16`, `checkout#15` and `api#44` are not on the board. |
| `view_checkout_12.json` | `gh issue view 12 --repo acme/checkout --json …,comments`: three comments in order, the last from a deleted account. |
| `repo_not_found.stderr` | `gh issue list` for a repo that doesn't exist. |
| `not_logged_in.stderr` | `gh` with no login (exit 4). |
| `issues_disabled.stderr` | `gh issue list` or `gh issue view` for a repo with GitHub Issues turned off (exit 1). |

These are hand-written from GitHub's documented shapes and `gh`'s output, not captured from a live call. The owner's R5 manual check, or `TestLiveBoard` with `FOCUS_LIVE=1`, is where real ones come from (`spikes/FINDINGS.md`, Testing strategy).
