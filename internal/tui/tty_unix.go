//go:build unix

package tui

import (
	"fmt"
	"os"

	"golang.org/x/sys/unix"

	"github.com/mayusuk/focus/internal/process"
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
	name, err := process.TTYByDevice(uint64(st.Rdev))
	if err != nil {
		return "", fmt.Errorf("%s: %w", f.Name(), err)
	}
	return name, nil
}
