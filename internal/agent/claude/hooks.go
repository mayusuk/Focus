package claude

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/mayusuk/focus/internal/agent"
)

// HookEvents are the Claude Code hook events Focus adds a hook to, each
// feeding one row of the facts table (plan.md, Session state engine).
var HookEvents = []string{
	"UserPromptSubmit",
	"PreToolUse",
	"PostToolUse",
	"Stop",
	"StopFailure",
	"Notification",
	"PermissionRequest",
	"SessionEnd",
}

// PermissionTimeout is the PermissionRequest hook's timeout in seconds.
// Claude Code's default for a command hook is 600, too short to hold a
// request for the panel longer than 10 minutes (FINDINGS change 5).
const PermissionTimeout = 3600

// matcherEvents are the events Focus's entry gives a "*" matcher: the tool
// events, as in FINDINGS' hook entry. The others match everything without
// one.
var matcherEvents = map[string]bool{"PreToolUse": true, "PostToolUse": true, "PermissionRequest": true}

// HookCommand is the command Focus's hooks run: the focus binary's absolute
// path, shell-quoted, then "hook claude".
func HookCommand(focusBin string) string { return shellQuote(focusBin) + " hook " + Name }

// HookPatch adds Focus's hook to each of HookEvents in Claude Code's user
// settings, beside the developer's own hooks, which it never replaces. A
// Focus entry that is already there is kept, or updated in place when it
// runs another focus path or lacks the PermissionRequest timeout. Applying
// it to a file that already has Focus's hooks changes nothing.
func (d *Driver) HookPatch(focusBin string) agent.SettingsPatch {
	return d.patch(func(before []byte, file string) ([]byte, string, error) {
		return InstallHooks(before, file, focusBin)
	})
}

// RemoveHooksPatch takes out every hook entry whose command is Focus's, and
// nothing else (plan.md K12).
func (d *Driver) RemoveHooksPatch(focusBin string) agent.SettingsPatch {
	return d.patch(func(before []byte, file string) ([]byte, string, error) {
		return RemoveHooks(before, file, focusBin)
	})
}

func (d *Driver) patch(change func(before []byte, file string) ([]byte, string, error)) agent.SettingsPatch {
	p := agent.SettingsPatch{File: d.SettingsFile}
	if p.File == "" {
		p.File = SettingsFile()
	}
	before, err := os.ReadFile(p.File)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		p.Err = err
		return p
	}
	p.Before = before
	p.After, p.Summary, p.Err = change(before, p.File)
	return p
}

// InstallHooks returns the settings JSON before with Focus's hooks added, and
// a summary of the change. When nothing changes, it returns before itself.
func InstallHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	if !filepath.IsAbs(focusBin) {
		return nil, "", fmt.Errorf("the focus binary's path %q is not absolute", focusBin)
	}
	settings, err := readSettings(before)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	hooks, err := hooksObject(settings, true)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	command := HookCommand(focusBin)
	var lines []string
	for _, ev := range HookEvents {
		groups, err := eventGroups(hooks, ev)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", file, err)
		}
		what := "run " + command
		if ev == "PermissionRequest" {
			what += fmt.Sprintf(", with a timeout of %d seconds", PermissionTimeout)
		}
		switch installIn(groups, ev, command, focusBin) {
		case present:
			continue
		case updated:
			lines = append(lines, fmt.Sprintf("  - %s: update Focus's hook to %s", ev, what))
		case absent:
			group := map[string]any{"hooks": []any{focusHandler(ev, command)}}
			if matcherEvents[ev] {
				group["matcher"] = "*"
			}
			hooks[ev] = append(groups, group)
			lines = append(lines, fmt.Sprintf("  - %s: %s", ev, what))
		}
	}
	if len(lines) == 0 {
		return before, fmt.Sprintf("Focus's hooks are already in %s. Nothing to change.", file), nil
	}
	after, err := writeSettings(settings)
	if err != nil {
		return nil, "", err
	}
	summary := fmt.Sprintf("Focus adds its hooks to %s:\n%s\n%s", file, strings.Join(lines, "\n"), keepNote(before))
	return after, summary, nil
}

