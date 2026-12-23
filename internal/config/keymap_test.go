package config

import (
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

// keymapDir is a data directory with the given keymap.toml.
func keymapDir(t *testing.T, text string) string {
	t.Helper()
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "keymap.toml"), text)
	return dir
}

// TestLoadKeymapPlanExample loads plan.md's example of keymap.toml as it
// stands.
func TestLoadKeymapPlanExample(t *testing.T) {
	km := LoadKeymap(filepath.Join("testdata", "plan-keymap"))
	if len(km.Problems) > 0 || !km.Found {
		t.Fatalf("found %v, problems %v", km.Found, km.Problems)
	}
	var got []string
	for _, l := range km.Lines {
		got = append(got, l.Section+" "+l.Key+" "+l.Action)
	}
	want := []string{"global b jump-next-blocked", "global : command-line", "global ? help",
		"project enter peek", "project a attach", "project D diff", "project d dispatch", "project m mark-done",
		"peek y approve", "peek n deny"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("lines %q, want %q", got, want)
	}
	if want := (AttachedKeys{DetachWindowMS: 500, DetachKey: "ctrl-]"}); km.Attached != want {
		t.Errorf("Attached = %+v, want %+v", km.Attached, want)
	}
}

func TestLoadKeymapMissing(t *testing.T) {
	km := LoadKeymap(t.TempDir())
	if km.Found || len(km.Lines) > 0 || len(km.Problems) > 0 || km.Attached != (AttachedKeys{}) {
		t.Errorf("a missing file gives %+v, want nothing", km)
	}
}

// TestLoadKeymapProblems has one case for each thing the loader refuses. Each
// problem names the file and has a fix; one with a line names its section and
// key.
func TestLoadKeymapProblems(t *testing.T) {
	for _, tc := range []struct {
		name, text string
		says       []string
	}{
		{"not TOML", "[project\n", []string{"not valid TOML: line "}},
		{"same key twice", "[project]\n\"x\" = \"attach\"\n\"x\" = \"diff\"\n", []string{"project.x' has already been defined"}},
		{"unknown section", "[projet]\n\"x\" = \"attach\"\n", []string{"[projet] is not a section Focus knows"}},
		{"no section", "x = \"attach\"\n", []string{`"x" is not in a section`}},
		{"array section", "[[project]]\n\"x\" = \"attach\"\n", []string{`"project" is a section, but isn't written as one`}},
		{"not a string", "[project]\n\"x\" = 1\n", []string{`[project] "x": its value is not an action's name`}},
		{"dotted key", "[project]\ng.d = \"diff\"\n", []string{`[project] "g": its value is not an action's name`}},
		{"blank key", "[project]\n\"\" = \"attach\"\n", []string{`[project] "": there is no key`}},
		{"unknown key", "[project]\n\"hyperspace\" = \"attach\"\n", []string{`[project] "hyperspace": Focus knows no key called hyperspace`}},
		{"unsendable key", "[diff]\n\"cmd-x\" = \"refresh-diff\"\n", []string{`[diff] "cmd-x": a terminal can't send cmd-x`}},
		{"one key in two forms", "[project]\n\"ctrl-w\" = \"attach\"\n\"ctrl+W\" = \"diff\"\n", []string{`[project] "ctrl+W": the key is given twice: [project] "ctrl-w" is the same one`}},
		{"peek is project", "[project]\n\"x\" = \"attach\"\n[peek]\n\"x\" = \"deny\"\n", []string{`[peek] "x": the key is given twice: [project] "x"`}},
		{"detach", "[attached]\ndetach = \"ctrl-c\"\n", []string{`[attached] detach: "ctrl-c" can't be the way to detach: two quick Ctrl-C always are`}},
		{"window", "[attached]\ndetach_window_ms = 0\n", []string{"[attached] detach_window_ms: 0 is not a number of milliseconds"}},
		{"window type", "[attached]\ndetach_window_ms = \"500\"\n", []string{`[attached] detach_window_ms: "500" is not a number`}},
		{"long window", "[attached]\ndetach_window_ms = 50000\n", []string{"detach_window_ms: 50000 is not"}},
		{"detach key", "[attached]\ndetach_key = \"ctrl-m\"\n", []string{"[attached] detach_key: detach key \"ctrl-m\": a terminal sends it as the same byte as Enter"}},
		{"empty detach key", "[attached]\ndetach_key = \"\"\n", []string{"[attached] detach_key: the detach key is empty"}},
		{"attached setting", "[attached]\ndetach_keys = \"f5\"\n", []string{"[attached] detach_keys: not a setting Focus knows"}},
		{"several", "[nope]\n[project]\n\"cmd-x\" = \"attach\"\n\"x\" = 2\n\"y\" = \"approve\"\n[attached]\ndetach = \"q\"\n",
			[]string{"[nope]", `[project] "cmd-x"`, `[project] "x"`, "[attached] detach"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := keymapDir(t, tc.text)
			km := LoadKeymap(dir)
			if len(km.Problems) != len(tc.says) {
				t.Fatalf("problems:\n%v\nwant %d", km.Problems, len(tc.says))
			}
			for i, p := range km.Problems {
				if !strings.Contains(p.Message, tc.says[i]) || p.Fix == "" || p.File != filepath.Join(dir, "keymap.toml") {
					t.Errorf("problem %+v, want one saying %q, with the file and a fix", p, tc.says[i])
				}
			}
		})
	}
}

