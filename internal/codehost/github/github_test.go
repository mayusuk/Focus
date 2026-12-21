package github

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/ghcli"
)

var (
	acme    = config.GitHubRepo{Owner: "acme", Name: "api"}
	fetched = time.Date(2026, 12, 19, 9, 0, 0, 0, time.UTC)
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

// fakeGH replays one reply for every call, honours the call's context as
// the real gh does, and records every argument list.
type fakeGH struct {
	mu    sync.Mutex
	reply reply
	calls [][]string
}

func newFake(r reply) (*fakeGH, *Host) {
	f := &fakeGH{reply: r}
	h := New(&ghcli.Client{Runner: ghcli.RunnerFunc(f.run)})
	h.Now = func() time.Time { return fetched }
	return f, h
}

func (f *fakeGH) run(ctx context.Context, args []string) (ghcli.Result, error) {
	f.mu.Lock()
	f.calls = append(f.calls, slices.Clone(args))
	f.mu.Unlock()
	if err := ctx.Err(); err != nil {
		return ghcli.Result{}, err
	}
	return ghcli.Result{Stdout: f.reply.stdout, Stderr: f.reply.stderr, ExitCode: f.reply.exit}, nil
}

func (f *fakeGH) only(t *testing.T) []string {
	t.Helper()
	f.mu.Lock()
	defer f.mu.Unlock()
	if len(f.calls) != 1 {
		t.Fatalf("gh ran %d times (%q), want once", len(f.calls), f.calls)
	}
	return f.calls[0]
}

func prFor(t *testing.T, name string) *codehost.PullRequest {
	t.Helper()
	f, h := newFake(reply{stdout: file(t, name)})
	pr, err := h.PRForBranch(context.Background(), acme, "pr-#42")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pr", "list", "--repo", "acme/api", "--head", "pr-#42", "--state", "all",
		"--limit", "100", "--json", prFields}
	if got := f.only(t); !slices.Equal(got, want) {
		t.Errorf("gh %q, want gh %q", got, want)
	}
	return pr
}

// sha is the head commit testdata gives pull request n.
func sha(n int) string { return fmt.Sprintf("%040x", 0xabc000+n) }

func TestPRForBranchNone(t *testing.T) {
	if pr := prFor(t, "none.json"); pr != nil {
		t.Fatalf("PR = %+v, want nil", pr)
	}
}

func TestPRForBranchDraft(t *testing.T) {
	pr := prFor(t, "draft.json")
	want := codehost.PullRequest{Repo: acme, Number: 42, URL: "https://github.com/acme/api/pull/42",
		State: codehost.Open, Draft: true, HeadSHA: sha(42), HeadBranch: "pr-#42",
		ReviewDecision: codehost.ReviewRequired, FetchedAt: fetched}
	if pr == nil || !equalPR(*pr, want) {
		t.Fatalf("PR = %+v\nwant %+v", pr, want)
	}
}

func equalPR(a, b codehost.PullRequest) bool {
	return a.Repo == b.Repo && a.Number == b.Number && a.URL == b.URL && a.State == b.State &&
		a.Draft == b.Draft && a.HeadSHA == b.HeadSHA && a.HeadBranch == b.HeadBranch &&
		a.MergedAt.Equal(b.MergedAt) && a.ReviewDecision == b.ReviewDecision &&
		slices.Equal(a.Checks, b.Checks) && a.FetchedAt.Equal(b.FetchedAt)
}