// RemoveHooks returns the settings JSON before without any hook entry whose
// command is Focus's, and a summary of the change. A matcher group, an
// event or the hooks object left empty by the removal goes too. When nothing
// changes, it returns before itself.
func RemoveHooks(before []byte, file, focusBin string) ([]byte, string, error) {
	settings, err := readSettings(before)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	hooks, err := hooksObject(settings, false)
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w", file, err)
	}
	var lines []string
	events := make([]string, 0, len(hooks))
	for ev := range hooks {
		events = append(events, ev)
	}
	slices.Sort(events)
	for _, ev := range events {
		groups, err := eventGroups(hooks, ev)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", file, err)
		}
		kept, removed := removeFrom(groups, focusBin)
		if removed == 0 {
			continue
		}
		if len(kept) == 0 {
			delete(hooks, ev)
		} else {
			hooks[ev] = kept
		}
		lines = append(lines, fmt.Sprintf("  - %s: remove Focus's hook", ev))
	}
	if len(lines) == 0 {
		return before, fmt.Sprintf("%s has none of Focus's hooks. Nothing to change.", file), nil
	}
	if len(hooks) == 0 {
		delete(settings, "hooks")
	}
	after, err := writeSettings(settings)
	if err != nil {
		return nil, "", err
	}
	summary := fmt.Sprintf("Focus removes its hooks from %s:\n%s\n%s", file, strings.Join(lines, "\n"), keepNote(before))
	return after, summary, nil
}

// keepNote tells the developer what happens to the rest of the file.
func keepNote(before []byte) string {
	if len(bytes.TrimSpace(before)) == 0 {
		return "The file is new or empty, so it holds only Focus's hooks."
	}
	return "Your own hooks and every other setting keep their values. Keys may be reordered and the file re-indented."
}

// The outcomes of installIn.
type installResult int

const (
	absent installResult = iota
	present
	updated
)

// installIn looks for Focus's handler among an event's matcher groups, and
// brings it up to date in place when it is stale.
func installIn(groups []any, ev, command, focusBin string) installResult {
	for _, g := range groups {
		for _, h := range handlers(g) {
			if !isFocusCommand(h["command"], focusBin) {
				continue
			}
			want := focusHandler(ev, command)
			if h["type"] == want["type"] && h["command"] == want["command"] &&
				(ev != "PermissionRequest" || fmt.Sprint(h["timeout"]) == fmt.Sprint(PermissionTimeout)) {
				return present
			}
			for k, v := range want {
				h[k] = v
			}
			return updated
		}
	}
	return absent
}

// removeFrom drops Focus's handlers from an event's matcher groups, and any
// group the drop leaves empty. It returns the groups kept and how many
// handlers it dropped.
func removeFrom(groups []any, focusBin string) ([]any, int) {
	removed := 0
	var kept []any
	for _, g := range groups {
		group, ok := g.(map[string]any)
		hs, isList := group["hooks"].([]any)
		if !ok || !isList {
			kept = append(kept, g)
			continue
		}
		var keep []any
		for _, h := range hs {
			if m, ok := h.(map[string]any); ok && isFocusCommand(m["command"], focusBin) {
				removed++
				continue
			}
			keep = append(keep, h)
		}
		switch {
		case len(keep) == len(hs):
			kept = append(kept, g)
		case len(keep) > 0:
			group["hooks"] = keep
			kept = append(kept, g)
		}
	}
	return kept, removed
}

// focusHandler is Focus's hook handler for an event.
func focusHandler(ev, command string) map[string]any {
	h := map[string]any{"type": "command", "command": command}
	if ev == "PermissionRequest" {
		h["timeout"] = json.Number(fmt.Sprint(PermissionTimeout))
	}
	return h
}

// handlers is a matcher group's handler objects. Anything not shaped as
// Claude Code documents it is left alone.
func handlers(group any) []map[string]any {
	g, ok := group.(map[string]any)
	if !ok {
		return nil
	}
	hs, _ := g["hooks"].([]any)
	var out []map[string]any
	for _, h := range hs {
		if m, ok := h.(map[string]any); ok {
			out = append(out, m)
		}
	}
	return out
}

