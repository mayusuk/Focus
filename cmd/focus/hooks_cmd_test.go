package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/core"
)

const testFocusBin = "/opt/homebrew/bin/focus"

// userSettings is a developer's own Claude Code settings, with their own
// hooks for two of the events Focus hooks too.
const userSettings = `{
  "model": "opus",
  "hooks": {
    "PreToolUse": [
      {"matcher": "Bash", "hooks": [{"type": "command", "command": "~/.claude/hooks/block-rm.sh", "timeout": 30}]}
    ],
    "Stop": [
      {"hooks": [{"type": "command", "command": "say done"}]}
    ]
  }
}
`

// userCodexHooks is a developer's own Codex hooks.
const userCodexHooks = `{
  "description": "mine",
  "hooks": {
    "Stop": [
      {"hooks": [{"type": "command", "command": "say codex done"}]}
    ]
  }
}
`

// codexSkipped is what focus hooks install says with no Codex on the Mac.
const codexSkipped = "Codex isn't installed, so Focus skipped its hooks. Once it is, run focus hooks install to add them."

// trustMessage is what focus hooks install says once Codex's hooks are in.
const trustMessage = "Codex asks once to trust these hooks: open Codex, run /hooks and trust Focus's entries."

// settingsHome points HOME and CODEX_HOME at temporary directories, so
// nothing here can reach the real ~/.claude or ~/.codex, and returns Claude
// Code's settings file inside, which holds content when it is not empty.
func settingsHome(t *testing.T, content string) string {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("CODEX_HOME", filepath.Join(home, "codex-home"))
	file := filepath.Join(home, ".claude", "settings.json")
	if got := claude.SettingsFile(); got != file {
		t.Fatalf("claude.SettingsFile() = %q, want %q under HOME", got, file)
	}
	if content != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

// codexHooks writes content as Codex's hooks file in settingsHome's
// CODEX_HOME, when it is not empty, and returns the file.
func codexHooks(t *testing.T, content string) string {
	t.Helper()
	file := filepath.Join(os.Getenv("CODEX_HOME"), "hooks.json")
	if content != "" {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return file
}

// agentsOnPath is a runner for a Mac with only these agent CLIs.
func agentsOnPath(t *testing.T, agents ...string) core.CommandRunner {
	return func(_ context.Context, name string, args ...string) ([]byte, error) {
		if len(args) != 1 || args[0] != "--version" {
			t.Errorf("unexpected command %s %q", name, args)
		}
		if !contains(agents, name) {
			return nil, &exec.Error{Name: name, Err: exec.ErrNotFound}
		}
		return []byte("1.0.0\n"), nil
	}
}

// runHooks runs focus hooks with args and stdin in, with this focus at
// testFocusBin, on a Mac with Claude Code only.
func runHooks(t *testing.T, in string, args ...string) (int, string, string) {
	t.Helper()
	return runHooksWith(t, []string{"claude"}, in, args...)
}

// runHooksWith is runHooks on a Mac with these agents.
func runHooksWith(t *testing.T, agents []string, in string, args ...string) (int, string, string) {
	t.Helper()
	a, stdout, stderr := testApp(in)
	a.focusBin = func() (string, error) { return testFocusBin, nil }
	a.runCmd = agentsOnPath(t, agents...)
	code := a.run(append([]string{"hooks"}, args...))
	return code, stdout.String(), stderr.String()
}

func readFile(t *testing.T, file string) string {
	t.Helper()
	b, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func exists(file string) bool {
	_, err := os.Stat(file)
	return err == nil
}

// hookCommands is every hook command in a settings file, by event.
func hookCommands(t *testing.T, content string) map[string][]string {
	t.Helper()
	var s struct {
		Hooks map[string][]struct {
			Hooks []struct {
				Command string `json:"command"`
			} `json:"hooks"`
		} `json:"hooks"`
	}
	if err := json.Unmarshal([]byte(content), &s); err != nil {
		t.Fatalf("settings: %v\n%s", err, content)
	}
	out := map[string][]string{}
	for ev, groups := range s.Hooks {
		for _, g := range groups {
			for _, h := range g.Hooks {
				out[ev] = append(out[ev], h.Command)
			}
		}
	}
	return out
}

func TestHooksInstallDeclined(t *testing.T) {
	for name, in := range map[string]string{"no": "n\n", "enter": "\n", "end of input": "", "other": "sure\n"} {
		t.Run(name, func(t *testing.T) {
			file := settingsHome(t, userSettings)
			code, out, errOut := runHooks(t, in, "install")
			if code != exitOK || errOut != "" {
				t.Errorf("exit %d, stderr %q", code, errOut)
			}
			for _, want := range []string{
				"Focus adds its hooks to " + file,
				"Your own hooks and every other setting keep their values",
				"Add Focus's hooks to Claude Code? [y/N]",
				"Blocked may show late or not at all",
			} {
				if !strings.Contains(out, want) {
					t.Errorf("stdout lacks %q:\n%s", want, out)
				}
			}
			if got := readFile(t, file); got != userSettings {
				t.Errorf("a decline changed the file:\n%s", got)
			}
			if exists(file + ".focus-backup") {
				t.Error("a decline saved a backup")
			}
		})
	}
}

func TestHooksInstallDeclinedNewFile(t *testing.T) {
	file := settingsHome(t, "")
	code, out, _ := runHooks(t, "n\n", "install")
	if code != exitOK || !strings.Contains(out, "Blocked may show late or not at all") {
		t.Errorf("exit %d, stdout %q", code, out)
	}
	if exists(file) || exists(filepath.Dir(file)) {
		t.Error("a decline made the settings file or its folder")
	}
}

func TestHooksInstallAccepted(t *testing.T) {
	for name, tc := range map[string]struct {
		in   string
		args []string
	}{
		"y":     {"y\n", []string{"install"}},
		"YES":   {"YES\n", []string{"install"}},
		"--yes": {"", []string{"install", "--yes"}},
		"-y":    {"", []string{"install", "-y"}},
	} {
		t.Run(name, func(t *testing.T) {
			file := settingsHome(t, userSettings)
			code, out, errOut := runHooks(t, tc.in, tc.args...)
			if code != exitOK || errOut != "" {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			asked := strings.Contains(out, "[y/N]")
			if asked == (tc.in == "") {
				t.Errorf("asked = %v:\n%s", asked, out)
			}
			for _, want := range []string{
				"Saved the file as it was to " + file + ".focus-backup",
				"Added Focus's hooks to " + file,
			} {
				if !strings.Contains(out, want) {
					t.Errorf("stdout lacks %q:\n%s", want, out)
				}
			}
			if got := readFile(t, file+".focus-backup"); got != userSettings {
				t.Errorf("backup = %s, want the file as it was", got)
			}

			cmds := hookCommands(t, readFile(t, file))
			focus := claude.HookCommand(testFocusBin)
			for _, ev := range claude.HookEvents {
				n := 0
				for _, c := range cmds[ev] {
					if c == focus {
						n++
					}
				}
				if n != 1 {
					t.Errorf("%s has %d of Focus's hooks, want 1: %q", ev, n, cmds[ev])
				}
			}
			// The developer's own hooks for the same events stay.
			if !contains(cmds["PreToolUse"], "~/.claude/hooks/block-rm.sh") || !contains(cmds["Stop"], "say done") {
				t.Errorf("the developer's own hooks went: %q", cmds)
			}
			var s map[string]any
			if err := json.Unmarshal([]byte(readFile(t, file)), &s); err != nil || s["model"] != "opus" {
				t.Errorf("other settings changed: %v, %v", s["model"], err)
			}
		})
	}
}

func contains(ss []string, s string) bool {
	for _, x := range ss {
		if x == s {
			return true
		}
	}
	return false
}

func TestHooksInstallNewFileHasNoBackup(t *testing.T) {
	file := settingsHome(t, "")
	code, out, errOut := runHooks(t, "", "install", "--yes")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if !exists(file) || exists(file+".focus-backup") || strings.Contains(out, "Saved the file") {
		t.Errorf("want a new file and no backup:\n%s", out)
	}
	if !strings.Contains(out, "The file is new or empty") {
		t.Errorf("stdout = %q", out)
	}
}

func TestHooksInstallTwiceChangesNothing(t *testing.T) {
	file := settingsHome(t, userSettings)
	if code, _, errOut := runHooks(t, "", "install", "--yes"); code != exitOK {
		t.Fatalf("first install: exit %d, %s", code, errOut)
	}
	installed := readFile(t, file)
	backup := readFile(t, file+".focus-backup")
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}

	code, out, errOut := runHooks(t, "y\n", "install")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	if want := "Focus's hooks are already in " + file + ". Nothing to change.\n\n" + codexSkipped + "\n"; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if readFile(t, file) != installed || readFile(t, file+".focus-backup") != backup {
		t.Error("a second install changed the file or its backup")
	}
	if again, err := os.Stat(file); err != nil || !again.ModTime().Equal(info.ModTime()) {
		t.Error("a second install rewrote the file")
	}
}

func TestHooksInstallMovedFocusUpdatesInPlace(t *testing.T) {
	file := settingsHome(t, userSettings)
	a, _, _ := testApp("")
	a.focusBin = func() (string, error) { return "/usr/local/bin/focus", nil }
	a.runCmd = agentsOnPath(t, "claude")
	if code := a.run([]string{"hooks", "install", "--yes"}); code != exitOK {
		t.Fatal("first install failed")
	}
	code, out, _ := runHooks(t, "", "install", "--yes")
	if code != exitOK || !strings.Contains(out, "update Focus's hook to run "+claude.HookCommand(testFocusBin)) {
		t.Errorf("exit %d, stdout:\n%s", code, out)
	}
	cmds := hookCommands(t, readFile(t, file))
	if contains(cmds["Stop"], claude.HookCommand("/usr/local/bin/focus")) || !contains(cmds["Stop"], claude.HookCommand(testFocusBin)) {
		t.Errorf("Stop hooks = %q", cmds["Stop"])
	}
}

func TestHooksInvalidJSONNeverOverwritten(t *testing.T) {
	const broken = `{"hooks": {"Stop": [` + "\n"
	for _, verb := range []string{"install", "remove"} {
		t.Run(verb, func(t *testing.T) {
			file := settingsHome(t, broken)
			code, out, errOut := runHooks(t, "y\n", verb, "--yes")
			if code != exitError {
				t.Errorf("exit %d, want %d", code, exitError)
			}
			if strings.Contains(out, file) {
				t.Errorf("stdout = %q, want nothing about %s", out, file)
			}
			for _, want := range []string{file, "not valid JSON", "Focus left " + file + " as it is", "focus hooks " + verb} {
				if !strings.Contains(errOut, want) {
					t.Errorf("stderr lacks %q: %s", want, errOut)
				}
			}
			if readFile(t, file) != broken || exists(file+".focus-backup") {
				t.Error("the broken file was overwritten or backed up")
			}
		})
	}
}

func TestHooksRemoveOnlyFocus(t *testing.T) {
	file := settingsHome(t, userSettings)
	if code, _, errOut := runHooks(t, "", "install", "--yes"); code != exitOK {
		t.Fatalf("install: %s", errOut)
	}
	installed := readFile(t, file)

	code, out, errOut := runHooks(t, "y\n", "remove")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	for _, want := range []string{
		"Focus removes its hooks from " + file,
		"  - Stop: remove Focus's hook",
		"Remove Focus's hooks from Claude Code? [y/N]",
		"Saved the file as it was to " + file + ".focus-backup",
		"Removed Focus's hooks from " + file,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("stdout lacks %q:\n%s", want, out)
		}
	}
	if readFile(t, file+".focus-backup") != installed {
		t.Error("the backup is not the file as it was before the remove")
	}
	cmds := hookCommands(t, readFile(t, file))
	want := map[string][]string{"PreToolUse": {"~/.claude/hooks/block-rm.sh"}, "Stop": {"say done"}}
	if len(cmds) != len(want) || !contains(cmds["PreToolUse"], want["PreToolUse"][0]) || len(cmds["PreToolUse"]) != 1 ||
		!contains(cmds["Stop"], want["Stop"][0]) || len(cmds["Stop"]) != 1 {
		t.Errorf("hooks after remove = %q, want only the developer's %q", cmds, want)
	}
}

func TestHooksRemoveNone(t *testing.T) {
	file := settingsHome(t, userSettings)
	code, out, errOut := runHooks(t, "y\n", "remove")
	if code != exitOK || errOut != "" {
		t.Fatalf("exit %d, stderr %q", code, errOut)
	}
	const none = " has none of Focus's hooks. Nothing to change.\n"
	if want := file + none + "\n" + codex.HooksFile() + none; out != want {
		t.Errorf("stdout = %q, want %q", out, want)
	}
	if readFile(t, file) != userSettings || exists(file+".focus-backup") {
		t.Error("remove with nothing to remove changed the file")
	}

	// No settings file at all.
	file = settingsHome(t, "")
	code, out, _ = runHooks(t, "", "remove")
	if code != exitOK || !strings.Contains(out, "has none of Focus's hooks") || exists(file) {
		t.Errorf("exit %d, stdout %q, file made: %v", code, out, exists(file))
	}
}

func TestHooksRemoveDeclined(t *testing.T) {
	file := settingsHome(t, "")
	if code, _, _ := runHooks(t, "", "install", "--yes"); code != exitOK {
		t.Fatal("install failed")
	}
	installed := readFile(t, file)
	code, out, _ := runHooks(t, "n\n", "remove")
	if code != exitOK || !strings.Contains(out, "Focus's hooks stay in Claude Code. Run focus hooks remove when you want them out.\n") {
		t.Errorf("exit %d, stdout:\n%s", code, out)
	}
	if readFile(t, file) != installed || exists(file+".focus-backup") {
		t.Error("a declined remove changed the file")
	}
}

func TestHooksRemoveWithoutOwnPath(t *testing.T) {
	file := settingsHome(t, "")
	if code, _, _ := runHooks(t, "", "install", "--yes"); code != exitOK {
		t.Fatal("install failed")
	}
	a, stdout, _ := testApp("")
	a.focusBin = func() (string, error) { return "", os.ErrNotExist }
	if code := a.run([]string{"hooks", "remove", "--yes"}); code != exitOK {
		t.Fatalf("exit %d:\n%s", code, stdout)
	}
	if got := hookCommands(t, readFile(t, file)); len(got) != 0 {
		t.Errorf("hooks left: %q", got)
	}
}

func TestHooksInstallWithoutOwnPath(t *testing.T) {
	file := settingsHome(t, "")
	a, stdout, stderr := testApp("")
	a.focusBin = func() (string, error) { return "", os.ErrNotExist }
	if code := a.run([]string{"hooks", "install", "--yes"}); code != exitError {
		t.Errorf("exit %d, want %d", code, exitError)
	}
	if !strings.Contains(stderr.String(), "can't tell where this focus binary is") || stdout.Len() != 0 || exists(file) {
		t.Errorf("stdout %q, stderr %q", stdout, stderr)
	}
}

func TestHooksUsage(t *testing.T) {
	settingsHome(t, "")
	for _, args := range [][]string{nil, {"add"}, {"install", "--force"}, {"remove", "--yes", "now"}} {
		code, out, errOut := runHooks(t, "", args...)
		if code != exitUsage || out != "" || errOut != hooksUsage+"\n" {
			t.Errorf("focus hooks %q = %d, %q, %q", args, code, out, errOut)
		}
	}
}

// The real binary finds its own path, and installs hooks that run it.
func TestHooksInstallBinary(t *testing.T) {
	file := settingsHome(t, "")
	// Stubs of both agents, so the test doesn't depend on what this Mac has.
	bin := t.TempDir()
	for _, name := range []string{"claude", "codex"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\necho 1.0.0\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// It inherits HOME and CODEX_HOME from settingsHome.
	cmd := exec.Command(focusBin, "hooks", "install", "--yes")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("focus hooks install: %v\n%s", err, out)
	}
	if !bytes.Contains([]byte(readFile(t, file)), []byte(claude.HookCommand(focusBin))) {
		t.Errorf("settings don't run %s:\n%s", focusBin, readFile(t, file))
	}
	if got := readFile(t, codexHooks(t, "")); !strings.Contains(got, codex.HookCommand(focusBin)) {
		t.Errorf("Codex's hooks don't run %s:\n%s", focusBin, got)
	}
}

var bothAgents = []string{"claude", "codex"}

// wantHooks checks that every one of events runs command once in file, or
// that none does when installed is false.
func wantHooks(t *testing.T, file string, events []string, command string, installed bool) {
	t.Helper()
	cmds := map[string][]string{}
	if exists(file) {
		cmds = hookCommands(t, readFile(t, file))
	}
	for _, ev := range events {
		n := 0
		for _, c := range cmds[ev] {
			if c == command {
				n++
			}
		}
		if want := map[bool]int{true: 1}[installed]; n != want {
			t.Errorf("%s: %s has %d of Focus's hooks, want %d", file, ev, n, want)
		}
	}
}

// Each agent's change is shown, asked for and applied by itself, and only
// what the developer accepts is written.
func TestHooksInstallBothAgents(t *testing.T) {
	for name, tc := range map[string]struct {
		in            string
		args          []string
		claude, codex bool
	}{
		"both":        {"y\ny\n", []string{"install"}, true, true},
		"Claude only": {"y\nn\n", []string{"install"}, true, false},
		"Codex only":  {"n\ny\n", []string{"install"}, false, true},
		"neither":     {"n\nn\n", []string{"install"}, false, false},
		"one answer":  {"y\n", []string{"install"}, true, false},
		"--yes":       {"", []string{"install", "--yes"}, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			settings := settingsHome(t, userSettings)
			hooks := codexHooks(t, userCodexHooks)
			code, out, errOut := runHooksWith(t, bothAgents, tc.in, tc.args...)
			if code != exitOK || errOut != "" {
				t.Fatalf("exit %d, stderr %q", code, errOut)
			}
			wantHooks(t, settings, claude.HookEvents, claude.HookCommand(testFocusBin), tc.claude)
			wantHooks(t, hooks, codex.HookEvents, codex.HookCommand(testFocusBin), tc.codex)
			if !contains(hookCommands(t, readFile(t, hooks))["Stop"], "say codex done") {
				t.Error("the developer's own Codex hook went")
			}

			// Claude Code's change comes first.
			if c, x := strings.Index(out, "Focus adds its hooks to "+settings), strings.Index(out, "Focus adds its hooks to "+hooks); c < 0 || x < c {
				t.Errorf("want Claude Code's change, then Codex's:\n%s", out)
			}
			if asked := strings.Contains(out, "Add Focus's hooks to Codex? [y/N]"); asked != (tc.in != "") {
				t.Errorf("asked about Codex = %v:\n%s", asked, out)
			}
			for _, f := range []struct {
				label, file, was string
				yes              bool
			}{{"Claude Code", settings, userSettings, tc.claude}, {"Codex", hooks, userCodexHooks, tc.codex}} {
				backup := f.file + ".focus-backup"
				declined := strings.Contains(out, "Focus's hooks were not added to "+f.label+".")
				if declined == f.yes || exists(backup) != f.yes {
					t.Errorf("%s: accepted %v, but declined shown %v and backup made %v:\n%s", f.label, f.yes, declined, exists(backup), out)
				}
				if f.yes && readFile(t, backup) != f.was {
					t.Errorf("%s's backup is not the file as it was", f.label)
				}
				if !f.yes && readFile(t, f.file) != f.was {
					t.Errorf("a decline changed %s", f.file)
				}
			}
			if got := strings.Contains(out, trustMessage); got != tc.codex {
				t.Errorf("trust message shown = %v, want %v:\n%s", got, tc.codex, out)
			}
		})
	}
}

func TestHooksInstallBothTwiceChangesNothing(t *testing.T) {
	settings := settingsHome(t, userSettings)
	hooks := codexHooks(t, userCodexHooks)
	if code, _, errOut := runHooksWith(t, bothAgents, "", "install", "--yes"); code != exitOK {
		t.Fatalf("first install: %s", errOut)
	}
	before := readFile(t, settings) + readFile(t, hooks)
	code, out, errOut := runHooksWith(t, bothAgents, "", "install", "--yes")
	want := "Focus's hooks are already in " + settings + ". Nothing to change.\n\n" +
		"Focus's hooks are already in " + hooks + ". Nothing to change.\n"
	if code != exitOK || errOut != "" || out != want {
		t.Errorf("exit %d, stderr %q, stdout %q, want %q", code, errOut, out, want)
	}
	if readFile(t, settings)+readFile(t, hooks) != before {
		t.Error("a second install changed a file")
	}
}

func TestHooksInstallAgentNotInstalled(t *testing.T) {
	t.Run("Codex", func(t *testing.T) {
		settings := settingsHome(t, "")
		code, out, errOut := runHooksWith(t, []string{"claude"}, "", "install", "--yes")
		if code != exitOK || errOut != "" || !strings.Contains(out, codexSkipped) || strings.Contains(out, trustMessage) {
			t.Errorf("exit %d, stderr %q, stdout:\n%s", code, errOut, out)
		}
		if !exists(settings) || exists(filepath.Dir(codex.HooksFile())) {
			t.Error("want Claude Code's settings written, and nothing for Codex")
		}
	})
	t.Run("Claude Code", func(t *testing.T) {
		settings := settingsHome(t, "")
		code, out, _ := runHooksWith(t, []string{"codex"}, "y\n", "install")
		if code != exitOK || !strings.Contains(out, "Claude Code isn't installed, so Focus skipped its hooks.") || !strings.Contains(out, trustMessage) {
			t.Errorf("exit %d, stdout:\n%s", code, out)
		}
		if exists(settings) || !exists(codex.HooksFile()) {
			t.Error("want Codex's hooks written, and nothing for Claude Code")
		}
	})
}

// One agent's broken file doesn't keep the other from its hooks.
func TestHooksInstallOneFileBroken(t *testing.T) {
	const broken = "{"
	settings := settingsHome(t, broken)
	code, _, errOut := runHooksWith(t, bothAgents, "", "install", "--yes")
	if code != exitError || !strings.Contains(errOut, "Focus left "+settings+" as it is") {
		t.Errorf("exit %d, stderr %q", code, errOut)
	}
	if readFile(t, settings) != broken {
		t.Error("the broken file was overwritten")
	}
	wantHooks(t, codex.HooksFile(), codex.HookEvents, codex.HookCommand(testFocusBin), true)
}

// Remove takes out only Focus's entries, from both files, and also from an
// agent's that has since been uninstalled.
func TestHooksRemoveBothAgents(t *testing.T) {
	settings := settingsHome(t, userSettings)
	hooks := codexHooks(t, userCodexHooks)
	if code, _, errOut := runHooksWith(t, bothAgents, "", "install", "--yes"); code != exitOK {
		t.Fatalf("install: %s", errOut)
	}
	installed := readFile(t, hooks)

	code, out, errOut := runHooksWith(t, nil, "n\ny\n", "remove")
	if code != exitOK || errOut != "" || !strings.Contains(out, "Remove Focus's hooks from Codex? [y/N]") ||
		!strings.Contains(out, "Removed Focus's hooks from "+hooks+".") || strings.Contains(out, trustMessage) {
		t.Fatalf("exit %d, stderr %q, stdout:\n%s", code, errOut, out)
	}
	wantHooks(t, settings, claude.HookEvents, claude.HookCommand(testFocusBin), true)
	if readFile(t, hooks+".focus-backup") != installed {
		t.Error("the backup is not Codex's file as it was before the remove")
	}
	if got := hookCommands(t, readFile(t, hooks)); len(got) != 1 || len(got["Stop"]) != 1 || got["Stop"][0] != "say codex done" {
		t.Errorf("Codex's hooks after remove = %q, want only the developer's", got)
	}

	if code, _, errOut := runHooksWith(t, nil, "", "remove", "--yes"); code != exitOK {
		t.Fatalf("remove --yes: %s", errOut)
	}
	got := hookCommands(t, readFile(t, settings))
	if len(got) != 2 || !contains(got["PreToolUse"], "~/.claude/hooks/block-rm.sh") || !contains(got["Stop"], "say done") {
		t.Errorf("Claude Code's hooks after remove = %q, want only the developer's", got)
	}
}
