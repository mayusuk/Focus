package tui

import (
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
)

// ShellActions returns the shell's own actions: the motions and search on
// any list, the command line, help, pages, panes and zoom, going back, and
// quitting. The views add theirs.
func ShellActions() []Action {
	inHelp := []ViewID{Help}
	// The overlays that are lists.
	inLists := []ViewID{Link, Help}
	return []Action{
		{Name: "down", Overlays: inLists, Keys: []string{"j", "down"}, Hint: "down", Run: func(m *Model) tea.Cmd {
			return m.move(func(l *List) { l.Move(1) }, func(s *Scroll) { s.Move(1) })
		}},
		{Name: "up", Overlays: inLists, Keys: []string{"k", "up"}, Hint: "up", Run: func(m *Model) tea.Cmd {
			return m.move(func(l *List) { l.Move(-1) }, func(s *Scroll) { s.Move(-1) })
		}},
		{Name: "top", Overlays: inLists, Keys: []string{"g g", "home"}, Hint: "top", Run: func(m *Model) tea.Cmd {
			return m.move(func(l *List) { l.Select(0) }, func(s *Scroll) { s.Move(-s.total) })
		}},
		{Name: "bottom", Overlays: inLists, Keys: []string{"G", "end"}, Hint: "bottom", Run: func(m *Model) tea.Cmd {
			return m.move(func(l *List) { l.Select(l.Len() - 1) }, func(s *Scroll) { s.Move(s.total) })
		}},
		{Name: "search", Overlays: inLists, Keys: []string{"/"}, Hint: "search", Run: (*Model).openSearch},
		{Name: "search-next", Overlays: inLists, Keys: []string{"n"}, Hint: "next match", Run: func(m *Model) tea.Cmd {
			return m.findNext(true)
		}},
		{Name: "search-prev", Overlays: inLists, Keys: []string{"N"}, Hint: "previous match", Run: func(m *Model) tea.Cmd {
			return m.findNext(false)
		}},
		{Name: "command-line", Overlays: inHelp, Keys: []string{":"}, Hint: "command", Run: (*Model).openCommandLine},
		// The key that opens help closes it too.
		{Name: "help", Overlays: []ViewID{Picker, Link, Help}, Keys: []string{"?"}, Hint: "help", Run: (*Model).toggleHelp},
		{Name: "close-help", Views: inHelp, Keys: []string{"q", "esc", "ctrl+c"}, Hint: "close help", Run: (*Model).closeHelp},
		{Name: "next-page", Keys: []string{"tab"}, Hint: "next page", Run: func(m *Model) tea.Cmd {
			return m.turnPage(1)
		}},
		{Name: "prev-page", Keys: []string{"shift+tab"}, Hint: "previous page", Run: func(m *Model) tea.Cmd {
			return m.turnPage(-1)
		}},
		{Name: "next-pane", Keys: []string{"ctrl+w"}, Hint: "next pane", Run: (*Model).nextPane},
		{Name: "zoom", Keys: []string{"z"}, Hint: "zoom", Run: (*Model).toggleZoom},
		{Name: "back", Views: []ViewID{Project, Diff}, Keys: []string{"esc"}, Hint: "back", Run: func(m *Model) tea.Cmd {
			if c, ok := m.Current().(Clearer); ok && c.Clear(m) {
				return nil
			}
			cmd, ok := m.Back()
			if !ok {
				m.Inform("This is the first view")
			}
			return cmd
		}},
		// Quitting leaves every session running: tmux owns them (SC-007).
		{Name: "quit", Keys: []string{"q"}, KeyViews: []ViewID{Projects}, Hint: "quit", Run: func(m *Model) tea.Cmd {
			return tea.Quit
		}},
	}
}

// move applies a motion to the focused pane: to its list, or to its text when
// that scrolls.
func (m *Model) move(list func(*List), text func(*Scroll)) tea.Cmd {
	if l := m.FocusedList(); l != nil {
		list(l)
	} else if s := m.focusedScroll(); s != nil {
		text(s)
	}
	return nil
}

