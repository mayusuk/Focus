package main

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
)

// The demo binary and the test binary both turn into the fake agent when
// started with these variables set. The fake agent's terminal is the tmux pane.
const (
	roleEnv       = "FOCUS_R2_ROLE"
	roleFakeAgent = "fakeagent"
	stateEnv      = "FOCUS_R2_STATE"
)

// agentState is what the fake agent has seen so far.
type agentState struct {
	SIGINT      int // SIGINTs, from Ctrl-C through the terminal's line discipline
	CtrlCBytes  int // raw 0x03 bytes; zero while ISIG is on
	CtrlBracket int // 0x1d bytes, Ctrl-]
	Other       int // any other input bytes
}

const stateFormat = "sigint=%d ctrl_c_bytes=%d ctrl_bracket_bytes=%d other_bytes=%d"

func (a agentState) String() string {
	return fmt.Sprintf(stateFormat, a.SIGINT, a.CtrlCBytes, a.CtrlBracket, a.Other)
}

func parseState(s string) (agentState, error) {
	var a agentState
	_, err := fmt.Sscanf(strings.TrimSpace(s), stateFormat, &a.SIGINT, &a.CtrlCBytes, &a.CtrlBracket, &a.Other)
	return a, err
}

func readState(path string) (agentState, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return agentState{}, err
	}
	return parseState(string(b))
}

func writeState(path string, a agentState) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(a.String()+"\n"), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// fakeAgentCommand is the argv that starts exe as the fake agent.
func fakeAgentCommand(exe, statePath string) []string {
	return []string{"env", roleEnv + "=" + roleFakeAgent, stateEnv + "=" + statePath, exe}
}

// runFakeAgent counts SIGINTs and input bytes, prints each change and writes
// it to statePath, until its input closes. Its terminal stays in the default
// signal mode, so Ctrl-C arrives as SIGINT, but reads byte by byte (no
// line buffering) so a stray Ctrl-] is seen at once.
func runFakeAgent(stdin *os.File, stdout io.Writer, statePath string) int {
	if statePath == "" {
		fmt.Fprintln(os.Stderr, "fake agent: "+stateEnv+" is not set")
		return 2
	}
	stty := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	stty.Stdin = stdin
	stty.Stderr = os.Stderr
	if err := stty.Run(); err != nil {
		fmt.Fprintln(os.Stderr, "fake agent: stty:", err)
		return 1
	}

	sigs := make(chan os.Signal, 64)
	signal.Notify(sigs, os.Interrupt)
	input := make(chan []byte)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := stdin.Read(buf)
			if n > 0 {
				input <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(input)
				return
			}
		}
	}()

	var st agentState
	fmt.Fprintf(stdout, "Fake agent, pid %d.\r\n", os.Getpid())
	fmt.Fprintf(stdout, "Ctrl-C once: counted here. Twice quickly: detach. Ctrl-]: detach.\r\n")
	report := func() int {
		if err := writeState(statePath, st); err != nil {
			fmt.Fprintln(os.Stderr, "fake agent:", err)
			return 1
		}
		fmt.Fprintf(stdout, "SIGINT %d · Ctrl-C bytes %d · Ctrl-] bytes %d · other bytes %d\r\n",
			st.SIGINT, st.CtrlCBytes, st.CtrlBracket, st.Other)
		return 0
	}
	if code := report(); code != 0 {
		return code
	}
	for {
		select {
		case <-sigs:
			st.SIGINT++
		case b, ok := <-input:
			if !ok {
				return 0
			}
			for _, c := range b {
				switch c {
				case 0x03:
					st.CtrlCBytes++
				case 0x1d:
					st.CtrlBracket++
				default:
					st.Other++
				}
			}
		}
		if code := report(); code != 0 {
			return code
		}
	}
}
