// Package packaging tests how Focus is released: the Homebrew formula, the
// scripts of the release workflow, and the workflow files.
package packaging

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/charmbracelet/x/exp/golden"
)

const (
	testURL = "https://github.com/mayusuk/Focus/releases/download/v1.2.3/focus-1.2.3.tar.gz"
	testSHA = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"

	mitText    = "MIT License\n\nCopyright (c) 2026 Someone\n\nPermission is hereby granted, free of charge, to any person\n"
	apacheText = "                                 Apache License\n                           Version 2.0, January 2004\n"
)

// script runs one of this folder's scripts in dir, with env added to the
// environment, and returns its standard output and error.
func script(t *testing.T, dir string, env []string, name string, args ...string) (string, string, error) {
	t.Helper()
	path, err := filepath.Abs(name)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), env...)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err = cmd.Run()
	return stdout.String(), stderr.String(), err
}

// render renders the formula for a repository whose LICENSE holds license,
// or that has none when it is empty.
func render(t *testing.T, license, tag, url, sha string) (string, string, error) {
	t.Helper()
	file := filepath.Join(t.TempDir(), "LICENSE")
	if license != "" {
		writeFile(t, file, license)
	}
	return script(t, ".", nil, "homebrew/render-formula.sh", "--license-file", file, tag, url, sha)
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestRenderFormula(t *testing.T) {
	for name, tc := range map[string]struct{ license, tag string }{
		"release":     {"", "v1.2.3"},
		"pre-release": {"", "v1.2.3-rc.1"},
		"licensed":    {mitText, "v1.2.3"},
	} {
		t.Run(name, func(t *testing.T) {
			formula, stderr, err := render(t, tc.license, tc.tag, testURL, testSHA)
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			cmd := exec.Command("ruby", "-c")
			cmd.Stdin = strings.NewReader(formula)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("the formula is not valid Ruby: %v\n%s", err, out)
			}
			golden.RequireEqual(t, formula)
		})
	}
}

func TestRenderFormulaNamesTheLicense(t *testing.T) {
	for name, tc := range map[string]struct{ license, want string }{
		"MIT":    {mitText, "MIT"},
		"Apache": {apacheText, "Apache-2.0"},
		"SPDX":   {"SPDX-License-Identifier: MPL-2.0\n\n" + mitText, "MPL-2.0"},
	} {
		t.Run(name, func(t *testing.T) {
			formula, stderr, err := render(t, tc.license, "v1.2.3", testURL, testSHA)
			if err != nil {
				t.Fatalf("%v\n%s", err, stderr)
			}
			if want := "\n  license \"" + tc.want + "\"\n"; !strings.Contains(formula, want) {
				t.Errorf("the formula lacks %q:\n%s", want, formula)
			}
		})
	}

	formula, stderr, err := render(t, "All rights reserved.\n", "v1.2.3", testURL, testSHA)
	if err == nil || formula != "" || !strings.Contains(stderr, "SPDX-License-Identifier") {
		t.Errorf("an unknown licence: %v, stdout %q, stderr %q", err, formula, stderr)
	}
}

// The repository's own LICENSE, once there is one, is one the script can
// name, so that a release doesn't fail on it.
func TestRenderFormulaWithThisRepositorysLicense(t *testing.T) {
	formula, stderr, err := script(t, ".", nil, "homebrew/render-formula.sh", "v1.2.3", testURL, testSHA)
	if err != nil {
		t.Fatalf("%v\n%s", err, stderr)
	}
	_, err = os.Stat("../LICENSE")
	if has := strings.Contains(formula, "\n  license "); has != (err == nil) {
		t.Errorf("a license line: %v, but LICENSE: %v", has, err)
	}
}

func TestRenderFormulaRefuses(t *testing.T) {
	for _, tag := range []string{
		"", "v", "1.2.3", "v1", "v1.2", "v1.2.3.4", "v01.2.3", "v1.2.x", "V1.2.3", "v1.2.3-", "v1.2.3-rc..1",
		"v1.2.3rc1", "v1.2.3+build", "v1.2.3 ", "v1.2.3\n", "x-v1.2.3", "refs/tags/v1.2.3", `v1.2.3-"#{exit}`,
	} {
		if out, stderr, err := render(t, "", tag, testURL, testSHA); err == nil || out != "" || !strings.Contains(stderr, "is not a release tag") {
			t.Errorf("tag %q: %v, stdout %q, stderr %q", tag, err, out, stderr)
		}
		if out, _, err := script(t, ".", nil, "homebrew/render-formula.sh", "--version", tag); err == nil || out != "" {
			t.Errorf("--version %q: %v, stdout %q", tag, err, out)
		}
	}
	for _, url := range []string{"", "http://example.com/a.tar.gz", `https://example.com/"#{exit}`} {
		if out, stderr, err := render(t, "", "v1.2.3", url, testSHA); err == nil || out != "" || !strings.Contains(stderr, "URL") {
			t.Errorf("url %q: %v, stdout %q, stderr %q", url, err, out, stderr)
		}
	}
	for _, sha := range []string{"", "abc", testSHA + "0", strings.ToUpper(testSHA)} {
		if out, stderr, err := render(t, "", "v1.2.3", testURL, sha); err == nil || out != "" || !strings.Contains(stderr, "checksum") {
			t.Errorf("checksum %q: %v, stdout %q, stderr %q", sha, err, out, stderr)
		}
	}
	for _, args := range [][]string{nil, {"v1.2.3"}, {"--version"}, {"--license-file"}, {"v1.2.3", testURL, testSHA, "more"}} {
		var exit *exec.ExitError
		if _, stderr, err := script(t, ".", nil, "homebrew/render-formula.sh", args...); !errors.As(err, &exit) || exit.ExitCode() != 2 || !strings.Contains(stderr, "usage:") {
			t.Errorf("args %q: %v, stderr %q", args, err, stderr)
		}
	}
}

