package tmux

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// fakeTmux puts a tmux on PATH that logs its arguments, runs script for
// list-clients, and succeeds at the rest. It returns the log's path.
func fakeTmux(t *testing.T, listClients string) string {
	t.Helper()
	dir := t.TempDir()
	log := filepath.Join(dir, "log")
	script := "#!/bin/sh\necho \"$*\" >> '" + log + "'\ncase \"$*\" in *list-clients*) " + listClients + ";; esac\n"
	if err := os.WriteFile(filepath.Join(dir, "tmux"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+":/usr/bin:/bin")
	return log
}

func TestDetachClient(t *testing.T) {
	for name, c := range map[string]struct {
		tty, list string
		want      bool
		fails     bool
	}{
		"attached":        {"/dev/ttys003", "printf '/dev/ttys001\\n/dev/ttys003\\n'", true, false},
		"another client":  {"/dev/ttys003", "echo /dev/ttys0031", false, false},
		"no clients":      {"/dev/ttys003", "true", false, false},
		"no server":       {"/dev/ttys003", "echo 'no server running on /tmp/x' >&2; exit 1", false, false},
		"tty not known":   {"", "echo", false, false},
		"tmux went wrong": {"/dev/ttys003", "echo 'lost server' >&2; exit 1", false, true},
	} {
		t.Run(name, func(t *testing.T) {
			log := fakeTmux(t, c.list)
			dir := t.TempDir()
			got, err := Existing(dir, "").DetachClient(c.tty)
			if got != c.want || (err != nil) != c.fails {
				t.Errorf("DetachClient = %v, %v; want %v, an error %v", got, err, c.want, c.fails)
			}
			b, _ := os.ReadFile(log)
			if detached := strings.Contains(string(b), "-L "+SocketName(dir)) && strings.Contains(string(b), "detach-client -t "+c.tty+"\n"); detached != c.want {
				t.Errorf("ran %q; want a detach on the data directory's socket: %v", b, c.want)
			}
			// The config belongs to the Focus that started the server.
			if _, err := os.Stat(filepath.Join(dir, "tmux.conf")); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("Existing wrote the config: %v", err)
			}
		})
	}
}

// TestExistingUsesTheTUIsTmuxTmpDir: tmux looks for the server's socket under
// the TUI's $TMUX_TMPDIR, not under this process's own.
func TestExistingUsesTheTUIsTmuxTmpDir(t *testing.T) {
	for _, c := range []struct{ own, tuis string }{
		{"", "/Users/dev/.tmux"},
		{"/elsewhere", "/Users/dev/.tmux"},
		{"/elsewhere", ""},
	} {
		seen := filepath.Join(t.TempDir(), "seen")
		fakeTmux(t, "echo \"dir=$TMUX_TMPDIR\" >> '"+seen+"'; echo /dev/ttys003")
		t.Setenv("TMUX_TMPDIR", c.own)
		if ok, err := Existing(t.TempDir(), c.tuis).DetachClient("/dev/ttys003"); err != nil || !ok {
			t.Errorf("%+v: DetachClient = %v, %v; want true", c, ok, err)
		}
		if b, err := os.ReadFile(seen); err != nil || string(b) != "dir="+c.tuis+"\n" {
			t.Errorf("%+v: tmux ran with %q, %v; want the TUI's", c, b, err)
		}
	}
}

// TestFindTmuxWithLaunchdsPath: a click runs with launchd's PATH, which
// lacks the folder tmux is in.
func TestFindTmuxWithLaunchdsPath(t *testing.T) {
	empty, brew := t.TempDir(), t.TempDir()
	want := filepath.Join(brew, "tmux")
	if err := os.WriteFile(want, []byte("#!/bin/sh\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", empty)
	if got := findTmux([]string{empty, brew}); got != want {
		t.Errorf("findTmux = %q, want %q", got, want)
	}
	if got := findTmux([]string{empty}); got != "tmux" {
		t.Errorf("findTmux with none installed = %q, want tmux", got)
	}
}
