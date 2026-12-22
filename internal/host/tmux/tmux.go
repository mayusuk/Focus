// Package tmux is version 1's SessionHost: a private tmux server on its own
// socket (tmux -L), with Focus's own config (plan.md, K2, K5 and K6). Every
// tmux call names the socket and the rendered config, so Focus never touches
// the developer's default tmux server. The server outlives Focus, so sessions
// keep running when Focus closes (SC-007).
package tmux

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"

	"golang.org/x/sys/unix"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
)

// StopWait is how long Stop waits for a program to exit after its Ctrl-C
// before it kills the session.
const StopWait = 5 * time.Second

// Server is a private tmux server. It starts with its first session.
type Server struct {
	socket string
	config string // the rendered config file
	bin    string // the tmux binary; "tmux", from PATH, when empty
	// env is added to the environment of each tmux command.
	env []string

	stopWait time.Duration
}

var _ host.SessionHost = (*Server)(nil)

// New writes the config rendered from s to configPath and returns the server
// on socket. The server reads the config when it starts; one that is already
// running keeps the config it has until the next Attach loads this one.
func New(socket, configPath string, s Settings) (*Server, error) {
	if socket == "" || strings.ContainsAny(socket, "/\x00") {
		return nil, fmt.Errorf("tmux socket name %q is empty or holds a slash", socket)
	}
	text, err := RenderConfig(s)
	if err != nil {
		return nil, err
	}
	if err := writeFileAtomic(configPath, []byte(text)); err != nil {
		return nil, fmt.Errorf("writing the tmux config: %w", err)
	}
	return &Server{socket: socket, config: configPath, stopWait: StopWait}, nil
}

// ForDataDir returns the server for a data directory: its socket name comes
// from the directory (SocketName), so two data directories never share a
// server, and its config is tmux.conf in the directory.
func ForDataDir(dataDir string, s Settings) (*Server, error) {
	return New(SocketName(dataDir), filepath.Join(dataDir, "tmux.conf"), s)
}

// binDirs are where tmux is usually installed on macOS. A notification
// click runs from launchd, whose PATH has none of them.
var binDirs = []string{"/opt/homebrew/bin", "/usr/local/bin", "/opt/local/bin"}

// Existing returns the server of a data directory for a process that only
// talks to the one already running, such as focus open: it leaves the
// config as it is, and finds tmux even when PATH doesn't name its folder.
// tmpDir is the TUI's $TMUX_TMPDIR, empty when it has none: tmux looks for
// the server's socket under it, and this process's own may differ.
// Start sessions with ForDataDir's server instead.
func Existing(dataDir, tmpDir string) *Server {
	return &Server{socket: SocketName(dataDir), config: filepath.Join(dataDir, "tmux.conf"),
		bin: findTmux(binDirs), env: []string{"TMUX_TMPDIR=" + tmpDir}, stopWait: StopWait}
}

// findTmux returns tmux from PATH, or else from the first of dirs that has
// it. It returns "tmux" when none does, so running it says what is missing.
func findTmux(dirs []string) string {
	if p, err := exec.LookPath("tmux"); err == nil {
		return p
	}
	for _, dir := range dirs {
		if p, err := exec.LookPath(filepath.Join(dir, "tmux")); err == nil {
			return p
		}
	}
	return "tmux"
}

// SocketName derives a tmux socket name from a data directory: "focus-" and
// a short hash of its path.
func SocketName(dataDir string) string {
	sum := sha256.Sum256([]byte(filepath.Clean(dataDir)))
	return "focus-" + hex.EncodeToString(sum[:6])
}

// Socket is the server's socket name (tmux -L).
func (s *Server) Socket() string { return s.socket }

// ConfigPath is the rendered config file (tmux -f).
func (s *Server) ConfigPath() string { return s.config }

// Where names the place sessions run (FR-034).
func (s *Server) Where() string { return config.Host }

// sessionName matches the session IDs Focus uses as tmux session names.
// tmux turns ":" and "." into "_", and other characters would need quoting,
// so anything else is refused.
var sessionName = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)

