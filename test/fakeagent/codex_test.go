package main

import (
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	agentpkg "github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/rules"
)

// recordedCodexHooks is where the Codex driver's payloads are.
const recordedCodexHooks = "../../internal/agent/codex/testdata/hooks"

// newCodexFixture is a fixture whose hooks, as `focus hooks install` writes
// them for Codex, are in ~/.codex/hooks.json. edit may change them first.
func newCodexFixture(t *testing.T, script string, edit func(hooks map[string]any)) *fixture {
	t.Helper()
	f := newFixture(t, script)
	f.settings = filepath.Join(f.home, ".codex", "hooks.json")
	// Empty counts as unset, whatever the developer's own environment has.
	f.setenv("CODEX_HOME=", "CLAUDE_PROJECT_DIR=")
	f.installCodexHooks(edit)
	return f
}

func (f *fixture) installCodexHooks(edit func(hooks map[string]any)) {
	f.t.Helper()
	b, _, err := codex.InstallHooks(nil, f.settings, f.exe)
	if err != nil {
		f.t.Fatal(err)
	}
	if edit != nil {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			f.t.Fatal(err)
		}
		edit(m["hooks"].(map[string]any))
		if b, err = json.Marshal(m); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(f.settings), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.settings, b, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// codexArgv is a driver's command, with the binary it names replaced by the
// flag that makes the test binary a fake Codex.
func codexArgv(argv []string) []string {
	return append([]string{"--agent", "codex"}, argv[1:]...)
}

func launch(model, prompt string) []string {
	return codexArgv((&codex.Driver{}).LaunchCommand(agentpkg.SessionSpec{Model: model}, prompt))
}

// parseCodex reads each hook call with the Codex driver.
func parseCodex(t *testing.T, rs []record) []agentpkg.Event {
	t.Helper()
	var out []agentpkg.Event
	for i, r := range rs {
		if r.Payload == nil {
			continue
		}
		if !slices.Equal(r.Args, []string{"hook", "codex"}) {
			t.Errorf("call %d ran %q, want hook codex", i, r.Args)
		}
		e, err := codex.ParseHook("", r.Payload)
		if err != nil {
			t.Fatalf("call %d (%s): ParseHook: %v", i, r.event(), err)
		}
		out = append(out, e)
	}
	return out
}

// TestCodexPayloadsMatchRecorded checks each payload has the fields of the
// Codex driver's own test payload for its event, and that the driver reads
// it the same way.
func TestCodexPayloadsMatchRecorded(t *testing.T) {
	const cwd = "/Users/dev/repo"
	s, err := newCodexSession(options{SessionID: "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33"}, t.TempDir(), cwd, &printer{w: io.Discard})
	if err != nil {
		t.Fatal(err)
	}
	bash := s.bashInput("git push", "")
	patch, patchIn := s.tool("Write")
	interrupt := func() hookEvent {
		s.turnStarted("again")
		ev, ok := s.interrupted()
		if !ok {
			t.Fatal("no Interrupt during a turn")
		}
		return ev
	}
	for _, tc := range []struct {
		file    string
		ev      hookEvent
		kind    rules.Kind
		tool    string
		message string
		limit   rules.LimitKind
	}{
		{"user-prompt-submit.json", s.turnStarted("Fix it"), rules.KindTurnStarted, "", "Fix it", 0},
		{"pre-tool-use.json", s.toolStarted("Bash", bash, "call_1"), rules.KindToolStarted, "Bash", "", 0},
		{"post-tool-use.json", s.toolEnded(patch, patchIn, "call_1", "", "", 0), rules.KindToolEnded, "apply_patch", "", 0},
		{"permission-request-bash.json", s.permissionAsked("Bash", bash), rules.KindPermissionRequest, "Bash", "", 0},
		{"stop.json", s.turnEnded("Which one?"), rules.KindTurnEnded, "", "Which one?", 0},
		{"interrupt.json", interrupt(), rules.KindTurnEnded, "", "", 0},
		{"post-model-request-usage-limit.json", s.limited("rate_limit"), rules.KindLimitOrLogin, "", codexLimitErrors["rate_limit"], rules.UsageLimit},
		{"post-model-request-login-expired.json", s.limited("authentication_failed"), rules.KindLimitOrLogin, "", codexLimitErrors["authentication_failed"], rules.LoginExpired},
		{"post-model-request-spend-cap.json", s.limited("billing_error"), rules.KindLimitOrLogin, "", codexLimitErrors["billing_error"], rules.Billing},
		{"post-model-request-rate-limit.json", s.limited("server_error"), 0, "", codexLimitErrors["server_error"], 0},
		{"session-end.json", s.exited(), rules.KindExit, "", "", 0},
	} {
		t.Run(tc.file, func(t *testing.T) {
			recorded, err := os.ReadFile(filepath.Join(recordedCodexHooks, tc.file))
			if err != nil {
				t.Fatal(err)
			}
			ours, err := json.Marshal(tc.ev.payload)
			if err != nil {
				t.Fatal(err)
			}
			if got, want := keys(t, ours), keys(t, recorded); !slices.Equal(got, want) {
				t.Errorf("fields:\n got %v\nwant %v (from %s)", got, want, tc.file)
			}
			e, err := codex.ParseHook(tc.ev.name, ours)
			if err != nil {
				t.Fatal(err)
			}
			if e.Kind != tc.kind || e.Tool != tc.tool || e.Message != tc.message || e.Limit != tc.limit {
				t.Errorf("ParseHook = kind %v tool %q message %q limit %v; want %v %q %q %v",
					e.Kind, e.Tool, e.Message, e.Limit, tc.kind, tc.tool, tc.message, tc.limit)
			}
			if e.AgentSessionID != s.sessionID || e.Cwd != cwd || e.TranscriptPath != s.rollout.path {
				t.Errorf("ParseHook session %q cwd %q transcript %q", e.AgentSessionID, e.Cwd, e.TranscriptPath)
			}
			if tc.limit != 0 {
				// The message is the recorded one, word for word.
				want, err := codex.ParseHook("", recorded)
				if err != nil {
					t.Fatal(err)
				}
				if e.Message != want.Message {
					t.Errorf("error %q, want the recorded %q", e.Message, want.Message)
				}
			}
		})
	}
	for kind := range limitMessages {
		if codexLimitErrors[kind] == "" {
			t.Errorf("limit %s has no Codex message", kind)
		}
	}
}

// TestCodexScriptSteps runs every step but crash and nohooks as a fake
// Codex, launched as the driver launches it, against the recording hook.
func TestCodexScriptSteps(t *testing.T) {
	f := newCodexFixture(t, `prompt
tool Bash
tool Edit
ask Which database should I use?
wait
permission Write
limit rate_limit
wait
limit authentication_failed
limit billing_error
limit server_error
commit
push
done
sleep 10
exit
`, nil)
	f.setenv(permissionEnv + "=allow")
	remote := filepath.Join(filepath.Dir(f.cwd), "remote.git")
	git(t, filepath.Dir(f.cwd), "init", "--bare", "-b", "main", remote)
	git(t, f.cwd, "init", "-b", "main")
	git(t, f.cwd, "commit", "--allow-empty", "-m", "initial")
	git(t, f.cwd, "remote", "add", "origin", remote)

	p := f.run("use the test one\ngo on\n", launch("gpt-6.2-sol", "resume")...)
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, p.stdout, p.stderr)
	}
	rs := f.readRecords()
	es := parseCodex(t, rs)
	if len(es) == 0 {
		t.Fatalf("no hook ran\n%s", p.stdout)
	}

	sid := es[0].AgentSessionID
	if !regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[89ab][0-9a-f]{3}-[0-9a-f]{12}$`).MatchString(sid) {
		t.Errorf("session_id %q is no version 7 UUID", sid)
	}
	wantLines := []string{
		"fake agent: session " + sid + ", model gpt-6.2-sol",
		"prompt: resume",
		"tool: Bash",
		"tool: Edit",
		"Which database should I use?",
		"prompt: use the test one",
		"permission: Write",
		"approved",
		"limit: rate_limit",
		"prompt: go on",
		"limit: authentication_failed",
		"limit: billing_error",
		"limit: server_error",
		"commit",
		"commit: ok",
		"push",
		"push: ok",
		"done",
		"done: ok",
		"sleep: 10ms",
		"exit",
	}
	if got := p.lines(); !slices.Equal(got, wantLines) {
		t.Errorf("output:\n got %q\nwant %q", got, wantLines)
	}

	type call struct {
		hook  string
		kind  rules.Kind
		tool  string
		limit rules.LimitKind
	}
	want := []call{
		{"UserPromptSubmit", rules.KindTurnStarted, "", 0},
		{"PreToolUse", rules.KindToolStarted, "Bash", 0},
		{"PostToolUse", rules.KindToolEnded, "Bash", 0},
		{"PreToolUse", rules.KindToolStarted, "apply_patch", 0},
		{"PostToolUse", rules.KindToolEnded, "apply_patch", 0},
		{"Stop", rules.KindTurnEnded, "", 0},
		{"UserPromptSubmit", rules.KindTurnStarted, "", 0},
		{"PermissionRequest", rules.KindPermissionRequest, "apply_patch", 0},
		{"PostModelRequest", rules.KindLimitOrLogin, "", rules.UsageLimit},
		{"UserPromptSubmit", rules.KindTurnStarted, "", 0},
		{"PostModelRequest", rules.KindLimitOrLogin, "", rules.LoginExpired},
		{"PostModelRequest", rules.KindLimitOrLogin, "", rules.Billing},
		{"PostModelRequest", 0, "", 0},
		{"PreToolUse", rules.KindToolStarted, "Bash", 0}, // commit
		{"PostToolUse", rules.KindToolEnded, "Bash", 0},
		{"PreToolUse", rules.KindToolStarted, "Bash", 0}, // push
		{"PostToolUse", rules.KindToolEnded, "Bash", 0},
		{"PreToolUse", rules.KindToolStarted, "Bash", 0}, // done
		{"PostToolUse", rules.KindToolEnded, "Bash", 0},
		{"SessionEnd", rules.KindExit, "", 0},
	}
	var got []call
	for _, e := range es {
		got = append(got, call{e.Hook, e.Kind, e.Tool, e.Limit})
	}
	if !slices.Equal(got, want) {
		t.Fatalf("calls:\n got %v\nwant %v", got, want)
	}
	if es[0].Message != "resume" || es[5].Message != "Which database should I use?" || es[6].Message != "use the test one" {
		t.Errorf("messages %q %q %q", es[0].Message, es[5].Message, es[6].Message)
	}
	if es[1].RequestID == "" || es[1].RequestID != es[2].RequestID {
		t.Errorf("tool_use_id %q then %q", es[1].RequestID, es[2].RequestID)
	}
	if !slices.Contains(events(rs), "focus done") {
		t.Errorf("focus done didn't run: %q", events(rs))
	}

	for i, r := range rs {
		if r.Env["FOCUS_SESSION"] != "fs-1" || r.Env[markEnv] != "passed-through" || r.Env["CLAUDE_PROJECT_DIR"] != "" {
			t.Errorf("call %d (%s): env %v", i, r.event(), r.Env)
		}
		if r.Cwd != f.cwd {
			t.Errorf("call %d (%s): cwd %q, want %q", i, r.event(), r.Cwd, f.cwd)
		}
		if r.Payload == nil {
			continue
		}
		if r.event() != "SessionEnd" && r.field("model") != "gpt-6.2-sol" {
			t.Errorf("call %d (%s): model %v", i, r.event(), r.field("model"))
		}
	}
	for i, e := range es {
		if e.AgentSessionID != sid || e.TranscriptPath != es[0].TranscriptPath {
			t.Errorf("call %d (%s): session %q transcript %q", i, e.Hook, e.AgentSessionID, e.TranscriptPath)
		}
	}
	// A turn's events share its turn_id, and the next prompt starts another.
	turn := func(i int) any { return rs[i].field("turn_id") }
	if turn(0) == nil || turn(0) != turn(5) || turn(0) == turn(6) || turn(6) != turn(8) {
		t.Errorf("turn_id: %v %v, then %v %v", turn(0), turn(5), turn(6), turn(8))
	}
	if got := git(t, remote, "log", "-1", "--format=%s", "main"); got != "fake agent commit 1" {
		t.Errorf("the remote's main is at %q, want the fake agent's commit", got)
	}
}

func TestCodexCrash(t *testing.T) {
	f := newCodexFixture(t, "prompt\ncrash 3\n", nil)
	if code := f.run("", launch("", "go")...).wait(); code != 3 {
		t.Errorf("exit code %d, want 3", code)
	}
	if got := events(f.readRecords()); !slices.Equal(got, []string{"UserPromptSubmit"}) {
		t.Errorf("events %q, want only UserPromptSubmit", got)
	}
}

// TestCodexPermissionAnswers checks the fake Codex acts on the Codex
// driver's answer, and shows its own dialog when the hook releases the
// request by printing nothing.
func TestCodexPermissionAnswers(t *testing.T) {
	for _, tc := range []struct {
		name, mode, input string
		want              []string
	}{
		{"allow", "allow", "", []string{"approved"}},
		{"deny", "deny:Use the test database.", "", []string{"denied (Use the test database.)"}},
		{"released, approved in the dialog", "", "y\n", []string{"Allow Bash? (y/n)", "approved"}},
		{"released, denied in the dialog", "", "n\n", []string{"Allow Bash? (y/n)", "denied"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newCodexFixture(t, "permission Bash\n", nil)
			f.setenv(permissionEnv + "=" + tc.mode)
			p := f.run(tc.input, launch("", "go")...)
			want := append([]string{"permission: Bash"}, tc.want...)
			want = append(want, "idle")
			if got := p.lines()[1:]; !slices.Equal(got, want) {
				t.Errorf("output:\n got %q\nwant %q", got, want)
			}
			es := parseCodex(t, f.readRecords())
			if len(es) != 1 || es[0].Kind != rules.KindPermissionRequest {
				t.Errorf("calls %v, want one PermissionRequest", es)
			}
		})
	}
}

func TestCodexDecision(t *testing.T) {
	d := &codex.Driver{}
	allow, deny := string(d.PermissionAnswer(true, "")), string(d.PermissionAnswer(false, "No."))
	const event = `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":`
	for _, tc := range []struct {
		name          string
		results       []hookResult
		behavior, msg string
	}{
		{"no output", []hookResult{{}}, "", ""},
		{"allow", []hookResult{{Stdout: allow}}, "allow", ""},
		{"deny wins", []hookResult{{Stdout: allow}, {Stdout: deny}}, "deny", "No."},
		{"exit 2 denies with stderr", []hookResult{{ExitCode: 2, Stderr: "no\n"}}, "deny", "no"},
		{"plain text", []hookResult{{Stdout: "hello"}}, "", ""},
		{"no event name", []hookResult{{Stdout: `{"hookSpecificOutput":{"decision":{"behavior":"allow"}}}`}}, "", ""},
		{"updatedInput", []hookResult{{Stdout: event + `{"behavior":"allow","updatedInput":{"command":"ls"}}}}`}}, "", ""},
		{"updatedPermissions", []hookResult{{Stdout: event + `{"behavior":"allow","updatedPermissions":[]}}}`}}, "", ""},
		{"interrupt", []hookResult{{Stdout: event + `{"behavior":"deny","interrupt":true}}}`}}, "", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b, m := (&codexSession{}).decision(tc.results)
			if b != tc.behavior || m != tc.msg {
				t.Errorf("decision = %q %q, want %q %q", b, m, tc.behavior, tc.msg)
			}
		})
	}
}

