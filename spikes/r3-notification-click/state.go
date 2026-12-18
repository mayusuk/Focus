package main

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

// Terminal apps the spike can raise, as TERM_PROGRAM names them.
const (
	AppITerm2   = "iTerm.app"
	AppTerminal = "Apple_Terminal"
)

// WindowRef is where the TUI stand-in runs: the spike's version of the `ui`
// table's window column (plan.md, Data and state).
type WindowRef struct {
	PID     int       `json:"pid"`
	App     string    `json:"app"`                // TERM_PROGRAM
	ITermID string    `json:"iterm_id,omitempty"` // the UUID part of ITERM_SESSION_ID
	TTY     string    `json:"tty,omitempty"`      // for Terminal.app, e.g. /dev/ttys003
	InTmux  bool      `json:"in_tmux,omitempty"`  // TMUX was set: TERM_PROGRAM is tmux's, not the terminal's
	Session string    `json:"session,omitempty"`  // the session it was started at
	Started time.Time `json:"started"`
}

var uuidRe = regexp.MustCompile(`^[0-9A-Fa-f]{8}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{4}-[0-9A-Fa-f]{12}$`)

// ParseITermSessionID returns the UUID from iTerm2's ITERM_SESSION_ID, which
// looks like "w0t1p0:6A1D2B9C-...". The "w0t1p0" part is the window, tab and
// pane index at launch and goes stale when tabs move; the UUID is what
// AppleScript's `id of session` returns.
func ParseITermSessionID(v string) (string, error) {
	if v == "" {
		return "", errors.New("ITERM_SESSION_ID is empty")
	}
	id := v
	if i := strings.LastIndexByte(v, ':'); i >= 0 {
		id = v[i+1:]
	}
	if !uuidRe.MatchString(id) {
		return "", fmt.Errorf("ITERM_SESSION_ID %q has no session UUID", v)
	}
	return strings.ToUpper(id), nil
}

// DetectWindow builds the stand-in's WindowRef from its environment and tty.
//
// Inside tmux it ignores ITERM_SESSION_ID. A pane inherits the environment of
// the client that created the tmux session, and tmux does not refresh
// ITERM_SESSION_ID when the session is attached later from another tab or
// another terminal, so the value can name a tab that does not show this pane,
// or one that is closed. Such a ref fails Validate, so open starts a new
// window rather than raising the wrong tab.
func DetectWindow(getenv func(string) string, tty string) WindowRef {
	w := WindowRef{App: getenv("TERM_PROGRAM"), InTmux: getenv("TMUX") != ""}
	if !w.InTmux {
		if id, err := ParseITermSessionID(getenv("ITERM_SESSION_ID")); err == nil {
			w.ITermID = id
			if w.App != AppTerminal {
				w.App = AppITerm2
			}
		}
	}
	if strings.HasPrefix(tty, "/dev/") {
		w.TTY = tty
	}
	return w
}

// Validate reports whether the ref names a window the spike knows how to raise.
func (w WindowRef) Validate() error {
	if w.PID <= 0 {
		return errors.New("no pid")
	}
	if w.InTmux {
		// Inside tmux the tty is tmux's pane, not the terminal's tab, and
		// ITERM_SESSION_ID may be left over from another tab (DetectWindow).
		return errors.New("running inside tmux, so neither the tty nor ITERM_SESSION_ID names the terminal's tab")
	}
	switch w.App {
	case AppITerm2:
		if !uuidRe.MatchString(w.ITermID) {
			return fmt.Errorf("iTerm2 session id %q is not a UUID", w.ITermID)
		}
	case AppTerminal:
		if !strings.HasPrefix(w.TTY, "/dev/tty") {
			return fmt.Errorf("Terminal.app tty %q is not a /dev/tty path", w.TTY)
		}
	default:
		return fmt.Errorf("terminal %q is not iTerm2 or Terminal.app", w.App)
	}
	return nil
}