// openSearch opens the / line, which searches the focused list.
func (m *Model) openSearch() tea.Cmd {
	if m.FocusedList() == nil {
		m.Inform("There is no list to search in this pane")
		return nil
	}
	return m.StartInput(Prompt{Label: "/", OnSubmit: func(m *Model, text string) tea.Cmd {
		if text == "" {
			return nil
		}
		m.query = text
		return m.findNext(true)
	}})
}

// findNext selects the next row matching the last search, or the one
// before.
func (m *Model) findNext(forward bool) tea.Cmd {
	if m.query == "" {
		m.Inform(m.keys().Text(m.scope(), "Nothing searched yet: press {search} to search"))
		return nil
	}
	l := m.FocusedList()
	if l == nil {
		m.Inform("There is no list to search in this pane")
		return nil
	}
	i, ok := l.Find(m.query, forward)
	if !ok {
		m.Fail(fmt.Sprintf("No match for “%s”", m.query))
		return nil
	}
	l.Select(i)
	return nil
}

// openCommandLine opens the : line, which runs an action by its name and
// completes names with Tab (plan.md decision 12).
func (m *Model) openCommandLine() tea.Cmd {
	return m.StartInput(Prompt{Label: ":", OnSubmit: (*Model).runCommand, Complete: (*Model).completeCommand})
}

// commandScope is where the command line runs actions: the current view, or
// from help, what help was opened over.
func (m *Model) commandScope() ViewID {
	if h, ok := m.overlay.(*help); ok {
		return h.of
	}
	return m.Current().ID()
}

// runCommand runs the action named on the command line. From help it closes
// help first, so the action finds the view, or the picker, as it was.
func (m *Model) runCommand(text string) tea.Cmd {
	name := strings.TrimSpace(text)
	if name == "" {
		return nil
	}
	a, ok := m.reg.Action(name)
	if !ok {
		m.Fail(fmt.Sprintf("No action called “%s”", name))
		return nil
	}
	if scope := m.commandScope(); !a.WorksIn(scope) {
		where := "the " + m.Current().Title() + " view"
		if scope.isOverlay() {
			where = scope.where()
		}
		m.Fail(fmt.Sprintf("“%s” doesn't work in %s", name, where))
		return nil
	}
	m.closeHelp()
	return a.Run(m)
}

// completeCommand completes an action's name: the whole name when one
// starts with the text, and the part they share when several do, which
// the status line lists.
func (m *Model) completeCommand(text string) string {
	prefix := strings.TrimSpace(text)
	var names []string
	for _, n := range m.reg.Names(m.commandScope()) {
		if strings.HasPrefix(n, prefix) {
			names = append(names, n)
		}
	}
	switch len(names) {
	case 0:
		m.Fail(fmt.Sprintf("No action starts with “%s”", prefix))
		return text
	case 1:
		return names[0]
	}
	m.Inform(strings.Join(names, "  "))
	shared := names[0]
	for _, n := range names[1:] {
		for !strings.HasPrefix(n, shared) {
			shared = shared[:len(shared)-1]
		}
	}
	return shared
}

// turnPage moves the focused pane to its next page, or back.
func (m *Model) turnPage(delta int) tea.Cmd {
	p := m.FocusedPane()
	if len(p.Pages) < 2 {
		m.Inform("This pane has one page")
		return nil
	}
	p.Turn(delta)
	if t, ok := m.Current().(PageTurner); ok {
		t.PageTurned(m)
	}
	return nil
}

// nextPane moves the focus to the next pane, wrapping around. A zoomed
// view stays zoomed, on the newly focused pane.
func (m *Model) nextPane() tea.Cmd {
	v := m.Current()
	panes := v.Panes()
	if shownPanes(panes) < 2 {
		m.Inform("This view has one pane")
		return nil
	}
	at := (m.focused(v) + 1) % len(panes)
	for panes[at].hidden() {
		at = (at + 1) % len(panes)
	}
	m.focus[v.ID()] = at
	return nil
}

// toggleZoom zooms the focused pane to the whole view, or back (FR-027).
func (m *Model) toggleZoom() tea.Cmd {
	v := m.Current()
	if shownPanes(v.Panes()) < 2 {
		m.Inform("This view has one pane")
		return nil
	}
	m.zoom[v.ID()] = !m.zoom[v.ID()]
	return nil
}
