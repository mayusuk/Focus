package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func envOf(vars map[string]string) func(string) string {
	return func(k string) string { return vars[k] }
}

const testUUID = "6E2B7C1A-0D7F-4F7B-9E61-2B8D8C1C6A11"

func TestITermSessionUUID(t *testing.T) {
	for _, tc := range []struct {
		name string
		env  map[string]string
		want string
	}{
		{"iTerm2", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:" + testUUID}, testUUID},
		{"another window and tab", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w3t12p2:" + testUUID}, testUUID},
		// Inside tmux the variable can be left over from another tab.
		{"inside tmux", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:" + testUUID,
			"TMUX": "/private/tmp/tmux-501/default,123,0"}, ""},
		// Another terminal may have inherited it from iTerm2.
		{"Terminal.app", map[string]string{"TERM_PROGRAM": "Apple_Terminal", "ITERM_SESSION_ID": "w0t1p0:" + testUUID}, ""},
		// Raise refuses anything but a UUID, so it is checked here too.
		{"lower case", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:" + strings.ToLower(testUUID)}, testUUID},
		{"not a UUID", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:not-a-uuid"}, ""},
		{"no colon", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0"}, ""},
		{"unset", map[string]string{"TERM_PROGRAM": "iTerm.app"}, ""},
	} {
		if got := ITermSessionUUID(envOf(tc.env)); got != tc.want {
			t.Errorf("%s: ITermSessionUUID = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestDetectTerminal(t *testing.T) {
	wd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		env  map[string]string
		want Terminal
	}{
		{"iTerm2", map[string]string{"TERM_PROGRAM": "iTerm.app", "ITERM_SESSION_ID": "w0t1p0:" + testUUID,
			"__CFBundleIdentifier": "com.googlecode.iterm2"},
			Terminal{Program: "iTerm.app", BundleID: "com.googlecode.iterm2", ITermSession: testUUID}},
		{"Terminal.app, no bundle ID in the environment", map[string]string{"TERM_PROGRAM": "Apple_Terminal"},
			Terminal{Program: "Apple_Terminal", BundleID: "com.apple.Terminal"}},
		{"another terminal", map[string]string{"TERM_PROGRAM": "ghostty", "__CFBundleIdentifier": "com.mitchellh.ghostty"},
			Terminal{Program: "ghostty", BundleID: "com.mitchellh.ghostty"}},
		{"TMUX_TMPDIR", map[string]string{"TMUX_TMPDIR": "/Users/dev/.tmux"}, Terminal{TmuxTmpDir: "/Users/dev/.tmux"}},
		{"a relative TMUX_TMPDIR", map[string]string{"TMUX_TMPDIR": "sockets"}, Terminal{TmuxTmpDir: filepath.Join(wd, "sockets")}},
		{"nothing known", map[string]string{}, Terminal{}},
	} {
		// A file that is not a terminal names no tty.
		f, err := os.Create(filepath.Join(t.TempDir(), "not-a-tty"))
		if err != nil {
			t.Fatal(err)
		}
		if got := DetectTerminal(envOf(tc.env), nil, f); got != tc.want {
			t.Errorf("%s: DetectTerminal = %+v, want %+v", tc.name, got, tc.want)
		}
		f.Close()
	}
}

func TestTTYNameRefusesAFile(t *testing.T) {
	f, err := os.Create(filepath.Join(t.TempDir(), "plain"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if name, err := TTYName(f); err == nil {
		t.Errorf("TTYName of a plain file = %q, want an error", name)
	}
	null, err := os.Open(os.DevNull)
	if err != nil {
		t.Fatal(err)
	}
	defer null.Close()
	// /dev/null is a character device, but not a terminal in /dev/tty*.
	if name, err := TTYName(null); err == nil {
		t.Errorf("TTYName of /dev/null = %q, want an error", name)
	}
}
