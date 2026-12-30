package tui

import (
	"context"
	"fmt"
	"slices"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/store"
)

// View is one page of the router: Projects, Project (with the peek panel
// beside it) or Diff (spec.md, Views). Each has a fixed pane layout
// (FR-027).
type View interface {
	// ID names the view.
	ID() ViewID
	// Title is the view's name in the status line, such as "Projects" or a
	// project's name.
	Title() string
	// Panes are the view's panes, left to right. The slice and its panes
	// stay the same for the life of the view.
	Panes() []*Pane
	// Actions are the view's own actions, which the registry adds to the
	// shell's.
	Actions() []Action
	// Hints names the actions the key hints show, most used first
	// (FR-028); their keys and hints come from the registry.
	Hints() []string
	// Load reads the view's data from the store. It runs off the UI
	// goroutine, so it reads only the store and fields that never change,
	// and returns the data for Show.
	Load(ctx context.Context, st *store.Store) (any, error)
	// Show applies what Load returned, on the UI goroutine.
	Show(data any)
}

// ShownView is a view with something to say once it has shown what Load
// returned, such as that the session selected has ended.
type ShownView interface {
	Shown(m *Model)
}

// Starter is a view with work to start when the TUI starts, such as the
// Projects view's first check of the tools and the config. Model.Init runs
// it.
type Starter interface {
	Start(m *Model) tea.Cmd
}

// Receiver is a view that takes messages the shell doesn't handle, such as
// what its own commands found. The model passes every such message to each
// view that is a Receiver, on the UI goroutine.
type Receiver interface {
	Receive(m *Model, msg tea.Msg) tea.Cmd
}

// ProjectShower is a view that shows one project, which the Projects view
// names each time it opens it.
type ProjectShower interface {
	ShowProject(name string)
}

// ProjectNamer is a view that knows the project it shows, and
// ProjectSelector one that lists projects. Going back from the first to the
// second selects that project, however the developer came to it.
type (
	ProjectNamer    interface{ Project() string }
	ProjectSelector interface{ SelectProject(name string) }
)

// SessionSelector is a view with a selected session, such as the Project
// view, whose D opens the Diff view on it.
type SessionSelector interface {
	SelectedSession() (store.Session, bool)
}

// GroupSelector is a view whose selection can be a ticket group's row, or the
// line over the Done sessions, and which can show something over its sessions.
// While it does, SelectedGroup says how to reach the sessions.
type GroupSelector interface {
	SelectedGroup() (advice string, ok bool)
}

// PageTurner is a view that hears when Tab or Shift-Tab showed another page of
// one of its panes, as the Project view does, whose panel then closes.
type PageTurner interface {
	PageTurned(m *Model)
}

// Clearer is a view with something Esc clears before it goes back, such as
// the Project view's filter. Clear reports whether it cleared anything; when
// it did, the view stays.
type Clearer interface {
	Clear(m *Model) bool
}

// Pane is one pane of a view's layout. It has one page or more, and Tab
// and Shift-Tab move between them (FR-027).
type Pane struct {
	Pages []*Page
	// Weight is the pane's share of the view's width; zero counts as one.
	Weight int
	// Hidden leaves the pane out of the layout while it returns true, as a panel
	// that is closed; nil always shows it. One pane of a view always shows.
	Hidden func() bool
	page   int
}

// Page returns the page the pane shows.
func (p *Pane) Page() *Page {
	if len(p.Pages) == 0 {
		return nil
	}
	return p.Pages[p.page]
}

// PageIndex returns the index of the page the pane shows.
func (p *Pane) PageIndex() int { return p.page }

// ShowPage shows the page at index i.
func (p *Pane) ShowPage(i int) { p.page = i }

// Turn moves to the next page, or back when delta is negative, wrapping
// around.
func (p *Pane) Turn(delta int) {
	if n := len(p.Pages); n > 0 {
		p.page = ((p.page+delta)%n + n) % n
	}
}

func (p *Pane) hidden() bool { return p.Hidden != nil && p.Hidden() }

// weight is the pane's share of the width, none while it is hidden.
func (p *Pane) weight() int {
	if p.hidden() {
		return 0
	}
	return max(p.Weight, 1)
}

// firstShown is the index of the first of panes that isn't hidden.
func firstShown(panes []*Pane) int {
	return max(slices.IndexFunc(panes, func(p *Pane) bool { return !p.hidden() }), 0)
}

// shownPanes is how many of panes aren't hidden.
func shownPanes(panes []*Pane) int {
	n := 0
	for _, p := range panes {
		if !p.hidden() {
			n++
		}
	}
	return n
}

