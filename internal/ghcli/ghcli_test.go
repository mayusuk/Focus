package ghcli

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func readFile(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// replay returns a Client whose gh prints res and records its arguments.
func replay(res Result, err error, calls *[][]string) *Client {
	return &Client{Runner: RunnerFunc(func(ctx context.Context, args []string) (Result, error) {
		if calls != nil {
			*calls = append(*calls, args)
		}
		return res, err
	})}
}

// TestRecordedErrors checks each typed error against recorded gh output.
func TestRecordedErrors(t *testing.T) {
	tests := []struct {
		name    string
		graphql bool // run as gh api graphql, with the file on stdout
		file    string
		exit    int
		kind    Kind
		fix     string // a substring of the message
	}{
		{name: "not logged in", file: "not_logged_in.stderr", exit: 4, kind: NotLoggedIn, fix: "run gh auth login"},
		{name: "401", file: "bad_credentials.stderr", exit: 1, kind: BadCredentials, fix: "run gh auth login again"},
		{name: "insufficient scopes", graphql: true, file: "insufficient_scopes.json", exit: 1, kind: InsufficientScopes,
			fix: "gh auth refresh -s read:project"},
		{name: "insufficient scopes on stderr", file: "insufficient_scopes.stderr", exit: 1, kind: InsufficientScopes,
			fix: "gh auth refresh -s read:project"},
		{name: "board not found", graphql: true, file: "not_found.json", exit: 1, kind: NotFound},
		{name: "repo not found", file: "repo_not_found.stderr", exit: 1, kind: NotFound},
		{name: "issue not found", file: "issue_not_found.stderr", exit: 1, kind: NotFound},
		{name: "rate limited, graphql body", graphql: true, file: "rate_limited.json", exit: 1, kind: RateLimited, fix: "wait"},
		{name: "rate limited, graphql stderr", file: "rate_limited_graphql.stderr", exit: 1, kind: RateLimited},
		{name: "rate limited, rest", file: "rate_limited_rest.stderr", exit: 1, kind: RateLimited},
		{name: "network", file: "network.stderr", exit: 1, kind: Network, fix: "internet connection"},
		{name: "network, dns", file: "network_dns.stderr", exit: 1, kind: Network},
		{name: "issues disabled", file: "issues_disabled.stderr", exit: 1, kind: IssuesDisabled,
			fix: "GitHub Issues turned off"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := Result{ExitCode: tt.exit}
			var err error
			if tt.graphql {
				res.Stdout = readFile(t, tt.file)
				res.Stderr = []byte("gh: some message\n")
				var out any
				err = replay(res, nil, nil).GraphQL(context.Background(), "query { viewer { login } }", nil, &out)
			} else {
				res.Stderr = readFile(t, tt.file)
				_, err = replay(res, nil, nil).Run(context.Background(), "issue", "list")
			}
			var ge *Error
			if !errors.As(err, &ge) {
				t.Fatalf("err = %v (%T), want *Error", err, err)
			}
			if ge.Kind != tt.kind {
				t.Errorf("kind = %v, want %v (%v)", ge.Kind, tt.kind, err)
			}
			if !strings.Contains(err.Error(), tt.fix) {
				t.Errorf("error %q does not contain %q", err, tt.fix)
			}
			if !IsKind(err, tt.kind) || KindOf(err) != tt.kind {
				t.Errorf("IsKind/KindOf disagree with %v", tt.kind)
			}
		})
	}
}

func TestBodyErrorsComeBeforeStderr(t *testing.T) {
	// The body says scopes; stderr would say not found. The body wins.
	res := Result{Stdout: readFile(t, "insufficient_scopes.json"), Stderr: readFile(t, "repo_not_found.stderr"), ExitCode: 1}
	var out any
	err := replay(res, nil, nil).GraphQL(context.Background(), "query { x }", nil, &out)
	if !IsKind(err, InsufficientScopes) {
		t.Fatalf("err = %v, want insufficient scopes", err)
	}
	var ge *Error
	errors.As(err, &ge)
	if ge.Scope != "read:project" {
		t.Errorf("scope = %q, want read:project", ge.Scope)
	}
}

