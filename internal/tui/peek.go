package tui

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// The peek panel (spec.md, Views; J3.2 to J3.4, US3.1 to US3.3, US3.6,
// US4.5, US4.6, FR-017, FR-020, FR-041, FR-050): beside the Project view's
// list, it shows the selected session's latest output, or the question or
// permission it waits on. Enter opens it, and it follows the cursor while
// it is open. Its keys (u, r, y, n, s and m) steer the selected session with
// the panel open or closed, so each is one key from a row (FR-038).

// Timings and sizes of the peek panel.
const (
	// PeekEvery is how often the open panel reads the selected session's
	// output again.
	PeekEvery = time.Second
	// PeekLines is how many of a pane's last lines the panel reads.
	PeekLines = 40
	// SteerTimeout bounds one steering command: a reply, an answer, a stop
	// or marking a session done.
	SteerTimeout = 30 * time.Second
)

// The panel's fixed texts; Keys.Text fills in the keys.
const (
	// UnclearText heads a Blocked: unclear session's panel (plan.md, rule 11).
	UnclearText = "Focus can't tell what the agent is doing."
	// DoctorText is the hint under it.
	DoctorText = "If this keeps happening, run focus doctor to check the agent's hooks."
	// MoreChoicesText is under a permission request whose dialog offers
	// more than approve and deny (US3.3).
	MoreChoicesText = "More choices: attach with {attach}"
)

// Steer is what the peek panel steers sessions with: core.Dispatcher's
// commands (core-steer). Each returns the session as stored after it.
type Steer interface {
	Reply(ctx context.Context, id, text string) (store.Session, error)
	FollowUp(ctx context.Context, id, text string) (store.Session, error)
	Approve(ctx context.Context, requestID string) (store.Session, error)
	Deny(ctx context.Context, requestID, note string) (store.Session, error)
	Stop(ctx context.Context, id string) (store.Session, error)
	Resume(ctx context.Context, id string, opts core.ResumeOptions) (store.Session, error)
	MarkDone(ctx context.Context, id string) (store.Session, error)

	// AgentRuns says whether archiving the session would stop its agent, and
	// CheckRemoval what removing it or cleaning it up would stop and lose.
	AgentRuns(ctx context.Context, id string) (bool, error)
	Archive(ctx context.Context, id string) (store.Session, error)
	Unarchive(ctx context.Context, id string) (store.Session, error)
	CheckRemoval(ctx context.Context, id string) (core.Removal, error)
	Remove(ctx context.Context, id string, opts core.RemoveOptions) (core.Removed, error)
	CleanUp(ctx context.Context, id string, opts core.RemoveOptions) (core.Removed, error)
}

// peekState is the panel's: whether it is open, the output it read of
// each session, and the held requests of the session it shows.
type peekState struct {
	open bool
	// gen counts the times the panel opened, so the reads of an earlier
	// opening stop once it closed.
	gen int
	// output is each session's pane, as last read.
	output map[string]peekOutput
	// requests lists the shown session's held permission requests, which
	// y and n answer; reqFor is that session.
	requests *List
	reqFor   string
}

// peekOutput is one read of a session's pane.
type peekOutput struct {
	text string
	err  error
}

// The panel's messages.
type (
	// peekTick asks for the next read of the shown session's pane.
	peekTick struct{ gen int }
	// peekRead is what a read of a session's pane found.
	peekRead struct {
		gen  int
		id   string
		text string
		err  error
	}
	// steerDone is what a steering command did.
	steerDone struct {
		done, failed string
		err          error
		// offer is the session m made Done, to offer the cleanup of.
		offer *store.Session
	}
)

// peekActions are the panel's actions, which work on the selected row
// with the panel open or closed.
func (v *ProjectView) peekActions() []Action {
	in := []ViewID{Project}
	return []Action{
		{Name: "peek", Views: in, Keys: []string{"enter"}, Hint: "peek, or read a ticket", HintNow: v.enterHint, Run: v.enter},
		{Name: "resume", Views: in, Keys: []string{"u"}, Hint: "resume", Run: v.resume},
		{Name: "reply", Views: in, Keys: []string{"r"}, Hint: "reply", Run: v.reply},
		{Name: "approve", Views: in, Keys: []string{"y"}, Hint: "approve", Run: v.approve},
		{Name: "deny", Views: in, Keys: []string{"n"}, Hint: "deny", Run: v.deny},
		{Name: "stop", Views: in, Keys: []string{"s"}, Hint: "stop", Run: v.stop},
		{Name: "mark-done", Views: in, Keys: []string{"m"}, Hint: "mark done", Run: v.markDone},
	}
}

