package codex

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/mayusuk/focus/internal/agent"
)

func TestName(t *testing.T) {
	if got := (&Driver{}).Name(); got != "codex" {
		t.Errorf("Name = %q", got)
	}
}

func TestLaunchCommand(t *testing.T) {
	d := &Driver{}
	// Codex takes no session ID chosen up front, so one in the spec isn't
	// passed.
	spec := agent.SessionSpec{ID: "s1", AgentSessionID: "ignored", Model: "gpt-6.3-astra"}
	got := d.LaunchCommand(spec, "Fix #12")
	want := []string{"codex", "--model", "gpt-6.3-astra", "--", "Fix #12"}
	if !slices.Equal(got, want) {
		t.Errorf("LaunchCommand = %q, want %q", got, want)
	}
}

func TestLaunchCommandEmptyModel(t *testing.T) {
	got := (&Driver{Bin: "/opt/homebrew/bin/codex"}).LaunchCommand(agent.SessionSpec{ID: "s1"}, "hi")
	want := []string{"/opt/homebrew/bin/codex", "--", "hi"}
	if !slices.Equal(got, want) {
		t.Errorf("LaunchCommand = %q, want %q", got, want)
	}
}

func TestLaunchCommandPromptIsOneArgument(t *testing.T) {
	prompt := "Work on acme/api#12: \"Fix the 'login' redirect\"\n\n" +
		"The body says:\n  - it loops `forever`\n  - $HOME and \\n stay literal\n" +
		"--help is not a flag here; neither is -m.\n"
	for len(prompt) < 20_000 {
		prompt += "Comment: it's still \"broken\" on Safari.\n"
	}
	argv := (&Driver{}).LaunchCommand(agent.SessionSpec{Model: "gpt-5.5"}, prompt)
	if argv[len(argv)-1] != prompt {
		t.Error("the prompt is not the last argument, whole")
	}
	if argv[len(argv)-2] != "--" {
		t.Errorf("the prompt isn't after --, so a leading - could be read as a flag: %q", argv[:len(argv)-1])
	}
	if len(argv) != 5 {
		t.Errorf("argv has %d words, want 5", len(argv))
	}
	// A prompt that starts with a dash, or names a subcommand, stays the
	// prompt.
	for _, p := range []string{"--model x", "resume", "-"} {
		argv = (&Driver{}).LaunchCommand(agent.SessionSpec{}, p)
		if !slices.Equal(argv, []string{"codex", "--", p}) {
			t.Errorf("LaunchCommand(%q) = %q", p, argv)
		}
	}
}

func TestResumeCommand(t *testing.T) {
	d := &Driver{}
	got := d.ResumeCommand(agent.Session{ID: "s1", AgentSessionID: "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33"})
	want := []string{"codex", "resume", "--", "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33"}
	if !slices.Equal(got, want) {
		t.Errorf("ResumeCommand = %q, want %q", got, want)
	}
	got = (&Driver{Bin: "/opt/codex"}).ResumeCommand(agent.Session{AgentSessionID: "u", Model: "gpt-6.2-sol"})
	want = []string{"/opt/codex", "resume", "--model", "gpt-6.2-sol", "--", "u"}
	if !slices.Equal(got, want) {
		t.Errorf("ResumeCommand = %q, want %q", got, want)
	}
}

func TestHooksFile(t *testing.T) {
	t.Setenv("CODEX_HOME", "")
	t.Setenv("HOME", "/Users/dev")
	if got, want := HooksFile(), filepath.Join("/Users/dev", ".codex", "hooks.json"); got != want {
		t.Errorf("HooksFile = %q, want %q", got, want)
	}
	t.Setenv("CODEX_HOME", "/tmp/codex-home")
	if got, want := HooksFile(), filepath.Join("/tmp/codex-home", "hooks.json"); got != want {
		t.Errorf("HooksFile with CODEX_HOME = %q, want %q", got, want)
	}
}

func TestNew(t *testing.T) {
	t.Setenv("CODEX_HOME", "/tmp/codex-home")
	d := New("/usr/local/bin/focus", []string{"o4-mini"})
	if d.Bin != "codex" || d.HooksFile != "/tmp/codex-home/hooks.json" || d.FocusBin != "/usr/local/bin/focus" ||
		!slices.Equal(d.Models, []string{"o4-mini"}) {
		t.Errorf("New = %+v", d)
	}
}

func TestResumePromptCommand(t *testing.T) {
	for _, p := range []string{"go on", "--model x", "-", "Fix it:\n\n- one\n- two\n"} {
		got := (&Driver{}).ResumePromptCommand(agent.Session{AgentSessionID: "u"}, p)
		if want := []string{"codex", "resume", "--", "u", p}; !slices.Equal(got, want) {
			t.Errorf("ResumePromptCommand = %q, want %q", got, want)
		}
		got = (&Driver{Bin: "/opt/codex"}).ResumePromptCommand(agent.Session{AgentSessionID: "u", Model: "gpt-5.5"}, p)
		if want := []string{"/opt/codex", "resume", "--model", "gpt-5.5", "--", "u", p}; !slices.Equal(got, want) {
			t.Errorf("ResumePromptCommand with a model = %q, want %q", got, want)
		}
	}
}
