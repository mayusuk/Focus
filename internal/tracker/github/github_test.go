package github

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/tracker"
)

// reply is what the fake gh prints for one call.
type reply struct {
	stdout []byte
	stderr []byte
	exit   int
}

func file(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func ok(t *testing.T, name string) reply { return reply{stdout: file(t, name)} }

// fakeGH replays recorded output, keyed by what each call asks for (see
// callKey), and records every argument list. It fails the test on any call
// it has no reply for, and on any argument list that would write.
type fakeGH struct {
	t       *testing.T
	mu      sync.Mutex
	replies map[string]reply
	calls   [][]string
}

func newFake(t *testing.T, replies map[string]reply) (*fakeGH, *Tracker) {
	f := &fakeGH{t: t, replies: replies}
	return f, New(&ghcli.Client{Runner: ghcli.RunnerFunc(f.run)})
}

func (f *fakeGH) run(ctx context.Context, args []string) (ghcli.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, slices.Clone(args))
	if why := writes(args); why != "" {
		f.t.Errorf("gh %q would write: %s", args, why)
	}
	k := callKey(args)
	r, ok := f.replies[k]
	if !ok {
		f.t.Errorf("no recorded reply for %q (gh %q)", k, args)
		return ghcli.Result{ExitCode: 1, Stderr: []byte("no reply")}, nil
	}
	return ghcli.Result{Stdout: r.stdout, Stderr: r.stderr, ExitCode: r.exit}, nil
}

func (f *fakeGH) keys() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	var ks []string
	for _, c := range f.calls {
		ks = append(ks, callKey(c))
	}
	return ks
}

// callKey names a call: "graphql organization <cursor>", "list <repo>" or
// "view <repo> <number>".
func callKey(args []string) string {
	switch {
	case len(args) >= 2 && args[0] == "api" && args[1] == "graphql":
		owner, after := "?", ""
		for i, a := range args {
			if strings.HasPrefix(a, "query=") {
				switch {
				case strings.Contains(a, "owner: organization("):
					owner = "organization"
				case strings.Contains(a, "owner: user("):
					owner = "user"
				}
			}
			if i > 0 && args[i-1] == "-f" && strings.HasPrefix(a, "after=") {
				after = strings.TrimPrefix(a, "after=")
			}
		}
		return strings.TrimSpace("graphql " + owner + " " + after)
	case len(args) >= 4 && args[0] == "issue" && args[1] == "list":
		return "list " + flag(args, "--repo")
	case len(args) >= 3 && args[0] == "issue" && args[1] == "view":
		return "view " + flag(args, "--repo") + " " + args[2]
	}
	return strings.Join(args, " ")
}

func flag(args []string, name string) string {
	for i := range args[:len(args)-1] {
		if args[i] == name {
			return args[i+1]
		}
	}
	return ""
}

// writeSubcommands are gh subcommands that change something on GitHub.
var writeSubcommands = []string{
	"edit", "comment", "close", "reopen", "create", "delete", "lock", "unlock", "pin", "unpin",
	"transfer", "develop", "merge", "review", "ready", "item-add", "item-edit", "item-delete",
	"item-archive", "field-create", "field-delete", "link", "unlink", "copy", "mark-template",
}

// writes says why a gh argument list would change something on GitHub, or
// "" when it only reads. It is written apart from the package's own
// readOnly guard, so a test checks the guard rather than trusting it.
func writes(args []string) string {
	for i, a := range args {
		if strings.Contains(strings.ToLower(a), "mutation") {
			return "a GraphQL mutation"
		}
		if (a == "-X" || a == "--method") && i+1 < len(args) && !strings.EqualFold(args[i+1], "GET") {
			return "HTTP method " + args[i+1]
		}
		if strings.HasPrefix(a, "--method=") && !strings.EqualFold(strings.TrimPrefix(a, "--method="), "GET") {
			return "HTTP method " + a
		}
	}
	if len(args) >= 2 && slices.Contains(writeSubcommands, args[1]) {
		return "the subcommand " + args[0] + " " + args[1]
	}
	return ""
}

