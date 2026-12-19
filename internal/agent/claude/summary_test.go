package claude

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
	// The latest assistant text is a4's: a5 is only a tool call, s1 is a
	// subagent's, the blob and the system line aren't assistant entries, and
	// the last line is still being written.
	got, err := (&Driver{}).Summary(filepath.Join("testdata", "transcripts", "session.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	want := "Opened PR #24: fix the login redirect loop by checking the session before redirecting."
	if got != want {
		t.Errorf("Summary = %q, want %q", got, want)
	}
}

func TestSummaryEmptyTranscript(t *testing.T) {
	for name, content := range map[string]string{
		"empty":         "",
		"blank lines":   "\n\n",
		"user only":     `{"type":"user","message":{"role":"user","content":"hi"}}` + "\n",
		"no text block": `{"type":"assistant","message":{"role":"assistant","content":[{"type":"tool_use","id":"t","name":"Read","input":{}}]}}` + "\n",
		"blank text":    `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"  \n "}]}}` + "\n",
	} {
		path := filepath.Join(t.TempDir(), "t.jsonl")
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		got, err := Summary(path)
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

func TestSummaryTrimsTo120Characters(t *testing.T) {
	long := strings.Repeat("é", 200)
	path := filepath.Join(t.TempDir(), "t.jsonl")
	line := fmt.Sprintf(`{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":%q}]}}`, long+"\nsecond line")
	if err := os.WriteFile(path, []byte(line+"\r\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	got, err := Summary(path)
	if err != nil {
		t.Fatal(err)
	}
	if n := utf8.RuneCountInString(got); n != SummaryMax || !strings.HasSuffix(got, "…") {
		t.Errorf("Summary has %d characters (%q), want %d ending in …", n, got, SummaryMax)
	}
}

func TestSummaryStringContentAndLastTextBlock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "t.jsonl")
	lines := `{"type":"assistant","message":{"role":"assistant","content":"Plain string content."}}` + "\n"
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := Summary(path); got != "Plain string content." {
		t.Errorf("Summary = %q", got)
	}
	lines = `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"first block"},{"type":"tool_use"},{"type":"text","text":"second block"}]}}`
	if err := os.WriteFile(path, []byte(lines), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, _ := Summary(path); got != "second block" {
		t.Errorf("Summary = %q, want the last text block", got)
	}
}

func TestSummaryLargeTranscript(t *testing.T) {
	// A few MB of tool output after the text, including one line far longer
	// than a read chunk.
	path := filepath.Join(t.TempDir(), "t.jsonl")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	fmt.Fprintln(f, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Old text."}]}}`)
	fmt.Fprintln(f, `{"type":"assistant","message":{"role":"assistant","content":[{"type":"text","text":"Latest text, before a big tool result."}]}}`)
	big := strings.Repeat("x", 3<<20)
	fmt.Fprintf(f, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":%q}]}}`+"\n", big)
	for range 1000 {
		fmt.Fprintln(f, `{"type":"user","message":{"role":"user","content":[{"type":"tool_result","content":"ok"}]}}`)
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
