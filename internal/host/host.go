// Package host is where agent sessions run: the SessionHost interface and its
// Target and Exit types (plan.md, Interfaces). Version 1 has one
// implementation, a private tmux server (internal/host/tmux); a ConPTY host
// for Windows and hosts on other machines come later.
package host

import (
	"fmt"
	"syscall"
)

// SessionHost starts agent sessions and lets Focus reach them: paste a reply,
// read the screen, attach in place, stop, and learn how a session ended.
//
// tmux in version 1; a ConPTY host for Windows and remote hosts later.
type SessionHost interface {
	Where() string // "this Mac" in version 1 (FR-034)
	Start(id, dir string, argv []string, env map[string]string) (Target, error)
	Paste(t Target, text string) error // paste buffer, then Enter
	Capture(t Target, lines int) (string, error)
	Attach(t Target) error // returns when the developer detaches
	Stop(t Target) error
	Exit(t Target) (*Exit, error) // nil while running
}

// Target names a session on its host. For tmux it is the session's name,
// which the store keeps as the session's tmux target.
type Target string

// Exit is how a session's program ended.
type Exit struct {
	// Status is the program's exit status, when it exited by itself.
	Status int
	// Signal is the number of the signal that killed the program, or 0.
	Signal int
	// Lost: the session is gone, so how it ended is unknown. The host
	// restarted, or the machine rebooted. The rules count it as clean
	// (plan.md, Fact table).
	Lost bool
}

// Clean reports whether the program ended without an error: exit status 0
// and no signal, or lost.
func (e Exit) Clean() bool {
	return e.Lost || (e.Signal == 0 && e.Status == 0)
}

// String describes the exit for a session's detail line and the logs.
func (e Exit) String() string {
	switch {
	case e.Lost:
		return "lost"
	case e.Signal != 0:
		return fmt.Sprintf("killed by signal %d (%s)", e.Signal, syscall.Signal(e.Signal))
	default:
		return fmt.Sprintf("exit status %d", e.Status)
	}
}
