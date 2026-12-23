package main

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// TestOutsideSessionOnATerminal runs the fake agent on a pseudo-terminal of
// its own, as in a tab the developer opened, with Focus's hooks and no
// FOCUS_SESSION. The hooks run the real binary, which finds the agent and its
// tty in the system's process table.
func TestOutsideSessionOnATerminal(t *testing.T) {
	integrationOnly(t)
	const outsideID = "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d11"
	h := newHome(t)
	h.open().Close()
	root := filepath.Dir(h.dir)
	settings, script := filepath.Join(root, "settings.json"), filepath.Join(root, "script.txt")
	hooks, _, err := claude.InstallHooks(nil, settings, focusBin)
	if err != nil {
		t.Fatal(err)
	}
	for file, text := range map[string]string{settings: string(hooks), script: "prompt\ntool Bash\nask Which colour?\nwait\nexit\n"} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command(fakeagentBin, "--session-id", outsideID, "--", "Paint it")
	cmd.Dir = root
	cmd.Env = append(environWithout(SessionEnv, "TMUX", "FAKEAGENT_SCRIPT", "FAKEAGENT_SETTINGS"),
		"HOME="+root, "FAKEAGENT_SCRIPT="+script, "FAKEAGENT_SETTINGS="+settings, "TERM_PROGRAM=Apple_Terminal")
	f, err := pty.StartWithAttrs(cmd, nil, &syscall.SysProcAttr{Setsid: true, Setctty: true})
	if err != nil {
		t.Fatalf("no pseudo-terminal: %v", err)
	}
	out := &lockedBuffer{}
	go io.Copy(out, f)
	exited := make(chan struct{})
	go func() {
		cmd.Wait()
		close(exited)
	}()
	t.Cleanup(func() {
		cmd.Process.Kill()
		<-exited
		f.Close()
		if t.Failed() {
			t.Logf("the agent's terminal:\n%s\nlog: %q", out.String(), h.logLines())
		}
	})
	waitRows := func(what string, ok func([]store.OutsideSession) bool) []store.OutsideSession {
		t.Helper()
		deadline := time.Now().Add(stateDeadline)
		for {
			rows := h.outside()
			if ok(rows) {
				return rows
			}
			if time.Now().After(deadline) {
				t.Fatalf("not %s within %v: %+v", what, stateDeadline, rows)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	got := waitRows("blocked on a question", func(rows []store.OutsideSession) bool {
		return len(rows) == 1 && rows[0].Reason == core.ReasonName(rules.Question)
	})[0]
	if got.PID != cmd.Process.Pid || !strings.HasPrefix(got.TTY, "/dev/ttys") || got.Terminal != "Apple_Terminal" ||
		got.AgentSessionID != outsideID || got.LastOutput != "Which colour?" {
		t.Errorf("recorded %+v, want process %d on its pseudo-terminal, asking", got, cmd.Process.Pid)
	}
	if _, err := f.Write([]byte("Blue\n")); err != nil {
		t.Fatal(err)
	}
	waitRows("gone after the exit", func(rows []store.OutsideSession) bool { return len(rows) == 0 })
}