func project(board *config.Board, repos ...string) config.Project {
	p := config.Project{Name: "acme", Tracker: config.Tracker{Kind: config.TrackerGitHub, Board: board}}
	for _, r := range repos {
		owner, name, _ := strings.Cut(r, "/")
		p.Repos = append(p.Repos, config.Repo{Path: "/code/" + name, Base: "main",
			GitHub: config.GitHubRepo{Owner: owner, Name: name}})
	}
	return p
}

func refs(ts []tracker.Ticket) []string {
	out := []string{}
	for _, tk := range ts {
		out = append(out, tk.ID().String())
	}
	return out
}

func checkPositions(t *testing.T, ts []tracker.Ticket) {
	t.Helper()
	for i, tk := range ts {
		if tk.Position != i {
			t.Errorf("%s: position %d, want %d", tk.ID(), tk.Position, i)
		}
	}
}

const page2Cursor = "Y3Vyc29yOnYyOpLMAQ=="

func acmeBoard(t *testing.T) map[string]reply {
	return map[string]reply{
		"graphql organization":                ok(t, "org_page1.json"),
		"graphql organization " + page2Cursor: ok(t, "org_page2.json"),
		"list acme/checkout":                  ok(t, "list_checkout.json"),
		"list acme/api":                       ok(t, "list_api.json"),
	}
}

// TestListBoard covers a two-page organisation board with issues from two
// project repos, a draft, a pull request, an archived item, a closed
// issue, an issue from a repo outside the project and a redacted item,
// then the repos' issues that are not on the board.
func TestListBoard(t *testing.T) {
	f, tr := newFake(t, acmeBoard(t))
	got, err := tr.List(context.Background(), project(&config.Board{Owner: "acme", Number: 7}, "acme/checkout", "acme/api"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		// The board, in position order, across both pages.
		"acme/checkout#12", "acme/api#40", "acme/checkout#9", "acme/api#38",
		// Not on the board: newest first; api#44 and checkout#15 share a
		// second, so the repo name decides.
		"acme/checkout#16", "acme/api#44", "acme/checkout#15",
	}
	if !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List =\n%v\nwant\n%v", refs(got), want)
	}
	checkPositions(t, got)

	first := got[0]
	wantFirst := tracker.Ticket{Repo: "acme/checkout", Number: 12, Title: "Pay with saved card",
		Body: "Body of acme/checkout#12.", Author: "dev1", Labels: []string{"feature"}, Assignees: []string{"dev2"},
		State: "OPEN", URL: "https://github.com/acme/checkout/issues/12",
		Created: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)}
	if !reflect.DeepEqual(first, wantFirst) {
		t.Errorf("first ticket =\n%+v\nwant\n%+v", first, wantFirst)
	}
	if got[3].Author != "" {
		t.Errorf("api#38 author = %q, want empty for a deleted account", got[3].Author)
	}
	if got[4].Body != "Body of acme/checkout#16." || got[4].Title != "Newest of all" {
		t.Errorf("checkout#16 = %+v", got[4])
	}

	// The second page asks as an organisation straight away, with the
	// first page's cursor as a string.
	wantCalls := []string{"graphql organization", "graphql organization " + page2Cursor, "list acme/checkout", "list acme/api"}
	if !reflect.DeepEqual(f.keys(), wantCalls) {
		t.Errorf("calls = %v, want %v", f.keys(), wantCalls)
	}
	page1 := f.calls[0]
	for _, pair := range [][2]string{{"-F", "first=100"}, {"-F", "number=7"}, {"-f", "owner=acme"}} {
		if !hasPair(page1, pair) {
			t.Errorf("page 1 args lack %s %s: %q", pair[0], pair[1], page1)
		}
	}
	if !hasPair(f.calls[1], [2]string{"-f", "after=" + page2Cursor}) {
		t.Errorf("page 2 args lack -f after=<cursor>: %q", f.calls[1])
	}
	if q := flagValue(page1, "query="); !strings.Contains(q, "orderBy: {field: POSITION, direction: ASC}") || !strings.Contains(q, "first: $first") {
		t.Errorf("board query does not read 100 a page in position order:\n%s", q)
	}
	wantList := []string{"issue", "list", "--repo", "acme/checkout", "--state", "open", "--limit", "500", "--json",
		"number,title,body,state,url,createdAt,author,labels,assignees"}
	if !reflect.DeepEqual(f.calls[2], wantList) {
		t.Errorf("list args = %q, want %q", f.calls[2], wantList)
	}
}