// Page is one page of a pane: a list, or other content.
type Page struct {
	Title string
	// Tab is what the pane's header shows for the page in place of Title, read
	// each time it is drawn. Either every page of a pane has one or none does.
	Tab func() Tab
	// List is the page's list, which the motions and search act on.
	List *List
	// Above draws what sits above the list, such as a panel of problems, in
	// width columns and at most height lines; empty when there is nothing.
	// The list takes the lines left.
	Above func(width, height int) string
	// Content draws the page when it has no list.
	Content func(width, height int) string
	// Scroll is where Content is scrolled to, which the motions and the mouse
	// wheel move; nil for content that doesn't scroll.
	Scroll *Scroll
	// Status is what the pane's header shows after the page titles while
	// the page is shown, such as an active filter or a stale list, in room
	// columns; what is wider is cut. Nil or empty shows nothing.
	Status func(room int) string
}

// Scroll is the part of a long text that shows: height of its total lines, from
// offset on, as last drawn.
type Scroll struct{ offset, height, total int }

// Move scrolls by delta lines, stopping at either end.
func (s *Scroll) Move(delta int) { s.offset = max(0, min(s.offset+delta, s.total-s.height)) }

// window is the part of lines that shows in height lines, with the end of a text
// that got shorter still in sight.
func (s *Scroll) window(lines []string, height int) []string {
	s.height, s.total = max(height, 0), len(lines)
	s.Move(0)
	return lines[s.offset:min(s.offset+s.height, s.total)]
}

// Tab is a page's place in its pane's header: "1 Running (9) ◆5".
type Tab struct {
	// Key is the key that shows the page, as hints show it; empty for none.
	Key string
	// Name is the page's name, and Short what stands for it where the header
	// is narrow and another page shows.
	Name, Short string
	// Count is how many the page holds, negative while that isn't known.
	Count int
	// Badge is how many of them need the developer; zero shows no badge.
	Badge int
}

// badgeMark starts a tab's badge, so that it reads without colour too. It is
// the mark of a Blocked session's row.
const badgeMark = "◆"

// tabForm is what a header shows of its tabs. The badges always show.
type tabForm struct {
	keys, counts bool
	// tight leaves out the spaces beside the lines between the tabs.
	tight bool
	// others is how the pages that don't show are named; the one that shows
	// keeps its name.
	others func(Tab) string
}

// tabForms are the forms of a header's tabs, from the widest: the counts go
// first, then the other tabs' names, then the spaces between the tabs. The keys
// go only when the ones in keymap.toml are too wide even for that, so that the
// badges stay.
var tabForms = []tabForm{
	{keys: true, counts: true, others: func(t Tab) string { return t.Name }},
	{keys: true, others: func(t Tab) string { return t.Name }},
	{keys: true, others: func(t Tab) string { return t.Short }},
	{keys: true, others: func(Tab) string { return "" }},
	{keys: true, tight: true, others: func(Tab) string { return "" }},
	{others: func(t Tab) string { return t.Short }},
}

// render draws the tab in form f, lit when its page shows.
func (t Tab) render(f tabForm, shown bool) string {
	var words []string
	add := func(show bool, word string) {
		if show && word != "" {
			words = append(words, word)
		}
	}
	name, style := t.Name, styles.pageOn
	if !shown {
		name, style = f.others(t), styles.pageOff
	}
	if name == "" && t.Key == "" {
		name = t.Short // something has to stand for it
	}
	add(f.keys, t.Key)
	add(true, name)
	add(f.counts && t.Count >= 0, fmt.Sprintf("(%d)", t.Count))
	var parts []string
	if len(words) > 0 {
		parts = append(parts, style.Render(strings.Join(words, " ")))
	}
	if t.Badge > 0 {
		parts = append(parts, styles.blocked.Render(fmt.Sprintf("%s%d", badgeMark, t.Badge)))
	}
	return strings.Join(parts, " ")
}

// above returns the page's lines above its list, at most height of them.
func (pg *Page) above(width, height int) []string {
	if pg.List == nil || pg.Above == nil {
		return nil
	}
	s := pg.Above(width, height)
	if s == "" {
		return nil
	}
	lines := strings.Split(s, "\n")
	if len(lines) > height {
		lines = lines[:height]
	}
	return lines
}

// paneChrome is what a pane's border, padding and header take: four
// columns (a border and a space each side), and three lines (the borders
// and the header). The content starts paneLeft columns and paneTop lines
// into the pane.
const (
	paneChromeW = 4
	paneChromeH = 3
	paneLeft    = 2
	paneTop     = 2
)

// render draws the pane in width columns and height lines, the border
// lit when it has the focus.
func (p *Pane) render(width, height int, focused bool) string {
	innerW, innerH := max(width-paneChromeW, 0), max(height-paneChromeH, 0)
	body := ""
	if pg := p.Page(); pg != nil {
		switch {
		case pg.List != nil:
			above := pg.above(innerW, innerH)
			body = pg.List.Render(innerW, innerH-len(above))
			if len(above) > 0 {
				body = strings.Join(append(above, body), "\n")
			}
		case pg.Content != nil:
			body = pg.Content(innerW, innerH)
		}
	}
	lines := strings.Split(body, "\n")
	if len(lines) > innerH {
		lines = lines[:innerH]
	}
	for i, l := range lines {
		lines[i] = ansi.Truncate(l, innerW, "")
	}
	content := p.header(innerW) + "\n" + strings.Join(lines, "\n")
	border := styles.border
	if focused {
		border = styles.borderFocused
	}
	return border.Width(width).Height(height).MaxHeight(height).Render(content)
}

