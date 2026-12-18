package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func readTestdata(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseRecordedPayloads(t *testing.T) {
	cases := []struct {
		file, agent, session, tool, summary string
	}{
		{"claude-permission-request.json", "claude", "abc123", "Bash", "Bash: rm -rf node_modules"},
		{"claude-permission-request-write.json", "claude", "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10", "Write", "Write: /Users/dev/repo/notes.txt"},
		{"codex-permission-request.json", "codex", "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33", "Bash", "Bash: git push origin HEAD"},
	}
	for _, c := range cases {
		t.Run(c.file, func(t *testing.T) {
			req, err := ParseRequest(c.agent, readTestdata(t, c.file))
			if err != nil {
				t.Fatalf("ParseRequest: %v", err)
			}
			if req.Agent != c.agent || req.SessionID != c.session || req.Tool != c.tool {
				t.Errorf("got agent=%q session=%q tool=%q, want %q %q %q", req.Agent, req.SessionID, req.Tool, c.agent, c.session, c.tool)
			}
			if req.Cwd != "/Users/dev/repo" {
				t.Errorf("cwd = %q", req.Cwd)
			}
			if got := req.Summary(); got != c.summary {
				t.Errorf("Summary() = %q, want %q", got, c.summary)
			}
		})
	}
}

func TestParseRejects(t *testing.T) {
	cases := map[string]struct {
		agent   string
		payload string
		want    string
	}{
		"truncated":     {"claude", string(readTestdata(t, "malformed-truncated.json")), "parse claude payload"},
		"wrong event":   {"codex", string(readTestdata(t, "malformed-wrong-event.json")), "want PermissionRequest"},
		"empty":         {"claude", "", "parse claude payload"},
		"not an object": {"claude", `["x"]`, "parse claude payload"},
		"no session":    {"claude", `{"hook_event_name":"PermissionRequest","tool_name":"Bash"}`, "session_id is missing"},
		"no tool":       {"codex", `{"hook_event_name":"PermissionRequest","session_id":"s"}`, "tool_name is missing"},
		"trailing data": {"claude", `{"hook_event_name":"PermissionRequest","session_id":"s","tool_name":"Bash"} {}`, "trailing data"},
		"unknown agent": {"gemini", `{}`, "unknown agent"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := ParseRequest(c.agent, []byte(c.payload))
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("err = %v, want it to contain %q", err, c.want)
			}
		})
	}
}

func TestSummary(t *testing.T) {
	long := strings.Repeat("a", 200)
	cases := map[string]struct {
		req  Request
		want string
	}{
		"argv command": {Request{Tool: "Bash", Input: json.RawMessage(`{"command":["git","status"]}`)}, "Bash: git status"},
		"multi-line":   {Request{Tool: "Bash", Input: json.RawMessage(`{"command":"echo a\n  echo b"}`)}, "Bash: echo a echo b"},
		"url":          {Request{Tool: "WebFetch", Input: json.RawMessage(`{"url":"https://example.com"}`)}, "WebFetch: https://example.com"},
		"other input":  {Request{Tool: "mcp__x__y", Input: json.RawMessage(`{ "a": 1 }`)}, `mcp__x__y: {"a":1}`},
		"no input":     {Request{Tool: "Task"}, "Task: "},
		"long":         {Request{Tool: "Bash", Input: json.RawMessage(`{"command":"` + long + `"}`)}, "Bash: " + strings.Repeat("a", 119) + "…"},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if got := c.req.Summary(); got != c.want {
				t.Errorf("Summary() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestPermissionAnswer(t *testing.T) {
	cases := []struct {
		agent string
		d     Decision
		note  string
		want  string
	}{
		{"claude", Allow, "", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`},
		{"claude", Allow, "ignored", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`},
		{"claude", Deny, "use the staging DB instead", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"use the staging DB instead"}}}`},
		{"claude", Deny, "", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"The developer denied this from Focus."}}}`},
		{"codex", Allow, "", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"allow"}}}`},
		{"codex", Deny, "don't push yet", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"don't push yet"}}}`},
		{"codex", Deny, "  ", `{"hookSpecificOutput":{"hookEventName":"PermissionRequest","decision":{"behavior":"deny","message":"The developer denied this from Focus."}}}`},
	}
	for _, c := range cases {
		t.Run(c.agent+"/"+string(c.d)+"/"+c.note, func(t *testing.T) {
			got, err := PermissionAnswer(c.agent, c.d, c.note)
			if err != nil {
				t.Fatal(err)
			}
			if string(got) != c.want {
				t.Errorf("got  %s\nwant %s", got, c.want)
			}
		})
	}
	if _, err := PermissionAnswer("claude", Release, ""); err == nil {
		t.Error("release: want an error, there is nothing to print")
	}
	if _, err := PermissionAnswer("gemini", Allow, ""); err == nil {
		t.Error("unknown agent: want an error")
	}
}

func TestParseDecision(t *testing.T) {
	for _, s := range []string{"allow", "deny", "release"} {
		if d, err := parseDecision(s); err != nil || string(d) != s {
			t.Errorf("parseDecision(%q) = %q, %v", s, d, err)
		}
	}
	for _, s := range []string{"", "Allow", "yes"} {
		if _, err := parseDecision(s); err == nil {
			t.Errorf("parseDecision(%q): want an error", s)
		}
	}
}