// peekHints are the actions that open, answer and attach to the selected row,
// where they apply: an action that would be refused never shows in the hints.
func (v *ProjectView) peekHints() []string {
	if _, ok := v.SelectedGroup(); ok {
		return []string{"peek"} // Enter, which opens and closes the group or line
	}
	if _, ok := v.selectedOutside(); ok {
		return []string{"peek", "link"}
	}
	r, ok := v.selectedSession()
	if !ok {
		return nil
	}
	var out []string
	if v.refusal("clean-up", r) == "" {
		out = append(out, "clean-up")
	}
	out = append(out, "peek")
	for _, name := range []string{"resume", "reply", "approve", "deny", "attach"} {
		if v.refusal(name, r) == "" {
			out = append(out, name)
		}
	}
	return out
}

// selectedSession is the selected row on the page shown, when it is a session.
func (v *ProjectView) selectedSession() (sessionRow, bool) {
	r, ok := v.shown().Selected()
	if !ok {
		return sessionRow{}, false
	}
	s, ok := r.(sessionRow)
	return s, ok
}

// target is the selected session for action, which verb names in a sentence;
// when the row is not a session, it says so, on a ticket group's row or the
// Done line how to reach the sessions, and on an outside session's where that runs.
func (v *ProjectView) target(m *Model, action, verb string) (sessionRow, bool) {
	if v.onSessionTicket() {
		m.Inform(v.backToRow())
		return sessionRow{}, false
	}
	if v.refuseOutside(m, action) {
		return sessionRow{}, false
	}
	r, ok := v.selectedSession()
	if advice, isGroup := v.SelectedGroup(); isGroup {
		m.Inform(advice)
	} else if !ok {
		m.Inform(v.sessionThere("Select a session to " + verb + " it"))
	}
	return r, ok
}

// label names a session in messages: its ticket, or its ID without one. A
// grouped session's ticket is that of others too, so its repo follows: "#7
// in acme/api".
func label(s store.Session) string {
	name := ticketName(s)
	if s.GroupID != "" && s.Repo != "" {
		name += " in " + oneLine(s.Repo)
	}
	return name
}

// ticketName is a session's ticket in messages, or the session's ID without
// one.
func ticketName(s store.Session) string {
	if s.TicketNumber != 0 {
		return fmt.Sprintf("#%d", s.TicketNumber)
	}
	return "session " + s.ID
}

// agentName names a session's agent in messages, as the developer knows it.
func agentName(s store.Session) string {
	return orDefault(core.AgentLabel(s.Agent), "the agent")
}

