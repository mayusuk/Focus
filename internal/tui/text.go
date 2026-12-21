package tui

import (
	"fmt"
	"strings"
	"unicode"
)

// visible makes text from outside Focus safe to draw: ticket titles,
// labels and assignees, an agent's question, summary and limit message, and
// a permission's tool input. Line breaks stay and a tab becomes spaces.
// Every other control character, and the marks that reorder text from
// right to left, show as an escape such as \x1b or \u202e, so the text can
// neither send the terminal a command (move the cursor, hide text, set the
// clipboard) nor hide part of itself from the developer reading it.
func visible(s string) string {
	clean := true
	for _, r := range s {
		if r != '\n' && (r == '\t' || unicode.IsControl(r) || reorders(r)) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\n':
			b.WriteRune(r)
		case r == '\t':
			b.WriteString("    ")
		case unicode.IsControl(r):
			fmt.Fprintf(&b, `\x%02x`, r)
		case reorders(r):
			fmt.Fprintf(&b, `\u%04x`, r)
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// reorders reports whether r is a Unicode mark that changes the order text
// is shown in: the embeddings, overrides and isolates, and the marks LRM,
// RLM and ALM, which reorder the punctuation and digits around them.
func reorders(r rune) bool {
	return (r >= '\u202a' && r <= '\u202e') || (r >= '\u2066' && r <= '\u2069') ||
		r == '\u200e' || r == '\u200f' || r == '\u061c'
}

// oneLine joins text's lines with spaces, trims it and makes it safe to
// draw (visible).
func oneLine(s string) string { return visible(strings.Join(strings.Fields(s), " ")) }