// TestNoHooks checks the nohooks step stops every hook after it, for both
// agents, while the script goes on.
func TestNoHooks(t *testing.T) {
	const steps = "prompt\ntool Bash\npermission Bash\nlimit rate_limit\nask Done?\nexit\n"
	t.Run("codex", func(t *testing.T) {
		f := newCodexFixture(t, "nohooks\n"+steps, nil)
		f.setenv(permissionEnv + "=allow")
		p := f.run("y\n", launch("", "go")...)
		if code := p.wait(); code != 0 {
			t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
		}
		// Its own dialog, not the hook's allow.
		if got := p.lines(); !slices.Contains(got, "Allow Bash? (y/n)") || !slices.Contains(got, "exit") {
			t.Errorf("output %q", got)
		}
		if rs := f.readRecords(); len(rs) != 0 {
			t.Errorf("hooks ran: %q", events(rs))
		}
	})
	t.Run("claude, part way", func(t *testing.T) {
		f := newFixture(t, "prompt\nnohooks\nask Done?\nexit\n")
		f.installHooks(nil)
		f.run("", "--", "go")
		if got := events(f.readRecords()); !slices.Equal(got, []string{"UserPromptSubmit"}) {
			t.Errorf("events %q, want only UserPromptSubmit", got)
		}
	})
}