// refusal says why action doesn't apply to session r in its state, and is
// empty when it does. The hints leave out what is refused.
func (v *ProjectView) refusal(action string, r sessionRow) string {
	name := label(r.sd.session)
	st, known := r.status()
	state := "Starting"
	if known {
		state = st.String()
	}
	permission := known && st.State == rules.Blocked && st.Reason == rules.Permission
	resumable := known && (st.State == rules.Stopped || st.State == rules.Failed)
	if r.sd.session.Archived {
		switch action {
		case "resume", "reply", "approve", "deny", "stop", "mark-done", "attach", "dispatch":
			if v.onSessionTicket() {
				// The key doesn't work on the page.
				return v.text("%s is archived: {archive} on its row brings it back first", name)
			}
			return v.text("%s is archived: {archive} brings it back first", name)
		}
	}
	switch action {
	case "clean-up":
		switch {
		case known && st.State == rules.Stopped:
			return v.text("Clean up works on a Done session; %s is Stopped: {remove} removes it", name)
		case !known || st.State != rules.Done:
			return fmt.Sprintf("Clean up works on a Done session; %s is %s", name, state)
		case r.sd.session.WorktreePath == "":
			return fmt.Sprintf("%s has no worktree left to clean up", name)
		}
		return ""
	case "resume":
		if resumable {
			return ""
		}
		return fmt.Sprintf("Resume works on a Stopped or Failed session; %s is %s", name, state)
	case "reply":
		switch {
		case !known:
			return fmt.Sprintf("%s is still starting; reply once it shows a state", name)
		case permission && len(r.sd.held) == 0:
			return v.text("%s waits on a permission prompt that Focus isn't holding: attach with {attach} to answer it", name)
		case permission:
			return v.text("%s waits on a permission prompt: {approve} approves it, {deny} denies it, or attach with {attach} to answer it", name)
		case st.State == rules.Blocked || st.State == rules.ReadyForReview:
			return ""
		case resumable:
			return v.text("Reply works on a Blocked or Ready for review session; %s is %s: {resume} resumes it", name, state)
		}
		return fmt.Sprintf("Reply works on a Blocked or Ready for review session; %s is %s", name, state)
	case "approve", "deny":
		switch {
		case !permission:
			return fmt.Sprintf("%s has no permission prompt to %s; it is %s", name, action, state)
		case len(r.sd.held) == 0:
			return v.text("Focus isn't holding %s's permission request, so it can't %s it here: attach with {attach} to answer it", name, action)
		}
		return ""
	case "stop":
		switch {
		case known && st.State == rules.Stopped:
			return fmt.Sprintf("%s is already stopped", name)
		case known && st.State == rules.Done:
			return fmt.Sprintf("%s is done; there is nothing to stop", name)
		}
		return ""
	case "mark-done":
		if known && st.State == rules.Done {
			return fmt.Sprintf("%s is already done", name)
		}
		return ""
	case "attach":
		switch {
		case resumable:
			return v.text("%s is %s: its agent has ended, so there is nothing to attach to; {resume} resumes it", name, state)
		case r.sd.session.TmuxTarget == "":
			return fmt.Sprintf("%s has no tmux pane, so there is nothing to attach to", name)
		case known && st.State == rules.Done:
			return fmt.Sprintf("%s is %s: its pane has closed, so there is nothing to attach to", name, state)
		}
		return ""
	}
	return ""
}

// refuse tells the developer why action doesn't apply to the selected
// session, and reports whether it refused.
func (v *ProjectView) refuse(m *Model, action string, r sessionRow) bool {
	if why := v.refusal(action, r); why != "" {
		m.Inform(why)
		return true
	}
	return false
}

// enter is Enter: on a ticket group's row it opens or closes the group, on the
// Done line the line, on a ticket its page, and on a session's row the panel.
// Anything else has nothing to peek at.
func (v *ProjectView) enter(m *Model) tea.Cmd {
	if v.ticket != nil {
		v.sayTicketOpen(m)
		return nil
	}
	if g, ok := v.selectedGroup(); ok {
		v.setGroupOpen(g.g.id, !g.open)
		return nil
	}
	if d, ok := v.selectedDone(); ok {
		v.setDoneOpen(!d.open)
		return nil
	}
	switch r, _ := v.shown().Selected(); r := r.(type) {
	case ticketRow:
		v.openTicket(r.t)
		return nil
	case nil:
		if !v.peek.open {
			m.Inform("There is no session here to peek at")
			return nil
		}
	}
	return v.togglePeek(m)
}

// enterHint is Enter's hint on the row selected.
func (v *ProjectView) enterHint() string {
	row, _ := v.shown().Selected()
	if _, ok := row.(ticketRow); ok {
		return "read"
	}
	if d, ok := v.selectedDone(); ok {
		if d.open {
			return closeDoneHint
		}
		return "open Done"
	}
	g, ok := v.selectedGroup()
	switch {
	case !ok:
		return "peek"
	case g.open:
		return "close group"
	}
	return "open group"
}

// togglePeek opens the panel, or closes it when it is open.
func (v *ProjectView) togglePeek(m *Model) tea.Cmd {
	resetPanes(m, Project)
	if v.peek.open {
		v.closePeek()
		return nil
	}
	v.peek.open = true
	v.peek.gen++
	return v.readPane(v.peek.gen)
}

