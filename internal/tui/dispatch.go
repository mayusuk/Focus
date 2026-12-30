package tui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// Timings of a dispatch.
const (
	// AgentCheckTimeout bounds the picker's check of one agent.
	AgentCheckTimeout = 30 * time.Second
	// DispatchTimeout bounds a dispatch into one repo: the agent's check,
	// reading the ticket, fetching the base branch, the worktree and the
	// start.
	DispatchTimeout = 2 * time.Minute
	// DispatchRepoTimeout is what each further repo adds. The repos start at
	// the same time, but share the disk and the network.
	DispatchRepoTimeout = 30 * time.Second
)

// dispatchTimeout bounds a dispatch into n repos.
func dispatchTimeout(n int) time.Duration {
	return DispatchTimeout + time.Duration(max(n-1, 0))*DispatchRepoTimeout
}

// AgainQuestion is what dispatching a ticket again asks first (FR-007,
// US1.5).
const AgainQuestion = "This ticket already has a session. Start a second one in a new worktree? [y/N]"

// dispatchTicket is the ticket a picker dispatches.
type dispatchTicket struct {
	id    tracker.TicketID
	title string
}

// key names the ticket among those being dispatched.
func (t dispatchTicket) key() string { return strings.ToLower(t.id.String()) }

// The picker's and the dispatch's messages.
type (
	agentChecked struct {
		picker int
		agent  string
		status agent.AgentStatus
		err    error
	}
	dispatchDone struct {
		ticket dispatchTicket
		agent  string
		model  string
		// again says it was dispatched from a session's row, not the backlog.
		again bool
		out   core.Dispatched
		err   error
	}
)

// SetConfig gives the view the config, whose projects the picker
// dispatches in; the Projects view's reads of the config reach it too.
func (v *ProjectView) SetConfig(cfg *config.Config, err error) {
	v.cfg, v.cfgErr = cfg, err
	if cfg != nil && err == nil {
		v.lastCfg = cfg
	}
	if v.loaded {
		// A ticket group's sessions go by the config's repo order, and a
		// project that left the config has no backlog.
		v.setRows()
	}
}

// Receive takes the config as the Projects view reads it, the picker's
// agent checks, what a dispatch did, and the peek panel's reads and
// commands.
func (v *ProjectView) Receive(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case peekTick, peekRead, steerDone:
		return v.receivePeek(m, msg)
	case configRead:
		v.SetConfig(msg.cfg, msg.err)
		return v.openHeld(m)
	case agentChecked:
		if v.picker != nil && v.picker.id == msg.picker {
			v.picker.checks[msg.agent] = &agentCheck{status: msg.status, err: msg.err}
		}
	case dispatchDone:
		return v.dispatched(m, msg)
	case archiveChecked, removalChecked, lifecycleDone:
		return v.receiveLifecycle(m, msg)
	case resumeDone:
		return v.receiveResume(m, msg)
	case attachChecked, attachDone:
		return v.receiveAttach(m, msg)
	case jumpFound:
		return v.receiveJump(m, msg)
	case linkDone:
		return v.linked(m, msg)
	}
	return nil
}

// configProject is the project shown, as the config names it.
func (v *ProjectView) configProject() (config.Project, error) {
	name := v.Project()
	switch {
	case v.cfgErr != nil:
		return config.Project{}, errors.New(v.keys.Text(Projects, "Focus can't dispatch while the config has problems: the Projects view shows them, and {edit-config} fixes them"))
	case v.cfg == nil:
		return config.Project{}, errors.New("Focus is still reading the config; try again in a moment")
	}
	p := v.cfg.Project(name)
	if p == nil {
		return config.Project{}, fmt.Errorf("the config has no project called %q any more", name)
	}
	return *p, nil
}

// dispatch is d: on a backlog ticket, or its page, it opens the picker (US1.1);
// on a Stopped or Done session's row, or a ticket group's, it dispatches the
// ticket again, after the warning (US1.5).
func (v *ProjectView) dispatch(m *Model) tea.Cmd {
	if v.ticket != nil {
		return v.dispatchShown(m)
	}
	r, _ := v.shown().Selected()
	switch r := r.(type) {
	case ticketRow:
		return v.openPicker(m, dispatchTicket{id: tracker.TicketID{Repo: r.t.Repo, Number: r.t.Number}, title: r.t.Title}, "", false)
	case sessionRow, groupRow, doneRow, outsideRow:
		return v.dispatchAgain(m)
	}
	if v.notInConfig() {
		m.Inform(NoBacklogText)
		return nil
	}
	m.Inform(v.there(backlogPage, "Select a ticket to dispatch it"))
	return nil
}

