# R5 findings: read a Projects board in board order

Status: **built and unit-tested against recorded responses; no live call has been made yet.** The machine that built the spike runs `gh` with a GitHub App installation token for the bot, not a developer's login. Its sandbox also needs a person to approve each `gh api graphql` call, and nobody was there to do it. Each answer below is marked *shown here* (by the unit tests), *documented* (from GitHub's GraphQL schema and docs), or *to confirm* (the owner's manual check settles it).

## Question

Can Focus read a GitHub Projects (v2) board's issues, through `gh api graphql` and the developer's existing `gh` login, in the order the board shows them, across all of a project's repositories? When there is no board, does newest first work as the fallback? (plan.md R5, K9, Configuration; spec.md FR-003, FR-043)

## Setup and versions

| Tool | Version | Notes |
| --- | --- | --- |
| macOS | 26.6.2 (25G83), Apple silicon | |
| Go | 1.25.3 | |
| gh | 2.86.0 (2026-01-21) | logged in as a GitHub App bot through `GH_TOKEN`, so not used for live calls |

The files in `testdata/` were written by hand from GitHub's documented response shapes. They were not captured from a live call (see `testdata/README.md`). The manual check below is the first live run.

## What was tried

`r5-board-order` is one Go program with one command, `board`:

```
r5-board-order board <owner>/<number> [--repo owner/name ...] [-v]
r5-board-order board --no-board --repo owner/name [--repo ...] [--limit n]
```

stdout gets one line per issue: position, `repo#number`, title, and the item's Status in brackets, for comparing with a board's columns. `-v` adds the author, labels, assignees and creation time. stderr gets four things:

- the board's title and URL, and whether the owner turned out to be an organisation or a user;
- one line per view, saying whether that view shows the order printed (see Result);
- what was dropped, and why;
- how many pages were read, and their summed `rateLimit.cost`.

**Board mode** sends one `gh api graphql` call per 100 items:

- `projectV2(number:)` hangs off `organization(login:)` and `user(login:)`, not off the `RepositoryOwner` interface. So the spike first asks as an organisation. On `NOT_FOUND` at path `owner`, it asks again as a user, and it uses whichever worked for the remaining pages. A user-owned board therefore costs one extra call. A single-call alternative is in the Recommendation.
- Items are read with `items(first: 100, after: $cursor, orderBy: {field: POSITION, direction: ASC})`. Pages are joined in the order returned. The spike stops with an error if a page says there is more but gives no new cursor.
- For each item it reads `type`, `isArchived`, `fieldValueByName(name: "Status")`, and, when the content is an `Issue`, these fields:
  - repository, number, title, state, URL and `createdAt`;
  - author;
  - labels (first 20) and assignees (first 10).
- Only the first page reads the views (first 20): their layout, filter, `sortByFields`, `groupByFields` and `verticalGroupByFields`.
- It keeps open, unarchived issues from the `--repo` repos, in the order returned. With no `--repo` it keeps issues from every repo. Repo names are compared without case. It drops drafts, pull requests, closed and archived items, items from other repos, and `REDACTED` items (the login can't see the content). Each dropped item is counted by its reason.
- Numbers and booleans are passed with `-F`, so GraphQL gets typed values. Strings, including the cursor, are passed with `-f`, so a cursor can never be turned into a number.

**No-board mode** runs `gh issue list --repo R --state open --limit N --json number,title,state,url,createdAt,author,labels,assignees` for each repo. A repo given twice, in any case, is read once. It merges the results newest first by `createdAt`. Ties go by repo name, then by higher number, so the order is stable. Each issue is listed once: two names for the same repo (an old name GitHub redirects) return the same issues, which are matched by URL.

**Errors**: `gh api graphql` prints the response body to stdout and exits 1 when the API returns errors. The spike therefore reads the `errors` array first and stderr second, and turns each failure into a message that names the fix:

| Failure | How it is recognised | Message |
| --- | --- | --- |
| gh not installed | `exec.ErrNotFound` | `gh is not installed: install the GitHub CLI (brew install gh) and run gh auth login` |
| Not logged in | stderr mentions `gh auth login` | `gh is not logged in: run gh auth login, then gh auth refresh -s read:project` |
| Login revoked | stderr `HTTP 401` / `Bad credentials` | `gh's login is no longer valid: run gh auth login again` |
| Scope missing | error type `INSUFFICIENT_SCOPES`, or `read:project` in the message | `the gh login cannot read Projects boards: run gh auth refresh -s read:project` |
| Board missing | `NOT_FOUND` at `owner.projectV2` | `board not found: check the board's owner and number in its URL …, and that your gh login can see it` |
| Owner missing | `NOT_FOUND` at `owner` as both organisation and user | `board x/1: no organisation or user "x"` |

## Result

### Order

- *Documented*: `ProjectV2ItemOrderField` has a single value, `POSITION`. `items` defaults to `{field: POSITION, direction: ASC}`, and the spike passes it explicitly. Position is the project's manual order: the one you set by dragging rows in a table view with no sort.
- *Documented*: GitHub has no API that returns a view's items in the view's own order. What a view shows depends on its settings:
  - **No sort and no grouping**: the view shows items in position order, the same order Focus reads.
  - **Sort**: the view shows a different order from the one Focus reads. The spike flags each sorted view on stderr: `view 3 "By priority" (table): sorted by Priority DESC: NOT position order`.
  - **Grouping** (table groups, or a board layout's columns): each group keeps position order. Focus's single list therefore matches each column read on its own, but the board as a whole has no single order across columns. The spike prints each item's Status so the two can be lined up.
  - **Filter**: hides items in that view only. Focus still lists them, and the spike says so on stderr.
- *To confirm*: that dragging a card within a board column changes the same position as dragging a row in the table layout, so the two layouts agree. The manual check covers this. The same applies to moving a card to another column: it should change both its Status and its position.
- *Shown here*: pages are joined in order. Drafts, pull requests, closed, archived and redacted items are dropped, and so are issues outside the given repos (`TestReadBoardJoinsPagesInOrderAndDropsNonBacklogItems`, `TestReadBoardFiltersRepos`).
- *Shown here*: the newest-first fallback merges two repos by creation time, with a stable tie-break (`TestNewestFirstMergesRepos`), and lists each issue once when a repo is repeated or named twice (`TestNewestFirstListsEachIssueOnce`).

### Owners

*Shown here*: both organisation-owned and user-owned boards work. The owner kind is learnt on the first page and reused for the rest (`TestReadBoardFallsBackToUserOwner`, `TestReadBoardRemembersOwnerKindAcrossPages`).

### Auth scopes (for `focus doctor`, FR-043)

- *Documented*: reading Projects (v2) needs the `read:project` scope (or `project`). `gh auth login` grants `repo`, `read:org` and `gist` by default, but not `read:project`. The fix is `gh auth refresh -s read:project`.
- *Documented*: when the scope is missing, GitHub returns error type `INSUFFICIENT_SCOPES` with the message "Your token has not been granted the required scopes to execute this query. The '…' field requires one of the following scopes: ['read:project'], but your token has only been granted the: [...] scopes." The spike names the fix for this (`TestGHErrorsBecomeClearMessages`).
- *Documented*: `focus doctor` can check for the scope without a GraphQL call. `gh auth status` prints a `Token scopes:` line for OAuth logins. It cannot do this for `GH_TOKEN` fine-grained tokens or GitHub App tokens, which have no scopes. For those, doctor should fall back to one cheap board query and classify its error as above.
- *To confirm*: an organisation with third-party OAuth app access restrictions may block the gh OAuth app. GitHub then returns `NOT_FOUND` or `FORBIDDEN` for the board, which the spike reports as "board not found … and that your gh login can see it". The manual check should note the real message if it happens.
- GitHub App installation tokens (like the bot's here) cannot read user-owned Projects at all. This doesn't matter for Focus, which uses the developer's own login.

### Rate-limit cost

- *Documented estimate*, from GitHub's formula: add up the requests each connection needs, assuming every `first` is filled. A connection costs one request, times the `first` of each connection it sits in. Divide the sum by 100 and round to the nearest whole number, with a minimum of 1.
  - The first page reads the items (1 request), the labels and assignees of each of 100 items (100 + 100 = 200 requests), the views (1 request) and the 3 field lists of each of 20 views (60 requests). That is 1 + 200 + 1 + 60 = 262 requests, so the first page costs **about 3 points** (2.62 rounded).
  - Later pages skip the views: 1 + 200 = 201 requests, so they cost **about 2 points** each (2.01 rounded). This matches the 3 and 2 in the recorded test data.
  - A board of about 100 items is **one call, about 3 points** of the 5,000 an hour a user gets. Even polled every minute, that is under 200 points an hour.
- *To confirm*: the spike prints the real summed `rateLimit.cost` on stderr. The recorded test data uses 3 and 2 as placeholders. Dropping labels or assignees brings a later page down to 1 point (101 requests) and the first page to 2 (1 + 100 + 1 + 60 = 162 requests). Dropping both leaves 1 request on a later page and 62 on the first, which are both 1 point. The `first` of labels and assignees doesn't change the cost; the number of items per page does.

## Manual check

You need a `gh` logged in as yourself (`gh auth status`), and a Projects board with a few open issues from at least two repos, at least one draft item and, ideally, one pull request.

1. Add the scope if `gh auth status` doesn't list `read:project`: `gh auth refresh -s read:project`. Run step 3 once before refreshing if you want to see the missing-scope message.
2. Build: `go build -o /tmp/r5 ./spikes/r5-board-order`.
3. Run `/tmp/r5 board <owner>/<number>`, for example `mayusuk/2` for `github.com/users/mayusuk/projects/2`. Note the stderr lines: owner kind, views, dropped counts and rate-limit cost.
4. Open the board's **table** view with no sort. In the browser, drag three issues into a new order, then run step 3 again. The printed order should match the table from top to bottom, with drafts and PRs left out.
5. Switch to a **board** (column) view. Drag a card up or down within a column, and move another to a different column. Run step 3 again. Within each Status in brackets, the order should match the column from top to bottom. Note whether moving a card between columns changed its place in the printed list.
6. Add a sort to a view (for example by Title), run step 3 again, and check that stderr flags that view as `NOT position order`. Then remove the sort.
7. Run with repos: `/tmp/r5 board <owner>/<number> --repo <one of its repos>`. Only that repo's issues should print.
8. Run `/tmp/r5 board --no-board --repo <repo A> --repo <repo B>`. Compare with `gh issue list --repo <repo A>` and `gh issue list --repo <repo B>`: the output should be the two lists merged, newest first.
9. Optional: `FOCUS_SPIKE_LIVE=1 FOCUS_SPIKE_BOARD=<owner>/<number> FOCUS_SPIKE_REPOS=<a>,<b> go test -run Live -v ./spikes/r5-board-order` runs the same calls as a test.
10. Record the real rate-limit cost, any error text that differs from the table above, and your `gh --version` here.

- [ ] Owner ran the steps above and saw the printed order match the board's manual order in the table and within each board column

## Recommendation for Phase 1

`internal/tracker/github` should build on this approach. Unless the manual check shows that board columns and table rows use different positions, the plan needs no change.

- **Order**: read `items(orderBy: {field: POSITION, direction: ASC})` 100 at a time and keep the order returned. Present it as "the board's manual order". Don't try to copy a view's sort: no view is "the" board. If later versions need it, an optional `view = <number>` could make Focus warn when that view is sorted.
- **Config**: keep `tracker = { kind = "github", board = "acme/7" }` as `<owner>/<number>`, the two parts of the board's URL. Also accept the full URL (`https://github.com/orgs/acme/projects/7`, `…/users/<login>/projects/7`). The URL says whether the owner is an organisation or a user, which saves the fallback call.
- **Owner lookup**: when the config has no URL, either keep the organisation-then-user fallback (one wasted call for user boards, once per session, since Focus caches it), or try a single query: `repositoryOwner(login:) { ... on ProjectV2Owner { projectV2(number:) { … } } }` (*to confirm*, it should be valid because `Organization` and `User` implement both interfaces).
- **Filtering**: keep only open, unarchived `Issue` items from the project's repos, compared without case. Drop drafts, pull requests and redacted items without a warning. FR-003's "from all of the project's repositories" then means "from the board, limited to those repos". Issues in a project repo that are not on the board don't show. This matches "the board sets the order", but the owner should confirm it.
- **Fallback**: with no board, run `gh issue list --state open --json …` for each repo, merged by `createdAt` descending, with the tie-break above. This needs no `read:project` scope.
- **Errors and doctor (FR-043)**: reuse the error table above. Read the GraphQL `errors` array from stdout before stderr, because `gh api graphql` exits 1 and prints the body when GitHub returns errors. Doctor checks `gh` is on the PATH, checks `gh auth status`, checks the `Token scopes:` line for `read:project` when there is one, and otherwise sends one probe query.
- **Cost and caching**: about 3 points for the first 100 items and 2 for each 100 after, so reading on start and on a refresh key, with the plan's cache, is far inside the limits. Log the `rateLimit` fields in debug output.
- **Contract tests**: use recorded `gh` JSON as in `testdata/`, plus real captures from the manual check to replace the hand-written ones.