// closePeek closes the panel; its reads stop with it, and what they read
// is dropped, so the panel never opens on old output.
func (v *ProjectView) closePeek() {
	v.peek.open = false
	v.peek.output = nil
	v.peek.reqFor = ""
	v.peek.requests.SetRows(nil)
}

// PeekOpen reports whether the panel is open.
func (v *ProjectView) PeekOpen() bool { return v.peek.open }

// peekHidden reports whether the panel's pane is left out: it shows only while
// it is open, so the list has the width.
func (v *ProjectView) peekHidden() bool { return !v.peek.open }

func (v *ProjectView) peekEvery() time.Duration {
	if v.opts.PeekEvery > 0 {
		return v.opts.PeekEvery
	}
	return PeekEvery
}

// readPane reads the shown session's pane off the UI goroutine, when the
// panel shows its output, and then asks for the next read. A session the
// panel shows something else for waits for the next tick.
func (v *ProjectView) readPane(gen int) tea.Cmd {
	next := tea.Tick(v.peekEvery(), func(time.Time) tea.Msg { return peekTick{gen: gen} })
	r, ok := v.selectedSession()
	capture := v.opts.Capture
	if !ok || !showsOutput(r) || v.resuming[r.sd.session.ID] || capture == nil || r.sd.session.TmuxTarget == "" {
		return next
	}
	s := r.sd.session
	return func() tea.Msg {
		text, err := capture(s, PeekLines)
		return peekRead{gen: gen, id: s.ID, text: text, err: err}
	}
}

// receivePeek takes the panel's own messages.
func (v *ProjectView) receivePeek(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case peekTick:
		if v.peek.open && msg.gen == v.peek.gen {
			return v.readPane(msg.gen)
		}
	case peekRead:
		if !v.peek.open || msg.gen != v.peek.gen {
			return nil
		}
		if v.peek.output == nil {
			v.peek.output = map[string]peekOutput{}
		}
		v.peek.output[msg.id] = peekOutput{text: msg.text, err: msg.err}
		return tea.Tick(v.peekEvery(), func(time.Time) tea.Msg { return peekTick{gen: msg.gen} })
	case steerDone:
		if msg.err != nil {
			m.Fail(msg.failed + ": " + msg.err.Error())
		} else {
			m.Inform(msg.done)
		}
		if s := msg.offer; s != nil && v.stillOn(m, s.ID) {
			return tea.Batch(m.Reload(), v.checkRemoval(m, removal{id: s.ID, name: label(*s), clean: true, offered: true}))
		}
		return m.Reload()
	}
	return nil
}

// showsOutput reports whether the panel shows session r's latest output:
// every state but Blocked and Failed, which show what they wait on. One that
// was cleaned up has no pane left to read.
func showsOutput(r sessionRow) bool {
	st, ok := r.status()
	return !ok || (st.State != rules.Blocked && st.State != rules.Failed && !cleanedUp(r))
}

// steer runs a steering command off the UI goroutine; its result shows in
// the message area, done or failed, and the view reloads so the row shows
// the session's new state at once.
func (v *ProjectView) steer(done, failed string, run func(ctx context.Context, s Steer) (store.Session, error)) tea.Cmd {
	s := v.opts.Steer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), SteerTimeout)
		defer cancel()
		_, err := run(ctx, s)
		return steerDone{done: done, failed: failed, err: err}
	}
}

// canSteer refuses when this Focus has nothing to steer with.
func (v *ProjectView) canSteer(m *Model) bool {
	if v.opts.Steer == nil {
		m.Fail("This Focus can't steer sessions")
		return false
	}
	return true
}

