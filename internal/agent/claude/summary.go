package claude

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

// SummaryMax is the longest summary, in characters.
const SummaryMax = 120

// transcriptLine is what Summary reads of one line of a transcript.
type transcriptLine struct {
	Type        string `json:"type"`
	IsSidechain bool   `json:"isSidechain"`
	Message     struct {
		Content json.RawMessage `json:"content"`
	} `json:"message"`
}

type contentBlock struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Summary is the first line of the latest assistant text in the transcript,
// trimmed to SummaryMax characters. It reads the transcript from its end,
// so a long session stays fast. A transcript with no assistant text yet
// gives "". A missing transcript is an error that wraps fs.ErrNotExist.
//
// It reads the top-level "assistant" entries of the session itself, not a
// subagent's ("isSidechain"), and skips blocks other than text, such as
// thinking and tool use. A line it can't parse, such as one still being
// written, is skipped.
func (d *Driver) Summary(transcriptPath string) (string, error) {
	return Summary(transcriptPath)
}

// Summary is Driver.Summary, for callers without a driver.
func Summary(transcriptPath string) (string, error) {
	f, err := os.Open(transcriptPath)
	if err != nil {
		return "", err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return "", err
	}
	var summary string
	err = agent.ScanLinesBackward(f, info.Size(), func(line []byte) bool {
		summary = assistantText(line)
		return summary == ""
	})
	return summary, err
}

// assistantText is the summary from one transcript line, or "" when the line
// has no assistant text.
func assistantText(line []byte) string {
	var l transcriptLine
	if json.Unmarshal(line, &l) != nil || l.Type != "assistant" || l.IsSidechain {
		return ""
	}
	var text string
	var blocks []contentBlock
	if json.Unmarshal(l.Message.Content, &blocks) == nil {
		// The last text block is the latest text.
		for i := len(blocks) - 1; i >= 0 && text == ""; i-- {
			if blocks[i].Type == "text" {
				text = firstLine(blocks[i].Text)
			}
		}
	} else if json.Unmarshal(l.Message.Content, &text) == nil {
		text = firstLine(text)
	}
	return trim(text, SummaryMax)
}

// firstLine is the first line of s with any text, trimmed.
func firstLine(s string) string {
	for line := range strings.Lines(s) {
		if t := strings.TrimSpace(line); t != "" {
			return t
		}
	}
	return ""
}

// trim cuts s to at most n characters, ending it with "…" when cut.
func trim(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
