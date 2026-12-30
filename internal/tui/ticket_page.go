package tui

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"strings"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// The ticket page (FR-052): a ticket's details, read-only, over the whole body
// of the Project view. It is a pane of that view, which takes the place of the
// others while it is open, so what is under it stays as it was. Everything on it
// comes from the store, which keeps each ticket as the last refresh read it.

// The page's fixed texts.
const (
	NoDescriptionText = "This ticket has no description."
	// CommentsText is the page's last line (FR-052, FR-009).
	CommentsText = "Comments aren't shown here. The agent gets them at dispatch."
	NotKnownText = "not known"
)

// ticketPage is the page's state.
type ticketPage struct {
	// t is the ticket as last read, which stays when it leaves the list.
	t store.Ticket
	// listed says that the backlog's list has the ticket's row now, and open
	// that the backlog has the ticket, which a filter can hide. starting says
	// that it is being dispatched.
	listed, open, starting bool
	// before are the keys of the tickets above it when the list last had it,
	// for its place after it has gone.
	before []string

	// description is the description as drawn in width columns.
	description []string
	body        string
	width       int
	// slow is the view's slowText.
	slow slowText
}

// slowText are the descriptions, by their hash, that took too long to render.
// None is tried again while Focus runs, at any width: it would hold up the UI
// each time, and leave one more rendering that can't be stopped.
type slowText map[[sha256.Size]byte]bool

// ticketRowKey is the key of ticket t's row.
func ticketRowKey(t store.Ticket) string { return fmt.Sprintf("ticket:%s#%d", t.Repo, t.Number) }

// newTicketPane is the page's pane, which takes the view's body while the page is
// open.
func (v *ProjectView) newTicketPane() *Pane {
	return &Pane{Hidden: func() bool { return v.ticket == nil }, Pages: []*Page{{
		Title: "Ticket",
		Tab: func() Tab {
			if v.ticket == nil {
				return Tab{Name: "Ticket", Count: -1}
			}
			return Tab{Name: fmt.Sprintf("Ticket #%d", v.ticket.t.Number), Count: -1}
		},
		Scroll:  &v.ticketScroll,
		Content: v.ticketContent,
		Status:  func(int) string { return v.ticketStatus() },
	}}}
}

// openTicket opens the page on ticket t, at its top.
func (v *ProjectView) openTicket(t store.Ticket) {
	if v.slowText == nil {
		v.slowText = slowText{}
	}
	v.ticket = &ticketPage{t: t, slow: v.slowText}
	v.ticketScroll = Scroll{}
	v.followTicket()
}

// closeTicket closes the page, if it is open. What was under it shows again.
func (v *ProjectView) closeTicket() { v.ticket = nil }

// backlogList are the tickets of the Backlog tab's list, as filtered, and the
// index of each one's row.
func (v *ProjectView) backlogList() (tickets []ticketRow, rows []int) {
	for i, r := range v.lists[backlogPage].Rows() {
		if t, ok := r.(ticketRow); ok {
			tickets, rows = append(tickets, t), append(rows, i)
		}
	}
	return tickets, rows
}

// followTicket brings the page up to date with the list, and keeps the list's
// selection on the ticket shown, where Esc goes back to. A ticket that has gone
// keeps what was last read of it, and the selection is then near its place.
func (v *ProjectView) followTicket() {
	p := v.ticket
	if p == nil {
		return
	}
	tickets, rows := v.backlogList()
	key := ticketRowKey(p.t)
	p.listed, p.open, p.starting = false, false, false
	for i, r := range tickets {
		if r.Key() != key {
			continue
		}
		p.t, p.listed, p.open, p.starting = r.t, true, true, r.starting
		p.before = p.before[:0]
		for _, b := range tickets[:i] {
			p.before = append(p.before, b.Key())
		}
		v.lists[backlogPage].Select(rows[i])
		return
	}
	id := dispatchTicket{id: tracker.TicketID{Repo: p.t.Repo, Number: p.t.Number}}
	p.open = !v.notInConfig() && backlogIndex(v.backlogTickets(), id) >= 0
}

