package tui

import (
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"
)

// sectioned is a list of two headed groups and a trailing note:
// heading, a, b, heading, c, note.
func sectioned() *List {
	l := &List{}
	l.SetRows([]Row{
		NoteRow{ID: "h1", Label: "First (2)"},
		TextRow{ID: "a", Label: "alpha"},
		TextRow{ID: "b", Label: "beta"},
		NoteRow{ID: "h2", Label: "Second (1)"},
		TextRow{ID: "c", Label: "gamma"},
		NoteRow{ID: "n", Label: "the end"},
	})
	return l
}

func selectedKey(l *List) string {
	r, ok := l.Selected()
	if !ok {
		return ""
	}
	return r.Key()
}

// TestListSkipsUnselectableRows: the selection starts on the first row it
// can select, and motions, gg, G and search pass over headings and notes.
func TestListSkipsUnselectableRows(t *testing.T) {
	l := sectioned()
	if got := selectedKey(l); got != "a" {
		t.Fatalf("first selection %q, want a", got)
	}
	steps := []struct {
		do   func()
		want string
	}{
		{func() { l.Move(1) }, "b"},
		{func() { l.Move(1) }, "c"},
		{func() { l.Move(1) }, "c"}, // the note at the end is passed over
		{func() { l.Move(-2) }, "a"},
		{func() { l.Move(-1) }, "a"},
		{func() { l.Select(l.Len() - 1) }, "c"},
		{func() { l.Select(0) }, "a"},
		{func() { l.Select(3) }, "c"},
	}
	for i, s := range steps {
		s.do()
		if got := selectedKey(l); got != s.want {
			t.Errorf("step %d: selected %q, want %q", i, got, s.want)
		}
	}
	if _, ok := l.Find("Second", true); ok {
		t.Error("search matched a heading")
	}
	if i, ok := l.Find("gam", true); !ok || i != 4 {
		t.Errorf("Find(gam) = %d, %v", i, ok)
	}
}

// TestListKeepsTheSelectionAcrossRows: the selection follows its row's key
// when the rows change, and lands on a row it can select when that row
// goes.
func TestListKeepsTheSelectionAcrossRows(t *testing.T) {
	l := sectioned()
	l.Move(2) // c
	rows := append([]Row{TextRow{ID: "z", Label: "zeta"}}, l.Rows()...)
	l.SetRows(rows)
	if got := selectedKey(l); got != "c" {
		t.Errorf("after a row was added above, selected %q, want c", got)
	}
	l.SetRows([]Row{NoteRow{ID: "h", Label: "Only"}, NoteRow{ID: "n", Label: "notes"}})
	if _, ok := l.Selected(); ok {
		t.Error("a list of notes has a selection")
	}
	l.Move(1)
	if _, ok := l.Selected(); ok {
		t.Error("a motion selected a note")
	}
	out := ansi.Strip(l.Render(20, 5))
	if strings.Contains(out, selectedMarker) {
		t.Errorf("a note is drawn selected:\n%s", out)
	}
}

// TestListClickOnAHeading: a click on a heading selects nothing.
func TestListClickOnAHeading(t *testing.T) {
	l := sectioned()
	l.Render(30, 10)
	if _, ok := l.RowAt(0, 30); ok {
		t.Error("RowAt on a heading reported a row to select")
	}
	if i, ok := l.RowAt(2, 30); !ok || i != 2 {
		t.Errorf("RowAt(2) = %d, %v; want row 2", i, ok)
	}
}

// TestListScrollShowsTheHeading: moving up to the first row of a group
// that scrolled out of sight brings its heading back too.
func TestListScrollShowsTheHeading(t *testing.T) {
	l := sectioned()
	l.Select(4) // c
	l.Render(30, 2)
	l.Select(1) // a, below heading h1
	out := ansi.Strip(l.Render(30, 2))
	if !strings.HasPrefix(out, "  First (2)") {
		t.Errorf("the heading above the selection is out of sight:\n%s", out)
	}
}

// TestNoteRowWraps: a note longer than the width wraps rather than losing
// its end.
func TestNoteRowWraps(t *testing.T) {
	out := ansi.Strip(NoteRow{Label: byDefault(Project, NoSessionsText)}.Render(30, false))
	if !strings.Contains(strings.ReplaceAll(out, "\n", " "), "press d to dispatch.") {
		t.Errorf("the note lost its end:\n%s", out)
	}
	for _, line := range strings.Split(out, "\n") {
		if ansi.StringWidth(line) > 30 {
			t.Errorf("line %q is wider than 30", line)
		}
	}
}

// countingRow is a row that counts how often it is drawn.
type countingRow struct {
	TextRow
	draws *int
}

func (r countingRow) Render(width int, selected bool) string {
	*r.draws++
	return r.TextRow.Render(width, selected)
}

// TestListJumpToEndDrawsWhatFits: G on a long list draws about a screen of
// rows to scroll, not every row from the top, so a diff of thousands of
// files stays fast.
func TestListJumpToEndDrawsWhatFits(t *testing.T) {
	draws := 0
	rows := make([]Row, 5000)
	for i := range rows {
		rows[i] = countingRow{TextRow: TextRow{ID: fmt.Sprint(i), Label: fmt.Sprint("row ", i)}, draws: &draws}
	}
	l := &List{}
	l.SetRows(rows)
	l.Render(40, 10)
	l.Select(l.Len() - 1)
	draws = 0
	out := ansi.Strip(l.Render(40, 10))
	if draws > 40 {
		t.Errorf("jumping to the end drew %d rows, want about a screen", draws)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 10 || lines[0] != "  row 4990" || lines[9] != selectedMarker+"row 4999" {
		t.Errorf("want rows 4990 to 4999, the last selected:\n%s", out)
	}
}
