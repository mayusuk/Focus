package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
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
	} `json:"want"`
}

var kindNames = map[string]rules.Kind{
	"":                  0,
	"TurnStarted":       rules.KindTurnStarted,
	"ToolStarted":       rules.KindToolStarted,
	"ToolEnded":         rules.KindToolEnded,
	"PermissionRequest": rules.KindPermissionRequest,
	"TurnEnded":         rules.KindTurnEnded,
	"LimitOrLogin":      rules.KindLimitOrLogin,
	"Exit":              rules.KindExit,
}

// generatedID is the shape of a PermissionRequest's request ID.
var generatedID = regexp.MustCompile(`^codex-[0-9a-f]{12}-[0-9a-f]{12}$`)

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
				if !generatedID.MatchString(e.RequestID) {
					t.Errorf("request ID %q, want a generated codex-<12 hex>-<12 hex> ID", e.RequestID)
				}
			default:
				if e.RequestID != w.RequestID {
					t.Errorf("request ID %q, want %q", e.RequestID, w.RequestID)
				}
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
			if e.OtherChoices {
				t.Error("OtherChoices set: Codex's PermissionRequest offers no suggestions")
			}
			if e.SessionID != "" {
				t.Errorf("SessionID %q, want it left for focus hook to fill", e.SessionID)
			}
			if e.AgentSessionID != "019a7c3e-5b2d-7f10-8e4a-2d6c9b1f0a33" {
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

func readPayload(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "hooks", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseHookPermissionRequestIDs(t *testing.T) {
	payload := readPayload(t, "permission-request-bash.json")
	a, err := ParseHook("", payload)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ParseHook("", payload)
	if err != nil {
		t.Fatal(err)
	}
	// Two requests for the same call in one turn, such as a retry after a
	// deny, are held apart.
	if a.RequestID == b.RequestID {
		t.Errorf("two identical requests got one ID %q; the store holds each request under its own", a.RequestID)
	}
	// Both name the same turn and call, whatever the input's spacing.
	if a.RequestID[:len("codex-")+12] != b.RequestID[:len("codex-")+12] {
		t.Errorf("one call gave two call hashes: %q, %q", a.RequestID, b.RequestID)
	}
	spaced, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"PermissionRequest","turn_id":"019a7c3e-6a01-7c22-9b3e-5f1d2e8a4c77",
		"tool_name":"Bash","tool_input":{ "command" : "git push origin HEAD" }}`))
	if err != nil {
		t.Fatal(err)
	}
	if spaced.RequestID[:18] != a.RequestID[:18] {
		t.Errorf("the input's spacing changed the call hash: %q, %q", spaced.RequestID, a.RequestID)
	}
	// Another call, or the same call in another turn, hashes differently.
	for name, p := range map[string]string{
		"another command": `{"session_id":"s","hook_event_name":"PermissionRequest","turn_id":"019a7c3e-6a01-7c22-9b3e-5f1d2e8a4c77","tool_name":"Bash","tool_input":{"command":"git push --force"}}`,
		"another turn":    `{"session_id":"s","hook_event_name":"PermissionRequest","turn_id":"t2","tool_name":"Bash","tool_input":{"command":"git push origin HEAD"}}`,
	} {
		e, err := ParseHook("", []byte(p))
		if err != nil {
			t.Fatal(err)
		}
		if e.RequestID[:18] == a.RequestID[:18] {
			t.Errorf("%s: the call hash is the same: %q, %q", name, e.RequestID, a.RequestID)
		}
	}
}

func TestParseHookNullTranscriptPath(t *testing.T) {
	// Codex sends transcript_path null when it keeps no rollout file.
	e, err := ParseHook("", []byte(`{"session_id":"s","hook_event_name":"Stop","cwd":"/r","transcript_path":null,"turn_id":"t","last_assistant_message":"Done."}`))
	if err != nil {
		t.Fatal(err)
	}
	if e.TranscriptPath != "" || e.Kind != rules.KindTurnEnded || e.Message != "Done." {
		t.Errorf("ParseHook = %+v", e)
	}
}

func TestParseHookModelRequestErrors(t *testing.T) {
	for msg, want := range map[string]struct {
		limit rules.LimitKind
		ok    bool
	}{
		// Codex's own messages (codex-rs/protocol/src/error.rs and
		// codex-rs/login/src/auth/manager.rs).
		"You’ve hit your usage limit. Upgrade to Plus to continue using Codex (https://chatgpt.com/explore/plus), or try again later.":                       {rules.UsageLimit, true},
		"You've hit your usage limit for gpt-6.3-astra. Switch to another model now, or try again later.":                                                    {rules.UsageLimit, true},
		"Your workspace is out of credits. Add credits to continue.":                                                                                         {rules.Billing, true},
		"You hit your spend cap set by the owner of your workspace. Ask an owner to increase your spend cap to continue.":                                    {rules.Billing, true},
		"Quota exceeded. Check your plan and billing details.":                                                                                               {rules.Billing, true},
		"Your API key has reached its spend limit.":                                                                                                          {rules.Billing, true},
		"To use Codex with your ChatGPT plan, upgrade to Plus: https://chatgpt.com/explore/plus.":                                                            {rules.Billing, true},
		"Your access token could not be refreshed. Please log out and sign in again.":                                                                        {rules.LoginExpired, true},
		"Your access token could not be refreshed because you have since logged out or signed in to another account. Please sign in again.":                  {rules.LoginExpired, true},
		"unexpected status 401 Unauthorized: Missing bearer or basic authentication in header":                                                               {rules.LoginExpired, true},
		"unexpected status 401 Unauthorized: Incorrect API key provided: sk-abc. You can find your API key at https://platform.openai.com/account/api-keys.": {rules.LoginExpired, true},
		// A 401 Codex retries, with another token refresh, so the login may
		// be fine.
		"unexpected status 401 Unauthorized: Unknown error, url: https://chatgpt.com/backend-api/codex/responses":   {},
		"unexpected status 401 Unauthorized: Credential expired, request id: req-1, auth error code: token_expired": {},
		// Errors Codex retries, or that need no developer action outside it.
		"rate limit exceeded: Rate limit reached":                                                                           {},
		"stream disconnected before completion: connection reset":                                                           {},
		"Selected model is at capacity. Please try a different model.":                                                      {},
		"We’re currently experiencing high demand, which may cause temporary errors.":                                       {},
		"Codex ran out of room in the model's context window. Start a new thread or clear earlier history before retrying.": {},
	} {
		raw, _ := json.Marshal(map[string]any{"session_id": "s", "hook_event_name": "PostModelRequest", "status": "failed", "error": msg})
		e, err := ParseHook("", raw)
		if err != nil {
			t.Fatalf("%s: %v", msg, err)
		}
		gotOK := e.Kind == rules.KindLimitOrLogin
		if gotOK != want.ok || (want.ok && e.Limit != want.limit) || e.Message != msg {
			t.Errorf("%q: kind %d limit %v message %q, want limit or login %v (%v)", msg, e.Kind, e.Limit, e.Message, want.ok, want.limit)
		}
	}
	// Only a failed request is a limit, whatever its error says.
	for _, status := range []string{"completed", "cancelled", ""} {
		raw, _ := json.Marshal(map[string]any{"session_id": "s", "hook_event_name": "PostModelRequest", "status": status, "error": "You’ve hit your usage limit."})
		e, err := ParseHook("", raw)
		if err != nil || e.Kind != 0 {
			t.Errorf("status %q: %+v, %v; want a raw event", status, e, err)
		}
	}
}

// A turn goes on after a 401 that a retry got past: the session is Working,
// then Ready for review, never Blocked on its login.
func TestRecovered401IsNotBlocked(t *testing.T) {
	at := time.Date(2026, 12, 22, 10, 0, 0, 0, time.UTC)
	var events []rules.Event
	for i, raw := range [][]byte{
		readPayload(t, "user-prompt-submit.json"),
		readPayload(t, "post-model-request-unauthorized.json"),
		readPayload(t, "pre-tool-use.json"),
		readPayload(t, "stop.json"),
	} {
		e, err := ParseHook("", raw)
		if err != nil {
			t.Fatal(err)
		}
		if re, ok := e.Rules(at.Add(time.Duration(i) * time.Second)); ok {
			events = append(events, re)
		}
	}
	if len(events) != 3 {
		t.Fatalf("%d rules events, want 3: the 401 is a raw event", len(events))
	}
	for n, want := range map[int]string{1: "Working", 2: "Working", 3: "Ready for review"} {
		f := rules.FactsFrom(events[:n], rules.Mark{}, at.Add(time.Minute))
		f.FinishSignal = n == 3 // the PR the turn opened
		if got := rules.Decide(f); got.String() != want {
			t.Errorf("after %d events: %s, want %s", n, got, want)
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
		"number session ID":   {"", `{"session_id":5,"hook_event_name":"Stop"}`},
		"known event by name": {"Interrupt", `{"hook_event_name":"Interrupt"}`},
		"error not a string":  {"", `{"session_id":"s","hook_event_name":"PostModelRequest","status":"failed","error":{"code":401}}`},
	} {
		if e, err := ParseHook(tc.event, []byte(tc.payload)); err == nil {
			t.Errorf("%s: ParseHook gave %+v, want an error", name, e)
		}
	}
}

func TestParseHookEventFromCaller(t *testing.T) {
	// A payload without hook_event_name takes the caller's event name.
	e, err := ParseHook("Interrupt", []byte(`{"session_id":"s"}`))
	if err != nil {
		t.Fatal(err)
	}
	if e.Hook != "Interrupt" || e.Kind != rules.KindTurnEnded {
		t.Errorf("got %q kind %d, want Interrupt, turn ended", e.Hook, e.Kind)
	}
}

func TestEventRules(t *testing.T) {
	at := time.Date(2026, 12, 21, 10, 0, 0, 0, time.UTC)
	e, err := ParseHook("", readPayload(t, "post-model-request-login-expired.json"))
	if err != nil {
		t.Fatal(err)
	}
	re, ok := e.Rules(at)
	if !ok || re.Kind != rules.KindLimitOrLogin || re.Limit != rules.LoginExpired || !re.Time.Equal(at) {
		t.Errorf("Rules = %+v, %v", re, ok)
	}
	// The rules decide Blocked: limit or login from it.
	f := rules.FactsFrom([]rules.Event{re}, rules.Mark{}, at)
	if got := rules.Decide(f); got.String() != "Blocked: limit or login" {
		t.Errorf("Decide = %s", got)
	}

	raw, err := ParseHook("", readPayload(t, "post-model-request-completed.json"))
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := raw.Rules(at); ok {
		t.Error("an event the rules don't read gave a rules event")
	}
}