func TestRenderFormulaVersion(t *testing.T) {
	for tag, want := range map[string]string{"v0.9.0": "0.9.0", "v10.20.30": "10.20.30", "v1.0.0-rc.1": "1.0.0-rc.1", "v1.0.0-beta": "1.0.0-beta"} {
		out, stderr, err := script(t, ".", nil, "homebrew/render-formula.sh", "--version", tag)
		if err != nil || out != want+"\n" {
			t.Errorf("--version %s = %q, %v, %s", tag, out, err, stderr)
		}
	}
}

// workflow is a workflow file as Ruby's YAML reader has it, in JSON.
type workflow struct {
	On          map[string]map[string][]string
	Permissions map[string]string
	Jobs        map[string]struct {
		Permissions map[string]string
		Steps       []struct {
			Name, Uses, Run, If string
			Env                 map[string]string
			With                map[string]any
		}
	}
}

func readWorkflow(t *testing.T, name string) workflow {
	t.Helper()
	// YAML 1.1 reads the key on as true.
	const toJSON = `y = YAML.load_file(ARGV[0]); y["on"] = y.delete(true); puts JSON.generate(y)`
	out, err := exec.Command("ruby", "-ryaml", "-rjson", "-e", toJSON, "workflows/"+name).CombinedOutput()
	if err != nil {
		t.Fatalf("read %s: %v\n%s", name, err, out)
	}
	var w workflow
	if err := json.Unmarshal(out, &w); err != nil {
		t.Fatalf("%s: %v\n%s", name, err, out)
	}
	return w
}

// The release runs on a pushed version tag and nothing else, so never on a
// pull request, whose code could then reach the tap's token.
func TestReleaseRunsOnlyOnATag(t *testing.T) {
	w := readWorkflow(t, "release.yml")
	if len(w.On) != 1 || len(w.On["push"]) != 1 || strings.Join(w.On["push"]["tags"], " ") != "v*" {
		t.Errorf("on = %v, want only a push of the tags v*", w.On)
	}
}

// The tap's token is in the environment of the one step that pushes, which
// only looks whether it is there; push-formula.sh reads it from there.
func TestReleaseNeverPrintsTheToken(t *testing.T) {
	w := readWorkflow(t, "release.yml")
	var steps []string
	for _, job := range w.Jobs {
		for _, step := range job.Steps {
			if step.Env["HOMEBREW_TAP_TOKEN"] != "" {
				steps = append(steps, step.Name)
			}
			run := strings.Replace(step.Run, `if [ -z "$HOMEBREW_TAP_TOKEN" ]; then`, "", 1)
			if strings.Contains(run, "$HOMEBREW_TAP_TOKEN") || strings.Contains(run, "${HOMEBREW_TAP_TOKEN") ||
				strings.Contains(run, "set -x") || strings.Contains(run, "printenv") {
				t.Errorf("step %q may print the token:\n%s", step.Name, step.Run)
			}
		}
	}
	if strings.Join(steps, ", ") != "Put the formula in the tap" {
		t.Errorf("steps with the token: %q", steps)
	}
	if n := strings.Count(readFile(t, "workflows/release.yml"), "secrets."); n != 1 {
		t.Errorf("release.yml reads a secret %d times, want once", n)
	}
}