func hasPair(args []string, pair [2]string) bool {
	for i := range args[:len(args)-1] {
		if args[i] == pair[0] && args[i+1] == pair[1] {
			return true
		}
	}
	return false
}

func flagValue(args []string, prefix string) string {
	for _, a := range args {
		if strings.HasPrefix(a, prefix) {
			return strings.TrimPrefix(a, prefix)
		}
	}
	return ""
}

// TestListBoardRepoCase: repos compare without case, and tickets take the
// config's spelling.
func TestListBoardRepoCase(t *testing.T) {
	replies := acmeBoard(t)
	replies["list Acme/Checkout"] = replies["list acme/checkout"]
	replies["list ACME/api"] = replies["list acme/api"]
	_, tr := newFake(t, replies)
	got, err := tr.List(context.Background(), project(&config.Board{Owner: "acme", Number: 7}, "Acme/Checkout", "ACME/api"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"Acme/Checkout#12", "ACME/api#40", "Acme/Checkout#9", "ACME/api#38",
		"Acme/Checkout#16", "ACME/api#44", "Acme/Checkout#15"}
	if !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List =\n%v\nwant\n%v", refs(got), want)
	}
}

// TestListBoardRenamedRepo: a repo whose origin remote still has its old
// name. The board names the new one; the repo's own list, which GitHub
// redirects, returns the same URLs, so its board items stay.
func TestListBoardRenamedRepo(t *testing.T) {
	replies := acmeBoard(t)
	replies["list acme/old-api"] = replies["list acme/api"]
	_, tr := newFake(t, replies)
	got, err := tr.List(context.Background(), project(&config.Board{Owner: "acme", Number: 7}, "acme/old-api"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"acme/old-api#40", "acme/old-api#38", "acme/old-api#44"}
	if !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List = %v, want %v", refs(got), want)
	}
}

// TestListBoardUserFallback: an owner given as owner/number is asked about
// as an organisation, then as a user; the answer is remembered.
func TestListBoardUserFallback(t *testing.T) {
	f, tr := newFake(t, map[string]reply{
		"graphql organization": {stdout: file(t, "org_not_found.json"), stderr: []byte("gh: Could not resolve to an Organization with the login of 'mayusuk'.\n"), exit: 1},
		"graphql user":         ok(t, "user_page1.json"),
		"list mayusuk/Focus":   {stdout: []byte("[]")},
	})
	p := project(&config.Board{Owner: "mayusuk", Number: 2}, "mayusuk/Focus")
	got, err := tr.List(context.Background(), p)
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"mayusuk/Focus#7", "mayusuk/Focus#5"}; !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List = %v, want %v", refs(got), want)
	}
	if _, err := tr.List(context.Background(), p); err != nil {
		t.Fatal(err)
	}
	want := []string{"graphql organization", "graphql user", "list mayusuk/Focus", "graphql user", "list mayusuk/Focus"}
	if !reflect.DeepEqual(f.keys(), want) {
		t.Errorf("calls = %v, want %v", f.keys(), want)
	}
}

// TestListBoardKindFromURL: a board given by URL says what its owner is.
func TestListBoardKindFromURL(t *testing.T) {
	b, err := config.ParseBoard("https://github.com/users/mayusuk/projects/2")
	if err != nil {
		t.Fatal(err)
	}
	f, tr := newFake(t, map[string]reply{
		"graphql user":       ok(t, "user_page1.json"),
		"list mayusuk/Focus": {stdout: []byte("[]")},
	})
	if _, err := tr.List(context.Background(), project(&b, "mayusuk/Focus")); err != nil {
		t.Fatal(err)
	}
	if want := []string{"graphql user", "list mayusuk/Focus"}; !reflect.DeepEqual(f.keys(), want) {
		t.Errorf("calls = %v, want %v", f.keys(), want)
	}
}

