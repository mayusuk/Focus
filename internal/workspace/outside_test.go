package workspace

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// untouched is all that a diff must leave as it was in the checkout at dir:
// what snapshot has, and every file of the git folder with its content, but for
// the objects. A lock file would be one of them.
func untouched(t *testing.T, dir string) string {
	t.Helper()
	// Read right before and after the diff: snapshot's git status may write the index.
	var b strings.Builder
	git := filepath.Join(dir, ".git")
	err := filepath.WalkDir(git, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(git, "objects") {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		fmt.Fprintf(&b, "%s %q\n", path, data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return b.String()
}

// ownWork leaves the developer's own work in the checkout: a change, a staged
// file and a new one.
func ownWork(t *testing.T, dir string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, "README.md"), "# Demo\n\nMine.\n")
	writeFile(t, filepath.Join(dir, "staged.go"), "package main\n")
	runGit(t, dir, "add", "staged.go")
	writeFile(t, filepath.Join(dir, "mine.txt"), "mine\n")
}

var ownFiles = []string{"modified README.md +2 -0", "added mine.txt +1 -0", "added staged.go +1 -0"}

func commitFile(t *testing.T, dir, file, text string) {
	t.Helper()
	writeFile(t, filepath.Join(dir, file), text)
	runGit(t, dir, "add", file)
	runGit(t, dir, "commit", "--quiet", "-m", file)
}

// TestOutsideDiff goes over the places an outside session can work in, on real
// repositories: what the diff has, what it says it is compared with, and that
// reading it twice changes nothing in the checkout (SC-006).
func TestOutsideDiff(t *testing.T) {
	t.Parallel()
	const done = "added done.go +1 -0"
	fetched := Compared{With: "origin/main", Fetched: true, Base: "main"}
	onMain := fetched
	onMain.OnBase = true
	// moveOn lands someone else's work on origin's main, and fetches it.
	moveOn := func(t *testing.T, f *fixture) {
		f.pushOther("main", "other.go", "package main\n")
		runGit(t, f.dev, "fetch", "--quiet", "origin")
	}
	for _, tc := range []struct {
		name string
		base string
		// set prepares the checkout, and returns the folder the session is in.
		set   func(t *testing.T, f *fixture) string
		files []string
		want  Compared
	}{
		{"its own worktree, after the base moved on", "main", func(t *testing.T, f *fixture) string {
			ownWork(t, f.dev)
			w := filepath.Join(filepath.Dir(f.dev), "linked")
			runGit(t, f.dev, "worktree", "add", "--quiet", "-b", "side", w)
			commitFile(t, w, "done.go", "package main\n")
			writeFile(t, filepath.Join(w, "new.txt"), "new\n")
			moveOn(t, f)
			return w
		}, []string{done, "added new.txt +1 -0"}, fetched},
		{"the checkout, on a branch", "main", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "checkout", "--quiet", "-b", "wip")
			commitFile(t, f.dev, "done.go", "package main\n")
			ownWork(t, f.dev)
			moveOn(t, f)
			return f.dev
		}, append([]string{done}, ownFiles...), fetched},
		{"the checkout, on the base branch", "main", func(t *testing.T, f *fixture) string {
			commitFile(t, f.dev, "done.go", "package main\n") // not pushed
			ownWork(t, f.dev)
			moveOn(t, f)
			return f.dev
		}, append([]string{done}, ownFiles...), onMain},
		{"a subfolder of the checkout", "main", func(t *testing.T, f *fixture) string {
			ownWork(t, f.dev)
			writeFile(t, filepath.Join(f.dev, "sub", "a.txt"), "a\n")
			return filepath.Join(f.dev, "sub")
		}, append([]string{"added sub/a.txt +1 -0"}, ownFiles...), onMain},
		{"a detached HEAD", "main", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "checkout", "--quiet", "--detach")
			commitFile(t, f.dev, "done.go", "package main\n")
			ownWork(t, f.dev)
			return f.dev
		}, append([]string{done}, ownFiles...), fetched},
		{"no base configured, with origin/HEAD", "", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "remote", "set-head", "origin", "main")
			runGit(t, f.dev, "checkout", "--quiet", "-b", "wip")
			commitFile(t, f.dev, "done.go", "package main\n")
			return f.dev
		}, []string{done}, fetched},
		{"no origin/HEAD", "", func(t *testing.T, f *fixture) string {
			commitFile(t, f.dev, "done.go", "package main\n")
			ownWork(t, f.dev)
			return f.dev
		}, ownFiles, Compared{Why: NoBase}},
		{"origin/HEAD on a branch that is gone", "", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "symbolic-ref", "refs/remotes/origin/HEAD", "refs/remotes/origin/gone")
			ownWork(t, f.dev)
			return f.dev
		}, ownFiles, Compared{Why: NoBase}},
		{"no commits yet", "main", func(t *testing.T, f *fixture) string {
			dir := filepath.Join(filepath.Dir(f.dev), "unborn")
			runGit(t, filepath.Dir(f.dev), "init", "--quiet", "--initial-branch=main", dir)
			writeFile(t, filepath.Join(dir, "a.txt"), "a\n")
			writeFile(t, filepath.Join(dir, "b.txt"), "b\n")
			runGit(t, dir, "add", "b.txt")
			return dir
		}, []string{"added a.txt +1 -0", "added b.txt +1 -0"}, Compared{Why: NoCommits}},
		{"no commits yet, and nothing in it", "", func(t *testing.T, f *fixture) string {
			dir := filepath.Join(filepath.Dir(f.dev), "empty")
			runGit(t, filepath.Dir(f.dev), "init", "--quiet", dir)
			return dir
		}, nil, Compared{Why: NoCommits}},
		{"a base branch the repo doesn't have", "trunk", func(t *testing.T, f *fixture) string {
			ownWork(t, f.dev)
			return f.dev
		}, ownFiles, Compared{Why: BaseMissing, Base: "trunk"}},
		{"on a base branch that origin doesn't have", "main", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "remote", "remove", "origin")
			ownWork(t, f.dev)
			return f.dev
		}, ownFiles, Compared{Why: BaseIsLocal, Base: "main", OnBase: true}},
		{"beside a base branch that origin doesn't have", "main", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "remote", "remove", "origin")
			runGit(t, f.dev, "checkout", "--quiet", "-b", "wip")
			commitFile(t, f.dev, "done.go", "package main\n")
			return f.dev
		}, []string{done}, Compared{With: "main", Base: "main"}},
		{"a branch that shares no commit with the base", "main", func(t *testing.T, f *fixture) string {
			runGit(t, f.dev, "checkout", "--quiet", "--orphan", "fresh")
			runGit(t, f.dev, "commit", "--quiet", "-m", "fresh start")
			ownWork(t, f.dev)
			return f.dev
		}, ownFiles, Compared{Why: Unrelated, Base: "main"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			f := newFixture(t, "main")
			dir := tc.set(t, f)
			p, err := f.g.OutsidePlace(dir)
			if err != nil {
				t.Fatal(err)
			}
			checkouts := []string{f.dev}
			if p.Checkout != resolve(f.dev) {
				checkouts = append(checkouts, p.Checkout)
			}
			var git, files []string
			for _, c := range checkouts {
				files = append(files, snapshot(t, c))
				git = append(git, untouched(t, c))
			}
			for range 2 {
				d, compared, err := f.g.OutsideDiff(p, tc.base)
				if err != nil {
					t.Fatal(err)
				}
				got := fileSummary(d)
				slices.Sort(got)
				want := slices.Sorted(slices.Values(tc.files))
				if !slices.Equal(got, want) || compared != tc.want {
					t.Errorf("files:\n%q\nwant:\n%q\ncompared %+v, want %+v", got, want, compared, tc.want)
				}
			}
			for i, c := range checkouts {
				if after := untouched(t, c); after != git[i] {
					t.Errorf("the git folder changed:\n%s\nwas:\n%s", after, git[i])
				}
				if after := snapshot(t, c); after != files[i] {
					t.Errorf("the checkout changed:\n%s\nwas:\n%s", after, files[i])
				}
			}
		})
	}
}

