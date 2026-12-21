package tui

import (
	"strings"
	"testing"

	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/store"
)

func TestVisible(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"plain text, ünïcode ✓": "plain text, ünïcode ✓",
		"two\nlines":            "two\nlines",
		"a\tb":                  "a    b",
		"\x1b]52;c;aGk=\x07":    `\x1b]52;c;aGk=\x07`,
		"\x1b[2J\x1b[H":         `\x1b[2J\x1b[H`,
		"over\rwrite":           `over\x0dwrite`,
		"del\x7f":               `del\x7f`,
		"c1 \u009b31m":          `c1 \x9b31m`,
		"evil\u202efdp.exe":     `evil\u202efdp.exe`,
		"\u2066isolate\u2069":   `\u2066isolate\u2069`,
		// The bidi marks LRM, RLM and ALM reorder the neutral characters
		// around them (#130 R6).
		"build\u200e/..": `build\u200e/..`,
		"build\u200f/..": `build\u200f/..`,
		"1\u061c2":       `1\u061c2`,
		// Joiners and marks that don't reorder text are left alone.
		"zero\u200dwidth": "zero\u200dwidth",
	} {
		if got := visible(in); got != want {
			t.Errorf("visible(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestOneLine(t *testing.T) {
	for in, want := range map[string]string{
		"":                           "",
		"  Fix   the\n\tbug \r\n":    "Fix the bug",
		"title \x1b[8mhidden\x1b[0m": `title \x1b[8mhidden\x1b[0m`,
		"bell\x07":                   `bell\x07`,
	} {
		if got := oneLine(in); got != want {
			t.Errorf("oneLine(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestBacklogRowDrawsNoEscapes checks that a ticket's title, labels and
// assignees, which anyone who can open an issue writes, reach the terminal
// as text.
func TestBacklogRowDrawsNoEscapes(t *testing.T) {
	r := ticketRow{t: store.Ticket{Repo: "acme/api", Number: 7, Title: "Fix\x1b]52;c;aGk=\x07 it\nnow",
		Labels: []string{"bug\x1b[2J"}, Assignees: []string{"ann\x07"}}}
	for _, row := range []ticketRow{r, {t: r.t, starting: true}} {
		out := row.Render(200, false)
		if strings.Contains(ansi.Strip(out), "\x1b") || strings.ContainsAny(ansi.Strip(out), "\x07\n") {
			t.Errorf("the row draws control characters: %q", out)
		}
		if !strings.Contains(ansi.Strip(out), `#7 Fix\x1b]52;c;aGk=\x07 it now`) {
			t.Errorf("the row doesn't show the title as text: %q", ansi.Strip(out))
		}
		if strings.ContainsAny(row.Text(), "\x1b\x07") {
			t.Errorf("Text() = %q keeps control characters", row.Text())
		}
	}
	if out := ansi.Strip(r.Render(200, false)); !strings.Contains(out, `bug\x1b[2J`) || !strings.Contains(out, `@ann\x07`) {
		t.Errorf("the labels and assignees don't show as text: %q", out)
	}
}
