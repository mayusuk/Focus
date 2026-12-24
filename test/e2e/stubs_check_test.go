package e2e

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/terminal"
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

	// A resume runs the script for resumed sessions once there is one.
	script := filepath.Join(scripts, "shop", "api", "pr-7")
	resume := []string{"--resume", "abc", "--", "Go on"}
	if out, want := run(t, env, wt, claude, resume...), script+" --resume abc -- Go on"; out != want {
		t.Errorf("a resume ran %q, want %q", out, want)
	}
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script+".resumed", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, want := run(t, env, wt, claude, resume...), script+".resumed --resume abc -- Go on"; out != want {
		t.Errorf("a resume with a script of its own ran %q, want %q", out, want)
	}
	if out := run(t, env, wt, claude, "--session-id", "abc", "--", "Do it"); out != want {
		t.Errorf("a launch beside it ran %q, want %q", out, want)
	}
}

// TestCodexStub: it runs the fake agent in Codex mode, with the script for
// the worktree it starts in, and passes the driver's checks on to it.
func TestCodexStub(t *testing.T) {
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	fake := filepath.Join(root, "fakeagent")
	writeExec(t, fake, "#!/bin/sh\necho \"$FAKEAGENT_SCRIPT $*\"\n")
	worktrees, scripts := filepath.Join(root, "worktrees"), filepath.Join(root, "scripts")
	wt := filepath.Join(worktrees, "shop", "web", "pr-3")
	if err := os.MkdirAll(wt, 0o755); err != nil {
		t.Fatal(err)
	}
	codex := filepath.Join(root, "codex")
	writeExec(t, codex, codexStub(fake, worktrees, scripts))

	want := filepath.Join(scripts, "shop", "web", "pr-3") + " --agent codex --model m -- Do it"
	if out := run(t, os.Environ(), wt, codex, "--model", "m", "--", "Do it"); out != want {
		t.Errorf("codex in the worktree ran %q, want %q", out, want)
	}
	if out := run(t, os.Environ(), root, codex, "login", "status"); !strings.HasSuffix(out, " --agent codex login status") {
		t.Errorf("codex login status ran %q, want it passed on", out)
	}

	// A resume runs the script for resumed sessions once there is one.
	script := filepath.Join(scripts, "shop", "web", "pr-3")
	resume := []string{"resume", "--", "abc", "Go on"}
	if out, want := run(t, os.Environ(), wt, codex, resume...), script+" --agent codex resume -- abc Go on"; out != want {
		t.Errorf("a resume ran %q, want %q", out, want)
	}
	if err := os.MkdirAll(filepath.Dir(script), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(script+".resumed", nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if out, want := run(t, os.Environ(), wt, codex, resume...), script+".resumed --agent codex resume -- abc Go on"; out != want {
		t.Errorf("a resume with a script of its own ran %q, want %q", out, want)
	}
	if out := run(t, os.Environ(), wt, codex, "--model", "m", "--", "Do it"); out != want {
		t.Errorf("a launch beside it ran %q, want %q", out, want)
	}
}

// TestOutsideScript: a session started outside Focus runs the script its
// environment names, wherever it starts.
func TestOutsideScript(t *testing.T) {
	root := t.TempDir()
	fake := filepath.Join(root, "fakeagent")
	writeExec(t, fake, "#!/bin/sh\necho \"$FAKEAGENT_SCRIPT $*\"\n")
	env := append(os.Environ(), outsideScriptEnv+"=/scripts/one of mine")
	for name, c := range map[string]struct{ stub, want string }{
		"claude": {claudeStub(fake, "/worktrees", "/scripts"), "/scripts/one of mine Tidy up"},
		"codex":  {codexStub(fake, "/worktrees", "/scripts"), "/scripts/one of mine --agent codex Tidy up"},
	} {
		path := filepath.Join(root, name)
		writeExec(t, path, c.stub)
		if out := run(t, env, root, path, "Tidy up"); out != c.want {
			t.Errorf("%s ran %q, want %q", name, out, c.want)
		}
	}
}

// TestLineEditorStub: it types its text under the line it is given, or at the
// end without one, changes nothing with -R, and notes each call and a file it
// couldn't write.
func TestLineEditorStub(t *testing.T) {
	const text = `typed: it's "\here" & there`
	root := t.TempDir()
	editor, log, file := filepath.Join(root, "vim"), filepath.Join(root, "it's a log"), filepath.Join(root, "a file")
	writeExec(t, editor, lineEditorStub(log, text))
	for _, c := range []struct {
		name string
		mode os.FileMode
		args []string
		want string
		log  string
	}{
		{"at a line", 0o644, []string{"+2", "--", file}, "one\ntwo\n" + text + "\nthree\n", "+2 -- " + file + "\n"},
		{"without a line", 0o644, []string{file}, "one\ntwo\nthree\n" + text + "\n", file + "\n"},
		{"read-only", 0o644, []string{"-R", "+2", "--", file}, "one\ntwo\nthree\n", "-R +2 -- " + file + "\n"},
		{"a file it can't write", 0o400, []string{file}, "one\ntwo\nthree\n", file + "\nrefused\n"},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.mode == 0o400 && os.Getuid() == 0 {
				t.Skip("root can write any file")
			}
			for _, f := range []string{file, log} {
				if err := os.RemoveAll(f); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(file, []byte("one\ntwo\nthree\n"), c.mode); err != nil {
				t.Fatal(err)
			}
			run(t, os.Environ(), root, editor, c.args...)
			for path, want := range map[string]string{file: c.want, log: c.log} {
				if b, err := os.ReadFile(path); err != nil || string(b) != want {
					t.Errorf("%s holds %q (%v), want %q", filepath.Base(path), b, err, want)
				}
			}
		})
	}
}

// newRecorder puts a recorder called name in a bin folder that is first on
// PATH, before the system's, and returns it with that folder.
func newRecorder(t *testing.T, name string) (recorder, string) {
	t.Helper()
	root := t.TempDir()
	r := recorder{dir: filepath.Join(root, "it's calls"), name: name}
	bin := filepath.Join(root, "bin")
	for _, d := range []string{r.dir, bin} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	writeExec(t, filepath.Join(bin, name), r.script())
	t.Setenv("PATH", bin+":/usr/bin:/bin")
	return r, bin
}

// TestRecorderNotifications: a notification reads back from the stub as
// internal/notify was asked to post it, whatever its text; calls made at once
// stay whole; and focus doctor's version check isn't one.
func TestRecorderNotifications(t *testing.T) {
	r, bin := newRecorder(t, "terminal-notifier")
	n := notify.System{Timeout: clickTimeout} // a busy machine starts processes slowly
	if got := r.notifications(t); len(got) != 0 {
		t.Errorf("before any call: %+v", got)
	}
	if err := n.Notify("g", "t", "m", ""); err == nil {
		t.Error("the stub posted with no answer set, want it to fail")
	}
	r.answers(t, "", "", 0)
	want := []notification{
		{group: "g", title: "t", message: "m"},
		{group: "focus-1", title: "shop · #7 Add the store", message: `-- "Use" 'WAL' $mode? \ 50%`, click: "env A='b c' focus open s1 >> log 2>&1"},
	}
	w := want[1]
	if err := n.Notify(w.group, w.title, w.message, w.click); err != nil {
		t.Fatal(err)
	}
	run(t, os.Environ(), "/", filepath.Join(bin, "terminal-notifier"), "-version")
	if got := r.notifications(t); !slices.Equal(got, want) {
		t.Errorf("recorded %+v\nwant     %+v", got, want)
	}

	var wg sync.WaitGroup
	const atOnce = 8
	for i := range atOnce {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := n.Notify("many", fmt.Sprint("title ", i), "message", "click"); err != nil {
				t.Error(err)
			}
		}()
	}
	wg.Wait()
	titles := map[string]bool{}
	for _, got := range r.notifications(t)[len(want):] {
		titles[got.title] = true
	}
	if len(titles) != atOnce {
		t.Errorf("%d calls made at once left the titles %v", atOnce, titles)
	}
}

