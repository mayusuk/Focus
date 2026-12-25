package claude

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/rules"
)

// hookCase is one case of testdata/hooks/manifest.json.
type hookCase struct {
	File   string `json:"file"`
	Source string `json:"source"`
	From   string `json:"from"`
	Event  string `json:"event"`
	Error  bool   `json:"error"`
	Want   *struct {
		Hook      string `json:"hook"`
		Kind      string `json:"kind"`
		Tool      string `json:"tool"`
		RequestID string `json:"request_id"`
		Limit     string `json:"limit"`
		Exit      string `json:"exit"`
		Message   string `json:"message"`
		// OtherChoices is a PermissionRequest's permission_suggestions.
		OtherChoices bool `json:"other_choices"`
	} `json:"want"`
}

var kindNames = map[string]rules.Kind{
	"":                  0,
	"TurnStarted":       rules.KindTurnStarted,
	"TurnContinued":     rules.KindTurnContinued,
	"ToolStarted":       rules.KindToolStarted,
	"ToolEnded":         rules.KindToolEnded,
	"PermissionRequest": rules.KindPermissionRequest,
	"TurnEnded":         rules.KindTurnEnded,
	"IdlePrompt":        rules.KindIdlePrompt,
	"LimitOrLogin":      rules.KindLimitOrLogin,
	"Exit":              rules.KindExit,
}

// TestParseHookContract runs every recorded payload through ParseHook
// (plan.md, Testing strategy, Contract; R8).
func TestParseHookContract(t *testing.T) {
	dir := filepath.Join("testdata", "hooks")
	b, err := os.ReadFile(filepath.Join(dir, "manifest.json"))
	if err != nil {
		t.Fatal(err)
	}
	var cases []hookCase
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatalf("manifest.json: %v", err)
	}

	// Every payload has a case, so every file says where it came from.
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		t.Fatal(err)
	}
	covered := map[string]bool{}
	for _, c := range cases {
		covered[c.File] = true
	}
	for _, f := range files {
		if name := filepath.Base(f); name != "manifest.json" && !covered[name] {
			t.Errorf("%s has no case in manifest.json", name)
		}
	}
	// Every event Focus installs a hook for has a payload that maps it.
	mapped := map[string]bool{}
	for _, c := range cases {
		if c.Want != nil && c.Want.Kind != "" {
			mapped[c.Want.Hook] = true
		}
	}
	for _, ev := range HookEvents {
		if !mapped[ev] {
			t.Errorf("no recorded %s payload maps onto a fact", ev)
		}
	}

	d := &Driver{}
	for _, c := range cases {
		t.Run(c.File+"/"+c.Event, func(t *testing.T) {
			if c.Source != "captured" && c.Source != "hand-built" {
				t.Fatalf("source is %q, want captured or hand-built", c.Source)
			}
			if c.From == "" {
				t.Error("the case doesn't say where the payload came from")
			}
			payload, err := os.ReadFile(filepath.Join(dir, c.File))
			if err != nil {
				t.Fatal(err)
			}
			e, err := d.ParseHook(c.Event, payload)
			if c.Error {
				if err == nil {
					t.Fatalf("ParseHook gave %+v, want an error", e)
				}
				return
			}
			if err != nil {
				t.Fatalf("ParseHook: %v", err)
			}
			w := c.Want
			kind, ok := kindNames[w.Kind]
			if !ok {
				t.Fatalf("manifest kind %q is unknown", w.Kind)
			}
			if e.Hook != w.Hook || e.Kind != kind || e.Tool != w.Tool || e.Message != w.Message {
				t.Errorf("got hook %q kind %d tool %q message %q, want %q %d %q %q",
					e.Hook, e.Kind, e.Tool, e.Message, w.Hook, kind, w.Tool, w.Message)
			}
			switch w.RequestID {
			case "generated":
				if !strings.HasPrefix(e.RequestID, "focus-") || len(e.RequestID) != len("focus-")+24 {
					t.Errorf("request ID %q, want a generated focus-<24 hex> ID", e.RequestID)
				}
			default:
				if e.RequestID != w.RequestID {
					t.Errorf("request ID %q, want %q", e.RequestID, w.RequestID)
				}
			}
			if e.OtherChoices != w.OtherChoices {
				t.Errorf("OtherChoices %v, want %v", e.OtherChoices, w.OtherChoices)
			}
			if kind == rules.KindLimitOrLogin && e.Limit.String() != w.Limit {
				t.Errorf("limit %q, want %q", e.Limit, w.Limit)
			}
			if w.Exit == "clean" && !e.Exit.Clean() {
				t.Errorf("exit %+v, want clean", e.Exit)
			}
			if kind != rules.KindExit && e.Exit.Kind != rules.NotExited {
				t.Errorf("exit %+v on a %s event", e.Exit, w.Hook)
			}
			if e.SessionID != "" {
				t.Errorf("SessionID %q, want it left for focus hook to fill", e.SessionID)
			}
			if e.AgentSessionID != "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10" {
				t.Errorf("AgentSessionID %q", e.AgentSessionID)
			}
			if e.Cwd != "/Users/dev/repo" || !strings.HasSuffix(e.TranscriptPath, ".jsonl") {
				t.Errorf("cwd %q, transcript %q", e.Cwd, e.TranscriptPath)
			}
			if !json.Valid(e.Raw) || !strings.Contains(string(e.Raw), `"hook_event_name"`) {
				t.Errorf("Raw doesn't keep the payload: %s", e.Raw)
			}
			if (kind == rules.KindToolStarted || kind == rules.KindPermissionRequest) && len(e.ToolInput) == 0 {
				t.Error("ToolInput is empty")
			}
		})
	}
}

