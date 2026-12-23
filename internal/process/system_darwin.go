package process

import (
	"errors"
	"fmt"
	"time"

	"golang.org/x/sys/unix"
)

// System is the running system's process table, read with sysctl: no other
// program is started, so a look-up takes microseconds.
type System struct{}

var _ Table = System{}

// Process implements Table.
func (System) Process(pid int) (Process, error) {
	k, err := unix.SysctlKinfoProc("kern.proc.pid", pid)
	switch {
	// sysctl succeeds with nothing for a process that isn't there, which
	// SysctlKinfoProc turns into EIO.
	case errors.Is(err, unix.EIO), errors.Is(err, unix.ESRCH):
		return Process{}, ErrGone
	case err != nil:
		return Process{}, fmt.Errorf("read the process table: %w", err)
	case int(k.Proc.P_pid) != pid:
		return Process{}, ErrGone
	}
	p := Process{
		PID:     pid,
		PPID:    int(k.Eproc.Ppid),
		Name:    unix.ByteSliceToString(k.Proc.P_comm[:]),
		Started: time.Unix(k.Proc.P_starttime.Sec, int64(k.Proc.P_starttime.Usec)*1000).UTC(),
	}
	// -1 is NODEV: no controlling terminal.
	if k.Eproc.Tdev != -1 {
		p.TTY = uint64(k.Eproc.Tdev)
	}
	return p, nil
}

// TTYName implements Table.
func (System) TTYName(dev uint64) (string, error) { return TTYByDevice(dev) }
