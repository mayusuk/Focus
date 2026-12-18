package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// These tests post real notifications and drive real terminals, so they run
// only with FOCUS_SPIKE_LIVE=1. They prove the commands are accepted; what
// appears on screen and what a click does are checked by hand (FINDINGS.md,
// Manual check).

func liveOnly(t *testing.T, tools ...string) {
	t.Helper()
	if os.Getenv("FOCUS_SPIKE_LIVE") != "1" {
		t.Skip("set FOCUS_SPIKE_LIVE=1 to post notifications and drive terminals")
	}
	for _, tool := range tools {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skip(tool + " not on PATH")
		}
	}
}

func buildSpike(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "r3-notification-click")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	return bin
}

// TestLiveNotifyTwiceInOneGroup posts two notifications in the group, a
// second apart. Afterwards Notification Center should hold only the second.
func TestLiveNotifyTwiceInOneGroup(t *testing.T) {
	liveOnly(t, "terminal-notifier")
	bin := buildSpike(t)
	dir := t.TempDir()
	for i, sess := range []string{"r3-live-first", "r3-live-second"} {
		if i > 0 {
			time.Sleep(time.Second)
		}
		cmd := exec.Command(bin, "notify", sess, "live test")
		cmd.Env = append(os.Environ(), "FOCUS_SPIKE_DIR="+dir)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("notify %s: %v\n%s", sess, err, out)
		}
		t.Logf("%s", strings.TrimSpace(string(out)))
	}
	t.Log("check Notification Center: only r3-live-second should be there")
}

// TestLiveFallbackNotify posts one AppleScript notification.
func TestLiveFallbackNotify(t *testing.T) {
	liveOnly(t, "osascript")
	bin := buildSpike(t)
	cmd := exec.Command(bin, "notify", "-fallback", "r3-live-fallback", "AppleScript fallback")
	cmd.Env = append(os.Environ(), "FOCUS_SPIKE_DIR="+t.TempDir())
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("notify -fallback: %v\n%s", err, out)
	}
}

// TestLiveRaiseOwnTerminal raises the terminal tab running `go test`, the
// same way open raises the stand-in's.
func TestLiveRaiseOwnTerminal(t *testing.T) {
	liveOnly(t, "osascript")
	w := DetectWindow(os.Getenv, currentTTY())
	w.PID = os.Getpid()
	args, err := RaiseArgs(w)
	if err != nil {
		t.Skipf("this terminal cannot be raised: %v", err)
	}
	out, err := exec.Command("osascript", args...).CombinedOutput()
	if err != nil {
		t.Fatalf("osascript: %v\n%s", err, out)
	}
	t.Logf("%s", strings.TrimSpace(string(out)))
}
