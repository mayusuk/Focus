package main

import (
	"bytes"
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// call is one recorded gh invocation, decoded.
type call struct {
	args  []string
	kind  string            // "organization", "user", or "" for non-graphql
	vars  map[string]string // -f and -F values, as given
	typed map[string]bool   // which vars went with -F
}

func decodeCall(args []string) call {
	c := call{args: args, vars: map[string]string{}, typed: map[string]bool{}}
	for i := 0; i+1 < len(args); i++ {
		if args[i] != "-f" && args[i] != "-F" {
			continue
		}
		k, v, _ := strings.Cut(args[i+1], "=")
		if k == "query" {
			switch {
			case strings.Contains(v, "owner: organization("):
				c.kind = "organization"
			case strings.Contains(v, "owner: user("):
				c.kind = "user"
			}
			continue
		}
		c.vars[k] = v
		c.typed[k] = args[i] == "-F"
	}
	return c
}

// reply is a recorded gh result.
type reply struct {
	stdout, stderr string // testdata file names, or "" for none
	err            error
}

var errExit1 = errors.New("exit status 1")

// fakeGH answers each call with respond and records the calls.
type fakeGH struct {
	t       *testing.T
	calls   []call
	respond func(c call) reply
}

func (f *fakeGH) run(_ context.Context, args ...string) ([]byte, []byte, error) {
	c := decodeCall(args)
	f.calls = append(f.calls, c)
	r := f.respond(c)
	return f.file(r.stdout), f.file(r.stderr), r.err
}

func (f *fakeGH) file(name string) []byte {
	if name == "" {
		return nil
	}
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		f.t.Fatal(err)
	}
	return b
}

// orgBoard answers like GitHub for acme/7: an organisation board of two
// pages.
func orgBoard(c call) reply {
	if c.kind != "organization" {
		return reply{stdout: "err_user_not_found.json", stderr: "", err: errExit1}
	}
	switch c.vars["after"] {
	case "":
		return reply{stdout: "org_page1.json"}
	case "Y3Vyc29yOnYyOpLMAQ==":
		return reply{stdout: "org_page2.json"}
	}
	return reply{stderr: "unexpected cursor " + c.vars["after"], err: errExit1}
}

func refs(issues []Issue) []string {
	var out []string
	for _, is := range issues {
		out = append(out, is.Ref())
	}
	return out
}

func TestReadBoardJoinsPagesInOrderAndDropsNonBacklogItems(t *testing.T) {
	f := &fakeGH{t: t, respond: orgBoard}
	b, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 7}, nil)
	if err != nil {
		t.Fatal(err)
	}
	// Page 1 then page 2, in the order returned; the draft, the PR, the
	// closed, the archived and the redacted items are gone.
	want := []string{"acme/checkout#12", "acme/api#40", "acme/checkout#9", "acme/website#3", "acme/api#38"}
	if got := refs(b.Issues); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %v, want %v", got, want)
	}
	wantDropped := map[string]int{"draft": 1, "pull request": 1, "closed": 1, "archived": 1, "no access": 1}
	if !reflect.DeepEqual(b.Dropped, wantDropped) {
		t.Errorf("dropped = %v, want %v", b.Dropped, wantDropped)
	}
	if b.Pages != 2 || b.TotalCost != 5 || b.LastLimits.Remaining != 4995 {
		t.Errorf("pages %d, cost %d, remaining %d; want 2, 5, 4995", b.Pages, b.TotalCost, b.LastLimits.Remaining)
	}
	if b.OwnerKind != "organization" || b.Title != "Checkout" {
		t.Errorf("owner kind %q, title %q", b.OwnerKind, b.Title)
	}

	if len(f.calls) != 2 {
		t.Fatalf("%d gh calls, want 2", len(f.calls))
	}
	first, second := f.calls[0], f.calls[1]
	if _, ok := first.vars["after"]; ok {
		t.Errorf("first page sent a cursor: %v", first.vars)
	}
	if second.vars["after"] != "Y3Vyc29yOnYyOpLMAQ==" || second.typed["after"] {
		t.Errorf("second page cursor = %q (typed %v), want page 1's endCursor as a string", second.vars["after"], second.typed["after"])
	}
	if first.vars["withViews"] != "true" || second.vars["withViews"] != "false" {
		t.Errorf("withViews = %q then %q, want true then false", first.vars["withViews"], second.vars["withViews"])
	}
	for _, k := range []string{"number", "first", "withViews"} {
		if !first.typed[k] {
			t.Errorf("%s was not sent with -F, so GraphQL gets a string", k)
		}
	}
	if first.vars["owner"] != "acme" || first.typed["owner"] || first.vars["number"] != "7" || first.vars["first"] != "100" {
		t.Errorf("vars = %v", first.vars)
	}
}

