package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveClaudeHoldAndAllow runs a real Claude Code in print mode with the
// spike's hook, holds its permission request past several polls, allows it
// and checks the command ran. It needs a signed-in claude and spends a few
// model calls, so it only runs with FOCUS_SPIKE_LIVE=1.
//
// Print mode has no dialog to fall back to, so release is checked by hand
// (FINDINGS.md, Manual check), as is everything about Codex.
func TestLiveClaudeHoldAndAllow(t *testing.T) {
	if os.Getenv("FOCUS_SPIKE_LIVE") != "1" {
		t.Skip("set FOCUS_SPIKE_LIVE=1 to run against a live Claude Code")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude not on PATH")
	}
	dir := t.TempDir()
	bin := filepath.Join(dir, "r1-permission-hold")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	settings, err := filepath.Abs(filepath.Join("settings", "claude-settings.json"))
	if err != nil {
		t.Fatal(err)
	}
	work := t.TempDir()
	target := filepath.Join(work, "allowed.txt")

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "claude", "-p", "--settings", settings,
		"Use the Bash tool to run exactly this command and nothing else: touch "+target)
	cmd.Dir = work
	cmd.Env = append(os.Environ(), "FOCUS_SPIKE_DIR="+dir, "FOCUS_SPIKE_BIN="+bin)
	var out strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()

	s := Store{Dir: dir}
	var held Pending
	for held.ID == "" {
		select {
		case err := <-done:
			t.Fatalf("claude exited (%v) before its hook held a request; output:\n%s", err, out.String())
		case <-time.After(250 * time.Millisecond):
		}
		if ps, _ := s.ListPending(); len(ps) > 0 {
			held = ps[0]
		}
	}
	t.Logf("held: %s", held.Summary)
	time.Sleep(10 * time.Second) // well past several poll intervals
	if _, err := s.Answer(held.SessionID, Allow, "", time.Now()); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatalf("claude: %v\n%s", err, out.String())
	}
	if _, err := os.Stat(target); err != nil {
		t.Errorf("command did not run after allow: %v\n%s", err, out.String())
	}
}
