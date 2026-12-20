package tui

import (
	"fmt"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/rules"
)

// TestGolden snapshots the shell, as plain text, at 80×24 and 160×48: each
// placeholder view over a seeded store, the command line being typed, an
// error, and a zoomed pane. Run with -update to rewrite the snapshots in
// testdata.
func TestGolden(t *testing.T) {
	st := newStore(t)
	addSession(t, st, "api", rules.Blocked, rules.Question)
	addSession(t, st, "api", rules.Blocked, rules.Permission)
	addSession(t, st, "api", rules.Failed, 0)
	addSession(t, st, "web", rules.ReadyForReview, 0)
	addSession(t, st, "web", rules.ReadyForReview, 0)

	for _, tc := range []struct {
		name string
		set  func(m *Model)
	}{
		{"projects", func(m *Model) {}},
		{"project", func(m *Model) { m.Open(Project) }},
		{"project-zoomed", func(m *Model) {
			m.Open(Project)
			m.Update(keyMsg("ctrl+w"))
			m.Update(keyMsg("z"))
		}},
		{"diff", func(m *Model) {
			m.Open(Project)
			m.Open(Diff)
		}},
		{"command-line", func(m *Model) {
			m.Update(keyMsg(":"))
			for _, r := range "zo" {
				m.Update(keyMsg(string(r)))
			}
		}},
		{"error", func(m *Model) {
			m.Update(keyMsg(":"))
			for _, r := range "nope" {
				m.Update(keyMsg(string(r)))
			}
			m.Update(keyMsg("enter"))
		}},
		{"list", nil},
	} {
		for _, size := range [][2]int{{80, 24}, {160, 48}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				opts := Options{Store: st}
				if tc.set == nil {
					v := newListView(Projects, 30)
					v.list.Select(3)
					opts.Views = []View{v}
				}
				m := newModel(t, opts)
				m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				if tc.set != nil {
					tc.set(m)
				}
				m.Update(m.reload(false)())
				out := ansi.Strip(m.Render())
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// checkSize checks the screen fills width columns and height lines, no
// more.
func checkSize(t *testing.T, screen string, width, height int) {
	t.Helper()
	lines := splitLines(screen)
	if len(lines) != height {
		t.Errorf("the screen has %d lines, want %d", len(lines), height)
	}
	for i, l := range lines {
		if w := ansi.StringWidth(l); w > width {
			t.Errorf("line %d is %d columns, more than %d: %q", i, w, width, l)
		}
	}
}

func splitLines(s string) []string {
	var out []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			out = append(out, s[start:i])
			start = i + 1
		}
	}
	return append(out, s[start:])
}