// alreadyStarting is what a key says on the row of a ticket being dispatched.
func alreadyStarting(number int) string { return fmt.Sprintf("#%d is already starting", number) }

// dispatchAgain warns that the selected session's ticket already has a
// session, and opens the picker for a second one on a yes (FR-007, US1.5),
// with the session's own agent chosen. Only y or yes is a yes. A ticket
// group's row stands for its ticket, once every session is Stopped or Done.
func (v *ProjectView) dispatchAgain(m *Model) tea.Cmd {
	if v.onSessionTicket() {
		return v.dispatchShown(m)
	}
	r, _ := v.shown().Selected()
	return v.dispatchAgainOn(m, r)
}

// dispatchAgainOn is dispatchAgain on row r.
func (v *ProjectView) dispatchAgainOn(m *Model, r Row) tea.Cmd {
	if why := v.againRefusal(r); why != "" {
		m.Inform(why)
		return nil
	}
	if g, ok := r.(groupRow); ok {
		return v.askAgain(m, g.g.first())
	}
	return v.askAgain(m, r.(sessionRow).sd)
}

// againRefusal says why row r's ticket can't be dispatched again, and is empty
// when it can: r is then a session's or a ticket group's.
func (v *ProjectView) againRefusal(r Row) string {
	switch r := r.(type) {
	case groupRow:
		if !r.g.finished() {
			return fmt.Sprintf("Dispatch again works once every session of %s is Stopped or Done: %s",
				ticketName(r.g.first().session), r.reposText())
		}
		return ""
	case outsideRow:
		return outsideRefusal("dispatch-again", r.o)
	case doneRow:
		return r.advice(v.keys)
	case sessionRow:
		s := r.sd.session
		if why := v.refusal("dispatch", r); why != "" {
			return why
		}
		if s.TicketNumber == 0 {
			return "This session has no ticket to dispatch again"
		}
		st, ok := r.status()
		if ok && (st.State == rules.Stopped || st.State == rules.Done) {
			return ""
		}
		text := "Starting"
		if ok {
			text = st.String()
		}
		return fmt.Sprintf("%s already has a session, which is %s; dispatch again works on a Stopped or Done session", label(s), text)
	}
	return v.there(runningPage, "Select a Stopped or Done session to dispatch its ticket again")
}

// askAgain asks before it opens the picker for a second session on session
// sd's ticket. Without the project's config a yes could dispatch nothing, so
// it says why instead of asking.
func (v *ProjectView) askAgain(m *Model, sd sessionData) tea.Cmd {
	s := sd.session
	if _, err := v.configProject(); err != nil {
		m.Fail(err.Error())
		return nil
	}
	title := s.TicketTitle
	if t := sd.ticket; t != nil && t.Title != "" {
		title = t.Title
	}
	t := dispatchTicket{id: tracker.TicketID{Repo: s.TicketRepoName(), Number: s.TicketNumber}, title: title}
	return m.StartInput(Prompt{
		Label: AgainQuestion + " ",
		OnSubmit: func(m *Model, text string) tea.Cmd {
			switch strings.ToLower(strings.TrimSpace(text)) {
			case "y", "yes":
				return v.openPicker(m, t, s.Agent, true)
			}
			m.Inform("Nothing dispatched")
			return nil
		},
		OnCancel: func(m *Model) { m.Inform("Nothing dispatched") },
	})
}

// openPicker opens the dispatch picker for ticket t, with the ticket's repo
// and the agent called name chosen (the project's when name is empty), and
// checks the agents.
func (v *ProjectView) openPicker(m *Model, t dispatchTicket, name string, again bool) tea.Cmd {
	if v.opts.Dispatch == nil {
		m.Fail("This Focus can't dispatch")
		return nil
	}
	p, err := v.configProject()
	if err != nil {
		m.Fail(err.Error())
		return nil
	}
	if v.starting[t.key()] != nil {
		m.Inform(alreadyStarting(t.id.Number))
		return nil
	}
	if len(p.Repos) == 0 {
		m.Fail(fmt.Sprintf("Project %q has no repos to dispatch in", p.Name))
		return nil
	}
	v.pickers++
	pk := newPicker(v, v.pickers, p, t, name, again)
	v.picker = pk
	m.OpenOverlay(pk)
	return pk.check()
}

