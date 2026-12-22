package workspace

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/diff"
)

// fileSummary lists a diff's files as "status path +added -removed".
func fileSummary(d *diff.UnifiedDiff) []string {
	var out []string
	for _, f := range d.Files {
		if f.Binary {
			out = append(out, fmt.Sprintf("%s %s binary", f.Status, f.Path()))
		} else {
			out = append(out, fmt.Sprintf("%s %s +%d -%d", f.Status, f.Path(), f.Added, f.Removed))
		}
	}
	return out
}

// sessionWork makes a worktree with every kind of change: committed,
// staged, unstaged, untracked (including a binary file, an empty one and
// paths with a space and a '#'), and an ignored file that must not show.
func sessionWork(t *testing.T, f *fixture) Worktree {
	t.Helper()
	w := f.create("pr-#42")
	writeFile(t, filepath.Join(w.Path, "main.go"), "package main\n\nfunc main() { run() }\n")
	writeFile(t, filepath.Join(w.Path, "run.go"), "package main\n\nfunc run() {}\n")
	runGit(t, w.Path, "add", ".")
	runGit(t, w.Path, "commit", "--quiet", "-m", "committed")
	writeFile(t, filepath.Join(w.Path, "staged.go"), "package main\n")
	runGit(t, w.Path, "add", "staged.go")
	writeFile(t, filepath.Join(w.Path, "README.md"), "# Demo\n\nUnstaged line.\n")
	writeFile(t, filepath.Join(w.Path, "docs", "new notes #1.md"), "one\ntwo\n")
	writeFile(t, filepath.Join(w.Path, "logo.bin"), "\x00\x01\x02")
	writeFile(t, filepath.Join(w.Path, "empty.txt"), "")
	writeFile(t, filepath.Join(w.Path, "build.log"), "ignored\n")
	return w
}

// wantSessionFiles is in path order, tracked and untracked files together,
// since one git diff reads them all.
var wantSessionFiles = []string{
	"modified README.md +2 -0",
	"added docs/new notes #1.md +2 -0",
	"added empty.txt +0 -0",
	"added logo.bin binary",
	"modified main.go +1 -1",
	"added run.go +3 -0",
	"added staged.go +1 -0",
}

func TestDiffShowsEveryKindOfChange(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := sessionWork(t, f)
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if got := fileSummary(d); !slices.Equal(got, wantSessionFiles) {
		t.Errorf("files:\n%q\nwant:\n%q", got, wantSessionFiles)
	}
	// Hunks of a tracked and an untracked file have the new line numbers.
	for _, f := range d.Files {
		hunks, err := f.Hunks()
		if err != nil {
			t.Fatalf("%s: %v", f.Path(), err)
		}
		switch f.Path() {
		case "main.go":
			if len(hunks) != 1 || hunks[0].NewStart != 1 {
				t.Errorf("main.go hunks = %+v", hunks)
			}
		case "docs/new notes #1.md":
			if len(hunks) != 1 || len(hunks[0].Lines) != 2 || hunks[0].Lines[1].NewLine != 2 || hunks[0].Lines[1].Text != "two" {
				t.Errorf("untracked file's hunks = %+v", hunks)
			}
		}
	}
}

func TestDiffAfterTheBaseMovesOn(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := sessionWork(t, f)
	// Someone else lands work on main, touching a file the session changed
	// too, and the developer fetches it.
	f.pushOther("main", "README.md", "# Demo, renamed upstream\n")
	f.pushOther("main", "other.go", "package main\n")
	runGit(t, f.dev, "fetch", "--quiet", "origin")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if got := fileSummary(d); !slices.Equal(got, wantSessionFiles) {
		t.Errorf("after main moved on, files:\n%q\nwant only the session's:\n%q", got, wantSessionFiles)
	}
}

func TestDiffOfAnUntouchedWorktreeIsEmpty(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#1")
	f.pushOther("main", "later.go", "package main\n")
	runGit(t, f.dev, "fetch", "--quiet", "origin")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != 0 {
		t.Errorf("files = %q, want none", fileSummary(d))
	}
}

