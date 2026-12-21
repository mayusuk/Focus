# ghcli test data

Recorded `gh` failures, for `../ghcli_test.go`. Each `.json` file is what `gh api graphql` prints on stdout (it exits 1 and prints the response body when the API returns errors); each `.stderr` file is what `gh` prints on stderr.

| File | Exit | What it stands for |
| --- | --- | --- |
| `not_logged_in.stderr` | 4 | `gh` with no login. |
| `bad_credentials.stderr` | 1 | A stored token that was revoked (HTTP 401). |
| `insufficient_scopes.json` | 1 | A board query from a login without `read:project`. |
| `insufficient_scopes.stderr` | 1 | The same message as `gh` prints it on stderr. |
| `not_found.json` | 1 | A board number the owner doesn't have (`NOT_FOUND` at `owner.projectV2`). |
| `repo_not_found.stderr` | 1 | `gh issue list` for a repo that doesn't exist. |
| `issue_not_found.stderr` | 1 | `gh issue view` for an issue number that doesn't exist. |
| `rate_limited.json` | 1 | A GraphQL call over the primary rate limit. |
| `rate_limited_graphql.stderr` | 1 | `gh issue list` over the rate limit. |
| `rate_limited_rest.stderr` | 1 | A REST call over the rate limit (HTTP 403). |
| `network.stderr` | 1 | `gh` with no network. |
| `network_dns.stderr` | 1 | A DNS failure as Go's network stack reports it. |
| `issues_disabled.stderr` | 1 | `gh issue list` or `gh issue view` for a repo with GitHub Issues turned off. |

The first five came from the R5 spike (`spikes/r5-board-order/testdata/`). Like those, every file here is hand-written from `gh`'s source and GitHub's documented shapes, not captured from a live call; the owner's R5 manual check is where real ones come from (`spikes/FINDINGS.md`, Testing strategy).
