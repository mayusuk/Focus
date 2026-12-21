package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/mayusuk/focus/internal/agent"
)

const focusBin = "/opt/homebrew/bin/focus"

// testDriver is a driver whose settings file is in a temporary directory,
// holding before when it is not nil.
func testDriver(t *testing.T, before []byte) *Driver {
	t.Helper()
	file := filepath.Join(t.TempDir(), ".claude", "settings.json")
	if before != nil {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, before, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &Driver{SettingsFile: file, FocusBin: focusBin}
}

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "settings", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// apply works out and writes a patch, and returns the file afterwards.
func apply(t *testing.T, p agent.SettingsPatch) []byte {
	t.Helper()
	if p.Err != nil {
		t.Fatalf("patch: %v", p.Err)
	}
	if err := p.Write(); err != nil {
		t.Fatalf("Write: %v", err)
	}
	b, err := os.ReadFile(p.File)
	if err != nil {
		t.Fatal(err)
	}
	return b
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

// focusEntries counts, per event, the hook handlers whose command is
// Focus's.
func focusEntries(t *testing.T, settings map[string]any) map[string]int {
	t.Helper()
	n := map[string]int{}
	hooks, _ := settings["hooks"].(map[string]any)
	for ev, groups := range hooks {
		for _, g := range groups.([]any) {
			for _, h := range handlers(g) {
				if isFocusCommand(h["command"], focusBin) {
					n[ev]++
				}
			}
		}
	}
	return n
}

func TestHookCommand(t *testing.T) {
	if got, want := HookCommand(focusBin), `'/opt/homebrew/bin/focus' hook claude`; got != want {
		t.Errorf("HookCommand = %q, want %q", got, want)
	}
	if got, want := HookCommand("/Users/o'neil/My Apps/focus"), `'/Users/o'\''neil/My Apps/focus' hook claude`; got != want {
		t.Errorf("HookCommand = %q, want %q", got, want)
	}
}

func TestHookPatchIntoMissingFile(t *testing.T) {
	d := testDriver(t, nil)
	p := d.HookPatch(focusBin)
	if p.Before != nil || !p.Changed() {
		t.Fatalf("patch: before %q, changed %v", p.Before, p.Changed())
	}
	golden(t, filepath.Join("settings", "installed-into-empty.json"), p.After)
	for _, ev := range HookEvents {
		if !strings.Contains(p.Summary, "  - "+ev+": run '/opt/homebrew/bin/focus' hook claude") {
			t.Errorf("summary doesn't name %s:\n%s", ev, p.Summary)
		}
	}
	if !strings.Contains(p.Summary, "PermissionRequest: run '/opt/homebrew/bin/focus' hook claude, with a timeout of 3600 seconds") {
		t.Errorf("summary doesn't give the PermissionRequest timeout:\n%s", p.Summary)
	}
	if got := apply(t, p); !bytes.Equal(got, p.After) {
		t.Errorf("file after Write differs from After")
	}
	// The settings directory and file were made.
	if _, err := os.Stat(d.SettingsFile); err != nil {
		t.Fatal(err)
	}
}

func TestHookPatchIntoEmptyFile(t *testing.T) {
	d := testDriver(t, []byte("\n"))
	p := d.HookPatch(focusBin)
	golden(t, filepath.Join("settings", "installed-into-empty.json"), p.After)
	if !strings.Contains(p.Summary, "holds only Focus's hooks") {
		t.Errorf("summary:\n%s", p.Summary)
	}
}

func TestHookPatchBesideUserHooks(t *testing.T) {
	before := readFixture(t, "user.json")
	d := testDriver(t, before)
	p := d.HookPatch(focusBin)
	after := apply(t, p)

	b, a := decode(t, before), decode(t, after)
	// Every event has exactly one Focus entry.
	got := focusEntries(t, a)
	for _, ev := range HookEvents {
		if got[ev] != 1 {
			t.Errorf("%s has %d Focus entries, want 1", ev, got[ev])
		}
	}
	// The user's own hooks are still there, first and unchanged.
	ah, bh := a["hooks"].(map[string]any), b["hooks"].(map[string]any)
	for ev, groups := range bh {
		ag := ah[ev].([]any)
		for i, g := range groups.([]any) {
			if !reflect.DeepEqual(ag[i], g) {
				t.Errorf("%s group %d changed: %v, was %v", ev, i, ag[i], g)
			}
		}
	}
	if n := len(ah["PreToolUse"].([]any)); n != 2 {
		t.Errorf("PreToolUse has %d groups, want the user's and Focus's", n)
	}
	// Everything else keeps its value, numbers exactly.
	delete(a, "hooks")
	delete(b, "hooks")
	if !reflect.DeepEqual(a, b) {
		t.Errorf("other settings changed:\n%v\nwas\n%v", a, b)
	}
	for _, s := range []string{`12345678901234567890`, `1.50`, `"héllo <world> & \"friends\""`} {
		if !bytes.Contains(after, []byte(s)) {
			t.Errorf("after lost %s:\n%s", s, after)
		}
	}
	if !strings.Contains(p.Summary, "Keys may be reordered") {
		t.Errorf("the summary doesn't say keys may be reordered:\n%s", p.Summary)
	}
}

func TestHookPatchTwiceChangesNothing(t *testing.T) {
	d := testDriver(t, readFixture(t, "user.json"))
	once := apply(t, d.HookPatch(focusBin))

	p := d.HookPatch(focusBin)
	if p.Changed() || !bytes.Equal(p.After, once) {
		t.Errorf("the second patch changes the file:\n%s", p.After)
	}
	if !strings.Contains(p.Summary, "already") {
		t.Errorf("summary: %s", p.Summary)
	}
	if got := apply(t, p); !bytes.Equal(got, once) {
		t.Error("writing the second patch changed the file")
	}
}

func TestRemoveHooksLeavesTheUsers(t *testing.T) {
	before := readFixture(t, "user.json")
	d := testDriver(t, before)
	apply(t, d.HookPatch(focusBin))

	p := d.RemoveHooksPatch(focusBin)
	for _, ev := range HookEvents {
		if !strings.Contains(p.Summary, "  - "+ev+": remove Focus's hook") {
			t.Errorf("summary doesn't name %s:\n%s", ev, p.Summary)
		}
	}
	after := apply(t, p)
	if n := focusEntries(t, decode(t, after)); len(n) != 0 {
		t.Errorf("Focus entries left: %v", n)
	}
	// Back to the user's settings, values and all.
	if !reflect.DeepEqual(decode(t, after), decode(t, before)) {
		t.Errorf("after removal:\n%s\nwant the same settings as:\n%s", after, before)
	}

	// Removing again changes nothing.
	if p := d.RemoveHooksPatch(focusBin); p.Changed() || !strings.Contains(p.Summary, "none of Focus's hooks") {
		t.Errorf("second removal: changed %v, summary %q", p.Changed(), p.Summary)
	}
}

// A settings file kept in a dotfiles repository and linked into ~/.claude
// stays a link through install and remove; the repository's file takes the
// change (F1 on change 73).
func TestHooksThroughASymlinkedSettingsFile(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "dotfiles", "claude", "settings.json")
	before := readFixture(t, "user.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, before, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".claude", "settings.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join("..", "dotfiles", "claude", "settings.json")
	if err := os.Symlink(link, file); err != nil {
		t.Fatal(err)
	}
	d := &Driver{SettingsFile: file, FocusBin: focusBin}

	isLink := func(step string) {
		t.Helper()
		info, err := os.Lstat(file)
		if err != nil {
			t.Fatal(err)
		}
		if info.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("after %s, %s is no longer a link (mode %v)", step, file, info.Mode())
		}
		if got, _ := os.Readlink(file); got != link {
			t.Errorf("after %s, the link points to %q, want %q", step, got, link)
		}
	}

	apply(t, d.HookPatch(focusBin))
	isLink("install")
	installed, err := os.ReadFile(real)
	if err != nil {
		t.Fatal(err)
	}
	if n := focusEntries(t, decode(t, installed)); len(n) != len(HookEvents) {
		t.Errorf("the dotfiles file has Focus entries for %v, want all of %v", n, HookEvents)
	}

	apply(t, d.RemoveHooksPatch(focusBin))
	isLink("remove")
	removed, err := os.ReadFile(real)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(decode(t, removed), decode(t, before)) {
		t.Errorf("the dotfiles file after removal:\n%s\nwant the user's settings:\n%s", removed, before)
	}
}

func TestRemoveHooksFromFocusOnlyFile(t *testing.T) {
	d := testDriver(t, nil)
	apply(t, d.HookPatch(focusBin))
	after := apply(t, d.RemoveHooksPatch(focusBin))
	if got := strings.TrimSpace(string(after)); got != "{}" {
		t.Errorf("after removal: %s, want {}", after)
	}
}

func TestRemoveHooksKeepsUserHandlerInFocusGroup(t *testing.T) {
	// The developer added their own handler to the group Focus made.
	before := []byte(`{"hooks":{"Stop":[{"hooks":[
		{"type":"command","command":"'/opt/homebrew/bin/focus' hook claude"},
		{"type":"command","command":"say done"}]}]}}`)
	after, _, err := RemoveHooks(before, "settings.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	want := decode(t, []byte(`{"hooks":{"Stop":[{"hooks":[{"type":"command","command":"say done"}]}]}}`))
	if got := decode(t, after); !reflect.DeepEqual(got, want) {
		t.Errorf("after removal: %s", after)
	}
}

func TestRemoveHooksOnlyFocusCommands(t *testing.T) {
	before := []byte(`{"hooks":{"Stop":[{"hooks":[
		{"type":"command","command":"/usr/local/bin/focus hook codex"},
		{"type":"command","command":"/usr/local/bin/focused hook claude"},
		{"type":"command","command":"/usr/local/bin/focus hook claude --verbose"},
		{"type":"prompt","prompt":"focus hook claude"}]}]}}`)
	after, summary, err := RemoveHooks(before, "settings.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Errorf("removal touched hooks that aren't Focus's:\n%s\n%s", after, summary)
	}
}

func TestHookPatchUpdatesAStaleFocusEntry(t *testing.T) {
	// A focus that moved, and a PermissionRequest hook from before the
	// timeout was added.
	before := []byte(`{"hooks":{
		"Stop":[{"hooks":[{"type":"command","command":"\"/usr/local/bin/focus\" hook claude"}]}],
		"PermissionRequest":[{"matcher":"*","hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook claude"}]}]}}`)
	after, summary, err := InstallHooks(before, "settings.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	a := decode(t, after)
	for ev, n := range focusEntries(t, a) {
		if n != 1 {
			t.Errorf("%s has %d Focus entries, want 1", ev, n)
		}
	}
	hooks := a["hooks"].(map[string]any)
	stop := handlers(hooks["Stop"].([]any)[0])[0]
	if stop["command"] != HookCommand(focusBin) {
		t.Errorf("Stop command %q, want it moved to %q", stop["command"], HookCommand(focusBin))
	}
	perm := handlers(hooks["PermissionRequest"].([]any)[0])[0]
	if perm["timeout"] != json.Number("3600") {
		t.Errorf("PermissionRequest timeout %v, want 3600", perm["timeout"])
	}
	for _, s := range []string{"Stop: update Focus's hook", "PermissionRequest: update Focus's hook"} {
		if !strings.Contains(summary, s) {
			t.Errorf("summary lacks %q:\n%s", s, summary)
		}
	}
	// And then it is up to date.
	if again, _, _ := InstallHooks(after, "settings.json", focusBin); !bytes.Equal(again, after) {
		t.Error("a second install changed the updated file")
	}
}

func TestHookPatchErrors(t *testing.T) {
	for name, before := range map[string]string{
		"not JSON":             `{"hooks": `,
		"not an object":        `["hooks"]`,
		"two values":           `{} {}`,
		"hooks not an object":  `{"hooks": []}`,
		"event not a list":     `{"hooks": {"Stop": {"hooks": []}}}`,
		"JSON with a comment":  "{\n  // mine\n}",
		"string where a value": `"hooks"`,
	} {
		d := testDriver(t, []byte(before))
		p := d.HookPatch(focusBin)
		if p.Err == nil {
			t.Errorf("%s: no error; after:\n%s", name, p.After)
			continue
		}
		if p.Changed() {
			t.Errorf("%s: a patch with an error says it changes the file", name)
		}
		if err := p.Write(); !errors.Is(err, p.Err) {
			t.Errorf("%s: Write = %v, want the patch's error", name, err)
		}
		if got, _ := os.ReadFile(d.SettingsFile); string(got) != before {
			t.Errorf("%s: the file was written", name)
		}
		if p := d.RemoveHooksPatch(focusBin); p.Err == nil {
			t.Errorf("%s: RemoveHooksPatch gave no error", name)
		}
	}
	if _, _, err := InstallHooks(nil, "settings.json", "focus"); err == nil {
		t.Error("a relative focus path was accepted")
	}
}

func TestHookPatchUnreadableFile(t *testing.T) {
	d := &Driver{SettingsFile: t.TempDir()} // a directory
	if p := d.HookPatch(focusBin); p.Err == nil {
		t.Error("no error reading a directory as the settings file")
	}
}

func TestIsFocusCommand(t *testing.T) {
	for cmd, want := range map[string]bool{
		`'/opt/homebrew/bin/focus' hook claude`:        true,
		`"/opt/homebrew/bin/focus" hook claude`:        true,
		`/opt/homebrew/bin/focus hook claude`:          true,
		`/Users/o\'neil/bin/focus  hook   claude`:      true,
		`'/Users/o'\''neil/My Apps/focus' hook claude`: true,
		`/opt/homebrew/bin/focus hook codex`:           false,
		`/opt/homebrew/bin/focus hook claude && rm x`:  false,
		`/opt/homebrew/bin/focusd hook claude`:         false,
		`focus`:                                        false,
		`'/opt/homebrew/bin/focus hook claude`:         false,
		``:                                             false,
	} {
		if got := isFocusCommand(cmd, focusBin); got != want {
			t.Errorf("isFocusCommand(%q) = %v, want %v", cmd, got, want)
		}
	}
	if isFocusCommand(42, focusBin) {
		t.Error("a number is a Focus command")
	}
	// A focus binary with another name is Focus's when it is this one.
	if !isFocusCommand(HookCommand("/tmp/focus-dev"), "/tmp/focus-dev") {
		t.Error("the configured focus binary isn't recognised")
	}
}

func TestShellQuoteRoundTrip(t *testing.T) {
	for _, s := range []string{"/a/b", "/My Apps/focus", `/it's/"here"/$HOME/\n`, "/a\tb"} {
		word, rest, ok := firstWord(shellQuote(s) + " hook claude")
		if !ok || word != s || rest != " hook claude" {
			t.Errorf("firstWord(shellQuote(%q)) = %q, %q, %v", s, word, rest, ok)
		}
	}
}
