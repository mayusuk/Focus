package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// Issue is one ticket as Focus's backlog needs it.
type Issue struct {
	Repo      string
	Number    int
	Title     string
	State     string
	URL       string
	CreatedAt time.Time
	Author    string
	Labels    []string
	Assignees []string
	Status    string // the board's Status column, if the item has one
}

func (i Issue) Ref() string { return fmt.Sprintf("%s#%d", i.Repo, i.Number) }

// BoardRef names a Projects (v2) board as config.toml would: "acme/7".
type BoardRef struct {
	Owner  string
	Number int
}

func (b BoardRef) String() string { return fmt.Sprintf("%s/%d", b.Owner, b.Number) }

func ParseBoardRef(s string) (BoardRef, error) {
	owner, num, ok := strings.Cut(s, "/")
	n, err := strconv.Atoi(num)
	if !ok || owner == "" || strings.Contains(num, "/") || err != nil || n <= 0 {
		return BoardRef{}, fmt.Errorf("board %q: want <owner>/<number>, for example acme/7", s)
	}
	return BoardRef{Owner: owner, Number: n}, nil
}

// pageSize is the most items GitHub returns per page.
const pageSize = 100

// boardQuery reads one page of a board's items in position order, which is
// the order a view with no sort shows them in. ownerField is "organization"
// or "user": ProjectV2 hangs off each, not off the RepositoryOwner interface.
// The views are read on the first page only, to report sorts and filters
// that make a view show something other than position order.
func boardQuery(ownerField string) string {
	return `query($owner: String!, $number: Int!, $first: Int!, $after: String, $withViews: Boolean!) {
  owner: ` + ownerField + `(login: $owner) {
    projectV2(number: $number) {
      title
      url
      closed
      views(first: 20) @include(if: $withViews) {
        nodes {
          number
          name
          layout
          filter
          sortByFields(first: 5) { nodes { direction field { ...fieldName } } }
          groupByFields(first: 5) { nodes { ...fieldName } }
          verticalGroupByFields(first: 5) { nodes { ...fieldName } }
        }
      }
      items(first: $first, after: $after, orderBy: {field: POSITION, direction: ASC}) {
        pageInfo { hasNextPage endCursor }
        nodes {
          type
          isArchived
          status: fieldValueByName(name: "Status") {
            ... on ProjectV2ItemFieldSingleSelectValue { name }
          }
          content {
            __typename
            ... on Issue {
              number
              title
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
  rateLimit { cost remaining limit resetAt }
}

fragment fieldName on ProjectV2FieldConfiguration {
  ... on ProjectV2FieldCommon { name }
}`
}

type named struct {
	Name string `json:"name"`
}

type login struct {
	Login string `json:"login"`
}

type boardPage struct {
	Owner *struct {
		ProjectV2 *struct {
			Title  string `json:"title"`
			URL    string `json:"url"`
			Closed bool   `json:"closed"`
			Views  *struct {
				Nodes []viewNode `json:"nodes"`
			} `json:"views"`
			Items struct {
				PageInfo struct {
					HasNextPage bool   `json:"hasNextPage"`
					EndCursor   string `json:"endCursor"`
				} `json:"pageInfo"`
				Nodes []itemNode `json:"nodes"`
			} `json:"items"`
		} `json:"projectV2"`
	} `json:"owner"`
	RateLimit RateLimit `json:"rateLimit"`
}

type viewNode struct {
	Number       int    `json:"number"`
	Name         string `json:"name"`
	Layout       string `json:"layout"`
	Filter       string `json:"filter"`
	SortByFields struct {
		Nodes []struct {
			Direction string `json:"direction"`
			Field     named  `json:"field"`
		} `json:"nodes"`
	} `json:"sortByFields"`
	GroupByFields         struct{ Nodes []named } `json:"groupByFields"`
	VerticalGroupByFields struct{ Nodes []named } `json:"verticalGroupByFields"`
}

