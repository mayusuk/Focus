package codex

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// TestLiveCheck runs Check and `codex --help` against the installed Codex.
// It needs codex on PATH, so it runs only with FOCUS_LIVE=1
// (spikes/README.md). It never touches the developer's hooks: they are
// checked in a temporary file. It spends no model calls.
func TestLiveCheck(t *testing.T) {
	if os.Getenv("FOCUS_LIVE") != "1" {
		t.Skip("set FOCUS_LIVE=1 to run against the installed Codex")
	}
	if _, err := exec.LookPath("codex"); err != nil {
		t.Skip("codex not on PATH")
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()

	d := &Driver{Bin: "codex", HooksFile: filepath.Join(t.TempDir(), "hooks.json"), FocusBin: "/opt/homebrew/bin/focus"}
	st, err := d.Check(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.Version == "" {
		t.Errorf("Check = %+v, want installed with a version", st)
	}
	if st.HooksInstalled {
		t.Error("hooks found in an empty temporary hooks file")
	}
	t.Logf("Codex %s, logged in: %v, problems: %+v", st.Version, st.LoggedIn, st.Problems)

	// The flags, arguments and subcommands LaunchCommand, ResumeCommand,
	// ResumePromptCommand and Check use are still there.
	for _, tc := range []struct {
		args  []string
		wants []string
	}{
		{[]string{"--help"}, []string{"--model <MODEL>", "[PROMPT]", "resume", "login"}},
		{[]string{"resume", "--help"}, []string{"[SESSION_ID]", "[PROMPT]", "--model <MODEL>"}},
		{[]string{"login", "--help"}, []string{"status"}},
	} {
		help, err := exec.CommandContext(ctx, "codex", tc.args...).Output()
		if err != nil {
			t.Fatalf("codex %s: %v", strings.Join(tc.args, " "), err)
		}
		for _, want := range tc.wants {
			if !strings.Contains(string(help), want) {
				t.Errorf("codex %s no longer lists %s", strings.Join(tc.args, " "), want)
			}
		}
	}
}