// Start makes a detached session named id in dir, running argv directly,
// with env set in it.
func (s *Server) Start(id, dir string, argv []string, env map[string]string) (host.Target, error) {
	if !sessionName.MatchString(id) {
		return "", fmt.Errorf("session id %q: only letters, digits, - and _ are allowed", id)
	}
	if len(argv) == 0 || argv[0] == "" {
		return "", errors.New("no command to start")
	}
	if strings.HasPrefix(argv[0], "-") {
		return "", fmt.Errorf("command %q starts with -", argv[0])
	}
	args := []string{"new-session", "-d", "-s", id, "-c", dir}
	keys := make([]string, 0, len(env))
	for k := range env {
		if k == "" || strings.ContainsAny(k, "=\x00") {
			return "", fmt.Errorf("environment variable name %q is empty or holds =", k)
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		args = append(args, "-e", k+"="+env[k])
	}
	// tmux runs a lone argument through sh -c, and more than one directly.
	// env runs the program without a shell.
	if len(argv) == 1 {
		argv = []string{"/usr/bin/env", argv[0]}
	}
	args = append(args, argv...)
	if _, err := s.run(nil, args...); err != nil {
		return "", err
	}
	return host.Target(id), nil
}

// pasteSeq tells apart the buffers of pastes that overlap.
var pasteSeq atomic.Int64

// Paste puts text into the session's pane as one bracketed paste, then
// presses Enter (K6).
func (s *Server) Paste(t host.Target, text string) error {
	if text != "" {
		buf := fmt.Sprintf("focus-%d-%d", os.Getpid(), pasteSeq.Add(1))
		if _, err := s.run(strings.NewReader(text), "load-buffer", "-b", buf, "-"); err != nil {
			return err
		}
		if _, err := s.run(nil, "paste-buffer", "-p", "-d", "-b", buf, "-t", paneTarget(t)); err != nil {
			s.run(nil, "delete-buffer", "-b", buf)
			return err
		}
	}
	_, err := s.run(nil, "send-keys", "-t", paneTarget(t), "Enter")
	return err
}

// Capture returns the last lines lines of the pane's text, history included,
// without escape codes. Wrapped lines are joined, trailing spaces and blank
// lines at the bottom are dropped.
func (s *Server) Capture(t host.Target, lines int) (string, error) {
	if lines < 1 {
		return "", fmt.Errorf("capture of %d lines", lines)
	}
	out, err := s.run(nil, "capture-pane", "-p", "-J", "-t", paneTarget(t), "-S", strconv.Itoa(-lines))
	if err != nil {
		return "", err
	}
	return lastLines(out, lines), nil
}

// lastLines trims trailing spaces from each line of text and blank lines
// from its end, and returns its last n lines.
func lastLines(text string, n int) string {
	all := strings.Split(text, "\n")
	for i, l := range all {
		all[i] = strings.TrimRight(l, " ")
	}
	for len(all) > 0 && all[len(all)-1] == "" {
		all = all[:len(all)-1]
	}
	if len(all) > n {
		all = all[len(all)-n:]
	}
	return strings.Join(all, "\n")
}

// Attach attaches the developer's terminal to the session, with this
// process's own stdin, stdout and stderr, and returns when the client
// detaches.
//
// First it loads the config into the server, which outlives Focus and so may
// have started with an older one, without the client-focus hooks that say
// whether Focus is in front, or with another detach key. A server that can't
// load it keeps what it has: that must not keep the developer from the
// session.
func (s *Server) Attach(t host.Target) error {
	_ = s.reload()
	cmd := s.attachCommand(t)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("tmux attach -t %s: %w", t, err)
	}
	return nil
}

// reload loads the config file into the running server. The config can be
// loaded any number of times (tmux.conf.tmpl).
func (s *Server) reload() error {
	_, err := s.run(nil, "source-file", globEscape(s.config))
	return err
}