func TestListBoardErrors(t *testing.T) {
	notFoundAsOrg := reply{stdout: []byte(`{"data":{"owner":null},"errors":[{"type":"NOT_FOUND","path":["owner"],"message":"Could not resolve to an Organization with the login of 'nobody-here'."}]}`), exit: 1}
	tests := []struct {
		name    string
		board   config.Board
		replies map[string]reply
		kind    ghcli.Kind
		says    []string
	}{
		{
			name:  "missing read:project",
			board: config.Board{Owner: "acme", Number: 7},
			replies: map[string]reply{
				"graphql organization": {stdout: file(t, "missing_scope.json"), stderr: []byte("gh: Your token has not been granted the required scopes\n"), exit: 1},
			},
			kind: ghcli.InsufficientScopes,
			says: []string{"read board acme/7", "gh auth refresh -s read:project"},
		},
		{
			name:  "no such board",
			board: config.Board{Owner: "acme", Number: 99},
			replies: map[string]reply{
				"graphql organization": {stdout: file(t, "board_not_found.json"), exit: 1},
			},
			kind: ghcli.NotFound,
			says: []string{"acme has no board 99", "github.com/orgs/<owner>/projects/<number>", "Could not resolve to a ProjectV2"},
		},
		{
			name:  "no such organisation or user",
			board: config.Board{Owner: "nobody-here", Number: 1},
			replies: map[string]reply{
				"graphql organization": notFoundAsOrg,
				"graphql user":         {stdout: file(t, "user_not_found.json"), exit: 1},
			},
			kind: ghcli.NotFound,
			says: []string{`no organisation or user "nobody-here"`, "check the board's owner"},
		},
		{
			name:  "no such user, from a URL",
			board: config.Board{Owner: "nobody-here", Number: 1, OwnerKind: config.OwnerUser},
			replies: map[string]reply{
				"graphql user": {stdout: file(t, "user_not_found.json"), exit: 1},
			},
			kind: ghcli.NotFound,
			says: []string{`no user "nobody-here"`},
		},
		{
			name:  "not logged in",
			board: config.Board{Owner: "acme", Number: 7},
			replies: map[string]reply{
				"graphql organization": {stderr: file(t, "not_logged_in.stderr"), exit: 4},
			},
			kind: ghcli.NotLoggedIn,
			says: []string{"gh auth login"},
		},
		{
			name:  "a page with more but no cursor",
			board: config.Board{Owner: "acme", Number: 7},
			replies: map[string]reply{
				"graphql organization": {stdout: []byte(`{"data":{"owner":{"projectV2":{"items":{"pageInfo":{"hasNextPage":true,"endCursor":""},"nodes":[]}}}}}`)},
			},
			kind: ghcli.Other,
			says: []string{"gives no new cursor"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, tr := newFake(t, tt.replies)
			b := tt.board
			got, err := tr.List(context.Background(), project(&b, "acme/checkout"))
			if err == nil {
				t.Fatalf("List = %v, want an error", refs(got))
			}
			if k := ghcli.KindOf(err); k != tt.kind {
				t.Errorf("kind = %v, want %v (%v)", k, tt.kind, err)
			}
			for _, s := range tt.says {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not say %q", err, s)
				}
			}
		})
	}
}

