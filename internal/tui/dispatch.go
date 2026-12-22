package tui

import (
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
	"github.com/mayusuk/focus/internal/tracker"
)

// Timings of a dispatch.
const (
	// AgentCheckTimeout bounds the picker's check of one agent.
	AgentCheckTimeout = 30 * time.Second
	// DispatchTimeout bounds one dispatch: the agent's check, reading the
	// ticket, fetching the base branch, the worktree and the start.
	DispatchTimeout = 2 * time.Minute
)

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
		out    core.Dispatched
		err    error
	}
)

// SetConfig gives the view the config, whose projects the picker
// dispatches in; the Projects view's reads of the config reach it too.
func (v *ProjectView) SetConfig(cfg *config.Config, err error) {
	v.cfg, v.cfgErr = cfg, err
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
	}
	return nil
}

// configProject is the project shown, as the config names it.
func (v *ProjectView) configProject() (config.Project, error) {
	name := v.Project()
	switch {
	case v.cfgErr != nil:
		return config.Project{}, errors.New("Focus can't dispatch while the config has problems: the Projects view shows them, and e fixes them")
	case v.cfg == nil:
		return config.Project{}, errors.New("Focus is still reading the config; try again in a moment")
	}
	p := v.cfg.Project(name)
	if p == nil {
		return config.Project{}, fmt.Errorf("the config has no project called %q any more", name)
	}
	return *p, nil
}

// dispatch is d: on a backlog ticket it opens the picker (US1.1); on a
// Stopped or Done session's row, or a ticket group's, it dispatches the
// ticket again, after the warning (US1.5).
func (v *ProjectView) dispatch(m *Model) tea.Cmd {
	r, _ := v.shown().Selected()
	switch r := r.(type) {
	case ticketRow:
		return v.openPicker(m, dispatchTicket{id: tracker.TicketID{Repo: r.t.Repo, Number: r.t.Number}, title: r.t.Title}, "", false)
	case sessionRow, groupRow:
		return v.dispatchAgain(m)
	}
	m.Inform("Select a backlog ticket to dispatch it")
	return nil
}

// dispatchAgain warns that the selected session's ticket already has a
// session, and opens the picker for a second one on a yes (FR-007, US1.5),
// with the session's own agent chosen. Only y or yes is a yes. A ticket
// group's row stands for its ticket, once every session is Stopped or Done.
func (v *ProjectView) dispatchAgain(m *Model) tea.Cmd {
	if g, ok := v.selectedGroup(); ok {
		if !g.g.finished() {
			m.Inform(fmt.Sprintf("Dispatch again works once every session of %s is Stopped or Done: %s",
				ticketName(g.g.first().session), g.reposText()))
			return nil
		}
		return v.askAgain(m, g.g.first())
	}
	row, ok := v.selectedSession()
	if !ok {
		m.Inform("Select a Stopped or Done session to dispatch its ticket again")
		return nil
	}
	s := row.sd.session
	if refuse(m, "dispatch", row) {
		return nil
	}
	if st, ok := row.status(); s.TicketNumber != 0 && (!ok || (st.State != rules.Stopped && st.State != rules.Done)) {
		text := "Starting"
		if ok {
			text = st.String()
		}
		m.Inform(fmt.Sprintf("%s already has a session, which is %s; dispatch again works on a Stopped or Done session", label(s), text))
		return nil
	}
	return v.askAgain(m, row.sd)
}

// askAgain asks before it opens the picker for a second session on session
// sd's ticket. Without the project's config a yes could dispatch nothing, so
// it says why instead of asking.
func (v *ProjectView) askAgain(m *Model, sd sessionData) tea.Cmd {
	s := sd.session
	if s.TicketNumber == 0 {
		m.Inform("This session has no ticket to dispatch again")
		return nil
	}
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
	if v.starting[t.key()] {
		m.Inform(fmt.Sprintf("#%d is already starting", t.id.Number))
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

// startDispatch closes the picker and dispatches off the UI goroutine. The
// ticket's row shows Starting… until it is done.
func (v *ProjectView) startDispatch(m *Model, req core.DispatchRequest, t dispatchTicket) tea.Cmd {
	m.CloseOverlay()
	v.picker = nil
	if v.starting == nil {
		v.starting = map[string]bool{}
	}
	v.starting[t.key()] = true
	v.setRows()
	m.Inform(fmt.Sprintf("Starting %s on #%d…", core.AgentLabel(req.Agent), t.id.Number))
	run := v.opts.Dispatch
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), DispatchTimeout)
		defer cancel()
		out, err := run(ctx, req)
		return dispatchDone{ticket: t, agent: req.Agent, model: req.Model, out: out, err: err}
	}
}

