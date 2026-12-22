package tui

import (
	"encoding/json"

	"github.com/mayusuk/focus/internal/text"
)

// Text from outside Focus is made safe to draw by internal/text, which
// notifications use too. These short names keep it easy to use everywhere.

// visible makes text from outside Focus safe to draw, keeping its lines.
func visible(s string) string { return text.Visible(s) }

// oneLine is visible for one line: text's lines joined with spaces.
func oneLine(s string) string { return text.OneLine(s) }

// lastLine is text's last line that isn't blank.
func lastLine(s string) string { return text.LastLine(s) }

// toolInputText is a permission's tool input on one line.
func toolInputText(raw json.RawMessage) string { return text.ToolInput(raw) }
