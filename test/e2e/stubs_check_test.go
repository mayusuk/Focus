package e2e

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
)

// These tests check the stubs on their own, so a stub that misbehaves fails
// here, by name, rather than somewhere in a run of the TUI.

// gitEnv is an environment for git with home as HOME and no system or
// other global config.
func gitEnv(home string) []string {
	env := environWithout("HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_DIR",
		"GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_SSH_VARIANT")
	return append(env, "HOME="+home, "XDG_CONFIG_HOME="+filepath.Join(home, ".config"), "GIT_CONFIG_NOSYSTEM=1")
}

// environWithout is os.Environ without the named variables.
func environWithout(names ...string) []string {
	drop := map[string]bool{}
	for _, n := range names {
		drop[n] = true
	}
	var out []string
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if !drop[k] {
			out = append(out, kv)
		}
	}
	return out
}

// writeGitConfig writes the git config the suite's HOME holds: an author,
// and ssh as the stub at ssh, so remotes such as gh:acme/api.git are local.
func writeGitConfig(t *testing.T, home, ssh string) {
	t.Helper()
	conf := "[user]\n\tname = Focus Test\n\temail = test@example.com\n" +
		"[init]\n\tdefaultBranch = main\n" +
		"[core]\n\tsshCommand = " + ssh + "\n" +
		"[ssh]\n\tvariant = simple\n" +
		"[advice]\n\tdetachedHead = false\n"
	if err := os.WriteFile(filepath.Join(home, ".gitconfig"), []byte(conf), 0o644); err != nil {
		t.Fatal(err)
	}
}

// run runs a command in dir with env and returns its trimmed standard
// output.
func run(t *testing.T, env []string, dir, name string, args ...string) string {
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir, cmd.Env = dir, env
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s: %v\n%s%s", name, strings.Join(args, " "), err, out.Bytes(), errOut.Bytes())
	}
	return strings.TrimSpace(out.String())
}

func TestGHKey(t *testing.T) {
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"auth", "status", "--hostname", "github.com"}, "auth_status"},
		{[]string{"issue", "list", "--repo", "acme/api", "--state", "open", "--limit", "500", "--json", "number,title"}, "issue_list_acme_api"},
		{[]string{"issue", "view", "7", "--repo", "acme/api", "--json", "number,comments"}, "issue_view_7_acme_api"},
		{[]string{"pr", "list", "--repo", "acme/api", "--head", "pr-#7", "--state", "all", "--limit", "100", "--json", "number"}, "pr_list_acme_api_pr-_7"},
		{[]string{"pr", "diff", "31", "--repo", "acme/api", "--color", "never"}, "pr_diff_31_acme_api"},
		{[]string{"run", "view", "--job", "9002", "--log-failed", "--repo", "acme/api"}, "run_view_9002_acme_api"},
	} {
		if got := ghKey(c.args...); got != c.want {
			t.Errorf("ghKey(%q) = %q, want %q", c.args, got, c.want)
		}
	}
}