// reply types a reply to the selected session in Insert mode: Reply for a
// Blocked session (US3.1) and FollowUp for one Ready for review (US4.6).
// Enter sends it and Esc cancels.
func (v *ProjectView) reply(m *Model) tea.Cmd {
	r, ok := v.target(m, "reply", "reply to")
	if !ok || v.refuse(m, "reply", r) || !v.canSteer(m) {
		return nil
	}
	s := r.sd.session
	id, name := s.ID, label(s)
	st, _ := r.status()
	follow := st.State == rules.ReadyForReview
	prompt, done, failed := "reply to "+name+": ", "Sent the reply to "+name, "Couldn't send the reply to "+name
	if follow {
		prompt, done, failed = "follow up on "+name+": ", "Sent the follow-up to "+name, "Couldn't send the follow-up to "+name
	}
	return m.StartInput(Prompt{
		Label: prompt,
		Enter: "send",
		OnSubmit: func(m *Model, text string) tea.Cmd {
			if strings.TrimSpace(text) == "" {
				m.Inform("Nothing sent: the text is empty")
				return nil
			}
			return v.steer(done, failed, func(ctx context.Context, sv Steer) (store.Session, error) {
				if follow {
					return sv.FollowUp(ctx, id, text)
				}
				return sv.Reply(ctx, id, text)
			})
		},
		OnCancel: func(m *Model) { m.Inform("Nothing sent") },
	})
}

// request is the held request y and n answer for session r: the one
// selected in the open panel, or else the oldest.
func (v *ProjectView) request(r sessionRow) core.HeldPermission {
	v.syncRequests()
	if v.peek.open && v.peek.reqFor == r.sd.session.ID {
		if row, ok := v.peek.requests.Selected(); ok {
			return row.(requestRow).h
		}
	}
	return r.sd.held[0]
}

// approve approves the selected permission request (US3.1, FR-017).
func (v *ProjectView) approve(m *Model) tea.Cmd {
	r, ok := v.target(m, "approve", "approve a request of")
	if !ok || v.refuse(m, "approve", r) || !v.canSteer(m) {
		return nil
	}
	h := v.request(r)
	what := fmt.Sprintf("%s for %s", orDefault(oneLine(h.Tool), "the request"), label(r.sd.session))
	return v.steer("Approved "+what, "Couldn't approve "+what, func(ctx context.Context, s Steer) (store.Session, error) {
		return s.Approve(ctx, h.RequestID)
	})
}

// deny denies the selected permission request, with a note typed first,
// which may be empty; Esc denies nothing.
func (v *ProjectView) deny(m *Model) tea.Cmd {
	r, ok := v.target(m, "deny", "deny a request of")
	if !ok || v.refuse(m, "deny", r) || !v.canSteer(m) {
		return nil
	}
	h := v.request(r)
	what := fmt.Sprintf("%s for %s", orDefault(oneLine(h.Tool), "the request"), label(r.sd.session))
	return m.StartInput(Prompt{
		Label: "Deny " + what + ". Note (optional): ",
		Enter: "deny",
		OnSubmit: func(m *Model, note string) tea.Cmd {
			return v.steer("Denied "+what, "Couldn't deny "+what, func(ctx context.Context, s Steer) (store.Session, error) {
				return s.Deny(ctx, h.RequestID, strings.TrimSpace(note))
			})
		},
		OnCancel: func(m *Model) { m.Inform("Nothing denied") },
	})
}

// StopQuestion is what stopping a session asks first; %s is the session.
const StopQuestion = "Stop %s? Its worktree and branch stay. [y/N] "

// stop stops the selected session after the question (US3.6, FR-020).
// Only y or yes is a yes.
func (v *ProjectView) stop(m *Model) tea.Cmd {
	r, ok := v.target(m, "stop", "stop")
	if !ok || v.refuse(m, "stop", r) || !v.canSteer(m) {
		return nil
	}
	id, name := r.sd.session.ID, label(r.sd.session)
	return m.StartInput(Prompt{
		Label: fmt.Sprintf(StopQuestion, name),
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "y", "yes":
				return v.steer("Stopped "+name+"; its worktree and branch stay", "Couldn't stop "+name,
					func(ctx context.Context, s Steer) (store.Session, error) { return s.Stop(ctx, id) })
			}
			m.Inform("Nothing stopped")
			return nil
		},
		OnCancel: func(m *Model) { m.Inform("Nothing stopped") },
	})
}

