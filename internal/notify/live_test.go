package notify

import (
	"os"
	"testing"
)

// TestLiveNotify posts one real notification, in a group of its own so it
// never replaces one of Focus's. It runs only with FOCUS_LIVE=1
// (spikes/README.md):
//
//	FOCUS_LIVE=1 go test -v -count=1 -run Live ./internal/notify
//
// -count=1 makes a rerun post again rather than report a cached pass. The
// message should start with "-", with no backslash. That confirms
// terminal-notifier strips the backslash escape adds only when the title names
// terminal-notifier: the osascript fallback never adds one.
func TestLiveNotify(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1 to post a real notification")
	}
	tool, err := System{}.Available()
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("posting with %s (%s)", tool.Name, tool.Path)
	// The click does nothing.
	if err := (System{}).Notify("focus-live-test", "Focus live test: "+tool.Name, "- this message starts with a dash", "true"); err != nil {
		t.Fatal(err)
	}
}