func TestPRForBranchChecks(t *testing.T) {
	pr := prFor(t, "open_checks.json")
	if pr.State != codehost.Open || pr.Draft || pr.ReviewDecision != codehost.Approved {
		t.Errorf("state %s, draft %v, review %q; want OPEN, false, APPROVED", pr.State, pr.Draft, pr.ReviewDecision)
	}
	run := "https://github.com/acme/api/actions/runs/7001/job/"
	want := []codehost.Check{
		{Name: "test", Workflow: "CI", State: "COMPLETED", Conclusion: "SUCCESS", URL: run + "9001"},
		{Name: "lint", Workflow: "CI", State: "COMPLETED", Conclusion: "FAILURE", URL: run + "9002"},
		{Name: "build (macos)", Workflow: "CI", State: "IN_PROGRESS", URL: run + "9003"},
		{Name: "docs", Workflow: "CI", State: "COMPLETED", Conclusion: "SKIPPED", URL: run + "9004"},
		{Name: "ci/circleci: integration", State: "FAILURE",
			URL: "https://app.circleci.com/pipelines/github/acme/api/88/workflows/1"},
		{Name: "codecov/project", State: "PENDING", URL: "https://app.codecov.io/gh/acme/api/pull/42"},
		{Name: "security-scan", State: "COMPLETED", Conclusion: "FAILURE", URL: "https://example.com/checks/5"},
	}
	if !slices.Equal(pr.Checks, want) {
		t.Fatalf("checks\n%+v\nwant\n%+v", pr.Checks, want)
	}
	results := []codehost.Result{codehost.Passed, codehost.Failed, codehost.Pending, codehost.Skipped,
		codehost.Failed, codehost.Pending, codehost.Failed}
	for i, c := range pr.Checks {
		if got := c.Result(); got != results[i] {
			t.Errorf("check %q is %s, want %s", c.Name, got, results[i])
		}
	}
}

func TestPRForBranchReviewDecisions(t *testing.T) {
	for file, want := range map[string]codehost.ReviewDecision{
		"open_checks.json":              codehost.Approved,
		"review_changes_requested.json": codehost.ChangesRequested,
		"review_required.json":          codehost.ReviewRequired,
		"review_none.json":              codehost.NoReview,
	} {
		t.Run(file, func(t *testing.T) {
			if got := prFor(t, file).ReviewDecision; got != want {
				t.Errorf("review decision %q, want %q", got, want)
			}
		})
	}
}

func TestPRForBranchPicks(t *testing.T) {
	for _, tc := range []struct {
		file   string
		number int
		state  codehost.State
		merged time.Time
	}{
		// The latest merge wins over a higher number, and over a closed PR.
		{"merged.json", 41, codehost.Merged, time.Date(2026, 12, 12, 9, 0, 0, 0, time.UTC)},
		// The open one wins over an older closed one.
		{"closed_then_open.json", 45, codehost.Open, time.Time{}},
		// A fork's open PR from a branch of the same name is not the branch's.
		{"fork.json", 43, codehost.Merged, time.Date(2026, 12, 10, 9, 0, 0, 0, time.UTC)},
		// With only closed ones, the latest.
		{"closed_only.json", 40, codehost.Closed, time.Time{}},
	} {
		t.Run(tc.file, func(t *testing.T) {
			pr := prFor(t, tc.file)
			if pr == nil {
				t.Fatal("PR = nil")
			}
			if pr.Number != tc.number || pr.State != tc.state || !pr.MergedAt.Equal(tc.merged) || pr.HeadSHA != sha(tc.number) {
				t.Errorf("PR #%d %s merged %v head %s; want #%d %s merged %v head %s",
					pr.Number, pr.State, pr.MergedAt, pr.HeadSHA, tc.number, tc.state, tc.merged, sha(tc.number))
			}
		})
	}
}

func TestPRForBranchForkOnly(t *testing.T) {
	if pr := prFor(t, "fork_only.json"); pr != nil {
		t.Fatalf("PR = %+v, want nil: a fork's PR is not the branch's", pr)
	}
}

func TestPickIgnoresOtherBranchesAndStates(t *testing.T) {
	got := pick([]listedPR{
		{Number: 9, State: "OPEN", HeadRefName: "pr-#420"},
		{Number: 8, State: "SOMETHING_NEW", HeadRefName: "pr-#42"},
		{Number: 7, State: "CLOSED", HeadRefName: "pr-#42"},
	}, "pr-#42")
	if got == nil || got.Number != 7 {
		t.Fatalf("picked %+v, want #7", got)
	}
}

