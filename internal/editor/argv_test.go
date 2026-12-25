package editor

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

// TestArgv is every editor Focus knows, and one it doesn't: with and without
// a line, writable and read-only.
func TestArgv(t *testing.T) {
	onPath(t, "nvim") // for the empty command
	covered := map[string]bool{}
	for _, tc := range []struct {
		command string
		// plain, line, readOnly and both are the command lines for file F
		// alone, at line 7, read-only, and read-only at line 7.
		plain, line, readOnly, both string
	}{
		{"vi", "vi -- F", "vi +7 -- F", "vi -R -- F", "vi -R +7 -- F"},
		{"vim", "vim -- F", "vim +7 -- F", "vim -R -- F", "vim -R +7 -- F"},
		{"nvim", "nvim -- F", "nvim +7 -- F", "nvim -R -- F", "nvim -R +7 -- F"},
		{"nano", "nano F", "nano +7 F", "nano -v F", "nano -v +7 F"},
		{"kak", "kak F", "kak +7 F", "kak -ro F", "kak -ro +7 F"},
		// These have no read-only flag that Focus knows: Launch gives them a
		// copy.
		{"emacs", "emacs F", "emacs +7 F", "emacs F", "emacs +7 F"},
		{"emacsclient", "emacsclient F", "emacsclient +7 F", "emacsclient F", "emacsclient +7 F"},
		{"micro", "micro F", "micro +7 F", "micro F", "micro +7 F"},
		{"hx", "hx F", "hx +7 F", "hx F", "hx +7 F"},
		{"code", "code --wait F", "code --wait --goto F:7", "code --wait F", "code --wait --goto F:7"},
		{"cursor", "cursor --wait F", "cursor --wait --goto F:7", "cursor --wait F", "cursor --wait --goto F:7"},
		{"zed", "zed --wait F", "zed --wait F:7", "zed --wait F", "zed --wait F:7"},
		{"subl", "subl --wait F", "subl --wait F:7", "subl --wait F", "subl --wait F:7"},
		{"ed", "ed F", "ed F", "ed F", "ed F"},

		// A path to the editor, and the developer's own flags, stay in front.
		{"/opt/homebrew/bin/nvim -u NONE", "/opt/homebrew/bin/nvim -u NONE -- F", "/opt/homebrew/bin/nvim -u NONE +7 -- F",
			"/opt/homebrew/bin/nvim -u NONE -R -- F", "/opt/homebrew/bin/nvim -u NONE -R +7 -- F"},
		{"nano -l", "nano -l F", "nano -l +7 F", "nano -l -v F", "nano -l -v +7 F"},
		{"emacs -nw", "emacs -nw F", "emacs -nw +7 F", "emacs -nw F", "emacs -nw +7 F"},
		{"ed -s", "ed -s F", "ed -s F", "ed -s F", "ed -s F"},
		// A command that waits already isn't told twice, and one told not to
		// wait does.
		{"code --wait -n", "code --wait -n F", "code --wait -n --goto F:7", "code --wait -n F", "code --wait -n --goto F:7"},
		{"subl -w", "subl -w F", "subl -w F:7", "subl -w F", "subl -w F:7"},
		{"emacsclient -n -c", "emacsclient -c F", "emacsclient -c +7 F", "emacsclient -c F", "emacsclient -c +7 F"},
		// An empty command is Neovim.
		{"", "nvim -- F", "nvim +7 -- F", "nvim -R -- F", "nvim -R +7 -- F"},
		{"   ", "nvim -- F", "nvim +7 -- F", "nvim -R -- F", "nvim -R +7 -- F"},
	} {
		covered[tc.command] = true
		// A file's name arrives as one word, whatever is in it.
		for _, file := range []string{"/w/a.go", "/w/my notes/a b.go", "/w/-rf"} {
			for _, c := range []struct {
				line     int
				readOnly bool
				want     string
			}{
				{0, false, tc.plain},
				{-1, false, tc.plain}, // a negative line is no line
				{7, false, tc.line},
				{0, true, tc.readOnly},
				{7, true, tc.both},
			} {
				want := strings.Fields(c.want)
				for i, w := range want {
					if w == "F" || w == "F:7" {
						want[i] = file + w[1:]
					}
				}
				if got := New(tc.command).Argv(file, c.line, c.readOnly); !reflect.DeepEqual(got, want) {
					t.Errorf("%q: Argv(%q, line %d, read-only %v) = %q, want %q", tc.command, file, c.line, c.readOnly, got, want)
				}
			}
		}
	}
	for name := range known {
		if !covered[name] {
			t.Errorf("no case for %s, which Focus knows", name)
		}
	}
}