func TestGHStubReplays(t *testing.T) {
	root := t.TempDir()
	dir := filepath.Join(root, "gh")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	gh := filepath.Join(root, "gh-stub")
	writeExec(t, gh, ghStub(dir))
	write := func(name, content string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	stub := func(args ...string) (stdout, stderr string, code int) {
		t.Helper()
		cmd := exec.Command(gh, args...)
		cmd.Env = gitEnv(root)
		var o, e bytes.Buffer
		cmd.Stdout, cmd.Stderr = &o, &e
		err := cmd.Run()
		var exit *exec.ExitError
		switch {
		case errors.As(err, &exit):
			code = exit.ExitCode()
		case err != nil:
			t.Fatal(err)
		}
		return o.String(), e.String(), code
	}

	// Each call's key is computed as ghKey computes it.
	list := []string{"issue", "list", "--repo", "acme/api", "--state", "open", "--limit", "500", "--json", "number,title,body"}
	write(ghKey(list...)+".out", `[{"number":7}]`)
	if out, _, code := stub(list...); out != `[{"number":7}]` || code != 0 {
		t.Errorf("issue list: %q, exit %d", out, code)
	}

	// A recorded failure: stderr and the exit code.
	auth := []string{"auth", "status", "--hostname", "github.com"}
	write(ghKey(auth...)+".out", "")
	write(ghKey(auth...)+".err", "You are not logged into any GitHub hosts.\n")
	write(ghKey(auth...)+".exit", "1\n")
	if _, errOut, code := stub(auth...); !strings.Contains(errOut, "not logged") || code != 1 {
		t.Errorf("auth status: stderr %q, exit %d", errOut, code)
	}

	// Until the branch is pushed, there is no pull request.
	origin := filepath.Join(root, "origin.git")
	env := gitEnv(root)
	run(t, env, root, "git", "init", "--quiet", "--bare", "--initial-branch=main", origin)
	prList := []string{"pr", "list", "--repo", "acme/api", "--head", "pr-#7", "--state", "all", "--json", "number"}
	key := ghKey(prList...)
	write(key+".when", origin+" refs/heads/pr-#7\n")
	write(key+".else", "[]\n")
	write(key+".out", `[{"number":31}]`)
	if out, _, code := stub(prList...); out != "[]\n" || code != 0 {
		t.Errorf("pr list before the push: %q, exit %d", out, code)
	}
	work := filepath.Join(root, "work")
	run(t, env, root, "git", "clone", "--quiet", origin, work)
	run(t, env, work, "git", "-c", "user.name=T", "-c", "user.email=t@example.com", "commit", "--quiet", "--allow-empty", "-m", "first")
	run(t, env, work, "git", "push", "--quiet", "origin", "HEAD:refs/heads/pr-#7")
	if out, _, code := stub(prList...); out != `[{"number":31}]` || code != 0 {
		t.Errorf("pr list after the push: %q, exit %d", out, code)
	}

	// A call with no recording fails, and is logged.
	if _, errOut, code := stub("repo", "view", "acme/api"); code != 1 || !strings.Contains(errOut, "no recorded output") {
		t.Errorf("an unknown call: stderr %q, exit %d", errOut, code)
	}
	b, _ := os.ReadFile(filepath.Join(dir, "unknown.log"))
	if string(b) != "repo view acme/api\n" {
		t.Errorf("unknown.log = %q", b)
	}
	b, _ = os.ReadFile(filepath.Join(dir, "calls.log"))
	if n := strings.Count(string(b), "\n"); n != 5 {
		t.Errorf("calls.log has %d calls, want 5:\n%s", n, b)
	}
}

// TestSSHStubServesBareRemotes: with the suite's git config, a clone of
// gh:acme/demo.git is a clone of remotes/acme/demo.git; fetch, ls-remote
// and push reach it; and the origin's URL reads as GitHub's acme/demo.
func TestSSHStubServesBareRemotes(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(root, "home")
	remotes := filepath.Join(root, "remotes")
	for _, d := range []string{home, filepath.Join(remotes, "acme")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	ssh := filepath.Join(root, "ssh")
	writeExec(t, ssh, sshStub(remotes))
	writeGitConfig(t, home, ssh)
	env := gitEnv(home)

	run(t, env, root, "git", "init", "--quiet", "--bare", "--initial-branch=main", filepath.Join(remotes, "acme", "demo.git"))
	dev := filepath.Join(root, "dev")
	run(t, env, root, "git", "clone", "--quiet", "gh:acme/demo.git", dev)
	if err := os.WriteFile(filepath.Join(dev, "README.md"), []byte("# Demo\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	run(t, env, dev, "git", "checkout", "--quiet", "-b", "main")
	run(t, env, dev, "git", "add", ".")
	run(t, env, dev, "git", "commit", "--quiet", "-m", "first")
	run(t, env, dev, "git", "push", "--quiet", "origin", "main")
	run(t, env, dev, "git", "fetch", "--quiet", "--no-tags", "origin", "main")
	if out := run(t, env, dev, "git", "ls-remote", "--heads", "origin"); !strings.HasSuffix(out, "refs/heads/main") {
		t.Errorf("ls-remote = %q, want main", out)
	}
	url := run(t, env, dev, "git", "remote", "get-url", "origin")
	if r, err := config.ParseRemote(url); err != nil || r.String() != "acme/demo" {
		t.Errorf("origin %q reads as %v (%v), want acme/demo", url, r, err)
	}
	head := run(t, env, filepath.Join(remotes, "acme", "demo.git"), "git", "rev-parse", "refs/heads/main")
	if local := run(t, env, dev, "git", "rev-parse", "HEAD"); head != local {
		t.Errorf("the bare remote's main is %s, want the pushed %s", head, local)
	}
}

// TestClaudeStub: it answers the driver's checks, and otherwise runs the
// fake agent with the script for the worktree it starts in.
func TestClaudeStub(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(root, "fakeagent")
	writeExec(t, fake, "#!/bin/sh\necho \"$FAKEAGENT_SCRIPT $*\"\n")
	worktrees, scripts := filepath.Join(root, "worktrees"), filepath.Join(root, "scripts")
	wt := filepath.Join(worktrees, "shop", "api", "pr-7")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	claude := filepath.Join(root, "claude")
	writeExec(t, claude, claudeStub(fake, worktrees, scripts))
	env := os.Environ()

	if out := run(t, env, root, claude, "--version"); out != "2.1.999 (Claude Code)" {
		t.Errorf("claude --version = %q", out)
	}
	if out := run(t, env, root, claude, "auth", "status", "--json"); !strings.Contains(out, `"loggedIn": true`) {
		t.Errorf("claude auth status --json = %q", out)
	}
	want := filepath.Join(scripts, "shop", "api", "pr-7") + " --session-id abc -- Do it"
	if out := run(t, env, wt, claude, "--session-id", "abc", "--", "Do it"); out != want {
		t.Errorf("claude in the worktree ran %q, want %q", out, want)
	}
}