// ParseWindowRef reads a recorded state file.
func ParseWindowRef(b []byte) (WindowRef, error) {
	var w WindowRef
	if err := json.Unmarshal(b, &w); err != nil {
		return WindowRef{}, fmt.Errorf("state file: %w", err)
	}
	if err := w.Validate(); err != nil {
		return w, fmt.Errorf("state file: %w", err)
	}
	return w, nil
}

// Store keeps the spike's state in one directory: the stand-in's window
// (tui.json, touched as a heartbeat), the open requests (requests.jsonl,
// standing in for the `requests` table) and click.log.
type Store struct{ Dir string }

func (s Store) statePath() string    { return filepath.Join(s.Dir, "tui.json") }
func (s Store) requestsPath() string { return filepath.Join(s.Dir, "requests.jsonl") }
func (s Store) logPath() string      { return filepath.Join(s.Dir, "click.log") }

// Record writes the stand-in's window.
func (s Store) Record(w WindowRef) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(w, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.statePath() + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, s.statePath())
}

// Heartbeat marks the stand-in as alive now.
func (s Store) Heartbeat(now time.Time) error { return os.Chtimes(s.statePath(), now, now) }

// Forget removes the state file if it still belongs to pid.
func (s Store) Forget(pid int) {
	if b, err := os.ReadFile(s.statePath()); err == nil {
		var w WindowRef
		if json.Unmarshal(b, &w) == nil && w.PID == pid {
			os.Remove(s.statePath())
		}
	}
}

// Load returns the recorded window and when it last beat. ok is false when
// nothing is recorded.
func (s Store) Load() (w WindowRef, beat time.Time, ok bool, err error) {
	b, err := os.ReadFile(s.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return WindowRef{}, time.Time{}, false, nil
	}
	if err != nil {
		return WindowRef{}, time.Time{}, false, err
	}
	fi, err := os.Stat(s.statePath())
	if err != nil {
		return WindowRef{}, time.Time{}, false, err
	}
	w, err = ParseWindowRef(b)
	return w, fi.ModTime(), true, err
}

// Request is one "open session X" request.
type Request struct {
	Session string    `json:"session"`
	At      time.Time `json:"at"`
}

// AddRequest appends a request for the stand-in to pick up.
func (s Store) AddRequest(r Request) error {
	if err := os.MkdirAll(s.Dir, 0o700); err != nil {
		return err
	}
	b, err := json.Marshal(r)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(s.requestsPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(b, '\n'))
	return err
}

// ReadRequests returns the complete requests written after byte offset from,
// and the offset to read from next time. A half-written last line is left
// for the next read.
func (s Store) ReadRequests(from int64) ([]Request, int64, error) {
	f, err := os.Open(s.requestsPath())
	if errors.Is(err, os.ErrNotExist) {
		return nil, from, nil
	}
	if err != nil {
		return nil, from, err
	}
	defer f.Close()
	if _, err := f.Seek(from, io.SeekStart); err != nil {
		return nil, from, err
	}
	var out []Request
	r := bufio.NewReader(f)
	for {
		line, err := r.ReadBytes('\n')
		if err != nil { // io.EOF: an incomplete or empty tail
			return out, from, nil
		}
		from += int64(len(line))
		var req Request
		if json.Unmarshal(line, &req) == nil && req.Session != "" {
			out = append(out, req)
		}
	}
}

// RequestsEnd is the current end of the requests file, so a fresh stand-in
// skips requests made before it started.
func (s Store) RequestsEnd() int64 {
	if fi, err := os.Stat(s.requestsPath()); err == nil {
		return fi.Size()
	}
	return 0
}

// Logf appends a line to click.log, the evidence for FINDINGS.md. Errors are
// ignored: the log must never stop a click from working.
func (s Store) Logf(format string, args ...any) {
	if os.MkdirAll(s.Dir, 0o700) != nil {
		return
	}
	f, err := os.OpenFile(s.logPath(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s pid=%d %s\n", time.Now().Format(time.RFC3339), os.Getpid(), fmt.Sprintf(format, args...))
}

// pidAlive reports whether a process with this pid exists.
func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
