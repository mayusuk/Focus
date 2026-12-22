package workspace

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// BranchName returns pr-#<issue> when no branch of that name exists locally
// or on origin, and otherwise the first free one of pr-#<issue>-2,
// pr-#<issue>-3 and so on. It never reuses a branch (FR-008).
//
// Origin is asked with `git ls-remote`. A remote-tracking ref left from an
// earlier fetch counts as well, so a branch deleted on origin after its PR
// merged is not reused either. When origin can't be reached, the name is
// chosen from the local and remote-tracking refs alone, and the error wraps
// ErrStale.
//
// used are more names to pass over: ones git may have forgotten, since Remove
// deletes branches and a pruning fetch drops their remote-tracking refs.
func (g *Git) BranchName(repo Repo, issue int, used ...string) (string, error) {
	if issue <= 0 {
		return "", fmt.Errorf("issue number %d is not positive", issue)
	}
	first := fmt.Sprintf("pr-#%d", issue)
	taken := map[string]bool{}
	for _, name := range used {
		taken[branchOf(name)] = true
	}
	var stale error

	// A ref under pr-#42/ takes pr-#42 too, since git can't have both, and
	// one under pr-#42-2/ takes pr-#42-2. for-each-ref matches a plain name
	// with the refs under it, but its '*' stops at a slash, hence the '/**'.
	out, err := g.runString(repo.Path, "for-each-ref", "--format=%(refname)",
		"refs/heads/"+first, "refs/heads/"+first+"-*", "refs/heads/"+first+"-*/**",
		"refs/remotes/origin/"+first, "refs/remotes/origin/"+first+"-*", "refs/remotes/origin/"+first+"-*/**")
	if err != nil {
		return "", err
	}
	for _, ref := range lines(out) {
		taken[branchOf(strings.TrimPrefix(strings.TrimPrefix(ref, "refs/heads/"), "refs/remotes/origin/"))] = true
	}

	ok, err := g.hasRemote(repo.Path, "origin")
	if err != nil {
		return "", err
	}
	if ok {
		// ls-remote matches the tail of a ref and its '*' crosses slashes, so
		// pr-#42-* already finds pr-#42-2/x, but pr-#42 alone doesn't find
		// pr-#42/spike.
		raw, err := g.run(repo.Path, g.fetchTimeout(), "ls-remote", "--heads", "origin",
			"refs/heads/"+first, "refs/heads/"+first+"/*", "refs/heads/"+first+"-*")
		if err != nil {
			stale = fmt.Errorf("%w: %v", ErrStale, err)
		}
		for _, line := range lines(string(raw)) {
			if _, ref, ok := strings.Cut(line, "\t"); ok {
				taken[branchOf(strings.TrimPrefix(ref, "refs/heads/"))] = true
			}
		}
	}

	name := first
	for n := 2; taken[name]; n++ {
		name = fmt.Sprintf("%s-%d", first, n)
	}
	return name, stale
}

// branchOf is the branch name a ref under refs/heads/ uses up: its first
// path element, since a branch pr-#42/spike leaves no room for pr-#42.
func branchOf(name string) string {
	first, _, _ := strings.Cut(name, "/")
	return first
}