func TestPRForBranchErrors(t *testing.T) {
	t.Run("not found", func(t *testing.T) {
		_, h := newFake(reply{stderr: []byte("GraphQL: Could not resolve to a Repository with the name 'acme/api'. (repository)\n"), exit: 1})
		pr, err := h.PRForBranch(context.Background(), acme, "pr-#42")
		if pr != nil || !ghcli.IsKind(err, ghcli.NotFound) || errors.Is(err, codehost.ErrTimeout) {
			t.Fatalf("PR %v, err %v; want a not-found error", pr, err)
		}
		if !strings.Contains(err.Error(), "acme/api branch pr-#42") || !strings.Contains(err.Error(), "check that the repository exists") {
			t.Errorf("err %q names neither the branch nor the fix", err)
		}
	})
	t.Run("not logged in", func(t *testing.T) {
		_, h := newFake(reply{stderr: []byte("To get started with GitHub CLI, please run:  gh auth login\n"), exit: 4})
		if _, err := h.PRForBranch(context.Background(), acme, "pr-#42"); !ghcli.IsKind(err, ghcli.NotLoggedIn) {
			t.Fatalf("err %v, want not logged in", err)
		}
	})
	t.Run("bad JSON", func(t *testing.T) {
		_, h := newFake(reply{stdout: []byte("{")})
		if _, err := h.PRForBranch(context.Background(), acme, "pr-#42"); err == nil || !strings.Contains(err.Error(), "unexpected JSON") {
			t.Fatalf("err %v, want unexpected JSON", err)
		}
	})
	for name, args := range map[string]struct {
		repo   config.GitHubRepo
		branch string
	}{
		"no repo":   {config.GitHubRepo{}, "pr-#42"},
		"no branch": {acme, ""},
	} {
		t.Run(name, func(t *testing.T) {
			f, h := newFake(reply{stdout: []byte("[]")})
			if _, err := h.PRForBranch(context.Background(), args.repo, args.branch); err == nil {
				t.Fatal("no error")
			}
			if len(f.calls) != 0 {
				t.Errorf("gh ran: %q", f.calls)
			}
		})
	}
}

// TestTimeouts: a context that was cancelled, or whose deadline passed, and
// gh's own deadline all give an error wrapping codehost.ErrTimeout, which a
// caller tells apart from "no PR" (nil, nil) and from other failures.
func TestTimeouts(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	expired, cancel2 := context.WithDeadline(context.Background(), time.Now().Add(-time.Second))
	defer cancel2()
	pr := codehost.PullRequest{Repo: acme, Number: 42, Checks: []codehost.Check{
		{Name: "lint", State: "COMPLETED", Conclusion: "FAILURE", URL: "https://github.com/acme/api/actions/runs/7001/job/9002"}}}

	calls := map[string]func(ctx context.Context, h *Host) error{
		"PRForBranch": func(ctx context.Context, h *Host) error {
			got, err := h.PRForBranch(ctx, acme, "pr-#42")
			if got != nil {
				t.Errorf("PR = %+v with an error", got)
			}
			return err
		},
		"PRDiff": func(ctx context.Context, h *Host) error {
			_, err := h.PRDiff(ctx, pr)
			return err
		},
		"FailedCheckLog": func(ctx context.Context, h *Host) error {
			_, err := h.FailedCheckLog(ctx, pr, "lint")
			return err
		},
	}
	for name, call := range calls {
		t.Run(name+"/cancelled", func(t *testing.T) {
			_, h := newFake(reply{stdout: []byte("[]")})
			err := call(cancelled, h)
			if !errors.Is(err, codehost.ErrTimeout) || !errors.Is(err, context.Canceled) {
				t.Fatalf("err %v, want ErrTimeout and context.Canceled", err)
			}
		})
		t.Run(name+"/deadline", func(t *testing.T) {
			_, h := newFake(reply{stdout: []byte("[]")})
			err := call(expired, h)
			if !errors.Is(err, codehost.ErrTimeout) || !errors.Is(err, context.DeadlineExceeded) {
				t.Fatalf("err %v, want ErrTimeout and context.DeadlineExceeded", err)
			}
		})
		t.Run(name+"/gh deadline", func(t *testing.T) {
			// The client's own timeout passes while the caller's context
			// is still live.
			h := New(&ghcli.Client{Timeout: time.Millisecond, Runner: ghcli.RunnerFunc(
				func(ctx context.Context, _ []string) (ghcli.Result, error) {
					<-ctx.Done()
					return ghcli.Result{}, ctx.Err()
				})})
			err := call(context.Background(), h)
			if !errors.Is(err, codehost.ErrTimeout) || !ghcli.IsKind(err, ghcli.Timeout) {
				t.Fatalf("err %v, want ErrTimeout and a ghcli timeout", err)
			}
		})
	}
	t.Run("not a timeout", func(t *testing.T) {
		_, h := newFake(reply{stderr: []byte("dial tcp: lookup api.github.com: no such host\n"), exit: 1})
		_, err := h.PRForBranch(context.Background(), acme, "pr-#42")
		if err == nil || errors.Is(err, codehost.ErrTimeout) {
			t.Fatalf("err %v, want a network error that is no timeout", err)
		}
	})
}