type itemNode struct {
	Type       string `json:"type"`
	IsArchived bool   `json:"isArchived"`
	Status     *named `json:"status"`
	Content    *struct {
		Typename   string    `json:"__typename"`
		Number     int       `json:"number"`
		Title      string    `json:"title"`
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

// RateLimit is what one GraphQL call cost.
type RateLimit struct {
	Cost      int       `json:"cost"`
	Remaining int       `json:"remaining"`
	Limit     int       `json:"limit"`
	ResetAt   time.Time `json:"resetAt"`
}

// View is a board view and what makes it show something other than
// position order.
type View struct {
	Number  int
	Name    string
	Layout  string // TABLE_LAYOUT, BOARD_LAYOUT or ROADMAP_LAYOUT
	Filter  string
	SortBy  []string // "Priority DESC"
	GroupBy []string // table groups
	Columns []string // board columns (vertical groups)
}

// ShowsPositionOrder says whether the view lists items in the order the
// items connection returns them. Grouping (a board's columns) keeps
// position order within each group; a sort does not.
func (v View) ShowsPositionOrder() bool { return len(v.SortBy) == 0 }

// Note says, in one line, how the view relates to the order Focus reads.
func (v View) Note() string {
	var parts []string
	if len(v.SortBy) > 0 {
		parts = append(parts, "sorted by "+strings.Join(v.SortBy, ", ")+": NOT position order")
	} else {
		parts = append(parts, "manual (position) order")
	}
	if len(v.Columns) > 0 {
		parts = append(parts, "columns by "+strings.Join(v.Columns, ", ")+": position order within each column")
	}
	if len(v.GroupBy) > 0 {
		parts = append(parts, "grouped by "+strings.Join(v.GroupBy, ", ")+": position order within each group")
	}
	if v.Filter != "" {
		parts = append(parts, fmt.Sprintf("filter %q hides items Focus still lists", v.Filter))
	}
	return fmt.Sprintf("view %d %q (%s): %s", v.Number, v.Name, strings.ToLower(strings.TrimSuffix(v.Layout, "_LAYOUT")), strings.Join(parts, "; "))
}

// Board is what a read of a board found.
type Board struct {
	Ref        BoardRef
	OwnerKind  string // "organization" or "user"
	Title      string
	URL        string
	Closed     bool
	Views      []View
	Issues     []Issue // open issues, in position order, filtered by repo
	Dropped    map[string]int
	Pages      int
	TotalCost  int
	LastLimits RateLimit
}

// ReadBoard reads every item of the board, page by page, and keeps the open,
// unarchived issues from repos (all repos when repos is empty), in the order
// returned. The owner may be an organisation or a user: it tries the
// organisation first and falls back to the user when no such organisation
// exists.
func ReadBoard(ctx context.Context, gh ghRunner, ref BoardRef, repos []string) (*Board, error) {
	b := &Board{Ref: ref, Dropped: map[string]int{}}
	keep := repoSet(repos)
	after := ""
	for {
		page, err := readPage(ctx, gh, b, after)
		if err != nil {
			return nil, err
		}
		b.Pages++
		b.TotalCost += page.RateLimit.Cost
		b.LastLimits = page.RateLimit
		p := page.Owner.ProjectV2
		if b.Pages == 1 {
			b.Title, b.URL, b.Closed = p.Title, p.URL, p.Closed
			if p.Views != nil {
				for _, n := range p.Views.Nodes {
					b.Views = append(b.Views, toView(n))
				}
			}
		}
		for _, n := range p.Items.Nodes {
			if why := dropReason(n, keep); why != "" {
				b.Dropped[why]++
				continue
			}
			b.Issues = append(b.Issues, toIssue(n))
		}
		if !p.Items.PageInfo.HasNextPage {
			return b, nil
		}
		if p.Items.PageInfo.EndCursor == "" || p.Items.PageInfo.EndCursor == after {
			return nil, fmt.Errorf("board %s: page %d says there is more but gives no new cursor", ref, b.Pages)
		}
		after = p.Items.PageInfo.EndCursor
	}
}

func readPage(ctx context.Context, gh ghRunner, b *Board, after string) (*boardPage, error) {
	vars := map[string]any{"owner": b.Ref.Owner, "number": b.Ref.Number, "first": pageSize, "withViews": after == ""}
	if after != "" {
		vars["after"] = after
	}
	kinds := []string{"organization", "user"}
	if b.OwnerKind != "" {
		kinds = []string{b.OwnerKind}
	}
	var lastErr error
	for _, kind := range kinds {
		var page boardPage
		err := graphql(ctx, gh, boardQuery(kind), vars, &page)
		if isKind(err, ErrOwnerNotFound) {
			lastErr = err
			continue
		}
		if err != nil {
			return nil, err
		}
		if page.Owner == nil {
			lastErr = &GHError{Kind: ErrOwnerNotFound, what: "no " + kind + " with that login"}
			continue
		}
		if page.Owner.ProjectV2 == nil {
			return nil, &GHError{Kind: ErrBoardNotFound, what: "board " + b.Ref.String() + " not found", Fix: "check the board's owner and number, and that your gh login can see it"}
		}
		b.OwnerKind = kind
		return &page, nil
	}
	return nil, &GHError{Kind: ErrOwnerNotFound, what: fmt.Sprintf("board %s: no organisation or user %q", b.Ref, b.Ref.Owner), Detail: errDetail(lastErr)}
}

func errDetail(err error) string {
	if ge, ok := err.(*GHError); ok {
		return ge.Detail
	}
	return ""
}

// dropReason says why an item is not in the backlog, or "" to keep it.
func dropReason(n itemNode, keep map[string]bool) string {
	switch {
	case n.IsArchived:
		return "archived"
	case n.Content == nil || n.Type == "REDACTED":
		return "no access"
	case n.Content.Typename == "DraftIssue" || n.Type == "DRAFT_ISSUE":
		return "draft"
	case n.Content.Typename == "PullRequest" || n.Type == "PULL_REQUEST":
		return "pull request"
	case n.Content.Typename != "Issue":
		return strings.ToLower(n.Content.Typename)
	case n.Content.State != "OPEN":
		return "closed"
	case len(keep) > 0 && !keep[strings.ToLower(n.Content.Repository.NameWithOwner)]:
		return "other repo"
	}
	return ""
}

func toIssue(n itemNode) Issue {
	c := n.Content
	is := Issue{
		Repo: c.Repository.NameWithOwner, Number: c.Number, Title: c.Title, State: c.State,
		URL: c.URL, CreatedAt: c.CreatedAt,
	}
	if c.Author != nil {
		is.Author = c.Author.Login
	}
	for _, l := range c.Labels.Nodes {
		is.Labels = append(is.Labels, l.Name)
	}
	for _, a := range c.Assignees.Nodes {
		is.Assignees = append(is.Assignees, a.Login)
	}
	if n.Status != nil {
		is.Status = n.Status.Name
	}
	return is
}

func toView(n viewNode) View {
	v := View{Number: n.Number, Name: n.Name, Layout: n.Layout, Filter: strings.TrimSpace(n.Filter)}
	for _, s := range n.SortByFields.Nodes {
		v.SortBy = append(v.SortBy, strings.TrimSpace(s.Field.Name+" "+s.Direction))
	}
	for _, g := range n.GroupByFields.Nodes {
		v.GroupBy = append(v.GroupBy, g.Name)
	}
	for _, g := range n.VerticalGroupByFields.Nodes {
		v.Columns = append(v.Columns, g.Name)
	}
	return v
}

func repoSet(repos []string) map[string]bool {
	m := map[string]bool{}
	for _, r := range repos {
		m[strings.ToLower(r)] = true
	}
	return m
}

// decodeJSON is json.Unmarshal with the file named in the error.
func decodeJSON(what string, data []byte, out any) error {
	if err := json.Unmarshal(data, out); err != nil {
		return fmt.Errorf("%s: %v", what, err)
	}
	return nil
}
