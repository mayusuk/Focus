// Command r2-ctrl-c-detach is the throwaway demo for Focus spike R2
// (plan.md, Risks and spikes): on a private tmux server with no prefix key, the
// first Ctrl-C reaches the agent, a second within the detach window detaches,
// and Ctrl-] detaches; the session keeps running either way.
//
// Run it from a real terminal, outside tmux:
//
//	go run ./spikes/r2-ctrl-c-detach [-detach-window-ms 500] [-socket focus-r2-demo] [-keep]
//
// It starts the server, runs a fake agent that counts SIGINTs in a session,
// attaches in place, and after you detach prints whether the session is still
// alive and what the agent saw. See FINDINGS.md.
package main

import (
	"bufio"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"time"
)

func main() {
	if os.Getenv(roleEnv) == roleFakeAgent {
		os.Exit(runFakeAgent(os.Stdin, os.Stdout, os.Getenv(stateEnv)))
	}
	os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}

func run(args []string, stdin *os.File, stdout, stderr io.Writer) int {
	fs := flag.NewFlagSet("r2-ctrl-c-detach", flag.ContinueOnError)
	fs.SetOutput(stderr)
	windowMS := fs.Int("detach-window-ms", 500, "a second Ctrl-C within this many milliseconds detaches (detach_window_ms)")
	socket := fs.String("socket", "focus-r2-demo", "name of the private tmux socket (tmux -L)")
	keep := fs.Bool("keep", false, "leave the private server and the fake agent running after detach")
	if err := fs.Parse(args); err != nil {
		return 2
	}
	fail := func(format string, a ...any) int {
		fmt.Fprintf(stderr, "r2: "+format+"\n", a...)
		return 1
	}
	if os.Getenv("TMUX") != "" {
		return fail("run this outside tmux; Focus refuses to start inside your own tmux")
	}
	if _, err := exec.LookPath("tmux"); err != nil {
		return fail("tmux is not on PATH (brew install tmux)")
	}
	exe, err := os.Executable()
	if err != nil {
		return fail("%v", err)
	}

	srv, err := newServer(*socket, time.Duration(*windowMS)*time.Millisecond)
	if err != nil {
		return fail("%v", err)
	}
	if srv.running() {
		os.RemoveAll(srv.dir)
		return fail("a server already runs on socket %q; stop it with: tmux -L %s kill-server", *socket, *socket)
	}
	statePath := filepath.Join(srv.dir, "agent.state")
	if err := srv.startSession(sessionName, fakeAgentCommand(exe, statePath)); err != nil {
		srv.kill()
		return fail("%v", err)
	}
	cleanup := func() {
		if !*keep {
			if err := srv.kill(); err != nil {
				fmt.Fprintln(stderr, "r2:", err)
			}
		}
	}
	defer cleanup()

	fmt.Fprintf(stdout, "Private tmux server %q is running the fake agent. Detach window: %d ms.\n", *socket, *windowMS)
	fmt.Fprintln(stdout, "Once attached, try: Ctrl-C once, Ctrl-C twice quickly, Ctrl-C twice slowly, Ctrl-].")
	fmt.Fprint(stdout, "Press Enter to attach in place. ")
	if _, err := bufio.NewReader(stdin).ReadString('\n'); err != nil {
		return fail("reading Enter: %v", err)
	}

	attach := srv.command("attach-session", "-t", sessionName)
	attach.Stdin, attach.Stdout, attach.Stderr = stdin, os.Stdout, os.Stderr
	started := time.Now()
	err = attach.Run()
	fmt.Fprintf(stdout, "\nDetached after %s (tmux client: %v).\n", time.Since(started).Round(time.Millisecond), exitText(err))

	alive, err := srv.sessionAlive(sessionName)
	if err != nil {
		return fail("%v", err)
	}
	fmt.Fprintf(stdout, "Session still alive: %s\n", yesNo(alive))
	if st, err := readState(statePath); err == nil {
		fmt.Fprintf(stdout, "Fake agent saw: SIGINT %d, Ctrl-C bytes %d, Ctrl-] bytes %d, other bytes %d\n",
			st.SIGINT, st.CtrlCBytes, st.CtrlBracket, st.Other)
	} else {
		fmt.Fprintln(stdout, "Fake agent state unreadable:", err)
	}
	if *keep {
		fmt.Fprintf(stdout, "Left running. Reattach: tmux -L %s attach -t %s. Stop: tmux -L %s kill-server\n",
			*socket, sessionName, *socket)
	}
	if !alive {
		return 1
	}
	return 0
}

func exitText(err error) string {
	if err == nil {
		return "exit 0"
	}
	return err.Error()
}

func yesNo(b bool) string {
	if b {
		return "yes"
	}
	return "no"
}