// place is where the ticket is among tickets, or, once it has gone, the place of
// the one that came after it.
func (p *ticketPage) place(tickets []ticketRow) int {
	at := map[string]int{}
	for i, r := range tickets {
		at[r.Key()] = i
	}
	if i, ok := at[ticketRowKey(p.t)]; ok {
		return i
	}
	for i := len(p.before) - 1; i >= 0; i-- {
		if j, ok := at[p.before[i]]; ok {
			return j + 1
		}
	}
	return 0
}

// ticketActions move from one ticket's page to another's.
func (v *ProjectView) ticketActions() []Action {
	in := []ViewID{Project}
	// On the page, whose header names the ticket, the hint line has little room.
	short := func(hint string) func() string {
		return func() string {
			if v.ticket == nil {
				return ""
			}
			return hint
		}
	}
	return []Action{
		{Name: "next-ticket", Views: in, Keys: []string{"]"}, Hint: "next ticket", HintNow: short("next"), Run: func(m *Model) tea.Cmd { return v.stepTicket(m, 1) }},
		{Name: "prev-ticket", Views: in, Keys: []string{"["}, Hint: "previous ticket", HintNow: short("previous"), Run: func(m *Model) tea.Cmd { return v.stepTicket(m, -1) }},
	}
}

// stepTicket shows the next ticket of the list, or the one before when delta is
// -1. It stops at the ends.
func (v *ProjectView) stepTicket(m *Model, delta int) tea.Cmd {
	p := v.ticket
	if p == nil {
		m.Inform(v.there(backlogPage, v.text("Open a ticket with {peek} first, to go from one to the next")))
		return nil
	}
	tickets, _ := v.backlogList()
	to, where := p.place(tickets), "after"
	if delta < 0 {
		where = "before"
	}
	if delta < 0 || p.listed {
		to += delta
	}
	if to < 0 || to >= len(tickets) {
		m.Inform(fmt.Sprintf("There is no ticket %s #%d in the list", where, p.t.Number))
		return nil
	}
	v.openTicket(tickets[to].t)
	return nil
}

// dispatchShown opens the dispatch picker on the page's ticket. One that has left
// the backlog may be closed or have a session, so it isn't dispatched from here.
func (v *ProjectView) dispatchShown(m *Model) tea.Cmd {
	p := v.ticket
	if !p.open {
		m.Inform(fmt.Sprintf("#%d is no longer in the backlog, so it can't be dispatched from here", p.t.Number))
		return nil
	}
	return v.openPicker(m, dispatchTicket{id: tracker.TicketID{Repo: p.t.Repo, Number: p.t.Number}, title: p.t.Title}, "", false)
}

// ticketHints are the page's keys, most used first.
func (v *ProjectView) ticketHints() []string {
	var out []string
	if v.ticket.open && !v.ticket.starting {
		out = append(out, "dispatch")
	}
	out = append(out, "next-ticket", "prev-ticket", "back", "jump-next-blocked", "down", "up", "top", "bottom")
	return append(append(out, v.tabHints()...), "refresh", "command-line")
}

// goneText says that the ticket has left the list, empty while it is there.
func (p *ticketPage) goneText() string {
	switch {
	case p.listed:
		return ""
	case p.open:
		return fmt.Sprintf("#%d has gone from the list: it no longer matches the filter.", p.t.Number)
	}
	return fmt.Sprintf("#%d has gone from the list: it is no longer in the backlog. This is how it was last read.", p.t.Number)
}

// ticketStatus is what the page's header says: the ticket's place in the list, and
// which lines show when not all do.
func (v *ProjectView) ticketStatus() string {
	p := v.ticket
	if p == nil {
		return ""
	}
	var parts []string
	if p.listed {
		tickets, _ := v.backlogList()
		parts = append(parts, fmt.Sprintf("%d of %d", p.place(tickets)+1, len(tickets)))
	}
	if p.starting {
		parts = append(parts, "Starting…")
	}
	if s := v.ticketScroll; s.total > s.height && s.height > 0 {
		parts = append(parts, fmt.Sprintf("lines %d–%d of %d", s.offset+1, s.offset+s.height, s.total))
	}
	return styles.muted.Render(strings.Join(parts, " · "))
}