// startingTicket is a ticket being dispatched, whose row shows Starting…
// until every session of the dispatch is in the view's data, so it doesn't
// flash back into the backlog in between.
type startingTicket struct {
	project string
	ticket  dispatchTicket
	// row is the ticket's backlog row, and at its place there. The store's
	// backlog drops a ticket with its first session, so a dispatch into
	// several repos keeps the row itself. It is nil for one repo, and for a
	// ticket that wasn't in the backlog.
	row *store.Ticket
	at  int
	// seen are the project's sessions the data has had since the dispatch
	// began. One may have left it again, archived, before the dispatch is done.
	seen map[string]bool
	// done says the dispatch has returned. missing are then its sessions the
	// data hasn't had yet, and group is its ticket group's ID, if any.
	done    bool
	missing []string
	group   string
}

// settleStarting takes in the sessions the view's data has, and drops the
// tickets whose dispatch is done and has shown every session.
func (v *ProjectView) settleStarting() {
	for key, st := range v.starting {
		if st.project == v.data.project {
			for _, sd := range v.data.sessions {
				st.seen[sd.session.ID] = true
			}
		}
		st.missing = slices.DeleteFunc(st.missing, func(id string) bool { return st.seen[id] })
		if st.done && len(st.missing) == 0 {
			delete(v.starting, key)
		}
	}
}

// backlogTickets are the backlog's tickets, with those still starting in
// several repos at the places they had.
func (v *ProjectView) backlogTickets() []store.Ticket {
	out := slices.Clone(v.data.backlog.Tickets)
	var held []*startingTicket
	for _, st := range v.starting {
		if st.row != nil && st.project == v.Project() && backlogIndex(out, st.ticket) < 0 {
			held = append(held, st)
		}
	}
	slices.SortFunc(held, func(a, b *startingTicket) int {
		return cmp.Or(cmp.Compare(a.at, b.at), cmp.Compare(a.ticket.key(), b.ticket.key()))
	})
	for _, st := range held {
		out = slices.Insert(out, min(st.at, len(out)), *st.row)
	}
	return out
}

// backlogIndex is ticket t's place in tickets, or -1.
func backlogIndex(tickets []store.Ticket, t dispatchTicket) int {
	return slices.IndexFunc(tickets, func(o store.Ticket) bool {
		return o.Number == t.id.Number && strings.EqualFold(o.Repo, t.id.Repo)
	})
}

// startDispatch closes the picker, and a ticket's page, and dispatches off the UI
// goroutine. The ticket's row shows Starting… until every session it made shows.
func (v *ProjectView) startDispatch(m *Model, req core.DispatchRequest, t dispatchTicket) tea.Cmd {
	m.CloseOverlay()
	v.picker = nil
	v.closeTicket()
	st := &startingTicket{project: req.Project.Name, ticket: t, seen: map[string]bool{}}
	in := ""
	if len(req.Repos) > 1 {
		in = " in " + reposText(req.Repos)
		tickets := v.backlogTickets()
		if i := backlogIndex(tickets, t); i >= 0 {
			st.row, st.at = &tickets[i], i
		}
	}
	if v.starting == nil {
		v.starting = map[string]*startingTicket{}
	}
	v.starting[t.key()] = st
	v.setRows()
	m.Inform(fmt.Sprintf("Starting %s on #%d%s…", core.AgentLabel(req.Agent), t.id.Number, in))
	run := v.opts.Dispatch
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), dispatchTimeout(len(req.Repos)))
		defer cancel()
		out, err := run(ctx, req)
		return dispatchDone{ticket: t, agent: req.Agent, model: req.Model, again: req.Again, out: out, err: err}
	}
}

// dispatched takes in what a dispatch did, and says what started or shows the
// error. After a dispatch from the backlog the developer stays there (FR-051),
// near the ticket's row. After one from a session's row, the new session, or
// the row of the ticket group several make, is selected on Running. A session
// that failed to start shows Failed on its row, as the store has it. Until the
// reload brings every new session, the ticket's row stays Starting…
// (settleStarting).
func (v *ProjectView) dispatched(m *Model, d dispatchDone) tea.Cmd {
	stored := storedSessions(d.out)
	key := d.ticket.key()
	if len(stored) > 0 && stored[0].Project == v.Project() {
		if d.again {
			v.selectKey, v.showKey = sessionKey(d.out.Session.ID), false
			if len(stored) > 1 && d.out.GroupID != "" {
				v.selectKey = groupKey(d.out.GroupID)
			}
		}
		if st := v.starting[key]; st != nil {
			st.done, st.group = true, d.out.GroupID
			for _, s := range stored {
				st.missing = append(st.missing, s.ID)
			}
		}
		v.settleStarting()
	} else {
		delete(v.starting, key)
	}
	v.setRows()
	switch {
	case len(d.out.Repos) > 1:
		v.saySeveral(m, d, stored)
	case d.err != nil:
		text := fmt.Sprintf("Couldn't dispatch #%d: %v", d.ticket.id.Number, d.err)
		if len(stored) > 0 {
			text = strings.TrimRight(text, ". ") + ". Its session is " + v.onRunning(stored[0]) + "."
		}
		m.Fail(text)
	default:
		s := d.out.Session
		m.Inform(withWarnings(fmt.Sprintf("Started %s · %s on #%d in a new worktree, on %s.",
			core.AgentLabel(s.Agent), orDefault(s.Model, "its default model"), d.ticket.id.Number, s.Branch), d.out.Warnings))
	}
	return m.Reload()
}

