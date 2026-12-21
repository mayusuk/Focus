package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/rules"
)

// recordedHooks is where the Claude driver's recorded payloads are.
const recordedHooks = "../../internal/agent/claude/testdata/hooks"

func keys(t *testing.T, raw []byte) []string {
	t.Helper()
	var m map[string]json.RawMessage
	if err := json.Unmarshal(raw, &m); err != nil {
		t.Fatal(err)
	}
	var ks []string
	for k := range m {
		ks = append(ks, k)
	}
	slices.Sort(ks)
	return ks
}

// TestPayloadsMatchRecorded checks each payload the fake agent sends has the
// fields of the recorded payload for its event, and that the Claude driver
// reads it as it reads the recorded one.
func TestPayloadsMatchRecorded(t *testing.T) {
	cwd := "/Users/dev/repo"
	p := &payloads{sessionID: "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10", cwd: cwd, configDir: "/Users/dev/.claude"}
	for _, tc := range []struct {
		file    string
		payload map[string]any
		kind    rules.Kind
		tool    string
		message string
		limit   rules.LimitKind
	}{
		{"user-prompt-submit.json", p.userPromptSubmit("Fix it"), rules.KindTurnStarted, "", "Fix it", 0},
		{"pre-tool-use.json", p.preToolUse("Bash", toolInput("Bash", cwd), "toolu_01X"), rules.KindToolStarted, "Bash", "", 0},
		{"post-tool-use.json", p.postToolUse("Write", toolInput("Write", cwd), toolResponse("Write", toolInput("Write", cwd), "", ""), "toolu_01X", 5), rules.KindToolEnded, "Write", "", 0},
		{"stop.json", p.stop("Which one?"), rules.KindTurnEnded, "", "Which one?", 0},
		{"stop-failure-rate-limit.json", p.stopFailure("rate_limit"), rules.KindLimitOrLogin, "", "API Error: Rate limit reached", rules.UsageLimit},
		{"stop-failure-authentication-failed.json", p.stopFailure("authentication_failed"), rules.KindLimitOrLogin, "", "API Error: OAuth token has expired", rules.LoginExpired},
		{"stop-failure-billing-error.json", p.stopFailure("billing_error"), rules.KindLimitOrLogin, "", "API Error: Credit balance is too low", rules.Billing},
		{"stop-failure-server-error.json", p.stopFailure("server_error"), rules.KindTurnEnded, "", "API Error: Overloaded", 0},
		{"notification-idle-prompt.json", p.idlePrompt(), rules.KindIdlePrompt, "", "Claude is waiting for your input", 0},
		{"permission-request-bash.json", p.permissionRequest("Bash", map[string]any{"command": "rm -rf node_modules", "description": "Remove"}), rules.KindPermissionRequest, "Bash", "", 0},
		{"permission-request-write.json", p.permissionRequest("Write", toolInput("Write", cwd)), rules.KindPermissionRequest, "Write", "", 0},
		{"session-end.json", p.sessionEnd(), rules.KindExit, "", "", 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			recorded, err := os.ReadFile(filepath.Join(recordedHooks, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			ours, err := json.Marshal(tc.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := keys(t, ours), keys(t, recorded); !slices.Equal(got, want) {
				t.Errorf("fields:\n got %v\nwant %v (from %s)", got, want, tc.file)
			}
			e, err := claude.ParseHook("", ours)
			if err != nil {
				t.Fatal(err)
			}
			if e.Kind != tc.kind || e.Tool != tc.tool || e.Message != tc.message || e.Limit != tc.limit {
				t.Errorf("ParseHook = kind %v tool %q message %q limit %v; want %v %q %q %v",
					e.Kind, e.Tool, e.Message, e.Limit, tc.kind, tc.tool, tc.message, tc.limit)
			}
			if e.AgentSessionID != p.sessionID || e.Cwd != cwd {
				t.Errorf("ParseHook session %q cwd %q", e.AgentSessionID, e.Cwd)
			}
		})
	}
}

func TestTranscriptPath(t *testing.T) {
	p := &payloads{sessionID: "abc", cwd: "/Users/dev/my.repo", configDir: "/Users/dev/.claude"}
	if got, want := p.transcriptPath(), "/Users/dev/.claude/projects/-Users-dev-my-repo/abc.jsonl"; got != want {
		t.Errorf("transcriptPath = %q, want %q", got, want)
	}
}

func TestMatches(t *testing.T) {
	for _, tc := range []struct {
		matcher, value string
		want           bool
	}{
		{"", "Bash", true},
		{"*", "Bash", true},
		{"Bash", "Bash", true},
		{"Bash", "BashOutput", false},
		{"Edit|Write", "Write", true},
		{"Edit|Write", "Read", false},
		{"mcp__.*", "mcp__github__x", true},
		{"(", "(", true},
		{"(", "Bash", false},
	} {
		if got := matches(tc.matcher, tc.value); got != tc.want {
			t.Errorf("matches(%q, %q) = %v, want %v", tc.matcher, tc.value, got, tc.want)
		}
	}
}

func TestCommands(t *testing.T) {
	c := hookConfig{"PreToolUse": {
		{Matcher: "Write", Hooks: []handler{{Type: "command", Command: "w"}}},
		{Matcher: "*", Hooks: []handler{{Type: "command", Command: "all"}, {Type: "prompt", Command: "p"}}},
		{Hooks: []handler{{Type: "command", Command: "all"}}},
	}}
	var got []string
	for _, h := range c.commands("PreToolUse", "Bash") {
		got = append(got, h.Command)
	}
	if want := []string{"all"}; !slices.Equal(got, want) {
		t.Errorf("commands for Bash = %v, want %v", got, want)
	}
	got = nil
	for _, h := range c.commands("PreToolUse", "Write") {
		got = append(got, h.Command)
	}
	if want := []string{"w", "all"}; !slices.Equal(got, want) {
		t.Errorf("commands for Write = %v, want %v", got, want)
	}
}

// TestCommandsIgnoreMatcherOnEventsWithout checks that a matcher on an
// event that takes none, such as Stop, is ignored as Claude Code ignores
// it, while one on an event that takes a matcher still selects.
func TestCommandsIgnoreMatcherOnEventsWithout(t *testing.T) {
	groups := []matcherGroup{
		{Matcher: "Bash", Hooks: []handler{{Type: "command", Command: "bash"}}},
		{Matcher: "*", Hooks: []handler{{Type: "command", Command: "star"}}},
		{Matcher: "(", Hooks: []handler{{Type: "command", Command: "bad"}}},
		{Hooks: []handler{{Type: "command", Command: "none"}}},
	}
	c := hookConfig{"UserPromptSubmit": groups, "Stop": groups, "SessionEnd": groups, "StopFailure": groups}
	for _, tc := range []struct {
		event, value string
		want         []string
	}{
		{"UserPromptSubmit", "", []string{"bash", "star", "bad", "none"}},
		{"Stop", "", []string{"bash", "star", "bad", "none"}},
		{"SessionEnd", "prompt_input_exit", []string{"star", "none"}},
		{"StopFailure", "rate_limit", []string{"star", "none"}},
	} {
		var got []string
		for _, h := range c.commands(tc.event, tc.value) {
			got = append(got, h.Command)
		}
		if !slices.Equal(got, tc.want) {
			t.Errorf("commands(%q, %q) = %v, want %v", tc.event, tc.value, got, tc.want)
		}
	}
}

func TestPermissionDecision(t *testing.T) {
	d := &claude.Driver{}
	allow := string(d.PermissionAnswer(true, ""))
	deny := string(d.PermissionAnswer(false, "Use the test database."))
	for _, tc := range []struct {
		name          string
		results       []hookResult
		behavior, msg string
	}{
		{"none", nil, "", ""},
		{"no output", []hookResult{{}}, "", ""},
		{"allow", []hookResult{{Stdout: allow + "\n"}}, "allow", ""},
		{"deny", []hookResult{{Stdout: deny}}, "deny", "Use the test database."},
		{"deny wins", []hookResult{{Stdout: allow}, {Stdout: deny}}, "deny", "Use the test database."},
		{"exit 2 denies with stderr", []hookResult{{ExitCode: 2, Stderr: "no\n"}}, "deny", "no"},
		{"other exit codes don't answer", []hookResult{{ExitCode: 1, Stdout: allow}}, "", ""},
		{"timed out", []hookResult{{TimedOut: true, Stdout: allow}}, "", ""},
		{"interrupted", []hookResult{{Interrupted: true, Stdout: allow}}, "", ""},
		{"plain text", []hookResult{{Stdout: "hello"}}, "", ""},
		{"another event's output", []hookResult{{Stdout: `{"hookSpecificOutput":{"hookEventName":"PreToolUse","decision":{"behavior":"allow"}}}`}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, m := permissionDecision(tc.results)
			if b != tc.behavior || m != tc.msg {
				t.Errorf("permissionDecision = %q %q, want %q %q", b, m, tc.behavior, tc.msg)
			}
		})
	}
}

func TestShellJoin(t *testing.T) {
	if got, want := shellJoin([]string{"/a b/focus", "done", "it's"}), `'/a b/focus' done 'it'\''s'`; got != want {
		t.Errorf("shellJoin = %q, want %q", got, want)
	}
}