func TestParseKey(t *testing.T) {
	for in, want := range map[string]string{
		"x": "x", "G": "G", "g g": "g g", " g   d ": "g d", "?": "?", "-": "-", "+": "+", "é": "é", "Ж": "Ж",
		"ctrl-]": "ctrl+]", "ctrl+w": "ctrl+w", "Ctrl-W": "ctrl+w", `ctrl-\`: `ctrl+\`, "ctrl-space": "ctrl+space",
		"shift-tab": "shift+tab", "shift+tab": "shift+tab", "shift-up": "shift+up", "ctrl-shift-up": "ctrl+shift+up",
		"shift-ctrl-up": "ctrl+shift+up", "alt-x": "alt+x", "alt--": "alt+-", "alt-enter": "alt+enter",
		"Enter": "enter", "return": "enter", "escape": "esc", "space": "space", "PageDown": "pgdown", "F5": "f5",
		"ctrl-w j": "ctrl+w j", "ctrl-alt-x": "ctrl+alt+x",
		"alt-X": "alt+shift+x", "Alt+G": "alt+shift+g", "alt-É": "alt+É", "ctrl-alt-X": "ctrl+alt+x",
	} {
		if got, err := ParseKey(in); err != nil || got != want {
			t.Errorf("ParseKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	for in, says := range map[string]string{
		"": "no key", "  ": "no key", "foo": "no key called foo", "f13": "no key called f13", "ctrl-": "no key called",
		"foo-x": "no key called foo-x", "gg": "no key called gg", "g foo": "no key called foo",
		"cmd-x": "can't send", "super+x": "can't send", "shift-g": "can't send", "ctrl-1": "can't send", "ctrl-é": "can't send",
		"ctrl-shift-x": "can't send", "ctrl-enter": "can't send", "shift-enter": "can't send", "shift-space": "can't send",
		"ctrl-tab": "can't send", "alt-esc": "can't send",
		"ctrl-i": "comes as Tab", "ctrl-m": "comes as Enter", "ctrl-[": "comes as Esc",
	} {
		got, err := ParseKey(in)
		var ke *KeyError
		if !errors.As(err, &ke) || !strings.Contains(ke.Message, says) || ke.Fix == "" {
			t.Errorf("ParseKey(%q) = %q, %v; want an error saying %q, with a fix", in, got, err, says)
		}
	}
}

// TestParseKeyMatchesTerminal: a key's name is the one its press gets, from the
// bytes a terminal sends for it, or no press would ever match the binding.
func TestParseKeyMatchesTerminal(t *testing.T) {
	for key, bytes := range map[string]string{
		"x": "x", "X": "X", "é": "é", "É": "É", "space": " ", "tab": "\t", "enter": "\r", "esc": "\x1b", "backspace": "\x7f",
		"ctrl-w": "\x17", "ctrl-]": "\x1d", `ctrl-\`: "\x1c", "ctrl-^": "\x1e", "ctrl-_": "\x1f", "ctrl-space": "\x00",
		"alt-x": "\x1bx", "alt-X": "\x1bX", "alt-A": "\x1bA", "alt-O": "\x1bO", "alt-P": "\x1bP", "alt-1": "\x1b1",
		"alt--": "\x1b-", "alt-é": "\x1bé", "alt-É": "\x1bÉ", "alt-enter": "\x1b\r", "alt-space": "\x1b ",
		"ctrl-alt-x": "\x1b\x18", "shift-tab": "\x1b[Z", "up": "\x1b[A", "ctrl-up": "\x1b[1;5A", "alt-up": "\x1b[1;3A", "f5": "\x1b[15~",
	} {
		got, err := ParseKey(key)
		if err != nil {
			t.Errorf("ParseKey(%q): %v", key, err)
			continue
		}
		var d uv.EventDecoder
		n, ev := d.Decode([]byte(bytes))
		press, ok := ev.(uv.KeyPressEvent)
		if !ok || n != len(bytes) {
			t.Errorf("%q is decoded as %#v from %d bytes, want one key press", bytes, ev, n)
			continue
		}
		if press.String() != got {
			t.Errorf("ParseKey(%q) = %q, but its press is %q", key, got, press.String())
		}
	}
}

// TestMergeAttached: keymap.toml wins over config.toml where both set a
// value, and config.toml's section still works, with a warning.
func TestMergeAttached(t *testing.T) {
	fakeHome(t)
	for _, tc := range []struct {
		name, config, keymap string
		want                 Attached
	}{
		{"neither", "", "", Attached{500, "ctrl-]"}},
		{"config alone", "[attached]\ndetach_window_ms = 750\ndetach_key = \"ctrl-g\"\n", "", Attached{750, "ctrl-g"}},
		{"keymap alone", "", "[attached]\ndetach_window_ms = 300\ndetach_key = \"F5\"\n", Attached{300, "F5"}},
		{"both", "[attached]\ndetach_window_ms = 750\ndetach_key = \"ctrl-g\"\n", "[attached]\ndetach_key = \"ctrl+o\"\n", Attached{750, "ctrl-o"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := dataDir(t, tc.config, nil)
			if tc.keymap != "" {
				writeFile(t, filepath.Join(dir, "keymap.toml"), tc.keymap)
			}
			cfg, err := Load(dir)
			if err != nil {
				t.Fatal(err)
			}
			km := LoadKeymap(dir)
			if len(km.Problems) > 0 {
				t.Fatal(km.Problems)
			}
			if got := MergeAttached(cfg, km); got != tc.want {
				t.Errorf("MergeAttached = %+v, want %+v", got, tc.want)
			}
			if warned := len(cfg.Warnings) == 1 && strings.Contains(cfg.Warnings[0].Fix, filepath.Join(dir, "keymap.toml")); warned != (tc.config != "") {
				t.Errorf("Warnings = %v", cfg.Warnings)
			}
		})
	}
	if got, want := MergeAttached(nil, nil), (Attached{500, "ctrl-]"}); got != want {
		t.Errorf("with no config and no keymap: %+v, want %+v", got, want)
	}
}
