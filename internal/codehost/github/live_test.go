package github

import (
	"context"
	"os"
	"testing"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
)

// TestLivePR reads a real branch's pull request through the installed gh
// and prints it with its checks and its diff's file list, to compare with
// the pull request on GitHub, and with FOCUS_LIVE_CHECK the text
// FailedCheckLog gives for that failed check. It runs only with
// FOCUS_LIVE=1, FOCUS_LIVE_REPO (owner/name) and FOCUS_LIVE_BRANCH. It only
// reads.
func TestLivePR(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1, FOCUS_LIVE_REPO and FOCUS_LIVE_BRANCH to read a real pull request")
	}
	repo, err := config.ParseRemote("https://github.com/" + os.Getenv("FOCUS_LIVE_REPO"))
	if err != nil {
		t.Fatal(err)
	}
	branch := os.Getenv("FOCUS_LIVE_BRANCH")
	if branch == "" {
		t.Skip("set FOCUS_LIVE_BRANCH")
	}
	h := New(ghcli.New())
	ctx, cancel := context.WithTimeout(context.Background(), 4*codehost.HookTimeout)
	defer cancel()

	pr, err := h.PRForBranch(ctx, repo, branch)
	if err != nil {
		t.Fatal(err)
	}
	if pr == nil {
		t.Logf("%s branch %s has no pull request", repo, branch)
		return
	}
	t.Logf("#%d %s draft=%v head=%s review=%q %s", pr.Number, pr.State, pr.Draft, pr.HeadSHA, pr.ReviewDecision, pr.URL)
	for _, c := range pr.Checks {
		t.Logf("  check %q (%s) %s/%s: %s %s", c.Name, c.Workflow, c.State, c.Conclusion, c.Result(), c.URL)
	}
	d, err := h.PRDiff(ctx, *pr)
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range d.Files {
		t.Logf("  %s %s +%d -%d", f.Status, f.Path(), f.Added, f.Removed)
	}
	if check := os.Getenv("FOCUS_LIVE_CHECK"); check != "" {
		text, err := h.FailedCheckLog(ctx, *pr, check)
		if err != nil {
			t.Fatal(err)
		}
		t.Logf("FailedCheckLog:\n%s", text)
	}
}
