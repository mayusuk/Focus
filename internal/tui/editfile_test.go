package tui

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// oneFile parses a diff of one file, and returns it with the rows of its
// hunks as the Diff view shows them, notes left out.
func oneFile(t *testing.T, raw string) (*diff.File, []diff.Hunk, []Row) {
	t.Helper()
	d, err := diff.Parse([]byte(raw))
	if err != nil || len(d.Files) != 1 {
		t.Fatalf("parsed %+v, %v; want one file", d, err)
	}
	v := NewDiffView(DiffOptions{})
	v.openFile(d.Files[0], true)
	if v.openErr != nil {
		t.Fatal(v.openErr)
	}
	var rows []Row
	for _, r := range v.hunks.Rows() {
		if selectable(r) {
			rows = append(rows, r)
		}
	}
	return d.Files[0], v.openHunks, rows
}

// TestEditLine: the line e opens for each kind of row (Phase 4's plan
// decision 1). total is the worktree file's lines.
func TestEditLine(t *testing.T) {
	atEnd := diffText("diff --git a/a b/a", "index 1..2 100644", "--- a/a", "+++ b/a",
		"@@ -4,4 +4,2 @@", " four", " five", "-six", "-seven")
	noNewline := diffText("diff --git a/a b/a", "index 1..2 100644", "--- a/a", "+++ b/a",
		"@@ -1,2 +1,2 @@", " one", "-two", `\ No newline at end of file`, "+2", `\ No newline at end of file`)
	emptied := diffText("diff --git a/a b/a", "index 1..2 100644", "--- a/a", "+++ b/a",
		"@@ -1,2 +0,0 @@", "-one", "-two")
	noContext := diffText("diff --git a/a b/a", "index 1..2 100644", "--- a/a", "+++ b/a",
		"@@ -5,2 +4,0 @@", "-five", "-six")
	modeOnly := diffText("diff --git a/a b/a", "old mode 100644", "new mode 100755")
	const file = -1
	for _, tc := range []struct {
		name  string
		raw   string
		row   int
		total int
		want  int
	}{
		{"context", modifiedFile, 1, 50, 10},
		{"removed, with its replacement next", modifiedFile, 3, 50, 12},
		{"added", modifiedFile, 4, 50, 12},
		{"context after an added line", modifiedFile, 7, 50, 15},
		{"hunk header: its first change", modifiedFile, 0, 50, 12},
		{"second hunk's header, a removed line first", modifiedFile, 9, 50, 43},
		{"removed among removed", modifiedFile, 13, 50, 43},
		{"file: its first change", modifiedFile, file, 50, 12},
		{"removed at the end of the file", atEnd, 3, 5, 5},
		{"last removed at the end of the file", atEnd, 4, 5, 5},
		{"header of a removed end", atEnd, 0, 5, 5},
		{"no newline after a removed line", noNewline, 3, 2, 2},
		{"no newline after an added line", noNewline, 5, 2, 2},
		{"added file's header", addedFile, 0, 3, 1},
		{"added file's third line", addedFile, 3, 3, 3},
		{"added file", addedFile, file, 3, 1},
		{"renamed file's changed line", renamedFile, 3, 3, 2},
		{"renamed file", renamedFile, file, 3, 2},
		{"emptied file", emptied, 1, 0, 0},
		{"removed with no context", noContext, 1, 20, 5},
		{"mode change alone", modeOnly, file, 20, 0},
		{"a worktree file shorter than the PR's", modifiedFile, 9, 20, 20},
	} {
		f, hunks, rows := oneFile(t, tc.raw)
		var row Row = fileRow{f: f}
		if tc.row != file {
			row = rows[tc.row]
		}
		if got := editLine(row, hunks, tc.total); got != tc.want {
			t.Errorf("%s: %q opens line %d, want %d", tc.name, row.Text(), got, tc.want)
		}
	}
}

// TestCountLines: the last line counts with or without its newline.
func TestCountLines(t *testing.T) {
	file := filepath.Join(t.TempDir(), "f")
	for text, want := range map[string]int{"": 0, "\n": 1, "a": 1, "a\n": 1, "a\nb": 2, "a\n\n": 2} {
		writeFile(t, file, text)
		if got, err := countLines(file); err != nil || got != want {
			t.Errorf("%q has %d lines, %v; want %d", text, got, err, want)
		}
	}
}

