package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"
	"strings"
	"unicode"

	"github.com/BurntSushi/toml"
)

// KeymapSections are the sections of keymap.toml that hold keys, as the
// developer writes them; [attached] holds settings instead. [peek] means the
// same as [project], where the peek panel's keys live (Phase 4, decision 3).
var KeymapSections = []string{"global", "projects", "project", "peek", "diff", "picker", "link", "help"}

// AttachedSection is keymap.toml's section for leaving an attached session.
const AttachedSection = "attached"

// DetachKeys is the one value [attached] detach takes: FR-019 fixes it.
const DetachKeys = "ctrl-c ctrl-c"

// Keymap is keymap.toml: the developer's changes to the default keys. Which
// actions there are is the TUI's to know, so it checks their names.
type Keymap struct {
	// File is keymap.toml's path, and Found whether there is one.
	File  string
	Found bool
	// Lines are the key overrides, in the file's order.
	Lines []KeyLine
	// Attached holds what [attached] sets.
	Attached AttachedKeys
	// Problems is everything wrong with the file that can be told without
	// knowing the actions. With any, nothing in the file counts.
	Problems Problems
}

// KeyLine is one line of a section: "key" = "action".
type KeyLine struct {
	Section string // as written, such as "peek"
	Written string // the key as written, such as "ctrl-w"
	Key     string // the key as Bubble Tea names it, such as "ctrl+w"
	Action  string // empty turns the key off
}

// Problem is a problem with the line, which it names by section and key.
func (l KeyLine) Problem(file, msg, fix string) Problem {
	return Problem{File: file, Message: fmt.Sprintf("[%s] %q: %s", l.Section, l.Written, msg), Fix: fix}
}

// AttachedKeys is keymap.toml's [attached]; the zero value of a field is one
// the file doesn't set.
type AttachedKeys struct {
	DetachWindowMS int
	DetachKey      string
}

// MergeAttached is how the developer leaves an attached session: keymap.toml's
// [attached] over config.toml's, over the defaults. cfg is nil when no config
// has loaded, and km when keymap.toml doesn't count.
func MergeAttached(cfg *Config, km *Keymap) Attached {
	a := Attached{DetachWindowMS: DefaultDetachWindowMS, DetachKey: DefaultDetachKey}
	if cfg != nil {
		a = cfg.Attached
	}
	if km != nil {
		if km.Attached.DetachWindowMS != 0 {
			a.DetachWindowMS = km.Attached.DetachWindowMS
		}
		if km.Attached.DetachKey != "" {
			a.DetachKey = km.Attached.DetachKey
		}
	}
	return a
}

// LoadKeymap reads keymap.toml from the data directory dir. It never fails: a
// missing file changes no key, and what is wrong with one is in Problems.
func LoadKeymap(dir string) *Keymap {
	km := &Keymap{File: Paths{Dir: dir}.Keymap()}
	data, err := os.ReadFile(km.File)
	if errors.Is(err, fs.ErrNotExist) {
		return km
	}
	km.Found = true
	if err != nil {
		km.add(err.Error(), "make the file readable, or remove it for the default keys")
		return km
	}
	var raw map[string]any
	md, err := toml.Decode(string(data), &raw)
	if err != nil {
		var pe toml.ParseError
		if errors.As(err, &pe) && strings.HasSuffix(pe.Message, "has already been defined.") {
			km.add(tomlError(err, 0), "each key can be given once in a section, and each section once: remove one of the two")
		} else {
			km.add("not valid TOML: "+tomlError(err, 0), `fix the syntax; a line is "key" = "action", with both in quotes`)
		}
		return km
	}

	// md.Keys has the file's order, which the maps lose. A dotted key such as
	// g.g is there only in full, so go by its first two parts, once each.
	seenSection, seen := map[string]bool{}, map[[2]string]bool{}
	given := map[[2]string]KeyLine{}
	for _, k := range md.Keys() {
		section := k[0]
		table, isTable := raw[section].(map[string]any)
		if !seenSection[section] {
			seenSection[section] = true
			switch {
			case !isTable && !knownSection(section):
				km.add(fmt.Sprintf("%q is not in a section", section), "put the line under a section, such as [project]")
			case !isTable:
				km.add(fmt.Sprintf("%q is a section, but isn't written as one", section), fmt.Sprintf("write [%s] on a line of its own, once, with its keys below", section))
			case !knownSection(section):
				km.add(fmt.Sprintf("[%s] is not a section Focus knows", section), "use one of "+sectionList())
			}
		}
		if !isTable || !knownSection(section) || len(k) < 2 {
			continue
		}
		name := k[1]
		if seen[[2]string{section, name}] {
			continue
		}
		seen[[2]string{section, name}] = true
		if section == AttachedSection {
			km.attached(name, table[name])
			continue
		}
		line := KeyLine{Section: section, Written: name}
		action, ok := table[name].(string)
		if !ok {
			km.Problems = append(km.Problems, line.Problem(km.File, "its value is not an action's name",
				`write "key" = "action", with both in quotes, or "key" = "" to turn the key off`))
			continue
		}
		line.Action = strings.TrimSpace(action)
		if line.Key, err = ParseKey(name); err != nil {
			var bad *KeyError
			errors.As(err, &bad)
			km.Problems = append(km.Problems, line.Problem(km.File, bad.Message, bad.Fix))
			continue
		}
		scope := section
		if scope == "peek" {
			scope = "project"
		}
		at := [2]string{scope, line.Key}
		if other, dup := given[at]; dup {
			km.Problems = append(km.Problems, line.Problem(km.File,
				fmt.Sprintf("the key is given twice: [%s] %q is the same one", other.Section, other.Written), "remove one of the two lines"))
			continue
		}
		given[at] = line
		km.Lines = append(km.Lines, line)
	}
	return km
}

