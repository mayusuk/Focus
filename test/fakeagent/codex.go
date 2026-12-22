package main

import (
	"crypto/rand"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Codex's side. It follows Codex as the codex package's comment describes it
// (internal/agent/codex). TestCodexPayloadsMatchRecorded keeps the payloads
// in step with the ones in internal/agent/codex/testdata/hooks/.

const (
	// codexVersion is the Codex the payloads follow.
	codexVersion = "0.179.0"
	// codexModel is the model sent when none is given.
	codexModel = "gpt-6.3-astra"
)

// codexLimitErrors are Codex's messages for the script's limit kinds: those
// of the recorded payloads, and for server_error a dropped stream, which is
// neither a limit nor a login.
var codexLimitErrors = map[string]string{
	"rate_limit":            "You’ve hit your usage limit. Visit https://chatgpt.com/settings/usage to purchase more credits or try again at 3:00 PM.",
	"authentication_failed": "Your access token could not be refreshed because your refresh token has expired. Please log out and sign in again.",
	"billing_error":         "You hit your spend cap set in your workspace. Increase your spend cap to continue.",
	"server_error":          "stream disconnected before completion: the server closed the connection",
}

// codexCommand answers the commands the Codex driver's Check runs, and
// reports whether args was one.
func codexCommand(args []string, stdout, stderr io.Writer) bool {
	switch {
	case slices.Equal(args, []string{"--version"}):
		fmt.Fprintln(stdout, "codex-cli "+codexVersion)
	case slices.Equal(args, []string{"login", "status"}):
		fmt.Fprintln(stderr, "Logged in using ChatGPT")
	default:
		return false
	}
	return true
}

// parseCodexArgs reads the arguments the Codex driver's LaunchCommand,
// ResumeCommand and ResumePromptCommand build. A launch gets a new session ID.
func parseCodexArgs(args []string) (options, error) {
	var o options
	if len(args) > 0 && args[0] == "resume" {
		o.Resume, args = true, args[1:]
	}
	var positional []string
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--":
			positional = append(positional, args[i+1:]...)
			i = len(args)
		case a == "--model":
			if i+1 >= len(args) {
				return o, errors.New("--model needs a value")
			}
			i++
			o.Model = args[i]
		case strings.HasPrefix(a, "-"):
			return o, fmt.Errorf("unknown option %q", a)
		default:
			positional = append(positional, a)
		}
	}
	if o.Resume {
		if len(positional) < 1 || len(positional) > 2 || positional[0] == "" {
			return o, fmt.Errorf("resume wants one session ID and at most one prompt, got %q", positional)
		}
		o.SessionID = positional[0]
		if len(positional) == 2 {
			o.Prompt, o.HasPrompt = positional[1], true
		}
		return o, nil
	}
	o.SessionID = newUUIDv7()
	switch len(positional) {
	case 0:
	case 1:
		o.Prompt, o.HasPrompt = positional[0], true
	default:
		return o, fmt.Errorf("want one prompt argument, got %d", len(positional))
	}
	return o, nil
}

// codexHome is where the transcripts go: CODEX_HOME, or else the folder of
// FAKEAGENT_SETTINGS, or else ~/.codex.
func codexHome() string {
	if dir := os.Getenv("CODEX_HOME"); dir != "" {
		return dir
	}
	if f := os.Getenv("FAKEAGENT_SETTINGS"); f != "" {
		return filepath.Dir(f)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return ".codex"
	}
	return filepath.Join(home, ".codex")
}

// codexHooksFile is the hooks file the hooks come from.
func codexHooksFile() string {
	if f := os.Getenv("FAKEAGENT_SETTINGS"); f != "" {
		return f
	}
	return filepath.Join(codexHome(), "hooks.json")
}

// codexHooks changes the hooks to what Codex makes of them: a matcher counts
// only on the tool events, and SessionEnd and Interrupt hooks get 1 second
// by default and at most 3.
func codexHooks(c hookConfig) {
	for event, groups := range c {
		tool := event == "PreToolUse" || event == "PostToolUse" || event == "PermissionRequest"
		short := event == "SessionEnd" || event == "Interrupt"
		for i := range groups {
			if !tool {
				groups[i].Matcher = ""
			}
			if !short {
				continue
			}
			for j := range groups[i].Hooks {
				h := &groups[i].Hooks[j]
				if h.Timeout <= 0 {
					h.Timeout = 1
				}
				h.Timeout = min(h.Timeout, 3)
			}
		}
	}
}

// codexSession is a Codex session. Each method that builds an event first
// writes what happened to the transcript, so a hook can read it there.
type codexSession struct {
	sessionID string
	cwd       string
	model     string
	// turnID is the turn under way, or "" between turns.
	turnID  string
	rollout *rollout
}

