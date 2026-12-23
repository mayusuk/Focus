package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
)

// A binary built with the Homebrew formula's flags prints its version, and a
// plain go install prints dev.
func TestVersionOfAnInstalledBinary(t *testing.T) {
	formula, err := os.ReadFile("../../packaging/homebrew/focus.rb.tmpl")
	if err != nil {
		t.Fatal(err)
	}
	m := regexp.MustCompile(`std_go_args\(ldflags: "([^"]+)"\), "\./cmd/focus"`).FindSubmatch(formula)
	if m == nil {
		t.Fatalf("the formula doesn't build ./cmd/focus with std_go_args and ldflags:\n%s", formula)
	}
	ldflags := strings.ReplaceAll(string(m[1]), "#{version}", "1.2.3-rc.1")

	dir := t.TempDir()
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		// std_go_args adds -trimpath, -s and -w.
		"formula":    {[]string{"build", "-trimpath", "-ldflags=-s -w " + ldflags, "-o", filepath.Join(dir, "formula", "focus"), "."}, "focus 1.2.3-rc.1\n"},
		"go install": {[]string{"install", "."}, "focus dev\n"},
	} {
		t.Run(name, func(t *testing.T) {
			bin := filepath.Join(dir, strings.Fields(name)[0])
			build := exec.Command("go", tc.args...)
			build.Env = append(os.Environ(), "GOBIN="+bin)
			if out, err := build.CombinedOutput(); err != nil {
				t.Fatalf("go %q: %v\n%s", tc.args, err, out)
			}
			out, err := exec.Command(filepath.Join(bin, "focus"), "--version").CombinedOutput()
			if err != nil || string(out) != tc.want {
				t.Errorf("focus --version = %q, %v, want %q", out, err, tc.want)
			}
		})
	}
}

// brew upgrade puts the new version in a folder of its own, points the link
// in Homebrew's bin at it, and deletes the old one. The hooks name the link,
// so focus doctor finds them still in place, with nothing to install again.
func TestHooksSurviveAHomebrewUpgrade(t *testing.T) {
	settings := settingsHome(t, "")
	t.Setenv("FOCUS_HOME", t.TempDir())
	stubs := t.TempDir()
	for _, name := range []string{"claude", "codex", "gh", "tmux"} {
		if err := os.WriteFile(filepath.Join(stubs, name), []byte("#!/bin/sh\necho 1.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", stubs+string(os.PathListSeparator)+os.Getenv("PATH"))

	prefix := t.TempDir()
	link := filepath.Join(prefix, "bin", "focus")
	if err := os.Mkdir(filepath.Dir(link), 0o755); err != nil {
		t.Fatal(err)
	}
	// pour installs a version as Homebrew does.
	pour := func(version string) {
		t.Helper()
		bin := filepath.Join(prefix, "Cellar", "focus", version, "bin")
		if err := os.MkdirAll(bin, 0o755); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("cp", focusBin, filepath.Join(bin, "focus")).CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		if err := os.RemoveAll(link); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join("..", "Cellar", "focus", version, "bin", "focus"), link); err != nil {
			t.Fatal(err)
		}
	}
	checkDoctor := func(when string) {
		t.Helper()
		// It exits 1 for what else the stubs lack; only the hooks count here.
		out, _ := exec.Command(link, "doctor").CombinedOutput()
		for _, want := range []string{"ok       Claude Code hooks ", "ok       Codex hooks "} {
			if !strings.Contains(string(out), want) {
				t.Errorf("%s, focus doctor lacks %q:\n%s", when, want, out)
			}
		}
	}

	pour("1.0.0")
	if out, err := exec.Command(link, "hooks", "install", "--yes").CombinedOutput(); err != nil {
		t.Fatalf("focus hooks install: %v\n%s", err, out)
	}
	installed, codexInstalled := readFile(t, settings), readFile(t, codexHooks(t, ""))
	if !strings.Contains(installed, claude.HookCommand(link)) || !strings.Contains(codexInstalled, codex.HookCommand(link)) {
		t.Fatalf("the hooks don't run %s:\n%s\n%s", link, installed, codexInstalled)
	}
	checkDoctor("before the upgrade")

	pour("1.0.1")
	if err := os.RemoveAll(filepath.Join(prefix, "Cellar", "focus", "1.0.0")); err != nil {
		t.Fatal(err)
	}
	checkDoctor("after the upgrade")
	if out, err := exec.Command(link, "hooks", "install", "--yes").CombinedOutput(); err != nil || strings.Count(string(out), "Nothing to change.") != 2 {
		t.Errorf("focus hooks install after the upgrade: %v\n%s", err, out)
	}
}
