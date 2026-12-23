//go:build unix

package process

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/unix"
)

// TTYByDevice returns the path of the terminal whose device number is dev,
// such as /dev/ttys003 on macOS or /dev/pts/3 on Linux.
func TTYByDevice(dev uint64) (string, error) {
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
			var st unix.Stat_t
			if unix.Stat(p, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFCHR && uint64(st.Rdev) == dev {
				return p, nil
			}
		}
	}
	return "", fmt.Errorf("no terminal in /dev has device number %#x", dev)
}