// dispatched takes in what a dispatch did: the new session is selected and
// said so, or the error shows in the message area. A session that failed
// to start shows Failed on its row, as the store has it. Until the reload
// brings the new session, its ticket's row stays Starting… (Show).
func (v *ProjectView) dispatched(m *Model, d dispatchDone) tea.Cmd {
	key := d.ticket.key()
	if id := d.out.Session.ID; id != "" && d.out.Session.Project == v.Project() {
		v.selectKey = sessionKey(id)
		if v.started == nil {
			v.started = map[string]string{}
		}
		v.started[key] = id
	} else {
		delete(v.starting, key)
		v.setRows()
	}
	if d.err != nil {
		m.Fail(fmt.Sprintf("Couldn't dispatch #%d: %v", d.ticket.id.Number, d.err))
		return m.Reload()
	}
	s := d.out.Session
	model := s.Model
	if model == "" {
		model = "its default model"
	}
	text := fmt.Sprintf("Started %s · %s on #%d in a new worktree, on %s.", core.AgentLabel(s.Agent), model, d.ticket.id.Number, s.Branch)
	if len(d.out.Warnings) > 0 {
		text += " " + strings.Join(d.out.Warnings, "; ")
	}
	m.Inform(text)
	return m.Reload()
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
// h and l don't choose it (US5.3).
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
	repos []config.Repo
	repo  int
	note  string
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

// Key handles the picker's keys.
func (pk *picker) Key(m *Model, msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "ctrl+c":
		m.CloseOverlay()
		pk.v.picker = nil
		m.Inform("Dispatch cancelled")
	case "enter":
		return pk.submit(m)
	case "j", "down", "tab":
		pk.field = min(pk.field+1, numFields-1)
	case "k", "up", "shift+tab":
		pk.field = max(pk.field-1, 0)
	case "h", "left":
		pk.change(m, -1)
	case "l", "right":
		pk.change(m, 1)
	case "i", "a":
		if pk.field == fieldModel {
			return pk.typeModel(m)
		}
		return pk.typeNote(m)
	}
	return nil
}

// change moves the focused field's choice by delta, wrapping around.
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
		Repos:   []config.Repo{pk.repos[pk.repo]},
		Note:    strings.TrimSpace(pk.note),
		Again:   pk.again,
	}
	return pk.v.startDispatch(m, req, pk.ticket)
}

// Hints are the picker's keys.
func (pk *picker) Hints() []KeyHint {
	return []KeyHint{{"Enter", "start"}, {"j/k", "field"}, {"h/l", "change"}, {"i", "type"}, {"Esc", "cancel"}}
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
	field(fieldRepo, "Repo", choice(repoName(pk.repos[pk.repo]), len(pk.repos)))
	note := styles.muted.Render("none · i to type one")
	if pk.note != "" {
		note = oneLine(pk.note)
	}
	field(fieldNote, "Note", note)

	lines = append(lines, "")
	branch := fmt.Sprintf("on branch pr-#%d", pk.ticket.id.Number)
	if pk.again {
		branch = fmt.Sprintf("on a new branch such as pr-#%d-2", pk.ticket.id.Number)
	}
	base := pk.repos[pk.repo].Base
	footer := fmt.Sprintf("Starts in a new worktree from %s, %s, with the ticket and its comments as the first prompt.", base, branch)
	lines = append(lines, wrapItem("", styles.muted.Render(footer), inner)...)
	if len(lines) > height-2 {
		lines = lines[:max(height-2, 1)]
	}
	return styles.borderFocused.Width(w).Render(strings.Join(lines, "\n"))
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
		return wrapItem(underAgent, styles.failure.Render("This build of Focus can't start "+core.AgentLabel(name)+". Press h or l for another agent."), width)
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