func (km *Keymap) add(msg, fix string) {
	km.Problems = append(km.Problems, Problem{File: km.File, Message: msg, Fix: fix})
}

func knownSection(s string) bool { return s == AttachedSection || slices.Contains(KeymapSections, s) }

func sectionList() string {
	return "[" + strings.Join(KeymapSections, "], [") + "] and [" + AttachedSection + "]"
}

// attached takes one line of [attached].
func (km *Keymap) attached(name string, value any) {
	add := func(msg, fix string) {
		km.add(fmt.Sprintf("[%s] %s: %s", AttachedSection, name, msg), fix)
	}
	switch name {
	case "detach":
		s, _ := value.(string)
		if key, err := ParseKey(s); err != nil || key != "ctrl+c ctrl+c" {
			add(fmt.Sprintf("%v can't be the way to detach: two quick Ctrl-C always are, so that one still interrupts the agent", quoted(value)),
				fmt.Sprintf("set it to %q or leave it out, and set detach_key for a key of your own", DetachKeys))
		}
	case "detach_window_ms":
		ms, ok := value.(int64)
		if !ok || ms <= 0 || ms > maxDetachWindowMS {
			add(fmt.Sprintf("%v is not a number of milliseconds from 1 to %d", quoted(value), maxDetachWindowMS), "set it to 500, or leave it out")
			return
		}
		km.Attached.DetachWindowMS = int(ms)
	case "detach_key":
		s, _ := value.(string)
		// The registry's form, ctrl+], is as good as ctrl-].
		key := strings.TrimSpace(s)
		for _, mod := range []string{"ctrl", "alt"} {
			if len(key) > len(mod)+1 && strings.EqualFold(key[:len(mod)], mod) && key[len(mod)] == '+' {
				key = mod + "-" + key[len(mod)+1:]
			}
		}
		if err := CheckDetachKey(key); err != nil {
			add(err.Error(), `set it to a key such as "ctrl-]", or leave it out`)
			return
		}
		km.Attached.DetachKey = key
	default:
		add("not a setting Focus knows", "use detach, detach_window_ms or detach_key")
	}
}

// maxDetachWindowMS is the longest detach window. It becomes tmux's
// repeat-time, which some versions limit to 32767; a refused line there would
// open a message over the session.
const maxDetachWindowMS = 30000

// quoted is a TOML value as a problem names it.
func quoted(v any) string {
	if s, ok := v.(string); ok {
		return fmt.Sprintf("%q", s)
	}
	return fmt.Sprint(v)
}

// sameByteAs names the key whose byte a terminal sends for each of these
// Ctrl keys, so neither an agent nor Focus could tell the two apart.
var sameByteAs = map[string]string{
	"ctrl-h": "Backspace",
	"ctrl-i": "Tab",
	"ctrl-j": "a newline (LF)",
	"ctrl-m": "Enter",
}

// CheckDetachKey says why key can't be the backup detach key, in the form
// [attached] detach_key takes: "ctrl-]", "alt-x", "f12".
//
// Ctrl-C is refused: it is the double-Ctrl-C detach, and binding it again
// would replace that. So are the Ctrl keys a terminal sends as the same byte
// as another key: the binding would take that key from the agent too.
func CheckDetachKey(key string) error {
	k := strings.ToLower(strings.TrimSpace(key))
	switch {
	case k == "":
		return errors.New("the detach key is empty")
	case k == "ctrl-c":
		return fmt.Errorf("detach key %q: Ctrl-C already detaches when pressed twice; choose another key", key)
	case sameByteAs[k] != "":
		return fmt.Errorf("detach key %q: a terminal sends it as the same byte as %s, which the agent needs; choose another key", key, sameByteAs[k])
	case strings.HasPrefix(k, "ctrl-") && len(k) == len("ctrl-")+1:
		if c := k[len("ctrl-")]; (c >= 'a' && c <= 'z') || strings.IndexByte(`]\^_`, c) >= 0 {
			return nil
		}
	case strings.HasPrefix(k, "alt-") && len(k) == len("alt-")+1:
		if c := k[len("alt-")]; (c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') {
			return nil
		}
	case isFunctionKey(k):
		return nil
	}
	return fmt.Errorf("unknown detach key %q: use ctrl-<letter> (but not c, h, i, j or m), ctrl-], ctrl-\\, ctrl-^, ctrl-_, alt-<letter or digit> or f1 to f12", key)
}

