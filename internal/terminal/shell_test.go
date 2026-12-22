package terminal

import (
	"slices"
	"testing"
)

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/local/bin/focus": "/usr/local/bin/focus",
		"--open":               "--open",
		"FOCUS_HOME=/tmp/x":    "FOCUS_HOME=/tmp/x",
		"":                     "''",
		"a b":                  "'a b'",
		"it's":                 `'it'\''s'`,
		"$HOME":                "'$HOME'",
		"a\nb":                 "'a\nb'",
	} {
		if got := ShellQuote(in); got != want {
			t.Errorf("ShellQuote(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestShellJoin(t *testing.T) {
	if got, want := ShellJoin("/bin/focus", "--open", "s 1"), "/bin/focus --open 's 1'"; got != want {
		t.Errorf("ShellJoin = %q, want %q", got, want)
	}
	// A line that starts with "-" would read as an option to osascript.
	if got, want := ShellJoin("-x", "-y"), "'-x' -y"; got != want {
		t.Errorf("ShellJoin = %q, want %q", got, want)
	}
	for _, words := range [][]string{awkwardArgs, {"-x", "it's", ""}} {
		if got := sh(t, ShellJoin(words...)); !slices.Equal(got, words) {
			t.Errorf("sh reads %q, want %q", got, words)
		}
	}
}