func TestNotFoundKeepsPath(t *testing.T) {
	res := Result{Stdout: readFile(t, "not_found.json"), ExitCode: 1}
	var out any
	err := replay(res, nil, nil).GraphQL(context.Background(), "query { x }", nil, &out)
	var ge *Error
	if !errors.As(err, &ge) || ge.Kind != NotFound || ge.Path != "owner.projectV2" {
		t.Fatalf("err = %#v, want NotFound at owner.projectV2", err)
	}
}

func TestOtherGraphQLError(t *testing.T) {
	res := Result{Stdout: []byte(`{"errors":[{"type":"FORBIDDEN","message":"Resource not accessible"},{"message":"second"}]}`), ExitCode: 1}
	var out any
	err := replay(res, nil, nil).GraphQL(context.Background(), "query { x }", nil, &out)
	if !IsKind(err, Other) || !strings.Contains(err.Error(), "Resource not accessible; second") {
		t.Fatalf("err = %v, want Other with both messages", err)
	}
}

func TestUnknownFailure(t *testing.T) {
	_, err := replay(Result{ExitCode: 1}, nil, nil).Run(context.Background(), "issue", "list")
	if !IsKind(err, Other) || !strings.Contains(err.Error(), "exit status 1") {
		t.Fatalf("err = %v, want Other naming the exit status", err)
	}
	if KindOf(errors.New("plain")) != Other {
		t.Error("KindOf(plain error) != Other")
	}
}

func TestGraphQLDecodesData(t *testing.T) {
	res := Result{Stdout: []byte(`{"data":{"viewer":{"login":"dev1"}}}`)}
	var out struct {
		Viewer struct{ Login string } `json:"viewer"`
	}
	if err := replay(res, nil, nil).GraphQL(context.Background(), "query { viewer { login } }", nil, &out); err != nil {
		t.Fatal(err)
	}
	if out.Viewer.Login != "dev1" {
		t.Errorf("login = %q", out.Viewer.Login)
	}
}

func TestGraphQLUnreadable(t *testing.T) {
	var out any
	err := replay(Result{Stdout: []byte("not json")}, nil, nil).GraphQL(context.Background(), "query { x }", nil, &out)
	if err == nil || !strings.Contains(err.Error(), "unreadable") {
		t.Fatalf("err = %v, want unreadable response", err)
	}
}

func TestGraphQLArgs(t *testing.T) {
	var calls [][]string
	c := replay(Result{Stdout: []byte(`{"data":{}}`)}, nil, &calls)
	var out any
	err := c.GraphQL(context.Background(), "query($a: String!) { x }", Vars{"owner": "acme", "number": 7, "after": "MTAw", "withViews": true}, &out)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"api", "graphql", "-f", "query=query($a: String!) { x }",
		"-f", "after=MTAw", "-F", "number=7", "-f", "owner=acme", "-F", "withViews=true"}
	if !reflect.DeepEqual(calls[0], want) {
		t.Errorf("args =\n%q\nwant\n%q", calls[0], want)
	}
}

func TestRunnerNotInstalled(t *testing.T) {
	_, err := replay(Result{}, &exec.Error{Name: "gh", Err: exec.ErrNotFound}, nil).Run(context.Background(), "issue", "list")
	if !IsKind(err, NotInstalled) || !strings.Contains(err.Error(), "brew install gh") {
		t.Fatalf("err = %v, want not installed with the fix", err)
	}
}

func TestDeadline(t *testing.T) {
	c := &Client{Timeout: 20 * time.Millisecond, Runner: RunnerFunc(func(ctx context.Context, args []string) (Result, error) {
		if _, ok := ctx.Deadline(); !ok {
			t.Error("the runner got no deadline")
		}
		<-ctx.Done()
		return Result{}, ctx.Err()
	})}
	_, err := c.Run(context.Background(), "issue", "list")
	if !IsKind(err, Timeout) {
		t.Fatalf("err = %v, want timeout", err)
	}
}