// TestListNoBoard merges two repos newest first.
func TestListNoBoard(t *testing.T) {
	f, tr := newFake(t, map[string]reply{
		"list acme/checkout": ok(t, "list_checkout.json"),
		"list acme/api":      ok(t, "list_api.json"),
	})
	got, err := tr.List(context.Background(), project(nil, "acme/checkout", "acme/api"))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"acme/checkout#16", "acme/api#44", "acme/checkout#15", "acme/api#40",
		"acme/checkout#12", "acme/checkout#9", "acme/api#38"}
	if !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List =\n%v\nwant\n%v", refs(got), want)
	}
	checkPositions(t, got)
	if want := []string{"list acme/checkout", "list acme/api"}; !reflect.DeepEqual(f.keys(), want) {
		t.Errorf("calls = %v, want %v", f.keys(), want)
	}
	for _, tk := range got {
		if tk.Comments != nil {
			t.Errorf("%s has comments; List leaves them to Get", tk.ID())
		}
	}
}

// TestListNoBoardDuplicates: a repo named twice is read once, and an issue
// returned under two names is listed once.
func TestListNoBoardDuplicates(t *testing.T) {
	f, tr := newFake(t, map[string]reply{
		"list acme/api":     ok(t, "list_api.json"),
		"list acme/old-api": ok(t, "list_api.json"),
	})
	got, err := tr.List(context.Background(), project(nil, "acme/api", "ACME/api", "acme/old-api"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"acme/api#44", "acme/api#40", "acme/api#38"}; !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List = %v, want %v", refs(got), want)
	}
	if want := []string{"list acme/api", "list acme/old-api"}; !reflect.DeepEqual(f.keys(), want) {
		t.Errorf("calls = %v, want %v", f.keys(), want)
	}
}

// issuesDisabled is what gh issue list and gh issue view print for a repo
// with GitHub Issues turned off.
func issuesDisabled(t *testing.T) reply {
	return reply{stderr: file(t, "issues_disabled.stderr"), exit: 1}
}

// TestListBoardIssuesDisabled: a project repo with Issues turned off adds
// no tickets, and the board and the other repos still load.
func TestListBoardIssuesDisabled(t *testing.T) {
	replies := acmeBoard(t)
	replies["list acme/infra"] = issuesDisabled(t)
	f, tr := newFake(t, replies)
	got, err := tr.List(context.Background(), project(&config.Board{Owner: "acme", Number: 7}, "acme/checkout", "acme/infra", "acme/api"))
	if err != nil {
		t.Fatalf("List: %v, want the board and the other repos", err)
	}
	want := []string{"acme/checkout#12", "acme/api#40", "acme/checkout#9", "acme/api#38",
		"acme/checkout#16", "acme/api#44", "acme/checkout#15"}
	if !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List =\n%v\nwant\n%v", refs(got), want)
	}
	checkPositions(t, got)
	wantCalls := []string{"graphql organization", "graphql organization " + page2Cursor,
		"list acme/checkout", "list acme/infra", "list acme/api"}
	if !reflect.DeepEqual(f.keys(), wantCalls) {
		t.Errorf("calls = %v, want %v", f.keys(), wantCalls)
	}
}

// TestListNoBoardIssuesDisabled: without a board, a repo with Issues turned
// off adds nothing, and a project whose only repo has them off has an empty
// backlog, not an error.
func TestListNoBoardIssuesDisabled(t *testing.T) {
	_, tr := newFake(t, map[string]reply{
		"list acme/infra": issuesDisabled(t),
		"list acme/api":   ok(t, "list_api.json"),
	})
	got, err := tr.List(context.Background(), project(nil, "acme/infra", "acme/api"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"acme/api#44", "acme/api#40", "acme/api#38"}; !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List = %v, want %v", refs(got), want)
	}

	got, err = tr.List(context.Background(), project(nil, "acme/infra"))
	if err != nil || len(got) != 0 {
		t.Errorf("List = %v, %v; want no tickets and no error", refs(got), err)
	}
}

// TestListIssuesDisabledKeepsOtherErrors: skipping a repo with Issues
// turned off doesn't hide another repo's failure.
func TestListIssuesDisabledKeepsOtherErrors(t *testing.T) {
	_, tr := newFake(t, map[string]reply{
		"list acme/infra": issuesDisabled(t),
		"list acme/nope":  {stderr: file(t, "repo_not_found.stderr"), exit: 1},
	})
	_, err := tr.List(context.Background(), project(nil, "acme/infra", "acme/nope"))
	if !ghcli.IsKind(err, ghcli.NotFound) || !strings.Contains(err.Error(), "list the open issues of acme/nope") {
		t.Errorf("err = %v, want acme/nope not found", err)
	}
}

