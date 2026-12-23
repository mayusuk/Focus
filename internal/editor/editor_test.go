package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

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