// ticketPinnedMin is the least height of the page in which the lines that don't
// scroll show.
const ticketPinnedMin = 6

// ticketContent draws the page: that the ticket has gone, when it has, then its
// fields and description, which scroll, and last that comments aren't shown.
func (v *ProjectView) ticketContent(width, height int) string {
	p := v.ticket
	if p == nil || width <= 0 || height <= 0 {
		return ""
	}
	var top, bottom []string
	if height >= ticketPinnedMin {
		if gone := p.goneText(); gone != "" {
			top = append(paint(styles.blocked, wrapText(gone, width)), "")
		}
		bottom = append([]string{""}, paint(styles.muted, wrapText(CommentsText, width))...)
		if len(top)+len(bottom) >= height {
			top, bottom = nil, nil
		}
	}
	lines := append(v.ticketFields(width), "")
	lines = append(lines, p.describe(width)...)
	room := height - len(top) - len(bottom)
	shown := v.ticketScroll.window(lines, room)
	for len(shown) < room {
		shown = append(shown, "")
	}
	return strings.Join(append(append(top, shown...), bottom...), "\n")
}

// ticketFields are the ticket's fields other than its description. All are text
// from outside Focus.
func (v *ProjectView) ticketFields(width int) []string {
	t := v.ticket.t
	logins := make([]string, len(t.Assignees))
	for i, a := range t.Assignees {
		logins[i] = "@" + field(a)
	}
	labels := make([]string, len(t.Labels))
	for i, l := range t.Labels {
		labels[i] = field(l)
	}
	author, opened := NotKnownText, NotKnownText
	if a := field(t.Author); a != "" {
		author = "@" + a
	}
	if !t.Created.IsZero() {
		opened = age(max(v.opts.Now().Sub(t.Created), 0)) + " ago"
	}
	lines := append(paint(styles.hintKey, wrapText(orDefault(field(t.Title), "Untitled"), width)), "")
	for _, f := range [][2]string{
		{"Repository", orDefault(field(t.Repo), NotKnownText)},
		{"Labels", orDefault(strings.Join(labels, ", "), "none")},
		{"Author", author},
		{"Assignees", orDefault(strings.Join(logins, ", "), "nobody")},
		{"Opened", opened},
	} {
		lines = append(lines, wrapItem(styles.muted.Render(fmt.Sprintf("%-12s", f[0])), f[1], width)...)
	}
	return lines
}

// field is a ticket's field on one line, safe to draw. What stands for an
// ampersand in a description shows as it does there.
func field(s string) string {
	return oneLine(strings.ReplaceAll(strings.ToValidUTF8(s, "\ufffd"), string(ampersand), "\ufffd"))
}

// paint draws each of lines in style.
func paint(style lipgloss.Style, lines []string) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = style.Render(strings.TrimRight(l, " "))
	}
	return out
}

// describe is the ticket's description, rendered again only when it or the width
// has changed. One that can't be rendered shows as it is written.
func (p *ticketPage) describe(width int) []string {
	if p.description != nil && p.width == width && p.body == p.t.Body {
		return p.description
	}
	p.body, p.width = p.t.Body, width
	p.description = p.render(width)
	return p.description
}

func (p *ticketPage) render(width int) []string {
	none := paint(styles.muted, wrapText(NoDescriptionText, width))
	if strings.TrimSpace(p.body) == "" {
		return none
	}
	if hash := sha256.Sum256([]byte(p.body)); !p.slow[hash] {
		text, err := markdown(p.body, width)
		switch {
		case err == nil && text == "":
			return none // only comments, such as a template's
		case err == nil:
			return strings.Split(text, "\n")
		}
		if errors.Is(err, errMarkdownSlow) {
			p.slow[hash] = true
		}
	}
	return wrapText(strings.TrimRight(plainMarkdown(p.body), " \n"), width)
}

// markdown is renderMarkdown, which tests replace.
var markdown = renderMarkdown