func TestListSkipsClosedFromList(t *testing.T) {
	_, tr := newFake(t, map[string]reply{
		"list acme/api": {stdout: []byte(`[{"number":1,"state":"CLOSED","url":"u1","createdAt":"2026-11-01T00:00:00Z","author":null},
			{"number":2,"state":"OPEN","url":"u2","createdAt":"2026-11-01T00:00:00Z","author":null}]`)},
	})
	got, err := tr.List(context.Background(), project(nil, "acme/api"))
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"acme/api#2"}; !reflect.DeepEqual(refs(got), want) {
		t.Errorf("List = %v, want %v", refs(got), want)
	}
}

func TestListRepoErrors(t *testing.T) {
	tests := []struct {
		name  string
		reply reply
		kind  ghcli.Kind
		says  []string
	}{
		{"repo not found", reply{stderr: file(t, "repo_not_found.stderr"), exit: 1}, ghcli.NotFound,
			[]string{"list the open issues of acme/nope", "origin remote", "Could not resolve to a Repository"}},
		{"not logged in", reply{stderr: file(t, "not_logged_in.stderr"), exit: 4}, ghcli.NotLoggedIn,
			[]string{"gh is not logged in: run gh auth login"}},
		{"unreadable JSON", reply{stdout: []byte("{")}, ghcli.Other, []string{"unexpected JSON"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, tr := newFake(t, map[string]reply{"list acme/nope": tt.reply})
			_, err := tr.List(context.Background(), project(nil, "acme/nope"))
			if err == nil {
				t.Fatal("List succeeded, want an error")
			}
			if k := ghcli.KindOf(err); k != tt.kind {
				t.Errorf("kind = %v, want %v (%v)", k, tt.kind, err)
			}
			for _, s := range tt.says {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("error %q does not say %q", err, s)
				}
			}
		})
	}
}

func TestProjectErrors(t *testing.T) {
	noGitHub := project(nil)
	noGitHub.Repos = []config.Repo{{Path: "/code/local"}}
	jira := project(nil, "acme/api")
	jira.Tracker.Kind = "jira"
	for name, p := range map[string]config.Project{
		"no repos":           project(nil),
		"a repo with no gh":  noGitHub,
		"another tracker":    jira,
		"no repos, a board:": project(&config.Board{Owner: "acme", Number: 7}),
	} {
		t.Run(name, func(t *testing.T) {
			f, tr := newFake(t, nil)
			if _, err := tr.List(context.Background(), p); err == nil {
				t.Error("List succeeded, want an error")
			}
			if _, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "acme/api", Number: 1}); err == nil {
				t.Error("Get succeeded, want an error")
			}
			if len(f.calls) != 0 {
				t.Errorf("gh ran: %q", f.calls)
			}
		})
	}
}

func TestGet(t *testing.T) {
	f, tr := newFake(t, map[string]reply{"view acme/checkout 12": ok(t, "view_checkout_12.json")})
	p := project(nil, "acme/checkout", "acme/api")
	got, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "ACME/checkout", Number: 12})
	if err != nil {
		t.Fatal(err)
	}
	if got.ID() != (tracker.TicketID{Repo: "acme/checkout", Number: 12}) || got.Title != "Pay with saved card" ||
		got.Author != "dev1" || !strings.HasPrefix(got.Body, "Let customers pay") ||
		!reflect.DeepEqual(got.Labels, []string{"feature"}) || !reflect.DeepEqual(got.Assignees, []string{"dev2"}) ||
		got.State != "OPEN" || got.URL != "https://github.com/acme/checkout/issues/12" ||
		!got.Created.Equal(time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)) {
		t.Errorf("Get = %+v", got)
	}
	want := []tracker.Comment{
		{Author: "dev2", Time: time.Date(2026, 11, 4, 10, 0, 0, 0, time.UTC), Body: "Which payment provider holds the cards?"},
		{Author: "dev1", Time: time.Date(2026, 11, 4, 11, 30, 0, 0, time.UTC), Body: "Stripe. Use the customer's default payment method."},
		{Author: "", Time: time.Date(2026, 11, 5, 8, 0, 0, 0, time.UTC), Body: "A comment from an account that was deleted."},
	}
	if !reflect.DeepEqual(got.Comments, want) {
		t.Errorf("comments =\n%+v\nwant\n%+v", got.Comments, want)
	}
	wantArgs := []string{"issue", "view", "12", "--repo", "acme/checkout", "--json",
		"number,title,body,state,url,createdAt,author,labels,assignees,comments"}
	if !reflect.DeepEqual(f.calls[0], wantArgs) {
		t.Errorf("args = %q, want %q", f.calls[0], wantArgs)
	}
}

