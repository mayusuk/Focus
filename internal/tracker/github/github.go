// Package github is the GitHub Issues tracker (plan.md, Interfaces,
// Tracker; FR-003 to FR-006, FR-009). It reads through gh on the
// developer's own login (K9): a Projects board's items for the order, when
// the project names a board, and gh issue list for each repo's open issues.
//
// It only reads. Every gh argument list it builds passes readOnly first, so
// no edit, comment, close or GraphQL mutation can leave this package
// (FR-006).
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/tracker"
)

// DefaultLimit is how many open issues List reads from each repo with gh
// issue list, when the Tracker sets no Limit.
const DefaultLimit = 500

// Tracker reads a project's tickets from GitHub Issues.
type Tracker struct {
	GH *ghcli.Client
	// Limit caps the open issues read per repo; zero means DefaultLimit.
	Limit int

	mu sync.Mutex
	// owners remembers whether a board owner, by lower-case login, turned
	// out to be an organisation or a user, so later reads ask once.
	owners map[string]config.OwnerKind
}

var _ tracker.Tracker = (*Tracker)(nil)

// New returns a Tracker that runs gh through gh.
func New(gh *ghcli.Client) *Tracker { return &Tracker{GH: gh} }

// List returns the project's open tickets in the tracker's order (FR-003).
// With a board, that is the board's open issues from the project's repos,
// in the board's manual order, then the repos' open issues that are not on
// the board, newest first (plans/phase-1-core-loop/plan.md, decision 3).
// Without one, it is every repo's open issues, newest first. Each ticket's
// Position is its index in the result. Comments are left out; Get reads
// them.
func (t *Tracker) List(ctx context.Context, p config.Project) ([]tracker.Ticket, error) {
	repos, err := projectRepos(p)
	if err != nil {
		return nil, err
	}
	var board []tracker.Ticket
	if p.Tracker.Board != nil {
		if board, err = t.readBoard(ctx, *p.Tracker.Board); err != nil {
			return nil, err
		}
	}
	listed, err := t.readRepos(ctx, repos)
	if err != nil {
		return nil, err
	}
	out := mergeBoard(board, listed, repos, p.Tracker.Board != nil)
	for i := range out {
		out[i].Position = i
	}
	return out, nil
}

// mergeBoard puts the board's tickets from the project's repos first, then
// the listed tickets not on the board. A board ticket counts as the
// project's when its repo is one of repos, compared without case, or when a
// repo's own list returned its URL (a repo renamed since its origin remote
// was set, which GitHub still answers to). Each ticket takes the spelling
// of its repo that the project uses.
func mergeBoard(board, listed []tracker.Ticket, repos []string, hasBoard bool) []tracker.Ticket {
	if !hasBoard {
		return listed
	}
	spelling := map[string]string{}
	for _, r := range repos {
		spelling[strings.ToLower(r)] = r
	}
	byURL := map[string]string{}
	for _, l := range listed {
		byURL[l.URL] = l.Repo
	}
	out := make([]tracker.Ticket, 0, len(board)+len(listed))
	onBoard := map[string]bool{}
	for _, b := range board {
		repo, ok := spelling[strings.ToLower(b.Repo)]
		if !ok {
			repo, ok = byURL[b.URL]
		}
		if !ok || onBoard[b.URL] {
			continue
		}
		onBoard[b.URL] = true
		b.Repo = repo
		out = append(out, b)
	}
	for _, l := range listed {
		if !onBoard[l.URL] {
			out = append(out, l)
		}
	}
	return out
}