// isFocusCommand reports whether a hook command is Focus's: "hook claude"
// run by this focus binary, or by any binary named focus, so a hook left by
// a focus that has since moved is still Focus's.
func isFocusCommand(cmd any, focusBin string) bool {
	s, ok := cmd.(string)
	if !ok {
		return false
	}
	bin, rest, ok := firstWord(s)
	if !ok || strings.Join(strings.Fields(rest), " ") != "hook "+Name {
		return false
	}
	return bin == focusBin || filepath.Base(bin) == "focus"
}

// otherFocusBins lists, sorted and each once, the focus binaries other than
// focusBin that Focus's hook entries in the settings JSON before run: what a
// focus that has moved since it installed its hooks finds. It is empty when
// before can't be read.
func otherFocusBins(before []byte, focusBin string) []string {
	settings, err := readSettings(before)
	if err != nil {
		return nil
	}
	hooks, err := hooksObject(settings, false)
	if err != nil {
		return nil
	}
	var bins []string
	for _, ev := range HookEvents {
		groups, _ := eventGroups(hooks, ev)
		for _, g := range groups {
			for _, h := range handlers(g) {
				if !isFocusCommand(h["command"], focusBin) {
					continue
				}
				bin, _, _ := firstWord(h["command"].(string))
				if bin != focusBin && !slices.Contains(bins, bin) {
					bins = append(bins, bin)
				}
			}
		}
	}
	slices.Sort(bins)
	return bins
}

// readSettings parses a settings file, keeping numbers exact. A missing or
// empty file is an empty object.
func readSettings(b []byte) (map[string]any, error) {
	if len(bytes.TrimSpace(b)) == 0 {
		return map[string]any{}, nil
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.UseNumber()
	var v any
	if err := dec.Decode(&v); err != nil {
		return nil, fmt.Errorf("not valid JSON: %w", err)
	}
	if dec.More() {
		return nil, errors.New("not valid JSON: more than one value")
	}
	m, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New("not a JSON object")
	}
	return m, nil
}

// hooksObject is the settings' "hooks" object, made when create is set and
// it is missing.
func hooksObject(settings map[string]any, create bool) (map[string]any, error) {
	v, ok := settings["hooks"]
	if !ok || v == nil {
		h := map[string]any{}
		if create {
			settings["hooks"] = h
		}
		return h, nil
	}
	h, ok := v.(map[string]any)
	if !ok {
		return nil, errors.New(`"hooks" is not an object`)
	}
	return h, nil
}

// eventGroups is an event's list of matcher groups.
func eventGroups(hooks map[string]any, ev string) ([]any, error) {
	v, ok := hooks[ev]
	if !ok || v == nil {
		return nil, nil
	}
	groups, ok := v.([]any)
	if !ok {
		return nil, fmt.Errorf(`"hooks.%s" is not a list`, ev)
	}
	return groups, nil
}

// writeSettings prints settings as indented JSON, as Claude Code writes it.
// Object keys come out sorted.
func writeSettings(settings map[string]any) ([]byte, error) {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(settings); err != nil {
		return nil, err
	}
	return b.Bytes(), nil
}

// shellQuote quotes s for a POSIX shell, in single quotes.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// firstWord splits a shell command into its first word, unquoted, and the
// rest. It understands single quotes, double quotes and backslashes, which
// is enough to read back what shellQuote wrote or a path typed by hand.
func firstWord(s string) (word, rest string, ok bool) {
	s = strings.TrimLeft(s, " \t")
	var w strings.Builder
	i := 0
	for i < len(s) {
		c := s[i]
		switch {
		case c == ' ' || c == '\t':
			return w.String(), s[i:], w.Len() > 0
		case c == '\'':
			j := strings.IndexByte(s[i+1:], '\'')
			if j < 0 {
				return "", "", false
			}
			w.WriteString(s[i+1 : i+1+j])
			i += j + 2
		case c == '"':
			i++
			for i < len(s) && s[i] != '"' {
				if s[i] == '\\' && i+1 < len(s) && strings.IndexByte("\\\"$`", s[i+1]) >= 0 {
					i++
				}
				w.WriteByte(s[i])
				i++
			}
			if i >= len(s) {
				return "", "", false
			}
			i++
		case c == '\\' && i+1 < len(s):
			w.WriteByte(s[i+1])
			i += 2
		default:
			w.WriteByte(c)
			i++
		}
	}
	return w.String(), "", w.Len() > 0
}