// newCodexSession starts the session's transcript under home.
func newCodexSession(opts options, home, cwd string, out *printer) (*codexSession, error) {
	s := &codexSession{sessionID: opts.SessionID, cwd: cwd, model: opts.Model}
	if s.model == "" {
		s.model = codexModel
	}
	var err error
	s.rollout, err = openRollout(filepath.Join(home, "sessions"), s.sessionID, cwd, opts.Resume, out)
	return s, err
}

func (s *codexSession) hookEnv() []string { return nil }

func (s *codexSession) common(event string) map[string]any {
	return map[string]any{
		"session_id":      s.sessionID,
		"transcript_path": s.rollout.path,
		"cwd":             s.cwd,
		"hook_event_name": event,
	}
}

// turn is common plus the fields of an event inside a turn. A step with no
// prompt before it starts a turn of its own.
func (s *codexSession) turn(event string) map[string]any {
	if s.turnID == "" {
		s.turnID = newUUIDv7()
	}
	m := s.common(event)
	m["turn_id"] = s.turnID
	m["model"] = s.model
	m["permission_mode"] = "default"
	return m
}

func (s *codexSession) turnStarted(prompt string) hookEvent {
	s.turnID = newUUIDv7()
	s.rollout.add("turn_context", map[string]any{"cwd": s.cwd, "approval_policy": "on-request", "model": s.model})
	s.rollout.message("user", "input_text", prompt)
	s.rollout.add("event_msg", map[string]any{"type": "user_message", "message": prompt, "images": []any{}})
	m := s.turn("UserPromptSubmit")
	m["prompt"] = prompt
	return hookEvent{"UserPromptSubmit", "", m}
}

func (s *codexSession) turnEnded(reply string) hookEvent {
	s.rollout.message("assistant", "output_text", reply)
	s.rollout.add("event_msg", map[string]any{"type": "agent_message", "message": reply})
	m := s.turn("Stop")
	m["stop_hook_active"] = false
	m["last_assistant_message"] = reply
	return hookEvent{"Stop", "", m}
}

func (s *codexSession) limited(kind string) hookEvent {
	msg := codexLimitErrors[kind]
	s.rollout.add("event_msg", map[string]any{"type": "error", "message": msg})
	m := s.turn("PostModelRequest")
	delete(m, "permission_mode")
	m["thread_id"] = s.sessionID
	m["kind"] = "sampling"
	m["request_id"] = "req_" + newUUIDv7()
	m["attempt_number"] = 1
	m["status"] = "failed"
	m["error"] = msg
	m["response_id"] = nil
	m["token_usage"] = nil
	return hookEvent{"PostModelRequest", "", m}
}

func (s *codexSession) turnOver() { s.turnID = "" }

func (s *codexSession) interrupted() (hookEvent, bool) {
	if s.turnID == "" {
		return hookEvent{}, false
	}
	m := s.turn("Interrupt")
	s.turnID = ""
	return hookEvent{"Interrupt", "", m}, true
}

func (s *codexSession) exited() hookEvent {
	m := s.common("SessionEnd")
	m["reason"] = "other"
	return hookEvent{"SessionEnd", "", m}
}

// tool takes a script's tool to Codex's: it edits with apply_patch and reads
// through its shell tool, which its hooks call Bash.
func (s *codexSession) tool(name string) (string, map[string]any) {
	switch name {
	case "Bash":
		return name, s.bashInput("true", "")
	case "Read":
		return "Bash", s.bashInput("cat fakeagent.txt", "")
	case "Write":
		return "apply_patch", patchInput("*** Add File: fakeagent.txt\n+fake agent\n")
	case "Edit", "apply_patch":
		return "apply_patch", patchInput("*** Update File: fakeagent.txt\n@@\n-fake\n+fake agent\n")
	}
	return name, map[string]any{}
}

func patchInput(hunk string) map[string]any {
	return map[string]any{"input": "*** Begin Patch\n" + hunk + "*** End Patch\n"}
}

// bashInput has no description, since Codex sends the command alone.
func (s *codexSession) bashInput(command, _ string) map[string]any {
	return map[string]any{"command": command}
}

// newToolID is an ID in the form of Codex's call IDs.
func (s *codexSession) newToolID() string {
	var b [6]byte
	_, _ = rand.Read(b[:]) // crypto/rand.Read never fails
	return fmt.Sprintf("call_%x", b[:])
}

func (s *codexSession) toolStarted(tool string, input map[string]any, id string) hookEvent {
	args, err := json.Marshal(input)
	if err != nil {
		panic(err) // maps of strings always marshal
	}
	s.rollout.add("response_item", map[string]any{"type": "function_call", "name": tool, "arguments": string(args), "call_id": id})
	m := s.turn("PreToolUse")
	m["tool_name"] = tool
	m["tool_input"] = input
	m["tool_use_id"] = id
	m["workspace_roots"] = []string{s.cwd}
	return hookEvent{"PreToolUse", tool, m}
}

