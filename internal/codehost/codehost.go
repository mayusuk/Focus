// Package codehost holds the contract every code host meets, and the types
// they share (plan.md, Interfaces, CodeHost). GitHub is the one code host in
// version 1, in codehost/github. A code host gives the pull request for a
// session's branch, its diff, its checks and review state (US4.2, US4.7),
// and a failed check's log to send to the agent (US4.6), and it is what the
// pr finish signal asks (plan.md, Finish signals).
package codehost

import (
	"context"
	"errors"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/diff"
)

// CodeHost is written as plan.md's Interfaces section gives it. Its Repo is
// a repository's owner/name on the host, config.GitHubRepo, and its
// UnifiedDiff the diff package's.
type CodeHost interface {
	// PRForBranch returns the pull request for branch: its open one, else
	// its most recently merged one, else its most recently closed one. It
	// returns nil and no error when the branch has none.
	PRForBranch(ctx context.Context, repo config.GitHubRepo, branch string) (*PullRequest, error) // state, head, checks, review
	PRDiff(ctx context.Context, pr PullRequest) (*diff.UnifiedDiff, error)
	// FailedCheckLog returns the text to send the agent for the failed
	// check of pr named check: the failed steps' log when the host has it,
	// headed by the check's name and URL. Before the host has the log,
	// the error wraps ErrLogNotReady.
	FailedCheckLog(ctx context.Context, pr PullRequest, check string) (string, error)
}

// HookTimeout is the limit callers inside focus hook give every call
// (plan.md, Finish signals; R9).
const HookTimeout = 5 * time.Second

// ErrTimeout is in the chain of every error a call returns when its context
// was cancelled or its deadline passed before the host answered. It tells
// "could not ask" apart from "no pull request", which is a nil
// *PullRequest and a nil error.
var ErrTimeout = errors.New("timed out")

// ErrLogNotReady is in the chain of the error FailedCheckLog returns when
// the host has no log for a failed check yet. On GitHub, a job that failed
// early in a workflow run still in progress has none: its run's logs come
// once every job in it has finished. Trying again then gets the log.
var ErrLogNotReady = errors.New("the check's log isn't available yet")

// State is a pull request's state.
type State string

// The states, as GitHub writes them.
const (
	Open   State = "OPEN"
	Closed State = "CLOSED" // closed without merging
	Merged State = "MERGED"
)

// ReviewDecision is a pull request's review state, as GitHub writes it.
type ReviewDecision string

// The review decisions. NoReview is a repository that requires no review,
// where GitHub gives none.
const (
	NoReview         ReviewDecision = ""
	ReviewRequired   ReviewDecision = "REVIEW_REQUIRED"
	Approved         ReviewDecision = "APPROVED"
	ChangesRequested ReviewDecision = "CHANGES_REQUESTED"
)

// PullRequest is a branch's pull request as the code host gave it at
// FetchedAt.
type PullRequest struct {
	Repo       config.GitHubRepo
	Number     int
	URL        string
	State      State
	Draft      bool
	HeadSHA    string // the commit the PR's branch points at
	HeadBranch string
	// MergedAt is zero unless State is Merged.
	MergedAt       time.Time
	ReviewDecision ReviewDecision
	// Checks are the head commit's checks, in the host's order.
	Checks    []Check
	FetchedAt time.Time
}

// Check is one check on a pull request's head commit: a GitHub Actions job
// or another app's check run, or a commit status.
type Check struct {
	Name string `json:"name"`
	// Workflow is the GitHub Actions workflow's name; empty for others.
	Workflow string `json:"workflow,omitempty"`
	// State is a check run's status (QUEUED, IN_PROGRESS, COMPLETED and
	// so on) or a commit status's state (PENDING, SUCCESS, FAILURE,
	// ERROR, EXPECTED), as GitHub writes them.
	State string `json:"state"`
	// Conclusion is a completed check run's conclusion (SUCCESS, FAILURE,
	// CANCELLED and so on); empty for a check still running, and for a
	// commit status.
	Conclusion string `json:"conclusion,omitempty"`
	// URL is the check's details page.
	URL string `json:"url,omitempty"`
}

// Result is what a check's state and conclusion come to.
type Result int

// The results, in the buckets gh pr checks uses.
const (
	Pending Result = iota
	Passed
	Failed
	Skipped // skipped or neutral
)

var resultNames = map[Result]string{Pending: "pending", Passed: "passed", Failed: "failed", Skipped: "skipped"}

func (r Result) String() string { return resultNames[r] }

// Result says whether the check passed, failed, was skipped or is still
// pending. A cancelled or timed-out run counts as failed, as gh pr checks
// counts it; anything GitHub adds later counts as pending.
func (c Check) Result() Result {
	s := c.Conclusion
	if s == "" {
		s = c.State
	}
	switch s {
	case "SUCCESS":
		return Passed
	case "SKIPPED", "NEUTRAL":
		return Skipped
	case "FAILURE", "ERROR", "CANCELLED", "TIMED_OUT", "ACTION_REQUIRED", "STARTUP_FAILURE":
		return Failed
	}
	return Pending
}
