package tmux

import (
	_ "embed"
	"fmt"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/mayusuk/focus/internal/config"
)

//go:embed tmux.conf.tmpl
var configText string

var configTemplate = template.Must(template.New("tmux.conf").Parse(configText))

// Settings are what the rendered config depends on.
type Settings struct {
	// Focus is the absolute path of the focus binary, which the status bar,
	// the pane-died hook and the client-focus hooks run.
	Focus string
	// DetachWindowMS is how soon a second Ctrl-C must follow the first to
	// detach ([attached] detach_window_ms).
	DetachWindowMS int
	// DetachKey is the backup detach key in config form, such as "ctrl-]"
	// ([attached] detach_key).
	DetachKey string
}

// RenderConfig returns the private server's tmux config for s.
func RenderConfig(s Settings) (string, error) {
	if !filepath.IsAbs(s.Focus) {
		return "", fmt.Errorf("the focus binary path %q is not absolute", s.Focus)
	}
	// A newline would end the tmux command, and #(...) in the status bar
	// ends at the first ")", which tmux has no way to escape.
	if strings.ContainsAny(s.Focus, "\n\r\x00)") {
		return "", fmt.Errorf("the focus binary path %q holds a newline or a \")\", which tmux can't run", s.Focus)
	}
	if s.DetachWindowMS < 1 {
		return "", fmt.Errorf("the detach window is %d ms; it must be at least 1 ms", s.DetachWindowMS)
	}
	key, err := TmuxKey(s.DetachKey)
	if err != nil {
		return "", err
	}

	// The focus command goes through three parsers: tmux's config parser
	// (a double-quoted string), tmux's format expansion (#(...) and
	// run-shell expand formats), then sh -c.
	focus := formatEscape(shellQuote(s.Focus))
	paneDied := focus + " hook tmux pane-died '#{session_name}' '#{pane_dead_status}' '#{pane_dead_signal}'"
	// The client-focus-* hooks carry the client's tty, which is the TUI's
	// when the TUI's terminal is attached (FINDINGS, internal/host/tmux).
	//
	// They run without -b, so tmux waits for each before it runs the next:
	// two quick focus changes are recorded in the order they happened. tmux
	// may show the output or the failure of a command it runs, so both are
	// dropped here; focus hook logs its failures in focus.log.
	const quiet = " >/dev/null 2>&1 || :"
	focusIn := focus + " hook tmux client-focus-in '#{client_tty}'" + quiet
	focusOut := focus + " hook tmux client-focus-out '#{client_tty}'" + quiet

	var b strings.Builder
	err = configTemplate.Execute(&b, struct {
		StatusRight string
		WindowMS    int
		WindowS     string // the same in seconds, for run-shell -d
		DetachKey   string
		PaneDied    string
		FocusIn     string
		FocusOut    string
	}{
		StatusRight: tmuxQuote("#(" + focus + " status)"),
		WindowMS:    s.DetachWindowMS,
		WindowS:     fmt.Sprintf("%d.%03d", s.DetachWindowMS/1000, s.DetachWindowMS%1000),
		DetachKey:   key,
		// The hook's value is a tmux command, parsed when the hook runs, so
		// run-shell's argument is quoted once for it and once for this file.
		PaneDied: tmuxQuote("run-shell -b " + tmuxQuote(paneDied)),
		FocusIn:  tmuxQuote("run-shell " + tmuxQuote(focusIn)),
		FocusOut: tmuxQuote("run-shell " + tmuxQuote(focusOut)),
	})
	return b.String(), err
}

// TmuxKey translates a key from Focus's config form ("ctrl-]", "alt-x",
// "f12") into tmux's ("C-]", "M-x", "F12"), quoted for a tmux config file
// where it needs to be. A key that config.CheckDetachKey refuses is an error.
func TmuxKey(key string) (string, error) {
	if err := config.CheckDetachKey(key); err != nil {
		return "", err
	}
	k := strings.ToLower(strings.TrimSpace(key))
	if k == `ctrl-\` {
		// Single quotes keep the backslash literal in a tmux config.
		return `'C-\'`, nil
	}
	if c, ok := strings.CutPrefix(k, "ctrl-"); ok {
		return "C-" + c, nil
	}
	if c, ok := strings.CutPrefix(k, "alt-"); ok {
		return "M-" + c, nil
	}
	return strings.ToUpper(k), nil // f1 to f12
}

// shellQuote quotes s as one word for sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// formatEscape keeps tmux's format expansion from reading s: "#" becomes
// "##", and "}", which would end the #(...) early, becomes "#}".
func formatEscape(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch r {
		case '#', '}':
			b.WriteByte('#')
		}
		b.WriteRune(r)
	}
	return b.String()
}

// tmuxQuote quotes s as a double-quoted string in a tmux config file or
// command, where a backslash escapes and "$" expands an environment variable.
func tmuxQuote(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, `$`, `\$`)
	return `"` + r.Replace(s) + `"`
}