// markDone marks the selected session done (FR-050). The offer to clean it up
// follows once it is Done (US4.5); a stopped one stays Stopped.
func (v *ProjectView) markDone(m *Model) tea.Cmd {
	r, ok := v.target(m, "mark-done", "mark")
	if !ok || v.refuse(m, "mark-done", r) || !v.canSteer(m) {
		return nil
	}
	id, name := r.sd.session.ID, label(r.sd.session)
	s := v.opts.Steer
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), SteerTimeout)
		defer cancel()
		out, err := s.MarkDone(ctx, id)
		msg := steerDone{done: "Marked " + name + " done", failed: "Couldn't mark " + name + " done", err: err}
		if err == nil && statusOf(out).State == rules.Done && out.WorktreePath != "" {
			msg.offer = &out
		}
		return msg
	}
}

// syncRequests lists the shown session's held requests while the panel is
// open and the session waits on a permission. The selection stays on its
// request while the list changes, and starts on the oldest for another
// session.
func (v *ProjectView) syncRequests() {
	var rows []Row
	id := ""
	if r, ok := v.selectedSession(); ok && v.peek.open {
		id = r.sd.session.ID
		if st, ok := r.status(); ok && st.State == rules.Blocked && st.Reason == rules.Permission {
			for _, h := range r.sd.held {
				rows = append(rows, requestRow{h: h, keys: v.keys})
			}
		}
	}
	if id != v.peek.reqFor {
		v.peek.requests.SetRows(nil)
		v.peek.requests.Select(0)
		v.peek.reqFor = id
	}
	v.peek.requests.SetRows(rows)
}

// peekAbove draws the panel above its list of held requests: a ticket
// group's sessions; the Done line; or the session's state and ticket, then what it waits on
// or its latest output, the end of the output when it doesn't all fit.
func (v *ProjectView) peekAbove(width, height int) string {
	v.syncRequests()
	if width <= 0 || height <= 0 {
		return ""
	}
	if g, ok := v.selectedGroup(); ok {
		lines := groupPeek(v.keys, g, width)
		return strings.Join(lines[:min(len(lines), height)], "\n")
	}
	if d, ok := v.selectedDone(); ok {
		lines := donePeek(v.keys, d, width)
		return strings.Join(lines[:min(len(lines), height)], "\n")
	}
	if r, ok := v.selectedOutside(); ok {
		return outsidePeek(v.keys, r, width, height)
	}
	r, ok := v.selectedSession()
	if !ok {
		return strings.Join(wrapItem("", styles.muted.Render("Select a session to peek at it."), width), "\n")
	}
	head := peekHeader(v.keys, r, width)
	body, tail := v.peekBody(r, width)
	room := max(height-len(head), 0)
	if len(body) > room {
		if tail {
			body = body[len(body)-room:]
		} else {
			body = body[:room]
		}
	}
	return strings.Join(append(head, body...), "\n")
}

// peekHeader is the panel's first lines: the session's state with its wait
// and its agent, its ticket with the key that opens it, and a blank line.
func peekHeader(k Keys, r sessionRow, width int) []string {
	glyph, style := "◐", styles.working
	if st, ok := r.status(); ok {
		glyph, style = stateGlyph(st.State)
	}
	state := style.Render(glyph + " " + r.stateText())
	if name := core.AgentLabel(r.sd.session.Agent); name != "" {
		state += styles.muted.Render(" · " + name)
	}
	lines := []string{ansi.Truncate(state, width, "…")}
	if t := r.nameText(); t != "" {
		lines = append(lines, peekTicket(k, r, t, width))
	}
	return append(lines, "")
}

// peekTicket is text, which names row r's ticket, with the key that opens it
// after it. The key keeps its place when text is cut, and goes only when a
// ticket's number and the start of its title wouldn't fit beside it.
func peekTicket(k Keys, r Row, text string, width int) string {
	if hasTicket(r) {
		key := strings.Repeat(" ", colGap) + hintItem(k.Label(Project, "ticket"), "ticket")
		if room := width - lipgloss.Width(key); room >= min(ticketMin, lipgloss.Width(text)) {
			return ansi.Truncate(text, room, "…") + key
		}
	}
	return ansi.Truncate(text, width, "…")
}