// saySeveral says what a dispatch into several repos did: where it didn't
// start with the first error, and where it did. The failure comes first,
// since the status line cuts off the end of a long message. stored are the
// sessions it left, which the group's row shows when every repo has one.
func (v *ProjectView) saySeveral(m *Model, d dispatchDone, stored []store.Session) {
	var started, not []config.Repo
	var first error
	for _, r := range d.out.Repos {
		if r.Err == nil {
			started = append(started, r.Repo)
			continue
		}
		not = append(not, r.Repo)
		if first == nil {
			first = errors.New(oneLine(r.Err.Error()))
		}
	}
	number, all := d.ticket.id.Number, len(d.out.Repos)
	if len(not) == 0 {
		s := d.out.Session
		m.Inform(withWarnings(fmt.Sprintf("Started %d sessions on #%d, in %s: %s · %s, each in a new worktree.",
			all, number, reposText(started), core.AgentLabel(s.Agent), orDefault(s.Model, "its default model")), d.out.Warnings))
		return
	}
	text := fmt.Sprintf("Couldn't dispatch #%d in %s: %v", number, reposText(not), first)
	if len(started) > 0 {
		text = fmt.Sprintf("#%d didn't start in %s: %s. Started %d of %d sessions, in %s.", number, reposText(not),
			strings.TrimRight(first.Error(), ". "), len(started), all, reposText(started))
	}
	if len(stored) == all {
		text = strings.TrimRight(text, ". ") + ". The group's row " + v.onRunning(stored[0]) + " shows them all."
	}
	m.Fail(withWarnings(text, d.out.Warnings))
}

// onRunning says where session s shows, with its project when another one shows.
func (v *ProjectView) onRunning(s store.Session) string {
	if s.Project == v.Project() {
		return "on Running"
	}
	return "on Running in " + oneLine(s.Project)
}

// withWarnings is text followed by the problems a dispatch carried on past.
func withWarnings(text string, warnings []string) string {
	if len(warnings) == 0 {
		return text
	}
	return text + " " + strings.Join(warnings, "; ")
}

// storedSessions are the sessions a dispatch stored.
func storedSessions(out core.Dispatched) []store.Session {
	var ss []store.Session
	for _, r := range out.Repos {
		if r.Session.ID != "" {
			ss = append(ss, r.Session)
		}
	}
	if len(ss) == 0 && out.Session.ID != "" {
		ss = append(ss, out.Session)
	}
	return ss
}

// reposText names repos as a sentence does: "a", "a and b", "a, b and c".
func reposText(repos []config.Repo) string {
	names := make([]string, len(repos))
	for i, r := range repos {
		names[i] = repoName(r)
	}
	last := len(names) - 1
	if last < 1 {
		return strings.Join(names, "")
	}
	return strings.Join(names[:last], ", ") + " and " + names[last]
}

// The picker's fields, top to bottom.
type pickField int

const (
	fieldAgent pickField = iota
	fieldModel
	fieldRepo
	fieldNote
	numFields
)

// agentCheck is what an agent's check found.
type agentCheck struct {
	status agent.AgentStatus
	err    error
}

// picker is the dispatch picker (J2, US1.1, US1.2, US1.5 to US1.7): the
// agent, the model, the repo and a note, each chosen already, so Enter
// dispatches the usual way at once. j and k move between the fields, h and
// l change one, i types a model of the developer's own or the note, and
// Esc cancels. An agent that can't run shows with its problem and fix, and
// h and l don't choose it (US5.3). In a project with several repos, h and l
// move between them and Space chooses or drops one (J2.2, US10.1).
type picker struct {
	v       *ProjectView
	id      int
	project config.Project
	ticket  dispatchTicket
	again   bool
	field   pickField
	// agents are the ones offered: the project's first, then the others
	// Focus has a driver for, and agent is the one chosen. checks holds each
	// one's check once it is back.
	agents []string
	agent  int
	checks map[string]*agentCheck
	// model is the model chosen; empty is the agent's own default.
	model string
	// repos are the project's, in the config's order; chosen says which of
	// them get a session, at least one, and repo is the one under the cursor.
	repos  []config.Repo
	chosen []bool
	repo   int
	note   string
}

