// Package hookfile adds Focus's hooks to an agent's JSON hooks file and
// takes them out again (plan.md K12). Claude Code's settings.json and
// Codex's hooks.json share one shape, so both drivers use it:
//
//	{"hooks": {"<Event>": [{"matcher": "*", "hooks": [{"type": "command", "command": "...", "timeout": 3600}]}]}}
//
// Focus's entries are added beside the developer's own, which are never
// replaced. Applying the change to a file that already has Focus's hooks
// changes nothing, removing them takes out only Focus's entries, and every
// key Focus doesn't own keeps its value.
package hookfile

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
	"time"

	"github.com/mayusuk/focus/internal/agent"
)

// Spec is one agent's hooks: which events Focus hooks, and how.
type Spec struct {
	// Agent is the agent's driver name, as in `focus hook <agent>`.
	Agent string
	// Events are the hook events Focus adds its hook to, in the order the
	// summary lists them.
	Events []string
	// MatcherEvents are the events whose Focus entry has a "*" matcher: the
	// tool events. The others match everything without one.
	MatcherEvents map[string]bool
	// Timeouts are the events whose Focus entry sets "timeout", in
	// seconds, such as PermissionRequest's long one for the hold.
	Timeouts map[string]int
}

// Command is the command Focus's hooks run: the focus binary's absolute
// path, shell-quoted, then "hook <agent>".
func (s Spec) Command(focusBin string) string { return ShellQuote(focusBin) + " hook " + s.Agent }

// DefaultTimeout is how long both agents let a command hook run when its
// entry sets no timeout.
const DefaultTimeout = 600 * time.Second

// Timeout is how long the agent lets Focus's hook for event run.
func (s Spec) Timeout(event string) time.Duration {
	if t := s.Timeouts[event]; t > 0 {
		return time.Duration(t) * time.Second
	}
	return DefaultTimeout
}

// Patch reads file and works out the change to it, for a driver's
// HookPatch and RemoveHooksPatch. A missing file counts as empty; one that
// can't be read is the patch's Err.
func Patch(file string, change func(before []byte, file string) ([]byte, string, error)) agent.SettingsPatch {
	p := agent.SettingsPatch{File: file}
	before, err := os.ReadFile(file)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		p.Err = err
		return p
	}
	p.Before = before
	p.After, p.Summary, p.Err = change(before, file)
	return p
}

// Install returns the JSON before with Focus's hooks added, and a summary of
// the change. A Focus entry that is already there is kept, or updated in
// place when it runs another focus path or lacks its timeout. When nothing
// changes, it returns before itself.
func (s Spec) Install(before []byte, file, focusBin string) ([]byte, string, error) {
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
	command := s.Command(focusBin)
	var lines []string
	for _, ev := range s.Events {
		groups, err := eventGroups(hooks, ev)
		if err != nil {
			return nil, "", fmt.Errorf("%s: %w", file, err)
		}
		what := "run " + command
		if t := s.Timeouts[ev]; t > 0 {
			what += fmt.Sprintf(", with a timeout of %d seconds", t)
		}
		switch s.installIn(groups, ev, command, focusBin) {
		case present:
			continue
		case updated:
			lines = append(lines, fmt.Sprintf("  - %s: update Focus's hook to %s", ev, what))
		case absent:
			group := map[string]any{"hooks": []any{s.handler(ev, command)}}
			if s.MatcherEvents[ev] {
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

// Remove returns the JSON before without any hook entry whose command is
// Focus's, and a summary of the change. A matcher group, an event or the
// hooks object left empty by the removal goes too. When nothing changes, it
// returns before itself.
func (s Spec) Remove(before []byte, file, focusBin string) ([]byte, string, error) {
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
		kept, removed := s.removeFrom(groups, focusBin)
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
func (s Spec) installIn(groups []any, ev, command, focusBin string) installResult {
	for _, g := range groups {
		for _, h := range Handlers(g) {
			if !s.IsFocusCommand(h["command"], focusBin) {
				continue
			}
			want := s.handler(ev, command)
			// A timeout Focus doesn't set is the developer's to keep.
			if h["type"] == want["type"] && h["command"] == want["command"] &&
				(s.Timeouts[ev] == 0 || fmt.Sprint(h["timeout"]) == fmt.Sprint(want["timeout"])) {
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
func (s Spec) removeFrom(groups []any, focusBin string) ([]any, int) {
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
			if m, ok := h.(map[string]any); ok && s.IsFocusCommand(m["command"], focusBin) {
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

// handler is Focus's hook handler for an event.
func (s Spec) handler(ev, command string) map[string]any {
	h := map[string]any{"type": "command", "command": command}
	if t := s.Timeouts[ev]; t > 0 {
		h["timeout"] = json.Number(fmt.Sprint(t))
	}
	return h
}

// Handlers is a matcher group's handler objects. Anything not shaped as a
// matcher group of handler objects is left alone.
func Handlers(group any) []map[string]any {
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

// IsFocusCommand reports whether a hook command is Focus's: "hook <agent>"
// run by this focus binary, or by any binary named focus, so a hook left by
// a focus that has since moved is still Focus's.
func (s Spec) IsFocusCommand(cmd any, focusBin string) bool {
	str, ok := cmd.(string)
	if !ok {
		return false
	}
	bin, rest, ok := FirstWord(str)
	if !ok || strings.Join(strings.Fields(rest), " ") != "hook "+s.Agent {
		return false
	}
	return bin == focusBin || filepath.Base(bin) == "focus"
}

// OtherFocusBins lists, sorted and each once, the focus binaries other than
// focusBin that Focus's hook entries in the JSON before run: what a focus
// that has moved since it installed its hooks finds. It is empty when
// before can't be read.
func (s Spec) OtherFocusBins(before []byte, focusBin string) []string {
	settings, err := readSettings(before)
	if err != nil {
		return nil
	}
	hooks, err := hooksObject(settings, false)
	if err != nil {
		return nil
	}
	var bins []string
	for _, ev := range s.Events {
		groups, _ := eventGroups(hooks, ev)
		for _, g := range groups {
			for _, h := range Handlers(g) {
				if !s.IsFocusCommand(h["command"], focusBin) {
					continue
				}
				bin, _, _ := FirstWord(h["command"].(string))
				if bin != focusBin && !slices.Contains(bins, bin) {
					bins = append(bins, bin)
				}
			}
		}
	}
	slices.Sort(bins)
	return bins
}

// readSettings parses a hooks file, keeping numbers exact. A missing or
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

// hooksObject is the file's "hooks" object, made when create is set and it
// is missing.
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

// writeSettings prints the file as indented JSON, as the agents write it.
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

// ShellQuote quotes s for a POSIX shell, in single quotes.
func ShellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// FirstWord splits a shell command into its first word, unquoted, and the
// rest. It understands single quotes, double quotes and backslashes, which
// is enough to read back what ShellQuote wrote or a path typed by hand.
func FirstWord(s string) (word, rest string, ok bool) {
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
