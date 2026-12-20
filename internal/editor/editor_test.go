package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestArgv(t *testing.T) {
	const file = "/data/config.toml"
	for _, tc := range []struct {
		command  string
		line     int
		readOnly bool
		want     []string
	}{
		{"nvim", 0, false, []string{"nvim", "--", file}},
		{"nvim", 12, false, []string{"nvim", "+12", "--", file}},
		{"nvim", 0, true, []string{"nvim", "-R", "--", file}},
		{"nvim", 12, true, []string{"nvim", "-R", "+12", "--", file}},
		{"vim", 0, false, []string{"vim", "--", file}},
		{"vim", 7, false, []string{"vim", "+7", "--", file}},
		{"vim", 0, true, []string{"vim", "-R", "--", file}},
		{"vim", 7, true, []string{"vim", "-R", "+7", "--", file}},
		// A path to vim, and the editor's own flags, kept in front.
		{"/opt/homebrew/bin/nvim -u NONE", 3, true, []string{"/opt/homebrew/bin/nvim", "-u", "NONE", "-R", "+3", "--", file}},
		{"vi", 2, false, []string{"vi", "+2", "--", file}},
		// Editors whose flags Focus doesn't know get the file alone.
		{"code --wait", 0, false, []string{"code", "--wait", file}},
		{"code --wait", 9, true, []string{"code", "--wait", file}},
		{"nano", 4, false, []string{"nano", file}},
		{"emacs", 0, true, []string{"emacs", file}},
		// An empty command is Neovim.
		{"", 5, false, []string{"nvim", "+5", "--", file}},
		{"   ", 0, false, []string{"nvim", "--", file}},
		// A negative line is no line.
		{"nvim", -1, false, []string{"nvim", "--", file}},
	} {
		got := New(tc.command).Argv(file, tc.line, tc.readOnly)
		if !reflect.DeepEqual(got, tc.want) {
			t.Errorf("Argv(%q, line %d, read-only %v) = %q, want %q", tc.command, tc.line, tc.readOnly, got, tc.want)
		}
	}
}

func TestResolve(t *testing.T) {
	env := func(editor string) func(string) string {
		return func(k string) string {
			if k == "EDITOR" {
				return editor
			}
			return ""
		}
	}
	for _, tc := range []struct {
		configured, env, want string
	}{
		{"code --wait", "vim", "code --wait"},
		{"", "vim", "vim"},
		{"  ", "vim", "vim"},
		{"", "", "nvim"},
		{"", "  ", "nvim"},
	} {
		if got := Resolve(tc.configured, env(tc.env)); got != tc.want {
			t.Errorf("Resolve(%q) with EDITOR=%q = %q, want %q", tc.configured, tc.env, got, tc.want)
		}
	}
	t.Setenv("EDITOR", "hx")
	if got := Resolve("", nil); got != "hx" {
		t.Errorf("Resolve with no getenv = %q, want $EDITOR, hx", got)
	}
}

// TestCmdRunsTheEditor runs a script as the editor, which records its
// arguments, so the argv reaches the process as built.
func TestCmdRunsTheEditor(t *testing.T) {
	dir := t.TempDir()
	out := filepath.Join(dir, "args")
	script := filepath.Join(dir, "vim")
	body := "#!/bin/sh\nfor a in \"$@\"; do echo \"$a\"; done > '" + out + "'\necho opened\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	var stdout bytes.Buffer
	if err := New(script).run("/x/config.toml", 3, true, strings.NewReader(""), &stdout, &stdout); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(out)
	if err != nil {
		t.Fatal(err)
	}
	if want := "-R\n+3\n--\n/x/config.toml\n"; string(got) != want {
		t.Errorf("the editor got %q, want %q", got, want)
	}
	if stdout.String() != "opened\n" {
		t.Errorf("the editor's output = %q, want it on the given stream", stdout.String())
	}

	c := New("nano").Cmd("/x/config.toml", 0, false)
	if want := []string{"nano", "/x/config.toml"}; !reflect.DeepEqual(c.Args, want) {
		t.Errorf("Cmd args = %q, want %q", c.Args, want)
	}
}
