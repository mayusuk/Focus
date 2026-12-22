package codex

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
	"github.com/mayusuk/focus/internal/agent/hookfile"
)

const focusBin = "/opt/homebrew/bin/focus"

// testDriver is a driver whose hooks file is in a temporary directory,
// holding before when it is not nil.
func testDriver(t *testing.T, before []byte) *Driver {
	t.Helper()
	file := filepath.Join(t.TempDir(), ".codex", "hooks.json")
	if before != nil {
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, before, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return &Driver{HooksFile: file, FocusBin: focusBin}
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
func focusEntries(t *testing.T, file map[string]any) map[string]int {
	t.Helper()
	n := map[string]int{}
	events, _ := file["hooks"].(map[string]any)
	for ev, groups := range events {
		for _, g := range groups.([]any) {
			for _, h := range hookfile.Handlers(g) {
				if hooks.IsFocusCommand(h["command"], focusBin) {
					n[ev]++
				}
			}
		}
	}
	return n
}

func TestHookCommand(t *testing.T) {
	if got, want := HookCommand(focusBin), `'/opt/homebrew/bin/focus' hook codex`; got != want {
		t.Errorf("HookCommand = %q, want %q", got, want)
	}
	if got, want := HookCommand("/Users/o'neil/My Apps/focus"), `'/Users/o'\''neil/My Apps/focus' hook codex`; got != want {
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
		if !strings.Contains(p.Summary, "  - "+ev+": run '/opt/homebrew/bin/focus' hook codex") {
			t.Errorf("summary doesn't name %s:\n%s", ev, p.Summary)
		}
	}
	for _, s := range []string{
		"PermissionRequest: run '/opt/homebrew/bin/focus' hook codex, with a timeout of 3600 seconds",
		"SessionEnd: run '/opt/homebrew/bin/focus' hook codex, with a timeout of 3 seconds",
		"Interrupt: run '/opt/homebrew/bin/focus' hook codex, with a timeout of 3 seconds",
	} {
		if !strings.Contains(p.Summary, s) {
			t.Errorf("summary lacks %q:\n%s", s, p.Summary)
		}
	}
	if got := apply(t, p); !bytes.Equal(got, p.After) {
		t.Errorf("file after Write differs from After")
	}
	// The Codex directory and the file were made.
	if _, err := os.Stat(d.HooksFile); err != nil {
		t.Fatal(err)
	}
}

func TestHookPatchShape(t *testing.T) {
	// Every entry is a command hook, as Codex's hooks.json takes it: the
	// tool events with a "*" matcher, and timeouts in seconds.
	after, _, err := InstallHooks(nil, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	events := decode(t, after)["hooks"].(map[string]any)
	if len(events) != len(HookEvents) {
		t.Errorf("events %v, want %v", events, HookEvents)
	}
	for _, ev := range HookEvents {
		groups := events[ev].([]any)
		if len(groups) != 1 {
			t.Fatalf("%s has %d groups", ev, len(groups))
		}
		g := groups[0].(map[string]any)
		matcher, hasMatcher := g["matcher"]
		if tool := ev == "PreToolUse" || ev == "PostToolUse" || ev == "PermissionRequest"; tool != hasMatcher || (tool && matcher != "*") {
			t.Errorf("%s matcher %v", ev, matcher)
		}
		h := hookfile.Handlers(g)[0]
		var timeout any
		switch ev {
		case "PermissionRequest":
			timeout = json.Number("3600")
		case "SessionEnd", "Interrupt":
			timeout = json.Number("3")
		}
		if h["type"] != "command" || h["command"] != HookCommand(focusBin) || h["timeout"] != timeout {
			t.Errorf("%s handler %v", ev, h)
		}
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
	// The user's own hooks are still there, first and unchanged, so the
	// trust Codex keyed to their places still holds.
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
	if n := len(ah["PostModelRequest"].([]any)); n != 2 {
		t.Errorf("PostModelRequest has %d groups, want the user's and Focus's", n)
	}
	// Everything else keeps its value, numbers exactly.
	delete(a, "hooks")
	delete(b, "hooks")
	if !reflect.DeepEqual(a, b) {
		t.Errorf("other keys changed:\n%v\nwas\n%v", a, b)
	}
	for _, s := range []string{`9007199254740993`, `1.50`, `"My hooks: héllo <world> & \"friends\""`} {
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
	// Back to the user's file, values and all.
	if !reflect.DeepEqual(decode(t, after), decode(t, before)) {
		t.Errorf("after removal:\n%s\nwant the same file as:\n%s", after, before)
	}

	// Removing again changes nothing.
	if p := d.RemoveHooksPatch(focusBin); p.Changed() || !strings.Contains(p.Summary, "none of Focus's hooks") {
		t.Errorf("second removal: changed %v, summary %q", p.Changed(), p.Summary)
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

func TestRemoveHooksOnlyCodexOnes(t *testing.T) {
	// Focus's Claude hook, or a lookalike, is not Codex's to remove.
	before := []byte(`{"hooks":{"Stop":[{"hooks":[
		{"type":"command","command":"/usr/local/bin/focus hook claude"},
		{"type":"command","command":"/usr/local/bin/focused hook codex"},
		{"type":"command","command":"/usr/local/bin/focus hook codex --verbose"},
		{"type":"mcp_tool","server":"focus","tool":"hook codex"}]}]}}`)
	after, summary, err := RemoveHooks(before, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(after, before) {
		t.Errorf("removal touched hooks that aren't Focus's:\n%s\n%s", after, summary)
	}
}

func TestHookPatchUpdatesAStaleFocusEntry(t *testing.T) {
	// A focus that moved, and a PermissionRequest hook without the long
	// timeout.
	before := []byte(`{"hooks":{
		"Stop":[{"hooks":[{"type":"command","command":"\"/usr/local/bin/focus\" hook codex"}]}],
		"PermissionRequest":[{"matcher":"*","hooks":[{"type":"command","command":"'/opt/homebrew/bin/focus' hook codex"}]}]}}`)
	after, summary, err := InstallHooks(before, "hooks.json", focusBin)
	if err != nil {
		t.Fatal(err)
	}
	a := decode(t, after)
	for ev, n := range focusEntries(t, a) {
		if n != 1 {
			t.Errorf("%s has %d Focus entries, want 1", ev, n)
		}
	}
	events := a["hooks"].(map[string]any)
	stop := hookfile.Handlers(events["Stop"].([]any)[0])[0]
	if stop["command"] != HookCommand(focusBin) {
		t.Errorf("Stop command %q, want it moved to %q", stop["command"], HookCommand(focusBin))
	}
	perm := hookfile.Handlers(events["PermissionRequest"].([]any)[0])[0]
	if perm["timeout"] != json.Number("3600") {
		t.Errorf("PermissionRequest timeout %v, want 3600", perm["timeout"])
	}
	for _, s := range []string{"Stop: update Focus's hook", "PermissionRequest: update Focus's hook"} {
		if !strings.Contains(summary, s) {
			t.Errorf("summary lacks %q:\n%s", s, summary)
		}
	}
	if again, _, _ := InstallHooks(after, "hooks.json", focusBin); !bytes.Equal(again, after) {
		t.Error("a second install changed the updated file")
	}
}

// A hooks file kept in a dotfiles repository and linked into ~/.codex stays
// a link through install and remove; the repository's file takes the
// change.
func TestHooksThroughASymlinkedFile(t *testing.T) {
	home := t.TempDir()
	real := filepath.Join(home, "dotfiles", "codex", "hooks.json")
	before := readFixture(t, "user.json")
	if err := os.MkdirAll(filepath.Dir(real), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(real, before, 0o600); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(home, ".codex", "hooks.json")
	if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join("..", "dotfiles", "codex", "hooks.json")
	if err := os.Symlink(link, file); err != nil {
		t.Fatal(err)
	}
	d := &Driver{HooksFile: file, FocusBin: focusBin}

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
		t.Errorf("the dotfiles file after removal:\n%s\nwant the user's file:\n%s", removed, before)
	}
}

func TestHookPatchHonoursCodexHome(t *testing.T) {
	home := t.TempDir()
	t.Setenv("CODEX_HOME", home)
	d := &Driver{FocusBin: focusBin} // no HooksFile: CODEX_HOME's
	p := d.HookPatch(focusBin)
	if want := filepath.Join(home, "hooks.json"); p.File != want {
		t.Fatalf("patch file %q, want %q", p.File, want)
	}
	apply(t, p)
	if p := d.RemoveHooksPatch(focusBin); p.File != filepath.Join(home, "hooks.json") || !p.Changed() {
		t.Errorf("remove patch: file %q, changed %v", p.File, p.Changed())
	}
	if p := New(focusBin, nil).HookPatch(focusBin); p.File != filepath.Join(home, "hooks.json") || p.Changed() {
		t.Errorf("New's patch: file %q, changed %v", p.File, p.Changed())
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
		if got, _ := os.ReadFile(d.HooksFile); string(got) != before {
			t.Errorf("%s: the file was written", name)
		}
		if p := d.RemoveHooksPatch(focusBin); p.Err == nil {
			t.Errorf("%s: RemoveHooksPatch gave no error", name)
		}
	}
	if _, _, err := InstallHooks(nil, "hooks.json", "focus"); err == nil {
		t.Error("a relative focus path was accepted")
	}
}

func TestHookPatchUnreadableFile(t *testing.T) {
	d := &Driver{HooksFile: t.TempDir()} // a directory
	if p := d.HookPatch(focusBin); p.Err == nil {
		t.Error("no error reading a directory as the hooks file")
	}
}
