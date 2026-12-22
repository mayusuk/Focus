package codex

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestSummaryRecordedTranscript(t *testing.T) {
	// The latest assistant text is the final answer: the token count and
	// developer message after it aren't assistant text, and the last line
	// is still being written.
	got, err := (&Driver{}).Summary(filepath.Join("testdata", "transcripts", "rollout.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	if want := "Opened PR #24: the redirect now checks the session first."; got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
}

func writeTranscript(t *testing.T, content string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestSummaryEmptyTranscript(t *testing.T) {
	for name, content := range map[string]string{
		"empty":         "",
		"blank lines":   "\n\n",
		"meta only":     `{"timestamp":"t","type":"session_meta","payload":{"id":"s","cwd":"/r"}}` + "\n",
		"user only":     `{"type":"response_item","payload":{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}}` + "\n",
		"no text item":  `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"refusal","refusal":"no"}]}}` + "\n",
		"blank text":    `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"  \n "}]}}` + "\n",
		"user event":    `{"type":"event_msg","payload":{"type":"user_message","message":"hi"}}` + "\n",
		"tool call":     `{"type":"response_item","payload":{"type":"function_call","name":"exec_command","arguments":"{}","call_id":"c"}}` + "\n",
		"not an object": "[1,2]\n",
	} {
		got, err := Summary(writeTranscript(t, content))
		if err != nil || got != "" {
			t.Errorf("%s: Summary = %q, %v; want \"\", nil", name, got, err)
		}
	}
}

func TestSummaryMissingTranscript(t *testing.T) {
	_, err := Summary(filepath.Join(t.TempDir(), "gone.jsonl"))
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Summary of a missing transcript: %v, want fs.ErrNotExist", err)
	}
}

func TestSummaryAgentMessageEvent(t *testing.T) {
	// A rollout that keeps only the event, not the response item.
	path := writeTranscript(t, `{"type":"event_msg","payload":{"type":"agent_message","message":"\n  Pushed the fix.  \nMore."}}`+"\n")
	if got, _ := Summary(path); got != "Pushed the fix." {
		t.Errorf("Summary = %q", got)
	}
}

func TestSummaryLastTextItem(t *testing.T) {
	path := writeTranscript(t, `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"first item"},{"type":"refusal"},{"type":"output_text","text":"second item"}]}}`)
	if got, _ := Summary(path); got != "second item" {
		t.Errorf("Summary = %q, want the last text item", got)
	}
}

func TestSummaryTrimsTo120Characters(t *testing.T) {
	long := strings.Repeat("é", 200)
	line := fmt.Sprintf(`{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":%q}]}}`, long+"\nsecond line")
	got, err := Summary(writeTranscript(t, line+"\r\n"))
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(got); n != SummaryMax || !strings.HasSuffix(got, "…") {
		t.Errorf("Summary has %d characters (%q), want %d ending in …", n, got, SummaryMax)
	}
}

func TestSummaryLargeTranscript(t *testing.T) {
	// A few MB of tool output after the text, including one line far longer
	// than a read chunk.
	path := filepath.Join(t.TempDir(), "rollout.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Old text."}]}}`)
	fmt.Fprintln(f, `{"type":"response_item","payload":{"type":"message","role":"assistant","content":[{"type":"output_text","text":"Latest text, before a big tool result."}]}}`)
	big := strings.Repeat("x", 3<<20)
	fmt.Fprintf(f, `{"type":"response_item","payload":{"type":"function_call_output","call_id":"c","output":%q}}`+"\n", big)
	for range 1000 {
		fmt.Fprintln(f, `{"type":"event_msg","payload":{"type":"token_count","info":null}}`)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	got, err := Summary(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != "Latest text, before a big tool result." {
		t.Errorf("Summary = %q", got)
	}
}
