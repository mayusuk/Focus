package editor

import (
	"bytes"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// onPath makes PATH one folder, which holds only programs called names.
func onPath(t *testing.T, names ...string) {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir)
}

// TestDefault: with no editor named, Focus takes Neovim, or else what the Mac
// has, so that a fresh one can edit its config (J0).
func TestDefault(t *testing.T) {
	for _, tc := range []struct {
		installed []string
		want      string
	}{
		{[]string{"nvim", "vim", "vi"}, "nvim"},
		{[]string{"vi", "vim"}, "vim"},
		{[]string{"vi", "nano"}, "vi"},
		{[]string{"nano"}, "nvim"},
		{nil, "nvim"},
	} {
		onPath(t, tc.installed...)
		if got := Default(); got != tc.want {
			t.Errorf("with %q installed: Default() = %q, want %q", tc.installed, got, tc.want)
		}
		if got := Resolve("", func(string) string { return "" }); got != tc.want {
			t.Errorf("with %q installed: Resolve = %q, want %q", tc.installed, got, tc.want)
		}
		if got := New("").Argv("/x", 0, false)[0]; got != tc.want {
			t.Errorf("with %q installed: an empty command runs %q, want %q", tc.installed, got, tc.want)
		}
	}
	// One the developer names is taken as it is, installed or not.
	onPath(t, "vim")
	if got := Resolve("nvim", nil); got != "nvim" {
		t.Errorf("Resolve(nvim) = %q, want the config's editor", got)
	}
}

func TestResolve(t *testing.T) {
	onPath(t, "nvim")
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
