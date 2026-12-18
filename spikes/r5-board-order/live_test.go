package main

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// These tests call GitHub through the real gh and its login, so they run only
// with FOCUS_SPIKE_LIVE=1. Whether the printed order matches what the board
// shows is checked by hand (FINDINGS.md, Manual check).
//
//	FOCUS_SPIKE_LIVE=1 FOCUS_SPIKE_BOARD=acme/7 [FOCUS_SPIKE_REPOS=acme/api,acme/web] go test -run Live -v .

func liveOnly(t *testing.T) {
	t.Helper()
	if os.Getenv("FOCUS_SPIKE_LIVE") != "1" {
		t.Skip("set FOCUS_SPIKE_LIVE=1 to call GitHub through gh")
	}
	if _, err := exec.LookPath("gh"); err != nil {
		t.Skip("gh not on PATH")
	}
}

func liveRepos() []string {
	var repos []string
	for _, r := range strings.Split(os.Getenv("FOCUS_SPIKE_REPOS"), ",") {
		if r = strings.TrimSpace(r); r != "" {
			repos = append(repos, r)
		}
	}
	return repos
}

func TestLiveBoard(t *testing.T) {
	liveOnly(t)
	board := os.Getenv("FOCUS_SPIKE_BOARD")
	if board == "" {
		t.Skip("set FOCUS_SPIKE_BOARD=<owner>/<number>")
	}
	args := []string{"board", board}
	for _, r := range liveRepos() {
		args = append(args, "--repo", r)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	var out, errb bytes.Buffer
	start := time.Now()
	code := run(ctx, args, execGH, &out, &errb)
	t.Logf("took %s\n%s%s", time.Since(start).Round(time.Millisecond), errb.String(), out.String())
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}

func TestLiveNewest(t *testing.T) {
	liveOnly(t)
	repos := liveRepos()
	if len(repos) == 0 {
		t.Skip("set FOCUS_SPIKE_REPOS=owner/name[,owner/name]")
	}
	args := []string{"board", "--no-board"}
	for _, r := range repos {
		args = append(args, "--repo", r)
	}
	var out, errb bytes.Buffer
	code := run(context.Background(), args, execGH, &out, &errb)
	t.Logf("%s%s", errb.String(), out.String())
	if code != 0 {
		t.Fatalf("exit %d", code)
	}
}
