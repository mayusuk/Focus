package workspace

import (
	"crypto/sha256"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"testing"
)

// TestMain points HOME and git's global configuration at a throwaway folder
// and gives git an identity, so no test reads the developer's gitconfig or
// touches their real data, and every repository is built the same way.
func TestMain(m *testing.M) {
	tmp, err := os.MkdirTemp("", "focus-workspace-test-")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	templates.dir = filepath.Join(tmp, "templates")
	global := filepath.Join(tmp, "gitconfig")
	if err := os.WriteFile(global, nil, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for k, v := range map[string]string{
		"HOME":                tmp,
		"XDG_CONFIG_HOME":     filepath.Join(tmp, ".config"),
		"FOCUS_HOME":          filepath.Join(tmp, "focus-home"),
		"GIT_CONFIG_GLOBAL":   global,
		"GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME":     "Focus Test",
		"GIT_AUTHOR_EMAIL":    "test@example.com",
		"GIT_COMMITTER_NAME":  "Focus Test",
		"GIT_COMMITTER_EMAIL": "test@example.com",
	} {
		os.Setenv(k, v)
	}
	code := m.Run()
	os.RemoveAll(tmp)
	os.Exit(code)
}

// fixture is a bare origin, the developer's checkout cloned from it, and a
// second clone that stands for everyone else pushing to origin.
type fixture struct {
	t      *testing.T
	origin string
	dev    string
	other  string
	root   string // the worktrees folder, as in the data directory
	g      *Git
	repo   Repo
}

// templates holds the repositories tests start from. Each kind is built once
// and copied for each test, since a git process costs far more than copying a
// few small files.
var templates struct {
	dir  string
	mu   sync.Mutex
	done map[string]bool
}

// fromTemplate returns a new temporary folder with a copy of what build makes
// for name. The paths git wrote into its own files are changed to the copy's.
func fromTemplate(t *testing.T, name string, build func(dir string)) string {
	t.Helper()
	src := filepath.Join(templates.dir, name)
	func() {
		templates.mu.Lock()
		defer templates.mu.Unlock()
		if templates.done[name] {
			return
		}
		if err := os.MkdirAll(src, 0o755); err != nil {
			t.Fatal(err)
		}
		build(src)
		if templates.done == nil {
			templates.done = map[string]bool{}
		}
		templates.done[name] = true
	}()

	// Not t.TempDir(), whose name has the test's: a '#' there would start a
	// comment in git's config.
	dst, err := os.MkdirTemp("", "focus-fixture-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dst) })
	if err := os.CopyFS(dst, os.DirFS(src)); err != nil {
		t.Fatal(err)
	}
	paths := strings.NewReplacer(resolve(src), resolve(dst), src, resolve(dst))
	err = filepath.WalkDir(dst, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Name() != "config" && d.Name() != "gitdir" && d.Name() != ".git" {
			return err
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(path, []byte(paths.Replace(string(data))), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// newFixture makes the repositories in a temporary folder, with one commit on base
// pushed to origin. Nothing needs the network.
func newFixture(t *testing.T, base string) *fixture {
	t.Helper()
	return fixtureIn(t, base, fromTemplate(t, base, func(dir string) { buildRepos(t, base, dir) }))
}

func fixtureIn(t *testing.T, base, tmp string) *fixture {
	f := &fixture{
		t:      t,
		origin: filepath.Join(tmp, "origin.git"),
		dev:    filepath.Join(tmp, "dev"),
		other:  filepath.Join(tmp, "other"),
		root:   filepath.Join(tmp, "focus-home", "worktrees"),
	}
	f.g = New(f.root)
	f.repo = Repo{Project: "Demo project", Name: "api", Path: f.dev, Base: base}
	return f
}

// buildRepos makes a fixture's repositories in tmp.
func buildRepos(t *testing.T, base, tmp string) {
	t.Helper()
	f := fixtureIn(t, base, tmp)
	runGit(t, tmp, "init", "--quiet", "--bare", "--initial-branch="+base, f.origin)
	runGit(t, tmp, "clone", "--quiet", f.origin, f.dev)
	writeFile(t, filepath.Join(f.dev, "README.md"), "# Demo\n")
	writeFile(t, filepath.Join(f.dev, "main.go"), "package main\n\nfunc main() {}\n")
	writeFile(t, filepath.Join(f.dev, ".gitignore"), "*.log\n")
	runGit(t, f.dev, "checkout", "--quiet", "-b", base)
	runGit(t, f.dev, "add", ".")
	runGit(t, f.dev, "commit", "--quiet", "-m", "first")
	runGit(t, f.dev, "push", "--quiet", "origin", base)
	runGit(t, tmp, "clone", "--quiet", "--branch", base, f.origin, f.other)
}

// pushOther commits a file in the other clone and pushes it to branch on
// origin, and returns the commit.
func (f *fixture) pushOther(branch, file, text string) string {
	f.t.Helper()
	runGit(f.t, f.other, "checkout", "--quiet", "-B", branch)
	writeFile(f.t, filepath.Join(f.other, file), text)
	runGit(f.t, f.other, "add", ".")
	runGit(f.t, f.other, "commit", "--quiet", "-m", "other: "+file)
	runGit(f.t, f.other, "push", "--quiet", "origin", "HEAD:refs/heads/"+branch)
	return runGit(f.t, f.other, "rev-parse", "HEAD")
}

// create makes a worktree and fails the test on any error or warning.
func (f *fixture) create(branch string) Worktree {
	f.t.Helper()
	w, err := f.g.Create(f.repo, branch)
	if err != nil {
		f.t.Fatalf("Create(%q): %v", branch, err)
	}
	if len(w.Warnings) > 0 {
		f.t.Fatalf("Create(%q) warned: %v", branch, w.Warnings)
	}
	return w
}

// runGit runs git in dir and returns its trimmed output.
func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	var errOut strings.Builder
	cmd.Stderr = &errOut
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("git %s: %v\n%s%s", strings.Join(args, " "), err, out, errOut.String())
	}
	return strings.TrimSpace(string(out))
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

// snapshot is what the developer would see of their checkout: its branch,
// its status and every file outside .git with a hash of its content.
func snapshot(t *testing.T, dir string) string {
	t.Helper()
	var b strings.Builder
	// --branch adds the branch and HEAD's commit.
	fmt.Fprintf(&b, "status\n%s\n", runGit(t, dir, "status", "--porcelain=v2", "--branch", "--untracked-files=all", "--ignored"))
	var files []string
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(dir, path)
		if d.IsDir() {
			if rel == ".git" {
				return filepath.SkipDir
			}
			files = append(files, rel+"/")
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		files = append(files, fmt.Sprintf("%s %x", rel, sha256.Sum256(data)))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	b.WriteString(strings.Join(files, "\n"))
	return b.String()
}
