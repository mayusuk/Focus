package agent

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/rules"
)

func scanAll(t *testing.T, content string, chunk int64) []string {
	t.Helper()
	var lines []string
	err := scanLinesBackward(strings.NewReader(content), int64(len(content)), chunk, func(l []byte) bool {
		lines = append(lines, string(l))
		return true
	})
	if err != nil {
		t.Fatal(err)
	}
	return lines
}

func TestScanLinesBackward(t *testing.T) {
	for name, tc := range map[string]struct {
		content string
		want    []string
	}{
		"empty":            {"", nil},
		"one, no newline":  {"abc", []string{"abc"}},
		"one, newline":     {"abc\n", []string{"abc"}},
		"several":          {"one\ntwo\nthree\n", []string{"three", "two", "one"}},
		"blank lines":      {"\n\none\n\n\ntwo\n\n", []string{"two", "one"}},
		"crlf":             {"one\r\ntwo\r\n", []string{"two", "one"}},
		"partial last":     {"one\ntwo\nthr", []string{"thr", "two", "one"}},
		"long lines":       {strings.Repeat("a", 50) + "\n" + strings.Repeat("b", 23) + "\nc", []string{"c", strings.Repeat("b", 23), strings.Repeat("a", 50)}},
		"newline at chunk": {"abcdefg\nhijklmn\n", []string{"hijklmn", "abcdefg"}},
	} {
		for _, chunk := range []int64{1, 2, 3, 7, 8, 64 << 10} {
			if got := scanAll(t, tc.content, chunk); !slices.Equal(got, tc.want) {
				t.Errorf("%s, chunk %d: got %q, want %q", name, chunk, got, tc.want)
			}
		}
	}
}

func TestScanLinesBackwardStops(t *testing.T) {
	content := "one\ntwo\nthree\n"
	var seen []string
	err := ScanLinesBackward(strings.NewReader(content), int64(len(content)), func(l []byte) bool {
		seen = append(seen, string(l))
		return string(l) != "two"
	})
	if err != nil || !slices.Equal(seen, []string{"three", "two"}) {
		t.Errorf("seen %q, err %v", seen, err)
	}
}

type failingReader struct{}

func (failingReader) ReadAt([]byte, int64) (int, error) { return 0, errors.New("disk on fire") }

func TestScanLinesBackwardReadError(t *testing.T) {
	err := ScanLinesBackward(failingReader{}, 10, func([]byte) bool { return true })
	if err == nil || !strings.Contains(err.Error(), "disk on fire") {
		t.Errorf("err = %v", err)
	}
}

func writeFile(t *testing.T, path string, b []byte, mode os.FileMode) {
	t.Helper()
	if err := os.WriteFile(path, b, mode); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsPatchWrite(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	writeFile(t, file, []byte(`{"a":1}`), 0o600)

	p := SettingsPatch{File: file, Before: []byte(`{"a":1}`), After: []byte(`{"a":1,"b":2}`)}
	if !p.Changed() {
		t.Fatal("Changed = false")
	}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	got, _ := os.ReadFile(file)
	if string(got) != `{"a":1,"b":2}` {
		t.Errorf("file = %s", got)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o600 {
		t.Errorf("mode = %v, want the file's own 0600", info.Mode().Perm())
	}
	// No temporary file is left behind.
	entries, _ := os.ReadDir(dir)
	if len(entries) != 1 {
		t.Errorf("directory holds %d entries, want 1", len(entries))
	}
}

func TestSettingsPatchWriteNewFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "new", ".claude", "settings.json")
	p := SettingsPatch{File: file, After: []byte("{}\n")}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(file); string(got) != "{}\n" {
		t.Errorf("file = %q", got)
	}
}