// peekBody is what the panel shows of session r under its header, and
// whether it is output, whose end shows when it doesn't fit.
func (v *ProjectView) peekBody(r sessionRow, width int) (lines []string, tail bool) {
	s, w := r.sd.session, r.sd.waiting
	st, known := r.status()
	next := v.text(ResumeText)
	if s.Archived {
		next = v.text(ArchivedText)
	}
	text := func(t string) { lines = append(lines, wrapText(t, width)...) }
	muted := func(t string) {
		for _, l := range wrapText(t, width) {
			lines = append(lines, styles.muted.Render(l))
		}
	}
	switch {
	case v.resuming[s.ID]:
		muted(ResumingText)
		return lines, false
	case known && st.State == rules.Blocked && st.Reason == rules.Question:
		muted("Asks:")
		text(visible(orDefault(strings.TrimSpace(w.Question), strings.TrimSpace(s.Summary))))
		lines = append(lines, "")
		muted(v.text("{reply} replies; attach with {attach} to answer in its own screen."))
		return lines, false
	case known && st.State == rules.Blocked && st.Reason == rules.Permission:
		if n := len(r.sd.held); n > 0 {
			if n == 1 {
				muted(v.text("A permission request waits: {approve} approves it, {deny} denies it."))
			} else {
				muted(v.text("%d permission requests wait: {approve} approves the selected one, {deny} denies it. {next-pane}, then {down} and {up}, choose another.", n))
			}
			return lines, false
		}
		// The hook gave the request back to the agent: only its own
		// dialog can answer it now.
		text("Wants to use " + orDefault(oneLine(w.Tool), "a tool"))
		for _, l := range inputLines(w.ToolInput) {
			text("  " + l)
		}
		lines = append(lines, "")
		muted(v.text("Focus isn't holding this request, so the panel can't answer it: attach with {attach} to answer it in the agent's own dialog."))
		return lines, false
	case known && st.State == rules.Blocked && st.Reason == rules.LimitOrLogin:
		text(limitTitle(w.Limit))
		if w.Message != "" {
			text(visible(strings.TrimSpace(w.Message)))
		}
		lines = append(lines, "")
		muted(v.text(limitFix(s.Agent, w.Limit)))
		return lines, false
	case known && st.State == rules.Blocked:
		text(UnclearText)
		if w.Hint != "" && w.Hint != UnclearText {
			hint := visible(w.Hint)
			text(strings.ToUpper(hint[:1]) + hint[1:] + ".")
		}
		lines = append(lines, "")
		if !strings.Contains(w.Hint, "focus doctor") {
			muted(DoctorText)
		}
		muted(v.text("{reply} replies; attach with {attach} to see its screen."))
		return lines, false
	case known && st.State == rules.Failed:
		exit := "Exited"
		if w.Exit != "" {
			exit += " (" + w.Exit + ")"
		}
		text(exit)
		out := strings.TrimRight(ansi.Strip(s.LastOutput), "\n ")
		if out == "" {
			muted("Focus has no output from it.")
			lines = append(lines, "")
			muted(next)
			return lines, false
		}
		muted("Its last output:")
		for _, l := range strings.Split(out, "\n") {
			text(l)
		}
		lines = append(lines, "")
		muted(next)
		return lines, true
	case known && st.State == rules.Stopped:
		lines = append(v.outputLines(s, width), "")
		muted(next)
		return lines, true
	case cleanedUp(r):
		text(CleanedUpText)
		if pr := r.sd.pr; pr != nil && pr.Number != 0 {
			muted(v.text("{diff} still shows the diff of PR #%d.", pr.Number))
		}
		if s.Archived {
			muted(v.text(ArchivedText))
		}
		return lines, false
	}
	lines = v.outputLines(s, width)
	if v.refusal("clean-up", r) == "" {
		lines = append(lines, "")
		muted(v.text(CleanUpText))
	}
	if s.Archived {
		lines = append(lines, "")
		muted(v.text(ArchivedText))
	}
	return lines, true
}