func newPicker(v *ProjectView, id int, p config.Project, t dispatchTicket, name string, again bool) *picker {
	pk := &picker{v: v, id: id, project: p, ticket: t, again: again, checks: map[string]*agentCheck{}, repos: p.Repos}
	pk.agents = append(pk.agents, pk.projectAgent())
	var others []string
	for name := range v.opts.Drivers {
		if name != pk.projectAgent() {
			others = append(others, name)
		}
	}
	sort.Strings(others)
	pk.agents = append(pk.agents, others...)
	if name != "" {
		if !slices.Contains(pk.agents, name) {
			pk.agents = append(pk.agents, name)
		}
		pk.agent = slices.Index(pk.agents, name)
	}
	pk.model = pk.defaultModel()
	for i, r := range p.Repos {
		if strings.EqualFold(r.GitHub.String(), t.id.Repo) {
			pk.repo = i
			break
		}
	}
	pk.chosen = make([]bool, len(pk.repos))
	pk.chosen[pk.repo] = true
	return pk
}

// projectAgent is the project's agent.
func (pk *picker) projectAgent() string {
	if pk.project.Agent == "" {
		return config.DefaultAgent
	}
	return pk.project.Agent
}

func (pk *picker) agentName() string { return pk.agents[pk.agent] }

// defaultModel is the chosen agent's model to start with: the project's
// for the project's agent (US1.6), and the agent's own default otherwise.
func (pk *picker) defaultModel() string {
	if pk.agentName() == pk.projectAgent() {
		return pk.project.Model
	}
	return ""
}

// models are the models h and l go through: the default, then the ones
// the agent's driver offers once its check is back.
func (pk *picker) models() []string {
	out := []string{pk.defaultModel()}
	if c := pk.checks[pk.agentName()]; c != nil {
		for _, mdl := range c.status.Models {
			if mdl != "" && !slices.Contains(out, mdl) {
				out = append(out, mdl)
			}
		}
	}
	return out
}

// check checks every offered agent that has a driver, off the UI
// goroutine.
func (pk *picker) check() tea.Cmd {
	var cmds []tea.Cmd
	for _, name := range pk.agents {
		drv := pk.v.opts.Drivers[name]
		if drv == nil {
			continue
		}
		id := pk.id
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), AgentCheckTimeout)
			defer cancel()
			st, err := drv.Check(ctx)
			return agentChecked{picker: id, agent: name, status: st, err: err}
		})
	}
	return tea.Batch(cmds...)
}

// refusal is why the agent called name can't be dispatched to, nil when it
// can or its check isn't back yet: Dispatch checks it again either way.
func (pk *picker) refusal(name string) error {
	if pk.v.opts.Drivers[name] == nil {
		return fmt.Errorf("can't dispatch to %s: this build of Focus can't start it", core.AgentLabel(name))
	}
	if c := pk.checks[name]; c != nil && c.err == nil {
		return core.Unavailable(name, c.status)
	}
	return nil
}

// pickerActions are the dispatch picker's, in its own scope. They run only
// while it is open.
func (v *ProjectView) pickerActions() []Action {
	action := func(name, hint string, run func(pk *picker, m *Model) tea.Cmd, keys ...string) Action {
		return Action{Name: name, Views: []ViewID{Picker}, Keys: keys, Hint: hint, Run: func(m *Model) tea.Cmd {
			if v.picker == nil {
				return nil
			}
			return run(v.picker, m)
		}}
	}
	do := func(fn func(pk *picker, m *Model)) func(pk *picker, m *Model) tea.Cmd {
		return func(pk *picker, m *Model) tea.Cmd {
			fn(pk, m)
			return nil
		}
	}
	return []Action{
		action("picker-start", "start", (*picker).submit, "enter"),
		action("picker-next-field", "next field", do(func(pk *picker, m *Model) { pk.field = min(pk.field+1, numFields-1) }), "j", "down", "tab"),
		action("picker-prev-field", "previous field", do(func(pk *picker, m *Model) { pk.field = max(pk.field-1, 0) }), "k", "up", "shift+tab"),
		action("picker-prev-choice", "previous choice", do(func(pk *picker, m *Model) { pk.change(m, -1) }), "h", "left"),
		action("picker-next-choice", "next choice", do(func(pk *picker, m *Model) { pk.change(m, 1) }), "l", "right"),
		action("picker-toggle-repo", "choose or drop a repo", do((*picker).toggleRepo), "space"),
		action("picker-type", "type a model or a note", (*picker).typeText, "i", "a"),
		action("picker-cancel", "cancel", do((*picker).Cancel), "esc", "ctrl+c"),
	}
}

