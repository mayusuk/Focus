package diff

import (
	"bytes"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// recorded lists the recorded diffs: merge-base.diff and empty.diff from
// testdata/record.sh, and gh-pr-24.diff from `gh pr diff 24`.
func recorded(t testing.TB) []string {
	t.Helper()
	names, err := filepath.Glob(filepath.Join("testdata", "*.diff"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"empty.diff", "gh-pr-24.diff", "merge-base.diff"} {
		if !contains(names, filepath.Join("testdata", want)) {
			t.Fatalf("testdata/%s is missing", want)
		}
	}
	return names
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}

func readFile(t testing.TB, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func mustParse(t testing.TB, raw []byte) *UnifiedDiff {
	t.Helper()
	d, err := Parse(raw)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	return d
}

// render writes out everything Parse and Hunks found, for the golden files.
func render(t testing.TB, d *UnifiedDiff) string {
	t.Helper()
	var b strings.Builder
	fmt.Fprintf(&b, "%d files\n", len(d.Files))
	for _, f := range d.Files {
		fmt.Fprintf(&b, "\n%s %q -> %q", f.Status, f.OldPath, f.NewPath)
		if f.Binary {
			b.WriteString(" binary")
		}
		if f.OldMode != "" || f.NewMode != "" {
			fmt.Fprintf(&b, " mode %q -> %q", f.OldMode, f.NewMode)
		}
		if f.Similarity != 0 {
			fmt.Fprintf(&b, " similarity %d%%", f.Similarity)
		}
		fmt.Fprintf(&b, " +%d -%d bytes %d-%d\n", f.Added, f.Removed, f.HunkBytes.Start, f.HunkBytes.End)
		hunks, err := f.Hunks()
		if err != nil {
			t.Fatalf("%s: Hunks: %v", f.Path(), err)
		}
		for _, h := range hunks {
			fmt.Fprintf(&b, "  @@ -%d,%d +%d,%d @@ %q\n", h.OldStart, h.OldLines, h.NewStart, h.NewLines, h.Section)
			for _, l := range h.Lines {
				fmt.Fprintf(&b, "    %-10s %4s %4s %q\n", l.Kind, num(l.OldLine), num(l.NewLine), l.Text)
			}
		}
	}
	return b.String()
}

func num(n int) string {
	if n == 0 {
		return "."
	}
	return fmt.Sprint(n)
}

func TestGolden(t *testing.T) {
	for _, name := range recorded(t) {
		t.Run(filepath.Base(name), func(t *testing.T) {
			got := render(t, mustParse(t, readFile(t, name)))
			golden := strings.TrimSuffix(name, ".diff") + ".golden"
			if *update {
				if err := os.WriteFile(golden, []byte(got), 0o644); err != nil {
					t.Fatal(err)
				}
				return
			}
			want := string(readFile(t, golden))
			if got != want {
				t.Errorf("Parse(%s) differs from %s (rerun with -update to accept):\n%s", name, golden, firstDifference(got, want))
			}
		})
	}
}

func firstDifference(got, want string) string {
	g, w := strings.Split(got, "\n"), strings.Split(want, "\n")
	for i := 0; i < len(g) || i < len(w); i++ {
		var gl, wl string
		if i < len(g) {
			gl = g[i]
		}
		if i < len(w) {
			wl = w[i]
		}
		if gl != wl {
			return fmt.Sprintf("line %d:\n got: %s\nwant: %s", i+1, gl, wl)
		}
	}
	return ""
}

// fileByPath finds a file in d by its display path.
func fileByPath(t *testing.T, d *UnifiedDiff, path string) *File {
	t.Helper()
	for _, f := range d.Files {
		if f.Path() == path {
			return f
		}
	}
	t.Fatalf("no file %q in the diff", path)
	return nil
}

// TestMergeBaseCases checks each case record.sh builds, one field at a time,
// so a wrong golden file can't hide a wrong answer.
func TestMergeBaseCases(t *testing.T) {
	d := mustParse(t, readFile(t, "testdata/merge-base.diff"))
	tests := []struct {
		path             string
		old              string
		status           Status
		binary           bool
		oldMode, newMode string
		similarity       int
		added, removed   int
		hunks            int
	}{
		{path: "copied.txt", old: "copy-source.txt", status: Copied, similarity: 100},
		{path: "copy-edited.txt", old: "copy-source.txt", status: Copied, similarity: 91, added: 1, removed: 1, hunks: 1},
		{path: "renamed-same.txt", old: "rename-same.txt", status: Renamed, similarity: 100},
		{path: "renamed-edit.txt", old: "rename-edit.txt", status: Renamed, similarity: 91, added: 1, removed: 1, hunks: 1},
		{path: "crlf.txt", old: "crlf.txt", status: Modified, added: 1, removed: 1, hunks: 1},
		{path: "deleted.txt", old: "deleted.txt", status: Deleted, oldMode: "100644", removed: 5, hunks: 1},
		{path: "empty.txt", status: Added, newMode: "100644"},
		{path: "image.bin", old: "image.bin", status: Modified, binary: true},
		{path: "new.bin", status: Added, binary: true, newMode: "100644"},
		{path: "mode.sh", old: "mode.sh", status: ModeChanged, oldMode: "100644", newMode: "100755"},
		{path: "multi.txt", old: "multi.txt", status: Modified, added: 3, removed: 2, hunks: 3},
		{path: "naïve.txt", status: Added, newMode: "100644", added: 1, hunks: 1},
		{path: "tab\tquote\".txt", old: "tab\tquote\".txt", status: Modified, added: 1, removed: 1, hunks: 1},
		{path: "with space.txt", old: "with space.txt", status: Modified, oldMode: "100644", newMode: "100755", added: 1, removed: 1, hunks: 1},
	}
	if len(d.Files) != len(tests) {
		t.Errorf("got %d files, want %d", len(d.Files), len(tests))
	}
	for _, tt := range tests {
		t.Run(tt.path, func(t *testing.T) {
			f := fileByPath(t, d, tt.path)
			wantNew := tt.path
			if tt.status == Deleted {
				wantNew = ""
			}
			if f.OldPath != tt.old || f.NewPath != wantNew {
				t.Errorf("paths %q -> %q, want %q -> %q", f.OldPath, f.NewPath, tt.old, wantNew)
			}
			if f.Status != tt.status || f.Binary != tt.binary {
				t.Errorf("status %v binary %v, want %v binary %v", f.Status, f.Binary, tt.status, tt.binary)
			}
			if f.OldMode != tt.oldMode || f.NewMode != tt.newMode {
				t.Errorf("modes %q -> %q, want %q -> %q", f.OldMode, f.NewMode, tt.oldMode, tt.newMode)
			}
			if f.Similarity != tt.similarity {
				t.Errorf("similarity %d, want %d", f.Similarity, tt.similarity)
			}
			if f.Added != tt.added || f.Removed != tt.removed {
				t.Errorf("+%d -%d, want +%d -%d", f.Added, f.Removed, tt.added, tt.removed)
			}
			hunks, err := f.Hunks()
			if err != nil {
				t.Fatal(err)
			}
			if len(hunks) != tt.hunks {
				t.Errorf("%d hunks, want %d", len(hunks), tt.hunks)
			}
		})
	}
	// main-only.txt is on main after the fork, so the merge-base diff must
	// not show it.
	for _, f := range d.Files {
		if f.Path() == "main-only.txt" {
			t.Error("the merge-base diff shows main's own change")
		}
	}
}

func TestMultiHunkLineNumbers(t *testing.T) {
	d := mustParse(t, readFile(t, "testdata/merge-base.diff"))
	hunks, err := fileByPath(t, d, "multi.txt").Hunks()
	if err != nil {
		t.Fatal(err)
	}
	type want struct {
		kind     LineKind
		old, new int
		text     string
	}
	check := func(h Hunk, ws []want) {
		t.Helper()
		if len(h.Lines) != len(ws) {
			t.Fatalf("hunk @@ -%d +%d has %d lines, want %d", h.OldStart, h.NewStart, len(h.Lines), len(ws))
		}
		for i, w := range ws {
			l := h.Lines[i]
			if l.Kind != w.kind || l.OldLine != w.old || l.NewLine != w.new || l.Text != w.text {
				t.Errorf("line %d = %v %d %d %q, want %v %d %d %q", i, l.Kind, l.OldLine, l.NewLine, l.Text, w.kind, w.old, w.new, w.text)
			}
		}
	}
	if len(hunks) != 3 {
		t.Fatalf("%d hunks, want 3", len(hunks))
	}
	// A hunk at line 1.
	check(hunks[0], []want{
		{Removed, 1, 0, "line 1"},
		{AddedLine, 0, 1, "line 1 changed"},
		{Context, 2, 2, "line 2"},
		{Context, 3, 3, "line 3"},
		{Context, 4, 4, "line 4"},
	})
	// In the middle: new numbers run one ahead after the insertion.
	if h := hunks[1]; h.OldStart != 17 || h.OldLines != 6 || h.NewStart != 17 || h.NewLines != 7 || h.Section != "line 16" {
		t.Errorf("middle hunk header = %+v", h)
	}
	check(hunks[1], []want{
		{Context, 17, 17, "line 17"},
		{Context, 18, 18, "line 18"},
		{Context, 19, 19, "line 19"},
		{AddedLine, 0, 20, "inserted in the middle"},
		{Context, 20, 21, "line 20"},
		{Context, 21, 22, "line 21"},
		{Context, 22, 23, "line 22"},
	})
	// At the end, without a trailing newline.
	check(hunks[2], []want{
		{Context, 37, 38, "line 37"},
		{Context, 38, 39, "line 38"},
		{Context, 39, 40, "line 39"},
		{Removed, 40, 0, "line 40"},
		{AddedLine, 0, 41, "line 40 without a newline"},
		{NoNewline, 0, 0, "No newline at end of file"},
	})
}

func TestCRLFContentKeepsCarriageReturn(t *testing.T) {
	d := mustParse(t, readFile(t, "testdata/merge-base.diff"))
	hunks, err := fileByPath(t, d, "crlf.txt").Hunks()
	if err != nil {
		t.Fatal(err)
	}
	got := hunks[0].Lines[2]
	if got.Kind != AddedLine || got.Text != "second changed\r" || got.NewLine != 2 {
		t.Errorf("CRLF line = %+v", got)
	}
}

func TestEmptyDiff(t *testing.T) {
	for _, raw := range [][]byte{nil, {}} {
		d := mustParse(t, raw)
		if len(d.Files) != 0 {
			t.Errorf("Parse(%q) has %d files", raw, len(d.Files))
		}
	}
}

// TestHunksMatchCounts checks, for every recorded diff, that the lines
// Hunks builds agree with the counts Parse made and with each hunk's header.
func TestHunksMatchCounts(t *testing.T) {
	for _, name := range recorded(t) {
		d := mustParse(t, readFile(t, name))
		for _, f := range d.Files {
			if err := checkHunks(f); err != nil {
				t.Errorf("%s: %s: %v", name, f.Path(), err)
			}
		}
	}
}

func checkHunks(f *File) error {
	hunks, err := f.Hunks()
	if err != nil {
		return err
	}
	added, removed := 0, 0
	for _, h := range hunks {
		oldNo, newNo := h.OldStart, h.NewStart
		oldN, newN := 0, 0
		for _, l := range h.Lines {
			switch l.Kind {
			case Context:
				if l.OldLine != oldNo || l.NewLine != newNo {
					return fmt.Errorf("context line numbered %d,%d, want %d,%d", l.OldLine, l.NewLine, oldNo, newNo)
				}
				oldNo++
				newNo++
				oldN++
				newN++
			case Removed:
				if l.OldLine != oldNo || l.NewLine != 0 {
					return fmt.Errorf("removed line numbered %d,%d", l.OldLine, l.NewLine)
				}
				oldNo++
				oldN++
				removed++
			case AddedLine:
				if l.NewLine != newNo || l.OldLine != 0 {
					return fmt.Errorf("added line numbered %d,%d", l.OldLine, l.NewLine)
				}
				newNo++
				newN++
				added++
			}
		}
		if oldN != h.OldLines || newN != h.NewLines {
			return fmt.Errorf("hunk has %d old and %d new lines, header says %d and %d", oldN, newN, h.OldLines, h.NewLines)
		}
	}
	if added != f.Added || removed != f.Removed {
		return fmt.Errorf("hunks have +%d -%d, Parse counted +%d -%d", added, removed, f.Added, f.Removed)
	}
	return nil
}

func TestHunksIsCachedAndSafeForGoroutines(t *testing.T) {
	d := mustParse(t, readFile(t, "testdata/gh-pr-24.diff"))
	f := d.Files[0]
	var wg sync.WaitGroup
	results := make([][]Hunk, 8)
	for i := range results {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i], _ = f.Hunks()
		}()
	}
	wg.Wait()
	for _, r := range results[1:] {
		if len(r) == 0 || &r[0] != &results[0][0] {
			t.Fatal("Hunks parsed the file more than once")
		}
	}
}

func TestQuotedNames(t *testing.T) {
	tests := []struct {
		in, want, rest string
		ok             bool
	}{
		{`"a/plain"`, "a/plain", "", true},
		{`"a/tab\there" b`, "a/tab\there", " b", true},
		{`"a/\303\251"`, "a/é", "", true},
		{`"a/\"q\"\\"`, `a/"q"\`, "", true},
		{`"a/\a\b\f\n\r\v"`, "a/\a\b\f\n\r\v", "", true},
		{`"a/unterminated`, "", "", false},
		{`"a/bad\q"`, "", "", false},
		{`"a/short\30"`, "", "", false},
		{`"a/high\400"`, "", "", false},
		{`"a/ends in \`, "", "", false},
		{`plain`, "", "", false},
	}
	for _, tt := range tests {
		name, rest, err := unquote([]byte(tt.in))
		if (err == nil) != tt.ok {
			t.Errorf("unquote(%s) error = %v, want ok %v", tt.in, err, tt.ok)
			continue
		}
		if tt.ok && (string(name) != tt.want || string(rest) != tt.rest) {
			t.Errorf("unquote(%s) = %q, %q; want %q, %q", tt.in, name, rest, tt.want, tt.rest)
		}
	}
}

func TestHeaderOnlyNames(t *testing.T) {
	// Without ---/+++ or rename lines, the names come from "diff --git".
	tests := []struct {
		header, want string
	}{
		{"diff --git a/x b/x", "x"},
		{"diff --git a/dir/with space b/dir/with space", "dir/with space"},
		{"diff --git a/a b/c b/a b/c", "a b/c"},
		{`diff --git "a/tab\there" "b/tab\there"`, "tab\there"},
	}
	for _, tt := range tests {
		d := mustParse(t, []byte(tt.header+"\nold mode 100644\nnew mode 100755\n"))
		if f := d.Files[0]; f.OldPath != tt.want || f.NewPath != tt.want || f.Status != ModeChanged {
			t.Errorf("%s: got %q -> %q %v, want %q", tt.header, f.OldPath, f.NewPath, f.Status, tt.want)
		}
	}
}

func TestSyntheticCases(t *testing.T) {
	tests := []struct {
		name    string
		raw     string
		check   func(*File) bool
		explain string
	}{
		{
			name: "renamed with a quoted name",
			raw: "diff --git \"a/old\\tname\" b/new name\nsimilarity index 100%\n" +
				"rename from \"old\\tname\"\nrename to new name\n",
			check:   func(f *File) bool { return f.OldPath == "old\tname" && f.NewPath == "new name" && f.Status == Renamed },
			explain: `"old\tname" -> "new name" renamed`,
		},
		{
			name: "submodule bump with --submodule=short",
			raw: "diff --git a/sub b/sub\nindex 1234567..89abcde 160000\n--- a/sub\n+++ b/sub\n@@ -1 +1 @@\n" +
				"-Subproject commit 1234567890123456789012345678901234567890\n" +
				"+Subproject commit 89abcde890123456789012345678901234567890\n",
			check:   func(f *File) bool { return f.Path() == "sub" && f.Status == Modified && f.Added == 1 && f.Removed == 1 },
			explain: "sub modified +1 -1",
		},
		{
			name:    "paths whose first directory is a or b",
			raw:     "diff --git a/b/x b/b/x\n--- a/b/x\n+++ b/b/x\n@@ -1 +1 @@\n-a\n+b\ndiff --git a/a/y b/a/y\nnew file mode 100644\n",
			check:   func(f *File) bool { return f.Path() == "b/x" },
			explain: "b/x",
		},
		{
			name:    "dissimilarity index",
			raw:     "diff --git a/x b/x\ndissimilarity index 80%\nindex 1..2 100644\nBinary files a/x and b/x differ\n",
			check:   func(f *File) bool { return f.Similarity == 20 && f.Binary && f.Status == Modified },
			explain: "similarity 20, binary",
		},
		{
			name: "binary patch",
			raw: "diff --git a/b.bin b/b.bin\nindex 1..2 100644\nGIT binary patch\nliteral 5\nMcmZ?wbYx%v00961\n\n" +
				"literal 0\nHcmV?d00001\n\ndiff --git a/c b/c\nold mode 100644\nnew mode 100755\n",
			check:   func(f *File) bool { return f.Binary && f.Path() == "b.bin" },
			explain: "binary b.bin",
		},
		{
			name:    "headers ending in CRLF",
			raw:     "diff --git a/x b/x\r\nindex 1..2 100644\r\n--- a/x\r\n+++ b/x\r\n@@ -1 +1 @@ f()\r\n-a\r\n+b\r\n",
			check:   func(f *File) bool { return f.Path() == "x" && f.Added == 1 && f.Removed == 1 },
			explain: "x +1 -1",
		},
		{
			name:    "an empty context line",
			raw:     "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@\n\n-a\n+b\n",
			check:   func(f *File) bool { return f.Added == 1 && f.Removed == 1 },
			explain: "+1 -1",
		},
		{
			name: "no newline on the old side only",
			raw: "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n\\ No newline at end of file\n+a\n" +
				"diff --git a/y b/y\nnew file mode 100644\n",
			check:   func(f *File) bool { return f.Added == 1 && f.Removed == 1 },
			explain: "+1 -1",
		},
		{
			name:    "no final newline on the diff",
			raw:     "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b",
			check:   func(f *File) bool { return f.Added == 1 && f.Removed == 1 },
			explain: "+1 -1",
		},
		{
			name:    "a removed line that looks like a header",
			raw:     "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1 @@\n--- a/x\n-+++ b/x\n+@@ -1 +1 @@\n",
			check:   func(f *File) bool { return f.Added == 1 && f.Removed == 2 },
			explain: "+1 -2",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := mustParse(t, []byte(tt.raw))
			f := d.Files[0]
			if !tt.check(f) {
				t.Errorf("got %s %q -> %q binary %v similarity %d +%d -%d; want %s",
					f.Status, f.OldPath, f.NewPath, f.Binary, f.Similarity, f.Added, f.Removed, tt.explain)
			}
			if err := checkHunks(f); err != nil {
				t.Error(err)
			}
		})
	}
}

// malformed lists inputs that are not git diffs, with the line each error
// must name.
var malformed = []struct {
	name, raw string
	line      int
	msg       string
}{
	{"junk before the first file", "hello\ndiff --git a/x b/x\nnew file mode 100644\n", 1, `expected "diff --git"`},
	{"a blank line between files", "diff --git a/x b/x\nnew file mode 100644\n\ndiff --git a/y b/y\n", 3, "unexpected line in a file header"},
	{"header with nothing after it", "diff --git a/x b/x\n", 1, "nothing after it"},
	{"names that can't be read", "diff --git a/x b/y\nold mode 100644\nnew mode 100755\n", 1, "cannot tell the file's name"},
	{"unknown header line", "diff --git a/x b/x\nwhatever\n", 2, "unexpected line in a file header"},
	{"--- without +++", "diff --git a/x b/x\n--- a/x\n@@ -1 +1 @@\n", 3, `expected "+++"`},
	{"--- at the end", "diff --git a/x b/x\n--- a/x\n", 3, `expected "+++"`},
	{"+++ without a hunk", "diff --git a/x b/x\n--- a/x\n+++ b/x\n", 4, `expected a hunk`},
	{"+++ then junk", "diff --git a/x b/x\n--- a/x\n+++ b/x\nhello\n", 4, `expected a hunk`},
	{"name without prefix", "diff --git a/x b/x\n--- x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n", 2, "no a/ prefix"},
	{"noprefix path in a directory", "diff --git src/x.go src/x.go\n--- src/x.go\n+++ src/x.go\n@@ -1 +1 @@\n-a\n+b\n", 2, "no a/ prefix"},
	{"noprefix new side", "diff --git a/x b/x\n--- a/x\n+++ src/x\n@@ -1 +1 @@\n-a\n+b\n", 3, "no b/ prefix"},
	{"sides swapped", "diff --git a/x b/x\n--- b/x\n+++ a/x\n@@ -1 +1 @@\n-a\n+b\n", 2, "no a/ prefix"},
	{"mnemonic prefixes", "diff --git i/x w/x\n--- i/x\n+++ w/x\n@@ -1 +1 @@\n-a\n+b\n", 2, "no a/ prefix"},
	{"noprefix mode change", "diff --git src/x src/x\nold mode 100644\nnew mode 100755\n", 1, "cannot tell the file's name"},
	{"submodule log", "Submodule sub 1234567..89abcde:\n  > a commit\n", 1, `expected "diff --git"`},
	{"bad quoted name", "diff --git a/x b/x\n--- \"a/x\n+++ b/x\n", 2, "bad quoted file name"},
	{"bad rename name", "diff --git a/x b/y\nrename from \"x\\q\"\n", 2, "bad quoted file name"},
	{"empty rename name", "diff --git a/x b/y\nrename from \n", 2, "empty file name"},
	{"bad similarity", "diff --git a/x b/y\nsimilarity index 120%\n", 2, "bad similarity"},
	{"similarity without %", "diff --git a/x b/y\nsimilarity index 12\n", 2, "bad similarity"},
	{"bad hunk header", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1\n", 4, "bad hunk header"},
	{"hunk header with letters", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -a +1 @@\n", 4, "bad hunk header"},
	{"hunk header with a huge count", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,99999999999 +1 @@\n", 4, "bad hunk header"},
	{"hunk ends early", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1,2 +1,2 @@\n a\n", 6, "ends inside a hunk"},
	{"too many added lines", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n+c\n", 7, `expected "diff --git"`},
	{"too many removed lines", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1,2 @@\n-a\n-b\n", 6, "more removed lines"},
	{"context past the counts", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1,2 @@\n-a\n+b\n c\n", 7, "more lines than the hunk header counts"},
	{"unknown line in a hunk", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n*a\n", 5, "unexpected line in a hunk"},
	{"marker first", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n\\ No newline at end of file\n", 5, "does not follow a line"},
	{"two markers", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@ -1 +1 @@\n-a\n+b\n\\ No newline at end of file\n\\ No newline at end of file\n", 8, "does not follow a line"},
	{"combined diff", "diff --git a/x b/x\n--- a/x\n+++ b/x\n@@@ -1 -1 +1 @@@\n", 4, `expected a hunk`},
}

func TestMalformed(t *testing.T) {
	for _, tt := range malformed {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Parse([]byte(tt.raw))
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("Parse error = %v, want a *ParseError", err)
			}
			if pe.Line != tt.line || !strings.Contains(pe.Msg, tt.msg) {
				t.Errorf("error %q names line %d, want line %d with %q", err, pe.Line, tt.line, tt.msg)
			}
			if !strings.HasPrefix(err.Error(), fmt.Sprintf("diff: line %d: ", tt.line)) {
				t.Errorf("error %q does not start with its line", err)
			}
		})
	}
}

// bigDiff makes a diff of files files with linesPerFile changed lines each,
// split into hunks of ten removed and ten added lines.
func bigDiff(files, linesPerFile int) []byte {
	var b bytes.Buffer
	for i := 0; i < files; i++ {
		fmt.Fprintf(&b, "diff --git a/dir/file%d.go b/dir/file%d.go\nindex 1111111..2222222 100644\n--- a/dir/file%d.go\n+++ b/dir/file%d.go\n", i, i, i, i)
		for h := 0; h < linesPerFile/20; h++ {
			start := h*30 + 1
			fmt.Fprintf(&b, "@@ -%d,10 +%d,10 @@ func f%d() {\n", start, start, h)
			for l := 0; l < 10; l++ {
				fmt.Fprintf(&b, "-\told line %d\n", l)
			}
			for l := 0; l < 10; l++ {
				fmt.Fprintf(&b, "+\tnew line %d\n", l)
			}
		}
	}
	return b.Bytes()
}

// TestLargeDiffParsesFileListOnly is the "very large diff" edge case: 5,000
// files and 200,000 changed lines. Parse allocates per file, not per line,
// and builds no hunks; Hunks then parses only the file it is asked for.
func TestLargeDiffParsesFileListOnly(t *testing.T) {
	const files, linesPerFile = 5000, 40
	raw := bigDiff(files, linesPerFile)

	var d *UnifiedDiff
	allocs := testing.AllocsPerRun(3, func() {
		var err error
		if d, err = Parse(raw); err != nil {
			t.Fatal(err)
		}
	})
	// Per file: the File and its path. The Files slice grows by doubling,
	// which is a few dozen more.
	if limit := float64(2*files + 64); allocs > limit {
		t.Errorf("Parse made %.0f allocations for %d files and %d lines, want at most %.0f", allocs, files, files*linesPerFile, limit)
	}
	if len(d.Files) != files {
		t.Fatalf("got %d files, want %d", len(d.Files), files)
	}
	total := 0
	for _, f := range d.Files {
		total += f.Added + f.Removed
		if f.hunks != nil {
			t.Fatal("Parse built hunk lines")
		}
	}
	if total != files*linesPerFile {
		t.Errorf("counted %d changed lines, want %d", total, files*linesPerFile)
	}

	f := d.Files[files/2]
	hunks, err := f.Hunks()
	if err != nil {
		t.Fatal(err)
	}
	if len(hunks) != linesPerFile/20 || f.Path() != fmt.Sprintf("dir/file%d.go", files/2) {
		t.Errorf("Hunks of %s gave %d hunks", f.Path(), len(hunks))
	}
	if h := hunks[1]; h.Lines[0].OldLine != 31 || h.Lines[10].NewLine != 31 {
		t.Errorf("second hunk is numbered from %d and %d, want 31", h.Lines[0].OldLine, h.Lines[10].NewLine)
	}
	for i, other := range d.Files {
		if other != f && other.hunks != nil {
			t.Fatalf("Hunks of file %d parsed file %d too", files/2, i)
		}
	}
	// One file's hunks cost a handful of allocations, not the whole diff's.
	fresh := mustParse(t, raw).Files[7]
	if allocs := testing.AllocsPerRun(1, func() { _, _ = fresh.Hunks() }); allocs > 16 {
		t.Errorf("Hunks of one file made %.0f allocations", allocs)
	}
}

func BenchmarkParse(b *testing.B) {
	raw := bigDiff(5000, 40)
	b.SetBytes(int64(len(raw)))
	b.ReportAllocs()
	for b.Loop() {
		if _, err := Parse(raw); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkHunks(b *testing.B) {
	raw := bigDiff(5000, 40)
	d, err := Parse(raw)
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	i := 0
	for b.Loop() {
		f := d.Files[i%len(d.Files)]
		f.once = sync.Once{}
		f.hunks = nil
		if _, err := f.Hunks(); err != nil {
			b.Fatal(err)
		}
		i++
	}
}

// FuzzParse checks that no input makes Parse or Hunks panic, that every
// error is a *ParseError naming a line of the input, and that the hunks of a
// diff Parse accepts agree with its counts.
func FuzzParse(f *testing.F) {
	for _, name := range recorded(f) {
		f.Add(readFile(f, name))
	}
	for _, m := range malformed {
		f.Add([]byte(m.raw))
	}
	f.Add(bigDiff(3, 40))
	f.Fuzz(func(t *testing.T, raw []byte) {
		d, err := Parse(raw)
		if err != nil {
			var pe *ParseError
			if !errors.As(err, &pe) {
				t.Fatalf("error %v is not a *ParseError", err)
			}
			if lines := bytes.Count(raw, []byte("\n")) + 1; pe.Line < 1 || pe.Line > lines+1 {
				t.Fatalf("error names line %d of %d", pe.Line, lines)
			}
			return
		}
		for _, f := range d.Files {
			if f.OldPath == "" && f.NewPath == "" {
				t.Fatal("a file without a name")
			}
			if err := checkHunks(f); err != nil {
				t.Fatalf("%s: %v", f.Path(), err)
			}
		}
	})
}