// TestSameLine: read again after an edit, the diff has the selection on the
// same line, or the nearest one when that line is gone.
func TestSameLine(t *testing.T) {
	hunk := func(header string, lines ...string) string {
		return diffText(append([]string{header}, lines...)...)
	}
	file := func(hunks ...string) string {
		return diffText("diff --git a/a b/a", "index 1..2 100644", "--- a/a", "+++ b/a") + strings.Join(hunks, "")
	}
	before := file(
		hunk("@@ -10,3 +10,5 @@", " ten", "+new a", "+}", " eleven", " twelve"),
		hunk("@@ -30,3 +32,3 @@", " thirty", "-thirty-one", "+31", " thirty-two"))
	for _, tc := range []struct {
		name  string
		after string
		// from and to are the texts of the rows selected before and after,
		// with their markers, and toLine the new file's line of the second.
		from, to string
		toLine   int
	}{
		{"nothing changed", before, "+31", "+31", 33},
		{"a line added above, in the same hunk", file(
			hunk("@@ -10,3 +10,6 @@", " ten", "+new 0", "+new a", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +33,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), "+}", "+}", 13},
		{"a hunk added above", file(
			hunk("@@ -1,2 +1,3 @@", " one", "+}", " two"),
			hunk("@@ -10,3 +11,5 @@", " ten", "+new a", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +33,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), "+}", "+}", 13},
		{"edits above and below", file(
			hunk("@@ -10,3 +10,6 @@", " ten", "+new 0", "+new a", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +33,4 @@", " thirty", "-thirty-one", "+31", "+31.5", " thirty-two")), " twelve", " twelve", 15},
		{"a removed line, edits above and below", file(
			hunk("@@ -10,3 +10,6 @@", " ten", "+new 0", "+new a", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +33,4 @@", " thirty", "-thirty-one", "+31", "+31.5", " thirty-two")), "-thirty-one", "-thirty-one", 0},
		{"the line itself changed", file(
			hunk("@@ -10,3 +10,5 @@", " ten", "+new b", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +32,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), "+new a", "+new b", 11},
		{"an unchanged line changed", file(
			hunk("@@ -10,3 +10,5 @@", " ten", "+new a", "+}", "-eleven", "+11", " twelve"),
			hunk("@@ -30,3 +32,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), " eleven", "+11", 13},
		{"the line removed", file(
			hunk("@@ -10,3 +10,4 @@", " ten", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +31,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), "+new a", "+}", 11},
		{"its hunk gone", file(
			hunk("@@ -10,3 +10,5 @@", " ten", "+new a", "+}", " eleven", " twelve")), "+31", " twelve", 14},
	} {
		_, _, old := oneFile(t, before)
		_, _, rows := oneFile(t, tc.after)
		text := func(r Row) string {
			l, ok := r.(lineRow)
			if !ok {
				return r.Text()
			}
			return map[diff.LineKind]string{diff.Context: " ", diff.AddedLine: "+", diff.Removed: "-"}[l.l.Kind] + l.l.Text
		}
		at := -1
		for i, r := range old {
			if text(r) == tc.from {
				at = i
			}
		}
		if at < 0 {
			t.Fatalf("%s: no row %q", tc.name, tc.from)
		}
		got := rows[sameLine(old, at, rows)]
		if l, ok := got.(lineRow); !ok || text(got) != tc.to || l.l.NewLine != tc.toLine {
			t.Errorf("%s: %q went to %q (%+v), want %q at line %d", tc.name, tc.from, text(got), got, tc.to, tc.toLine)
		}
	}

	// A hunk's header goes to the hunk nearest to where it started in the old
	// file. Rows 0 and 6 are the headers of the hunks at 10 and 30.
	first := hunk("@@ -10,3 +10,5 @@", " ten", "+new a", "+}", " eleven", " twelve")
	second := hunk("@@ -30,3 +32,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")
	twenty := []string{" twenty"}
	for range 20 {
		twenty = append(twenty, "+x")
	}
	twenty = append(twenty, " twenty-one")
	for _, tc := range []struct {
		name  string
		after string
		from  int
		want  string
	}{
		{"nothing changed, first", before, 0, "hunk:0"},
		{"nothing changed, second", before, 6, "hunk:1"},
		{"a hunk added below", file(
			hunk("@@ -10,3 +10,4 @@", " ten", "+new b", " eleven", " twelve"),
			hunk("@@ -30,3 +31,4 @@", " thirty", "-thirty-one", "+31", "+32", " thirty-two"),
			hunk("@@ -50,2 +52,3 @@", " fifty", "+x", " fifty-one")), 6, "hunk:1"},
		{"a hunk added above the first", file(
			hunk("@@ -1,2 +1,3 @@", " one", "+top", " two"),
			hunk("@@ -10,3 +11,5 @@", " ten", "+new a", "+}", " eleven", " twelve"),
			hunk("@@ -30,3 +33,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), 0, "hunk:1"},
		{"many lines added above, so another hunk is nearer in the new file", file(
			first,
			hunk("@@ -20,2 +22,22 @@", twenty...),
			hunk("@@ -30,3 +52,3 @@", " thirty", "-thirty-one", "+31", " thirty-two")), 6, "hunk:2"},
		{"the first hunk gone", file(second), 6, "hunk:0"},
		{"its own hunk gone", file(first), 6, "hunk:0"},
	} {
		_, _, old := oneFile(t, before)
		_, _, rows := oneFile(t, tc.after)
		if got := rows[sameLine(old, tc.from, rows)]; got.Key() != tc.want {
			t.Errorf("%s: the header %q went to %s, want %s", tc.name, old[tc.from].Text(), got.Key(), tc.want)
		}
	}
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

// editFixture is the Diff view on a session with a real folder as its
// worktree, and an editor that is a script.
type editFixture struct {
	*diffFixture
	dir      string // the test's folder
	worktree string
	editor   string // the editor command
}

// newEditFixture gives session s18 a worktree with the files of the diffs
// the tests show, and an editor, called name, that logs its arguments and
// what it opened, then runs script, in which $file is the file.
func newEditFixture(t *testing.T, pr *store.PullRequest, name, script string) *editFixture {
	t.Helper()
	f := &editFixture{diffFixture: newDiffFixture(t, pr), dir: t.TempDir()}
	f.worktree = filepath.Join(f.dir, "pr-#18")
	writeFile(t, filepath.Join(f.worktree, "internal/store/store.go"), strings.Repeat("line\n", 60))
	writeFile(t, filepath.Join(f.worktree, "internal/store/changes.go"), "package store\n\n// Changes counts the writes.\n")
	writeFile(t, filepath.Join(f.worktree, "docs/b.md"), "# Title\nNew line\nEnd\n")
	writeFile(t, filepath.Join(f.worktree, "logo.png"), "\x89PNG")
	f.editor = filepath.Join(f.dir, "bin", name)
	body := "#!/bin/sh\necho \"$*\" >> '" + f.log() + "'\nfor file; do :; done\n" + script + "\n"
	writeFile(t, f.editor, body)
	if err := os.Chmod(f.editor, 0o755); err != nil {
		t.Fatal(err)
	}
	f.session(func(s *store.Session) { s.WorktreePath = f.worktree })
	return f
}

func (f *editFixture) log() string { return filepath.Join(f.dir, "editor.log") }

// opened is each command line the editor got, without its name.
func (f *editFixture) opened() []string {
	b, _ := os.ReadFile(f.log())
	return strings.FieldsFunc(string(b), func(r rune) bool { return r == '\n' })
}

// session changes the stored session.
func (f *editFixture) session(fn func(s *store.Session)) {
	f.t.Helper()
	if _, err := f.st.UpdateSession(ctx, "s18", func(s *store.Session) error { fn(s); return nil }); err != nil {
		f.t.Fatal(err)
	}
}

// begin starts Focus and opens the diff, of n files.
func (f *editFixture) begin(n int) {
	f.t.Helper()
	opts := f.options()
	opts.Editor = func() string { return f.editor }
	f.start(opts, 160, 40)
	f.diffFixture.open(n)
	f.waitIdle()
}

// edit presses e and waits until the diff has been read again after the
// editor's exit.
func (f *editFixture) edit() {
	f.t.Helper()
	before := f.src.calls()
	f.p.keys("e")
	f.p.waitFor(10*time.Second, "the diff read again after the editor", func(m *Model) bool {
		return f.src.calls() > before && !f.dv.wt.loading && !f.dv.prd.loading
	})
}

func (f *editFixture) message() (text string, failure bool) {
	f.p.look(func(m *Model) { text, failure = m.Message() })
	return text, failure
}

// TestEditFileReadOnlyWhileWorking: the session's state is read when e is
// pressed, so one that became Working after the view loaded opens
// read-only; in every other state the file opens writable. The path is the
// worktree's, absolute, and the line the selected one.
func TestEditFileReadOnlyWhileWorking(t *testing.T) {
	for _, state := range []rules.State{rules.Working, rules.Blocked, rules.ReadyForReview, rules.Done, rules.Stopped, rules.Failed} {
		t.Run(state.String(), func(t *testing.T) {
			f := newEditFixture(t, nil, "vim", "")
			f.begin(3)
			f.p.keys("enter", "j")
			f.session(func(s *store.Session) { s.State = core.StateName(state) })
			f.edit()

			file := filepath.Join(f.worktree, "internal/store/store.go")
			want, note := "+10 -- "+file, ""
			if state == rules.Working {
				want, note = "-R "+want, "store.go was read-only, since the session was Working"
			}
			if got := f.opened(); len(got) != 1 || got[0] != want {
				t.Errorf("the editor got %q, want %q", got, want)
			}
			// Focus may say something else, such as what c does to a Done
			// session.
			msg, failure := f.message()
			if failure || !strings.Contains(msg, note) || note == "" && strings.Contains(msg, "read-only") {
				t.Errorf("the message is %q, want %q", msg, note)
			}
		})
	}
}

// TestEditFileCopy: an editor whose read-only flag Focus doesn't know gets
// a copy it can't write while the session is Working. The copy is gone
// after the editor exits, also when it fails, and the file is unchanged.
func TestEditFileCopy(t *testing.T) {
	for _, exit := range []int{0, 3} {
		t.Run(fmt.Sprint("exit ", exit), func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			f := newEditFixture(t, nil, "micro", "")
			result := filepath.Join(f.dir, "result")
			writeFile(t, f.editor, "#!/bin/sh\necho \"$*\" >> '"+f.log()+"'\nfor file; do :; done\n"+
				"wc -l < \"$file\" > '"+result+"'\n"+
				"if (echo changed > \"$file\") 2>/dev/null; then echo written >> '"+result+"'; fi\nexit "+fmt.Sprint(exit)+"\n")
			f.session(func(s *store.Session) { s.State = core.StateName(rules.Working) })
			f.begin(3)
			f.edit()

			got := f.opened()
			if len(got) != 1 || !strings.HasPrefix(got[0], "+12 "+tmp) || filepath.Base(got[0]) != "store.go" {
				t.Fatalf("the editor got %q, want line 12 of a copy called store.go", got)
			}
			if b, _ := os.ReadFile(result); strings.TrimSpace(string(b)) != "60" {
				t.Errorf("the editor found %q, want the file's 60 lines, and no write to work", b)
			}
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Errorf("the copy is still there: %v", left)
			}
			if b, _ := os.ReadFile(filepath.Join(f.worktree, "internal/store/store.go")); string(b) != strings.Repeat("line\n", 60) {
				t.Errorf("the worktree's file changed to %q", b)
			}
			want := "store.go was a read-only copy, since the session was Working"
			if exit != 0 {
				want = "The editor didn't exit cleanly: exit status 3"
			}
			if msg, failure := f.message(); msg != want || failure != (exit != 0) {
				t.Errorf("the message is %q, want %q", msg, want)
			}
		})
	}
}

// TestEditFileComesBack: an edit shows in the diff on return, with the same
// file open on the same page and the selection on the same line, though the
// edit moved it. A pull request opened meanwhile doesn't take the diff's
// place (US7.2).
func TestEditFileComesBack(t *testing.T) {
	f := newEditFixture(t, nil, "vim", "")
	edited := strings.Replace(modifiedFile, "@@ -10,6 +10,7 @@ func Open(path string) (*Store, error) {",
		"@@ -10,6 +10,8 @@ func Open(path string) (*Store, error) {\n+\t// An edit.", 1)
	edited = strings.Replace(edited, "+41,4", "+42,4", 1)
	release := filepath.Join(f.dir, "release")
	writeFile(t, f.editor, "#!/bin/sh\ntouch '"+filepath.Join(f.dir, "started")+"'\n"+
		"while [ ! -e '"+release+"' ]; do sleep 0.02; done\n")
	f.begin(3)
	f.p.keys("enter", "]", "j", "j")
	selected := func() (l lineRow) {
		f.p.look(func(m *Model) {
			r, _ := f.dv.hunks.Selected()
			l, _ = r.(lineRow)
		})
		return l
	}
	if l := selected(); l.l.Text != "}" || l.l.NewLine != 42 {
		t.Fatalf("selected %+v before the edit, want line 42", l)
	}
	calls := f.src.calls()
	f.p.keys("e")
	waitFile(t, filepath.Join(f.dir, "started"))
	pr := reviewPR()
	pr.Repo, pr.Branch = "acme/api", "pr-#18"
	if err := f.st.UpsertPR(ctx, *pr); err != nil {
		t.Fatal(err)
	}
	f.src.set(func(s *fakeSource) { s.raw = edited + addedFile + deletedFile })
	writeFile(t, release, "")
	f.p.waitFor(10*time.Second, "the edited diff", func(m *Model) bool {
		return f.src.calls() > calls && !f.dv.wt.loading && !f.dv.prd.loading && f.dv.prNumber() == 31
	})
	if screen := f.p.screen(); !strings.Contains(screen, "// An edit.") {
		t.Errorf("the edit doesn't show:\n%s", screen)
	}
	f.p.look(func(m *Model) {
		if m.Current().ID() != Diff || f.dv.showing() != worktreeMode || m.FocusedPane() != f.dv.panes[hunksPane] {
			t.Errorf("came back to %s, diff mode %v; want the hunks of the worktree diff", m.Current().ID(), f.dv.showing())
		}
		if f.dv.open == nil || f.dv.open.Path() != "internal/store/store.go" {
			t.Errorf("open %v, want store.go still", f.dv.open)
		}
	})
	if l := selected(); l.l.Text != "}" || l.l.NewLine != 43 {
		t.Errorf("selected %+v after the edit, want the same line, now 43", l)
	}
}

// TestEditFileFromTheList: e on the file list opens the file at its first
// change, and comes back to it there, also when its status changed.
func TestEditFileFromTheList(t *testing.T) {
	f := newEditFixture(t, nil, "vim", "")
	f.begin(3)
	f.p.keys("j")
	f.src.set(func(s *fakeSource) {
		s.raw = strings.ReplaceAll(modifiedFile, "store.go", "a.go") + modifiedFile +
			strings.ReplaceAll(modifiedFile, "store/store.go", "store/changes.go") + deletedFile
	})
	f.edit()
	want := "+1 -- " + filepath.Join(f.worktree, "internal/store/changes.go")
	if got := f.opened(); len(got) != 1 || got[0] != want {
		t.Errorf("the editor got %q, want %q", got, want)
	}
	f.p.look(func(m *Model) {
		if r, _ := f.dv.files.Selected(); r == nil || r.(fileRow).f.Path() != "internal/store/changes.go" {
			t.Errorf("selected %v, want changes.go still", r)
		}
		if m.FocusedPane() != f.dv.panes[filesPane] {
			t.Error("the focus left the file list")
		}
	})
}

// TestEditFileFromPR: from the pull request's diff e opens the worktree's
// file at the same line, and says that the line may have moved when the
// worktree is ahead. On the Checks page it says what to select.
func TestEditFileFromPR(t *testing.T) {
	for _, ahead := range []bool{false, true} {
		t.Run(fmt.Sprint("ahead=", ahead), func(t *testing.T) {
			f := newEditFixture(t, reviewPR(), "vim", "")
			f.src.ahead = ahead
			f.begin(3)
			f.p.keys("j", "enter", "j", "j", "j")
			f.edit()
			if got, want := f.opened(), "+2 -- "+filepath.Join(f.worktree, "docs/b.md"); len(got) != 1 || got[0] != want {
				t.Errorf("the editor got %q, want %q", got, want)
			}
			want := ""
			if ahead {
				want = aheadNote
			}
			if msg, _ := f.message(); msg != want {
				t.Errorf("the message is %q, want %q", msg, want)
			}
			f.p.look(func(m *Model) {
				if f.dv.showing() != prMode {
					t.Error("came back to the worktree diff, want the PR's")
				}
				if r, _ := f.dv.hunks.Selected(); r == nil || r.Text() != "New line" {
					t.Errorf("selected %v, want the same line", r)
				}
			})

			f.p.keys("tab", "e")
			if msg, _ := f.message(); msg != EditWhatText {
				t.Errorf("e on the Checks page said %q, want %q", msg, EditWhatText)
			}
			if got := f.opened(); len(got) != 1 {
				t.Errorf("e on the Checks page opened %q", got[1:])
			}
		})
	}
}

// aheadNote is what e says when the worktree is ahead of the PR's diff.
const aheadNote = "The worktree is ahead of the PR, so the line may have moved"

// TestEditFileAheadSinceLoaded: whether the worktree is ahead is asked when
// e is pressed, against the head of the diff shown, so work the agent did
// after the view loaded counts, also while the diff is being fetched again.
func TestEditFileAheadSinceLoaded(t *testing.T) {
	t.Run("loaded", func(t *testing.T) {
		f := newEditFixture(t, reviewPR(), "vim", "")
		f.begin(3)
		f.src.set(func(s *fakeSource) { s.ahead, s.aheadOf = true, nil })
		f.edit()
		if msg, _ := f.message(); msg != aheadNote {
			t.Errorf("the message is %q, want %q", msg, aheadNote)
		}
		f.src.set(func(s *fakeSource) {
			if len(s.aheadOf) == 0 || s.aheadOf[0] != "c0ffee" {
				t.Errorf("compared with %q, want the diff's head c0ffee first", s.aheadOf)
			}
		})
	})
	t.Run("while fetching", func(t *testing.T) {
		f := newEditFixture(t, reviewPR(), "vim", "")
		opts := f.options()
		opts.Editor = func() string { return f.editor }
		var hold atomic.Bool
		release := make(chan struct{})
		opts.RefreshPR = func(context.Context, string, string) error {
			if hold.Load() {
				<-release
			}
			return nil
		}
		f.start(opts, 160, 40)
		f.diffFixture.open(3)
		f.waitIdle()
		hold.Store(true)
		f.p.keys("R")
		f.p.look(func(m *Model) {
			if !f.dv.prd.loading || f.dv.prd.d == nil {
				t.Error("want the cached diff shown while the fetch runs")
			}
		})
		f.src.set(func(s *fakeSource) { s.ahead = true })
		f.p.keys("e")
		f.p.waitFor(10*time.Second, "the note after the editor", func(m *Model) bool {
			msg, _ := m.Message()
			return msg == aheadNote
		})
		close(release)
		f.waitIdle()
	})
}

// TestEditFileOwnEdit: the developer's own edit makes the worktree ahead,
// but the line they opened was right, so nothing is said about it. A second
// e while git is asked opens no second editor.
func TestEditFileOwnEdit(t *testing.T) {
	f := newEditFixture(t, reviewPR(), "vim", "")
	started, release := filepath.Join(f.dir, "started"), filepath.Join(f.dir, "release")
	writeFile(t, f.editor, "#!/bin/sh\necho \"$*\" >> '"+f.log()+"'\ntouch '"+started+"'\n"+
		"while [ ! -e '"+release+"' ]; do sleep 0.02; done\n")
	f.begin(3)
	calls := f.src.calls()
	asked := make(chan struct{})
	f.src.set(func(s *fakeSource) { s.aheadGate = asked })
	f.p.keys("e", "e")
	f.p.look(func(m *Model) {
		if f.dv.checking == nil {
			t.Error("e isn't waiting for git")
		}
		if msg, _ := m.Message(); msg != "Opening store.go…" {
			t.Errorf("while git is asked the message is %q, want that store.go is opening", msg)
		}
	})
	close(asked)
	waitFile(t, started)
	f.src.set(func(s *fakeSource) { s.ahead = true })
	writeFile(t, release, "")
	f.p.waitFor(10*time.Second, "the diff read again after the editor", func(m *Model) bool {
		return f.src.calls() > calls && !f.dv.wt.loading && !f.dv.prd.loading
	})
	if msg, _ := f.message(); msg != "" {
		t.Errorf("the message is %q, want none", msg)
	}
	f.p.look(func(m *Model) {
		if !f.dv.Ahead() || f.dv.editing {
			t.Errorf("ahead %v, editing %v; want the header to flag the edit, and e to work again", f.dv.Ahead(), f.dv.editing)
		}
	})
	if got := f.opened(); len(got) != 1 {
		t.Errorf("e pressed twice opened %q, want one editor", got)
	}
}

// holdAhead makes git's answer to e wait until the function it returns is
// called.
func (f *editFixture) holdAhead() (answer func()) {
	gate := make(chan struct{})
	f.src.set(func(s *fakeSource) { s.aheadGate = gate })
	return func() { close(gate) }
}

// waitChecked waits until git's answer to e has been taken in.
func (f *editFixture) waitChecked() {
	f.t.Helper()
	f.p.waitFor(5*time.Second, "git's answer", func(m *Model) bool {
		msg, _ := m.Message()
		return f.dv.checking == nil && !strings.HasPrefix(msg, "Opening ")
	})
}

// TestEditFileWorkingDuringCheck: a session that became Working while git
// was asked opens read-only, by the editor's flag or as a copy, and no copy
// is made before git has answered.
func TestEditFileWorkingDuringCheck(t *testing.T) {
	for _, tc := range []struct{ editor, note string }{
		{"vim", "store.go was read-only, since the session was Working"},
		{"micro", "store.go was a read-only copy, since the session was Working"},
	} {
		t.Run(tc.editor, func(t *testing.T) {
			tmp := t.TempDir()
			t.Setenv("TMPDIR", tmp)
			f := newEditFixture(t, reviewPR(), tc.editor, "")
			f.begin(3)
			calls := f.src.calls()
			answer := f.holdAhead()
			f.p.keys("e")
			f.p.look(func(m *Model) {
				if f.dv.checking == nil {
					t.Error("e isn't waiting for git")
				}
			})
			f.session(func(s *store.Session) { s.State = core.StateName(rules.Working) })
			if left, _ := os.ReadDir(tmp); len(left) != 0 {
				t.Errorf("a copy was made before git answered: %v", left)
			}
			answer()
			f.p.waitFor(10*time.Second, "the diff read again after the editor", func(m *Model) bool {
				return f.src.calls() > calls && !f.dv.wt.loading && !f.dv.prd.loading
			})
			got := f.opened()
			if len(got) != 1 {
				t.Fatalf("the editor got %q, want one file", got)
			}
			if tc.editor == "vim" && !strings.HasPrefix(got[0], "-R ") {
				t.Errorf("the editor got %q, want -R", got[0])
			}
			if tc.editor == "micro" && !strings.Contains(got[0], tmp) {
				t.Errorf("the editor got %q, want a copy in %s", got[0], tmp)
			}
			if msg, failure := f.message(); msg != tc.note || failure {
				t.Errorf("the message is %q, want %q", msg, tc.note)
			}
		})
	}
}

// TestEditFileDropped: when the developer goes on to something else while
// git is asked, no editor opens over it, and e works again afterwards.
func TestEditFileDropped(t *testing.T) {
	for _, tc := range []struct {
		name string
		keys []string
		// back returns to where e opens a file.
		back []string
	}{
		{"back to the project", []string{"q"}, []string{"D"}},
		{"the diff opened again", []string{"q", "D"}, nil},
		{"typing a search", []string{"/"}, []string{"esc"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, reviewPR(), "vim", "")
			f.begin(3)
			answer := f.holdAhead()
			f.p.keys("e")
			f.p.keys(tc.keys...)
			f.p.look(func(m *Model) {})
			answer()
			f.waitChecked()
			f.p.look(func(m *Model) {
				if f.dv.editing {
					t.Error("an editor is opening")
				}
			})
			f.p.keys(tc.back...)
			f.waitFiles(3)
			f.waitIdle()
			f.edit()
			if got := f.opened(); len(got) != 1 {
				t.Errorf("the editor opened %q, want only the second e's file", got)
			}
		})
	}
}

// beginHoldingSend is begin, with a failed check's sending held until the
// function it returns is called. It then fails with err, unless that is nil.
func (f *editFixture) beginHoldingSend(err error) (finish func()) {
	f.t.Helper()
	opts := f.options()
	opts.Editor = func() string { return f.editor }
	gate := make(chan struct{})
	send := opts.SendFailedCheck
	opts.SendFailedCheck = func(ctx context.Context, id, check string) (store.Session, error) {
		<-gate
		if err != nil {
			return store.Session{}, err
		}
		return send(ctx, id, check)
	}
	f.start(opts, 160, 40)
	f.diffFixture.open(3)
	f.waitIdle()
	return func() { close(gate) }
}

// sendFailed goes from the file list to the checks and presses S on the
// failed one.
func (f *editFixture) sendFailed() {
	f.t.Helper()
	f.p.keys("tab", "tab")
	f.p.look(func(m *Model) {
		for i, r := range f.dv.checks.Rows() {
			if c, ok := r.(checkRow); ok && c.c.Result() == codehost.Failed {
				f.dv.checks.Select(i)
			}
		}
	})
	f.p.keys("S")
}

// TestEditFileDuringSend: e after S opens nothing until the check has been
// sent, since the store doesn't say Working yet. Afterwards the file opens
// read-only, or writable when the check couldn't be sent.
func TestEditFileDuringSend(t *testing.T) {
	for _, tc := range []struct {
		name string
		// err is why the check isn't sent; nil when it is.
		err error
		// reopen leaves the diff and opens it again before e.
		reopen, readOnly bool
	}{
		{name: "sent", readOnly: true},
		{name: "sent, the diff opened again", reopen: true, readOnly: true},
		{name: "not sent", err: errors.New("no log")},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, reviewPR(), "vim", "")
			finish := f.beginHoldingSend(tc.err)
			f.sendFailed()
			f.p.keys("tab")
			if tc.reopen {
				f.p.keys("q", "D")
				f.waitFiles(3)
				f.waitIdle()
			}
			f.p.keys("e")
			f.p.look(func(m *Model) {
				if f.dv.editing || f.dv.checking != nil {
					t.Error("an editor is opening")
				}
			})
			if msg, failure := f.message(); msg != "Not opened: check test is being sent to Claude Code" || failure {
				t.Errorf("the message is %q, want why nothing opened", msg)
			}

			finish()
			f.p.waitFor(5*time.Second, "the check to be sent", func(m *Model) bool { return f.dv.sending == "" })
			if tc.err == nil {
				f.p.waitFor(5*time.Second, "the Project view after S", func(m *Model) bool { return m.Current().ID() == Project })
				f.p.keys("D")
				f.waitFiles(3)
				f.waitIdle()
			}
			f.edit()
			got := f.opened()
			if len(got) != 1 || strings.HasPrefix(got[0], "-R ") != tc.readOnly {
				t.Errorf("the editor got %q, want one file, read-only %v", got, tc.readOnly)
			}
		})
	}
}

// TestEditFileDuringOtherSend: a check being sent to another session's agent
// doesn't keep e from opening this session's file.
func TestEditFileDuringOtherSend(t *testing.T) {
	f := newEditFixture(t, reviewPR(), "vim", "")
	finish := f.beginHoldingSend(nil)
	defer finish()
	f.sendFailed()
	f.p.look(func(m *Model) {
		if f.dv.sending == "" {
			t.Error("no check is being sent")
		}
		// As when S was pressed on another session's diff.
		f.dv.sendingID = "s19"
	})
	f.p.keys("tab")
	f.edit()
	if got := f.opened(); len(got) != 1 || strings.HasPrefix(got[0], "-R ") {
		t.Errorf("the editor got %q, want one writable file", got)
	}
}

// TestEditFileDroppedBySend: S while git is asked drops the editor, though
// the session isn't Working until the check's log has been read and sent.
func TestEditFileDroppedBySend(t *testing.T) {
	f := newEditFixture(t, reviewPR(), "vim", "")
	finish := f.beginHoldingSend(nil)
	answer := f.holdAhead()
	f.p.keys("e")
	f.sendFailed()
	f.p.look(func(m *Model) {
		if f.dv.sending == "" || f.dv.checking != nil {
			t.Errorf("sending %q, still to open %v; want the check being sent and no editor", f.dv.sending, f.dv.checking)
		}
	})
	answer()
	// The check's result goes through the same loop, after git's answer.
	f.p.waitFor(5*time.Second, "git to answer", func(m *Model) bool {
		var n int
		f.src.set(func(s *fakeSource) { n = len(s.aheadOf) })
		return n >= 2
	})
	finish()
	f.p.waitFor(5*time.Second, "the Project view after S", func(m *Model) bool { return m.Current().ID() == Project })
	if got := f.opened(); len(got) != 0 {
		t.Errorf("the editor opened %q, want none", got)
	}
}

// TestEditFileOutdatedPR: when the store has another pull request, or
// another head, than the diff shown was fetched for, e says that the diff
// was out of date.
func TestEditFileOutdatedPR(t *testing.T) {
	for _, tc := range []struct {
		name   string
		number int
		head   string
	}{
		{"new PR", 40, "beef"},
		{"new head", 31, "deadbeef"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, reviewPR(), "vim", "")
			f.src.ahead = true
			f.begin(3)
			pr := reviewPR()
			pr.Repo, pr.Branch, pr.Number, pr.HeadSHA = "acme/api", "pr-#18", tc.number, tc.head
			if err := f.st.UpsertPR(ctx, *pr); err != nil {
				t.Fatal(err)
			}
			f.p.waitFor(5*time.Second, "the diff to be out of date", func(m *Model) bool { return f.dv.outdated() })
			f.edit()
			want := "This diff was out of date, so the line may have moved"
			if msg, _ := f.message(); msg != want {
				t.Errorf("the message is %q, want %q", msg, want)
			}
			if got := f.opened(); len(got) != 1 {
				t.Errorf("the editor got %q, want one file", got)
			}
		})
	}
}

// TestAheadNow: the last known flag stands in when git can't say.
func TestAheadNow(t *testing.T) {
	for _, last := range []bool{false, true} {
		src := &fakeSource{ahead: !last, aheadErr: errors.New("not in the repository")}
		v := NewDiffView(DiffOptions{Workspaces: src})
		v.pr = &store.PullRequest{Number: 31, HeadSHA: "c0ffee"}
		v.prd = diffState{d: &diff.UnifiedDiff{}, number: 31, head: "c0ffee"}
		v.ahead = last
		if got := v.aheadNow(store.Session{})(); got != last {
			t.Errorf("with git failing, ahead is %v, want the last known %v", got, last)
		}
	}
}

// TestEditFileRefusals: what e can't open starts no editor, and says why.
func TestEditFileRefusals(t *testing.T) {
	const store1 = "internal/store/store.go"
	submodule := diffText("diff --git a/lib b/lib", "index 1111111..2222222 160000", "--- a/lib", "+++ b/lib",
		"@@ -1 +1 @@", "-Subproject commit 1111111", "+Subproject commit 2222222")
	// replace puts a symbolic link to target in the place of path.
	replace := func(t *testing.T, path, target string) {
		t.Helper()
		if err := os.RemoveAll(path); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct {
		name string
		raw  string
		set  func(t *testing.T, f *editFixture)
		want string
	}{
		{"deleted", deletedFile, nil, "old.txt is deleted, so there is no file to edit"},
		{"binary", binaryFile, nil, "logo.png is a binary file, so there are no lines to edit"},
		{"submodule", submodule, func(t *testing.T, f *editFixture) {
			writeFile(t, filepath.Join(f.worktree, "lib/a.c"), "")
		}, "lib is a submodule or a folder, not a file"},
		{"no longer there", modifiedFile, func(t *testing.T, f *editFixture) {
			os.Remove(filepath.Join(f.worktree, store1))
		}, store1 + " is no longer in the worktree"},
		{"no worktree", modifiedFile, func(t *testing.T, f *editFixture) {
			f.session(func(s *store.Session) { s.WorktreePath = "" })
		}, "This session has no worktree to edit files in"},
		{"worktree gone", modifiedFile, func(t *testing.T, f *editFixture) {
			os.RemoveAll(f.worktree)
		}, store1 + " can't be opened: the session's worktree is no longer there"},
		{"a link into another checkout", modifiedFile, func(t *testing.T, f *editFixture) {
			other := filepath.Join(f.dir, "checkout", store1)
			writeFile(t, other, "the developer's own\n")
			replace(t, filepath.Join(f.worktree, store1), other)
		}, store1 + " leads outside the session's worktree, so Focus doesn't open it"},
		{"a folder that links into another checkout", modifiedFile, func(t *testing.T, f *editFixture) {
			writeFile(t, filepath.Join(f.dir, "checkout", store1), "the developer's own\n")
			replace(t, filepath.Join(f.worktree, "internal"), "../checkout/internal")
		}, store1 + " leads outside the session's worktree, so Focus doesn't open it"},
		{"a link to nothing", modifiedFile, func(t *testing.T, f *editFixture) {
			replace(t, filepath.Join(f.worktree, store1), "nowhere")
		}, store1 + " is a link to a file that doesn't exist"},
		{"a path that climbs out", strings.ReplaceAll(modifiedFile, store1, "../checkout/a.go"), func(t *testing.T, f *editFixture) {
			writeFile(t, filepath.Join(f.dir, "checkout/a.go"), "the developer's own\n")
		}, "../checkout/a.go leads outside the session's worktree, so Focus doesn't open it"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newEditFixture(t, nil, "vim", "")
			f.src.raw = tc.raw
			f.begin(1)
			if tc.set != nil {
				tc.set(t, f)
			}
			f.p.keys("e")
			if msg, failure := f.message(); msg != tc.want || !failure {
				t.Errorf("e said %q, a failure %v; want %q", msg, failure, tc.want)
			}
			f.p.screen()
			if got := f.opened(); len(got) != 0 {
				t.Errorf("the editor opened %q", got)
			}
		})
	}

	// A link to another file of the worktree is the worktree's.
	f := newEditFixture(t, nil, "vim", "")
	f.src.raw = modifiedFile
	f.begin(1)
	replace(t, filepath.Join(f.worktree, store1), "changes.go")
	f.edit()
	if got := f.opened(); len(got) != 1 {
		t.Errorf("a link inside the worktree opened %q", got)
	}
}

// TestEditFileEditorFails: an editor that isn't installed is reported, and
// Focus's screen comes back.
func TestEditFileEditorFails(t *testing.T) {
	f := newEditFixture(t, nil, "vim", "")
	f.editor = "no-such-editor"
	f.begin(3)
	f.edit()
	msg, failure := f.message()
	if !failure || !strings.Contains(msg, "Couldn't run the editor") || !strings.Contains(msg, "no-such-editor") {
		t.Errorf("the message is %q, want that no-such-editor couldn't run", msg)
	}
	if screen := f.p.screen(); !strings.Contains(screen, "Worktree · pr-#18") {
		t.Errorf("the Diff view isn't back:\n%s", screen)
	}
}

// TestEditFileNotInFront: while the editor e opened runs, the ui row says
// Focus is not in front (US9.4); afterwards it has the state from before.
func TestEditFileNotInFront(t *testing.T) {
	f := newEditFixture(t, nil, "vim", "")
	f.editor = blockingEditor(t, f.dir)
	if err := f.st.PutUI(ctx, store.UI{PID: testPID, TTY: "/dev/ttys003"}); err != nil {
		t.Fatal(err)
	}
	opts := f.options()
	opts.Editor = func() string { return f.editor }
	f.pv = NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }})
	f.pv.ShowProject("api")
	f.dv = NewDiffView(opts)
	f.p = start(t, Options{Store: f.st, Views: []View{f.pv, f.dv}, PID: testPID, FocusReportWait: time.Hour})
	f.p.waitFor(5*time.Second, "the Project view to load", func(m *Model) bool {
		_, ok := f.pv.SelectedSession()
		return ok
	})
	f.diffFixture.open(3)
	f.waitIdle()
	f.p.tm.Send(tea.FocusMsg{})
	waitUI(t, f.st, "in front before the editor", isFront(true, store.FrontFocusEvent))

	f.p.keys("e")
	waitFile(t, filepath.Join(f.dir, "started"))
	waitUI(t, f.st, "not in front while the editor runs", isFront(false, store.FrontEditor))
	writeFile(t, filepath.Join(f.dir, "release"), "")
	waitUI(t, f.st, "the state from before put back", isFront(true, store.FrontFocusEvent))
}
