package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// These tests run the focus TUI as the developer does, on a pseudo-terminal
// with the test's FOCUS_HOME, beside one session running test/fakeagent in
// the data directory's tmux server. They press b to reach the session, then
// a to attach to it in the same terminal (FR-018, US3.3 to US3.5).

// Keys as a terminal sends them.
const (
	keyCtrlC       = "\x03"
	keyCtrlBracket = "\x1d"
)

// tuiOnPty is the focus TUI running on a pseudo-terminal.
type tuiOnPty struct {
	t      *testing.T
	r      *tmuxDispatch
	pty    *os.File
	out    *lockedBuffer
	exited chan struct{}
}

// startTUI runs focus with no arguments on a 120×30 pseudo-terminal, in its
// own session with the terminal as its controlling one. Clean-up asks it to
// stop with SIGTERM, and kills it when it doesn't.
func startTUI(r *tmuxDispatch) *tuiOnPty {
	t := r.t
	t.Helper()
	cmd := exec.Command(focusBin)
	// A UTF-8 locale, as a developer's terminal has: without one, tmux
	// draws other characters than ASCII as "_".
	cmd.Env = append(os.Environ(), "TERM=xterm-256color", "LANG=en_US.UTF-8")
	f, err := pty.StartWithAttrs(cmd, &pty.Winsize{Rows: 30, Cols: 120}, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("no pseudo-terminal for the TUI: %v", err)
	}
	u := &tuiOnPty{t: t, r: r, pty: f, out: &lockedBuffer{}, exited: make(chan struct{})}
	go io.Copy(u.out, f)
	go func() {
		cmd.Wait()
		close(u.exited)
	}()
	t.Cleanup(func() {
		if t.Failed() {
			out := u.out.String()
			t.Logf("the TUI's terminal, last 3000 bytes without escape codes:\n%s", ansi.Strip(out[max(len(out)-3000, 0):]))
		}
		cmd.Process.Signal(syscall.SIGTERM)
		select {
		case <-u.exited:
		case <-time.After(5 * time.Second):
			syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
			<-u.exited
		}
		f.Close()
	})
	u.waitText(0, "NORMAL", "the TUI to draw")
	return u
}

// mark is where the terminal's output is now, for waitText.
func (u *tuiOnPty) mark() int { return len(u.out.String()) }

// press types keys.
func (u *tuiOnPty) press(keys string) {
	u.t.Helper()
	if _, err := u.pty.Write([]byte(keys)); err != nil {
		u.t.Fatalf("typing %q: %v", keys, err)
	}
}

// squash is text without escape codes or white space. A terminal program
// may move the cursor over blanks instead of writing them, so text on the
// screen is matched this way.
func squash(s string) string { return strings.Join(strings.Fields(ansi.Strip(s)), "") }