func TestReadBoardKeepsIssueFields(t *testing.T) {
	f := &fakeGH{t: t, respond: orgBoard}
	b, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 7}, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := b.Issues[0]
	if got.Title != "Pay with saved card" || got.State != "OPEN" || got.Author != "dev1" ||
		!reflect.DeepEqual(got.Labels, []string{"feature"}) || !reflect.DeepEqual(got.Assignees, []string{"dev2"}) ||
		got.Status != "In Progress" || got.CreatedAt.Format("2006-01-02") != "2026-11-03" {
		t.Errorf("first issue = %+v", got)
	}
	last := b.Issues[len(b.Issues)-1]
	if last.Author != "" || last.Status != "" {
		t.Errorf("issue with a deleted author and no status = %+v", last)
	}
}

func TestReadBoardFiltersRepos(t *testing.T) {
	f := &fakeGH{t: t, respond: orgBoard}
	// Case differs from the board's on purpose: GitHub names are case-insensitive.
	b, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 7}, []string{"acme/checkout", "ACME/Api"})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"acme/checkout#12", "acme/api#40", "acme/checkout#9", "acme/api#38"}
	if got := refs(b.Issues); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %v, want %v", got, want)
	}
	if b.Dropped["other repo"] != 1 {
		t.Errorf("dropped = %v, want 1 other repo", b.Dropped)
	}
}

func TestReadBoardFallsBackToUserOwner(t *testing.T) {
	f := &fakeGH{t: t, respond: func(c call) reply {
		if c.kind == "organization" {
			return reply{stdout: "err_org_not_found.json", err: errExit1}
		}
		return reply{stdout: "user_page1.json"}
	}}
	b, err := ReadBoard(context.Background(), f.run, BoardRef{"mayusuk", 2}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if b.OwnerKind != "user" || !reflect.DeepEqual(refs(b.Issues), []string{"mayusuk/Focus#7", "mayusuk/Focus#5"}) {
		t.Errorf("kind %q, issues %v", b.OwnerKind, refs(b.Issues))
	}
	if len(f.calls) != 2 || f.calls[0].kind != "organization" || f.calls[1].kind != "user" {
		t.Errorf("calls = %v", f.calls)
	}
}

func TestReadBoardRemembersOwnerKindAcrossPages(t *testing.T) {
	pages := 0
	f := &fakeGH{t: t, respond: func(c call) reply {
		if c.kind == "organization" {
			return reply{stdout: "err_org_not_found.json", err: errExit1}
		}
		pages++
		if pages == 1 {
			return reply{stdout: "org_page1.json"} // has a next page
		}
		return reply{stdout: "org_page2.json"}
	}}
	if _, err := ReadBoard(context.Background(), f.run, BoardRef{"someone", 1}, nil); err != nil {
		t.Fatal(err)
	}
	var kinds []string
	for _, c := range f.calls {
		kinds = append(kinds, c.kind)
	}
	if want := []string{"organization", "user", "user"}; !reflect.DeepEqual(kinds, want) {
		t.Errorf("query kinds = %v, want %v", kinds, want)
	}
}

func TestReadBoardStopsOnARepeatedCursor(t *testing.T) {
	f := &fakeGH{t: t, respond: func(c call) reply { return reply{stdout: "org_page1.json"} }}
	_, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 7}, nil)
	if err == nil || !strings.Contains(err.Error(), "no new cursor") {
		t.Errorf("err = %v, want a no-new-cursor error", err)
	}
}

