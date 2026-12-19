package github

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/tracker"
)

// pageSize is the most items GitHub returns in one page.
const pageSize = 100

// boardQuery reads one page of a board's items in position order, the
// board's manual order, which a view with no sort shows (spikes/FINDINGS.md,
// R5). ownerField is "organization" or "user": projectV2 hangs off each,
// not off the RepositoryOwner interface. The alias keeps the response's
// shape the same for both.
func boardQuery(ownerField string) string {
	return `query($owner: String!, $number: Int!, $first: Int!, $after: String) {
  owner: ` + ownerField + `(login: $owner) {
    projectV2(number: $number) {
      items(first: $first, after: $after, orderBy: {field: POSITION, direction: ASC}) {
        pageInfo { hasNextPage endCursor }
        nodes {
          type
          isArchived
          content {
            __typename
            ... on Issue {
              number
              title
              body
              state
              url
              createdAt
              author { login }
              repository { nameWithOwner }
              labels(first: 20) { nodes { name } }
              assignees(first: 10) { nodes { login } }
            }
          }
        }
      }
    }
  }
}`
}

type boardPage struct {
	Owner *struct {
		ProjectV2 *struct {
			Items struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []itemNode `json:"nodes"`
			} `json:"items"`
		} `json:"projectV2"`
	} `json:"owner"`
}

type itemNode struct {
	Type       string `json:"type"`
	IsArchived bool   `json:"isArchived"`
	Content    *struct {
		Typename   string    `json:"__typename"`
		Number     int       `json:"number"`
		Title      string    `json:"title"`
		Body       string    `json:"body"`
		State      string    `json:"state"`
		URL        string    `json:"url"`
		CreatedAt  time.Time `json:"createdAt"`
		Author     *login    `json:"author"`
		Repository struct {
			NameWithOwner string `json:"nameWithOwner"`
		} `json:"repository"`
		Labels    struct{ Nodes []named } `json:"labels"`
		Assignees struct{ Nodes []login } `json:"assignees"`
	} `json:"content"`
}

// openIssue says whether a board item is an open, unarchived issue the
// login can see. Drafts, pull requests and REDACTED items (content the
// login can't read) are not.
func (n itemNode) openIssue() bool {
	return !n.IsArchived && n.Type == "ISSUE" && n.Content != nil &&
		n.Content.Typename == "Issue" && strings.EqualFold(n.Content.State, "OPEN")
}

func (n itemNode) ticket() tracker.Ticket {
	c := n.Content
	tk := tracker.Ticket{Repo: c.Repository.NameWithOwner, Number: c.Number, Title: c.Title, Body: c.Body,
		State: c.State, URL: c.URL, Created: c.CreatedAt}
	if c.Author != nil {
		tk.Author = c.Author.Login
	}
	for _, l := range c.Labels.Nodes {
		tk.Labels = append(tk.Labels, l.Name)
	}
	for _, a := range c.Assignees.Nodes {
		tk.Assignees = append(tk.Assignees, a.Login)
	}
	return tk
}

// readBoard reads every item of the board, page by page, and returns its
// open, unarchived issues from every repo, in position order.
func (t *Tracker) readBoard(ctx context.Context, b config.Board) ([]tracker.Ticket, error) {
	var out []tracker.Ticket
	after := ""
	for pages := 1; ; pages++ {
		page, err := t.readPage(ctx, b, after)
		if err != nil {
			return nil, err
		}
		items := page.Owner.ProjectV2.Items
		for _, n := range items.Nodes {
			if n.openIssue() {
				out = append(out, n.ticket())
			}
		}
		if !items.PageInfo.HasNextPage {
			return out, nil
		}
		if items.PageInfo.EndCursor == "" || items.PageInfo.EndCursor == after {
			return nil, fmt.Errorf("read board %s: page %d says there is more but gives no new cursor", b, pages)
		}
		after = items.PageInfo.EndCursor
	}
}

// readPage reads one page of the board. A board given by URL says whether
// its owner is an organisation or a user. Otherwise readPage asks as an
// organisation, then, on NOT_FOUND at the owner, as a user, and remembers
// which worked for later pages and later reads.
func (t *Tracker) readPage(ctx context.Context, b config.Board, after string) (*boardPage, error) {
	vars := ghcli.Vars{"owner": b.Owner, "number": b.Number, "first": pageSize}
	if after != "" {
		vars["after"] = after
	}
	kinds := []config.OwnerKind{config.OwnerOrg, config.OwnerUser}
	if k := t.ownerKind(b); k != config.OwnerUnknown {
		kinds = []config.OwnerKind{k}
	}
	var lastErr error
	for _, kind := range kinds {
		var page boardPage
		err := t.graphql(ctx, boardQuery(kind.String()), vars, &page)
		var ge *ghcli.Error
		switch {
		case errors.As(err, &ge) && ge.Kind == ghcli.NotFound && ge.Path == "owner",
			err == nil && page.Owner == nil:
			lastErr = err
			continue
		case errors.As(err, &ge) && ge.Kind == ghcli.NotFound:
			return nil, boardNotFound(b, ge.Detail)
		case err != nil:
			return nil, fmt.Errorf("read board %s: %w", b, err)
		case page.Owner.ProjectV2 == nil:
			return nil, boardNotFound(b, "")
		}
		t.rememberOwner(b, kind)
		return &page, nil
	}
	detail := ""
	var ge *ghcli.Error
	if errors.As(lastErr, &ge) {
		detail = ge.Detail
	}
	what := "no organisation or user"
	if len(kinds) == 1 {
		what = "no " + kinds[0].String()
	}
	return nil, fmt.Errorf("read board %s: %w", b, &ghcli.Error{Kind: ghcli.NotFound,
		Message: fmt.Sprintf("%s %q on GitHub", what, b.Owner),
		Fix:     "check the board's owner in config.toml", Detail: detail})
}

func boardNotFound(b config.Board, detail string) error {
	return fmt.Errorf("read board %s: %w", b, &ghcli.Error{Kind: ghcli.NotFound,
		Message: fmt.Sprintf("%s has no board %d", b.Owner, b.Number),
		Fix: "check the board's owner and number against its URL (github.com/orgs/<owner>/projects/<number> " +
			"or github.com/users/<owner>/projects/<number>), and that your gh login can see it",
		Detail: detail})
}

func (t *Tracker) ownerKind(b config.Board) config.OwnerKind {
	if b.OwnerKind != config.OwnerUnknown {
		return b.OwnerKind
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	return t.owners[strings.ToLower(b.Owner)]
}

func (t *Tracker) rememberOwner(b config.Board, k config.OwnerKind) {
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.owners == nil {
		t.owners = map[string]config.OwnerKind{}
	}
	t.owners[strings.ToLower(b.Owner)] = k
}
