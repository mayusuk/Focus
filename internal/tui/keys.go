package tui

import (
	"fmt"
	"regexp"
	"strings"

	"charm.land/lipgloss/v2"
)

// Keys names the keys of actions in texts, so that a message or a panel
// shows the key that works, whatever it is bound to (FR-029, US11.5). Every
// text that names a key gets it from here.
type Keys struct{ reg *Registry }

// KeyNamer is a view whose texts name keys. New gives it the names once the
// registry is made, before the view draws anything.
type KeyNamer interface {
	SetKeys(k Keys)
}

// Label is the key that runs the named action in view v, as hints show it.
// An action no key reaches there is named by its command, such as ":resume",
// which always works.
func (k Keys) Label(v ViewID, name string) string {
	if key := k.key(v, name); key != "" {
		return key
	}
	return ":" + name
}

// key is Label without the command: empty when no key reaches the action.
func (k Keys) key(v ViewID, name string) string {
	if k.reg != nil {
		if key, ok := k.reg.Key(v, name); ok {
			return KeyLabel(key)
		}
	}
	return ""
}

// All is every key that runs the named action in view v, as hints show them,
// or its command when no key reaches it there. A key that runs another action
// right now (Action.KeyNow) is that one's.
func (k Keys) All(v ViewID, name string) string {
	var labels []string
	for _, a := range k.reg.Actions() {
		runs := a.Name
		if a.KeyNow != nil {
			if now, ok := k.reg.Action(a.KeyNow()); ok {
				runs = now.Name
			}
		}
		if runs != name {
			continue
		}
		for _, key := range k.reg.KeysIn(v, a.Name) {
			labels = append(labels, KeyLabel(key))
		}
	}
	if len(labels) == 0 {
		return ":" + name
	}
	return strings.Join(labels, "  ")
}

// tightLabel is the widest label that fits where a narrow status line leaves
// little room: "Ctrl-Shift-↑".
const tightLabel = 12

// Tight is Label for the messages whose key has to show at 80 columns. A
// label too wide for them gives way to the action's command when that is
// shorter.
func (k Keys) Tight(v ViewID, name string) string {
	label, command := k.Label(v, name), ":"+name
	if w := lipgloss.Width(label); w > tightLabel && lipgloss.Width(command) < w {
		return command
	}
	return label
}

// actionRef is an action's place in a text: "{resume}".
var actionRef = regexp.MustCompile(`\{[a-z][a-z0-9-]*\}`)

// Text is format with each action in braces, such as "{resume} resumes it",
// replaced by its key's label in view v, and then args put in as Sprintf
// does. Only format is searched, so braces in args stay.
func (k Keys) Text(v ViewID, format string, args ...any) string {
	named := actionRef.ReplaceAllStringFunc(format, func(ref string) string {
		return strings.ReplaceAll(k.Label(v, strings.Trim(ref, "{}")), "%", "%%")
	})
	return fmt.Sprintf(named, args...)
}

// keys names the keys of the model's registry.
func (m *Model) keys() Keys { return Keys{reg: m.reg} }

// quitText says how to leave Focus, from any view: by the command line, since
// quit has a key only in the Projects view.
func (m *Model) quitText() string {
	const rest = " and Enter to leave Focus. Sessions keep running."
	if key := m.keys().Label(m.Current().ID(), "command-line"); key != ":" && key != ":command-line" {
		return "Press " + key + ", then type quit" + rest
	}
	return "Type :quit" + rest
}
