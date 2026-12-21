package codex

import (
	"encoding/json"
	"os"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

// SummaryMax is the longest summary, in characters.
const SummaryMax = 120

// rolloutLine is what Summary reads of one line of a rollout file: an item
// type and its payload.
type rolloutLine struct {
	Type    string `json:"type"`
	Payload struct {
		Type    string          `json:"type"`
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
		// Message is an agent_message event's text.
		Message string `json:"message"`
	} `json:"payload"`
}

type contentItem struct {
	Type string `json:"type"`
	Text string `json:"text"`
}

// Summary is the first line of the latest assistant text in the session's
// rollout transcript (the payload's transcript_path), trimmed to SummaryMax
// characters. It reads the file from its end, so a long session stays fast.
// A transcript with no assistant text yet gives "". A missing transcript is
// an error that wraps fs.ErrNotExist.
//
// Assistant text is a "response_item" message with role "assistant", whose
// last "output_text" item counts, or an "event_msg" of type
// "agent_message". Reasoning, tool calls and the developer's own messages
// are skipped, as is a line it can't parse, such as one still being
// written.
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

// assistantText is the summary from one rollout line, or "" when the line
// has no assistant text.
func assistantText(line []byte) string {
	var l rolloutLine
	if json.Unmarshal(line, &l) != nil {
		return ""
	}
	var text string
	switch {
	case l.Type == "response_item" && l.Payload.Type == "message" && l.Payload.Role == "assistant":
		var items []contentItem
		if json.Unmarshal(l.Payload.Content, &items) == nil {
			// The last text item is the latest text.
			for i := len(items) - 1; i >= 0 && text == ""; i-- {
				if items[i].Type == "output_text" {
					text = firstLine(items[i].Text)
				}
			}
		}
	case l.Type == "event_msg" && l.Payload.Type == "agent_message":
		text = firstLine(l.Payload.Message)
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
