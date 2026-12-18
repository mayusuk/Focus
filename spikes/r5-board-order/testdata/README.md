# R5 test data

These are recorded `gh` results, shaped like GitHub's responses, for the unit tests in `../spike_test.go`.

| File | What it stands for |
| --- | --- |
| `org_page1.json` | Page 1 of organisation board `acme/7`, with its views: an issue, a draft, an issue from a second repo, a pull request, another issue. `hasNextPage` is true. |
| `org_page2.json` | Page 2: a closed issue, an issue from a third repo, an archived issue, a redacted item (no access), an issue with a deleted author and no Status. Last page. |
| `user_page1.json` | A one-page board owned by a user. |
| `err_org_not_found.json` | The response when the owner is not an organisation (the query then retries as a user). |
| `err_user_not_found.json` | The response when the owner is not a user either. |
| `err_board_not_found.json` | The response for a board number the owner doesn't have (or the login can't see). |
| `err_missing_scope.json` | The response when the token lacks `read:project`. |
| `err_not_logged_in.stderr` | What `gh` prints to stderr with no login (exit 4). |
| `err_bad_credentials.stderr` | What `gh` prints when the stored token has been revoked. |
| `err_repo_not_found.stderr` | What `gh issue list` prints for a repo that doesn't exist. |
| `list_api.json`, `list_checkout.json` | `gh issue list --json …` output for two repos. Two issues in them share a creation time. |

The GraphQL bodies use the query's alias `owner` for `organization` or `user`, as GitHub does for aliased fields. These files are hand-written from GitHub's documented shapes, not captured from a live call: see `../FINDINGS.md`, Setup and versions.