// header is the pane's first line: its page titles, the shown one lit, and
// the shown page's status.
func (p *Pane) header(width int) string {
	line := p.titles(width)
	if pg := p.Page(); pg != nil && pg.Status != nil {
		if status := pg.Status(p.statusRoom(width)); status != "" {
			line += strings.Repeat(" ", statusGap) + status
		}
	}
	return ansi.Truncate(line, width, "…")
}

// statusGap is the space between the page titles and the page's status.
const statusGap = 2

// statusRoom is how many of width columns the header leaves for the status.
func (p *Pane) statusRoom(width int) int {
	return max(width-lipgloss.Width(p.titles(width))-statusGap, 0)
}

// titles are the header's page titles, the shown one lit. Tabs take the widest
// form that fits in width columns, or else the narrowest there is.
func (p *Pane) titles(width int) string {
	if pg := p.Page(); pg != nil && pg.Tab != nil {
		best := ""
		for _, f := range tabForms {
			line := p.tabs(f)
			if lipgloss.Width(line) <= width {
				return line
			}
			if best == "" || lipgloss.Width(line) < lipgloss.Width(best) {
				best = line
			}
		}
		return best
	}
	titles := make([]string, len(p.Pages))
	for i, pg := range p.Pages {
		if i == p.page {
			titles[i] = styles.pageOn.Render(pg.Title)
		} else {
			titles[i] = styles.pageOff.Render(pg.Title)
		}
	}
	return strings.Join(titles, styles.muted.Render(" │ "))
}

// tabs are the pane's tabs in form f.
func (p *Pane) tabs(f tabForm) string {
	tabs := make([]string, len(p.Pages))
	for i, pg := range p.Pages {
		tabs[i] = pg.Tab().render(f, i == p.page)
	}
	line := " │ "
	if f.tight {
		line = "│"
	}
	return strings.Join(tabs, styles.muted.Render(line))
}

// paneWidths splits width between the panes shown by weight, the last of them
// taking what rounding leaves. A hidden pane gets none.
func paneWidths(panes []*Pane, width int) []int {
	total, last := 0, 0
	for i, p := range panes {
		total += p.weight()
		if !p.hidden() {
			last = i
		}
	}
	out := make([]int, len(panes))
	left := width
	for i, p := range panes {
		if i == last {
			out[i] = left
			break
		}
		out[i] = width * p.weight() / total
		left -= out[i]
	}
	return out
}

// placeholder is a view that a later task fills in: its panes, and text
// saying what will be there.
type placeholder struct {
	id    ViewID
	title string
	panes []*Pane
	hints []string
}

func (v *placeholder) ID() ViewID                                      { return v.id }
func (v *placeholder) Title() string                                   { return v.title }
func (v *placeholder) Panes() []*Pane                                  { return v.panes }
func (v *placeholder) Actions() []Action                               { return nil }
func (v *placeholder) Hints() []string                                 { return v.hints }
func (v *placeholder) Load(context.Context, *store.Store) (any, error) { return nil, nil }
func (v *placeholder) Show(any)                                        {}

// ShowProject names the project the placeholder Project view stands for,
// so the path through the views reads Projects › <name>.
func (v *placeholder) ShowProject(name string) {
	if v.id == Project && name != "" {
		v.title = name
	}
}

// textPage is a page of fixed, muted text.
func textPage(title, text string) *Page {
	return &Page{Title: title, Content: func(width, height int) string {
		return styles.muted.Render(lipgloss.Wrap(text, width, ""))
	}}
}

// PlaceholderViews returns the router's three views as the shell ships
// them; the tasks that build each view replace them.
func PlaceholderViews() []View {
	return []View{
		&placeholder{id: Projects, title: "Projects",
			panes: []*Pane{{Pages: []*Page{textPage("Projects", "Your projects will show here, with their counts.")}}},
			hints: []string{"down", "up", "search", "command-line", "quit"}},
		&placeholder{id: Project, title: "Project",
			panes: []*Pane{
				{Weight: 3, Pages: []*Page{
					textPage("Sessions", "The project's sessions will show here, blocked first."),
					textPage("Backlog", "The project's backlog will show here."),
				}},
				{Weight: 2, Pages: []*Page{textPage("Peek", "The selected session's latest output will show here.")}},
			},
			hints: []string{"next-page", "next-pane", "zoom", "back", "command-line"}},
		&placeholder{id: Diff, title: "Diff",
			panes: []*Pane{
				{Weight: 1, Pages: []*Page{textPage("Files", "The changed files will show here.")}},
				{Weight: 3, Pages: []*Page{textPage("Changes", "The selected file's hunks will show here.")}},
			},
			hints: []string{"next-pane", "zoom", "back", "command-line"}},
	}
}
