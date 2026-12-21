// Package github is the GitHub code host (plan.md, Interfaces, CodeHost;
// FR-010, FR-022, FR-023, FR-042). It reads through gh on the developer's
// own login (K9): gh pr list for a branch's pull request with its checks
// and review state, gh pr diff for its diff (K8), and gh run view
// --log-failed for a failed GitHub Actions check's log.
//
// It only reads. Every gh argument list it builds passes readOnly first.
package github

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/ghcli"
)

// DefaultLimit is how many pull requests for one branch PRForBranch reads.
// A branch name is reused rarely, but forks can open pull requests from
// branches of the same name.
const DefaultLimit = 100

// Host reads pull requests, diffs, checks and logs from GitHub.
type Host struct {
	GH *ghcli.Client
	// Now stamps each PullRequest's FetchedAt; nil means time.Now.
	Now func() time.Time
}

var _ codehost.CodeHost = (*Host)(nil)

// New returns a Host that runs gh through gh.
func New(gh *ghcli.Client) *Host { return &Host{GH: gh} }

// prFields are the gh pr list --json fields PRForBranch reads.
// isCrossRepository and headRefName tell the branch's own pull requests
// from a fork's of the same branch name.
const prFields = "number,url,state,isDraft,headRefName,headRefOid,isCrossRepository," +
	"reviewDecision,statusCheckRollup,mergedAt"

// listedPR is one pull request as gh pr list prints it.
type listedPR struct {
	Number            int          `json:"number"`
	URL               string       `json:"url"`
	State             string       `json:"state"`
	IsDraft           bool         `json:"isDraft"`
	HeadRefName       string       `json:"headRefName"`
	HeadRefOid        string       `json:"headRefOid"`
	IsCrossRepository bool         `json:"isCrossRepository"`
	ReviewDecision    string       `json:"reviewDecision"`
	StatusCheckRollup []rollupItem `json:"statusCheckRollup"`
	MergedAt          *time.Time   `json:"mergedAt"`
}

// rollupItem is one entry of a statusCheckRollup: a CheckRun (name,
// workflowName, status, conclusion, detailsUrl) or a StatusContext
// (context, state, targetUrl).
type rollupItem struct {
	Typename     string `json:"__typename"`
	Name         string `json:"name"`
	WorkflowName string `json:"workflowName"`
	Status       string `json:"status"`
	Conclusion   string `json:"conclusion"`
	DetailsURL   string `json:"detailsUrl"`
	Context      string `json:"context"`
	State        string `json:"state"`
	TargetURL    string `json:"targetUrl"`
}

func (r rollupItem) check() codehost.Check {
	if r.Typename == "StatusContext" {
		return codehost.Check{Name: r.Context, State: r.State, URL: r.TargetURL}
	}
	return codehost.Check{Name: r.Name, Workflow: r.WorkflowName, State: r.Status,
		Conclusion: r.Conclusion, URL: r.DetailsURL}
}

// PRForBranch returns the branch's pull request in repo: the open one, else
// the most recently merged, else the most recently closed. Pull requests
// from forks are left out, since only their branch name matches. With none
// it returns nil and no error. Callers check State: the pr finish signal
// counts only an open pull request.
func (h *Host) PRForBranch(ctx context.Context, repo config.GitHubRepo, branch string) (*codehost.PullRequest, error) {
	what := fmt.Sprintf("read the pull request for %s branch %s", repo, branch)
	if repo.Owner == "" || repo.Name == "" {
		return nil, fmt.Errorf("%s: no GitHub owner/name", what)
	}
	if branch == "" {
		return nil, fmt.Errorf("%s: no branch", what)
	}
	out, err := h.run(ctx, what, "check that the repository exists and that your gh login can see it",
		"pr", "list", "--repo", repo.String(), "--head", branch, "--state", "all",
		"--limit", strconv.Itoa(DefaultLimit), "--json", prFields)
	if err != nil {
		return nil, err
	}
	var listed []listedPR
	if err := json.Unmarshal(out, &listed); err != nil {
		return nil, fmt.Errorf("%s: gh pr list printed unexpected JSON: %v", what, err)
	}
	best := pick(listed, branch)
	if best == nil {
		return nil, nil
	}
	pr := &codehost.PullRequest{
		Repo:           repo,
		Number:         best.Number,
		URL:            best.URL,
		State:          codehost.State(best.State),
		Draft:          best.IsDraft,
		HeadSHA:        best.HeadRefOid,
		HeadBranch:     best.HeadRefName,
		ReviewDecision: codehost.ReviewDecision(best.ReviewDecision),
		FetchedAt:      h.now(),
	}
	if best.MergedAt != nil {
		pr.MergedAt = *best.MergedAt
	}
	for _, r := range best.StatusCheckRollup {
		pr.Checks = append(pr.Checks, r.check())
	}
	return pr, nil
}

