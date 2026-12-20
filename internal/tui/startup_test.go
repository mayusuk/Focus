package tui

import (
	"bufio"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckNotInTmux(t *testing.T) {
	env := func(tmux string) func(string) string {
		return func(k string) string {
			if k == "TMUX" {
				return tmux
			}
			return ""
		}
	}
	if err := CheckNotInTmux(env("")); err != nil {
		t.Errorf("without $TMUX: %v", err)
	}
	err := CheckNotInTmux(env("/private/tmp/tmux-501/default,1234,0"))
	if !errors.Is(err, ErrInsideTmux) {
		t.Fatalf("with $TMUX: %v, want ErrInsideTmux", err)
	}
	if got := err.Error(); got != "Focus can't run inside your own tmux in this version" {
		t.Errorf("message = %q", got)
	}
}

func readLockFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestTakeLock(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.lock")
	first, err := TakeLock(path, 4242)
	if err != nil {
		t.Fatal(err)
	}
	if got := readLockFile(t, path); got != "4242\n" {
		t.Errorf("lock file = %q, want the pid", got)
	}

	// A second Focus is refused, naming the first one's pid. flock locks
	// belong to open files, so a second open in this process conflicts as
	// another process's would.
	_, err = TakeLock(path, 5353)
	var open *AlreadyOpenError
	if !errors.As(err, &open) || open.PID != 4242 {
		t.Fatalf("second TakeLock: %v, want AlreadyOpenError for pid 4242", err)
	}
	if got := err.Error(); got != "Focus is already open (pid 4242)" {
		t.Errorf("message = %q", got)
	}
	if got := readLockFile(t, path); got != "4242\n" {
		t.Errorf("a refused TakeLock changed the lock file to %q", got)
	}

	if err := first.Release(); err != nil {
		t.Fatal(err)
	}
	if err := first.Release(); err != nil {
		t.Errorf("a second Release: %v", err)
	}
	again, err := TakeLock(path, 5353)
	if err != nil {
		t.Fatalf("TakeLock after Release: %v", err)
	}
	defer again.Release()
	if got := readLockFile(t, path); got != "5353\n" {
		t.Errorf("lock file = %q, want the new pid", got)
	}
}

func TestTakeLockOverALeftFile(t *testing.T) {
	// A lock file a dead Focus left, which no process holds, is taken
	// over.
	path := filepath.Join(t.TempDir(), "focus.lock")
	if err := os.WriteFile(path, []byte("99999999\nmore than a pid\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	l, err := TakeLock(path, 4242)
	if err != nil {
		t.Fatalf("TakeLock over a left file: %v", err)
	}
	defer l.Release()
	if got := readLockFile(t, path); got != "4242\n" {
		t.Errorf("lock file = %q, want only the new pid", got)
	}
}

func TestTakeLockWithoutAPid(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.lock")
	l, err := TakeLock(path, 4242)
	if err != nil {
		t.Fatal(err)
	}
	defer l.Release()
	if err := os.WriteFile(path, []byte("garbage"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, err = TakeLock(path, 5353)
	if err == nil || err.Error() != "Focus is already open" {
		t.Errorf("TakeLock = %v, want the message without a pid", err)
	}
}

func TestTakeLockFailsWithoutADirectory(t *testing.T) {
	_, err := TakeLock(filepath.Join(t.TempDir(), "missing", "focus.lock"), 4242)
	var open *AlreadyOpenError
	if err == nil || errors.As(err, &open) {
		t.Errorf("TakeLock in a missing directory = %v, want an open error", err)
	}
}

// lockHolderEnv makes the test binary a process that takes the lock named
// in it, says so, and holds it until killed.
const lockHolderEnv = "FOCUS_TUI_TEST_HOLD_LOCK"

func TestMain(m *testing.M) {
	if path := os.Getenv(lockHolderEnv); path != "" {
		// The lock is held until the process dies.
		if _, err := TakeLock(path, os.Getpid()); err != nil {
			fmt.Println("error:", err)
			os.Exit(1)
		}
		fmt.Println("locked")
		select {}
	}
	os.Exit(m.Run())
}

// TestLockHeldByAnotherProcess runs a second process that holds the lock,
// checks this one is refused with its pid, then kills it and checks the
// lock it left is taken over.
func TestLockHeldByAnotherProcess(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.lock")
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), lockHolderEnv+"="+path)
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	killed := false
	t.Cleanup(func() {
		if !killed {
			cmd.Process.Kill()
			cmd.Wait()
		}
	})
	line, err := bufio.NewReader(out).ReadString('\n')
	if err != nil || strings.TrimSpace(line) != "locked" {
		t.Fatalf("the lock holder said %q, %v", line, err)
	}

	_, err = TakeLock(path, os.Getpid())
	var open *AlreadyOpenError
	if !errors.As(err, &open) || open.PID != cmd.Process.Pid {
		t.Fatalf("TakeLock while another process holds it: %v, want pid %d", err, cmd.Process.Pid)
	}

	// Killed, the holder leaves its pid in the file and no lock.
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	killed = true
	if got, want := readLockFile(t, path), fmt.Sprintf("%d\n", cmd.Process.Pid); got != want {
		t.Fatalf("lock file = %q, want the dead process's pid %q", got, want)
	}
	l, err := TakeLock(path, os.Getpid())
	if err != nil {
		t.Fatalf("TakeLock after the holder died: %v", err)
	}
	defer l.Release()
	if got, want := readLockFile(t, path), fmt.Sprintf("%d\n", os.Getpid()); got != want {
		t.Errorf("lock file = %q, want %q", got, want)
	}
}
