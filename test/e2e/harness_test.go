//go:build integration

package e2e

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/store"
)

// The suite's set-up: focus and test/fakeagent built once; for each test a
// world of its own, with HOME, CODEX_HOME and FOCUS_HOME in temporary
// folders, bare remotes and the developer's checkouts of them, recorded gh
// output, the projects' config and Focus's hooks in both agents' settings;
// and the real focus TUI on a pseudo-terminal, whose screen the test reads
// through an emulator (vt).

// Deadlines.
const (
	// waitDeadline bounds a wait for the screen to show something.
	waitDeadline = 30 * time.Second
	// stateDeadline is SC-002's: a state shows within 10 seconds.
	stateDeadline = 10 * time.Second
)

// The terminal Focus runs in, unless a test asks for another size.
const (
	termCols = 200
	termRows = 50
)

var (
	// buildDir holds the focus and fakeagent binaries.
	buildDir, focusBin, fakeagentBin string
	// suiteDir holds what outlives a test: the developers' checkouts, which
	// SC-006 checks after the whole suite, and the action log, which SC-004
	// reads.
	suiteDir  string
	actionLog string

	suiteMu sync.Mutex
	// checkouts are every test's developer checkouts, as they were before
	// Focus ran, for SC-006.
	checkouts []*checkout
)

func TestMain(m *testing.M) {
	os.Exit(runSuite(m))
}

