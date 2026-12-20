package tui

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"
)

// ErrInsideTmux is why Focus won't start inside the developer's own tmux
// (FR-033; spec.md, Edge cases).
var ErrInsideTmux = errors.New("Focus can't run inside your own tmux in this version")

// CheckNotInTmux returns ErrInsideTmux when $TMUX is set, as it is in any
// tmux pane. getenv is os.Getenv outside tests.
func CheckNotInTmux(getenv func(string) string) error {
	if getenv("TMUX") != "" {
		return ErrInsideTmux
	}
	return nil
}

// AlreadyOpenError is why a second Focus won't start (FR-033).
type AlreadyOpenError struct {
	// PID is the running Focus's process, 0 when its lock file doesn't say.
	PID int
}

func (e *AlreadyOpenError) Error() string {
	if e.PID <= 0 {
		return "Focus is already open"
	}
	return fmt.Sprintf("Focus is already open (pid %d)", e.PID)
}

// Lock is the single-instance lock: the lock file in the data directory,
// held with flock for as long as Focus runs, and holding its pid. The
// kernel drops a flock when its process ends, however it ends, so a lock
// file left by a dead Focus is free and the next one takes it over. The
// file is opened close-on-exec, so tmux and the editor, which Focus
// starts, never hold it.
type Lock struct {
	f *os.File
}

// TakeLock takes the lock file at path for this process, creating it if
// needed, and writes the pid into it. It returns *AlreadyOpenError when
// another process holds it.
func TakeLock(path string, pid int) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open the lock file: %w", err)
	}
	held, err := tryLock(f)
	if err != nil {
		f.Close()
		return nil, fmt.Errorf("lock %s: %w", path, err)
	}
	if !held {
		other := readPID(f)
		f.Close()
		return nil, &AlreadyOpenError{PID: other}
	}
	if err := writePID(f, pid); err != nil {
		unlock(f)
		f.Close()
		return nil, fmt.Errorf("write the lock file: %w", err)
	}
	return &Lock{f: f}, nil
}

// Release lets the lock go. The file stays: removing it could let two
// processes lock two different files of one name.
func (l *Lock) Release() error {
	if l == nil || l.f == nil {
		return nil
	}
	err := unlock(l.f)
	if cerr := l.f.Close(); err == nil {
		err = cerr
	}
	l.f = nil
	return err
}

func readPID(f *os.File) int {
	b := make([]byte, 32)
	n, _ := f.ReadAt(b, 0)
	pid, err := strconv.Atoi(strings.TrimSpace(string(b[:n])))
	if err != nil {
		return 0
	}
	return pid
}

func writePID(f *os.File, pid int) error {
	if err := f.Truncate(0); err != nil {
		return err
	}
	if _, err := f.WriteAt([]byte(strconv.Itoa(pid)+"\n"), 0); err != nil {
		return err
	}
	return f.Sync()
}