// globEscape keeps source-file, which takes a glob pattern, from reading
// path as one.
func globEscape(path string) string {
	return strings.NewReplacer(`\`, `\\`, `*`, `\*`, `?`, `\?`, `[`, `\[`).Replace(path)
}

// attachCommand is the tmux client Attach runs, for tests to run on a pty.
func (s *Server) attachCommand(t host.Target) *exec.Cmd {
	return s.command("attach-session", "-t", sessionTarget(t))
}

// DetachClient detaches the client attached from terminal device tty, such
// as /dev/ttys003, and reports whether there was one. The session it showed
// keeps running. A server that isn't running has no clients.
func (s *Server) DetachClient(tty string) (bool, error) {
	if tty == "" {
		return false, nil
	}
	out, err := s.run(nil, "list-clients", "-F", "#{client_tty}")
	if err != nil {
		if isMissing(err) {
			return false, nil
		}
		return false, err
	}
	if !slices.Contains(strings.Split(strings.TrimSpace(out), "\n"), tty) {
		return false, nil
	}
	if _, err := s.run(nil, "detach-client", "-t", tty); err != nil {
		// It may have detached by itself since the list.
		if strings.Contains(err.Error(), "can't find client") {
			return false, nil
		}
		return false, err
	}
	return true, nil
}

// Stop sends the program Ctrl-C, waits up to StopWait for it to exit, then
// kills the session. A session that is already gone is not an error.
func (s *Server) Stop(t host.Target) error {
	st, err := s.pane(t)
	if err != nil {
		if isMissing(err) {
			return nil
		}
		return err
	}
	if !st.dead {
		if _, err := s.run(nil, "send-keys", "-t", paneTarget(t), "C-c"); err != nil {
			if isMissing(err) {
				return nil
			}
			return err
		}
		for deadline := time.Now().Add(s.stopWait); time.Now().Before(deadline); {
			time.Sleep(50 * time.Millisecond)
			st, err := s.pane(t)
			if err != nil {
				if isMissing(err) {
					return nil
				}
				return err
			}
			if st.dead {
				break
			}
		}
	}
	if _, err := s.run(nil, "kill-session", "-t", sessionTarget(t)); err != nil && !isMissing(err) {
		return err
	}
	return nil
}

// Exit returns nil while the session's program runs, and how it ended once
// it has. A session that no longer exists, because it was stopped or killed,
// or the server or the machine restarted, is lost.
func (s *Server) Exit(t host.Target) (*host.Exit, error) {
	st, err := s.pane(t)
	if err != nil {
		if isMissing(err) {
			return &host.Exit{Lost: true}, nil
		}
		return nil, err
	}
	if !st.dead {
		return nil, nil
	}
	switch {
	case st.signal != "":
		n, err := ParseSignal(st.signal)
		if err != nil {
			return nil, fmt.Errorf("tmux pane_dead_signal: %w", err)
		}
		return &host.Exit{Signal: n}, nil
	case st.status != "":
		n, err := strconv.Atoi(st.status)
		if err != nil {
			return nil, fmt.Errorf("tmux pane_dead_status %q: %w", st.status, err)
		}
		return &host.Exit{Status: n}, nil
	default:
		// The pane has closed but tmux has not collected the exit status
		// yet; it will on its next turn.
		return nil, nil
	}
}

// ParseSignal reads the signal in tmux's #{pane_dead_signal}, which the
// pane-died hook also passes on. tmux built where the C library has
// sys_signame, as on macOS, gives the signal's name in lower case ("kill");
// elsewhere it gives the number ("9"). Both give the number, as is "SIGKILL".
func ParseSignal(s string) (int, error) {
	if n, err := strconv.Atoi(s); err == nil {
		if n < 1 {
			return 0, fmt.Errorf("signal %q is not a signal number", s)
		}
		return n, nil
	}
	name := strings.ToUpper(s)
	if !strings.HasPrefix(name, "SIG") {
		name = "SIG" + name
	}
	if n := unix.SignalNum(name); n != 0 {
		return int(n), nil
	}
	return 0, fmt.Errorf("unknown signal %q", s)
}

type paneState struct {
	dead           bool
	status, signal string
}

// paneFormat is what pane asks display-message for. The session's name
// comes first, so output that isn't about the session can be told apart.
const paneFormat = "#{session_name}:#{pane_dead}:#{pane_dead_status}:#{pane_dead_signal}"

// errNoPane is display-message finding no pane for a session. isMissing
// counts it as a missing session.
var errNoPane = errors.New("tmux has no pane for the session")

// pane reads whether the session's pane is dead, and its exit status or
// signal. A session the running server doesn't have gives an error that
// isMissing reports.
func (s *Server) pane(t host.Target) (paneState, error) {
	out, err := s.run(nil, "display-message", "-p", "-t", paneTarget(t), paneFormat)
	if err != nil {
		return paneState{}, err
	}
	return parsePaneState(t, out)
}

// parsePaneState reads display-message's paneFormat output for t. tmux lets
// display-message run without its target (-t is CMD_FIND_CANFAIL), so a
// session the server doesn't have does not fail the command: it exits 0 and
// every field is empty. Any session name but t's is taken as that, never as
// t's pane.
func parsePaneState(t host.Target, out string) (paneState, error) {
	parts := strings.Split(strings.TrimRight(out, "\r\n"), ":")
	if len(parts) != 4 {
		return paneState{}, fmt.Errorf("tmux pane state %q: want four fields", out)
	}
	if parts[0] != string(t) {
		return paneState{}, fmt.Errorf("session %q: %w", t, errNoPane)
	}
	return paneState{dead: parts[1] == "1", status: parts[2], signal: parts[3]}, nil
}

// sessionTarget names the session t exactly: without the "=", tmux would
// take a session whose name starts with t's when t's is gone.
func sessionTarget(t host.Target) string { return "=" + string(t) }

// paneTarget names the active pane of the session t exactly.
func paneTarget(t host.Target) string { return "=" + string(t) + ":" }

// tmuxError is a tmux command that ran and failed.
type tmuxError struct {
	args   []string
	err    error
	output string
}

func (e *tmuxError) Error() string {
	return fmt.Sprintf("tmux %s: %v: %s", strings.Join(e.args, " "), e.err, e.output)
}

func (e *tmuxError) Unwrap() error { return e.err }

// isMissing reports whether err says the session, or its whole server, is
// not there.
func isMissing(err error) bool {
	if errors.Is(err, errNoPane) {
		return true
	}
	var te *tmuxError
	if !errors.As(err, &te) {
		return false
	}
	var exit *exec.ExitError
	if !errors.As(te.err, &exit) {
		return false
	}
	out := te.output
	return strings.Contains(out, "can't find session") ||
		strings.Contains(out, "can't find window") ||
		strings.Contains(out, "can't find pane") ||
		strings.Contains(out, "no server running") ||
		(strings.Contains(out, "error connecting to") && strings.Contains(out, "No such file or directory"))
}

// command returns a tmux command on the private socket with Focus's config.
// TMUX and TMUX_PANE are left out of its environment, so it works even
// when the caller runs inside tmux.
func (s *Server) command(args ...string) *exec.Cmd {
	bin := s.bin
	if bin == "" {
		bin = "tmux"
	}
	cmd := exec.Command(bin, append([]string{"-L", s.socket, "-f", s.config}, args...)...)
	cmd.Env = append(environWithoutTmux(), s.env...)
	return cmd
}

// run runs a tmux command, with stdin when it is not nil, and returns its
// standard output. A failure carries tmux's error message.
func (s *Server) run(stdin io.Reader, args ...string) (string, error) {
	cmd := s.command(args...)
	cmd.Stdin = stdin
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = strings.TrimSpace(stdout.String())
		}
		return "", &tmuxError{args: args, err: err, output: msg}
	}
	return stdout.String(), nil
}

// environWithoutTmux is os.Environ without TMUX and TMUX_PANE.
func environWithoutTmux() []string {
	var env []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			continue
		}
		env = append(env, kv)
	}
	return env
}

// writeFileAtomic writes data to path through a temporary file in the same
// folder, so a tmux server starting at that moment never reads half a config.
func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".tmux.conf-*")
	if err != nil {
		return err
	}
	_, werr := f.Write(data)
	cerr := f.Close()
	if err := errors.Join(werr, cerr); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Chmod(f.Name(), 0o644); err != nil {
		os.Remove(f.Name())
		return err
	}
	if err := os.Rename(f.Name(), path); err != nil {
		os.Remove(f.Name())
		return err
	}
	return nil
}