// Scope implements Overlay.
func (pk *picker) Scope() ViewID { return Picker }

// Cancel closes the picker and dispatches nothing.
func (pk *picker) Cancel(m *Model) {
	m.CloseOverlay()
	pk.v.picker = nil
	m.Inform("Dispatch cancelled")
}

// typeText types the model on its field, and the note on any other.
func (pk *picker) typeText(m *Model) tea.Cmd {
	if pk.field == fieldModel {
		return pk.typeModel(m)
	}
	return pk.typeNote(m)
}

// choosesRepos reports whether the Repo field is focused and has more than
// one repo to choose from.
func (pk *picker) choosesRepos() bool { return pk.field == fieldRepo && len(pk.repos) > 1 }

// chosenRepos are the repos to start a session in, in the config's order.
func (pk *picker) chosenRepos() []config.Repo {
	var out []config.Repo
	for i, r := range pk.repos {
		if pk.chosen[i] {
			out = append(out, r)
		}
	}
	return out
}

// toggleRepo chooses the repo under the cursor, or drops it unless it is the
// last one chosen. On another field, or with one repo, it does nothing.
func (pk *picker) toggleRepo(m *Model) {
	if !pk.choosesRepos() {
		return
	}
	if pk.chosen[pk.repo] && len(pk.chosenRepos()) == 1 {
		m.Fail(fmt.Sprintf("At least one repo is needed: choose another before you drop %s", repoName(pk.repos[pk.repo])))
		return
	}
	pk.chosen[pk.repo] = !pk.chosen[pk.repo]
}

// change moves the focused field's choice by delta, wrapping around. On the
// Repo field it moves the cursor, which chooses nothing by itself.
func (pk *picker) change(m *Model, delta int) {
	wrap := func(i, n int) int { return ((i+delta)%n + n) % n }
	switch pk.field {
	case fieldAgent:
		pk.changeAgent(m, delta)
	case fieldModel:
		ms := pk.models()
		i := -1
		for j, mdl := range ms {
			if mdl == pk.model {
				i = j
			}
		}
		if i < 0 && delta < 0 {
			i = 0
		}
		pk.model = ms[wrap(i, len(ms))]
	case fieldRepo:
		pk.repo = wrap(pk.repo, len(pk.repos))
	}
}

// changeAgent chooses the next agent in delta's direction that can be
// dispatched to, on its own first model. With none, the choice stays and the
// message says why the next one can't be chosen (US5.3).
func (pk *picker) changeAgent(m *Model, delta int) {
	n := len(pk.agents)
	var refused error
	for step := 1; step < n; step++ {
		i := ((pk.agent+delta*step)%n + n) % n
		err := pk.refusal(pk.agents[i])
		if err == nil {
			pk.agent = i
			pk.model = pk.defaultModel()
			return
		}
		if refused == nil {
			refused = err
		}
	}
	if refused != nil {
		m.Fail(refused.Error())
	}
}

// typeModel types a model of the developer's own, in Insert mode. Enter
// takes it and Esc keeps the one before; an empty one is the agent's
// default.
func (pk *picker) typeModel(m *Model) tea.Cmd {
	return m.StartInput(Prompt{
		Label: "model: ",
		Text:  pk.model,
		OnSubmit: func(m *Model, text string) tea.Cmd {
			pk.model = strings.TrimSpace(text)
			return nil
		},
	})
}

// typeNote types the note in Insert mode (US1.2). Enter dispatches, as in
// the picker; Esc goes back to the picker with the note as typed.
func (pk *picker) typeNote(m *Model) tea.Cmd {
	pk.field = fieldNote
	return m.StartInput(Prompt{
		Label:    "note: ",
		Text:     pk.note,
		OnChange: func(m *Model, text string) { pk.note = text },
		OnSubmit: func(m *Model, text string) tea.Cmd {
			pk.note = text
			return pk.submit(m)
		},
	})
}