// outputLines are session s's latest output, as the pane was last read.
func (v *ProjectView) outputLines(s store.Session, width int) []string {
	var lines []string
	text := func(t string) {
		for _, l := range strings.Split(t, "\n") {
			lines = append(lines, wrapText(l, width)...)
		}
	}
	muted := func(t string) {
		for _, l := range wrapText(t, width) {
			lines = append(lines, styles.muted.Render(l))
		}
	}
	last := strings.TrimRight(ansi.Strip(s.LastOutput), "\n ")
	fallback := func(why string) []string {
		muted(why)
		if last != "" {
			muted("Its last output:")
			text(last)
		}
		return lines
	}
	switch {
	case v.opts.Capture == nil:
		return fallback("This Focus can't read a session's output.")
	case s.TmuxTarget == "":
		return fallback("Focus has no pane for this session, so it can't show its output.")
	}
	out, ok := v.peek.output[s.ID]
	switch {
	case !ok:
		muted("Reading its output…")
		return lines
	case out.err != nil:
		return fallback("Couldn't read its output: " + out.err.Error())
	}
	shown := strings.TrimRight(ansi.Strip(out.text), "\n ")
	if shown == "" {
		muted("No output yet.")
		return lines
	}
	text(shown)
	return lines
}

// limitTitle names what stopped the agent.
func limitTitle(kind string) string {
	switch kind {
	case rules.UsageLimit.String():
		return "Stopped by a usage limit."
	case rules.LoginExpired.String():
		return "Its login expired."
	case rules.Billing.String():
		return "Stopped by a billing problem."
	case "":
		return "Stopped by a limit or a login."
	}
	return "Stopped: " + kind + "."
}

// limitFix says what to do about it. Logging in again depends on the
// session's agent: Claude Code does it on its own screen, Codex with a
// command in a terminal. Keys.Text fills in the keys.
func limitFix(agent, kind string) string {
	switch kind {
	case rules.UsageLimit.String():
		return "Wait for the limit to reset, then press {reply} to tell the agent to carry on."
	case rules.LoginExpired.String():
		if agent == "codex" {
			return "Log in again: run `codex login` in a terminal, then press {reply} to tell the agent to carry on."
		}
		return "Log in again: attach with {attach} and run /login, then press {reply} to tell the agent to carry on."
	case rules.Billing.String():
		return "Check the account's billing, then press {reply} to tell the agent to carry on."
	}
	return "Attach with {attach} to see what the agent needs, then press {reply} to tell it to carry on."
}

// wrapText wraps each line of text to width columns.
func wrapText(text string, width int) []string {
	if width <= 0 {
		return nil
	}
	return strings.Split(lipgloss.Wrap(text, width, " "), "\n")
}

// inputLines is a permission's tool input in full: its command when it has
// one, and its JSON, indented, otherwise.
func inputLines(raw json.RawMessage) []string {
	if len(bytes.TrimSpace(raw)) == 0 {
		return nil
	}
	var fields map[string]any
	if json.Unmarshal(raw, &fields) == nil {
		if c, ok := fields["command"].(string); ok && c != "" {
			return strings.Split(strings.TrimRight(visible(c), "\n"), "\n")
		}
	}
	var b bytes.Buffer
	if json.Indent(&b, raw, "", "  ") == nil {
		return strings.Split(visible(b.String()), "\n")
	}
	return []string{oneLine(string(raw))}
}

// requestRow is one held permission request in the panel: the tool, its
// input in full, the attach hint when its dialog offers more choices
// (US3.3), and the keys that answer it.
type requestRow struct {
	h    core.HeldPermission
	keys Keys
}

func (r requestRow) Key() string { return "request:" + r.h.RequestID }

func (r requestRow) Text() string {
	return orDefault(oneLine(r.h.Tool), "a tool") + " " + strings.Join(inputLines(r.h.ToolInput), " ")
}

func (r requestRow) Render(width int, selected bool) string {
	if width <= 0 {
		return ""
	}
	lines := wrapText("Wants to use "+orDefault(oneLine(r.h.Tool), "a tool"), width)
	for _, l := range inputLines(r.h.ToolInput) {
		lines = append(lines, wrapItem("  ", l, width)...)
	}
	if r.h.OtherChoices {
		for _, l := range wrapText(r.keys.Text(Project, MoreChoicesText), width) {
			lines = append(lines, styles.blocked.Render(l))
		}
	}
	for _, l := range wrapText(r.keys.Text(Project, "{approve} approve · {deny} deny"), width) {
		lines = append(lines, styles.muted.Render(l))
	}
	return strings.Join(lines, "\n")
}
