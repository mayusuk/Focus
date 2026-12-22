package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// What a terminal sends and is asked, for the focus tests.
const (
	// The focus reports a terminal sends once focus reporting is on.
	termFocusIn  = "\x1b[I"
	termFocusOut = "\x1b[O"
	// tmux turns focus reporting on in the client's terminal with this.
	termReportFocus = "\x1b[?1004h"
	// tmux asks the client's terminal for its primary device attributes,
	// and waits for the answer, or 5 seconds, before it turns focus
	// reporting on (TTY_QUERY_TIMEOUT in tty.c). The test answers as a
	// VT220-class terminal does.
	termPrimaryDAQuery = "\x1b[c"
	termPrimaryDAReply = "\x1b[?62;22c"
)

// waitUI waits until the TUI's record in the store satisfies cond.
func (r *tmuxDispatch) waitUI(what string, cond func(store.UI) bool) store.UI {
	r.t.Helper()
	deadline := time.Now().Add(stateDeadline)
	for {
		u, err := r.st.GetUI(context.Background())
		if err == nil && cond(u) {
			return u
		}
		if time.Now().After(deadline) {
			r.t.Fatalf("not %s within %v: ui row %+v, %v", what, stateDeadline, u, err)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func frontFrom(front bool, src store.FrontSource) func(store.UI) bool {
	return func(u store.UI) bool { return u.Front == front && u.FrontSource == src }
}

// waitTmuxFocusReporting waits for tmux to turn focus reporting on in the
// terminal after mark, answering its device attributes query as a
// terminal would.
func (u *tuiOnPty) waitTmuxFocusReporting(mark int) {
	u.t.Helper()
	answered := false
	deadline := time.Now().Add(3 * stateDeadline)
	for {
		out := u.out.String()
		out = out[min(mark, len(out)):]
		if !answered && strings.Contains(out, termPrimaryDAQuery) {
			u.press(termPrimaryDAReply)
			answered = true
		}
		if strings.Contains(out, termReportFocus) {
			// Let tmux's attach-time hooks settle.
			time.Sleep(300 * time.Millisecond)
			return
		}
		if time.Now().After(deadline) {
			u.t.Fatalf("tmux didn't turn focus reporting on within %v (answered its query: %v)", 3*stateDeadline, answered)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

// TestFocusHookTmuxRecordsTheAttachedTUI: the TUI records its tty, and its
// terminal's focus reports set its front state. Once a attaches it to a
// session in the same terminal, a real tmux client on that pseudo-terminal
// gets the reports instead, and its client-focus hooks run focus hook tmux,
// which records them for the TUI with source tmux (plan decision 8).
func TestFocusHookTmuxRecordsTheAttachedTUI(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	s := r.dispatch("")
	r.waitFor("Blocked: question", rules.Status{State: rules.Blocked, Reason: rules.Question}, nil)

	u := startTUI(r)
	tty := r.waitUI("the TUI's record with its tty", func(ui store.UI) bool { return ui.TTY != "" }).TTY
	if !strings.HasPrefix(tty, "/dev/") {
		t.Errorf("the TUI's tty is %q, want a device path", tty)
	}

	// Before the attach, the TUI takes the reports itself.
	u.press(termFocusOut)
	r.waitUI("behind from the TUI's own focus report", frontFrom(false, store.FrontFocusEvent))
	u.press(termFocusIn)
	r.waitUI("in front from the TUI's own focus report", frontFrom(true, store.FrontFocusEvent))

	u.press("b")
	u.waitText(0, "Asks:", "b to open the session's peek panel")
	m := u.mark()
	u.press("a")
	r.waitClients("attached", s.ID)
	if got, err := r.tmux("list-clients", "-F", "#{client_tty}"); err != nil || got != tty {
		t.Errorf("the tmux client's tty = %q (%v), want the TUI's, %q", got, err, tty)
	}
	u.waitTmuxFocusReporting(m)

	// While attached, tmux's hooks record the terminal's reports.
	u.press(termFocusOut)
	r.waitUI("behind from tmux's client-focus-out", frontFrom(false, store.FrontTmux))
	u.press(termFocusIn)
	r.waitUI("in front from tmux's client-focus-in", frontFrom(true, store.FrontTmux))

	log, err := os.ReadFile(filepath.Join(r.home, "focus.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"hook tmux event=client-focus-out tty=" + tty + " outcome=behind",
		"hook tmux event=client-focus-in tty=" + tty + " outcome=front",
	} {
		if !strings.Contains(string(log), want) {
			t.Errorf("focus.log lacks %q:\n%s", want, log)
		}
	}

	// Ctrl-] returns to the TUI, which still holds its record.
	m = u.mark()
	u.press(keyCtrlBracket)
	r.waitClients("detached")
	u.waitText(m, "Back from #7. It keeps running.", "Focus to come back")
	if ui := r.waitUI("read", func(store.UI) bool { return true }); ui.TTY != tty {
		t.Errorf("after the detach, ui row = %+v, want the TUI's tty %q", ui, tty)
	}
}
