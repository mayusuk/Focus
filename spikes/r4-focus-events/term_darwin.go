//go:build darwin

package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// makeRaw puts the terminal in raw mode and returns a function that restores it.
// Standard library only, so the spike needs no third-party module.
func makeRaw(f *os.File) (restore func() error, err error) {
	fd := int(f.Fd())
	var old syscall.Termios
	if err := ioctl(fd, syscall.TIOCGETA, uintptr(unsafe.Pointer(&old))); err != nil {
		return nil, fmt.Errorf("not a terminal: %w", err)
	}
	raw := old
	raw.Iflag &^= syscall.IGNBRK | syscall.BRKINT | syscall.PARMRK | syscall.ISTRIP | syscall.INLCR | syscall.IGNCR | syscall.ICRNL | syscall.IXON
	raw.Lflag &^= syscall.ECHO | syscall.ECHONL | syscall.ICANON | syscall.ISIG | syscall.IEXTEN
	raw.Cflag &^= syscall.CSIZE | syscall.PARENB
	raw.Cflag |= syscall.CS8
	raw.Cc[syscall.VMIN] = 1
	raw.Cc[syscall.VTIME] = 0
	if err := ioctl(fd, syscall.TIOCSETA, uintptr(unsafe.Pointer(&raw))); err != nil {
		return nil, fmt.Errorf("set raw mode: %w", err)
	}
	return func() error { return ioctl(fd, syscall.TIOCSETA, uintptr(unsafe.Pointer(&old))) }, nil
}

// ttyName returns the device path of the terminal f is open on, such as
// /dev/ttys003, by matching its device number against /dev.
func ttyName(f *os.File) (string, error) {
	var st syscall.Stat_t
	if err := syscall.Fstat(int(f.Fd()), &st); err != nil {
		return "", err
	}
	if st.Mode&syscall.S_IFMT != syscall.S_IFCHR {
		return "", fmt.Errorf("%s is not a terminal", f.Name())
	}
	entries, err := os.ReadDir("/dev")
	if err != nil {
		return "", err
	}
	for _, e := range entries {
		if !strings.HasPrefix(e.Name(), "tty") {
			continue
		}
		p := filepath.Join("/dev", e.Name())
		var dst syscall.Stat_t
		if syscall.Stat(p, &dst) == nil && dst.Rdev == st.Rdev && dst.Mode&syscall.S_IFMT == syscall.S_IFCHR {
			return p, nil
		}
	}
	return "", fmt.Errorf("no /dev/tty* entry matches %s", f.Name())
}

// openPTY opens a pseudo-terminal pair; the tests use it as a stand-in for a
// terminal window. Phase 1 can use github.com/creack/pty.
func openPTY() (master, slave *os.File, err error) {
	fd, err := syscall.Open("/dev/ptmx", syscall.O_RDWR|syscall.O_NOCTTY|syscall.O_CLOEXEC, 0)
	if err != nil {
		return nil, nil, fmt.Errorf("open /dev/ptmx: %w", err)
	}
	master = os.NewFile(uintptr(fd), "/dev/ptmx")
	fail := func(what string, err error) (*os.File, *os.File, error) {
		master.Close()
		return nil, nil, fmt.Errorf("%s: %w", what, err)
	}
	if err := ioctl(fd, syscall.TIOCPTYGRANT, 0); err != nil {
		return fail("grant pty", err)
	}
	if err := ioctl(fd, syscall.TIOCPTYUNLK, 0); err != nil {
		return fail("unlock pty", err)
	}
	var name [128]byte
	if err := ioctl(fd, syscall.TIOCPTYGNAME, uintptr(unsafe.Pointer(&name[0]))); err != nil {
		return fail("pty name", err)
	}
	n := bytes.IndexByte(name[:], 0)
	if n < 0 {
		n = len(name)
	}
	slave, err = os.OpenFile(string(name[:n]), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		return fail("open pty slave", err)
	}
	return master, slave, nil
}

// setWinsize sets the terminal size of a pty.
func setWinsize(f *os.File, rows, cols uint16) error {
	ws := struct{ Row, Col, X, Y uint16 }{rows, cols, 0, 0}
	return ioctl(int(f.Fd()), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&ws)))
}

// flushPTY throws away what is queued on a pty, in both directions. A
// process that exits with output still queued on its terminal waits in the
// kernel for it to drain, where even SIGKILL cannot reach it; a flush lets
// it finish.
func flushPTY(master *os.File) error {
	const fread, fwrite = 1, 2 // <sys/fcntl.h>
	which := int32(fread | fwrite)
	return ioctl(int(master.Fd()), syscall.TIOCFLUSH, uintptr(unsafe.Pointer(&which)))
}

func ioctl(fd int, req uint, arg uintptr) error {
	_, _, e := syscall.Syscall(syscall.SYS_IOCTL, uintptr(fd), uintptr(req), arg)
	if e != 0 {
		return e
	}
	return nil
}
