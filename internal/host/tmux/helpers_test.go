package tmux

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"testing"
)

// The test binary doubles as the programs the integration tests run in tmux
// panes, and as the child process that starts a session and exits. roleEnv
// picks the program.
const (
	roleEnv    = "FOCUS_TMUX_TEST_ROLE"
	rolePaste  = "paste"  // records its directory and input
	roleSIGINT = "sigint" // counts SIGINTs and input bytes
	roleStart  = "start"  // starts a session on a server, then exits

	outEnv   = "FOCUS_TMUX_TEST_OUT"   // where a program writes what it saw
	infoEnv  = "FOCUS_TMUX_TEST_INFO"  // where the paste program writes its directory and FOCUS_SESSION
	startEnv = "FOCUS_TMUX_TEST_START" // the start role's socket, config, focus binary, id and dir
)

func TestMain(m *testing.M) {
	switch os.Getenv(roleEnv) {
	case rolePaste:
		os.Exit(runPasteProgram())
	case roleSIGINT:
		os.Exit(runSIGINTProgram())
	case roleStart:
		os.Exit(runStarter())
	}
	os.Exit(m.Run())
}

// rawInput turns off line buffering and echo on the program's terminal, the
// pane, so each byte arrives as it is typed. ISIG and ICRNL stay on: Ctrl-C
// is still a SIGINT, and Enter a newline.
func rawInput() error {
	stty := exec.Command("stty", "-icanon", "-echo", "min", "1", "time", "0")
	stty.Stdin, stty.Stderr = os.Stdin, os.Stderr
	return stty.Run()
}

// writeAtomic writes data to path through a rename, so a reader never sees
// half of it.
func writeAtomic(path, data string) error {
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, []byte(data), 0o644); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func fail(format string, args ...any) int {
	fmt.Fprintf(os.Stderr, "test program: "+format+"\n", args...)
	return 1
}

// runPasteProgram writes its directory and FOCUS_SESSION to $infoEnv, turns
// on bracketed paste, says it is ready, then appends all its input to
// $outEnv and prints how much it has had.
func runPasteProgram() int {
	if err := rawInput(); err != nil {
		return fail("stty: %v", err)
	}
	wd, err := os.Getwd()
	if err != nil {
		return fail("getwd: %v", err)
	}
	if err := writeAtomic(os.Getenv(infoEnv), wd+"\n"+os.Getenv("FOCUS_SESSION")+"\n"); err != nil {
		return fail("%v", err)
	}
	// tmux handles a pane's output in order, so once "ready" is on the
	// screen, tmux knows the pane asked for bracketed paste.
	fmt.Print("\x1b[?2004h")
	fmt.Print("paste helper ready\r\n")
	out, err := os.OpenFile(os.Getenv(outEnv), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fail("%v", err)
	}
	defer out.Close()
	buf := make([]byte, 4096)
	total := 0
	for {
		n, err := os.Stdin.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				return fail("%v", werr)
			}
			total += n
			fmt.Printf("got %d bytes\r\n", total)
		}
		if err == io.EOF {
			return 0
		}
		if err != nil {
			return fail("read: %v", err)
		}
	}
}

// programState is what the SIGINT program has seen.
type programState struct {
	SIGINT      int // Ctrl-C through the terminal's line discipline
	CtrlBracket int // 0x1d bytes: a Ctrl-] that reached the program
	Other       int // any other input bytes
}

const stateFormat = "sigint=%d ctrl_bracket=%d other=%d"

func (p programState) String() string {
	return fmt.Sprintf(stateFormat, p.SIGINT, p.CtrlBracket, p.Other)
}

func readState(path string) (programState, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return programState{}, err
	}
	var p programState
	_, err = fmt.Sscanf(strings.TrimSpace(string(b)), stateFormat, &p.SIGINT, &p.CtrlBracket, &p.Other)
	return p, err
}

// runSIGINTProgram counts SIGINTs and input bytes, and writes the counts to
// $outEnv after each change, until its input closes. A SIGINT does not
// stop it.
func runSIGINTProgram() int {
	path := os.Getenv(outEnv)
	if err := rawInput(); err != nil {
		return fail("stty: %v", err)
	}
	sigs := make(chan os.Signal, 64)
	signal.Notify(sigs, os.Interrupt)
	input := make(chan []byte)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := os.Stdin.Read(buf)
			if n > 0 {
				input <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				close(input)
				return
			}
		}
	}()
	var st programState
	for {
		if err := writeAtomic(path, st.String()+"\n"); err != nil {
			return fail("%v", err)
		}
		fmt.Printf("%s\r\n", st)
		select {
		case <-sigs:
			st.SIGINT++
		case b, ok := <-input:
			if !ok {
				return 0
			}
			for _, c := range b {
				if c == 0x1d {
					st.CtrlBracket++
				} else {
					st.Other++
				}
			}
		}
	}
}

// runStarter starts `sleep 300` in a session on the server named in
// $startEnv, then exits, so a test can check that the session outlives the
// process that started it (SC-007).
func runStarter() int {
	f := strings.Split(os.Getenv(startEnv), "\n")
	if len(f) != 5 {
		return fail("%s holds %d fields, want 5", startEnv, len(f))
	}
	socket, config, focus, id, dir := f[0], f[1], f[2], f[3], f[4]
	s, err := New(socket, config, Settings{Focus: focus, DetachWindowMS: 500, DetachKey: "ctrl-]"})
	if err != nil {
		return fail("%v", err)
	}
	if _, err := s.Start(id, dir, []string{"sleep", "300"}, map[string]string{"FOCUS_SESSION": id}); err != nil {
		return fail("%v", err)
	}
	return 0
}
