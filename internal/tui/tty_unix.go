//go:build unix

package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// TTYName returns the device path of the terminal f is open on, such as
// /dev/ttys003 on macOS or /dev/pts/3 on Linux: the name tmux gives a
// client attached from it. It looks for the character device in /dev with
// f's device number.
func TTYName(f *os.File) (string, error) {
	var st unix.Stat_t
	if err := unix.Fstat(int(f.Fd()), &st); err != nil {
		return "", fmt.Errorf("stat %s: %w", f.Name(), err)
	}
	if st.Mode&unix.S_IFMT != unix.S_IFCHR {
		return "", fmt.Errorf("%s is not a terminal", f.Name())
	}
	for _, dir := range []string{"/dev", "/dev/pts"} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue
		}
		for _, e := range entries {
			// /dev/tty is every process's own terminal, not this one's name.
			if dir == "/dev" && (!strings.HasPrefix(e.Name(), "tty") || e.Name() == "tty") {
				continue
			}
			p := filepath.Join(dir, e.Name())
			var dst unix.Stat_t
			if unix.Stat(p, &dst) == nil && dst.Mode&unix.S_IFMT == unix.S_IFCHR && dst.Rdev == st.Rdev {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("no device in /dev matches %s", f.Name())
}
