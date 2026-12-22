package claude

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/mayusuk/focus/internal/agent"
)

func TestName(t *testing.T) {
	if got := (&Driver{}).Name(); got != "claude" {
		t.Errorf("Name = %q", got)
	}
}

func TestLaunchCommand(t *testing.T) {
	d := &Driver{}
	spec := agent.SessionSpec{ID: "s1", AgentSessionID: "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10", Model: "opus"}
	got := d.LaunchCommand(spec, "Fix #12")
	want := []string{"claude", "--session-id", "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10", "--model", "opus", "--", "Fix #12"}
	if !slices.Equal(got, want) {
		t.Errorf("LaunchCommand = %q, want %q", got, want)
	}
}

func TestLaunchCommandDefaultModel(t *testing.T) {
	got := (&Driver{Bin: "/opt/claude"}).LaunchCommand(agent.SessionSpec{AgentSessionID: "u"}, "hi")
	want := []string{"/opt/claude", "--session-id", "u", "--", "hi"}
	if !slices.Equal(got, want) {
		t.Errorf("LaunchCommand = %q, want %q", got, want)
	}
}

func TestLaunchCommandLongPromptIsOneArgument(t *testing.T) {
	prompt := "Work on acme/api#12: \"Fix the 'login' redirect\"\n\n" +
		"The body says:\n  - it loops `forever`\n  - $HOME and \\n stay literal\n" +
		"--help is not a flag here; neither is -p.\n"
	for len(prompt) < 20_000 {
		prompt += "Comment: it's still \"broken\" on Safari.\n"
	}
	argv := (&Driver{}).LaunchCommand(agent.SessionSpec{AgentSessionID: "u", Model: "sonnet"}, prompt)
	if argv[len(argv)-1] != prompt {
		t.Error("the prompt is not the last argument, whole")
	}
	if argv[len(argv)-2] != "--" {
		t.Errorf("the prompt isn't after --, so a leading - could be read as a flag: %q", argv[:len(argv)-1])
	}
	if len(argv) != 7 {
		t.Errorf("argv has %d words, want 7", len(argv))
	}
	// A prompt that starts with a dash stays the prompt.
	argv = (&Driver{}).LaunchCommand(agent.SessionSpec{AgentSessionID: "u"}, "--resume x")
	if argv[len(argv)-2] != "--" || argv[len(argv)-1] != "--resume x" {
		t.Errorf("LaunchCommand = %q", argv)
	}
}

func TestResumeCommand(t *testing.T) {
	d := &Driver{}
	got := d.ResumeCommand(agent.Session{ID: "s1", AgentSessionID: "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10"})
	want := []string{"claude", "--resume", "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10"}
	if !slices.Equal(got, want) {
		t.Errorf("ResumeCommand = %q, want %q", got, want)
	}
	got = d.ResumeCommand(agent.Session{AgentSessionID: "u", Model: "claude-opus-5-5"})
	want = []string{"claude", "--resume", "u", "--model", "claude-opus-5-5"}
	if !slices.Equal(got, want) {
		t.Errorf("ResumeCommand = %q, want %q", got, want)
	}
}

func TestSettingsFile(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "")
	t.Setenv("HOME", "/Users/dev")
	if got, want := SettingsFile(), filepath.Join("/Users/dev", ".claude", "settings.json"); got != want {
		t.Errorf("SettingsFile = %q, want %q", got, want)
	}
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/claude-config")
	if got, want := SettingsFile(), filepath.Join("/tmp/claude-config", "settings.json"); got != want {
		t.Errorf("SettingsFile with CLAUDE_CONFIG_DIR = %q, want %q", got, want)
	}
}

func TestNew(t *testing.T) {
	t.Setenv("CLAUDE_CONFIG_DIR", "/tmp/claude-config")
	d := New("/usr/local/bin/focus", []string{"claude-opus-5-5"})
	if d.Bin != "claude" || d.SettingsFile != "/tmp/claude-config/settings.json" || d.FocusBin != "/usr/local/bin/focus" {
		t.Errorf("New = %+v", d)
	}
}

func TestResumePromptCommand(t *testing.T) {
	for _, p := range []string{"go on", "--model x", "-", "Fix it:\n\n- one\n- two\n"} {
		got := (&Driver{}).ResumePromptCommand(agent.Session{AgentSessionID: "u"}, p)
		if want := []string{"claude", "--resume", "u", "--", p}; !slices.Equal(got, want) {
			t.Errorf("ResumePromptCommand = %q, want %q", got, want)
		}
		got = (&Driver{Bin: "/opt/claude"}).ResumePromptCommand(agent.Session{AgentSessionID: "u", Model: "opus"}, p)
		if want := []string{"/opt/claude", "--resume", "u", "--model", "opus", "--", p}; !slices.Equal(got, want) {
			t.Errorf("ResumePromptCommand with a model = %q, want %q", got, want)
		}
	}
}