// Get returns one ticket with its comments, in the order they were written,
// for the first prompt (FR-009). The ticket's repo must be one of the
// project's.
func (t *Tracker) Get(ctx context.Context, p config.Project, id tracker.TicketID) (tracker.Ticket, error) {
	repos, err := projectRepos(p)
	if err != nil {
		return tracker.Ticket{}, err
	}
	repo := ""
	for _, r := range repos {
		if strings.EqualFold(r, id.Repo) {
			repo = r
		}
	}
	if repo == "" {
		return tracker.Ticket{}, fmt.Errorf("ticket %s: %s is not one of project %q's repos", id, id.Repo, p.Name)
	}
	if id.Number <= 0 {
		return tracker.Ticket{}, fmt.Errorf("ticket %s: not an issue number", id)
	}
	out, err := t.run(ctx, "issue", "view", strconv.Itoa(id.Number), "--repo", repo, "--json", viewFields)
	if err != nil {
		return tracker.Ticket{}, wrap(err, "read "+tracker.TicketID{Repo: repo, Number: id.Number}.String(),
			"check that the issue exists and that your gh login can see it")
	}
	var v viewedIssue
	if err := json.Unmarshal(out, &v); err != nil {
		return tracker.Ticket{}, fmt.Errorf("read %s#%d: gh issue view printed unexpected JSON: %v", repo, id.Number, err)
	}
	tk := v.ticket(repo)
	for _, c := range v.Comments {
		tk.Comments = append(tk.Comments, tracker.Comment{Author: c.Author.Login, Time: c.CreatedAt, Body: c.Body})
	}
	// gh gives them in order already; a stable sort keeps it so if a
	// later gh doesn't.
	sort.SliceStable(tk.Comments, func(i, j int) bool { return tk.Comments[i].Time.Before(tk.Comments[j].Time) })
	return tk, nil
}

// projectRepos returns the project's GitHub repos as owner/name, each once
// (compared without case, as GitHub compares them), in the config's order
// and spelling.
func projectRepos(p config.Project) ([]string, error) {
	if p.Tracker.Kind != "" && p.Tracker.Kind != config.TrackerGitHub {
		return nil, fmt.Errorf("project %q: tracker %q is not GitHub Issues", p.Name, p.Tracker.Kind)
	}
	var repos []string
	seen := map[string]bool{}
	for _, r := range p.Repos {
		if r.GitHub.Owner == "" || r.GitHub.Name == "" {
			return nil, fmt.Errorf("project %q: repo %s has no GitHub owner/name", p.Name, r.Path)
		}
		name := r.GitHub.String()
		if k := strings.ToLower(name); !seen[k] {
			seen[k] = true
			repos = append(repos, name)
		}
	}
	if len(repos) == 0 {
		return nil, fmt.Errorf("project %q has no repos to read tickets from", p.Name)
	}
	return repos, nil
}

// listFields are the gh issue list --json fields the backlog needs, and
// viewFields what gh issue view reads for the first prompt.
const (
	listFields = "number,title,body,state,url,createdAt,author,labels,assignees"
	viewFields = listFields + ",comments"
)

type named struct {
	Name string `json:"name"`
}

type login struct {
	Login string `json:"login"`
}

