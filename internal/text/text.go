// Package text makes text from outside Focus safe to show: ticket titles,
// labels and assignees, an agent's question, summary and limit message, a
// permission's tool input, and an agent's output. The TUI and notifications
// share it, so both show the same text the same way (decision D13 of
// docs/work/followups-all-open.md).
package text

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"unicode"

	"github.com/charmbracelet/x/ansi"
)

// Visible makes s safe to draw. Line breaks stay and a tab becomes spaces.
// Every other control character, and the marks that reorder text from
// right to left, show as an escape such as \x1b or \u202e, so the text can
// neither send the terminal a command (move the cursor, hide text, set the
// clipboard) nor hide part of itself from the developer reading it.
func Visible(s string) string {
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

// OneLine joins s's lines with spaces, trims it and makes it safe to draw
// (Visible).
func OneLine(s string) string { return Visible(strings.Join(strings.Fields(s), " ")) }

// FirstLine is s's first line that isn't blank, as OneLine gives it.
func FirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = OneLine(l); l != "" {
			return l
		}
	}
	return ""
}

// LastLine is s's last line that isn't blank, without its terminal escape
// codes, as OneLine gives it.
func LastLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if l := OneLine(ansi.Strip(lines[i])); l != "" {
			return l
		}
	}
	return ""
}

// ToolInput is a permission's tool input on one line: its command or file
// when it has one, and its JSON otherwise.
func ToolInput(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) == nil {
		for _, k := range []string{"command", "file_path", "path", "url", "pattern"} {
			if s, ok := fields[k].(string); ok && s != "" {
				return OneLine(s)
			}
		}
	}
	var b bytes.Buffer
	if json.Compact(&b, raw) == nil {
		return OneLine(b.String())
	}
	return OneLine(string(raw))
}
