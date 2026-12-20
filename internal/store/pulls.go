package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// PullRequest is the cached state of a branch's pull request, a row of the
// pull_requests table.
type PullRequest struct {
	Repo   string
	Branch string
	Number int
	URL    string
	State  string
	// Draft is an open pull request marked as a draft.
	Draft   bool
	HeadSHA string
	Merged  bool
	// Checks is a JSON value; empty means null.
	Checks      json.RawMessage
	ReviewState string
	// FetchedAt is when this state was fetched; zero if never.
	FetchedAt time.Time
	// Error and FailedAt record the latest fetch if it failed; the other
	// fields are then the state from FetchedAt. Both are empty after a fetch
	// succeeds.
	Error    string
	FailedAt time.Time
}

// UpsertPR stores a branch's pull request state, fetched at pr.FetchedAt
// (default now), replacing what was cached for the branch and clearing any
// recorded error.
func (s *Store) UpsertPR(ctx context.Context, pr PullRequest) error {
	if pr.Repo == "" || pr.Branch == "" {
		return errors.New("store: a pull request needs a repo and a branch")
	}
	checks := string(pr.Checks)
	if len(pr.Checks) == 0 {
		checks = "null"
	} else if !json.Valid(pr.Checks) {
		return fmt.Errorf("store: checks of %s %s are not valid JSON", pr.Repo, pr.Branch)
	}
	fetched := s.orNow(pr.FetchedAt)
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO pull_requests
			(repo, branch, number, url, state, draft, head_sha, merged, checks, review_state, fetched_at, failed_at, error)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, NULL, '')
			ON CONFLICT (repo, branch) DO UPDATE SET
				number = excluded.number, url = excluded.url, state = excluded.state, draft = excluded.draft,
				head_sha = excluded.head_sha, merged = excluded.merged, checks = excluded.checks,
				review_state = excluded.review_state, fetched_at = excluded.fetched_at,
				failed_at = NULL, error = ''`,
			pr.Repo, pr.Branch, pr.Number, pr.URL, pr.State, pr.Draft, pr.HeadSHA, pr.Merged, checks, pr.ReviewState, stamp(fetched))
		return err
	})
	if err != nil {
		return fmt.Errorf("store: upsert pull request for %s %s: %w", pr.Repo, pr.Branch, err)
	}
	return nil
}

// RecordPRError records that fetching a branch's pull request failed at at,
// keeping the state already cached.
func (s *Store) RecordPRError(ctx context.Context, repo, branch, msg string, at time.Time) error {
	if repo == "" || branch == "" {
		return errors.New("store: a pull request needs a repo and a branch")
	}
	if msg == "" {
		msg = "fetch failed"
	}
	err := s.write(ctx, func(tx *sql.Tx) error {
		_, err := tx.ExecContext(ctx, `INSERT INTO pull_requests (repo, branch, failed_at, error)
			VALUES (?, ?, ?, ?)
			ON CONFLICT (repo, branch) DO UPDATE SET failed_at = excluded.failed_at, error = excluded.error`,
			repo, branch, stamp(s.orNow(at)), msg)
		return err
	})
	if err != nil {
		return fmt.Errorf("store: record pull request error for %s %s: %w", repo, branch, err)
	}
	return nil
}

// GetPR returns the cached pull request state of a branch, or ErrNotFound.
func (s *Store) GetPR(ctx context.Context, repo, branch string) (PullRequest, error) {
	return getPR(ctx, s.db, repo, branch)
}

func getPR(ctx context.Context, q querier, repo, branch string) (PullRequest, error) {
	var (
		pr              PullRequest
		checks          string
		fetched, failed sql.NullInt64
	)
	err := q.QueryRowContext(ctx, `SELECT repo, branch, number, url, state, draft, head_sha, merged, checks,
		review_state, fetched_at, failed_at, error FROM pull_requests WHERE repo = ? AND branch = ?`, repo, branch).
		Scan(&pr.Repo, &pr.Branch, &pr.Number, &pr.URL, &pr.State, &pr.Draft, &pr.HeadSHA, &pr.Merged, &checks,
			&pr.ReviewState, &fetched, &failed, &pr.Error)
	if errors.Is(err, sql.ErrNoRows) {
		return PullRequest{}, fmt.Errorf("store: pull request for %s %s: %w", repo, branch, ErrNotFound)
	}
	if err != nil {
		return PullRequest{}, fmt.Errorf("store: pull request for %s %s: %w", repo, branch, err)
	}
	pr.Checks = json.RawMessage(checks)
	pr.FetchedAt, pr.FailedAt = unstamp(fetched), unstamp(failed)
	return pr, nil
}