// listedIssue is one issue as gh issue list and gh issue view print it. A
// deleted account prints as a null author, which leaves Login empty.
type listedIssue struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	Body      string    `json:"body"`
	State     string    `json:"state"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	Author    login     `json:"author"`
	Labels    []named   `json:"labels"`
	Assignees []login   `json:"assignees"`
}

func (l listedIssue) ticket(repo string) tracker.Ticket {
	tk := tracker.Ticket{Repo: repo, Number: l.Number, Title: l.Title, Body: l.Body, State: l.State,
		URL: l.URL, Created: l.CreatedAt, Author: l.Author.Login}
	for _, x := range l.Labels {
		tk.Labels = append(tk.Labels, x.Name)
	}
	for _, x := range l.Assignees {
		tk.Assignees = append(tk.Assignees, x.Login)
	}
	return tk
}

type viewedIssue struct {
	listedIssue
	Comments []struct {
		Author    login     `json:"author"`
		Body      string    `json:"body"`
		CreatedAt time.Time `json:"createdAt"`
	} `json:"comments"`
}

// readRepos lists each repo's open issues and merges them newest first. A
// repo with GitHub Issues turned off adds none. Two names for one repo (an old name GitHub redirects to the new one)
// return the same issues; each is listed once, matched by URL, under the
// first name that returned it.
func (t *Tracker) readRepos(ctx context.Context, repos []string) ([]tracker.Ticket, error) {
	limit := t.Limit
	if limit <= 0 {
		limit = DefaultLimit
	}
	var all []tracker.Ticket
	seen := map[string]bool{}
	for _, repo := range repos {
		out, err := t.run(ctx, "issue", "list", "--repo", repo, "--state", "open",
			"--limit", strconv.Itoa(limit), "--json", listFields)
		if ghcli.IsKind(err, ghcli.IssuesDisabled) {
			// A repo with Issues turned off has no tickets of its own
			// (its work may live on the board, in another repo). It
			// adds nothing rather than failing the whole read (FR-003).
			continue
		}
		if err != nil {
			return nil, wrap(err, "list the open issues of "+repo,
				"check the repo's origin remote, and that your gh login can see the repository")
		}
		var listed []listedIssue
		if err := json.Unmarshal(out, &listed); err != nil {
			return nil, fmt.Errorf("list the open issues of %s: gh issue list printed unexpected JSON: %v", repo, err)
		}
		for _, l := range listed {
			if l.State != "" && !strings.EqualFold(l.State, "OPEN") {
				continue
			}
			if l.URL != "" {
				if seen[l.URL] {
					continue
				}
				seen[l.URL] = true
			}
			all = append(all, l.ticket(repo))
		}
	}
	SortNewest(all)
	return all, nil
}

// SortNewest orders tickets newest first. Tickets created in the same second
// go by repo name, then by higher number, so the order never changes from
// one read to the next.
func SortNewest(ts []tracker.Ticket) {
	sort.SliceStable(ts, func(i, j int) bool {
		a, b := ts[i], ts[j]
		if !a.Created.Equal(b.Created) {
			return a.Created.After(b.Created)
		}
		if ra, rb := strings.ToLower(a.Repo), strings.ToLower(b.Repo); ra != rb {
			return ra < rb
		}
		return a.Number > b.Number
	})
}

// run runs a gh command after checking that it only reads, and returns
// what it printed on stdout.
func (t *Tracker) run(ctx context.Context, args ...string) ([]byte, error) {
	if err := readOnly(args); err != nil {
		return nil, err
	}
	res, err := t.gh().Run(ctx, args...)
	return res.Stdout, err
}

// graphql runs a GraphQL query after checking that it only reads.
func (t *Tracker) graphql(ctx context.Context, query string, vars ghcli.Vars, out any) error {
	if err := readOnly(ghcli.GraphQLArgs(query, vars)); err != nil {
		return err
	}
	return t.gh().GraphQL(ctx, query, vars, out)
}

func (t *Tracker) gh() *ghcli.Client {
	if t.GH == nil {
		return ghcli.New()
	}
	return t.GH
}

var mutation = regexp.MustCompile(`(?i)\bmutation\b`)

// readOnly refuses any gh argument list but the reads this package makes:
// gh issue list, gh issue view, and gh api graphql with a query that is no
// mutation, sent without another method (FR-006).
func readOnly(args []string) error {
	refuse := func() error {
		return fmt.Errorf("tracker/github only reads, and refuses to run gh %s", strings.Join(args, " "))
	}
	if len(args) < 2 {
		return refuse()
	}
	switch args[0] + " " + args[1] {
	case "issue list", "issue view":
		return nil
	case "api graphql":
		for _, a := range args[2:] {
			if a == "-X" || strings.HasPrefix(a, "--method") || strings.HasPrefix(a, "query=") && mutation.MatchString(a) {
				return refuse()
			}
		}
		return nil
	}
	return refuse()
}

// wrap names what failed, and adds fix to a not-found error that has none.
func wrap(err error, what, fix string) error {
	var ge *ghcli.Error
	if errors.As(err, &ge) && ge.Kind == ghcli.NotFound && ge.Fix == "" {
		ge.Fix = fix
	}
	return fmt.Errorf("%s: %w", what, err)
}
