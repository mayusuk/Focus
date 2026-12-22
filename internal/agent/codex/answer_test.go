package codex

import (
	"bytes"
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"testing"
)

var update = flag.Bool("update", false, "rewrite the golden files in testdata")

// golden compares got with testdata/<name>, or rewrites it with -update.
func golden(t *testing.T, name string, got []byte) {
	t.Helper()
	path := filepath.Join("testdata", name)
	if *update {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("%v (run go test with -update to write it)", err)
	}
	if !bytes.Equal(got, want) {
		t.Errorf("%s differs:\ngot:\n%s\nwant:\n%s", name, got, want)
	}
}

func TestPermissionAnswer(t *testing.T) {
	d := &Driver{}
	for _, tc := range []struct {
		name  string
		allow bool
		note  string
	}{
		{"allow", true, ""},
		{"allow-ignores-note", true, "fine by me"},
		{"deny-with-note", false, "Use the test database, not production."},
		{"deny-without-note", false, ""},
		{"deny-blank-note", false, "  \n "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			golden(t, filepath.Join("answers", tc.name+".json"), d.PermissionAnswer(tc.allow, tc.note))
		})
	}
}

// TestPermissionAnswerFitsCodexSchema checks each answer against what
// Codex's permission-request.command.output schema allows: only the keys it
// names, behavior allow or deny, and none of the reserved fields Codex
// fails closed on.
func TestPermissionAnswerFitsCodexSchema(t *testing.T) {
	d := &Driver{}
	for _, b := range [][]byte{d.PermissionAnswer(true, ""), d.PermissionAnswer(false, "no")} {
		var out map[string]map[string]any
		if err := json.Unmarshal(b, &out); err != nil {
			t.Fatal(err)
		}
		if len(out) != 1 || out["hookSpecificOutput"] == nil {
			t.Fatalf("top-level keys: %s", b)
		}
		hso := out["hookSpecificOutput"]
		if len(hso) != 2 || hso["hookEventName"] != "PermissionRequest" {
			t.Errorf("hookSpecificOutput: %s", b)
		}
		dec, _ := hso["decision"].(map[string]any)
		for k := range dec {
			if k != "behavior" && k != "message" {
				t.Errorf("decision has %q, which Codex reserves or doesn't know: %s", k, b)
			}
		}
		if dec["behavior"] != "allow" && dec["behavior"] != "deny" {
			t.Errorf("behavior %v: %s", dec["behavior"], b)
		}
	}
}