// Create first fetches the base branch from origin, then adds a worktree on
// a new branch from origin/<base>, at <Root>/<project>/<repo>/<branch>. When
// the fetch fails it starts from the last fetched origin/<base> and records
// a warning; when the repository has no origin, or origin has no such
// branch, it starts from the local <base>.
//
// The branch gets no upstream, so its pushed head is its own and never the
// base branch's. The worktree is never inside the developer's checkout,
// and their branch, index and files are left alone (SC-006). Each path
// element is made safe for the file system and the shell: pr-#42 is the
// folder pr-42.
func (g *Git) Create(repo Repo, branch string) (Worktree, error) {
	w := Worktree{Repo: repo, Branch: branch}
	if repo.Base == "" {
		return w, errors.New("the repo has no base branch")
	}
	if _, err := g.run(repo.Path, 0, "check-ref-format", "--branch", branch); err != nil {
		return w, fmt.Errorf("%q is not a branch name: %w", branch, err)
	}
	if _, err := g.run(repo.Path, 0, "check-ref-format", "--branch", repo.Base); err != nil {
		return w, fmt.Errorf("base %q is not a branch name: %w", repo.Base, err)
	}
	if g.Root == "" || !filepath.IsAbs(g.Root) {
		return w, fmt.Errorf("the worktrees folder %q is not an absolute path", g.Root)
	}
	w.Path = filepath.Join(g.Root, safeName(repo.Project), safeName(repo.Name), safeName(branch))
	if inside(w.Path, repo.Path) {
		return w, fmt.Errorf("the worktree %s would be inside the checkout %s", w.Path, repo.Path)
	}
	if _, err := os.Lstat(w.Path); err == nil {
		return w, fmt.Errorf("the worktree folder %s already exists", w.Path)
	} else if !errors.Is(err, fs.ErrNotExist) {
		return w, err
	}

	ok, err := g.hasRemote(repo.Path, "origin")
	if err != nil {
		return w, err
	}
	if ok {
		// An explicit destination updates origin/<base> even when the
		// remote's fetch refspec leaves the branch out, as in a
		// single-branch clone.
		_, err := g.run(repo.Path, g.fetchTimeout(), "fetch", "--quiet", "--no-tags", "origin",
			fmt.Sprintf("+refs/heads/%s:refs/remotes/origin/%s", repo.Base, repo.Base))
		if err != nil {
			w.Warnings = append(w.Warnings, fmt.Sprintf("could not fetch %s from origin, so the worktree starts from what was last fetched: %v", repo.Base, err))
		}
	}
	start, err := g.baseRef(repo.Path, repo.Base)
	if err != nil {
		return w, err
	}
	w.Start = strings.TrimPrefix(strings.TrimPrefix(start, "refs/remotes/"), "refs/heads/")

	if err := os.MkdirAll(filepath.Dir(w.Path), 0o755); err != nil {
		return w, err
	}
	if _, err := g.run(repo.Path, 0, "worktree", "add", "--quiet", "--no-track", "-b", branch, w.Path, start); err != nil {
		return w, err
	}
	return w, nil
}

// safeName makes one path element from a name: letters, digits, '.', '_'
// and '-' stay, '#' goes, and anything else becomes '-'. A name that would
// be empty, "." or ".." becomes "_".
func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '#':
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '.', r == '_', r == '-':
			b.WriteRune(r)
		default:
			b.WriteByte('-')
		}
	}
	out := b.String()
	if strings.Trim(out, ".") == "" {
		return "_"
	}
	return out
}

// inside says whether path is dir or under it, after resolving symbolic
// links in the longest part of each that exists. Paths that differ only in
// letter case name the same folder on a case-insensitive file system, such
// as macOS's default APFS, and config.Load accepts a repo path typed in
// other case, so when the text says no, each existing folder on the way up
// from path is compared with dir as a file.
func inside(path, dir string) bool {
	p, d := resolve(path), resolve(dir)
	rel, err := filepath.Rel(d, p)
	if err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return true
	}
	di, err := os.Stat(d)
	if err != nil {
		return false
	}
	for a := p; ; {
		if ai, err := os.Stat(a); err == nil && os.SameFile(ai, di) {
			return true
		}
		parent := filepath.Dir(a)
		if parent == a {
			return false
		}
		a = parent
	}
}

// resolve resolves symbolic links in the longest existing prefix of path,
// so a path that doesn't exist yet compares with one that does: on macOS a
// temporary folder under /var is really under /private/var.
func resolve(path string) string {
	path = filepath.Clean(path)
	var rest []string
	for {
		if r, err := filepath.EvalSymlinks(path); err == nil {
			return filepath.Join(append([]string{r}, rest...)...)
		}
		parent := filepath.Dir(path)
		if parent == path {
			return filepath.Join(append([]string{path}, rest...)...)
		}
		rest = append([]string{filepath.Base(path)}, rest...)
		path = parent
	}
}

// lines splits output into its non-empty lines.
func lines(s string) []string {
	var out []string
	for _, l := range strings.Split(s, "\n") {
		if l != "" {
			out = append(out, l)
		}
	}
	return out
}
