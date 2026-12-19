package github

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
)

// TestLiveBoard reads a real board through the installed gh and prints its
// open issues in board order, to compare with the board on GitHub (the R5
// manual check). It runs only with FOCUS_LIVE=1 and FOCUS_LIVE_BOARD set to
// a board as config.toml takes it (acme/7, or the board's URL). With
// FOCUS_LIVE_REPOS (owner/name, comma-separated) it also prints List for a
// project of those repos. It only reads.
func TestLiveBoard(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1 and FOCUS_LIVE_BOARD to read a real board")
	}
	raw := os.Getenv("FOCUS_LIVE_BOARD")
	if raw == "" {
		t.Skip("set FOCUS_LIVE_BOARD to a board, such as acme/7 or its URL")
	}
	b, err := config.ParseBoard(raw)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	tr := New(ghcli.New())

	items, err := tr.readBoard(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("board %s (owner is a %s): %d open issues, in board order:", b, tr.ownerKind(b), len(items))
	for i, tk := range items {
		t.Logf("%3d  %s  %s", i+1, tk.ID(), tk.Title)
	}

	var repos []string
	for _, r := range strings.Split(os.Getenv("FOCUS_LIVE_REPOS"), ",") {
		if r = strings.TrimSpace(r); r != "" {
			repos = append(repos, r)
		}
	}
	if len(repos) == 0 {
		return
	}
	p := config.Project{Name: "live", Tracker: config.Tracker{Kind: config.TrackerGitHub, Board: &b}}
	for _, r := range repos {
		owner, name, _ := strings.Cut(r, "/")
		p.Repos = append(p.Repos, config.Repo{GitHub: config.GitHubRepo{Owner: owner, Name: name}})
	}
	list, err := tr.List(ctx, p)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("List for %s: %d tickets (board first, then newest first):", strings.Join(repos, ", "), len(list))
	for _, tk := range list {
		t.Logf("%3d  %s  %s", tk.Position, tk.ID(), tk.Title)
	}
}
