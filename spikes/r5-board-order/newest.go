package main

import (
	"context"
	"errors"
	"sort"
	"strconv"
	"strings"
	"time"
)

// listFields are the gh issue list --json fields the backlog needs.
const listFields = "number,title,state,url,createdAt,author,labels,assignees"

type listedIssue struct {
	Number    int       `json:"number"`
	Title     string    `json:"title"`
	State     string    `json:"state"`
	URL       string    `json:"url"`
	CreatedAt time.Time `json:"createdAt"`
	Author    login     `json:"author"`
	Labels    []named   `json:"labels"`
	Assignees []login   `json:"assignees"`
}

// ReadNewest lists the open issues of each repo with gh issue list and merges
// them newest first, by creation time. Ties (same second) go by repo, then by
// higher number, so the order is stable. limit caps the issues read per repo.
func ReadNewest(ctx context.Context, gh ghRunner, repos []string, limit int) ([]Issue, error) {
	if len(repos) == 0 {
		return nil, errors.New("--no-board needs at least one --repo owner/name")
	}
	var all []Issue
	for _, repo := range repos {
		stdout, stderr, err := gh(ctx, "issue", "list", "--repo", repo, "--state", "open",
			"--limit", strconv.Itoa(limit), "--json", listFields)
		if err != nil {
			ge := classifyGH(nil, stderr, err)
			if isKind(ge, ErrOther) && strings.Contains(string(stderr), "Could not resolve to a Repository") {
				return nil, &GHError{Kind: ErrOther, Detail: strings.TrimSpace(string(stderr)), what: "repo " + repo + " not found", Fix: "check the name, and that your gh login can see it"}
			}
			return nil, ge
		}
		var listed []listedIssue
		if err := decodeJSON("gh issue list --repo "+repo, stdout, &listed); err != nil {
			return nil, err
		}
		for _, l := range listed {
			if l.State != "" && l.State != "OPEN" {
				continue
			}
			is := Issue{Repo: repo, Number: l.Number, Title: l.Title, State: "OPEN", URL: l.URL, CreatedAt: l.CreatedAt, Author: l.Author.Login}
			for _, x := range l.Labels {
				is.Labels = append(is.Labels, x.Name)
			}
			for _, x := range l.Assignees {
				is.Assignees = append(is.Assignees, x.Login)
			}
			all = append(all, is)
		}
	}
	SortNewest(all)
	return all, nil
}

// SortNewest orders issues newest first.
func SortNewest(issues []Issue) {
	sort.SliceStable(issues, func(i, j int) bool {
		a, b := issues[i], issues[j]
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		if a.Repo != b.Repo {
			return a.Repo < b.Repo
		}
		return a.Number > b.Number
	})
}