func TestGetErrors(t *testing.T) {
	p := project(nil, "acme/checkout")
	f, tr := newFake(t, map[string]reply{
		"view acme/checkout 999": {stderr: []byte("GraphQL: Could not resolve to an issue or pull request with the number of 999. (repository.issue)\n"), exit: 1},
		"view acme/checkout 5":   {stdout: []byte("not json")},
	})
	_, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "acme/checkout", Number: 999})
	if !ghcli.IsKind(err, ghcli.NotFound) || !strings.Contains(err.Error(), "read acme/checkout#999") ||
		!strings.Contains(err.Error(), "check that the issue exists") {
		t.Errorf("err = %v, want not found naming the ticket", err)
	}
	if _, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "acme/checkout", Number: 5}); err == nil ||
		!strings.Contains(err.Error(), "unexpected JSON") {
		t.Errorf("err = %v, want unexpected JSON", err)
	}
	n := len(f.calls)
	if _, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "acme/website", Number: 3}); err == nil ||
		!strings.Contains(err.Error(), "not one of project") {
		t.Errorf("err = %v, want a repo outside the project refused", err)
	}
	if _, err := tr.Get(context.Background(), p, tracker.TicketID{Repo: "acme/checkout", Number: 0}); err == nil {
		t.Error("Get(#0) succeeded")
	}
	if len(f.calls) != n {
		t.Errorf("gh ran for a refused ticket: %q", f.calls[n:])
	}
}

// TestGetIssuesDisabled: asking for one ticket in a repo with Issues turned
// off is an error, of its own kind, naming the ticket.
func TestGetIssuesDisabled(t *testing.T) {
	_, tr := newFake(t, map[string]reply{"view acme/infra 3": issuesDisabled(t)})
	_, err := tr.Get(context.Background(), project(nil, "acme/infra"), tracker.TicketID{Repo: "acme/infra", Number: 3})
	if !ghcli.IsKind(err, ghcli.IssuesDisabled) || !strings.Contains(err.Error(), "read acme/infra#3") ||
		!strings.Contains(err.Error(), "GitHub Issues turned off") {
		t.Errorf("err = %v, want issues disabled naming the ticket", err)
	}
}