func TestParseHookPermissionRequestIDsDiffer(t *testing.T) {
	payload, err := os.ReadFile(filepath.Join("testdata", "hooks", "permission-request-bash.json"))
	if err != nil {
		t.Fatal(err)
	}
	a, err := ParseHook("", payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseHook("", payload)
	if err != nil {
		t.Fatal(err)
	}
	if a.RequestID == b.RequestID {
		t.Errorf("two identical requests got one ID %q; parallel requests must stay apart", a.RequestID)
	}
}

func TestParseHookKeepsToolUseIDOnPermissionRequest(t *testing.T) {
	// Should Claude Code add tool_use_id to PermissionRequest, it names the
	// request.
	e, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{},"tool_use_id":"toolu_1"}`))
	if err != nil {
		t.Fatal(err)
	}
	if e.RequestID != "toolu_1" {
		t.Errorf("RequestID %q, want toolu_1", e.RequestID)
	}
}

func TestParseHookOtherChoices(t *testing.T) {
	for suggestions, want := range map[string]bool{
		``:                               false,
		`,"permission_suggestions":null`: false,
		`,"permission_suggestions":[ ]`:  false,
		`,"permission_suggestions":{}`:   false,
		`,"permission_suggestions":[{"type":"setMode","mode":"acceptEdits","destination":"session"}]`: true,
		// A shape Focus doesn't expect still offers something, and never
		// fails the payload.
		`,"permission_suggestions":"always"`: true,
	} {
		e, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"PermissionRequest","tool_name":"Bash","tool_input":{}`+suggestions+`}`))
		if err != nil {
			t.Errorf("%s: %v", suggestions, err)
			continue
		}
		if e.OtherChoices != want {
			t.Errorf("%s: OtherChoices = %v, want %v", suggestions, e.OtherChoices, want)
		}
	}
}

func TestParseHookErrors(t *testing.T) {
	for name, tc := range map[string]struct{ event, payload string }{
		"empty":               {"", ""},
		"blank":               {"", "  \n"},
		"no event anywhere":   {"", `{"session_id":"s"}`},
		"event names differ":  {"Stop", `{"session_id":"s","hook_event_name":"PreToolUse","tool_name":"Bash"}`},
		"null":                {"", "null"},
		"garbage after":       {"", `{"session_id":"s","hook_event_name":"Stop"}x`},
		"string session ID":   {"", `{"session_id":5,"hook_event_name":"Stop"}`},
		"known event by name": {"Stop", `{"hook_event_name":"Stop"}`},
	} {
		if e, err := ParseHook(tc.event, []byte(tc.payload)); err == nil {
			t.Errorf("%s: ParseHook gave %+v, want an error", name, e)
		}
	}
}

func TestParseHookEventFromCaller(t *testing.T) {
	// A payload without hook_event_name takes the caller's event name.
	e, err := ParseHook("Stop", []byte(`{"session_id":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if e.Hook != "Stop" || e.Kind != rules.KindTurnEnded {
		t.Errorf("got %q kind %d, want Stop, turn ended", e.Hook, e.Kind)
	}
}

func TestEventRules(t *testing.T) {
	at := time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
	e, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"StopFailure","error":"billing_error"}`))
	if err != nil {
		t.Fatal(err)
	}
	re, ok := e.Rules(at)
	if !ok || re.Kind != rules.KindLimitOrLogin || re.Limit != rules.Billing || !re.Time.Equal(at) {
		t.Errorf("Rules = %+v, %v", re, ok)
	}
	// The rules decide Blocked: limit or login from it.
	f := rules.FactsFrom([]rules.Event{re}, rules.Mark{}, at)
	if got := rules.Decide(f); got.String() != "Blocked: limit or login" {
		t.Errorf("Decide = %s", got)
	}

	raw, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"SubagentStart"}`))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Rules(at); ok {
		t.Error("an event the rules don't read gave a rules event")
	}
}