// TestCodexSIGINT checks an interrupt fires Interrupt during a turn, and
// nothing between turns.
func TestCodexSIGINT(t *testing.T) {
	f := newCodexFixture(t, "prompt\nsleep 60000\nask Next?\nsleep 60001\n", nil)
	p := f.start(launch("", "go")...)
	for _, line := range []string{"sleep: 60000ms", "sleep: 60001ms"} {
		p.waitFor(line)
		if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
	}
	p.waitFor("idle")
	_ = p.stdin.Close()
	p.wait()
	rs := f.readRecords()
	if got, want := events(rs), []string{"UserPromptSubmit", "Interrupt", "Stop"}; !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
	if e := parseCodex(t, rs)[1]; e.Kind != rules.KindTurnEnded {
		t.Errorf("Interrupt parses to %v", e.Kind)
	}
	if rs[0].field("turn_id") != rs[1].field("turn_id") {
		t.Errorf("Interrupt has another turn_id than its turn")
	}
}

// TestCodexSIGINTDuringLastHook checks an interrupt while the hooks of a
// turn's last event run still fires Interrupt for that turn, and only once.
func TestCodexSIGINTDuringLastHook(t *testing.T) {
	for _, tc := range []struct{ step, event string }{
		{"ask Next?", "Stop"},
		{"limit rate_limit", "PostModelRequest"},
	} {
		t.Run(tc.event, func(t *testing.T) {
			f := newCodexFixture(t, "prompt\n"+tc.step+"\nsleep 60000\n", func(hooks map[string]any) {
				// Beside the recording hook, one that is still running when
				// the SIGINT comes.
				hooks[tc.event] = append(hooks[tc.event].([]any), map[string]any{
					"hooks": []any{map[string]any{"type": "command", "command": "sleep 60"}},
				})
			})
			p := f.start(launch("", "go")...)
			interrupt := func() {
				t.Helper()
				if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
					t.Fatal(err)
				}
			}
			deadline := time.Now().Add(10 * time.Second)
			for len(f.readRecords()) < 2 {
				if time.Now().After(deadline) {
					t.Fatalf("the %s hook never ran", tc.event)
				}
				time.Sleep(10 * time.Millisecond)
			}
			interrupt()
			p.waitFor("sleep: 60000ms")
			interrupt() // between turns now, so it fires nothing
			p.waitFor("idle")
			_ = p.stdin.Close()
			p.wait()

			rs := f.readRecords()
			if got, want := events(rs), []string{"UserPromptSubmit", tc.event, "Interrupt"}; !slices.Equal(got, want) {
				t.Fatalf("events %q, want %q", got, want)
			}
			if e := parseCodex(t, rs)[2]; e.Kind != rules.KindTurnEnded {
				t.Errorf("Interrupt parses to %v", e.Kind)
			}
			if rs[0].field("turn_id") != rs[2].field("turn_id") {
				t.Errorf("Interrupt has another turn_id than its turn")
			}
		})
	}
}

