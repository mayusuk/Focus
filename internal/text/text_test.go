package text

import (
	"encoding/json"
	"testing"
)

// Visible and OneLine are tested with the rows that draw them, in
// internal/tui.

func TestFirstAndLastLine(t *testing.T) {
	for in, want := range map[string][2]string{
		"":                                {"", ""},
		" \n\t\n":                         {"", ""},
		"one":                             {"one", "one"},
		"\n\n  Which  index?\r\nA or B\n": {"Which index?", "A or B"},
		"a\x07b\nlast\x1b[31m red\n \n":   {`a\x07b`, "last red"},
	} {
		if got := FirstLine(in); got != want[0] {
			t.Errorf("FirstLine(%q) = %q, want %q", in, got, want[0])
		}
		if got := LastLine(in); got != want[1] {
			t.Errorf("LastLine(%q) = %q, want %q", in, got, want[1])
		}
	}
}

func TestToolInput(t *testing.T) {
	for in, want := range map[string]string{
		"":                                      "",
		`{"command":"rm -rf\n build"}`:          "rm -rf build",
		`{"file_path":"/a/b.go","content":"x"}`: "/a/b.go",
		`{ "n": 1 }`:                            `{"n":1}`,
		`{"command":""}`:                        `{"command":""}`,
		`not json`:                              "not json",
		`{"command":"a\u001b[2Jb"}`:             `a\x1b[2Jb`,
	} {
		if got := ToolInput(json.RawMessage(in)); got != want {
			t.Errorf("ToolInput(%q) = %q, want %q", in, got, want)
		}
	}
}