func TestPRDiff(t *testing.T) {
	f, h := newFake(reply{stdout: file(t, "pr_diff_24.diff")})
	d, err := h.PRDiff(context.Background(), codehost.PullRequest{Repo: acme, Number: 24})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"pr", "diff", "24", "--repo", "acme/api", "--color", "never"}
	if got := f.only(t); !slices.Equal(got, want) {
		t.Errorf("gh %q, want gh %q", got, want)
	}
	// The same bytes through the parser directly give the same file list.
	direct, err := diff.Parse(file(t, "pr_diff_24.diff"))
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 9 || len(d.Files) != len(direct.Files) {
		t.Fatalf("%d files, want 9", len(d.Files))
	}
	for i, fl := range d.Files {
		if fl.Path() != direct.Files[i].Path() || fl.Added != direct.Files[i].Added || fl.Removed != direct.Files[i].Removed {
			t.Errorf("file %d: %s +%d -%d, want %s", i, fl.Path(), fl.Added, fl.Removed, direct.Files[i].Path())
		}
	}
	if d.Files[0].Path() != ".github/workflows/ci.yml" {
		t.Errorf("first file %q, want .github/workflows/ci.yml", d.Files[0].Path())
	}
}

func TestPRDiffErrors(t *testing.T) {
	t.Run("no number", func(t *testing.T) {
		f, h := newFake(reply{})
		if _, err := h.PRDiff(context.Background(), codehost.PullRequest{Repo: acme}); err == nil {
			t.Fatal("no error")
		}
		if len(f.calls) != 0 {
			t.Errorf("gh ran: %q", f.calls)
		}
	})
	t.Run("not a diff", func(t *testing.T) {
		_, h := newFake(reply{stdout: []byte("diff --git a/x\nnonsense\n")})
		var pe *diff.ParseError
		if _, err := h.PRDiff(context.Background(), codehost.PullRequest{Repo: acme, Number: 24}); !errors.As(err, &pe) {
			t.Fatalf("err %v, want a diff.ParseError", err)
		}
	})
	t.Run("empty", func(t *testing.T) {
		_, h := newFake(reply{})
		d, err := h.PRDiff(context.Background(), codehost.PullRequest{Repo: acme, Number: 24})
		if err != nil || len(d.Files) != 0 {
			t.Fatalf("diff %+v, err %v; want no files", d, err)
		}
	})
}

func checksPR(t *testing.T) codehost.PullRequest {
	t.Helper()
	pr := prFor(t, "open_checks.json")
	return *pr
}

func TestFailedCheckLogActions(t *testing.T) {
	pr := checksPR(t)
	f, h := newFake(reply{stdout: file(t, "log_failed_lint.txt")})
	got, err := h.FailedCheckLog(context.Background(), pr, "lint")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"run", "view", "--job", "9002", "--log-failed", "--repo", "acme/api"}
	if args := f.only(t); !slices.Equal(args, want) {
		t.Errorf("gh %q, want gh %q", args, want)
	}
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	head := []string{
		`Check "CI / lint" failed (FAILURE): https://github.com/acme/api/actions/runs/7001/job/9002`,
		"The last 200 of 260 lines of its failed steps' log:",
		"",
	}
	if !slices.Equal(lines[:3], head) {
		t.Errorf("header\n%q\nwant\n%q", lines[:3], head)
	}
	log := lines[3:]
	if len(log) != LogLines {
		t.Fatalf("%d log lines, want %d", len(log), LogLines)
	}
	if !strings.HasSuffix(log[0], " line 61") {
		t.Errorf("first kept line %q, want line 61", log[0])
	}
	if !strings.HasSuffix(log[len(log)-1], "##[error]Process completed with exit code 1.") {
		t.Errorf("last line %q, want the exit line", log[len(log)-1])
	}
	if !strings.HasSuffix(log[len(log)-3], " internal/api/handler.go:42:2: ineffectual assignment to err (ineffassign)") {
		t.Errorf("coloured line %q kept its escapes", log[len(log)-3])
	}
	if strings.ContainsAny(got, "\x1b\r") {
		t.Error("the text holds an escape or a carriage return")
	}
}

