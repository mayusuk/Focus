package config

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// TestMain points HOME, FOCUS_HOME and the XDG folder at a throwaway folder,
// so no test can read or write the developer's real data directory, home
// folder or git configuration, even by mistake.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "focus-config-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":                tmp,
		"XDG_CONFIG_HOME":     filepath.Join(tmp, ".config"),
		HomeEnv:               filepath.Join(tmp, "focus-home"),
		"GIT_CONFIG_NOSYSTEM": "1",
	} {
		os.Setenv(k, v)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// fakeHome makes a new home folder for one test and returns it.
func fakeHome(t *testing.T) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, ".config"))
	t.Setenv(HomeEnv, filepath.Join(home, "focus-home"))
	return home
}

// gitRepo makes a git repository at dir, with origin set when it is given.
func gitRepo(t *testing.T, dir, origin string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	run(t, "git", "init", "-q", dir)
	if origin != "" {
		run(t, "git", "-C", dir, "remote", "add", "origin", origin)
	}
}

func run(t *testing.T, name string, args ...string) {
	t.Helper()
	out, err := exec.Command(name, args...).CombinedOutput()
	if err != nil {
		t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
}

// dataDir writes a data directory with the given config.toml (none when it
// is empty) and workflow files, and returns it.
func dataDir(t *testing.T, configTOML string, workflows map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	if configTOML != "" {
		writeFile(t, filepath.Join(dir, "config.toml"), configTOML)
	}
	for name, text := range workflows {
		writeFile(t, filepath.Join(dir, "workflows", name+".md"), text)
	}
	return dir
}

func writeFile(t *testing.T, path, text string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}