// TestRecorderAnswersTheTerminal: the lsappinfo and osascript stubs answer
// internal/terminal as set, and the command it opens Focus with is the last
// argument of its osascript call.
func TestRecorderAnswersTheTerminal(t *testing.T) {
	apps, bin := newRecorder(t, "lsappinfo")
	scripts := recorder{dir: apps.dir, name: "osascript"}
	writeExec(t, filepath.Join(bin, "osascript"), scripts.script())
	mac := terminal.New(terminal.ConfigTerminal)
	mac.FrontTimeout = clickTimeout

	if _, err := mac.FrontApp(context.Background()); err == nil {
		t.Error("lsappinfo named an app with no answer set, want it to fail")
	}
	appInFront(t, apps, terminal.BundleTerminal, "Terminal")
	scripts.answers(t, "", "/dev/ttys009\n", 0)
	w := terminal.WindowRef{App: terminal.AppTerminal, TTY: "/dev/ttys009"}
	if got, err := mac.Front(context.Background(), w); got != terminal.InFront || err != nil {
		t.Errorf("Front = %v, %v, want in front", got, err)
	}
	appInFront(t, apps, "com.apple.finder", "Finder")
	if got, err := mac.Front(context.Background(), w); got != terminal.NotInFront || err != nil {
		t.Errorf("Front behind the Finder = %v, %v, want not in front", got, err)
	}

	if err := mac.OpenFocus([]string{"env", "FOCUS_HOME=/a b", "/bin/focus", "--open", "s1"}); err != nil {
		t.Fatal(err)
	}
	args := scripts.lastArgs(t)
	if want := "env 'FOCUS_HOME=/a b' /bin/focus --open s1"; len(args) == 0 || args[len(args)-1] != want {
		t.Errorf("osascript's last arguments = %q, want %q last", args, want)
	}
	scripts.answers(t, "", "", 1)
	if err := mac.OpenFocus([]string{"focus"}); err == nil {
		t.Error("OpenFocus worked with osascript set to fail")
	}
}

// TestRunClick: a click command runs in / with nothing of the test's
// environment but a PATH that finds the stubs first.
func TestRunClick(t *testing.T) {
	r, bin := newRecorder(t, "osascript")
	r.answers(t, "", "", 0)
	t.Setenv(config.HomeEnv, "/not/this/one")
	dir := t.TempDir()
	focus := filepath.Join(dir, "focus")
	writeExec(t, focus, "#!/bin/sh\necho \"$* in $(pwd), HOME=$HOME, FOCUS_HOME=$FOCUS_HOME\"\nosascript raise\n")
	click, err := notify.ClickCommand(dir, focus, "s1")
	if err != nil {
		t.Fatal(err)
	}
	runClick(t, bin, click)
	b, err := os.ReadFile(config.Paths{Dir: dir}.NotifyLog())
	if want := "open s1 in /, HOME=, FOCUS_HOME=" + dir + "\n"; err != nil || string(b) != want {
		t.Errorf("the click wrote %q (%v), want %q", b, err, want)
	}
	if got := r.lastArgs(t); !slices.Equal(got, []string{"raise"}) {
		t.Errorf("the osascript stub got %q, want the click's one call", got)
	}
}