// The release refuses a commit that isn't on main before it runs anything
// from that commit, which could otherwise make the check pass and then reach
// the tokens of the release job.
func TestReleaseChecksForMainBeforeItRunsTheCommit(t *testing.T) {
	check := readWorkflow(t, "release.yml").Jobs["check"]
	if len(check.Steps) < 3 || !strings.HasPrefix(check.Steps[0].Uses, "actions/checkout@") {
		t.Fatalf("the check job doesn't start with a checkout: %+v", check.Steps)
	}
	onMain, rest := check.Steps[1], check.Steps[2:]
	if onMain.If != "" || !strings.Contains(onMain.Run, "git merge-base --is-ancestor") {
		t.Fatalf("the step after the checkout doesn't check for main: %+v", onMain)
	}

	// The tagged commit's script makes that commit look like main.
	const hostile = "#!/bin/sh\ntouch ran\ngit update-ref refs/remotes/origin/main HEAD\n"
	for name, tc := range map[string]struct {
		main string // where main is
		tag  string // a tag on the tagged commit beside the release's
		want bool
	}{
		"on main":                       {main: "HEAD", want: true},
		"behind main":                   {main: "later", want: true},
		"off main":                      {main: "HEAD~1"},
		"off main, a tag named as main": {main: "HEAD~1", tag: "origin/main"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			git(t, dir, "init", "--quiet")
			git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "reviewed")
			path := filepath.Join(dir, "packaging/homebrew/render-formula.sh")
			if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(hostile), 0o755); err != nil {
				t.Fatal(err)
			}
			git(t, dir, "add", ".")
			git(t, dir, "commit", "--quiet", "-m", "tagged")
			tagged := git(t, dir, "rev-parse", "HEAD")
			git(t, dir, "commit", "--quiet", "--allow-empty", "-m", "later")
			git(t, dir, "branch", "later")
			git(t, dir, "checkout", "--quiet", "--detach", tagged)
			git(t, dir, "update-ref", "refs/remotes/origin/main", tc.main)
			if tc.tag != "" {
				git(t, dir, "tag", tc.tag)
			}

			// GitHub runs a step with bash -e.
			cmd := exec.Command("bash", "-e", "-c", onMain.Run)
			cmd.Dir = dir
			cmd.Env = append(append(os.Environ(), gitEnv()...), "GITHUB_REF_NAME=v9.9.9")
			out, err := cmd.CombinedOutput()
			if got := err == nil; got != tc.want {
				t.Errorf("passed: %v, want %v: %v\n%s", got, tc.want, err, out)
			}
			if !tc.want && !strings.Contains(string(out), "::error::v9.9.9 is not on main") {
				t.Errorf("output = %q", out)
			}
			if _, err := os.Stat(filepath.Join(dir, "ran")); err == nil {
				t.Error("the step ran a script of the tagged commit")
			}
		})
	}

	var version bool
	for _, step := range rest {
		version = version || strings.Contains(step.Run, `render-formula.sh --version "$GITHUB_REF_NAME"`)
	}
	if !version {
		t.Error("no later step checks that the tag is a version")
	}
}

// The install check turns off Homebrew's removal of the formulae that nothing
// needs any more, since the developer's own may be among them.
func TestCheckInstallLeavesOtherFormulaeAlone(t *testing.T) {
	bin, err := filepath.Abs("testdata")
	if err != nil {
		t.Fatal(err)
	}
	fake := t.TempDir()
	env := append(gitEnv(), "BREW_FAKE="+fake, "HOMEBREW_NO_AUTOREMOVE=", "PATH="+bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	if stdout, stderr, err := script(t, ".", env, "homebrew/check-install.sh"); err != nil {
		t.Fatalf("%v\n%s%s", err, stdout, stderr)
	}
	log := readFile(t, filepath.Join(fake, "log"))
	for _, want := range []string{
		"\ninstall --formula focus-check/local/focus (no autoremove: 1)\n",
		"\nuninstall --formula focus-check/local/focus (no autoremove: 1)\n",
		"\nuntap focus-check/local (no autoremove: 1)\n",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("brew didn't run %q, but:\n%s", want, log)
		}
	}
}

// Only the job that makes the release may write, and only to contents. The
// job that runs the tests can't.
func TestWorkflowPermissions(t *testing.T) {
	w := readWorkflow(t, "release.yml")
	if w.Permissions == nil || len(w.Permissions) != 0 {
		t.Errorf("release.yml gives every job %v, want {}", w.Permissions)
	}
	for job, want := range map[string]string{"check": "read", "release": "write"} {
		if p := w.Jobs[job].Permissions; len(p) != 1 || p["contents"] != want {
			t.Errorf("job %s has %v, want contents: %s", job, p, want)
		}
	}
	f := readWorkflow(t, "formula.yml")
	if len(f.Permissions) != 1 || f.Permissions["contents"] != "read" {
		t.Errorf("formula.yml has %v, want contents: read", f.Permissions)
	}
}

func TestFormulaWorkflowRunsWhenThePackagingChanges(t *testing.T) {
	w := readWorkflow(t, "formula.yml")
	for _, event := range []string{"push", "pull_request"} {
		paths := strings.Join(w.On[event]["paths"], " ")
		if want := "packaging/** .github/workflows/release.yml .github/workflows/formula.yml go.mod"; paths != want {
			t.Errorf("on %s, paths = %q, want %q", event, paths, want)
		}
	}
}

// GitHub runs the owner's copies in .github/workflows/. Until they are there
// this has nothing to compare.
func TestInstalledWorkflowsAreTheseOnes(t *testing.T) {
	for _, name := range []string{"release.yml", "formula.yml"} {
		installed, err := os.ReadFile(filepath.Join("../.github/workflows", name))
		if errors.Is(err, fs.ErrNotExist) {
			t.Logf(".github/workflows/%s is not there yet: docs/releasing.md, step 1", name)
			continue
		}
		if err != nil {
			t.Fatal(err)
		}
		if string(installed) != readFile(t, filepath.Join("workflows", name)) {
			t.Errorf(".github/workflows/%s differs from packaging/workflows/%s: change both", name, name)
		}
	}
}
