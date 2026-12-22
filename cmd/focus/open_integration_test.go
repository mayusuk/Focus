package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/tracker"
)

// TestOpenWhileAttached: with the TUI attached to one session, focus open
// on another, as a notification click runs it, brings the TUI back in the
// same terminal with the other session's peek panel open, while the first
// session keeps running (US9.2, plan decision 9). osascript is a stub, so
// no real window is touched.
func TestOpenWhileAttached(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	blocked := rules.Status{State: rules.Blocked, Reason: rules.Question}

	bin := t.TempDir()
	log := filepath.Join(bin, "osascript.log")
	stub := "#!/bin/sh\necho \"$*\" >> '" + log + "'\necho raised\n"
	if err := os.WriteFile(filepath.Join(bin, "osascript"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("TERM_PROGRAM", "Apple_Terminal")
	t.Setenv("__CFBundleIdentifier", "com.apple.Terminal")

	first := r.dispatch("")
	r.waitFor("Blocked: question", blocked, nil)

	u := startTUI(r)
	u.press("b")
	u.waitText(0, "Asks:", "b to open the first session's peek panel")
	u.press("a")
	r.waitClients("attached to the first session", first.ID)

	// A second session, on another ticket, works meanwhile. Its peek panel
	// shows the agent's output, and the first one's shows its question, so
	// the terminal tells them apart.
	if err := os.WriteFile(os.Getenv("FAKEAGENT_SCRIPT"), []byte("prompt\nwait\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	other := r.ticket
	other.Number, other.Title = 8, "Add the picker"
	d := *r.d
	d.Tracker = oneTicket{other}
	out, err := d.Dispatch(context.Background(), core.DispatchRequest{Project: r.project,
		Ticket: tracker.TicketID{Repo: other.Repo, Number: other.Number}})
	if err != nil {
		t.Fatalf("Dispatch: %v", err)
	}
	second := out.Session
	r.id = second.ID
	r.waitFor("the second session Working", rules.Status{State: rules.Working}, nil)
	r.waitPane("fake agent: session")
	r.id = first.ID

	m := u.mark()
	if out, err := exec.Command(focusBin, "open", second.ID).CombinedOutput(); err != nil {
		t.Fatalf("focus open: %v\n%s", err, out)
	}
	r.waitClients("detached by focus open")
	u.waitText(m, "NORMAL", "Focus to come back")
	u.waitText(m, "fake agent: session", "the second session's peek panel")
	r.requireAgentRunning()
	u.requireRunning()
	if b, err := os.ReadFile(log); err != nil || !strings.Contains(string(b), "/dev/") {
		t.Errorf("osascript ran with %q (%v), want the TUI's tty to raise", b, err)
	}

	// a attaches to the selected session, which is the second.
	u.press("a")
	r.waitClients("attached to the second session", second.ID)
	u.press(keyCtrlBracket)
	r.waitClients("detached")
}