func TestFailedCheckLogShort(t *testing.T) {
	pr := codehost.PullRequest{Repo: acme, Number: 42, Checks: []codehost.Check{
		{Name: "test", State: "COMPLETED", Conclusion: "TIMED_OUT", URL: "https://github.com/acme/api/actions/runs/7001"},
	}}
	f, h := newFake(reply{stdout: []byte("test\tRun go test\t2026-12-18T10:00:00Z FAIL\r\ntest\tRun go test\t2026-12-18T10:00:01Z exit 1")})
	got, err := h.FailedCheckLog(context.Background(), pr, "test")
	if err != nil {
		t.Fatal(err)
	}
	// A URL with no job: the run's failed steps.
	want := []string{"run", "view", "7001", "--log-failed", "--repo", "acme/api"}
	if args := f.only(t); !slices.Equal(args, want) {
		t.Errorf("gh %q, want gh %q", args, want)
	}
	text := `Check "test" failed (TIMED_OUT): https://github.com/acme/api/actions/runs/7001
Its failed steps' log:

test	Run go test	2026-12-18T10:00:00Z FAIL
test	Run go test	2026-12-18T10:00:01Z exit 1
`
	if got != text {
		t.Errorf("text\n%s\nwant\n%s", got, text)
	}
}

func TestFailedCheckLogEmpty(t *testing.T) {
	_, h := newFake(reply{stdout: []byte("\n")})
	got, err := h.FailedCheckLog(context.Background(), checksPR(t), "lint")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(got, "\nIts failed steps printed no log.\n") {
		t.Errorf("text %q", got)
	}
}

func TestFailedCheckLogNotActions(t *testing.T) {
	pr := checksPR(t)
	for name, want := range map[string]string{
		"ci/circleci: integration": `Check "ci/circleci: integration" failed (FAILURE): https://app.circleci.com/pipelines/github/acme/api/88/workflows/1`,
		"security-scan":            `Check "security-scan" failed (FAILURE): https://example.com/checks/5`,
	} {
		t.Run(name, func(t *testing.T) {
			f, h := newFake(reply{})
			got, err := h.FailedCheckLog(context.Background(), pr, name)
			if err != nil {
				t.Fatal(err)
			}
			if want += "\nIts log isn't available from Focus; it is on the check's page.\n"; got != want {
				t.Errorf("text\n%q\nwant\n%q", got, want)
			}
			if len(f.calls) != 0 {
				t.Errorf("gh ran: %q", f.calls)
			}
		})
	}
}

func TestFailedCheckLogErrors(t *testing.T) {
	pr := checksPR(t)
	for name, check := range map[string]string{
		"no such check": "nope",
		"passed":        "test",
		"pending":       "build (macos)",
		"skipped":       "docs",
	} {
		t.Run(name, func(t *testing.T) {
			f, h := newFake(reply{})
			if _, err := h.FailedCheckLog(context.Background(), pr, check); err == nil {
				t.Fatal("no error")
			}
			if len(f.calls) != 0 {
				t.Errorf("gh ran: %q", f.calls)
			}
		})
	}
	t.Run("gh fails", func(t *testing.T) {
		_, h := newFake(reply{stderr: []byte("HTTP 404: Not Found (https://api.github.com/repos/acme/api/actions/jobs/9002/logs)\n"), exit: 1})
		_, err := h.FailedCheckLog(context.Background(), pr, "lint")
		if !ghcli.IsKind(err, ghcli.NotFound) || !strings.Contains(err.Error(), "logs may have expired") {
			t.Fatalf("err %v, want not found with a fix", err)
		}
		if errors.Is(err, codehost.ErrLogNotReady) {
			t.Errorf("err %v is ErrLogNotReady", err)
		}
	})
}