func TestCanceledIsNotClassified(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := replay(Result{}, context.Canceled, nil).Run(ctx, "issue", "list")
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}

func TestDefaultTimeout(t *testing.T) {
	c := &Client{Runner: RunnerFunc(func(ctx context.Context, args []string) (Result, error) {
		d, ok := ctx.Deadline()
		if !ok || time.Until(d) > DefaultTimeout || time.Until(d) < DefaultTimeout-time.Second {
			t.Errorf("deadline in %v, want about %v", time.Until(d), DefaultTimeout)
		}
		return Result{}, nil
	})}
	if _, err := c.Run(context.Background(), "issue", "list"); err != nil {
		t.Fatal(err)
	}
}

// fakeGH writes a script standing in for gh, which prints its arguments
// and exits with code.
func fakeGH(t *testing.T, body string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "gh")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\n"+body+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestExec(t *testing.T) {
	bin := fakeGH(t, `echo "out:$*:$GH_PROMPT_DISABLED"; echo err >&2; exit 0`)
	res, err := (Exec{Bin: bin}).Run(context.Background(), []string{"issue", "list"})
	if err != nil {
		t.Fatal(err)
	}
	if string(res.Stdout) != "out:issue list:1\n" || string(res.Stderr) != "err\n" || res.ExitCode != 0 {
		t.Errorf("res = %q %q %d", res.Stdout, res.Stderr, res.ExitCode)
	}
}

func TestExecExitCode(t *testing.T) {
	bin := fakeGH(t, `echo "To get started with GitHub CLI, please run:  gh auth login" >&2; exit 4`)
	res, err := (Exec{Bin: bin}).Run(context.Background(), []string{"issue", "list"})
	if err != nil {
		t.Fatal(err)
	}
	if res.ExitCode != 4 {
		t.Errorf("exit = %d, want 4", res.ExitCode)
	}
	_, err = (&Client{Runner: Exec{Bin: bin}}).Run(context.Background(), "issue", "list")
	if !IsKind(err, NotLoggedIn) {
		t.Errorf("err = %v, want not logged in", err)
	}
}

func TestExecMissing(t *testing.T) {
	c := &Client{Runner: Exec{Bin: filepath.Join(t.TempDir(), "no-gh-here")}}
	_, err := c.Run(context.Background(), "issue", "list")
	if !IsKind(err, NotInstalled) {
		t.Fatalf("err = %v, want not installed", err)
	}
}

func TestExecDeadline(t *testing.T) {
	bin := fakeGH(t, `sleep 10`)
	c := &Client{Runner: Exec{Bin: bin}, Timeout: 100 * time.Millisecond}
	start := time.Now()
	_, err := c.Run(context.Background(), "issue", "list")
	if !IsKind(err, Timeout) {
		t.Fatalf("err = %v, want timeout", err)
	}
	if d := time.Since(start); d > 5*time.Second {
		t.Errorf("Run took %v after a 100ms deadline", d)
	}
}

func TestLogin(t *testing.T) {
	var calls [][]string
	got, err := replay(Result{Stdout: []byte("octocat\n")}, nil, &calls).Login(context.Background())
	if err != nil || got != "octocat" {
		t.Errorf("Login = %q, %v; want octocat", got, err)
	}
	if want := [][]string{{"api", "user", "--jq", ".login"}}; !reflect.DeepEqual(calls, want) {
		t.Errorf("ran gh with %q, want %q", calls, want)
	}
	if got, err := replay(Result{Stdout: []byte("\n")}, nil, nil).Login(context.Background()); err == nil {
		t.Errorf("Login with no output = %q, want an error", got)
	}
	res := Result{Stderr: readFile(t, "not_logged_in.stderr"), ExitCode: 4}
	if _, err := replay(res, nil, nil).Login(context.Background()); !IsKind(err, NotLoggedIn) {
		t.Errorf("Login when logged out: %v, want NotLoggedIn", err)
	}
}