// submit dispatches with what the picker holds, unless the agent can't be
// dispatched to (FR-032, US5.3): then the picker stays, and the message
// says why.
func (pk *picker) submit(m *Model) tea.Cmd {
	if err := pk.refusal(pk.agentName()); err != nil {
		m.Fail(err.Error())
		return nil
	}
	req := core.DispatchRequest{
		Project: pk.project,
		Ticket:  pk.ticket.id,
		Agent:   pk.agentName(),
		Model:   pk.model,
		Repos:   pk.chosenRepos(),
		Note:    strings.TrimSpace(pk.note),
		Again:   pk.again,
	}
	return pk.v.startDispatch(m, req, pk.ticket)
}

// Hints implements Overlay.
func (pk *picker) Hints() []KeyHint {
	field := KeyHint{[]string{"picker-next-field", "picker-prev-field"}, "field"}
	choice := []string{"picker-prev-choice", "picker-next-choice"}
	hints := []KeyHint{{[]string{"picker-start"}, "start"}}
	if pk.choosesRepos() {
		hints = append(hints, KeyHint{[]string{"picker-toggle-repo"}, "choose or drop"}, KeyHint{choice, "move"}, field)
	} else {
		hints = append(hints, field, KeyHint{choice, "change"})
	}
	return append(hints, KeyHint{[]string{"picker-type"}, "type"}, KeyHint{[]string{"picker-cancel"}, "cancel"})
}

// Render draws the picker: the ticket, each field with its choice, every
// agent's problems with their fixes, and where the session will start.
func (pk *picker) Render(width, height int) string {
	w := min(width, 78)
	inner := max(w-paneChromeW, 10)
	title := fmt.Sprintf("Dispatch #%d %s", pk.ticket.id.Number, oneLine(pk.ticket.title))
	if pk.again {
		title = fmt.Sprintf("Dispatch #%d again: %s", pk.ticket.id.Number, oneLine(pk.ticket.title))
	}
	lines := []string{styles.pageOn.Render(ansi.Truncate(title, inner, "…")), ""}
	field := func(f pickField, label, value string) {
		marker := "  "
		if pk.field == f {
			marker = selectedMarker
		}
		line := marker + styles.muted.Render(fmt.Sprintf("%-6s", label)) + " " + value
		if pk.field == f {
			line = styles.selected.Render(ansi.Truncate(line, inner, "…"))
		}
		lines = append(lines, line)
	}
	choice := func(text string, n int) string {
		if n > 1 {
			return "‹ " + text + " ›"
		}
		return text
	}

	name := pk.agentName()
	field(fieldAgent, "Agent", choice(core.AgentLabel(name), len(pk.agents))+"  "+pk.agentState())
	lines = append(lines, pk.agentProblems(inner)...)
	lines = append(lines, pk.otherProblems(inner)...)
	model := pk.model
	if model == "" {
		model = "default"
	}
	field(fieldModel, "Model", choice(model, max(len(pk.models()), 2)))
	field(fieldRepo, "Repo", pk.reposLine(inner-len(underAgent)))
	note := styles.muted.Render(pk.v.keys.Text(Picker, "none · {picker-type} to type one"))
	if pk.note != "" {
		note = oneLine(pk.note)
	}
	field(fieldNote, "Note", note)

	lines = append(lines, "")
	lines = append(lines, wrapItem("", styles.muted.Render(pk.footer()), inner)...)
	if len(lines) > height-2 {
		lines = lines[:max(height-2, 1)]
	}
	return styles.borderFocused.Width(w).Render(strings.Join(lines, "\n"))
}

// footer says what Enter will do: where the session starts, or that one
// starts in each of several repos, whose pull requests leave the ticket open
// (Phase 3 plan decision 13). In a project with several repos it names the
// chosen ones, which reposLine may have no room to show.
func (pk *picker) footer() string {
	repos := pk.chosenRepos()
	if len(repos) > 1 {
		return fmt.Sprintf("Starts one session in each of %s, in new worktrees, with the ticket and its comments as the first prompt. "+
			"Their pull requests won't close #%d when they merge.", reposText(repos), pk.ticket.id.Number)
	}
	branch := fmt.Sprintf("on branch pr-#%d", pk.ticket.id.Number)
	if pk.again {
		branch = fmt.Sprintf("on a new branch such as pr-#%d-2", pk.ticket.id.Number)
	}
	in := ""
	if len(pk.repos) > 1 {
		in = repoName(repos[0]) + ", in "
	}
	return fmt.Sprintf("Starts in %sa new worktree from %s, %s, with the ticket and its comments as the first prompt.", in, repos[0].Base, branch)
}

