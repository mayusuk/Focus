package tui

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
)

// A session row's columns, left to right (FR-011). State and ticket always
// show; the others drop from the right as the width narrows. The summary
// comes before the branch, agent, model and origin, since it says more
// about where the session is.
const (
	colState = iota
	colTicket
	colPR
	colRepo
	colSummary
	colBranch
	colAgent
	colModel
	colOrigin
	numCols
)

// colCaps are the widest each column gets.
var colCaps = [numCols]int{
	colState:   30,
	colTicket:  48,
	colPR:      24,
	colRepo:    28,
	colSummary: 60,
	colAgent:   11,
	colModel:   20,
	colBranch:  24,
	colOrigin:  10,
}

const (
	// colGap is the space between two columns.
	colGap = 2
	// ticketMin is the least the ticket column gets beside the state, so
	// its number and the start of its title show.
	ticketMin = 11
	// summaryMin is the least room the summary needs to show at all.
	summaryMin = 12
	// glyphW is the state glyph and its space.
	glyphW = 2
)

// sessionColumns are the widths every session row of one list shares, so
// the columns line up: each column's widest cell, up to its cap.
type sessionColumns struct {
	natural [numCols]int
}

// measureGroup takes in a ticket group's row: its state and its ticket.
func (c *sessionColumns) measureGroup(r groupRow) {
	state := r.stateText()
	if st := r.g.status(); placeOf(st) == groupNeedsYou {
		state = st.String() + " 99m"
	}
	c.natural[colState] = max(c.natural[colState], min(lipgloss.Width(state), colCaps[colState]))
	c.natural[colTicket] = max(c.natural[colTicket], min(lipgloss.Width(r.ticketText()), colCaps[colTicket]))
}

// measureRows takes in every session's and ticket group's row of rows.
func (c *sessionColumns) measureRows(rows []Row) {
	for _, r := range rows {
		switch r := r.(type) {
		case sessionRow:
			c.measure(r)
		case outsideRow:
			c.measure(r.row)
		case groupRow:
			c.measureGroup(r)
		}
	}
}

// measure takes in a row's cells. A wait is measured at its widest, three
// characters, so the column holds as the wait grows.
func (c *sessionColumns) measure(r sessionRow) {
	for i, cell := range r.cells() {
		w := lipgloss.Width(cell)
		if i == colState && r.needsYou() {
			st, _ := r.status()
			w = lipgloss.Width(st.String() + " 99m")
		}
		if i == colState && r.member != "" {
			w += memberIndent
		}
		if colCaps[i] > 0 {
			w = min(w, colCaps[i])
		}
		c.natural[i] = max(c.natural[i], w)
	}
}

// layout returns each column's width in width columns after the glyph;
// zero drops the column. A column that doesn't fit drops with every one
// after it, but the summary takes what is left when that is at least
// summaryMin.
func (c *sessionColumns) layout(width int) [numCols]int {
	var out [numCols]int
	avail := width - glyphW
	out[colState] = min(c.natural[colState], max(avail-colGap-min(c.natural[colTicket], ticketMin), 1))
	left := avail - out[colState] - colGap
	out[colTicket] = max(min(c.natural[colTicket], left), 0)
	left -= out[colTicket]
	for i := colPR; i < numCols; i++ {
		if c.natural[i] == 0 {
			continue
		}
		if left < colGap+c.natural[i] {
			if i == colSummary && left >= colGap+summaryMin {
				out[i] = left - colGap
			}
			return out
		}
		out[i] = c.natural[i]
		left -= colGap + out[i]
	}
	return out
}

// sessionRow is one session (FR-011): its state with its reason and wait,
// ticket, pull request, repo, summary, branch, agent, model and origin on
// one line, and what a Blocked or Failed session waits on below it
// (US2.1, US2.2).
type sessionRow struct {
	sd   sessionData
	cols *sessionColumns
	now  func() time.Time
	// member is the session's repo, for a row under its ticket group's: the
	// row is indented, and its ticket column starts with the repo, which
	// tells the group's sessions apart where the repo column doesn't fit.
	member string
	// mark goes in front of the ticket, such as checkoutMark.
	mark string
}