func (s *codexSession) toolEnded(tool string, input map[string]any, id, stdout, stderr string, _ time.Duration) hookEvent {
	output := stdout + stderr
	if tool == "apply_patch" {
		output = "Success. Updated the following files:\nM fakeagent.txt\n"
	}
	s.rollout.add("response_item", map[string]any{"type": "function_call_output", "call_id": id, "output": output})
	m := s.turn("PostToolUse")
	m["tool_name"] = tool
	m["tool_input"] = input
	m["tool_response"] = map[string]any{"output": output}
	m["tool_use_id"] = id
	return hookEvent{"PostToolUse", tool, m}
}

func (s *codexSession) permissionAsked(tool string, input map[string]any) hookEvent {
	m := s.turn("PermissionRequest")
	m["tool_name"] = tool
	m["tool_input"] = input
	return hookEvent{"PermissionRequest", tool, m}
}

func (s *codexSession) decision(results []hookResult) (behavior, message string) {
	return decide(results, codexAnswer)
}

// codexAnswer reads one hook's output in Codex's shape
// (permission-request.command.output). It is stricter than Claude Code's:
// the output must name its event, and one that sets a field Codex reserves
// (updatedInput, updatedPermissions, interrupt) is no answer, so it never
// approves, since Codex fails closed on those.
func codexAnswer(stdout []byte) (behavior, message string) {
	var o struct {
		HookSpecificOutput struct {
			HookEventName string `json:"hookEventName"`
			Decision      struct {
				Behavior           string `json:"behavior"`
				Message            string `json:"message"`
				UpdatedInput       any    `json:"updatedInput"`
				UpdatedPermissions any    `json:"updatedPermissions"`
				Interrupt          bool   `json:"interrupt"`
			} `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(stdout, &o) != nil || o.HookSpecificOutput.HookEventName != "PermissionRequest" {
		return "", ""
	}
	d := o.HookSpecificOutput.Decision
	if d.UpdatedInput != nil || d.UpdatedPermissions != nil || d.Interrupt {
		return "", ""
	}
	return d.Behavior, d.Message
}

// rollout is a session's transcript: a JSONL file with one item a line.
type rollout struct {
	path string
	out  *printer
}

// openRollout names and starts the session's transcript in dir, as
// <year>/<month>/<day>/rollout-<time>-<session id>.jsonl. A resumed session
// keeps the one it has.
func openRollout(dir, sessionID, cwd string, resume bool, out *printer) (*rollout, error) {
	if resume {
		files, err := filepath.Glob(filepath.Join(dir, "*", "*", "*", "rollout-*.jsonl"))
		if err != nil {
			return nil, err
		}
		for _, f := range files {
			if strings.HasSuffix(f, "-"+sessionID+".jsonl") {
				return &rollout{path: f, out: out}, nil
			}
		}
	}
	now := time.Now()
	r := &rollout{
		path: filepath.Join(dir, now.Format("2006"), now.Format("01"), now.Format("02"),
			"rollout-"+now.Format("2006-01-02T15-04-05")+"-"+sessionID+".jsonl"),
		out: out,
	}
	if err := os.MkdirAll(filepath.Dir(r.path), 0o755); err != nil {
		return nil, err
	}
	return r, r.write("session_meta", map[string]any{
		"id":             sessionID,
		"timestamp":      rolloutTime(now),
		"cwd":            cwd,
		"originator":     "codex_cli_rs",
		"cli_version":    codexVersion,
		"source":         "cli",
		"model_provider": "openai",
	})
}

func rolloutTime(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.000Z") }

func (r *rollout) write(kind string, payload map[string]any) error {
	b, err := json.Marshal(map[string]any{"timestamp": rolloutTime(time.Now()), "type": kind, "payload": payload})
	if err != nil {
		return err
	}
	f, err := os.OpenFile(r.path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, err = f.Write(append(b, '\n'))
	return errors.Join(err, f.Close())
}

// add writes an item, and prints a failure to the pane, where a test that
// misses the item will show it.
func (r *rollout) add(kind string, payload map[string]any) {
	if err := r.write(kind, payload); err != nil {
		r.out.line("transcript: %v", err)
	}
}

func (r *rollout) message(role, contentType, text string) {
	r.add("response_item", map[string]any{
		"type":    "message",
		"role":    role,
		"content": []any{map[string]any{"type": contentType, "text": text}},
	})
}

// newUUIDv7 is a version 7 UUID, as Codex's session and turn IDs are: the
// time in milliseconds, then random bits.
func newUUIDv7() string {
	var b [16]byte
	binary.BigEndian.PutUint64(b[:8], uint64(time.Now().UnixMilli())<<16)
	_, _ = rand.Read(b[6:]) // crypto/rand.Read never fails
	b[6] = b[6]&0x0f | 0x70
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16])
}