func isFunctionKey(k string) bool {
	for n := 1; n <= 12; n++ {
		if k == fmt.Sprintf("f%d", n) {
			return true
		}
	}
	return false
}

// KeyError is why a key in keymap.toml can't be used.
type KeyError struct{ Message, Fix string }

func (e *KeyError) Error() string { return e.Message + "; " + e.Fix }

// keyNames are the named keys, as Bubble Tea names them, with the other names
// people write.
var keyNames = map[string]string{
	"enter": "enter", "return": "enter", "esc": "esc", "escape": "esc", "tab": "tab", "space": "space",
	"backspace": "backspace", "delete": "delete", "insert": "insert",
	"up": "up", "down": "down", "left": "left", "right": "right", "home": "home", "end": "end",
	"pgup": "pgup", "pageup": "pgup", "pgdown": "pgdown", "pgdn": "pgdown", "pagedown": "pgdown",
}

// ParseKey reads a key as the developer writes it, such as "ctrl-w",
// "ctrl+w", "shift-tab" or "g g", and returns it as Bubble Tea names it. It
// fails, with a *KeyError, on a key Focus doesn't know and on one that a plain
// terminal can't send, or sends as another key.
func ParseKey(key string) (string, error) {
	strokes := strings.Fields(key)
	if len(strokes) == 0 {
		return "", &KeyError{"there is no key", `name one, such as "x", or "space" for the space bar`}
	}
	for i, s := range strokes {
		stroke, err := parseStroke(s)
		if err != nil {
			return "", err
		}
		strokes[i] = stroke
	}
	return strings.Join(strokes, " "), nil
}

func parseStroke(s string) (string, error) {
	const (
		ctrl = 1 << iota
		alt
		shift
	)
	mods, rest := 0, s
	for {
		i := strings.IndexAny(rest, "-+")
		if i <= 0 || i == len(rest)-1 {
			break
		}
		switch strings.ToLower(rest[:i]) {
		case "ctrl", "control":
			mods |= ctrl
		case "alt", "option", "opt":
			mods |= alt
		case "shift":
			mods |= shift
		case "cmd", "command", "super", "meta", "hyper":
			return "", &KeyError{fmt.Sprintf("a terminal can't send %s", s), "use a plain key, or one with ctrl-"}
		default:
			return "", unknownKey(s)
		}
		rest = rest[i+1:]
	}

	name, named := keyNames[strings.ToLower(rest)]
	if !named && isFunctionKey(strings.ToLower(rest)) {
		name, named = strings.ToLower(rest), true
	}
	runes := []rune(rest)
	if !named && (len(runes) != 1 || !unicode.IsPrint(runes[0])) {
		return "", unknownKey(s)
	}
	cannot := func(fix string) (string, error) {
		return "", &KeyError{fmt.Sprintf("a terminal can't send %s", s), fix}
	}
	sameAs := func(other string) (string, error) {
		return "", &KeyError{fmt.Sprintf("a terminal can't send %s: it comes as %s", s, other), "use another key"}
	}
	if named {
		// Terminals mark a modifier on the keys sent as escape sequences, and
		// besides them only Shift-Tab, Ctrl-Space and Alt with a byte's key.
		switch name {
		case "enter", "esc", "tab", "space", "backspace":
			okMods := mods == 0 || mods == alt && name != "esc" ||
				mods == shift && name == "tab" || mods == ctrl && name == "space"
			if !okMods {
				return cannot("use " + name + " alone, or another key")
			}
		}
	} else {
		name = rest
		if mods&shift != 0 {
			return cannot(`write the character Shift gives, such as "G" for Shift and g`)
		}
		if mods&ctrl != 0 {
			name = strings.ToLower(rest)
			switch name {
			case "i":
				return sameAs("Tab")
			case "m":
				return sameAs("Enter")
			case "[":
				return sameAs("Esc")
			}
			if c := name[0]; len(name) != 1 || !(c >= 'a' && c <= 'z' || strings.IndexByte(`]\^_`, c) >= 0) {
				return cannot(`with ctrl-, use a letter, ], \, ^ or _`)
			}
		} else if mods&alt != 0 && rest[0] >= 'A' && rest[0] <= 'Z' {
			// Bubble Tea names Alt with one of these capitals by its letter and
			// Shift. Any other capital keeps its own name.
			name, mods = strings.ToLower(rest), mods|shift
		}
	}
	prefix := ""
	if mods&ctrl != 0 {
		prefix += "ctrl+"
	}
	if mods&alt != 0 {
		prefix += "alt+"
	}
	if mods&shift != 0 {
		prefix += "shift+"
	}
	return prefix + name, nil
}

func unknownKey(s string) error {
	return &KeyError{fmt.Sprintf("Focus knows no key called %s", s),
		`use a character, a name such as enter, space, up or f5, either with ctrl-, alt- or shift- in front, or several with spaces between, such as "g g"`}
}
