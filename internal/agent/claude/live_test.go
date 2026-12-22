package claude

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveCheck runs Check and `claude --help` against the installed Claude
// Code. It needs claude on PATH, so it runs only with FOCUS_LIVE=1
// (spikes/README.md). It never touches the developer's settings: the hooks
// are checked in a temporary file. It spends no model calls.
func TestLiveCheck(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1 to run against the installed Claude Code")
	}
	if _, err := exec.LookPath("claude"); err != nil {
		t.Skip("claude not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	d := &Driver{Bin: "claude", SettingsFile: filepath.Join(t.TempDir(), "settings.json"), FocusBin: "/opt/homebrew/bin/focus"}
	st, err := d.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.Version == "" {
		t.Errorf("Check = %+v, want installed with a version", st)
	}
	if st.HooksInstalled {
		t.Error("hooks found in an empty temporary settings file")
	}
	t.Logf("Claude Code %s, logged in: %v, problems: %+v", st.Version, st.LoggedIn, st.Problems)

	// The flags and the prompt argument that LaunchCommand, ResumeCommand
	// and ResumePromptCommand use are still there.
	help, err := exec.CommandContext(ctx, "claude", "--help").Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, flag := range []string{"--session-id <uuid>", "--model <model>", "--resume [value]", "[options] [command] [prompt]"} {
		if !strings.Contains(string(help), flag) {
			t.Errorf("claude --help no longer lists %s", flag)
		}
	}
}