// pick chooses the branch's pull request from what gh pr list returned:
// open first, then merged, then closed; within a state the latest merge,
// or the highest number. Forks' pull requests are skipped.
func pick(listed []listedPR, branch string) *listedPR {
	rank := map[string]int{"OPEN": 0, "MERGED": 1, "CLOSED": 2}
	var best *listedPR
	for i := range listed {
		p := &listed[i]
		r, known := rank[p.State]
		if !known || p.IsCrossRepository || (p.HeadRefName != "" && p.HeadRefName != branch) {
			continue
		}
		if best == nil {
			best = p
			continue
		}
		switch br := rank[best.State]; {
		case r < br:
			best = p
		case r > br:
		case p.State == "MERGED" && p.MergedAt != nil && best.MergedAt != nil && !p.MergedAt.Equal(*best.MergedAt):
			if p.MergedAt.After(*best.MergedAt) {
				best = p
			}
		case p.Number > best.Number:
			best = p
		}
	}
	return best
}

// PRDiff returns the pull request's diff from gh pr diff, file list first
// (K8).
func (h *Host) PRDiff(ctx context.Context, pr codehost.PullRequest) (*diff.UnifiedDiff, error) {
	what := fmt.Sprintf("read the diff of %s#%d", pr.Repo, pr.Number)
	if err := checkPR(pr); err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	out, err := h.run(ctx, what, "check that the pull request exists and that your gh login can see it",
		"pr", "diff", strconv.Itoa(pr.Number), "--repo", pr.Repo.String(), "--color", "never")
	if err != nil {
		return nil, err
	}
	d, err := diff.Parse(out)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", what, err)
	}
	return d, nil
}

func checkPR(pr codehost.PullRequest) error {
	if pr.Repo.Owner == "" || pr.Repo.Name == "" {
		return errors.New("the pull request has no GitHub owner/name")
	}
	if pr.Number <= 0 {
		return errors.New("the pull request has no number")
	}
	return nil
}