func newSessionRow(sd sessionData, cols *sessionColumns, now func() time.Time) sessionRow {
	return sessionRow{sd: sd, cols: cols, now: now}
}

func (r sessionRow) Key() string { return sessionKey(r.sd.session.ID) }

func sessionKey(id string) string { return "session:" + id }

func (r sessionRow) Text() string {
	return strings.Join(append(r.cells(), r.waitsOn()), " ")
}

// status is the session's stored state, and false before its first
// recompute.
func (r sessionRow) status() (rules.Status, bool) {
	s := r.sd.session
	return core.ParseStatus(s.State, s.Reason)
}

// needsYou reports whether the session is Blocked or Failed.
func (r sessionRow) needsYou() bool {
	st, ok := r.status()
	return ok && (st.State == rules.Blocked || st.State == rules.Failed)
}

// cells are the row's columns as plain text.
func (r sessionRow) cells() []string {
	s := r.sd.session
	out := make([]string, numCols)
	out[colState] = r.stateText()
	out[colTicket] = r.nameText()
	out[colPR] = r.prText()
	out[colRepo] = s.Repo
	out[colAgent] = core.AgentLabel(s.Agent)
	out[colModel] = s.Model
	out[colBranch] = s.Branch
	out[colOrigin] = s.Origin
	out[colSummary] = oneLine(s.Summary)
	return out
}

// stateText is the state with its reason, and the wait while Blocked or
// Failed: "Blocked: permission 4m".
func (r sessionRow) stateText() string {
	st, ok := r.status()
	if !ok {
		return "Starting"
	}
	text := st.String()
	if r.needsYou() {
		text += " " + age(r.wait())
	}
	return text
}

// wait is how long the session has been in its state.
func (r sessionRow) wait() time.Duration {
	if r.now == nil {
		return 0
	}
	return max(r.now().Sub(core.StateSince(r.sd.session)), 0)
}

// nameText is the ticket, after the repo for a row under its ticket group's, or
// after its mark.
func (r sessionRow) nameText() string {
	if r.member != "" {
		return strings.TrimSpace(r.member + " " + r.ticketText())
	}
	return r.mark + r.ticketText()
}

// ticketText is "#42 Title", with "closed" after the number once the
// tracker closed the ticket (US2.7). The title is the tracker's latest.
func (r sessionRow) ticketText() string {
	s := r.sd.session
	if s.TicketNumber == 0 {
		return oneLine(s.TicketTitle)
	}
	title := s.TicketTitle
	closed := false
	if t := r.sd.ticket; t != nil {
		if t.Title != "" {
			title = t.Title
		}
		closed = strings.EqualFold(t.State, "closed")
	}
	if closed {
		return fmt.Sprintf("#%d closed · %s", s.TicketNumber, oneLine(title))
	}
	return fmt.Sprintf("#%d %s", s.TicketNumber, oneLine(title))
}

// prText is the pull request's number and state (draft, open, merged or
// closed) with a checks mark, once one exists: "PR #12 open ✓". A failed
// last read marks it stale.
func (r sessionRow) prText() string {
	pr := r.sd.pr
	if pr == nil || pr.Number == 0 {
		return ""
	}
	state := strings.ToLower(pr.State)
	switch {
	case pr.Merged || pr.State == string(codehost.Merged):
		state = "merged"
	case pr.State == string(codehost.Open) && pr.Draft:
		state = "draft"
	}
	text := fmt.Sprintf("PR #%d %s", pr.Number, state)
	if mark := checksMark(pr.Checks); mark != "" {
		text += " " + mark
	}
	if pr.Error != "" {
		text += " (stale)"
	}
	return text
}