// TestFailedCheckLogRunInProgress replays gh run view refusing --log-failed
// for a job that failed while other jobs of its run still run (gh 2.86.0's
// words, exit 1): the error says the log isn't ready yet, not "gh failed".
func TestFailedCheckLogRunInProgress(t *testing.T) {
	cases := []struct {
		name, url, stderr string
		args              []string
	}{
		{
			name:   "a job in a run still in progress",
			url:    "https://github.com/acme/api/actions/runs/7001/job/9002",
			stderr: "run 7001 is still in progress; logs will be available when it is complete\n",
			args:   []string{"run", "view", "--job", "9002", "--log-failed", "--repo", "acme/api"},
		},
		{
			name:   "a job still in progress",
			url:    "https://github.com/acme/api/actions/runs/7001/job/9002",
			stderr: "job 9002 is still in progress; logs will be available when it is complete\n",
			args:   []string{"run", "view", "--job", "9002", "--log-failed", "--repo", "acme/api"},
		},
		{
			name:   "a run with no job in its URL",
			url:    "https://github.com/acme/api/actions/runs/7001",
			stderr: "run 7001 is still in progress; logs will be available when it is complete\n",
			args:   []string{"run", "view", "7001", "--log-failed", "--repo", "acme/api"},
		},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pr := codehost.PullRequest{Repo: acme, Number: 42, Checks: []codehost.Check{
				{Name: "lint", Workflow: "CI", State: "COMPLETED", Conclusion: "FAILURE", URL: c.url},
			}}
			f, h := newFake(reply{stderr: []byte(c.stderr), exit: 1})
			got, err := h.FailedCheckLog(context.Background(), pr, "lint")
			if !errors.Is(err, codehost.ErrLogNotReady) {
				t.Fatalf("err %v, want ErrLogNotReady", err)
			}
			if got != "" {
				t.Errorf("text %q, want none", got)
			}
			if errors.Is(err, codehost.ErrTimeout) {
				t.Errorf("err %v is ErrTimeout", err)
			}
			if args := f.only(t); !slices.Equal(args, c.args) {
				t.Errorf("gh %q, want gh %q", args, c.args)
			}
			for _, want := range []string{`check "lint" on acme/api#42`, "still in progress", "try again", c.url} {
				if !strings.Contains(err.Error(), want) {
					t.Errorf("err %q, want it to say %q", err, want)
				}
			}
		})
	}
}

func TestStillRunning(t *testing.T) {
	for _, c := range []struct {
		err  error
		want bool
	}{
		{nil, false},
		{errors.New("run 1 is still in progress; logs will be available when it is complete"), false}, // not gh's
		{&ghcli.Error{Kind: ghcli.Other, Detail: "run 1 is still in progress; logs will be available when it is complete"}, true},
		{fmt.Errorf("wrapped: %w", &ghcli.Error{Detail: "job 2 is still in progress; logs will be available when it is complete"}), true},
		{&ghcli.Error{Kind: ghcli.NotFound, Detail: "HTTP 404: Not Found"}, false},
		{&ghcli.Error{Detail: "run 1 is still in progress"}, false},
	} {
		if got := stillRunning(c.err); got != c.want {
			t.Errorf("stillRunning(%v) = %v, want %v", c.err, got, c.want)
		}
	}
}

func TestFailedCheckLogPrefersAFailedDuplicate(t *testing.T) {
	pr := codehost.PullRequest{Repo: acme, Number: 42, Checks: []codehost.Check{
		{Name: "test", Workflow: "Nightly", State: "COMPLETED", Conclusion: "SUCCESS", URL: "https://github.com/acme/api/actions/runs/1/job/11"},
		{Name: "test", Workflow: "CI", State: "COMPLETED", Conclusion: "FAILURE", URL: "https://github.com/acme/api/actions/runs/2/job/22"},
	}}
	f, h := newFake(reply{stdout: []byte("x\n")})
	got, err := h.FailedCheckLog(context.Background(), pr, "test")
	if err != nil {
		t.Fatal(err)
	}
	if args := f.only(t); !slices.Contains(args, "22") || !strings.HasPrefix(got, `Check "CI / test"`) {
		t.Errorf("gh %q, text %q; want job 22", args, got)
	}
}

