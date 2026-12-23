// Package process finds the agent that ran a hook among the hook's ancestor
// processes, and the terminal that agent runs in, for a session Focus didn't
// start (plan.md K13; Phase 4 plan decision 6). It only reads the process
// table: it never signals a process.
package process

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// Process is one running process, as the process table gives it.
type Process struct {
	PID, PPID int
	// Name is the program's file name, which the system may cut short.
	Name string
	// Started is when the process started. With PID it names one process: an
	// ID used again has another start time.
	Started time.Time
	// TTY is the device number of its controlling terminal; 0 for none.
	TTY uint64
}

// Same reports whether p and q are one process, not two with the same ID.
func (p Process) Same(pid int, started time.Time) bool {
	return p.PID == pid && p.Started.Equal(started)
}

// Table reads the system's processes and terminals.
type Table interface {
	// Process is the process with ID pid, or ErrGone when there is none.
	Process(pid int) (Process, error)
	// TTYName is the path of the terminal with device number dev, such as
	// /dev/ttys003.
	TTYName(dev uint64) (string, error)
}

// ErrGone means there is no such process, such as one that has just ended.
var ErrGone = errors.New("process: no such process")

// ErrNoAgent means no ancestor of the hook can be its agent: there are only
// shells up to the system's first process, as when the agent has ended.
var ErrNoAgent = errors.New("process: no agent among the hook's ancestors")

// maxDepth bounds the walk. A real chain from a hook to its agent is a shell
// or two long.
const maxDepth = 32

// Agent is the process that ran the hook whose parent is from: the first one
// from there upwards that isn't a shell, since agents run a hook through a
// shell, and some through the developer's login shell. Names other than a
// shell's aren't compared with the agent's, as an agent may run under node, or
// under a file named after its version.
func Agent(t Table, from int) (Process, error) {
	pid := from
	for range maxDepth {
		if pid <= 1 {
			return Process{}, ErrNoAgent
		}
		p, err := t.Process(pid)
		if err != nil {
			return Process{}, fmt.Errorf("process %d: %w", pid, err)
		}
		if !shell(p.Name) {
			return p, nil
		}
		pid = p.PPID
	}
	return Process{}, ErrNoAgent
}

// shells are the programs an agent may run a hook through.
var shells = map[string]bool{
	"sh": true, "bash": true, "zsh": true, "dash": true, "ksh": true, "mksh": true, "csh": true, "tcsh": true,
	"fish": true, "nu": true, "elvish": true, "xonsh": true, "pwsh": true,
}

// shell reports whether name is a shell's. A login shell's may start with "-".
func shell(name string) bool { return shells[strings.TrimPrefix(name, "-")] }