// TestCodexTranscript checks the driver's Summary reads the transcript the
// payloads name, and that a resumed session goes on with it.
func TestCodexTranscript(t *testing.T) {
	f := newCodexFixture(t, "prompt\ntool Bash\nask Opened PR 24.\nexit\n", nil)
	f.run("", launch("", "go")...)
	first := parseCodex(t, f.readRecords())
	path := first[0].TranscriptPath
	sessions := filepath.Join(f.home, ".codex", "sessions") + string(filepath.Separator)
	if !strings.HasPrefix(path, sessions) || !strings.HasSuffix(path, "-"+first[0].AgentSessionID+".jsonl") {
		t.Errorf("transcript_path %q", path)
	}
	summary := func(want string) {
		t.Helper()
		if got, err := codex.Summary(path); err != nil || got != want {
			t.Errorf("Summary = %q, %v; want %q", got, err, want)
		}
	}
	summary("Opened PR 24.")

	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var types []string
	for line := range strings.Lines(string(b)) {
		var item struct {
			Timestamp string `json:"timestamp"`
			Type      string `json:"type"`
			Payload   struct {
				Type string `json:"type"`
			} `json:"payload"`
		}
		if err := json.Unmarshal([]byte(line), &item); err != nil || item.Timestamp == "" {
			t.Fatalf("line %q: %v", line, err)
		}
		types = append(types, strings.TrimSuffix(item.Type+" "+item.Payload.Type, " "))
	}
	want := []string{"session_meta", "turn_context", "response_item message", "event_msg user_message",
		"response_item function_call", "response_item function_call_output",
		"response_item message", "event_msg agent_message"}
	if !slices.Equal(types, want) {
		t.Errorf("items:\n got %q\nwant %q", types, want)
	}

	argv := codexArgv((&codex.Driver{}).ResumeCommand(agentpkg.Session{AgentSessionID: first[0].AgentSessionID, Model: "gpt-6-sol"}))
	p := f.run("more\nand more\n", argv...)
	if got, want := p.lines()[0], "fake agent: resumed session "+first[0].AgentSessionID+", model gpt-6-sol"; got != want {
		t.Errorf("first line %q, want %q", got, want)
	}
	for _, e := range parseCodex(t, f.readRecords())[len(first):] {
		if e.TranscriptPath != path || e.AgentSessionID != first[0].AgentSessionID {
			t.Errorf("%s after resuming: session %q transcript %q", e.Hook, e.AgentSessionID, e.TranscriptPath)
		}
	}
	summary("Opened PR 24.") // the resumed script asks it again

	// A prompt with the resume is the first prompt step's.
	argv2 := codexArgv((&codex.Driver{}).ResumePromptCommand(agentpkg.Session{AgentSessionID: first[0].AgentSessionID}, "- go on"))
	if got := f.run("", argv2...).lines(); len(got) < 2 || got[1] != "prompt: - go on" {
		t.Errorf("resumed with a prompt, it printed %q", got)
	}

	// With no script left, a typed line gets a reply.
	if err := os.WriteFile(f.script, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	f.run("hello\n", argv...)
	summary("You said: hello")
}

// TestCodexHooksFile checks where the hooks and the transcript go for each
// setting, FAKEAGENT_SETTINGS first.
func TestCodexHooksFile(t *testing.T) {
	for _, tc := range []struct {
		name           string
		settings, home bool
		hooks          string // where the hooks are, under the test's folder
		transcripts    string
	}{
		{"FAKEAGENT_SETTINGS", true, false, "set/my-hooks.json", "set/sessions"},
		{"CODEX_HOME", false, true, "codex-home/hooks.json", "codex-home/sessions"},
		{"both", true, true, "set/my-hooks.json", "codex-home/sessions"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "prompt\n")
			root := filepath.Dir(f.home)
			f.setenv("CODEX_HOME=")
			f.settings = filepath.Join(root, tc.hooks)
			f.installCodexHooks(nil)
			if tc.settings {
				f.setenv("FAKEAGENT_SETTINGS=" + f.settings)
			}
			if tc.home {
				f.setenv("CODEX_HOME=" + filepath.Join(root, "codex-home"))
			}
			f.run("", launch("", "go")...)
			es := parseCodex(t, f.readRecords())
			if len(es) != 1 {
				t.Fatalf("%d hook calls, want 1", len(es))
			}
			if dir := filepath.Join(root, tc.transcripts); !strings.HasPrefix(es[0].TranscriptPath, dir) {
				t.Errorf("transcript_path %q, want it in %q", es[0].TranscriptPath, dir)
			}
			if _, err := os.Stat(filepath.Join(f.home, ".codex")); err == nil {
				t.Errorf("it wrote to ~/.codex")
			}
		})
	}
}

