//go:build integration

package e2e

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/creack/pty"
)

// Agents the developer starts outside Focus: the fake agent as claude or as
// codex, with Focus's hooks and no FOCUS_SESSION, on a pseudo-terminal of its
// own, as in a tab the developer opened, or with no terminal at all.

// agentKind is an agent as the developer runs it, and as Focus names it.
type agentKind struct{ command, label string }

var agentKinds = []agentKind{{"claude", "Claude Code"}, {"codex", "Codex"}}

// outsidePrompt is the first prompt of every session started outside Focus.
const outsidePrompt = "Tidy the readme"

// outsideAgent is one such agent.
type outsideAgent struct {
	w          *world
	agent, dir string
	cmd        *exec.Cmd
	in         io.Writer
	screen     *vt
	exited     chan struct{}
}

// startOutside runs agent, claude or codex, in dir on a pseudo-terminal of its
// own, with steps as the fake agent's script (test/fakeagent). Clean-up kills
// it if it still runs.
func (w *world) startOutside(agent, dir string, steps ...string) *outsideAgent {
	w.t.Helper()
	a := w.newOutside(agent, dir, steps)
	f, err := pty.StartWithAttrs(a.cmd, &pty.Winsize{Rows: termRows, Cols: termCols}, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		w.t.Fatalf("no pseudo-terminal for %s: %v", agent, err)
	}
	a.in = f
	a.follow(f, f)
	return a
}

// startWithoutTerminal is startOutside for an agent with no terminal, such as
// one a script or an app started: it has pipes, and a process session of its
// own, so it has no controlling terminal either.
func (w *world) startWithoutTerminal(agent, dir string, steps ...string) *outsideAgent {
	w.t.Helper()
	a := w.newOutside(agent, dir, steps)
	a.cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	in, err := a.cmd.StdinPipe()
	if err != nil {
		w.t.Fatal(err)
	}
	r, out, err := os.Pipe()
	if err != nil {
		w.t.Fatal(err)
	}
	a.cmd.Stdout, a.cmd.Stderr = out, out
	if err := a.cmd.Start(); err != nil {
		w.t.Fatalf("start %s: %v", agent, err)
	}
	out.Close()
	a.in = in
	a.follow(r, r)
	return a
}

// newOutside is the agent, not yet started.
func (w *world) newOutside(agent, dir string, steps []string) *outsideAgent {
	w.t.Helper()
	script := filepath.Join(w.scripts, fmt.Sprintf("outside-%d", len(w.outside)+1))
	w.writeFile(script, strings.Join(steps, "\n")+"\n")
	a := &outsideAgent{w: w, agent: agent, dir: dir, screen: newVT(termCols, termRows), exited: make(chan struct{})}
	a.cmd = exec.Command(filepath.Join(w.bin, agent), outsidePrompt)
	a.cmd.Dir, a.cmd.Env = dir, append(w.env[:len(w.env):len(w.env)], outsideScriptEnv+"="+script)
	w.outside = append(w.outside, a)
	return a
}

// follow copies what the started agent prints to its screen, and has clean-up
// end it.
func (a *outsideAgent) follow(out io.Reader, end io.Closer) {
	copied := make(chan struct{})
	go func() {
		io.Copy(a.screen, out)
		close(copied)
	}()
	go func() {
		a.cmd.Wait()
		close(a.exited)
	}()
	a.w.t.Cleanup(func() {
		a.kill()
		end.Close()
		<-copied
	})
}

// kill ends the agent as a crash or a closed tab does, with no last hook call.
// The hooks it is running go with it, as its process group.
func (a *outsideAgent) kill() {
	select {
	case <-a.exited:
		return
	default:
	}
	syscall.Kill(-a.cmd.Process.Pid, syscall.SIGKILL)
	<-a.exited
}

// waitScreen waits for the agent's terminal to show text.
func (a *outsideAgent) waitScreen(text string) {
	a.w.t.Helper()
	a.w.wait(waitDeadline, fmt.Sprintf("showing %q in %s's terminal", text, a.agent), func() bool {
		return strings.Contains(a.screen.String(), text)
	})
}

// typeLine types a line into the agent's terminal, as the developer would.
func (a *outsideAgent) typeLine(text string) {
	a.w.t.Helper()
	if _, err := io.WriteString(a.in, text+"\n"); err != nil {
		a.w.t.Fatalf("typing %q to %s: %v", text, a.agent, err)
	}
}

// waitExit waits for the agent to exit on its own.
func (a *outsideAgent) waitExit() {
	a.w.t.Helper()
	select {
	case <-a.exited:
	case <-time.After(waitDeadline):
		a.w.t.Fatalf("%s didn't exit within %v", a.agent, waitDeadline)
	}
}

// stray makes a git repository that no project has, with one commit on main
// and no remote, and returns its folder.
func (w *world) stray(name string) string {
	w.t.Helper()
	dir := filepath.Join(w.home, name)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		w.t.Fatal(err)
	}
	w.git(dir, "init", "--quiet", "--initial-branch=main")
	w.writeFile(filepath.Join(dir, "README.md"), "# "+name+"\n")
	w.git(dir, "add", ".")
	w.git(dir, "commit", "--quiet", "-m", "first")
	return dir
}