// reposLine draws the project's repos in width columns, each marked chosen
// or not, with ‹ › around the one under the cursor while the field is
// focused. When they don't all fit, that one is in sight, and … stands for
// the ones left out on either side. A project's only repo is just its name.
func (pk *picker) reposLine(width int) string {
	if len(pk.repos) == 1 {
		return repoName(pk.repos[0])
	}
	items := make([]string, len(pk.repos))
	for i, r := range pk.repos {
		mark, open, end := "[ ] ", " ", " "
		if pk.chosen[i] {
			mark = "[x] "
		}
		if i == pk.repo && pk.field == fieldRepo {
			open, end = "‹", "›"
		}
		items[i] = open + mark + repoName(r) + end
	}
	line := func(from, to int) string {
		s := strings.Join(items[from:to], " ")
		if from > 0 {
			s = "… " + s
		}
		if to < len(items) {
			s += " …"
		}
		return s
	}
	from, to := 0, pk.repo+1
	for from < pk.repo && lipgloss.Width(line(from, to)) > width {
		from++
	}
	for to < len(items) && lipgloss.Width(line(from, to+1)) <= width {
		to++
	}
	return ansi.Truncate(line(from, to), max(width, 0), "…")
}

// agentState is the chosen agent's check, beside its name.
func (pk *picker) agentState() string {
	name := pk.agentName()
	c := pk.checks[name]
	switch {
	case pk.v.opts.Drivers[name] == nil:
		return styles.failure.Render("✗ can't start it")
	case c == nil:
		return styles.muted.Render("checking…")
	case c.err != nil:
		return styles.blocked.Render("! couldn't check it")
	case core.Unavailable(name, c.status) != nil:
		return styles.failure.Render("✗ can't dispatch")
	}
	text := "ready"
	if c.status.Version != "" {
		text += " · " + c.status.Version
	}
	return styles.muted.Render("✓ " + text)
}

// underAgent indents the lines under the agent field to its value.
const underAgent = "         "

// agentProblems are the lines under the chosen agent: what keeps it from
// being dispatched to, each with its fix (US5.3), or why it couldn't be
// checked.
func (pk *picker) agentProblems(width int) []string {
	name := pk.agentName()
	if pk.v.opts.Drivers[name] == nil {
		return wrapItem(underAgent, styles.failure.Render(pk.v.keys.Text(Picker,
			"This build of Focus can't start %s. Press {picker-prev-choice} or {picker-next-choice} for another agent.", core.AgentLabel(name))), width)
	}
	if c := pk.checks[name]; c != nil && c.err != nil {
		return wrapItem(underAgent, styles.blocked.Render(c.err.Error()), width)
	}
	return pk.unavailable(name, underAgent, width)
}

// otherProblems are the lines for the agents that h and l can't choose, each
// with its fix (FR-032).
func (pk *picker) otherProblems(width int) []string {
	lead := underAgent + styles.failure.Render("✗") + " "
	var lines []string
	for i, name := range pk.agents {
		switch {
		case i == pk.agent:
		case pk.v.opts.Drivers[name] == nil:
			lines = append(lines, wrapItem(lead, styles.failure.Render("This build of Focus can't start "+core.AgentLabel(name)), width)...)
		default:
			lines = append(lines, pk.unavailable(name, lead, width)...)
		}
	}
	return lines
}

// unavailable are the lines for what keeps the agent called name from being
// dispatched to: each problem after lead, with its fix below it. There are
// none while its check isn't back, or when the check failed.
func (pk *picker) unavailable(name, lead string, width int) []string {
	c := pk.checks[name]
	if c == nil || c.err != nil {
		return nil
	}
	var un *core.AgentUnavailableError
	if !errors.As(core.Unavailable(name, c.status), &un) {
		return nil
	}
	if len(un.Problems) == 0 {
		return wrapItem(lead, styles.failure.Render(core.AgentLabel(name)+" isn't installed"), width)
	}
	indent := strings.Repeat(" ", lipgloss.Width(lead))
	var lines []string
	for _, p := range un.Problems {
		lines = append(lines, wrapItem(lead, styles.failure.Render(p.Message), width)...)
		if p.Fix != "" {
			lines = append(lines, wrapItem(indent, styles.muted.Render("fix: ")+p.Fix, width)...)
		}
	}
	return lines
}

// repoName is a repo as the picker shows it: its GitHub name, or its
// folder's name without one.
func repoName(r config.Repo) string {
	if r.GitHub.Owner != "" && r.GitHub.Name != "" {
		return r.GitHub.String()
	}
	return filepath.Base(r.Path)
}
