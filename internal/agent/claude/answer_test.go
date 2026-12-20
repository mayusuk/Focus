package claude

import (
	"bytes"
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
