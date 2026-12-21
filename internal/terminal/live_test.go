package terminal

import (
	"context"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"
)

// TestLiveRaise raises the terminal tab this test runs in, and asks macOS
// where it is. It drives a real terminal, so it runs only with FOCUS_LIVE=1,
// outside tmux, from iTerm2 or Terminal.app:
//
//	FOCUS_LIVE=1 go test -run Live -v ./internal/terminal/
//
// The first run may show macOS's Automation prompt for the app that ran the
// test; allow it. During the pause, set up what the raise must undo, and run
// it once for each case, in each terminal:
//
//   - with two windows of two or more tabs each: select another tab in this
//     window, then bring the other window to the front;
//   - the same, then minimise this window.
//
// The raise must show this tab, and leave the other window's tab as it was.
func TestLiveRaise(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1 to raise the terminal running the test")
	}
	if os.Getenv("TMUX") != "" {
		t.Skip("run it outside tmux: inside, TERM_PROGRAM and the tty are tmux's")
	}
	w := WindowRef{App: os.Getenv("TERM_PROGRAM")}
	w.BundleID = BundleFor(w.App)
	if w.BundleID == "" {
		t.Skipf("run it in iTerm2 or Terminal.app, not %q", w.App)
	}
	out, err := exec.Command("ps", "-o", "tty=", "-p", strconv.Itoa(os.Getpid())).Output()
	if tty := strings.TrimSpace(string(out)); err == nil && tty != "" && tty != "??" {
		w.TTY = "/dev/" + tty
	}
	if w.App == AppITerm2 {
		w.ITermSession, err = ParseITermSessionID(os.Getenv("ITERM_SESSION_ID"))
		if err != nil {
			t.Fatal(err)
		}
	}
	t.Logf("this test runs in %+v", w)

	m := New(ConfigITerm2)
	t.Log("switch tab, window or app now; this tab comes back in 10 seconds")
	time.Sleep(10 * time.Second)
	if err := m.Raise(w); err != nil {
		t.Fatalf("Raise: %v", err)
	}
	time.Sleep(500 * time.Millisecond)
	p, err := m.Front(context.Background(), w)
	t.Logf("Front: %v (%v)", p, err)
	if p != InFront && p != AppInFrontTabUnknown {
		t.Errorf("after the raise Front = %v, want in front", p)
	}
}