func TestViewsReportWhetherTheyShowPositionOrder(t *testing.T) {
	f := &fakeGH{t: t, respond: orgBoard}
	b, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 7}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(b.Views) != 3 {
		t.Fatalf("views = %+v", b.Views)
	}
	cases := []struct {
		position bool
		note     string
	}{
		{true, `view 1 "Backlog" (table): manual (position) order`},
		{true, `view 2 "Board" (board): manual (position) order; columns by Status: position order within each column`},
		{false, `view 3 "By priority" (table): sorted by Priority DESC: NOT position order; grouped by Repository: position order within each group; filter "label:bug" hides items Focus still lists`},
	}
	for i, c := range cases {
		v := b.Views[i]
		if v.ShowsPositionOrder() != c.position || v.Note() != c.note {
			t.Errorf("view %d: position %v, note %q; want %v, %q", i+1, v.ShowsPositionOrder(), v.Note(), c.position, c.note)
		}
	}
}

func TestGHErrorsBecomeClearMessages(t *testing.T) {
	cases := []struct {
		name     string
		reply    reply
		kind     ErrorKind
		contains []string
	}{
		{"not logged in", reply{stderr: "err_not_logged_in.stderr", err: errExit1}, ErrNotLoggedIn,
			[]string{"gh is not logged in", "gh auth login", "read:project"}},
		{"bad credentials", reply{stderr: "err_bad_credentials.stderr", err: errExit1}, ErrBadCredentials,
			[]string{"no longer valid", "gh auth login"}},
		{"board not found", reply{stdout: "err_board_not_found.json", stderr: "", err: errExit1}, ErrBoardNotFound,
			[]string{"board not found", "owner and number", "ProjectV2 with the number 99"}},
		{"missing scope", reply{stdout: "err_missing_scope.json", err: errExit1}, ErrMissingScope,
			[]string{"cannot read Projects boards", "gh auth refresh -s read:project"}},
		{"gh missing", reply{err: &exec.Error{Name: "gh", Err: exec.ErrNotFound}}, ErrGHMissing,
			[]string{"gh is not installed", "brew install gh"}},
		{"other failure", reply{stderr: "err_repo_not_found.stderr", err: errExit1}, ErrOther,
			[]string{"gh failed", "Could not resolve to a Repository"}},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := &fakeGH{t: t, respond: func(call) reply { return c.reply }}
			_, err := ReadBoard(context.Background(), f.run, BoardRef{"acme", 99}, nil)
			if !isKind(err, c.kind) {
				t.Fatalf("err = %v (%T), want kind %d", err, err, c.kind)
			}
			for _, s := range c.contains {
				if !strings.Contains(err.Error(), s) {
					t.Errorf("%q does not mention %q", err, s)
				}
			}
		})
	}
}

func TestOwnerNotFoundAsOrgOrUser(t *testing.T) {
	f := &fakeGH{t: t, respond: func(c call) reply {
		if c.kind == "organization" {
			return reply{stdout: "err_org_not_found.json", err: errExit1}
		}
		return reply{stdout: "err_user_not_found.json", err: errExit1}
	}}
	_, err := ReadBoard(context.Background(), f.run, BoardRef{"nobody-here", 1}, nil)
	if !isKind(err, ErrOwnerNotFound) || !strings.Contains(err.Error(), `no organisation or user "nobody-here"`) {
		t.Errorf("err = %v", err)
	}
}

func listRepos(c call) reply {
	repo := ""
	for i, a := range c.args {
		if a == "--repo" {
			repo = c.args[i+1]
		}
	}
	switch repo {
	case "acme/api":
		return reply{stdout: "list_api.json"}
	case "acme/checkout":
		return reply{stdout: "list_checkout.json"}
	}
	return reply{stderr: "err_repo_not_found.stderr", err: errExit1}
}