func TestCodexHooksRules(t *testing.T) {
	groups := func() []matcherGroup {
		return []matcherGroup{{Matcher: "Bash", Hooks: []handler{
			{Type: "command", Command: "a"},
			{Type: "command", Command: "b", Timeout: 2},
			{Type: "command", Command: "c", Timeout: 60},
		}}}
	}
	c := hookConfig{"SessionEnd": groups(), "Interrupt": groups(), "Stop": groups(), "PreToolUse": groups()}
	codexHooks(c)
	for _, tc := range []struct {
		event    string
		matcher  string
		timeouts []float64
	}{
		{"SessionEnd", "", []float64{1, 2, 3}},
		{"Interrupt", "", []float64{1, 2, 3}},
		{"Stop", "", []float64{0, 2, 60}},
		{"PreToolUse", "Bash", []float64{0, 2, 60}},
	} {
		g := c[tc.event][0]
		var got []float64
		for _, h := range g.Hooks {
			got = append(got, h.Timeout)
		}
		if g.Matcher != tc.matcher || !slices.Equal(got, tc.timeouts) {
			t.Errorf("%s: matcher %q timeouts %v, want %q %v", tc.event, g.Matcher, got, tc.matcher, tc.timeouts)
		}
	}
}

// TestCodexHookTimeout checks a hook past its timeout is killed and the
// fake Codex shows its own dialog.
func TestCodexHookTimeout(t *testing.T) {
	f := newCodexFixture(t, "permission Bash\n", func(hooks map[string]any) {
		group := hooks["PermissionRequest"].([]any)[0].(map[string]any)
		group["hooks"].([]any)[0].(map[string]any)["timeout"] = 1
	})
	f.setenv(permissionEnv + "=sleep:60")
	p := f.run("y\n", launch("", "go")...)
	want := []string{"permission: Bash", "hook PermissionRequest: timed out after 1s", "Allow Bash? (y/n)", "approved", "idle"}
	if got := p.lines()[1:]; !slices.Equal(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
}

// TestCodexCheck runs the driver's Check, for real, against the fake agent
// under the name codex: a stub that execs it by that name, one that passes
// the flag, and a symlink.
func TestCodexCheck(t *testing.T) {
	t.Setenv(asAgentEnv, "1")
	for name, stub := range map[string]string{
		"exec -a": "#!/bin/bash\nexec -a codex '%s' \"$@\"\n",
		"flag":    "#!/bin/sh\nexec '%s' --agent codex \"$@\"\n",
		"symlink": "",
	} {
		t.Run(name, func(t *testing.T) {
			f := newCodexFixture(t, "", nil)
			bin := filepath.Join(t.TempDir(), "codex")
			var err error
			if stub == "" {
				err = os.Symlink(f.exe, bin)
			} else {
				err = os.WriteFile(bin, []byte(strings.Replace(stub, "%s", f.exe, 1)), 0o755)
			}
			if err != nil {
				t.Fatal(err)
			}
			st, err := (&codex.Driver{Bin: bin, HooksFile: f.settings, FocusBin: f.exe}).Check(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if !st.Installed || !st.LoggedIn || !st.HooksInstalled || st.Version != codexVersion || len(st.Problems) != 0 {
				t.Errorf("Check = %+v", st)
			}
		})
	}
}

func TestPickAgent(t *testing.T) {
	for _, tc := range []struct {
		argv0   string
		args    []string
		isCodex bool
		rest    []string
		err     string
	}{
		{"/x/fakeagent", []string{"--", "go"}, false, []string{"--", "go"}, ""},
		{"/x/codex", []string{"--", "go"}, true, []string{"--", "go"}, ""},
		{"/x/fakeagent", []string{"--agent", "codex", "go"}, true, []string{"go"}, ""},
		{"codex", []string{"--agent", "claude", "go"}, false, []string{"go"}, ""},
		{"fakeagent", []string{"--", "--agent", "codex"}, false, []string{"--", "--agent", "codex"}, ""},
		{"fakeagent", []string{"--agent"}, false, nil, "--agent needs a value"},
		{"fakeagent", []string{"--agent", "gemini"}, false, nil, `unknown agent "gemini" (want claude or codex)`},
	} {
		isCodex, rest, err := pickAgent(tc.argv0, tc.args)
		msg := ""
		if err != nil {
			msg = err.Error()
		}
		if isCodex != tc.isCodex || !slices.Equal(rest, tc.rest) || msg != tc.err {
			t.Errorf("pickAgent(%q, %q) = %v %q %q", tc.argv0, tc.args, isCodex, rest, msg)
		}
	}
}

func TestParseCodexArgs(t *testing.T) {
	d := &codex.Driver{}
	for _, tc := range []struct {
		name string
		args []string
		want options // SessionID "" means a generated one
		err  string
	}{
		{"launch", d.LaunchCommand(agentpkg.SessionSpec{Model: "m"}, "-v resume")[1:], options{Model: "m", Prompt: "-v resume", HasPrompt: true}, ""},
		{"launch, prompt named resume", d.LaunchCommand(agentpkg.SessionSpec{}, "resume")[1:], options{Prompt: "resume", HasPrompt: true}, ""},
		{"no prompt", nil, options{}, ""},
		{"resume", d.ResumeCommand(agentpkg.Session{AgentSessionID: "-id", Model: "m"})[1:], options{SessionID: "-id", Model: "m", Resume: true}, ""},
		{"resume with a prompt", d.ResumePromptCommand(agentpkg.Session{AgentSessionID: "-id", Model: "m"}, "- go\non")[1:],
			options{SessionID: "-id", Model: "m", Resume: true, Prompt: "- go\non", HasPrompt: true}, ""},
		{"resume without an ID", []string{"resume"}, options{}, "resume wants one session ID"},
		{"resume with two prompts", []string{"resume", "id", "a", "b"}, options{}, "resume wants one session ID and at most one prompt"},
		{"Claude's option", []string{"--session-id", "x"}, options{}, `unknown option "--session-id"`},
		{"model without a value", []string{"--model"}, options{}, "--model needs a value"},
		{"two prompts", []string{"a", "b"}, options{}, "want one prompt argument, got 2"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseCodexArgs(tc.args)
			if tc.err != "" {
				if err == nil || !strings.HasPrefix(err.Error(), tc.err) {
					t.Fatalf("error %v, want %q", err, tc.err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if tc.want.SessionID == "" {
				if got.SessionID == "" {
					t.Error("no session ID was generated")
				}
				got.SessionID = ""
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}