// FailedCheckLog returns the text to send the agent for pr's failed check
// named check. For a GitHub Actions check it is the failed steps' log from
// gh run view --log-failed, cut to its last LogLines lines; for any other
// check, a line saying its log isn't available from Focus. Either way it
// starts with the check's name, conclusion and URL. A job that failed in a
// run still in progress has no log yet, since gh gives a run's logs only
// once it is complete: that is an error wrapping codehost.ErrLogNotReady.
func (h *Host) FailedCheckLog(ctx context.Context, pr codehost.PullRequest, check string) (string, error) {
	what := fmt.Sprintf("read the log of check %q on %s#%d", check, pr.Repo, pr.Number)
	c, err := findCheck(pr, check)
	if err != nil {
		return "", fmt.Errorf("%s: %w", what, err)
	}
	head := header(c)
	run, ok := parseActionsURL(c.URL)
	if !ok {
		return head + "\nIts log isn't available from Focus; it is on the check's page.\n", nil
	}
	args := []string{"run", "view"}
	if run.Job != "" {
		// The job is the check, so its log alone is the one asked for;
		// the run's would add its other failed jobs.
		args = append(args, "--job", run.Job)
	} else {
		args = append(args, run.Run)
	}
	args = append(args, "--log-failed", "--repo", run.Repo)
	out, err := h.run(ctx, what, "the run's logs may have expired; open the check's page", args...)
	if stillRunning(err) {
		return "", fmt.Errorf("%s: %w: its workflow run is still in progress, and GitHub gives the run's logs "+
			"once every job in it has finished; try again then, or open the check's page: %s",
			what, codehost.ErrLogNotReady, c.URL)
	}
	if err != nil {
		return "", err
	}
	lines, total := Tail(out, LogLines)
	var b strings.Builder
	b.WriteString(head)
	b.WriteByte('\n')
	switch {
	case total == 0:
		b.WriteString("Its failed steps printed no log.\n")
		return b.String(), nil
	case total > len(lines):
		fmt.Fprintf(&b, "The last %d of %d lines of its failed steps' log:\n\n", len(lines), total)
	default:
		fmt.Fprintf(&b, "Its failed steps' log:\n\n")
	}
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// stillRunning reports whether err is gh run view refusing --log-failed
// because the job, or the run it is in, hasn't finished. gh 2.86.0 says
// "run N is still in progress; logs will be available when it is
// complete", or the same of "job N", and exits 1.
func stillRunning(err error) bool {
	var ge *ghcli.Error
	if !errors.As(err, &ge) {
		return false
	}
	low := strings.ToLower(ge.Detail)
	return strings.Contains(low, "is still in progress") && strings.Contains(low, "logs will be available")
}

// findCheck finds pr's check named name. When several share the name (the
// same job name in two workflows, say), a failed one is taken first. A
// check that hasn't failed is an error: there is no failure to send.
func findCheck(pr codehost.PullRequest, name string) (codehost.Check, error) {
	var found []codehost.Check
	for _, c := range pr.Checks {
		if c.Name == name {
			found = append(found, c)
		}
	}
	if len(found) == 0 {
		return codehost.Check{}, fmt.Errorf("the pull request has no check named %q", name)
	}
	if i := slices.IndexFunc(found, func(c codehost.Check) bool { return c.Result() == codehost.Failed }); i >= 0 {
		return found[i], nil
	}
	return codehost.Check{}, fmt.Errorf("check %q has not failed: it is %s", name, found[0].Result())
}

// header is the first line of FailedCheckLog's text: the check's name,
// its conclusion as GitHub writes it, and its URL.
func header(c codehost.Check) string {
	name := c.Name
	if c.Workflow != "" {
		name = c.Workflow + " / " + c.Name
	}
	outcome := c.Conclusion
	if outcome == "" {
		outcome = c.State
	}
	s := fmt.Sprintf("Check %q failed (%s)", name, outcome)
	if c.URL != "" {
		s += ": " + c.URL
	}
	return s
}

// run runs one read through gh and returns what it printed. A context that
// ended, or gh's own deadline, gives an error wrapping codehost.ErrTimeout.
func (h *Host) run(ctx context.Context, what, fix string, args ...string) ([]byte, error) {
	if err := readOnly(args); err != nil {
		return nil, err
	}
	res, err := h.gh().Run(ctx, args...)
	if err == nil {
		return res.Stdout, nil
	}
	if cerr := ctx.Err(); cerr != nil {
		return nil, fmt.Errorf("%s: %w (%w)", what, codehost.ErrTimeout, cerr)
	}
	if ghcli.IsKind(err, ghcli.Timeout) || errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return nil, fmt.Errorf("%s: %w (%w)", what, codehost.ErrTimeout, err)
	}
	var ge *ghcli.Error
	if errors.As(err, &ge) && ge.Kind == ghcli.NotFound && ge.Fix == "" {
		ge.Fix = fix
	}
	return nil, fmt.Errorf("%s: %w", what, err)
}

func (h *Host) gh() *ghcli.Client {
	if h.GH == nil {
		return ghcli.New()
	}
	return h.GH
}

func (h *Host) now() time.Time {
	if h.Now == nil {
		return time.Now()
	}
	return h.Now()
}

// readOnly refuses any gh argument list but the reads this package makes:
// gh pr list, gh pr diff and gh run view.
func readOnly(args []string) error {
	if len(args) >= 2 {
		switch args[0] + " " + args[1] {
		case "pr list", "pr diff", "run view":
			return nil
		}
	}
	return fmt.Errorf("codehost/github only reads, and refuses to run gh %s", strings.Join(args, " "))
}