func runSuite(m *testing.M) int {
	if _, err := exec.LookPath("tmux"); err != nil {
		fmt.Fprintln(os.Stderr, "tmux is not on PATH, and the end-to-end suite needs it: brew install tmux")
		return 1
	}
	dir, err := os.MkdirTemp("", "focus-e2e-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.RemoveAll(dir)
	if suiteDir, err = filepath.EvalSymlinks(dir); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	buildDir = filepath.Join(suiteDir, "bin")
	focusBin = filepath.Join(buildDir, "focus")
	fakeagentBin = filepath.Join(buildDir, "fakeagent")
	for out, pkg := range map[string]string{focusBin: "../../cmd/focus", fakeagentBin: "../fakeagent"} {
		if b, err := exec.Command("go", "build", "-o", out, pkg).CombinedOutput(); err != nil {
			fmt.Fprintf(os.Stderr, "go build %s: %v\n%s", pkg, err, b)
			return 1
		}
	}
	actionLog = filepath.Join(suiteDir, "actions.log")
	start := time.Now()
	code := m.Run()
	fmt.Printf("the end-to-end suite took %v\n", time.Since(start).Round(time.Second))
	return code
}

// projectSpec is one project of a world's config.
type projectSpec struct {
	name  string
	repos []repoSpec
	// workflow names the project's workflow, which the test writes with
	// world.workflow; empty for Focus's own.
	workflow string
}

// repoSpec is one repo: acme/<name> on GitHub, with its open tickets.
type repoSpec struct {
	name    string
	tickets []ticketSpec
}

// ticketSpec is one open issue. Once its branch pr-#<number> is pushed, the
// code host lists pull request pr for it, with one failed check, lint.
type ticketSpec struct {
	number int
	title  string
	// body is its description; empty for one made from the title.
	body string
	// author is the login that opened it; empty for ana, who isn't the
	// developer.
	author    string
	labels    []string
	assignees []string
	pr        int
}

// shop is the project most tests use: two repos, a ticket in each.
var shop = projectSpec{name: "shop", repos: []repoSpec{
	{name: "api", tickets: []ticketSpec{{number: 7, title: "Add the store", labels: []string{"backend"}, assignees: []string{"dev1"}, pr: 31}}},
	{name: "web", tickets: []ticketSpec{{number: 3, title: "Fix the login redirect", labels: []string{"bug"}, pr: 32}}},
}}

// checkout is a developer's own checkout of a repo, and what it held before
// Focus ran: its branch, git status and files (SC-006).
type checkout struct {
	test, path string
	env        []string
	before     snapshot
}

// snapshot is a checkout's branch and its commit, its git status, and the
// hash of each file's content by path.
type snapshot struct {
	branch, head, status string
	files                map[string]string
}

// changes says how after differs from s, one line for each difference.
func (s snapshot) changes(after snapshot) []string {
	var out []string
	for _, f := range []struct{ what, was, is string }{
		{"branch", s.branch, after.branch}, {"commit", s.head, after.head}, {"git status", s.status, after.status},
	} {
		if f.was != f.is {
			out = append(out, fmt.Sprintf("the %s was %q, is %q", f.what, f.was, f.is))
		}
	}
	for _, path := range slices.Sorted(maps.Keys(s.files)) {
		if is, ok := after.files[path]; !ok {
			out = append(out, path+" is gone")
		} else if is != s.files[path] {
			out = append(out, path+" has other content")
		}
	}
	for _, path := range slices.Sorted(maps.Keys(after.files)) {
		if _, ok := s.files[path]; !ok {
			out = append(out, path+" is new")
		}
	}
	return out
}

// own takes the checkout as it is now for how Focus must leave it, after the
// test's own agent or editor worked there. want is every change they made, as
// changes says it, where one that ends in "…" stands for any that starts so.
// Any other change fails the test.
func (c *checkout) own(t *testing.T, want ...string) {
	t.Helper()
	after := c.snapshot(t)
	got := c.before.changes(after)
	if !slices.EqualFunc(got, want, func(g, w string) bool {
		start, open := strings.CutSuffix(w, "…")
		return g == w || open && strings.HasPrefix(g, start)
	}) {
		t.Fatalf("%s changed:\n%s\nwant only what the test's own agent and editor did:\n%s",
			c.path, strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	c.before = after
}

// world is one test's machine.
type world struct {
	t         *testing.T
	root      string
	home      string // HOME
	codexHome string // CODEX_HOME
	focusHome string // FOCUS_HOME
	bin       string // the stubs, first on PATH
	ghDir     string // gh's recordings
	scripts   string // the fake agent's scripts, by worktree
	remotes   string // the bare remotes, as remotes/acme/<repo>.git
	editorLog string
	env       []string
	socket    string // Focus's tmux server
	// notifier, osascript and lsappinfo are the stubs that stand for the
	// Mac: they note each call and answer as the test sets them.
	notifier, osascript, lsappinfo recorder
	// repos are the developer's checkouts, by repo name.
	repos map[string]*checkout
	// tuis are the focus TUIs started, and outside the agents started outside
	// Focus, whose screens a failed test shows.
	tuis    []*focusTUI
	outside []*outsideAgent
}

// newWorld sets up a machine with the projects for the test.
func newWorld(t *testing.T, projects ...projectSpec) *world {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	w := &world{
		t:         t,
		root:      root,
		home:      filepath.Join(root, "home"),
		codexHome: filepath.Join(root, "codex"),
		focusHome: filepath.Join(root, "focus"),
		bin:       filepath.Join(root, "bin"),
		ghDir:     filepath.Join(root, "gh"),
		scripts:   filepath.Join(root, "scripts"),
		remotes:   filepath.Join(root, "remotes"),
		editorLog: filepath.Join(root, "editor.log"),
		repos:     map[string]*checkout{},
	}
	w.socket = tmux.SocketName(w.focusHome)
	calls := filepath.Join(root, "calls")
	w.notifier = recorder{dir: calls, name: "terminal-notifier"}
	w.osascript = recorder{dir: calls, name: "osascript"}
	w.lsappinfo = recorder{dir: calls, name: "lsappinfo"}
	for _, d := range []string{w.home, filepath.Join(w.home, ".config"), w.codexHome, w.focusHome, w.bin, w.ghDir, w.scripts,
		calls, filepath.Join(w.remotes, "acme")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	// Clean-up runs last first: the tmux server goes before the folders.
	t.Cleanup(func() {
		if t.Failed() {
			w.dump()
		}
		_, _ = w.tmux("kill-server")
		time.Sleep(300 * time.Millisecond) // let a last hook finish writing
	})

	w.env = append(environWithout("HOME", "XDG_CONFIG_HOME", "GIT_CONFIG_GLOBAL", "GIT_CONFIG_SYSTEM", "GIT_DIR",
		"GIT_WORK_TREE", "GIT_INDEX_FILE", "GIT_SSH", "GIT_SSH_COMMAND", "GIT_SSH_VARIANT", "TMUX", "TMUX_PANE",
		"CLAUDE_CONFIG_DIR", "CODEX_HOME", "FOCUS_HOME", "FOCUS_SESSION", "FOCUS_ACTION_LOG", "FAKEAGENT_SCRIPT",
		"FAKEAGENT_SETTINGS", "FAKEAGENT_FOCUS", outsideScriptEnv, "EDITOR", "VISUAL", "TERM", "LANG", "LC_ALL", "LC_CTYPE", "PATH",
		"GH_TOKEN", "GITHUB_TOKEN", "GH_HOST", "TERM_PROGRAM", "TERM_SESSION_ID", "ITERM_SESSION_ID", "__CFBundleIdentifier"),
		"HOME="+w.home,
		"CODEX_HOME="+w.codexHome,
		"XDG_CONFIG_HOME="+filepath.Join(w.home, ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"FOCUS_HOME="+w.focusHome,
		"FOCUS_ACTION_LOG="+actionLog,
		"PATH="+w.bin+string(os.PathListSeparator)+buildDir+string(os.PathListSeparator)+os.Getenv("PATH"),
		"EDITOR="+filepath.Join(w.bin, "editor"),
		// A developer's terminal: without a UTF-8 locale, tmux draws
		// characters that aren't ASCII as "_".
		"TERM=xterm-256color", "LANG=en_US.UTF-8", "LC_ALL=en_US.UTF-8",
		// It is Terminal.app, whose tabs Focus finds by their tty.
		"TERM_PROGRAM=Apple_Terminal", "__CFBundleIdentifier=com.apple.Terminal",
	)

	writeExec(t, filepath.Join(w.bin, "gh"), ghStub(w.ghDir))
	writeExec(t, filepath.Join(w.bin, "ssh"), sshStub(w.remotes))
	worktrees := filepath.Join(w.focusHome, "worktrees")
	writeExec(t, filepath.Join(w.bin, "claude"), claudeStub(fakeagentBin, worktrees, w.scripts))
	writeExec(t, filepath.Join(w.bin, "codex"), codexStub(fakeagentBin, worktrees, w.scripts))
	writeExec(t, filepath.Join(w.bin, "editor"), editorStub(w.editorLog))
	// terminal-notifier posts; osascript and lsappinfo fail until a test
	// sets their answers.
	for _, r := range []recorder{w.notifier, w.osascript, w.lsappinfo} {
		writeExec(t, filepath.Join(w.bin, r.name), r.script())
	}
	w.notifier.answers(t, "", "", 0)
	writeGitConfig(t, w.home, filepath.Join(w.bin, "ssh"))
	w.record(authStatus, "auth", "status", "--hostname", "github.com")

	created := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	var conf strings.Builder
	for _, p := range projects {
		var paths []string
		for _, r := range p.repos {
			paths = append(paths, fmt.Sprintf("{ path = %q }", w.addRepo(r, &created)))
		}
		fmt.Fprintf(&conf, "[[project]]\nname = %q\ntracker = { kind = \"github\" }\nrepos = [%s]\n", p.name, strings.Join(paths, ", "))
		if p.workflow != "" {
			fmt.Fprintf(&conf, "workflow = %q\n", p.workflow)
		}
		conf.WriteString("\n")
	}
	if err := os.WriteFile(filepath.Join(w.focusHome, "config.toml"), []byte(conf.String()), 0o644); err != nil {
		t.Fatal(err)
	}

	// Focus's hooks in both agents' settings, as the developer adds them.
	cmd := exec.Command(focusBin, "hooks", "install", "--yes")
	cmd.Env = w.env
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("focus hooks install --yes: %v\n%s", err, out)
	}
	return w
}

// workflow writes the workflow called name, which a project names in its
// projectSpec: settings are the lines between its "---" lines. Its prompt is
// the ticket's title.
func (w *world) workflow(name string, settings ...string) {
	w.t.Helper()
	dir := filepath.Join(w.focusHome, "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.writeFile(filepath.Join(dir, name+".md"), "---\n"+strings.Join(settings, "\n")+"\n---\nWork on {{ticket.title}}.\n")
}

// keymap writes the developer's keymap.toml, which Focus reads as it starts.
func (w *world) keymap(lines ...string) {
	w.t.Helper()
	w.writeFile(filepath.Join(w.focusHome, "keymap.toml"), strings.Join(lines, "\n")+"\n")
}

// login makes name the login gh uses, whose tickets a workflow may start.
func (w *world) login(name string) {
	w.t.Helper()
	w.record(name+"\n", "api", "user", "--jq", ".login")
}

// editor makes the program called name, such as vim, the developer's $EDITOR:
// one that types text on a new line under the line it opens a file at, saves
// and quits (lineEditorStub).
func (w *world) editor(name, text string) {
	w.t.Helper()
	path := filepath.Join(w.bin, name)
	writeExec(w.t, path, lineEditorStub(w.editorLog, text))
	w.env = append(w.env, "EDITOR="+path) // the last one counts
}

// addRepo makes repo's bare remote with a first commit on main, the
// developer's checkout of it, on a branch of their own with work not yet
// committed, and its gh recordings. It returns the checkout's path.
func (w *world) addRepo(r repoSpec, created *time.Time) string {
	t := w.t
	w.git(w.root, "init", "--quiet", "--bare", "--initial-branch=main", w.bare(r.name))

	// The checkout lives in the suite's folder, so SC-006 can check it once
	// every test has run.
	parent := filepath.Join(suiteDir, "checkouts", regexp.MustCompile(`[^A-Za-z0-9_-]`).ReplaceAllString(t.Name(), "_"))
	if err := os.MkdirAll(parent, 0o755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(parent, r.name+"-")
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, r.name)
	w.git(w.root, "clone", "--quiet", "gh:acme/"+r.name+".git", path)
	readme := "# " + r.name + "\n"
	for i := 1; i <= 30; i++ {
		readme += fmt.Sprintf("line %d\n", i)
	}
	w.writeFile(filepath.Join(path, "README.md"), readme)
	w.git(path, "checkout", "--quiet", "-b", "main")
	w.git(path, "add", ".")
	w.git(path, "commit", "--quiet", "-m", "first")
	w.git(path, "push", "--quiet", "origin", "main")
	// The developer is mid-way through something else.
	w.git(path, "checkout", "--quiet", "-b", "wip")
	w.writeFile(filepath.Join(path, "README.md"), readme+"a line not committed\n")
	w.writeFile(filepath.Join(path, "notes.txt"), "an untracked file\n")
	c := &checkout{test: t.Name(), path: path, env: w.env}
	c.before = c.snapshot(t)
	w.repos[r.name] = c
	suiteMu.Lock()
	checkouts = append(checkouts, c)
	suiteMu.Unlock()

	repo := acme(r.name)
	var listed []map[string]any
	for _, tk := range r.tickets {
		*created = created.Add(time.Hour)
		issue := issueJSON(repo, tk, *created)
		listed = append(listed, issue)
		viewed := map[string]any{"comments": []any{}}
		for k, v := range issue {
			viewed[k] = v
		}
		w.record(mustJSON(viewed), "issue", "view", fmt.Sprint(tk.number), "--repo", repo)
		w.recordPR(r.name, tk.number, tk.pr)
	}
	w.record(mustJSON(listed), "issue", "list", "--repo", repo)
	return path
}

// acme is repo's name on GitHub.
func acme(repo string) string { return "acme/" + repo }

// bare is repo's bare remote.
func (w *world) bare(repo string) string {
	return filepath.Join(w.remotes, "acme", repo+".git")
}

// prKey is the recording of the pull requests of ticket number's branch in
// repo, without its extension.
func (w *world) prKey(repo string, number int) string {
	return filepath.Join(w.ghDir, ghKey("pr", "list", "--repo", acme(repo), "--head", branchOf(number)))
}

// branchOf is the branch of the first session on ticket number.
func branchOf(number int) string { return fmt.Sprintf("pr-#%d", number) }

// recordPR makes the code host list pull request pr for the branch pr-#<number>
// of repo once that is pushed, or none when pr is 0. A ticket's own repo has
// this from its ticketSpec; a test calls it for the other repos a ticket is
// dispatched into.
func (w *world) recordPR(repo string, number, pr int) {
	w.t.Helper()
	key := w.prKey(repo, number)
	w.writeFile(key+".when", w.bare(repo)+" refs/heads/"+branchOf(number)+"\n")
	w.writeFile(key+".else", "[]\n")
	if pr == 0 {
		w.writeFile(key+".out", "[]\n")
		return
	}
	w.writeFile(key+".out", mustJSON([]any{prJSON(acme(repo), branchOf(number), pr)}))
	w.record(prDiff(repo), "pr", "diff", fmt.Sprint(pr), "--repo", acme(repo))
}

// merge merges pull request pr of repo's branch pr-#<number>, which must be
// pushed, as GitHub's "Squash and merge" does with "Automatically delete head
// branches" on: main gets one new commit, the branch goes, and the pull
// request is listed as merged. Focus sees it on its next poll, within
// core.PRsEvery.
func (w *world) merge(repo string, number, pr int) {
	w.t.Helper()
	bare, ref := w.bare(repo), "refs/heads/"+branchOf(number)
	head := w.git(bare, "rev-parse", "--verify", ref)
	main := w.git(bare, "rev-parse", "--verify", "refs/heads/main")
	squashed := w.git(bare, "commit-tree", "-p", main, "-m", fmt.Sprintf("Merge #%d", pr), head+"^{tree}")
	w.git(bare, "update-ref", "refs/heads/main", squashed, main)

	merged := prJSON(acme(repo), branchOf(number), pr)
	merged["state"], merged["mergedAt"] = "MERGED", time.Now().UTC().Format(time.RFC3339)
	merged["headRefOid"], merged["reviewDecision"] = head, "APPROVED"
	// Focus may be polling: each file is replaced in one step, and the
	// recording stops depending on the branch before the branch goes.
	key := w.prKey(repo, number)
	w.replaceFile(key+".out", mustJSON([]any{merged}))
	w.replaceFile(key+".when", bare+" refs/heads/main\n")
	w.git(bare, "update-ref", "-d", ref, head)
}

// replaceFile replaces the file at path in one step, so a stub that reads it
// meanwhile sees the old content or the new.
func (w *world) replaceFile(path, content string) {
	w.t.Helper()
	w.writeFile(path+".new", content)
	if err := os.Rename(path+".new", path); err != nil {
		w.t.Fatal(err)
	}
}

// worktree is the folder of the first session on ticket number in repo.
func (w *world) worktree(project, repo string, number int) string {
	return filepath.Join(w.focusHome, "worktrees", project, repo, fmt.Sprintf("pr-%d", number))
}

// branchHead is the commit of repo's local branch for ticket number, or ""
// when there is no such branch.
func (w *world) branchHead(repo string, number int) string {
	w.t.Helper()
	return w.git(w.repos[repo].path, "for-each-ref", "--format=%(objectname)", "refs/heads/"+branchOf(number))
}

// exists reports whether there is a file or folder at path.
func (w *world) exists(path string) bool {
	w.t.Helper()
	_, err := os.Lstat(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		w.t.Fatal(err)
	}
	return err == nil
}

// checkGone fails the test unless both the worktree and the local branch of
// ticket number in repo are gone.
func (w *world) checkGone(project, repo string, number int) {
	w.t.Helper()
	if dir := w.worktree(project, repo, number); w.exists(dir) {
		w.t.Errorf("the worktree %s is still there", dir)
	}
	if head := w.branchHead(repo, number); head != "" {
		w.t.Errorf("the branch %s of %s is still there, at %s", branchOf(number), repo, head)
	}
}

// authStatus is gh auth status for a working login.
const authStatus = `github.com
  ✓ Logged in to github.com account focus-e2e (keyring)
  - Active account: true
  - Git operations protocol: ssh
  - Token: gho_************************************
  - Token scopes: 'gist', 'read:org', 'repo'
`

// issueJSON is an issue as gh issue list prints it.
func issueJSON(repo string, tk ticketSpec, created time.Time) map[string]any {
	author := tk.author
	if author == "" {
		author = "ana"
	}
	body := tk.body
	if body == "" {
		body = "Please " + strings.ToLower(tk.title) + "."
	}
	labels, assignees := []any{}, []any{}
	for _, l := range tk.labels {
		labels = append(labels, map[string]any{"name": l})
	}
	for _, a := range tk.assignees {
		assignees = append(assignees, map[string]any{"login": a})
	}
	return map[string]any{
		"number": tk.number, "title": tk.title, "body": body,
		"state": "OPEN", "url": fmt.Sprintf("https://github.com/%s/issues/%d", repo, tk.number),
		"createdAt": created.Format(time.RFC3339), "author": map[string]any{"login": author},
		"labels": labels, "assignees": assignees,
	}
}

// prJSON is pull request number for branch as gh pr list prints it: open,
// waiting for review, with its lint check failed on a CI outside GitHub
// Actions, whose log Focus doesn't fetch.
func prJSON(repo, branch string, number int) map[string]any {
	return map[string]any{
		"number": number, "url": fmt.Sprintf("https://github.com/%s/pull/%d", repo, number),
		"state": "OPEN", "isDraft": false, "headRefName": branch,
		"headRefOid": fmt.Sprintf("%040x", 0xe2e000+number), "isCrossRepository": false,
		"reviewDecision": "REVIEW_REQUIRED", "mergedAt": nil,
		"statusCheckRollup": []any{map[string]any{
			"__typename": "CheckRun", "name": "lint", "workflowName": "CI", "status": "COMPLETED",
			"conclusion": "FAILURE", "detailsUrl": fmt.Sprintf("https://ci.example.com/%s/runs/%d", repo, number),
		}},
	}
}

// prDiff is a pull request's diff as gh pr diff prints it: two hunks in the
// README and the fake agent's file.
func prDiff(repo string) string {
	return "diff --git a/README.md b/README.md\nindex 1111111..2222222 100644\n--- a/README.md\n+++ b/README.md\n" +
		"@@ -1,4 +1,4 @@\n-# " + repo + "\n+# " + repo + ", with a store\n line 1\n line 2\n line 3\n" +
		"@@ -20,3 +20,4 @@ line 18\n line 19\n line 20\n line 21\n+line 21b\n" +
		"diff --git a/fakeagent.txt b/fakeagent.txt\nnew file mode 100644\nindex 0000000..3333333\n" +
		"--- /dev/null\n+++ b/fakeagent.txt\n@@ -0,0 +1 @@\n+commit 1\n"
}

func mustJSON(v any) string {
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		panic(err)
	}
	return string(b) + "\n"
}

// record stores what gh prints for args.
func (w *world) record(out string, args ...string) {
	w.writeFile(filepath.Join(w.ghDir, ghKey(args...)+".out"), out)
}

func (w *world) writeFile(path, content string) {
	w.t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		w.t.Fatal(err)
	}
}

// git runs git in dir with the world's environment.
func (w *world) git(dir string, args ...string) string {
	w.t.Helper()
	return run(w.t, w.env, dir, "git", args...)
}

// script is what the fake agent does in the session for ticket number of
// repo in project, one step per line (test/fakeagent).
func (w *world) script(project, repo string, number int, steps ...string) {
	w.t.Helper()
	w.writeScript(project, repo, fmt.Sprintf("pr-%d", number), steps)
}

// resumeScript is what the fake agent does once that session is resumed,
// instead of script's steps again.
func (w *world) resumeScript(project, repo string, number int, steps ...string) {
	w.t.Helper()
	w.writeScript(project, repo, fmt.Sprintf("pr-%d.resumed", number), steps)
}

func (w *world) writeScript(project, repo, name string, steps []string) {
	w.t.Helper()
	dir := filepath.Join(w.scripts, project, repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.writeFile(filepath.Join(dir, name), strings.Join(steps, "\n")+"\n")
}

// tmux runs a tmux command on Focus's server.
func (w *world) tmux(args ...string) (string, error) {
	cmd := exec.Command("tmux", append([]string{"-L", w.socket}, args...)...)
	cmd.Env = w.env
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

// session waits for the session of ticket number in repo to have a tmux
// session, and returns its name, which is the session's ID.
func (w *world) session(repo string, number int) string {
	w.t.Helper()
	suffix := fmt.Sprintf("/%s/pr-%d", repo, number)
	deadline := time.Now().Add(waitDeadline)
	for {
		out, _ := w.tmux("list-sessions", "-F", "#{session_name} #{session_path}")
		for _, line := range strings.Split(out, "\n") {
			if name, path, ok := strings.Cut(line, " "); ok && strings.HasSuffix(path, suffix) {
				return name
			}
		}
		if time.Now().After(deadline) {
			w.t.Fatalf("no tmux session for %s#%d within %v: %q", repo, number, waitDeadline, out)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// pane is the text of session id's pane.
func (w *world) pane(id string) string {
	out, _ := w.tmux("capture-pane", "-p", "-J", "-t", "="+id+":", "-S", "-200")
	return out
}

// waitPane waits for session id's pane to show text count times.
func (w *world) waitPane(id, text string, count int) {
	w.t.Helper()
	deadline := time.Now().Add(waitDeadline)
	for strings.Count(w.pane(id), text) < count {
		if time.Now().After(deadline) {
			w.t.Fatalf("the pane of %s doesn't show %q %d times within %v:\n%s", id, text, count, waitDeadline, w.pane(id))
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// typeInPane types a line into session id's pane, as the developer would
// in the agent's own screen.
func (w *world) typeInPane(id, text string) {
	w.t.Helper()
	if out, err := w.tmux("send-keys", "-t", "="+id+":", "-l", text); err != nil {
		w.t.Fatalf("send-keys: %v: %s", err, out)
	}
	if out, err := w.tmux("send-keys", "-t", "="+id+":", "Enter"); err != nil {
		w.t.Fatalf("send-keys Enter: %v: %s", err, out)
	}
}

// peekQuestion is the start of the line under a question in the open peek
// panel, which the session's row doesn't show.
const peekQuestion = "r replies; attach with a"

// waitFile waits for the file at path to hold text count times.
func waitFile(t *testing.T, path, text string, count int) {
	t.Helper()
	deadline := time.Now().Add(waitDeadline)
	for {
		b, _ := os.ReadFile(path)
		if strings.Count(string(b), text) >= count {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("%s doesn't hold %q %d times within %v:\n%s", path, text, count, waitDeadline, b)
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// waitLog waits for focus.log to hold text count times, such as
// "outcome=held" for the permission requests focus hook holds.
func (w *world) waitLog(text string, count int) {
	w.t.Helper()
	waitFile(w.t, filepath.Join(w.focusHome, "focus.log"), text, count)
}

// paneAlive reports whether session id's pane still runs its agent.
func (w *world) paneAlive(id string) bool {
	out, err := w.tmux("display-message", "-p", "-t", "="+id+":", "#{pane_dead}")
	return err == nil && out == "0"
}

// openStore opens Focus's store, which focus made as it started, for what
// the screen doesn't show.
func (w *world) openStore() *store.Store {
	w.t.Helper()
	st, err := store.Open(context.Background(), filepath.Join(w.focusHome, "focus.db"))
	if err != nil {
		w.t.Fatalf("open Focus's store: %v", err)
	}
	w.t.Cleanup(func() { st.Close() })
	return st
}

// wait waits up to within for cond, and fails the test when it doesn't
// come.
func (w *world) wait(within time.Duration, what string, cond func() bool) {
	w.t.Helper()
	for deadline := time.Now().Add(within); !cond(); time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			w.t.Fatalf("not %s within %v", what, within)
		}
	}
}

// clients lists the sessions the tmux server's clients are attached to.
func (w *world) clients() []string {
	out, err := w.tmux("list-clients", "-F", "#{client_session}")
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// waitClients waits until the server's clients are attached to want.
func (w *world) waitClients(what string, want ...string) {
	w.t.Helper()
	deadline := time.Now().Add(waitDeadline)
	for strings.Join(w.clients(), ",") != strings.Join(want, ",") {
		if time.Now().After(deadline) {
			w.t.Fatalf("not %s within %v: clients attached to %q, want %q", what, waitDeadline, w.clients(), want)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// dump logs what a failed test needs: each TUI's screen, every pane,
// focus.log and the clicks' notify.log, the notifications posted, and the
// gh calls nothing was recorded for.
func (w *world) dump() {
	t := w.t
	for i, u := range w.tuis {
		t.Logf("focus TUI %d's screen:\n%s", i+1, u.term.String())
	}
	for _, a := range w.outside {
		t.Logf("the terminal of the outside %s in %s:\n%s", a.agent, a.dir, a.screen.String())
	}
	if out, err := w.tmux("list-sessions", "-F", "#{session_name}"); err == nil {
		for _, id := range strings.Fields(out) {
			t.Logf("pane of session %s:\n%s", id, w.pane(id))
		}
	}
	for i, n := range w.notifier.notifications(t) {
		t.Logf("notification %d: %+v", i+1, n)
	}
	for _, f := range []string{filepath.Join(w.focusHome, "focus.log"), filepath.Join(w.focusHome, "notify.log"),
		filepath.Join(w.ghDir, "unknown.log")} {
		if b, err := os.ReadFile(f); err == nil {
			t.Logf("%s:\n%s", filepath.Base(f), b)
		}
	}
}

// snapshot reads the checkout as it is now.
func (c *checkout) snapshot(t *testing.T) snapshot {
	t.Helper()
	s := snapshot{
		files:  map[string]string{},
		branch: run(t, c.env, c.path, "git", "symbolic-ref", "--short", "HEAD"),
		head:   run(t, c.env, c.path, "git", "rev-parse", "HEAD"),
		status: run(t, c.env, c.path, "git", "status", "--porcelain=v1", "--untracked-files=all", "--ignored"),
	}
	err := filepath.WalkDir(c.path, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == ".git" {
			return filepath.SkipDir
		}
		if !d.IsDir() {
			content, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(c.path, p)
			s.files[rel] = fmt.Sprintf("%x", sha256.Sum256(content))
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return s
}

// focusTUI is the focus TUI on a pseudo-terminal.
type focusTUI struct {
	t      *testing.T
	w      *world
	pty    *os.File
	term   *vt
	exited chan struct{}
}

// startFocus runs focus with no arguments, as startTUI does.
func (w *world) startFocus() *focusTUI {
	w.t.Helper()
	return w.startTUI(focusBin)
}

// startFocusSized is startFocus in a terminal of cols×rows.
func (w *world) startFocusSized(cols, rows int) *focusTUI {
	w.t.Helper()
	return w.startTUISized(cols, rows, focusBin)
}

// startTUI runs a command that becomes focus's TUI in its own session, with
// the pseudo-terminal as its controlling terminal, and waits for it to
// draw. Clean-up asks it to stop with SIGTERM and kills it when it doesn't.
func (w *world) startTUI(name string, args ...string) *focusTUI {
	w.t.Helper()
	return w.startTUISized(termCols, termRows, name, args...)
}

// startTUISized is startTUI in a terminal of cols×rows.
func (w *world) startTUISized(cols, rows int, name string, args ...string) *focusTUI {
	t := w.t
	t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Env, cmd.Dir = w.env, w.root
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: uint16(rows), Cols: uint16(cols)}, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("no pseudo-terminal for focus: %v", err)
	}
	u := &focusTUI{t: t, w: w, pty: f, term: newVT(cols, rows), exited: make(chan struct{})}
	w.tuis = append(w.tuis, u)
	copied := make(chan struct{})
	var out io.Writer = u.term
	if watch := watchFile(t); watch != nil {
		fmt.Fprintf(watch, "\x1b[2J\x1b[H\x1b[7m %s \x1b[0m\r\n", t.Name())
		time.Sleep(watchPause)
		out = io.MultiWriter(u.term, watch)
	}
	go func() {
		io.Copy(out, f)
		close(copied)
	}()
	go func() {
		cmd.Wait()
		close(u.exited)
	}()
	t.Cleanup(func() {
		select {
		case <-u.exited:
		default:
			cmd.Process.Signal(syscall.SIGTERM)
			select {
			case <-u.exited:
			case <-time.After(5 * time.Second):
				syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
				<-u.exited
			}
		}
		f.Close()
		<-copied
	})
	u.waitText("NORMAL")
	return u
}

// Keys as a terminal sends them, by Bubble Tea's names.
var keyBytes = map[string]string{
	"enter": "\r", "esc": "\x1b", "tab": "\t", "shift+tab": "\x1b[Z", "backspace": "\x7f",
	"up": "\x1b[A", "down": "\x1b[B", "home": "\x1b[H", "end": "\x1b[F",
	"ctrl+w": "\x17", "ctrl+d": "\x04", "ctrl+o": "\x0f", "ctrl+]": "\x1d", "ctrl+c": "\x03",
}

// press types keys, by Bubble Tea's names or as themselves, one at a time.
// An Esc waits for Bubble Tea to read it as Esc, not as the start of a
// longer sequence.
func (u *focusTUI) press(keys ...string) {
	u.t.Helper()
	for _, k := range keys {
		b, ok := keyBytes[k]
		if !ok {
			b = k
		}
		u.write(b)
		if watching() {
			time.Sleep(watchKey)
		}
		if k == "esc" {
			time.Sleep(300 * time.Millisecond)
		} else {
			time.Sleep(60 * time.Millisecond)
		}
	}
}

// typeText types text in Insert mode.
func (u *focusTUI) typeText(text string) {
	u.t.Helper()
	if watching() {
		for _, r := range text {
			u.write(string(r))
			time.Sleep(watchKey / 4)
		}
	} else {
		u.write(text)
	}
	time.Sleep(100 * time.Millisecond)
}

func (u *focusTUI) write(s string) {
	u.t.Helper()
	select {
	case <-u.exited:
		u.t.Fatalf("focus exited before %q was typed", s)
	default:
	}
	if _, err := u.pty.Write([]byte(s)); err != nil {
		u.t.Fatalf("typing %q: %v", s, err)
	}
}

// lines is the screen.
func (u *focusTUI) lines() []string { return u.term.Lines() }

// status is the screen's last line: the mode, where the developer is, a
// message, and the counts.
func (u *focusTUI) status() string {
	l := u.lines()
	return l[len(l)-1]
}

// segments are the screen's lines cut where two panes meet, so a test
// matches text inside one pane.
func (u *focusTUI) segments() []string {
	var out []string
	for _, l := range u.lines() {
		out = append(out, strings.Split(l, "││")...)
	}
	return out
}

// shows reports whether one segment of the screen holds every part.
func (u *focusTUI) shows(parts ...string) bool {
	for _, s := range u.segments() {
		all := true
		for _, p := range parts {
			if !strings.Contains(s, p) {
				all = false
				break
			}
		}
		if all {
			return true
		}
	}
	return false
}

// waitFor waits up to within for cond, and fails the test with the screen
// when it doesn't come. It returns how long it took.
func (u *focusTUI) waitFor(within time.Duration, what string, cond func() bool) time.Duration {
	u.t.Helper()
	start := time.Now()
	for !cond() {
		select {
		case <-u.exited:
			u.t.Fatalf("focus exited while waiting for %s; its screen:\n%s", what, u.term.String())
		default:
		}
		if time.Since(start) > within {
			u.t.Fatalf("not %s within %v; the screen:\n%s", what, within, u.term.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	return time.Since(start)
}

// waitText waits for one line of the screen, inside one pane, to hold every
// part.
func (u *focusTUI) waitText(parts ...string) {
	u.t.Helper()
	u.waitFor(waitDeadline, fmt.Sprintf("showing %q", parts), func() bool { return u.shows(parts...) })
}

// waitGone waits for text to leave the screen.
func (u *focusTUI) waitGone(text string) {
	u.t.Helper()
	u.waitFor(waitDeadline, fmt.Sprintf("without %q", text), func() bool { return !u.shows(text) })
}

// waitStatus waits for the status line to hold text, such as a message.
func (u *focusTUI) waitStatus(text string) {
	u.t.Helper()
	u.waitFor(waitDeadline, fmt.Sprintf("saying %q", text), func() bool { return strings.Contains(u.status(), text) })
}

// onProjects reports whether the Projects view, the first one, shows.
func (u *focusTUI) onProjects() bool {
	s := u.status()
	return strings.Contains(s, " Projects") && !strings.Contains(s, "Projects ›")
}

// waitProjects waits for the Projects view to show.
func (u *focusTUI) waitProjects() {
	u.t.Helper()
	u.waitFor(waitDeadline, "on the Projects view", u.onProjects)
}

// waitExit waits for focus to exit.
func (u *focusTUI) waitExit() {
	u.t.Helper()
	select {
	case <-u.exited:
	case <-time.After(waitDeadline):
		u.t.Fatalf("focus didn't exit within %v; the screen:\n%s", waitDeadline, u.term.String())
	}
}

// quit leaves Focus with :quit, as SC-007 does.
func (u *focusTUI) quit() {
	u.t.Helper()
	u.press(":")
	u.waitStatus("INSERT")
	u.typeText("quit")
	u.press("enter")
	u.waitExit()
}

// find selects the first row after the selection that holds text, with /.
func (u *focusTUI) find(text string) {
	u.t.Helper()
	u.press("/")
	u.waitStatus("INSERT")
	u.typeText(text)
	u.press("enter")
	u.waitText("› ", text)
}

// openProject opens project name from the Projects view.
func (u *focusTUI) openProject(name string) {
	u.t.Helper()
	u.waitText(name, "repo")
	u.find(name)
	u.press("enter")
	u.waitStatus("Projects › " + name)
	u.waitText("Archived (") // whose count comes with the project's data
}

// showsHeading reports whether a line of a list or panel starts with text, as a
// heading does. The project's tabs name Backlog and its count too, after a key.
func (u *focusTUI) showsHeading(text string) bool {
	return slices.ContainsFunc(u.segments(), func(s string) bool {
		return strings.HasPrefix(strings.TrimLeft(s, "│ "), text)
	})
}

// waitHeading waits for a heading that starts with text.
func (u *focusTUI) waitHeading(text string) {
	u.t.Helper()
	u.waitFor(waitDeadline, fmt.Sprintf("showing the heading %q", text), func() bool { return u.showsHeading(text) })
}

// toBacklog shows the open project's Backlog tab, the only one with that
// heading.
func (u *focusTUI) toBacklog() {
	u.t.Helper()
	u.press("3")
	u.waitHeading("Backlog (")
}

// toRunning shows the open project's Running tab.
func (u *focusTUI) toRunning() {
	u.t.Helper()
	u.press("1")
	u.waitFor(waitDeadline, "leaving Backlog", func() bool { return !u.showsHeading("Backlog (") })
}

// waitBacklog waits for the open project's backlog to have n tickets, on its
// tab, and goes to Running.
func (u *focusTUI) waitBacklog(n int) {
	u.t.Helper()
	u.toBacklog()
	u.waitHeading(fmt.Sprintf("Backlog (%d)", n))
	u.toRunning()
}

// dispatch dispatches the ticket with the default choices: d on its row on
// Backlog, then Enter in the picker once the agent's check is back. It goes to
// Running once the session has started.
func (u *focusTUI) dispatch(number int, title string) {
	u.t.Helper()
	u.toBacklog()
	u.find(fmt.Sprintf("#%d %s", number, title))
	u.press("d")
	u.waitText(fmt.Sprintf("Dispatch #%d %s", number, title))
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.press("enter")
	u.waitStatus(fmt.Sprintf("on #%d in a new worktree, on pr-#%d.", number, number))
	u.toRunning()
}

// dispatchTo dispatches the ticket to the agent called label with model,
// the first the picker lists for it, both chosen in the picker, and goes to
// Running.
func (u *focusTUI) dispatchTo(label, model string, number int, title string) {
	u.t.Helper()
	u.toBacklog()
	u.find(fmt.Sprintf("#%d %s", number, title))
	u.press("d")
	u.waitText(fmt.Sprintf("Dispatch #%d %s", number, title))
	u.waitText("Agent", "Claude Code", "✓ ready")
	if label != "Claude Code" {
		u.press("l")
		u.waitText("Agent", label, "✓ ready")
	}
	u.press("j", "l")
	u.waitText("Model", model)
	u.press("enter")
	u.waitStatus(fmt.Sprintf("Started %s · %s on #%d in a new worktree, on pr-#%d.", label, model, number, number))
	u.toRunning()
}

// waitPanel waits for the open peek panel to show text, which the session's
// row shows too, after "Asks: ".
func (u *focusTUI) waitPanel(text string) {
	u.t.Helper()
	u.waitFor(waitDeadline, fmt.Sprintf("showing %q in the peek panel", text), func() bool {
		for _, s := range u.segments() {
			if strings.Contains(s, text) && !strings.Contains(s, "Asks: ") {
				return true
			}
		}
		return false
	})
}

// waitPanelClosed waits for the peek panel to leave the screen, which gives the
// list the whole width.
func (u *focusTUI) waitPanelClosed() {
	u.t.Helper()
	u.waitGone(" Peek ")
}

// waitSession waits for the session row of ticket number to show state.
func (u *focusTUI) waitSession(within time.Duration, number int, title, state string) time.Duration {
	u.t.Helper()
	return u.waitFor(within, fmt.Sprintf("#%d %s", number, state), func() bool {
		return u.shows(state, fmt.Sprintf("#%d %s", number, title))
	})
}

// dispatchInto dispatches the ticket of repo own into own and other, a
// project's two repos, both chosen in the picker. The caller waits, on
// Backlog, for what it did, since a repo may not start.
func (u *focusTUI) dispatchInto(number int, title, own, other string) {
	u.t.Helper()
	u.toBacklog()
	u.find(fmt.Sprintf("#%d %s", number, title))
	u.press("d")
	u.waitText(fmt.Sprintf("Dispatch #%d %s", number, title))
	u.waitText("Agent", "Claude Code", "✓ ready")
	u.press("j", "j")
	u.waitText("Repo", "‹[x] "+acme(own)+"›")
	u.press("l")
	u.waitText("Repo", "‹[ ] "+acme(other)+"›")
	u.press(" ")
	u.waitText("Repo", "[x] "+acme(own), "‹[x] "+acme(other)+"›")
	u.press("enter")
}

// waitGroup waits for the ticket group's row of ticket, such as "#7 Add the
// store", to show state, and each of repos, such as "web Working", on its
// second line.
func (u *focusTUI) waitGroup(within time.Duration, ticket, state string, repos ...string) {
	u.t.Helper()
	u.waitFor(within, fmt.Sprintf("the group of %s %s, with %q", ticket, state, repos), func() bool {
		lines := u.lines()
		for i := 0; i+1 < len(lines); i++ {
			// The list is the left pane.
			first, _, _ := strings.Cut(lines[i], "││")
			second, _, _ := strings.Cut(lines[i+1], "││")
			if !strings.Contains(first, state) || !strings.Contains(first, ticket) ||
				!strings.Contains(second, "▸ ") && !strings.Contains(second, "▾ ") {
				continue
			}
			all := true
			for _, r := range repos {
				all = all && strings.Contains(second, r)
			}
			if all {
				return true
			}
		}
		return false
	})
}

// answer types text on the line Focus opened, such as a [y/N] question's, and
// sends it with Enter.
func (u *focusTUI) answer(text string) {
	u.t.Helper()
	u.typeText(text)
	u.press("enter")
}

// toProjects goes back to the Projects view with Esc, which first closes the
// peek panel when that is open.
func (u *focusTUI) toProjects() {
	u.t.Helper()
	for i := 0; i < 3 && !u.onProjects(); i++ {
		u.press("esc")
	}
	u.waitProjects()
}

// Watching the suite: FOCUS_E2E_WATCH names a file that every focus TUI's
// raw screen output is appended to, and slows the typing down, so a person
// can follow a run with tail -f in a terminal of at least termCols×termRows.
const (
	watchKey   = 700 * time.Millisecond
	watchPause = 2 * time.Second
)

func watching() bool { return os.Getenv("FOCUS_E2E_WATCH") != "" }

var (
	watchOnce sync.Once
	watchOut  *os.File
)

// watchFile is the FOCUS_E2E_WATCH file, opened once for the suite, or nil.
func watchFile(t *testing.T) *os.File {
	t.Helper()
	if !watching() {
		return nil
	}
	watchOnce.Do(func() {
		f, err := os.OpenFile(os.Getenv("FOCUS_E2E_WATCH"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
		if err != nil {
			t.Fatalf("FOCUS_E2E_WATCH: %v", err)
		}
		watchOut = f
	})
	return watchOut
}