func TestNewestFirstMergesRepos(t *testing.T) {
	f := &fakeGH{t: t, respond: listRepos}
	issues, err := ReadNewest(context.Background(), f.run, []string{"acme/checkout", "acme/api"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	// checkout#15 and api#44 share a creation time: repo name breaks the tie.
	want := []string{"acme/checkout#16", "acme/api#44", "acme/checkout#15", "acme/api#40",
		"acme/checkout#12", "acme/checkout#9", "acme/api#38"}
	if got := refs(issues); !reflect.DeepEqual(got, want) {
		t.Errorf("issues = %v, want %v", got, want)
	}
	wantArgs := []string{"issue", "list", "--repo", "acme/checkout", "--state", "open", "--limit", "50", "--json", listFields}
	if !reflect.DeepEqual(f.calls[0].args, wantArgs) {
		t.Errorf("args = %v, want %v", f.calls[0].args, wantArgs)
	}
}

func TestNewestFirstListsEachIssueOnce(t *testing.T) {
	want := []string{"acme/checkout#16", "acme/api#44", "acme/checkout#15", "acme/api#40",
		"acme/checkout#12", "acme/checkout#9", "acme/api#38"}

	// A repo given twice, in any case, is read once.
	f := &fakeGH{t: t, respond: listRepos}
	issues, err := ReadNewest(context.Background(), f.run, []string{"acme/checkout", "acme/api", "Acme/Checkout", "ACME/API"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := refs(issues); !reflect.DeepEqual(got, want) {
		t.Errorf("repeated repo: issues = %v, want %v", got, want)
	}
	if len(f.calls) != 2 {
		t.Errorf("repeated repo: %d gh calls, want 2", len(f.calls))
	}

	// An old repo name that GitHub redirects returns the same issues, which
	// are kept under the first name given.
	f = &fakeGH{t: t, respond: func(c call) reply {
		for i, a := range c.args {
			if a == "--repo" && c.args[i+1] == "acme/old-api" {
				return reply{stdout: "list_api.json"}
			}
		}
		return listRepos(c)
	}}
	issues, err = ReadNewest(context.Background(), f.run, []string{"acme/checkout", "acme/api", "acme/old-api"}, 50)
	if err != nil {
		t.Fatal(err)
	}
	if got := refs(issues); !reflect.DeepEqual(got, want) {
		t.Errorf("renamed repo: issues = %v, want %v", got, want)
	}
	if len(f.calls) != 3 {
		t.Errorf("renamed repo: %d gh calls, want 3", len(f.calls))
	}
}

func TestNewestFirstErrors(t *testing.T) {
	f := &fakeGH{t: t, respond: listRepos}
	if _, err := ReadNewest(context.Background(), f.run, nil, 50); err == nil || !strings.Contains(err.Error(), "--repo") {
		t.Errorf("no repos: err = %v", err)
	}
	_, err := ReadNewest(context.Background(), f.run, []string{"acme/api", "acme/nope"}, 50)
	if err == nil || !strings.Contains(err.Error(), "repo acme/nope not found") {
		t.Errorf("missing repo: err = %v", err)
	}
	f.respond = func(call) reply { return reply{stderr: "err_not_logged_in.stderr", err: errExit1} }
	if _, err := ReadNewest(context.Background(), f.run, []string{"acme/api"}, 50); !isKind(err, ErrNotLoggedIn) {
		t.Errorf("not logged in: err = %v", err)
	}
}

func TestParseBoardRef(t *testing.T) {
	if r, err := ParseBoardRef("acme/7"); err != nil || r != (BoardRef{"acme", 7}) {
		t.Errorf("acme/7 = %v, %v", r, err)
	}
	for _, bad := range []string{"", "acme", "acme/", "/7", "acme/x", "acme/0", "acme/-1", "acme/7/8"} {
		if _, err := ParseBoardRef(bad); err == nil {
			t.Errorf("%q parsed", bad)
		}
	}
}

func runCLI(t *testing.T, respond func(call) reply, args ...string) (int, string, string) {
	t.Helper()
	f := &fakeGH{t: t, respond: respond}
	var out, errb bytes.Buffer
	code := run(context.Background(), args, f.run, &out, &errb)
	return code, out.String(), errb.String()
}

func TestCLIBoard(t *testing.T) {
	code, out, errOut := runCLI(t, orgBoard, "board", "acme/7", "--repo", "acme/checkout", "--repo", "acme/api")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	wantOut := "" +
		"  1  acme/checkout#12  Pay with saved card  [In Progress]\n" +
		"  2  acme/api#40  Add refunds endpoint  [Todo]\n" +
		"  3  acme/checkout#9  Fix rounding in totals  [Todo]\n" +
		"  4  acme/api#38  Rate-limit webhooks\n"
	if out != wantOut {
		t.Errorf("stdout:\n%s\nwant:\n%s", out, wantOut)
	}
	for _, s := range []string{
		`board acme/7 (organization) "Checkout" https://github.com/orgs/acme/projects/7`,
		`view 3 "By priority" (table): sorted by Priority DESC: NOT position order`,
		"4 open issues kept (dropped 1 closed, 1 pull request, 1 draft, 1 other repo, 1 archived, 1 no access); 2 page(s); rate-limit cost 5, 4995 of 5000 left",
	} {
		if !strings.Contains(errOut, s) {
			t.Errorf("stderr lacks %q:\n%s", s, errOut)
		}
	}
}

func TestCLIVerboseAndFlagsFirst(t *testing.T) {
	code, out, errOut := runCLI(t, orgBoard, "board", "-v", "--repo", "acme/website", "acme/7")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	want := "  1  acme/website#3  Landing page copy  [Todo]\n     by dev1, created 2026-11-06T09:00:00Z, labels [], assignees []\n"
	if out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
}

func TestCLINoBoard(t *testing.T) {
	// The repeated repo, in another case, is read once and counted once.
	code, out, errOut := runCLI(t, listRepos, "board", "--no-board", "--repo", "acme/api", "--repo", "acme/checkout", "--repo", "ACME/Api", "--limit", "10")
	if code != 0 {
		t.Fatalf("exit %d: %s", code, errOut)
	}
	if !strings.HasPrefix(out, "  1  acme/checkout#16  Newest of all\n  2  acme/api#44  ") || strings.Count(out, "\n") != 7 {
		t.Errorf("stdout:\n%s", out)
	}
	if !strings.Contains(errOut, "7 open issues from 2 repo(s), newest first") {
		t.Errorf("stderr: %s", errOut)
	}
}

func TestCLIErrorsAndUsage(t *testing.T) {
	notLoggedIn := func(call) reply { return reply{stderr: "err_not_logged_in.stderr", err: errExit1} }
	code, out, errOut := runCLI(t, notLoggedIn, "board", "acme/7")
	if code != 1 || out != "" || errOut != "r5-board-order: gh is not logged in: run gh auth login, then gh auth refresh -s read:project\n" {
		t.Errorf("exit %d, stdout %q, stderr %q", code, out, errOut)
	}
	never := func(c call) reply { t.Errorf("gh called: %v", c.args); return reply{} }
	for _, args := range [][]string{
		nil,
		{"list"},
		{"board"},
		{"board", "acme/7", "acme/8"},
		{"board", "--no-board", "acme/7"},
		{"board", "acme/7", "--repo", "noslash"},
		{"board", "--bogus"},
	} {
		if code, _, _ := runCLI(t, never, args...); code != 2 {
			t.Errorf("%v: exit %d, want 2", args, code)
		}
	}
	for _, args := range [][]string{
		{"board", "acme/x"},
		{"board", "--no-board"},
		{"board", "--no-board", "--repo", "a/b", "--limit", "0"},
	} {
		if code, _, errOut := runCLI(t, never, args...); code != 1 || errOut == "" {
			t.Errorf("%v: exit %d, stderr %q; want 1 with a message", args, code, errOut)
		}
	}
}

func TestDroppedTextIncludesUnknownReasons(t *testing.T) {
	got := droppedText(map[string]int{"closed": 2, "projectv2item": 1})
	if got != " (dropped 2 closed, 1 projectv2item)" {
		t.Errorf("got %q", got)
	}
	if droppedText(nil) != "" {
		t.Error("empty map should give no text")
	}
}
