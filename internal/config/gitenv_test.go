package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestGitRunsWithoutOptionalLocks: config's own git calls (the repo's top
// level and its origin) run in the same environment as the workspace
// package's, so a read of a checkout an agent works in never takes its
// index.lock, and a GIT_DIR in Focus's environment can't point git at
// another repository (D10).
func TestGitRunsWithoutOptionalLocks(t *testing.T) {
	bin := t.TempDir()
	script := "#!/bin/sh\necho \"locks=$GIT_OPTIONAL_LOCKS dir=$GIT_DIR prompt=$GIT_TERMINAL_PROMPT lc=$LC_ALL\"\n"
	if err := os.WriteFile(filepath.Join(bin, "git"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	t.Setenv("GIT_DIR", "/elsewhere/.git")
	got, err := git(t.TempDir(), "rev-parse", "--show-toplevel")
	if err != nil {
		t.Fatal(err)
	}
	if want := "locks=0 dir= prompt=0 lc=C"; got != want {
		t.Errorf("git saw %q, want %q", got, want)
	}
}

// TestGitEnvKeepsTheRest: GitEnv keeps the variables it does not set or
// drop, and sets each of its own once.
func TestGitEnvKeepsTheRest(t *testing.T) {
	t.Setenv("FOCUS_GITENV_PROBE", "kept")
	t.Setenv("GIT_OPTIONAL_LOCKS", "1")
	env := GitEnv()
	count := map[string]int{}
	for _, kv := range env {
		k, _, _ := strings.Cut(kv, "=")
		count[k]++
	}
	for _, k := range []string{"GIT_OPTIONAL_LOCKS", "LC_ALL", "GIT_TERMINAL_PROMPT"} {
		if count[k] != 1 {
			t.Errorf("%s appears %d times, want once", k, count[k])
		}
	}
	if !strings.Contains(strings.Join(env, "\n"), "FOCUS_GITENV_PROBE=kept") {
		t.Error("GitEnv dropped an unrelated variable")
	}
}