// TestOutsideDiffDuringAMerge: the developer's checkout can be in the middle of
// a merge with conflicts, which the diff shows as the files are.
func TestOutsideDiffDuringAMerge(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	f.pushOther("main", "README.md", "# Theirs\n")
	runGit(t, f.dev, "fetch", "--quiet", "origin")
	commitFile(t, f.dev, "README.md", "# Mine\n")
	if _, err := f.g.run(f.dev, 0, "merge", "--quiet", "origin/main"); err == nil {
		t.Fatal("the merge had no conflict")
	}
	p, err := f.g.OutsidePlace(f.dev)
	if err != nil {
		t.Fatal(err)
	}
	d, _, err := f.g.OutsideDiff(p, "main")
	if err != nil {
		t.Fatal(err)
	}
	if got := fileSummary(d); len(got) != 1 || !strings.HasPrefix(got[0], "modified README.md") {
		t.Errorf("files %q, want README.md with its conflict", got)
	}
	hunks, err := d.Files[0].Hunks()
	if err != nil || len(hunks) == 0 {
		t.Errorf("hunks %v, %v", hunks, err)
	}
}

// TestOutsideDiffFails: a folder that is gone is an error, not an empty diff.
func TestOutsideDiffFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	gone := filepath.Join(filepath.Dir(f.dev), "gone")
	if p, err := f.g.OutsidePlace(gone); err == nil {
		t.Errorf("the place is %+v, want an error", p)
	}
	if _, _, err := f.g.OutsideDiff(Place{Worktree: gone, Checkout: gone}, "main"); err == nil {
		t.Error("the diff has no error")
	}
}