func TestDiffShowsRenamesAndDeletes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#5")
	runGit(t, w.Path, "mv", "main.go", "cmd.go")
	runGit(t, w.Path, "rm", "--quiet", "README.md")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"deleted README.md +0 -1", "renamed cmd.go +0 -0"}
	if got := fileSummary(d); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestDiffIgnoresTheDevelopersGitConfig(t *testing.T) {
	// Settings that would change what git diff prints, or break it.
	global := filepath.Join(t.TempDir(), "gitconfig")
	writeFile(t, global, `[diff]
	noprefix = true
	mnemonicPrefix = true
	submodule = log
	external = false
	relative = true
[color]
	ui = always
	diff = always
[core]
	quotePath = true
[diff "bin"]
	textconv = false
`)
	f := newFixture(t, "main")
	w := sessionWork(t, f)
	writeFile(t, filepath.Join(w.Path, ".gitattributes"), "*.bin diff=bin\n")
	t.Setenv("GIT_CONFIG_GLOBAL", global)
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	want := append([]string{"added .gitattributes +1 -0"}, wantSessionFiles...)
	got := fileSummary(d)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("files:\n%q\nwant:\n%q", got, want)
	}
}

func TestDiffWithoutOriginUsesTheLocalBase(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	runGit(t, f.dev, "remote", "remove", "origin")
	w := f.create("pr-#9")
	writeFile(t, filepath.Join(w.Path, "x.go"), "package main\n")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fileSummary(d), []string{"added x.go +1 -0"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

// wrapGit returns a git that runs the shell code pre with git's arguments
// in "$@", then the real git with them. It logs each run to the file log.
func wrapGit(t *testing.T, pre string) (bin, log string) {
	t.Helper()
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	bin, log = filepath.Join(dir, "git"), filepath.Join(dir, "runs.log")
	script := fmt.Sprintf("#!/bin/sh\necho \"$*\" >> '%s'\n%s\nexec '%s' \"$@\"\n", log, pre, real)
	if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return bin, log
}

// isAdd is shell code that is true when git's arguments include add.
const isAdd = `case " $* " in *" add "*) true ;; *) false ;; esac`

func TestDiffSeesAnEditInTheSecondOfTheCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#6")
	sameSecondEdit(t, w, func() {})
	index := filepath.Join(t.TempDir(), "index")
	if err := f.g.untrackedIndex(w.Path, index); err != nil {
		t.Fatal(err)
	}
	// Against HEAD, since the commit itself is in Diff's own output.
	out, err := f.g.runWith(w.Path, 0, []string{"GIT_INDEX_FILE=" + index}, nil, "diff", "--name-only", "HEAD")
	if err != nil || string(out) != "README.md\n" {
		t.Errorf("git diff on the copy lists %q, %v; want README.md", out, err)
	}
}

func TestDiffRunsAFewGitsForManyUntrackedFiles(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#6")
	const n = 300
	for i := range n {
		writeFile(t, filepath.Join(w.Path, "gen", fmt.Sprintf("f%03d.txt", i)), "x\n")
	}
	bin, log := wrapGit(t, "")
	f.g.Bin = bin
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if len(d.Files) != n {
		t.Errorf("%d files, want %d", len(d.Files), n)
	}
	data, err := os.ReadFile(log)
	if err != nil {
		t.Fatal(err)
	}
	// baseRef, the index's path, the listing, the add and the diff.
	if runs := strings.Count(string(data), "\n"); runs > 6 {
		t.Errorf("Diff ran git %d times for %d untracked files:\n%s", runs, n, data)
	}
}

func TestDiffLeavesTheWorktreesIndexAlone(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := sessionWork(t, f)
	index := runGit(t, w.Path, "rev-parse", "--path-format=absolute", "--git-path", "index")
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	status := runGit(t, w.Path, "status", "--porcelain", "--untracked-files=all")
	if _, err := f.g.Diff(w); err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Error("Diff changed the worktree's index")
	}
	if got := runGit(t, w.Path, "status", "--porcelain", "--untracked-files=all"); got != status {
		t.Errorf("status after Diff:\n%s\nwant:\n%s", got, status)
	}
}

