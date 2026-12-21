package agent

import (
	"bytes"
	"errors"
	"io/fs"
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

// symlink makes link point at dest, as a dotfiles manager does.
func symlink(t *testing.T, dest, link string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(link), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(dest, link); err != nil {
		t.Fatal(err)
	}
}

// assertLink fails unless link is still a symbolic link to dest.
func assertLink(t *testing.T, link, dest string) {
	t.Helper()
	info, err := os.Lstat(link)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("%s is no longer a symbolic link (mode %v)", link, info.Mode())
	}
	if got, err := os.Readlink(link); err != nil || got != dest {
		t.Errorf("%s links to %q, %v; want %q", link, got, err, dest)
	}
}

// assertEntries fails unless dir holds exactly the named entries, so no
// temporary file is left behind.
func assertEntries(t *testing.T, dir string, want ...string) {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, e := range entries {
		got = append(got, e.Name())
	}
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("%s holds %q, want %q", dir, got, want)
	}
}

// A settings file that a dotfiles manager links to its repository keeps its
// link: Write replaces the file the link points to (F1 on change 73).
func TestSettingsPatchWriteThroughSymlink(t *testing.T) {
	home := t.TempDir()
	dotfiles := filepath.Join(home, "dotfiles", "claude")
	if err := os.MkdirAll(dotfiles, 0o700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(dotfiles, "settings.json")
	writeFile(t, real, []byte(`{"a":1}`), 0o640)

	for name, dest := range map[string]string{
		"absolute link": real,
		"relative link": filepath.Join("..", "dotfiles", "claude", "settings.json"),
	} {
		t.Run(name, func(t *testing.T) {
			writeFile(t, real, []byte(`{"a":1}`), 0o640)
			claudeDir := filepath.Join(home, name, ".claude")
			file := filepath.Join(claudeDir, "settings.json")
			// The relative link is written from home/<name>/.claude.
			if !filepath.IsAbs(dest) {
				dest = filepath.Join("..", dest)
			}
			symlink(t, dest, file)

			p := SettingsPatch{File: file, Before: []byte(`{"a":1}`), After: []byte(`{"a":1,"b":2}`)}
			backup, err := p.Backup()
			if err != nil {
				t.Fatal(err)
			}
			if err := p.Write(); err != nil {
				t.Fatal(err)
			}

			assertLink(t, file, dest)
			if got, _ := os.ReadFile(real); string(got) != `{"a":1,"b":2}` {
				t.Errorf("the linked file = %s, want the change", got)
			}
			if got, _ := os.ReadFile(file); string(got) != `{"a":1,"b":2}` {
				t.Errorf("read through the link = %s, want the change", got)
			}
			if info, err := os.Stat(real); err != nil || info.Mode().Perm() != 0o640 {
				t.Errorf("the linked file's mode = %v, %v; want its own 0640", info.Mode().Perm(), err)
			}
			// The backup is a plain file beside the link, holding the file as
			// it was, and the dotfiles directory gets nothing but its file.
			if backup != file+BackupSuffix {
				t.Errorf("Backup = %q, want %q", backup, file+BackupSuffix)
			}
			if info, err := os.Lstat(backup); err != nil || !info.Mode().IsRegular() {
				t.Errorf("backup is not a plain file: %v, %v", info, err)
			}
			if b, _ := os.ReadFile(backup); string(b) != `{"a":1}` {
				t.Errorf("backup = %s, want the file as read", b)
			}
			assertEntries(t, claudeDir, "settings.json", "settings.json"+BackupSuffix)
			assertEntries(t, dotfiles, "settings.json")
		})
	}
}

// A link to a link is followed to the end, and a dangling link (its file
// not made yet) gets its file made where it points.
func TestSettingsPatchWriteThroughLinkChains(t *testing.T) {
	dir := t.TempDir()
	real := filepath.Join(dir, "store", "settings.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, real, []byte(`{}`), 0o600)
	middle := filepath.Join(dir, "middle.json")
	symlink(t, filepath.Join("store", "settings.json"), middle)
	file := filepath.Join(dir, ".claude", "settings.json")
	symlink(t, middle, file)

	p := SettingsPatch{File: file, Before: []byte(`{}`), After: []byte(`{"hooks":{}}`)}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	assertLink(t, file, middle)
	assertLink(t, middle, filepath.Join("store", "settings.json"))
	if got, _ := os.ReadFile(real); string(got) != `{"hooks":{}}` {
		t.Errorf("the file at the end of the links = %s", got)
	}

	dangling := filepath.Join(dir, "dangling", "settings.json")
	missing := filepath.Join(dir, "not-yet", "settings.json")
	symlink(t, missing, dangling)
	p = SettingsPatch{File: dangling, After: []byte("{}\n")}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	assertLink(t, dangling, missing)
	if got, _ := os.ReadFile(missing); string(got) != "{}\n" {
		t.Errorf("the dangling link's file = %q", got)
	}
}

// A relative link's ".." is read from the folder the kernel reaches, which
// is where a linked folder above the link points, as with GNU Stow folding
// ~/.claude into a dotfiles repository. Its file is written there, and
// nothing is made beside the linked folder.
func TestSettingsPatchWriteRelativeLinkUnderALinkedFolder(t *testing.T) {
	home := t.TempDir()
	shared := filepath.Join(home, "dotfiles", "shared", "settings.json")
	if err := os.MkdirAll(filepath.Join(home, "dotfiles", "claude"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Dir(shared), 0o700); err != nil {
		t.Fatal(err)
	}
	writeFile(t, shared, []byte(`{}`), 0o600)
	symlink(t, filepath.Join("dotfiles", "claude"), filepath.Join(home, ".claude"))
	symlink(t, filepath.Join("..", "shared", "settings.json"), filepath.Join(home, "dotfiles", "claude", "settings.json"))
	file := filepath.Join(home, ".claude", "settings.json")

	p := SettingsPatch{File: file, Before: []byte(`{}`), After: []byte(`{"hooks":{}}`)}
	if err := p.Write(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(shared); string(got) != `{"hooks":{}}` {
		t.Errorf("the dotfiles file = %s, want the patch written there", got)
	}
	if got, _ := os.ReadFile(file); string(got) != `{"hooks":{}}` {
		t.Errorf("read through the links = %s, want the patch", got)
	}
	if _, err := os.Lstat(filepath.Join(home, "shared")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("a stray folder was made beside the linked folder (%v)", err)
	}
	assertLink(t, filepath.Join(home, ".claude"), filepath.Join("dotfiles", "claude"))
}

// A link Focus can't write through, as into a read-only Nix store, is left
// as it is, and the error names the link and its file.
func TestSettingsPatchWriteReadOnlyLinkTarget(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root writes into read-only directories")
	}
	dir := t.TempDir()
	store := filepath.Join(dir, "nix", "store")
	if err := os.MkdirAll(store, 0o700); err != nil {
		t.Fatal(err)
	}
	real := filepath.Join(store, "settings.json")
	writeFile(t, real, []byte(`{}`), 0o444)
	if err := os.Chmod(store, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(store, 0o700) })
	claudeDir := filepath.Join(dir, ".claude")
	file := filepath.Join(claudeDir, "settings.json")
	symlink(t, real, file)

	p := SettingsPatch{File: file, Before: []byte(`{}`), After: []byte(`{"hooks":{}}`)}
	err := p.Write()
	if err == nil {
		t.Fatal("Write through a link into a read-only directory succeeded")
	}
	if !errors.Is(err, os.ErrPermission) {
		t.Errorf("Write = %v, want the permission error kept", err)
	}
	for _, want := range []string{file, real, "is a link to", "left both as they are"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q doesn't say %q", err, want)
		}
	}
	assertLink(t, file, real)
	if got, _ := os.ReadFile(real); string(got) != `{}` {
		t.Errorf("the linked file = %s", got)
	}
	assertEntries(t, claudeDir, "settings.json")
	assertEntries(t, store, "settings.json")
}

func TestSettingsPatchWriteLinkLoop(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	symlink(t, b, a)
	symlink(t, a, b)
	if _, err := linkTarget(a); err == nil || !strings.Contains(err.Error(), "too many levels of symbolic links") {
		t.Errorf("linkTarget = %v, want a loop error", err)
	}
	// Write reads the file first, so a loop fails there and writes nothing.
	p := SettingsPatch{File: a, After: []byte(`{}`)}
	if err := p.Write(); err == nil {
		t.Error("Write through a loop of links succeeded")
	}
	assertLink(t, a, b)
	assertLink(t, b, a)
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
