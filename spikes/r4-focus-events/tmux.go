package main

import (
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"text/template"
)

//go:embed tmux.conf
var configTemplate string

// sessionName is the tmux session the program runs in.
const sessionName = "focus"

// asMainEnv makes the test binary act as the spike's main, so the tests can
// run it inside tmux and as the hook command.
const asMainEnv = "FOCUS_R4_AS_MAIN"

// server is a private tmux server on its own socket (tmux -L), with the
// spike's config. It never touches the developer's default server.
type server struct {
	socket string
	dir    string // holds the rendered config and the hook script
	config string
}

// newServer writes the config and the hook script into a fresh temporary
// directory. The hooks run exe to append to logPath. The server itself starts
// with the first session.
func newServer(socket, exe, logPath string) (*server, error) {
	dir, err := os.MkdirTemp("", "focus-r4-")
	if err != nil {
		return nil, err
	}
	s := &server{socket: socket, dir: dir, config: filepath.Join(dir, "tmux.conf")}
	hook := filepath.Join(dir, "hook.sh")
	if err := os.WriteFile(hook, []byte(hookScript(exe, logPath)), 0o755); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	conf, err := renderConfig(hook)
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

// hookScript is the script the tmux hooks run: it hands its arguments
// (hook name, client, pane) to `<exe> hooklog`.
func hookScript(exe, logPath string) string {
	return "#!/bin/sh\n# Written by Focus spike R4: log one tmux hook call.\n" +
		"exec env " + asMainEnv + "=1 " + shellQuote(exe) + " hooklog -log " + shellQuote(logPath) + ` "$@"` + "\n"
}

// renderConfig fills in the config template.
func renderConfig(hookPath string) (string, error) {
	if strings.ContainsAny(hookPath, `'"\`) {
		return "", fmt.Errorf("hook path %q holds a quote or backslash", hookPath)
	}
	tmpl, err := template.New("tmux.conf").Parse(configTemplate)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	err = tmpl.Execute(&b, struct{ Hook string }{hookPath})
	return b.String(), err
}

// shellQuote quotes s for /bin/sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// command returns a tmux command on the private socket. TMUX and TMUX_PANE
// are removed from its environment so it works even when the caller runs
// inside tmux.
func (s *server) command(args ...string) *exec.Cmd {
	cmd := exec.Command("tmux", append([]string{"-L", s.socket, "-f", s.config}, args...)...)
	cmd.Env = environWithoutTmux()
	return cmd
}

// attach returns a tmux client command that attaches to the session on the
// given terminal and writers. The client needs a terminal on stdin.
func (s *server) attach(name string, stdin *os.File, stdout, stderr io.Writer) *exec.Cmd {
	cmd := s.command("attach-session", "-t", name)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = stdin, stdout, stderr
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
