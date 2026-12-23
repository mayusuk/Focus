package tmux

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func defaultSettings() Settings {
	return Settings{Focus: "/usr/local/bin/focus", DetachWindowMS: 500, DetachKey: "ctrl-]"}
}

// lines returns the config's lines that are not comments or blank.
func configLines(t *testing.T, s Settings) []string {
	t.Helper()
	conf, err := RenderConfig(s)
	if err != nil {
		t.Fatalf("RenderConfig(%+v): %v", s, err)
	}
	if strings.Contains(conf, "{{") || strings.Contains(conf, "<no value>") {
		t.Fatalf("config still holds template markers:\n%s", conf)
	}
	var out []string
	for _, l := range strings.Split(conf, "\n") {
		if l = strings.TrimSpace(l); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	return out
}

func requireLines(t *testing.T, got []string, want ...string) {
	t.Helper()
	have := map[string]bool{}
	for _, l := range got {
		have[l] = true
	}
	for _, w := range want {
		if !have[w] {
			t.Errorf("config lacks line\n\t%s\nin\n\t%s", w, strings.Join(got, "\n\t"))
		}
	}
}

func TestRenderConfigDefaults(t *testing.T) {
	got := configLines(t, defaultSettings())
	requireLines(t, got,
		"set -g prefix None",
		"set -g prefix2 None",
		"unbind -a -T prefix",
		"unbind -a -T root",
		"set -g remain-on-exit on",
		"set -s escape-time 10",
		"set -g status-interval 1",
		"set -g focus-events on",
		`set -g status-right "#('/usr/local/bin/focus' status)"`,
		`set -g status-left "#{?#{==:#{client_key_table},focus-ctrl-c},Ctrl-C again to return to Focus ,}"`,
		"set -g repeat-time 500",
		"set -gq initial-repeat-time 500",
		"set -g mouse off",
		"unbind -a -T focus-ctrl-c",
		`bind -r -n C-c set -gF @focus-presses "#{e|+|:0#{@focus-presses},1}" \; set -pF @focus-ctrl-c "#{@focus-presses}" \; run-shell -b -d 0.500 -C 'if -F "##{==:##{@focus-ctrl-c},#{@focus-presses}}" "set -pu @focus-ctrl-c ; send-keys C-c"' \; switch-client -T focus-ctrl-c \; refresh-client -S`,
		`bind -r -T focus-ctrl-c C-c set -pu @focus-ctrl-c \; detach-client`,
		`bind -r -T focus-ctrl-c C-] if -F "#{@focus-ctrl-c}" { set -pu @focus-ctrl-c ; send-keys C-c } \; detach-client`,
		"bind -n C-] detach-client",
		`set-hook -g pane-died "run-shell -b \"'/usr/local/bin/focus' hook tmux pane-died '#{session_name}' '#{pane_dead_status}' '#{pane_dead_signal}'\""`,
		`set-hook -g client-focus-in "run-shell \"'/usr/local/bin/focus' hook tmux client-focus-in '#{client_tty}' >/dev/null 2>&1 || :\""`,
		`set-hook -g client-focus-out "run-shell \"'/usr/local/bin/focus' hook tmux client-focus-out '#{client_tty}' >/dev/null 2>&1 || :\""`,
	)
	for _, l := range got {
		// The pane-focus-* hooks also fire on pane and window switches
		// inside tmux, which say nothing about the terminal's window.
		if strings.Contains(l, "pane-focus") {
			t.Errorf("config sets a pane focus hook: %s", l)
		}
		// Every option newer than tmux 3.3 is set with -q.
		if strings.Contains(l, "initial-repeat-time") && !strings.HasPrefix(l, "set -gq ") {
			t.Errorf("initial-repeat-time (tmux 3.5+) is set without -q: %s", l)
		}
	}
}

func TestRenderConfigSettings(t *testing.T) {
	for _, tc := range []struct {
		name string
		s    Settings
		want []string
	}{
		{
			"longer window and ctrl-g",
			Settings{Focus: "/opt/homebrew/bin/focus", DetachWindowMS: 750, DetachKey: "ctrl-g"},
			[]string{"set -g repeat-time 750", "set -gq initial-repeat-time 750", "bind -n C-g detach-client"},
		},
		{
			"short window and ctrl-backslash",
			Settings{Focus: "/opt/homebrew/bin/focus", DetachWindowMS: 200, DetachKey: `ctrl-\`},
			[]string{"set -g repeat-time 200", `bind -n 'C-\' detach-client`},
		},
		{
			"alt key, upper case in the config",
			Settings{Focus: "/opt/homebrew/bin/focus", DetachWindowMS: 500, DetachKey: "Alt-Q"},
			[]string{"bind -n M-q detach-client"},
		},
		{
			"function key",
			Settings{Focus: "/opt/homebrew/bin/focus", DetachWindowMS: 500, DetachKey: "f12"},
			[]string{"bind -n F12 detach-client"},
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := configLines(t, tc.s)
			requireLines(t, got, tc.want...)
			if n := rootBindings(got); n != 2 {
				t.Errorf("%d root bindings, want 2 (Ctrl-C and the detach key)", n)
			}
		})
	}
}

// The config loads again into a server that already read it: tmux's
// unbind -a drops the whole table and fails when the table doesn't exist,
// even with -q on tmux 3.3, and bind makes a table that is missing. This
// plays the key tables through two loads.
func TestRenderConfigUnbindsWorkOnASecondLoad(t *testing.T) {
	lines := configLines(t, defaultSettings())
	tables := map[string]bool{"root": true, "prefix": true} // tmux's defaults
	for load := 1; load <= 2; load++ {
		for _, l := range lines {
			f := strings.Fields(l)
			switch {
			case len(f) > 0 && (f[0] == "bind" || f[0] == "bind-key"):
				tables[keyTable(f)] = true
			case len(f) > 0 && (f[0] == "unbind" || f[0] == "unbind-key") && strings.Contains(f[1], "a"):
				table := keyTable(f)
				if !tables[table] {
					t.Errorf("load %d: %q fails: table %s doesn't exist", load, l, table)
				}
				delete(tables, table)
			}
		}
	}
	if tables["prefix"] {
		t.Error("the prefix table is left with bindings in it")
	}
}

// keyTable is the key table a bind or unbind command's fields name: -T's
// value, root for -n, and prefix otherwise.
func keyTable(f []string) string {
	for i, a := range f[1:] {
		if a == "-T" && i+2 < len(f) {
			return f[i+2]
		}
		if a == "--" || !strings.HasPrefix(a, "-") {
			break
		}
		if strings.Contains(a, "n") {
			return "root"
		}
	}
	return "prefix"
}

// rootBindings counts the bind commands for the root table (-n).
func rootBindings(lines []string) int {
	n := 0
	for _, l := range lines {
		if strings.HasPrefix(l, "bind ") && strings.Contains(l, " -n ") {
			n++
		}
	}
	return n
}

func TestRenderConfigQuotesAPathWithSpaces(t *testing.T) {
	s := defaultSettings()
	s.Focus = "/Applications/My Tools/focus"
	requireLines(t, configLines(t, s),
		`set -g status-right "#('/Applications/My Tools/focus' status)"`,
		`set-hook -g pane-died "run-shell -b \"'/Applications/My Tools/focus' hook tmux pane-died '#{session_name}' '#{pane_dead_status}' '#{pane_dead_signal}'\""`,
		`set-hook -g client-focus-in "run-shell \"'/Applications/My Tools/focus' hook tmux client-focus-in '#{client_tty}' >/dev/null 2>&1 || :\""`,
	)
}

// The focus command passes through tmux's config parser, tmux's format
// expansion and sh. This undoes the first two as tmux does and runs the
// result with sh, for a binary path with characters each layer treats
// specially, and checks the binary gets the right arguments.
func TestRenderConfigCommandsReachTheBinaryIntact(t *testing.T) {
	dir := filepath.Join(t.TempDir(), `it's a $HOME "dir" #1 {x} \ y`)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(t.TempDir(), "args")
	focus := filepath.Join(dir, "focus")
	script := "#!/bin/sh\nfor a in \"$@\"; do printf '[%s]' \"$a\"; done > " + shellQuote(argsFile) + "\n"
	if err := os.WriteFile(focus, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	s := defaultSettings()
	s.Focus = focus
	lines := configLines(t, s)

	value := func(prefix string) string {
		t.Helper()
		for _, l := range lines {
			if strings.HasPrefix(l, prefix) {
				return tmuxUnquote(t, strings.TrimPrefix(l, prefix))
			}
		}
		t.Fatalf("no line starts with %q", prefix)
		return ""
	}
	runSh := func(cmd string) string {
		t.Helper()
		os.Remove(argsFile)
		if out, err := exec.Command("/bin/sh", "-c", cmd).CombinedOutput(); err != nil {
			t.Fatalf("sh -c %q: %v: %s", cmd, err, out)
		}
		got, err := os.ReadFile(argsFile)
		if err != nil {
			t.Fatalf("the binary did not run for %q: %v", cmd, err)
		}
		return string(got)
	}

	// status-right is a format whose #(...) runs a shell command.
	status := value("set -g status-right ")
	if !strings.HasPrefix(status, "#(") || !strings.HasSuffix(status, ")") {
		t.Fatalf("status-right = %q, want #(...)", status)
	}
	if got := runSh(expandFormat(t, status[2:len(status)-1], nil)); got != "[status]" {
		t.Errorf("status bar ran the binary with %s, want [status]", got)
	}

	// The pane-died hook is a tmux command: run-shell -b "<format>".
	hook := value("set-hook -g pane-died ")
	const runShell = "run-shell -b "
	if !strings.HasPrefix(hook, runShell) {
		t.Fatalf("pane-died hook = %q, want run-shell -b", hook)
	}
	cmd := expandFormat(t, tmuxUnquote(t, strings.TrimPrefix(hook, runShell)), map[string]string{
		"session_name": "s-1", "pane_dead_status": "3", "pane_dead_signal": "",
	})
	if got, want := runSh(cmd), "[hook][tmux][pane-died][s-1][3][]"; got != want {
		t.Errorf("pane-died hook ran the binary with %s, want %s", got, want)
	}

	// The client-focus hooks name the client's tty.
	for _, event := range []string{"client-focus-in", "client-focus-out"} {
		hook := value("set-hook -g " + event + " ")
		// Without -b, so that tmux runs them in order.
		const inOrder = "run-shell "
		if !strings.HasPrefix(hook, inOrder) || strings.HasPrefix(hook, runShell) {
			t.Fatalf("%s hook = %q, want run-shell without -b", event, hook)
		}
		cmd := expandFormat(t, tmuxUnquote(t, strings.TrimPrefix(hook, inOrder)), map[string]string{
			"client_tty": "/dev/ttys003",
		})
		if got, want := runSh(cmd), "[hook][tmux]["+event+"][/dev/ttys003]"; got != want {
			t.Errorf("%s hook ran the binary with %s, want %s", event, got, want)
		}
	}
}

// tmuxUnquote reads one double-quoted tmux string, as tmux's config parser
// does for the escapes Focus writes.
func tmuxUnquote(t *testing.T, s string) string {
	t.Helper()
	if len(s) < 2 || s[0] != '"' || s[len(s)-1] != '"' {
		t.Fatalf("%q is not one double-quoted string", s)
	}
	var b strings.Builder
	in := s[1 : len(s)-1]
	for i := 0; i < len(in); i++ {
		switch c := in[i]; c {
		case '\\':
			i++
			if i == len(in) {
				t.Fatalf("%q ends in a lone backslash", s)
			}
			b.WriteByte(in[i])
		case '"':
			t.Fatalf("%q holds an unescaped quote", s)
		case '$':
			t.Fatalf("%q holds an unescaped $, which tmux would expand", s)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// expandFormat expands a tmux format with only the escapes and plain
// #{name} variables Focus uses.
func expandFormat(t *testing.T, s string, vars map[string]string) string {
	t.Helper()
	var b strings.Builder
	for i := 0; i < len(s); i++ {
		if s[i] != '#' {
			b.WriteByte(s[i])
			continue
		}
		i++
		if i == len(s) {
			t.Fatalf("format %q ends in #", s)
		}
		switch s[i] {
		case '#', '}', ',':
			b.WriteByte(s[i])
		case '{':
			end := strings.IndexByte(s[i:], '}')
			if end < 0 {
				t.Fatalf("format %q: unclosed #{", s)
			}
			name := s[i+1 : i+end]
			v, ok := vars[name]
			if !ok {
				t.Fatalf("format %q uses #{%s}", s, name)
			}
			b.WriteString(v)
			i += end
		default:
			t.Fatalf("format %q: #%c would be expanded by tmux", s, s[i])
		}
	}
	return b.String()
}

func TestRenderConfigErrors(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*Settings)
		want string
	}{
		{"relative binary", func(s *Settings) { s.Focus = "bin/focus" }, "not absolute"},
		{"newline in path", func(s *Settings) { s.Focus = "/a\nb/focus" }, "newline"},
		{"paren in path", func(s *Settings) { s.Focus = "/a (copy)/focus" }, `")"`},
		{"zero window", func(s *Settings) { s.DetachWindowMS = 0 }, "at least 1 ms"},
		{"unknown key", func(s *Settings) { s.DetachKey = "hyper-x" }, "unknown detach key"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := defaultSettings()
			tc.edit(&s)
			_, err := RenderConfig(s)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("RenderConfig = %v, want an error with %q", err, tc.want)
			}
		})
	}
}

func TestTmuxKey(t *testing.T) {
	for in, want := range map[string]string{
		"ctrl-]":   "C-]",
		"Ctrl-]":   "C-]",
		"ctrl-g":   "C-g",
		"ctrl-z":   "C-z",
		`ctrl-\`:   `'C-\'`,
		"ctrl-^":   "C-^",
		"ctrl-_":   "C-_",
		"alt-x":    "M-x",
		"alt-1":    "M-1",
		"f1":       "F1",
		"F12":      "F12",
		" ctrl-] ": "C-]",
	} {
		got, err := TmuxKey(in)
		if err != nil || got != want {
			t.Errorf("TmuxKey(%q) = %q, %v; want %q", in, got, err, want)
		}
	}
	// Ctrl-H, Ctrl-I, Ctrl-J and Ctrl-M are the same bytes as Backspace,
	// Tab, newline and Enter, so a root binding would take those keys too.
	for _, in := range []string{"ctrl-h", "ctrl-i", "ctrl-j", "ctrl-m", "Ctrl-M"} {
		_, err := TmuxKey(in)
		if err == nil || !strings.Contains(err.Error(), "same byte as") {
			t.Errorf("TmuxKey(%q) = %v, want a same-byte error", in, err)
		}
	}
	for _, in := range []string{"", "ctrl-c", "C-]", "ctrl-", "ctrl-[", "ctrl-]]", "alt-", "alt-]", "f0", "f13", "f", "x", "]", "shift-a", "ctrl-alt-x"} {
		if got, err := TmuxKey(in); err == nil {
			t.Errorf("TmuxKey(%q) = %q, want an error", in, got)
		}
	}
}

func TestShellQuote(t *testing.T) {
	for in, want := range map[string]string{
		"/usr/bin/focus":  "'/usr/bin/focus'",
		"/My Tools/focus": "'/My Tools/focus'",
		"/it's/focus":     `'/it'\''s/focus'`,
		"":                "''",
	} {
		if got := shellQuote(in); got != want {
			t.Errorf("shellQuote(%q) = %s, want %s", in, got, want)
		}
	}
}
