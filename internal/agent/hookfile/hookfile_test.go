package hookfile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

const focusBin = "/opt/homebrew/bin/focus"

var spec = Spec{
	Agent:         "demo",
	Events:        []string{"PreToolUse", "Stop", "Ask"},
	MatcherEvents: map[string]bool{"PreToolUse": true},
	Timeouts:      map[string]int{"Ask": 3600, "Stop": 3},
}

func decode(t *testing.T, b []byte) map[string]any {
	t.Helper()
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var m map[string]any
	if err := dec.Decode(&m); err != nil {
		t.Fatalf("decode %s: %v", b, err)
	}
	return m
}

func TestSpecInstall(t *testing.T) {
	after, summary, err := spec.Install(nil, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	want := decode(t, []byte(`{"hooks":{
		"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo"}]}],
		"Stop":[{"hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo","timeout":3}]}],
		"Ask":[{"hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo","timeout":3600}]}]}}`))
	if got := decode(t, after); !reflect.DeepEqual(got, want) {
		t.Errorf("Install:\n%s", after)
	}
	for _, line := range []string{
		"  - PreToolUse: run '/opt/homebrew/bin/focus' hook demo\n",
		"  - Stop: run '/opt/homebrew/bin/focus' hook demo, with a timeout of 3 seconds\n",
		"  - Ask: run '/opt/homebrew/bin/focus' hook demo, with a timeout of 3600 seconds\n",
	} {
		if !strings.Contains(summary, line) {
			t.Errorf("summary lacks %q:\n%s", line, summary)
		}
	}
	// Only the events of the spec: Remove takes out every Focus entry for
	// this agent, and leaves {}.
	removed, _, err := spec.Remove(after, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(removed)) != "{}" {
		t.Errorf("Remove: %s", removed)
	}
}

func TestSpecInstallKeepsATimeoutFocusDoesntSet(t *testing.T) {
	// The developer gave Focus's PreToolUse entry a timeout of their own;
	// Focus sets none there, so it keeps it and changes nothing.
	before := []byte(`{"hooks":{
		"PreToolUse":[{"matcher":"*","hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo","timeout":5}]}],
		"Stop":[{"hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo","timeout":3}]}],
		"Ask":[{"hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook demo","timeout":3600}]}]}}`)
	after, summary, err := spec.Install(before, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) || !strings.Contains(summary, "already") {
		t.Errorf("Install changed the file:\n%s\n%s", after, summary)
	}
	// A timeout Focus does set is brought back to Focus's.
	stale := bytes.Replace(before, []byte(`"timeout":3600`), []byte(`"timeout":600`), 1)
	after, summary, err = spec.Install(stale, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(summary, "Ask: update Focus's hook") || !bytes.Contains(after, []byte(`"timeout": 3600`)) {
		t.Errorf("Install didn't update the stale timeout:\n%s\n%s", after, summary)
	}
}

func TestSpecIsFocusCommandNamesTheAgent(t *testing.T) {
	for cmd, want := range map[string]bool{
		`'/opt/homebrew/bin/focus' hook demo`:   true,
		`'/opt/homebrew/bin/focus' hook claude`: false,
		`'/opt/homebrew/bin/focus' hook`:        false,
	} {
		if got := spec.IsFocusCommand(cmd, focusBin); got != want {
			t.Errorf("IsFocusCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
}

func TestPatchFile(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "hooks.json")
	p := Patch(file, func(before []byte, f string) ([]byte, string, error) {
		return spec.Install(before, f, focusBin)
	})
	if p.Err != nil || p.Before != nil || !p.Changed() || p.File != file {
		t.Fatalf("Patch of a missing file = %+v", p)
	}
	if err := os.WriteFile(file, []byte(`{"description":"mine"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p = Patch(file, func(before []byte, f string) ([]byte, string, error) {
		return spec.Install(before, f, focusBin)
	})
	if p.Err != nil || string(p.Before) != `{"description":"mine"}` || decode(t, p.After)["description"] != "mine" {
		t.Errorf("Patch = %+v", p)
	}
	// A directory can't be read as the file.
	if p := Patch(dir, func([]byte, string) ([]byte, string, error) { return nil, "", nil }); p.Err == nil {
		t.Error("no error reading a directory")
	}
}

func TestShellQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"/a/b", "/My Apps/focus", `/it's/"here"/$HOME/\n`, "/a\tb"} {
		word, rest, ok := FirstWord(ShellQuote(s) + " hook claude")
		if !ok || word != s || rest != " hook claude" {
			t.Errorf("FirstWord(ShellQuote(%q)) = %q, %q, %v", s, word, rest, ok)
		}
	}
}

func TestSpecTimeout(t *testing.T) {
	for event, want := range map[string]time.Duration{"Ask": time.Hour, "Stop": 3 * time.Second, "PreToolUse": DefaultTimeout} {
		if got := spec.Timeout(event); got != want {
			t.Errorf("Timeout(%s) = %v, want %v", event, got, want)
		}
	}
}