// checksMark sums up a pull request's checks: ✗ when any failed, … while
// any is pending, ✓ when all passed or were skipped, and nothing with no
// checks.
func checksMark(raw json.RawMessage) string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return ""
	}
	var checks []codehost.Check
	if err := json.Unmarshal(raw, &checks); err != nil || len(checks) == 0 {
		return ""
	}
	pending := false
	for _, c := range checks {
		switch c.Result() {
		case codehost.Failed:
			return "✗"
		case codehost.Pending:
			pending = true
		}
	}
	if pending {
		return "…"
	}
	return "✓"
}

// waitsOn is what a Blocked or Failed session waits on: the question, the
// permission asked for, the limit, the hint, or how the agent ended.
func (r sessionRow) waitsOn() string {
	st, ok := r.status()
	if !ok {
		return ""
	}
	w := r.sd.waiting
	switch {
	case st.State == rules.Failed:
		text := "Exited"
		if w.Exit != "" {
			text += " (" + w.Exit + ")"
		}
		if last := lastLine(r.sd.session.LastOutput); last != "" {
			text += ": " + last
		}
		return text
	case st.State != rules.Blocked:
		return ""
	case st.Reason == rules.Permission:
		text := "Wants to use " + orDefault(oneLine(w.Tool), "a tool")
		if in := toolInputText(w.ToolInput); in != "" {
			text += ": " + in
		}
		return text
	case st.Reason == rules.Question:
		return "Asks: " + orDefault(oneLine(w.Question), oneLine(r.sd.session.Summary))
	case st.Reason == rules.LimitOrLogin:
		text := orDefault(oneLine(w.Limit), "A limit or a login")
		if w.Message != "" {
			text += ": " + oneLine(w.Message)
		}
		return text
	case st.Reason == rules.Unclear:
		return orDefault(oneLine(w.Hint), "Focus can't tell what the agent is doing")
	}
	return ""
}

// Render draws the row's first line in columns, and for a Blocked or Failed
// session a second line with what it waits on.
func (r sessionRow) Render(width int, selected bool) string {
	widths := r.cols.layout(width)
	cells := r.cells()
	st, ok := r.status()
	glyph, style := "◐", styles.working
	if ok {
		glyph, style = stateGlyph(st.State)
	}
	// The indent comes out of the state column, so the others line up with
	// the rest of the list.
	indent := 0
	if r.member != "" {
		indent = min(memberIndent, widths[colState]-1)
		widths[colState] -= indent
	}
	var b strings.Builder
	b.WriteString(strings.Repeat(" ", indent) + style.Render(glyph) + " ")
	first := true
	for i, w := range widths {
		if w == 0 {
			continue
		}
		if !first {
			b.WriteString(strings.Repeat(" ", colGap))
		}
		first = false
		cell := ansi.Truncate(cells[i], w, "…")
		pad := strings.Repeat(" ", max(w-lipgloss.Width(cell), 0))
		switch i {
		case colState:
			cell = style.Render(cell)
		case colTicket:
		case colPR:
			if strings.Contains(cell, "✗") {
				cell = styles.failure.Render(cell)
			} else {
				cell = styles.muted.Render(cell)
			}
		default:
			cell = styles.muted.Render(cell)
		}
		b.WriteString(cell + pad)
	}
	line := strings.TrimRight(b.String(), " ")
	if !r.needsYou() {
		return line
	}
	text := r.waitsOn()
	if text == "" {
		return line
	}
	indent += glyphW
	return line + "\n" + strings.Repeat(" ", indent) + style.Render(ansi.Truncate(text, max(width-indent, 0), "…"))
}

// stateGlyph is a state's mark and colour, after the prototype's: amber
// for Blocked, red for Failed, blue for review.
func stateGlyph(s rules.State) (string, lipgloss.Style) {
	switch s {
	case rules.Blocked:
		return "◆", styles.blocked
	case rules.Failed:
		return "✗", styles.failure
	case rules.ReadyForReview:
		return "●", styles.review
	case rules.Stopped:
		return "■", styles.muted
	case rules.Done:
		return "✓", styles.muted
	}
	return "◐", styles.working
}

func orDefault(s, def string) string {
	if s == "" {
		return def
	}
	return s
}
