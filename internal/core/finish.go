package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// FinishSignal is one kind of workflow finish signal, as plan.md's
// Interfaces section writes it: Given reports whether the signal came since
// the session's prompt mark. A new kind of signal is one more
// implementation (plan.md, Finish signals).
type FinishSignal interface {
	Given(ctx context.Context, s store.Session) (bool, error)
}

// PRSignal is the pr signal: a pull request is open for the session's
// branch, and its head differs from the pushed head at the mark. It asks
// the code host, within Timeout, and stores what it found, so the session
// row has its PR link and the pull_requests cache its state.
type PRSignal struct {
	Host  codehost.CodeHost
	Store *store.Store
	// Timeout bounds the code host call: codehost.HookTimeout when zero.
	Timeout time.Duration
	// Now stamps a failure; time.Now when nil.
	Now func() time.Time
}

// Given asks the code host for the branch's pull request. Any error, a
// timeout included, is returned, and recorded against the branch in the
// pull_requests cache.
func (p *PRSignal) Given(ctx context.Context, s store.Session) (bool, error) {
	repo, err := githubRepo(s.Repo)
	if err != nil {
		return false, err
	}
	if s.Branch == "" {
		return false, errors.New("the session has no branch")
	}
	timeout := p.Timeout
	if timeout <= 0 {
		timeout = codehost.HookTimeout
	}
	cctx, cancel := context.WithTimeout(ctx, timeout)
	pr, err := p.Host.PRForBranch(cctx, repo, s.Branch)
	cancel()
	if err != nil {
		if rerr := p.Store.RecordPRError(ctx, s.Repo, s.Branch, err.Error(), p.now()); rerr != nil {
			return false, errors.Join(err, rerr)
		}
		return false, err
	}
	if pr == nil {
		return false, nil
	}
	if err := savePR(ctx, p.Store, s.Repo, s.Branch, pr, pr.FetchedAt, s.ID); err != nil {
		return false, err
	}
	if pr.State != codehost.Open {
		return false, nil
	}
	return rules.PRSignal(markOf(s), &rules.PullRequest{Head: pr.HeadSHA}), nil
}

func (p *PRSignal) now() time.Time {
	if p.Now == nil {
		return time.Now()
	}
	return p.Now()
}

// cachedPR is the pull_requests row for branch's pull request pr, fetched
// at at: an empty row (no number, no state) when the branch has none.
func cachedPR(repo, branch string, pr *codehost.PullRequest, at time.Time) (store.PullRequest, error) {
	row := store.PullRequest{Repo: repo, Branch: branch, FetchedAt: at}
	if pr == nil {
		return row, nil
	}
	checks, err := json.Marshal(pr.Checks)
	if err != nil {
		return store.PullRequest{}, err
	}
	row.Number, row.URL, row.State, row.Draft, row.HeadSHA = pr.Number, pr.URL, string(pr.State), pr.Draft, pr.HeadSHA
	row.Merged, row.Checks, row.ReviewState = pr.State == codehost.Merged, checks, string(pr.ReviewDecision)
	return row, nil
}

// savePR stores branch's pull request pr, fetched at at (now when zero), in
// the cache, and its link on the sessions named. A nil pr stores the empty
// row, which says the branch was read without error and has none.
func savePR(ctx context.Context, st *store.Store, repo, branch string, pr *codehost.PullRequest, at time.Time, sessions ...string) error {
	row, err := cachedPR(repo, branch, pr, at)
	if err != nil {
		return err
	}
	if err := st.UpsertPR(ctx, row); err != nil {
		return err
	}
	if pr == nil {
		return nil
	}
	for _, id := range sessions {
		_, _, err := st.UpdateSessionReading(ctx, id, func(_ store.Reader, ss *store.Session) error {
			ss.PRNumber, ss.PRURL = pr.Number, pr.URL
			return nil
		})
		// One removed since the caller listed it has no row to link.
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			return err
		}
	}
	return nil
}

// githubRepo reads a session's "owner/name".
func githubRepo(s string) (config.GitHubRepo, error) {
	owner, name, ok := strings.Cut(s, "/")
	if !ok || owner == "" || name == "" || strings.Contains(name, "/") {
		return config.GitHubRepo{}, fmt.Errorf("the session's repo %q is not owner/name", s)
	}
	return config.GitHubRepo{Owner: owner, Name: name}, nil
}

// PushedHeads reads a branch's pushed head without asking the remote;
// workspace.Git does.
type PushedHeads interface {
	PushedHead(w workspace.Worktree) (string, error)
}

// PushSignal is the push signal: the branch's pushed head differs from the
// one at the mark. It reads local refs only.
type PushSignal struct {
	Heads PushedHeads
}

// Given reads the pushed head of the session's worktree.
func (p PushSignal) Given(_ context.Context, s store.Session) (bool, error) {
	if s.WorktreePath == "" || s.Branch == "" {
		return false, errors.New("the session has no worktree")
	}
	pushed, err := p.Heads.PushedHead(WorktreeOf(s))
	if err != nil {
		return false, err
	}
	return rules.PushSignal(markOf(s), pushed), nil
}

// WorktreeOf rebuilds a session's worktree from its row.
func WorktreeOf(s store.Session) workspace.Worktree {
	return workspace.Worktree{
		Repo:   workspace.Repo{Project: s.Project, Path: s.RepoPath, Base: s.BaseBranch},
		Path:   s.WorktreePath,
		Branch: s.Branch,
	}
}

// DoneSignal is the done signal: the agent ran focus done since the mark.
type DoneSignal struct {
	Store *store.Store
}

// Given reads the session's events since the mark.
func (d DoneSignal) Given(ctx context.Context, s store.Session) (bool, error) {
	mark := markOf(s)
	stored, err := d.Store.EventsSince(ctx, s.ID, mark.At)
	if err != nil {
		return false, err
	}
	return rules.DoneSignal(rulesEvents(decode(stored)), mark), nil
}