// TestReadOnly runs every operation the tracker has, with and without a
// board and through the user fallback, and fails if any gh argument list
// it built would write (FR-006).
func TestReadOnly(t *testing.T) {
	// The check itself catches writes, so a pass below means something.
	for _, w := range [][]string{
		{"issue", "edit", "12", "--add-label", "x"},
		{"issue", "comment", "12", "--body", "hi"},
		{"issue", "close", "12"},
		{"api", "graphql", "-f", "query=mutation { addComment(input: {}) { clientMutationId } }"},
		{"api", "-X", "PATCH", "repos/acme/api/issues/12"},
		{"api", "--method=POST", "repos/acme/api/issues/12/comments"},
		{"project", "item-edit", "--id", "x"},
	} {
		if writes(w) == "" {
			t.Errorf("writes(%q) = \"\", want it caught", w)
		}
		if err := readOnly(w); err == nil {
			t.Errorf("readOnly(%q) = nil, want it refused", w)
		}
	}

	replies := acmeBoard(t)
	replies["view acme/checkout 12"] = ok(t, "view_checkout_12.json")
	replies["graphql user"] = ok(t, "user_page1.json")
	replies["list mayusuk/Focus"] = reply{stdout: []byte("[]")}
	f, tr := newFake(t, replies)
	ctx := context.Background()
	acme := project(&config.Board{Owner: "acme", Number: 7}, "acme/checkout", "acme/api")
	if _, err := tr.List(ctx, acme); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.List(ctx, project(nil, "acme/checkout", "acme/api")); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.List(ctx, project(&config.Board{Owner: "mayusuk", Number: 2, OwnerKind: config.OwnerUser}, "mayusuk/Focus")); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Get(ctx, acme, tracker.TicketID{Repo: "acme/checkout", Number: 12}); err != nil {
		t.Fatal(err)
	}
	if len(f.calls) < 7 {
		t.Fatalf("only %d calls ran", len(f.calls))
	}
	for _, args := range f.calls {
		if why := writes(args); why != "" {
			t.Errorf("gh %q would write: %s", args, why)
		}
		if err := readOnly(args); err != nil {
			t.Errorf("readOnly refused a call the tracker made: %v", err)
		}
	}
}

// TestReadOnlyGuardRefuses: readOnly lets through only what the tracker
// runs, so a write never reaches gh even if code here builds one.
func TestReadOnlyGuardRefuses(t *testing.T) {
	for _, args := range [][]string{
		nil,
		{"issue"},
		{"issue", "create", "--title", "x"},
		{"issue", "reopen", "1"},
		{"pr", "list"},
		{"api", "repos/acme/api/issues"},
		{"api", "graphql", "-X", "POST", "-f", "query=query { x }"},
		{"api", "graphql", "-f", "query=  Mutation M { x }"},
	} {
		if err := readOnly(args); err == nil {
			t.Errorf("readOnly(%q) = nil", args)
		}
	}
	f, tr := newFake(t, nil)
	if _, err := tr.run(context.Background(), "issue", "edit", "1"); err == nil {
		t.Error("run(issue edit) succeeded")
	}
	if err := tr.graphql(context.Background(), "mutation { x }", nil, new(any)); err == nil {
		t.Error("graphql(mutation) succeeded")
	}
	if len(f.calls) != 0 {
		t.Errorf("gh ran: %q", f.calls)
	}
}

func TestSortNewestTies(t *testing.T) {
	at := time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	ts := []tracker.Ticket{
		{Repo: "acme/web", Number: 1, Created: at},
		{Repo: "Acme/api", Number: 2, Created: at},
		{Repo: "acme/api", Number: 9, Created: at},
		{Repo: "acme/web", Number: 3, Created: at.Add(time.Second)},
	}
	SortNewest(ts)
	if want := []string{"acme/web#3", "acme/api#9", "Acme/api#2", "acme/web#1"}; !reflect.DeepEqual(refs(ts), want) {
		t.Errorf("SortNewest = %v, want %v", refs(ts), want)
	}
}

// TestDefaultGH: a Tracker with no client runs the real gh. Only the
// fallback is checked; nothing runs.
func TestDefaultGH(t *testing.T) {
	tr := &Tracker{}
	if _, ok := tr.gh().Runner.(ghcli.Exec); !ok {
		t.Errorf("default runner = %T, want ghcli.Exec", tr.gh().Runner)
	}
}

func TestErrorsAreTyped(t *testing.T) {
	_, tr := newFake(t, map[string]reply{"graphql organization": {stdout: file(t, "missing_scope.json"), exit: 1}})
	_, err := tr.List(context.Background(), project(&config.Board{Owner: "acme", Number: 7}, "acme/api"))
	var ge *ghcli.Error
	if !errors.As(err, &ge) || ge.Scope != "read:project" {
		t.Fatalf("err = %v, want a *ghcli.Error asking for read:project", err)
	}
}