// TestLaunch: an editor whose read-only flag Focus knows opens the file
// itself; any other opens a copy under the file's name, which can't be
// written or replaced and is gone after Close.
func TestLaunch(t *testing.T) {
	const text = "one\ntwo\n"
	file := filepath.Join(t.TempDir(), "a b.sh")
	if err := os.WriteFile(file, []byte(text), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		command  string
		readOnly bool
		copy     bool
	}{
		{"nvim", true, false}, {"nano", true, false}, {"kak", true, false},
		{"nvim", false, false}, {"micro", false, false}, {"ed", false, false},
		{"emacs", true, true}, {"code", true, true}, {"ed", true, true},
	} {
		l, err := New(tc.command).Launch(file, 2, tc.readOnly)
		if err != nil {
			t.Fatal(err)
		}
		if l.Copy != tc.copy {
			t.Errorf("%s, read-only %v: a copy %v, want %v", tc.command, tc.readOnly, l.Copy, tc.copy)
		}
		opened := strings.TrimSuffix(l.Cmd.Args[len(l.Cmd.Args)-1], ":2")
		if !tc.copy {
			if opened != file {
				t.Errorf("%s, read-only %v: opens %q, want the file", tc.command, tc.readOnly, opened)
			}
			if err := l.Close(); err != nil {
				t.Error(err)
			}
			continue
		}
		if opened == file || filepath.Base(opened) != "a b.sh" {
			t.Errorf("%s: opens %q, want a copy called a b.sh", tc.command, opened)
		}
		if b, err := os.ReadFile(opened); err != nil || string(b) != text {
			t.Errorf("%s: the copy holds %q, %v", tc.command, b, err)
		}
		if err := os.WriteFile(opened, []byte("x"), 0o600); err == nil {
			t.Errorf("%s: the copy can be written", tc.command)
		}
		if err := os.Remove(opened); err == nil {
			t.Errorf("%s: the copy can be replaced", tc.command)
		}
		if err := l.Close(); err != nil {
			t.Error(err)
		}
		if _, err := os.Stat(filepath.Dir(opened)); !os.IsNotExist(err) {
			t.Errorf("%s: the copy's folder is still there after Close: %v", tc.command, err)
		}
	}
	if b, err := os.ReadFile(file); err != nil || string(b) != text {
		t.Errorf("the file itself now holds %q, %v", b, err)
	}

	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	if _, err := New("micro").Launch(filepath.Join(tmp, "gone"), 0, true); err == nil {
		t.Error("a file that isn't there was launched")
	}
	if left, _ := os.ReadDir(tmp); len(left) != 0 {
		t.Errorf("a launch that failed left %v", left)
	}
}

// TestRunClosesTheCopy: the copy is deleted when the editor exits, also
// when it fails.
func TestRunClosesTheCopy(t *testing.T) {
	tmp := t.TempDir()
	t.Setenv("TMPDIR", tmp)
	file := filepath.Join(t.TempDir(), "a.go")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"true", "false", "no-such-editor"} {
		err := New(command).run(file, 1, true, nil, nil, nil)
		if (err == nil) != (command == "true") {
			t.Errorf("%s: %v", command, err)
		}
		if left, _ := os.ReadDir(tmp); len(left) != 0 {
			t.Errorf("%s left %v", command, left)
		}
	}
}