func TestDiffTakesUntrackedNamesLiterally(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#7")
	// As pathspecs, the first is a glob and the second is magic for odd.txt
	// at the top, which doesn't exist.
	writeFile(t, filepath.Join(w.Path, "*.go"), "x\n")
	writeFile(t, filepath.Join(w.Path, ":(top)odd.txt"), "y\n")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"added *.go +1 -0", "added :(top)odd.txt +1 -0"}
	if got := fileSummary(d); !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestDiffPairsAnUnaddedMoveAsARename(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#8")
	if err := os.Rename(filepath.Join(w.Path, "main.go"), filepath.Join(w.Path, "cmd.go")); err != nil {
		t.Fatal(err)
	}
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fileSummary(d), []string{"renamed cmd.go +0 -0"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestDiffListsAgainWhenAnUntrackedFileGoesMeanwhile(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#2")
	writeFile(t, filepath.Join(w.Path, "keep.txt"), "kept\n")
	victim := filepath.Join(w.Path, "vanishes.txt")
	writeFile(t, victim, "gone\n")
	// The agent deletes the file just before the first add.
	mark := filepath.Join(t.TempDir(), "done")
	f.g.Bin, _ = wrapGit(t, fmt.Sprintf("if %s && [ ! -e '%s' ]; then touch '%s'; rm -f '%s'; fi", isAdd, mark, mark, victim))
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if got, want := fileSummary(d), []string{"added keep.txt +1 -0"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}

func TestDiffReportsAFailedAdd(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#4")
	writeFile(t, filepath.Join(w.Path, "new.txt"), "x\n")
	f.g.Bin, _ = wrapGit(t, fmt.Sprintf("if %s; then echo 'fatal: broken' >&2; exit 128; fi", isAdd))
	if _, err := f.g.Diff(w); err == nil || !strings.Contains(err.Error(), "broken") {
		t.Errorf("Diff = %v, want the add's error", err)
	}
}

// TestDiffInASparseWorktree: git worktree add copies the developer's
// sparse checkout, and a new file outside its definition still shows,
// where git's add would refuse it without --sparse.
func TestDiffInASparseWorktree(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#8")
	writeFile(t, filepath.Join(w.Path, "a", "one.txt"), "one\n")
	writeFile(t, filepath.Join(w.Path, "b", "two.txt"), "two\n")
	runGit(t, w.Path, "add", ".")
	runGit(t, w.Path, "commit", "--quiet", "-m", "a and b")
	runGit(t, w.Path, "sparse-checkout", "set", "--cone", "a")
	if _, err := os.Stat(filepath.Join(w.Path, "b", "two.txt")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("b/ is still checked out (%v)", err)
	}
	writeFile(t, filepath.Join(w.Path, "a", "new.txt"), "in\n")
	writeFile(t, filepath.Join(w.Path, "b", "new.txt"), "out\n")
	writeFile(t, filepath.Join(w.Path, "top", "new.txt"), "out\n")
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	got := fileSummary(d)
	for _, want := range []string{"added a/new.txt +1 -0", "added b/new.txt +1 -0", "added top/new.txt +1 -0", "added a/one.txt +1 -0"} {
		if !slices.Contains(got, want) {
			t.Errorf("files = %q, want %q among them", got, want)
		}
	}
}

// TestDiffListsUntrackedFilesAgainstTheCopy: a file the agent adds to the
// real index after Diff copied it is still in the diff, because the listing
// reads the copy, which doesn't have it, rather than the real index, which
// no longer lists it as untracked.
func TestDiffListsUntrackedFilesAgainstTheCopy(t *testing.T) {
	t.Parallel()
	f := newFixture(t, "main")
	w := f.create("pr-#9")
	writeFile(t, filepath.Join(w.Path, "new.txt"), "new\n")
	real, err := exec.LookPath("git")
	if err != nil {
		t.Fatal(err)
	}
	mark := filepath.Join(t.TempDir(), "added")
	bin, _ := wrapGit(t, fmt.Sprintf(`case " $* " in *" ls-files "*)
	[ -e '%s' ] || { touch '%s'; env -u GIT_INDEX_FILE '%s' -C '%s' add new.txt; } ;;
esac`, mark, mark, real, w.Path))
	f.g.Bin = bin
	d, err := f.g.Diff(w)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mark); err != nil {
		t.Fatal("the agent's add never ran")
	}
	if got, want := fileSummary(d), []string{"added new.txt +1 -0"}; !slices.Equal(got, want) {
		t.Errorf("files = %q, want %q", got, want)
	}
}
