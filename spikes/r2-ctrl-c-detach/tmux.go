package main

import (
	_ "embed"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
	"time"
)

//go:embed tmux.conf
var configTemplate string

//go:embed status.sh
var statusScript []byte

// sessionName is the tmux session the fake agent runs in.
const sessionName = "agent"

// server is a private tmux server on its own socket (tmux -L), with the
// spike's config. It never touches the developer's default server.
type server struct {
	socket string
	dir    string // holds the rendered config, the status script and the agent's state file
	config string
}

// newServer writes the config for the given detach window into a fresh
// temporary directory. The server itself starts with the first session.
func newServer(socket string, window time.Duration) (*server, error) {
	ms := window.Milliseconds()
	if ms < 1 {
		return nil, fmt.Errorf("detach window %v is shorter than 1ms", window)
	}
	dir, err := os.MkdirTemp("", "focus-r2-")
	if err != nil {
		return nil, err
	}
	s := &server{socket: socket, dir: dir, config: filepath.Join(dir, "tmux.conf")}
	status := filepath.Join(dir, "status.sh")
	if err := os.WriteFile(status, statusScript, 0o755); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	conf, err := renderConfig(ms, status)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	if err := os.WriteFile(s.config, []byte(conf), 0o644); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	return s, nil
}

// renderConfig fills in the config template.
func renderConfig(windowMS int64, statusScriptPath string) (string, error) {
	tmpl, err := template.New("tmux.conf").Parse(configTemplate)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = tmpl.Execute(&b, struct {
		WindowMS     int64
		StatusScript string
	}{windowMS, statusScriptPath})
	return b.String(), err
}

// command returns a tmux command on the private socket. TMUX and TMUX_PANE
// are removed from its environment so it works even when the caller runs
// inside tmux.
func (s *server) command(args ...string) *exec.Cmd {
	cmd := exec.Command("tmux", append([]string{"-L", s.socket, "-f", s.config}, args...)...)
	cmd.Env = environWithoutTmux()
	return cmd
}

// run runs a tmux command and returns its trimmed output.
func (s *server) run(args ...string) (string, error) {
	out, err := s.command(args...).CombinedOutput()
	text := strings.TrimSpace(string(out))
	if err != nil {
		return text, fmt.Errorf("tmux %s: %w: %s", strings.Join(args, " "), err, text)
	}
	return text, nil
}

// running reports whether a server already listens on the socket.
func (s *server) running() bool {
	_, err := s.run("list-sessions")
	return err == nil
}

// startSession starts the server, if needed, with a detached session running argv.
func (s *server) startSession(name string, argv []string) error {
	args := append([]string{"new-session", "-d", "-s", name, "-x", "80", "-y", "24"}, argv...)
	_, err := s.run(args...)
	return err
}

// sessionAlive reports whether the session exists and its pane's process is still running.
func (s *server) sessionAlive(name string) (bool, error) {
	if _, err := s.run("has-session", "-t", name); err != nil {
		return false, nil
	}
	dead, err := s.run("display-message", "-p", "-t", name, "#{pane_dead}")
	if err != nil {
		return false, err
	}
	return dead == "0", nil
}

// clients lists the names of the clients attached to the server.
func (s *server) clients() ([]string, error) {
	out, err := s.run("list-clients", "-F", "#{client_name}")
	if err != nil {
		return nil, err
	}
	if out == "" {
		return nil, nil
	}
	return strings.Split(out, "\n"), nil
}

// kill stops the server and removes its directory. It is safe to call more than once.
func (s *server) kill() error {
	var errs []error
	if s.running() {
		if _, err := s.run("kill-server"); err != nil {
			errs = append(errs, err)
		}
	}
	if err := os.RemoveAll(s.dir); err != nil {
		errs = append(errs, err)
	}
	return errors.Join(errs...)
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