func TestSettingsPatchWriteRefusesAChangedFile(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	writeFile(t, file, []byte(`{"edited":true}`), 0o644)

	for name, p := range map[string]SettingsPatch{
		"edited since":  {File: file, Before: []byte(`{}`), After: []byte(`{"hooks":{}}`)},
		"created since": {File: file, Before: nil, After: []byte(`{"hooks":{}}`)},
	} {
		if err := p.Write(); !errors.Is(err, ErrSettingsChanged) {
			t.Errorf("%s: Write = %v, want ErrSettingsChanged", name, err)
		}
		if got, _ := os.ReadFile(file); string(got) != `{"edited":true}` {
			t.Errorf("%s: the file was overwritten: %s", name, got)
		}
	}

	gone := SettingsPatch{File: filepath.Join(t.TempDir(), "gone.json"), Before: []byte(`{}`), After: []byte(`{"a":1}`)}
	if err := gone.Write(); !errors.Is(err, ErrSettingsChanged) {
		t.Errorf("deleted since: Write = %v, want ErrSettingsChanged", err)
	}
}

func TestSettingsPatchNoChangeWritesNothing(t *testing.T) {
	file := filepath.Join(t.TempDir(), "settings.json")
	p := SettingsPatch{File: file, Before: nil, After: nil}
	if p.Changed() {
		t.Error("Changed = true")
	}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Errorf("a patch with no change made the file: %v", err)
	}
}

func TestSettingsPatchErr(t *testing.T) {
	bad := errors.New("not valid JSON")
	p := SettingsPatch{File: "x", Before: []byte("{"), After: []byte("{}"), Err: bad}
	if p.Changed() {
		t.Error("a patch with an error reports a change")
	}
	if err := p.Write(); !errors.Is(err, bad) {
		t.Errorf("Write = %v", err)
	}
}

func TestSettingsPatchBackup(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	writeFile(t, file, []byte(`{"a":1}`), 0o600)
	writeFile(t, file+BackupSuffix, []byte(`{"older":true}`), 0o600)

	p := SettingsPatch{File: file, Before: []byte(`{"a":1}`), After: []byte(`{"a":1,"b":2}`)}
	got, err := p.Backup()
	if err != nil {
		t.Fatal(err)
	}
	if got != file+".focus-backup" || p.BackupFile() != got {
		t.Errorf("Backup = %q, want %q", got, file+".focus-backup")
	}
	if b, _ := os.ReadFile(got); string(b) != `{"a":1}` {
		t.Errorf("backup = %s, want the file as read", b)
	}
	if info, err := os.Stat(got); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("backup mode = %v, %v; want the file's own 0600", info.Mode().Perm(), err)
	}
	// The settings file itself is untouched, and no temporary file is left.
	if b, _ := os.ReadFile(file); string(b) != `{"a":1}` {
		t.Errorf("file = %s", b)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 2 {
		t.Errorf("directory holds %d entries, want 2", len(entries))
	}
}

func TestSettingsPatchBackupNothingToSave(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "settings.json")
	for name, p := range map[string]SettingsPatch{
		"new file":  {File: file, After: []byte(`{}`)},
		"no change": {File: file, Before: []byte(`{}`), After: []byte(`{}`)},
	} {
		if got, err := p.Backup(); got != "" || err != nil {
			t.Errorf("%s: Backup = %q, %v; want nothing", name, got, err)
		}
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 0 {
		t.Errorf("Backup wrote %d files", len(entries))
	}
	bad := errors.New("not valid JSON")
	if _, err := (SettingsPatch{File: file, Before: []byte("{"), Err: bad}).Backup(); !errors.Is(err, bad) {
		t.Errorf("Backup = %v, want the patch's error", err)
	}
}

func TestEventRules(t *testing.T) {
	at := time.Unix(1_800_000_000, 0)
	e := Event{Kind: rules.KindPermissionRequest, Tool: "Bash", Raw: []byte(`{}`)}
	re, ok := e.Rules(at)
	want := rules.Event{Time: at, Kind: rules.KindPermissionRequest, Tool: "Bash"}
	if !ok || re != want {
		t.Errorf("Rules = %+v, %v; want %+v", re, ok, want)
	}
	if _, ok := (Event{Hook: "SubagentStart"}).Rules(at); ok {
		t.Error("an event with no kind gave a rules event")
	}
	if !bytes.Equal(e.Raw, []byte(`{}`)) {
		t.Error("Rules changed the event")
	}
}