func TestParseActionsURL(t *testing.T) {
	for raw, want := range map[string]*actionsRun{
		"https://github.com/acme/api/actions/runs/7001/job/9002":            {Repo: "acme/api", Run: "7001", Job: "9002"},
		"https://github.com/acme/api/actions/runs/7001/job/9002?pr=42":      {Repo: "acme/api", Run: "7001", Job: "9002"},
		"https://github.com/acme/api/actions/runs/7001":                     {Repo: "acme/api", Run: "7001"},
		"https://github.com/acme/api/actions/runs/7001/attempts/2":          {Repo: "acme/api", Run: "7001"},
		"https://github.com/other/fork/actions/runs/7001/job/1":             {Repo: "other/fork", Run: "7001", Job: "1"},
		"https://ghe.example.com/acme/api/actions/runs/7001/job/9002":       {Repo: "ghe.example.com/acme/api", Run: "7001", Job: "9002"},
		"https://github.com/acme/api/actions/runs/latest":                   nil,
		"https://github.com/acme/api/actions/runs/7001/job/x":               {Repo: "acme/api", Run: "7001"},
		"https://github.com/acme/api/runs/7001":                             nil,
		"https://app.circleci.com/pipelines/github/acme/api/88/workflows/1": nil,
		"":                                   nil,
		"github.com/acme/api/actions/runs/1": nil,
		"ftp://github.com/acme/api/actions/runs/1": nil,
	} {
		got, ok := parseActionsURL(raw)
		if want == nil {
			if ok {
				t.Errorf("%q: parsed %+v, want not from Actions", raw, got)
			}
			continue
		}
		if !ok || got != *want {
			t.Errorf("%q: %+v %v, want %+v", raw, got, ok, *want)
		}
	}
}

func TestTail(t *testing.T) {
	for _, tc := range []struct {
		log   string
		n     int
		lines []string
		total int
	}{
		{"", 3, nil, 0},
		{"\n", 3, nil, 0},
		{"a\nb\nc\n", 3, []string{"a", "b", "c"}, 3},
		{"a\nb\nc", 2, []string{"b", "c"}, 3},
		{"a\n\nc\n", 5, []string{"a", "", "c"}, 3},
		{"\ufeffa\r\nb\r\n", 5, []string{"a", "b"}, 2},
	} {
		lines, total := Tail([]byte(tc.log), tc.n)
		if !slices.Equal(lines, tc.lines) || total != tc.total {
			t.Errorf("Tail(%q, %d) = %q, %d; want %q, %d", tc.log, tc.n, lines, total, tc.lines, tc.total)
		}
	}
}

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain\ttext":                           "plain\ttext",
		"\x1b[31mred\x1b[0m":                    "red",
		"\x1b[1;32;40mbold\x1b[m done":          "bold done",
		"\x1b]8;;https://x\x07link\x1b]8;;\x07": "link",
		"\x1b]0;title\x1b\\after":               "after",
		"bell\x07 back\bspace\x7f":              "bell backspace",
		"\x1b(Bcharset":                         "(Bcharset",
		"esc at end\x1b":                        "esc at end",
		"café ✓":                                "café ✓",
		"c1\u009bcontrol":                       "c1control",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestReadOnly(t *testing.T) {
	for _, args := range [][]string{
		{"pr", "list"}, {"pr", "diff", "1"}, {"run", "view", "1"},
	} {
		if err := readOnly(args); err != nil {
			t.Errorf("readOnly(%q) = %v", args, err)
		}
	}
	for _, args := range [][]string{
		nil, {"pr"}, {"pr", "merge", "1"}, {"pr", "comment", "1"}, {"pr", "close", "1"}, {"pr", "review", "1"},
		{"run", "rerun", "1"}, {"run", "cancel", "1"}, {"api", "graphql"}, {"issue", "list"},
	} {
		if err := readOnly(args); err == nil {
			t.Errorf("readOnly(%q) allowed it", args)
		}
	}
}