// waitText waits for the terminal's output after mark to show text.
func (u *tuiOnPty) waitText(mark int, text, what string) {
	u.t.Helper()
	want := squash(text)
	deadline := time.Now().Add(stateDeadline)
	for {
		if out := u.out.String(); strings.Contains(squash(out[min(mark, len(out)):]), want) {
			return
		}
		select {
		case <-u.exited:
			u.t.Fatalf("the TUI exited while waiting for %s", what)
		default:
		}
		if time.Now().After(deadline) {
			u.t.Fatalf("not %s within %v: no %q on the terminal", what, stateDeadline, text)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// requireRunning fails when the TUI has exited.
func (u *tuiOnPty) requireRunning() {
	u.t.Helper()
	select {
	case <-u.exited:
		u.t.Fatal("the TUI exited")
	default:
	}
}

// clients lists the sessions the tmux server's clients are attached to.
func (r *tmuxDispatch) clients() []string {
	out, err := r.tmux("list-clients", "-F", "#{client_session}")
	if err != nil || out == "" {
		return nil
	}
	return strings.Split(out, "\n")
}

// waitClients waits until the server's clients are attached to want, one
// client to each.
func (r *tmuxDispatch) waitClients(what string, want ...string) {
	r.t.Helper()
	deadline := time.Now().Add(stateDeadline)
	for {
		got := r.clients()
		if strings.Join(got, ",") == strings.Join(want, ",") {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("not %s within %v: clients attached to %q, want %q", what, stateDeadline, got, want)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// pane is the text of the session's pane.
func (r *tmuxDispatch) pane() string {
	out, _ := r.tmux("capture-pane", "-p", "-J", "-t", "="+r.id+":", "-S", "-200")
	return out
}

// waitPane waits for the session's pane to show text.
func (r *tmuxDispatch) waitPane(text string) {
	r.t.Helper()
	deadline := time.Now().Add(stateDeadline)
	for !strings.Contains(r.pane(), text) {
		if time.Now().After(deadline) {
			r.t.Fatalf("no %q in the pane within %v", text, stateDeadline)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// requireAgentRunning fails when the session's agent has exited.
func (r *tmuxDispatch) requireAgentRunning() {
	r.t.Helper()
	if out, err := r.tmux("display-message", "-p", "-t", "="+r.id+":", "#{pane_dead}"); err != nil || out != "0" {
		r.t.Fatalf("the agent's pane is dead (%q, %v), want it still running", out, err)
	}
}

// detachWithCtrlC presses Ctrl-C twice within the detach window and waits
// for the client to detach. seen is how many SIGINTs the agent has had; it
// returns how many it must have had in the end: no more, as tmux holds the
// first press and drops both.
//
// On a busy machine the second press can come after the window has closed.
// Then both rightly go to the agent, and both are pressed again. Presses
// inside the window that reach the agent fail the test.
func (u *tuiOnPty) detachWithCtrlC(seen int) int {
	u.t.Helper()
	const window = config.DefaultDetachWindowMS * time.Millisecond
	const attempts = 4
	for range attempts {
		u.r.waitRootKeys()
		m := u.mark()
		first := time.Now()
		u.press(keyCtrlC)
		// The hint shows that tmux has handled the first press. Unlike
		// reading the pane, looking for it starts no process, so the second
		// press normally follows well inside the window.
		u.waitText(m, "Ctrl-C again to return to Focus", "the hint before a second Ctrl-C")
		u.press(keyCtrlC)
		gap := time.Since(first)

		second := fmt.Sprintf("SIGINT %d", seen+2)
		deadline := time.Now().Add(stateDeadline)
		for !strings.Contains(u.r.pane(), second) {
			if len(u.r.clients()) == 0 {
				return seen
			}
			if time.Now().After(deadline) {
				u.t.Fatalf("a second Ctrl-C %v after the first neither detached nor reached the agent within %v", gap, stateDeadline)
			}
			time.Sleep(10 * time.Millisecond)
		}
		if gap < window {
			u.t.Fatalf("a second Ctrl-C %v after the first reached the agent, want it to detach inside the %v window", gap, window)
		}
		u.t.Logf("the second Ctrl-C came %v after the first, past the %v window: pressing both again", gap, window)
		seen += 2
	}
	u.t.Fatalf("no second Ctrl-C came inside the %v window in %d attempts", window, attempts)
	return 0
}

// waitRootKeys waits until no detach window is open, so that the next Ctrl-C
// is a first one.
func (r *tmuxDispatch) waitRootKeys() {
	r.t.Helper()
	deadline := time.Now().Add(stateDeadline)
	for {
		out, err := r.tmux("list-clients", "-F", "#{client_key_table}")
		if err == nil && out == "root" {
			return
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the detach window is still open after %v: key table %q, %v", stateDeadline, out, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestAttachAndDetachInTheTUI: b reaches the Blocked session and a attaches
// to it in the TUI's own terminal, showing the agent's screen with the
// counts in tmux's status bar (FR-015). One Ctrl-C reaches the agent and
// shows the hint; two quick ones return to Focus's Project view with the
// agent still running (US3.4, US3.5); so does Ctrl-].
func TestAttachAndDetachInTheTUI(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	s := r.dispatch("")
	r.waitFor("Blocked: question", rules.Status{State: rules.Blocked, Reason: rules.Question}, nil)

	u := startTUI(r)
	u.press("b")
	u.waitText(0, "Asks:", "b to open the session's peek panel")

	// a attaches in this terminal: the agent's screen, and the counts.
	m := u.mark()
	u.press("a")
	r.waitClients("attached", s.ID)
	u.waitText(m, "fake agent: session", "the agent's screen")
	u.waitText(m, "Blocked 1", "the counts in tmux's status bar")
	u.waitText(m, "Review 0", "the counts in tmux's status bar")

	// One Ctrl-C reaches the agent, and the status bar says what a second
	// one does.
	m = u.mark()
	u.press(keyCtrlC)
	r.waitPane("SIGINT 1")
	u.waitText(m, "Ctrl-C again to return to Focus", "the hint after a first Ctrl-C")
	time.Sleep(time.Duration(config.DefaultDetachWindowMS)*time.Millisecond + 300*time.Millisecond)
	r.waitClients("still attached after one Ctrl-C", s.ID)
	u.requireRunning()

	// Two quick Ctrl-C return to Focus, and the agent sees neither.
	m = u.mark()
	sigints := u.detachWithCtrlC(1)
	r.waitClients("detached by a second quick Ctrl-C")
	u.waitText(m, "Back from #7. It keeps running.", "Focus to come back")
	r.waitPane(fmt.Sprintf("SIGINT %d", sigints))
	time.Sleep(config.DefaultDetachWindowMS*time.Millisecond + 300*time.Millisecond) // a held Ctrl-C would arrive by now
	if strings.Contains(r.pane(), fmt.Sprintf("SIGINT %d", sigints+1)) {
		t.Error("a Ctrl-C of the two that detached reached the agent")
	}
	r.requireAgentRunning()

	// Focus came back on the Project view, on the session: a attaches to it
	// again, which works nowhere else. Ctrl-] returns too.
	m = u.mark()
	u.press("a")
	r.waitClients("attached again", s.ID)
	u.press(keyCtrlBracket)
	r.waitClients("detached by Ctrl-]")
	u.waitText(m, "Back from #7. It keeps running.", "Focus to come back after Ctrl-]")
	r.requireAgentRunning()
	u.requireRunning()
}

// TestAttachReleasesTheHeldRequest: a held permission request is released
// on attach, so the fake agent's own dialog is on the screen, and it takes
// the developer's answer (K7, US3.3).
func TestAttachReleasesTheHeldRequest(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\npermission Bash\nwait\n", wf)
	r.dispatch("")
	w := r.waitHeld()

	u := startTUI(r)
	u.press("b")
	u.waitText(0, "Wants to use Bash", "b to open the panel on the held request")

	m := u.mark()
	u.press("a")
	r.waitClients("attached", r.id)
	if got, err := r.st.GetRequest(context.Background(), w.RequestID); err != nil || got.Status != store.RequestReleased {
		t.Errorf("the request is %q (%v) once attached, want released", got.Status, err)
	}
	u.waitText(m, "Allow Bash? (y/n)", "the agent's own dialog")
	u.press("y\r")
	r.waitPane("approved")

	u.press(keyCtrlBracket)
	r.waitClients("detached")
	u.waitText(m, "Back from #7. It keeps running.", "Focus to come back")
	r.requireAgentRunning()
}

// waitHeld waits for the session to be Blocked: permission on a request
// Focus holds, and returns what it waits on.
func (r *tmuxDispatch) waitHeld() core.Waiting {
	r.t.Helper()
	deadline := time.Now().Add(stateDeadline)
	for {
		s, _ := r.waitFor("Blocked: permission", rules.Status{State: rules.Blocked, Reason: rules.Permission}, nil)
		w, err := core.ReadWaiting(s.Waiting)
		if err == nil && w.Held && w.RequestID != "" {
			return w
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("the permission request isn't held within %v: %+v, %v", stateDeadline, w, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}
