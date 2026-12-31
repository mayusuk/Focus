// Package tui is Focus's terminal UI (plan.md, Architecture, TUI): one
// router of views, each with a fixed pane layout; Normal and Insert modes;
// one action registry behind the keys and the : command line; key hints;
// and a status line with the counts on every view. It is built on Bubble
// Tea v2, Lip Gloss and Bubbles.
//
// The TUI talks to the rest of Focus only through the store (plan.md K10):
// it reads the change counter four times a second and reloads what it shows
// when the counter moves, so states update without a key press (FR-013).
package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
)

// Timings.
const (
	// WatchEvery is how often the TUI reads the store's change counter:
	// four times a second (plan.md K10).
	WatchEvery = 250 * time.Millisecond
	// MessageFor is how long a message stays in the status line.
	MessageFor = 5 * time.Second
	// readTimeout bounds one read of the counter, the counts and a view's
	// data.
	readTimeout = 2 * time.Second
)

// Mode is the input mode (FR-026): Normal, where keys run actions, and
// Insert, while the developer types a reply, a search, a filter or a
// command. Esc returns to Normal.
type Mode int

const (
	Normal Mode = iota
	Insert
)

func (m Mode) String() string {
	if m == Insert {
		return "INSERT"
	}
	return "NORMAL"
}

// Options configures a Model.
type Options struct {
	// Store is where the counts and the views' data come from; nil shows
	// zeros and loads nothing, for tests of keys alone.
	Store *store.Store
	// Views are the router's views; the first is where Focus opens. Nil
	// gives PlaceholderViews.
	Views []View
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// WatchEvery and MessageFor override the timings; zero takes the
	// defaults.
	WatchEvery, MessageFor time.Duration
	// KeyAction, when set, is told the name of each action a key runs, as
	// it runs, an overlay's too: the end-to-end suite checks that every action
	// is reached by its key (SC-004). Actions run from the command line are not
	// told.
	KeyAction func(name string)
	// WorkflowStarts returns the sessions workflows started, or tried to,
	// since it was last asked (core.Scheduler's Started). The model asks four
	// times a second, so it must not wait; nil when no workflow starts any.
	WorkflowStarts func() []core.WorkflowStart
	// Processes tells whether the outside session a click asks for still runs;
	// nil takes it as running while the store has it.
	Processes core.ProcessReader
	// PID is the TUI's pid, whose ui row the model keeps the front state
	// and focus reporting in. Run sets it; zero keeps neither, for tests
	// of keys alone.
	PID int
	// FocusReportWait overrides FocusReportWait; zero takes the default.
	FocusReportWait time.Duration
	// Keymap is keymap.toml, whose keys take the place of the default ones.
	// With any problem in it the default keys hold, and the views that are
	// KeymapShowers say what is wrong. Nil gives the default keys.
	Keymap *config.Keymap
	// rebind, when set, changes an action's default keys before they are
	// bound.
	rebind func(a *Action)
}

// Model is the TUI's Bubble Tea model.
type Model struct {
	reg *Registry
	// keymapChanged is how many actions Options.Keymap put on other keys,
	// and keymapProblems why it changed none.
	keymapChanged  int
	keymapProblems config.Problems
	// keymap is Options.Keymap, nil when it has problems and so doesn't count.
	keymap *config.Keymap

	st *store.Store
	// processes is Options.Processes.
	processes core.ProcessReader

	views map[ViewID]View
	// keyAction is Options.KeyAction.
	keyAction func(name string)
	// order is the views in the order they were given.
	order []ViewID
	// stack is the router's history: the view shown is the last one.
	stack []ViewID
	// switches counts the moves between views, also from one project or
	// session to another in the same view.
	switches int
	// focus is each view's focused pane, and zoom whether it is zoomed.
	focus map[ViewID]int
	zoom  map[ViewID]bool

	mode  Mode
	input *prompt
	// overlay is the panel open over the view, such as the dispatch picker.
	overlay Overlay
	// pending holds the keystrokes of a key not yet finished, such as the
	// first g of gg.
	pending []string
	// query is the last search, which n and N repeat.
	query string

	msg message
	// merged finds the sessions a merge made Done, to say so.
	merged mergeWatch
	// started holds what workflows started, to say so.
	started startWatch
	// standing is the line shown when there is no message (Stand).
	standing string

	counts    core.Totals
	countsErr error
	// changes is the change counter as last read, and read whether it has
	// been read yet.
	changes int64
	read    bool

	width, height int
	now           func() time.Time
	every, msgFor time.Duration

	// pid is Options.PID. front is the TUI's front state as its own
	// focus reports last said, and reporting whether its terminal reports
	// focus. focusAnswered is whether the terminal answered DECRQM.
	// frontW and reportW write them to the ui row in order.
	pid             int
	front           frontState
	reporting       store.FocusReporting
	focusAnswered   bool
	focusWait       time.Duration
	frontW, reportW *uiWriter
	// away is when an editor last had the terminal. The TUI could take no
	// open request then, so that time doesn't age one (RunEditor).
	away store.Away
}

// message is the status line's message: a confirmation, or an error.
type message struct {
	text    string
	failure bool
	until   time.Time
}

// New builds a Model with the shell's actions and its views' own. It
// fails when the actions don't make a valid registry.
func New(opts Options) (*Model, error) {
	views := opts.Views
	if views == nil {
		views = PlaceholderViews()
	}
	if len(views) == 0 {
		return nil, errors.New("tui: no views")
	}
	m := &Model{
		st:        opts.Store,
		processes: opts.Processes,
		keyAction: opts.KeyAction,
		started:   startWatch{take: opts.WorkflowStarts},
		views:     map[ViewID]View{},
		focus:     map[ViewID]int{},
		zoom:      map[ViewID]bool{},
		now:       opts.Now,
		every:     opts.WatchEvery,
		msgFor:    opts.MessageFor,
		pid:       opts.PID,
		reporting: store.FocusReportingUnknown,
		focusWait: opts.FocusReportWait,
		frontW:    &uiWriter{},
		reportW:   &uiWriter{},
	}
	if m.focusWait <= 0 {
		m.focusWait = FocusReportWait
	}
	if m.now == nil {
		m.now = time.Now
	}
	if m.every <= 0 {
		m.every = WatchEvery
	}
	if m.msgFor <= 0 {
		m.msgFor = MessageFor
	}
	actions := ShellActions()
	for _, v := range views {
		if _, dup := m.views[v.ID()]; dup {
			return nil, fmt.Errorf("tui: two views are called %q", v.ID())
		}
		if len(v.Panes()) == 0 {
			return nil, fmt.Errorf("tui: the %s view has no panes", v.ID())
		}
		m.views[v.ID()] = v
		m.order = append(m.order, v.ID())
		actions = append(actions, v.Actions()...)
	}
	if opts.rebind != nil {
		for i := range actions {
			opts.rebind(&actions[i])
		}
	}
	reg, err := NewRegistry(actions...)
	if err != nil {
		return nil, err
	}
	m.reg = reg
	if opts.Keymap != nil {
		m.reg, m.keymapChanged, m.keymapProblems = withKeymap(reg, m.order, opts.Keymap)
		if len(m.keymapProblems) == 0 {
			m.keymap = opts.Keymap
		}
		for _, v := range views {
			if s, ok := v.(KeymapShower); ok {
				s.ShowKeymapProblems(m.keymapProblems)
			}
		}
	}
	for _, v := range views {
		if n, ok := v.(KeyNamer); ok {
			n.SetKeys(m.keys())
		}
	}
	m.stack = []ViewID{views[0].ID()}
	return m, nil
}

// Registry returns the action registry.
func (m *Model) Registry() *Registry { return m.reg }

// Store returns the store the model reads, nil when it has none.
func (m *Model) Store() *store.Store { return m.st }

// Current returns the view shown.
func (m *Model) Current() View { return m.views[m.stack[len(m.stack)-1]] }

// Mode returns the input mode.
func (m *Model) Mode() Mode { return m.mode }

// Counts returns the counts as last read.
func (m *Model) Counts() core.Totals { return m.counts }

// Message returns the status line's message, and whether it is an error: the
// last one from Inform or Fail while it shows, and the standing line otherwise.
func (m *Model) Message() (string, bool) {
	if m.msg.text == "" {
		return m.standing, false
	}
	return m.msg.text, m.msg.failure
}

// Stand sets the line that shows whenever no message does, for as long as what
// it describes goes on; "" ends it. It neither replaces a message nor expires.
func (m *Model) Stand(text string) { m.standing = text }

// Inform shows a confirmation in the status line.
func (m *Model) Inform(text string) { m.msg = message{text: text, until: m.now().Add(m.msgFor)} }

// Fail shows an error in the status line.
func (m *Model) Fail(text string) {
	m.msg = message{text: text, failure: true, until: m.now().Add(m.msgFor)}
}

// Open shows view id on top of the one shown, and loads its data.
func (m *Model) Open(id ViewID) tea.Cmd {
	if _, ok := m.views[id]; !ok {
		m.Fail(fmt.Sprintf("There is no %s view", id))
		return nil
	}
	m.stack = append(m.stack, id)
	m.switches++
	return m.reload(false)
}

// Back returns to the view shown before, and reports false when there is
// none. A list of projects then selects the project the developer was in.
func (m *Model) Back() (tea.Cmd, bool) {
	if len(m.stack) < 2 {
		return nil, false
	}
	left := m.Current()
	m.stack = m.stack[:len(m.stack)-1]
	m.switches++
	if s, ok := m.Current().(ProjectSelector); ok {
		if p, ok := left.(ProjectNamer); ok && p.Project() != "" {
			s.SelectProject(p.Project())
		}
	}
	return m.reload(false), true
}

// GoTo shows view id: it goes back to it when it is in the router's
// history, as from the Diff view to the Project view, and opens it on top
// otherwise. Either way its data loads.
func (m *Model) GoTo(id ViewID) tea.Cmd {
	if _, ok := m.views[id]; !ok {
		m.Fail(fmt.Sprintf("There is no %s view", id))
		return nil
	}
	for i, v := range m.stack {
		if v == id {
			m.stack = m.stack[:i+1]
			m.switches++
			return m.reload(false)
		}
	}
	return m.Open(id)
}

// focused is the index of view v's focused pane: the first that shows when the
// one that had the focus is hidden.
func (m *Model) focused(v View) int {
	panes := v.Panes()
	i := min(m.focus[v.ID()], len(panes)-1)
	if panes[i].hidden() {
		return firstShown(panes)
	}
	return i
}

// FocusedPane returns the current view's focused pane.
func (m *Model) FocusedPane() *Pane { return m.Current().Panes()[m.focused(m.Current())] }

// FocusedList returns the list on the focused pane's page, nil when that
// page has none. While an overlay is open it is the overlay's, if it is a
// list.
func (m *Model) FocusedList() *List {
	if m.overlay != nil {
		if o, ok := m.overlay.(Lister); ok {
			return o.List()
		}
		return nil
	}
	if pg := m.FocusedPane().Page(); pg != nil {
		return pg.List
	}
	return nil
}

// focusedScroll is the text on the focused pane's page that scrolls, nil when
// there is none or an overlay is open.
func (m *Model) focusedScroll() *Scroll {
	if pg := m.FocusedPane().Page(); m.overlay == nil && pg != nil {
		return pg.Scroll
	}
	return nil
}

// Zoomed reports whether the current view's focused pane is zoomed.
func (m *Model) Zoomed() bool { return m.zoom[m.Current().ID()] }

// Init starts watching the store, with a first read at once, asks the
// terminal whether it reports focus, and starts each view's own work.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{m.reload(true), m.startFrontState()}
	for _, id := range m.order {
		if s, ok := m.views[id].(Starter); ok {
			cmds = append(cmds, s.Start(m))
		}
	}
	return tea.Batch(cmds...)
}

// ViewNamed returns the view called id, and false when the router has
// none.
func (m *Model) ViewNamed(id ViewID) (View, bool) {
	v, ok := m.views[id]
	return v, ok
}

// Reload reads the counts and the current view's data at once, as after
// the view's own data changed outside the store.
func (m *Model) Reload() tea.Cmd { return m.reload(false) }

// watchTick asks for the next read of the change counter.
type watchTick struct{}

// readDone is what one read of the store found.
type readDone struct {
	// tick is set on the watch's own reads, which schedule the next one.
	tick bool
	// unchanged means the counter had not moved, so nothing else was read.
	unchanged bool
	changes   int64
	totals    core.Totals
	// active are the unarchived sessions of every project.
	active []store.Session
	// countsErr is a failure to read the counter, the counts or active.
	countsErr error
	view      ViewID
	// switches is Model.switches when the read was asked for.
	switches int
	data     any
	viewErr  error
	// asked is what focus open asked of the TUI, claimed by this read, and
	// askErr a failure to read it.
	asked  []asked
	askErr error
}

// reload reads the counts and the current view's data whether or not the
// counter moved. With tick, it is the watch's first read.
func (m *Model) reload(tick bool) tea.Cmd { return m.readStore(true, tick) }

// readStore reads the change counter and, when it moved or force is set,
// the counts and the current view's data. It runs off the UI goroutine.
func (m *Model) readStore(force, tick bool) tea.Cmd {
	st := m.st
	if st == nil {
		if tick {
			return m.nextTick()
		}
		return nil
	}
	last, known, away, procs := m.changes, m.read, m.away, m.processes
	v, switches := m.Current(), m.switches
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
		defer cancel()
		out := readDone{tick: tick, view: v.ID(), switches: switches}
		n, err := st.Changes(ctx)
		if err != nil {
			out.countsErr = err
			return out
		}
		out.changes = n
		if !force && known && n == last {
			out.unchanged = true
			return out
		}
		out.asked, out.askErr = takeAsked(ctx, st, procs, m.now(), away)
		if out.totals, out.countsErr = core.Counts(ctx, st); out.countsErr == nil {
			out.active, out.countsErr = st.ActiveSessions(ctx)
		}
		out.data, out.viewErr = v.Load(ctx, st)
		return out
	}
}

func (m *Model) nextTick() tea.Cmd {
	return tea.Tick(m.every, func(time.Time) tea.Msg { return watchTick{} })
}

// applyRead takes in what a read found.
func (m *Model) applyRead(r readDone) tea.Cmd {
	var next tea.Cmd
	if r.tick {
		next = m.nextTick()
	}
	if r.countsErr != nil {
		if m.countsErr == nil || m.countsErr.Error() != r.countsErr.Error() {
			m.Fail("Couldn't read the counts: " + r.countsErr.Error())
		}
		m.countsErr = r.countsErr
		// Read everything again at the next tick, even if the counter has
		// not moved: the failed read may have been a passing one, and
		// nothing else would clear it until the store changes.
		m.read = false
		return next
	}
	if r.unchanged {
		return next
	}
	m.changes, m.read = r.changes, true
	m.counts, m.countsErr = r.totals, nil
	m.merged.read(r.active)
	if v := m.Current(); v.ID() == r.view {
		if r.viewErr != nil {
			m.Fail(fmt.Sprintf("Couldn't load the %s view: %v", v.Title(), r.viewErr))
			// As after a failed counts read: load again at the next tick,
			// or the view keeps its old rows until the store changes.
			m.read = false
		} else {
			v.Show(r.data)
			if s, ok := v.(ShownView); ok {
				s.Shown(m)
			}
		}
	}
	if r.switches != m.switches {
		// The developer has moved on since this read was asked for, so what it
		// found may be for another view, project or session, and not shown. Its
		// counter must not hide a change from what they see now: load that at
		// the next tick.
		m.read = false
	}
	m.announceMerged()
	return next
}

// Update handles a message.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if cmd, ok := m.frontMsg(msg); ok {
		return m, cmd
	}
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height = msg.Width, msg.Height
		m.fitInput()
	case watchTick:
		if !m.msg.until.IsZero() && !m.now().Before(m.msg.until) {
			m.msg = message{}
		}
		m.announceMerged()
		m.started.read()
		m.announceStarted()
		return m, m.readStore(false, true)
	case readDone:
		cmd := m.applyRead(msg)
		return m, tea.Batch(cmd, m.answer(msg))
	case tea.KeyPressMsg:
		return m, m.key(msg)
	case tea.PasteMsg:
		if m.input != nil {
			return m, m.edit(msg)
		}
	case tea.MouseClickMsg:
		m.click(msg.Mouse())
	case tea.MouseWheelMsg:
		m.wheel(msg.Mouse())
	default:
		// The views take what the shell doesn't, such as what their own
		// commands found. Anything else is left alone.
		var cmds []tea.Cmd
		for _, id := range m.order {
			if r, ok := m.views[id].(Receiver); ok {
				cmds = append(cmds, r.Receive(m, msg))
			}
		}
		return m, tea.Batch(cmds...)
	}
	return m, nil
}

// key handles a key press.
func (m *Model) key(msg tea.KeyPressMsg) tea.Cmd {
	if m.mode == Insert {
		return m.typeKey(msg)
	}
	k := msg.String()
	switch {
	case k == "ctrl+c" && m.overlay == nil:
		m.pending = nil
		m.Inform(m.quitText())
		return nil
	case k == "esc" && len(m.pending) > 0:
		m.pending = nil
		return nil
	}
	seq := strings.Join(append(append([]string(nil), m.pending...), k), " ")
	a, more := m.reg.Lookup(m.scope(), seq)
	switch {
	case a != nil:
		m.pending = nil
		if a.KeyNow != nil {
			if now, ok := m.reg.Action(a.KeyNow()); ok {
				a = now
			}
		}
		if m.keyAction != nil {
			m.keyAction(a.Name)
		}
		return a.Run(m)
	case more:
		m.pending = append(m.pending, k)
		return nil
	case len(m.pending) > 0:
		// The key doesn't finish the one started: drop the start and take
		// this key on its own.
		m.pending = nil
		return m.key(msg)
	}
	return nil
}

// Prompt is a line the developer types in Insert mode: a command, a
// search, and later a reply or a filter.
type Prompt struct {
	// Label goes in front of the text, such as ":" or "/".
	Label string
	// Short takes the label's place when the label doesn't fit the line;
	// empty for a label that is only cut.
	Short string
	// Text is the text to start with.
	Text string
	// Enter is what Enter does, such as "send", for the hint beside the
	// text; empty for none.
	Enter string
	// OnChange runs after each edit, with the text so far.
	OnChange func(m *Model, text string)
	// OnSubmit runs on Enter, back in Normal mode.
	OnSubmit func(m *Model, text string) tea.Cmd
	// OnCancel runs on Esc, back in Normal mode.
	OnCancel func(m *Model)
	// Complete runs on Tab and returns the completed text.
	Complete func(m *Model, text string) string
}

type prompt struct {
	Prompt
	ti textinput.Model
	// hint is the keys that send and cancel, as fitInput found room for.
	hint string
}

// StartInput opens a line to type in, in Insert mode.
func (m *Model) StartInput(p Prompt) tea.Cmd {
	ti := textinput.New()
	ti.Prompt = p.Label
	ti.SetVirtualCursor(false)
	ti.KeyMap.AcceptSuggestion.SetEnabled(false)
	ti.KeyMap.NextSuggestion.SetEnabled(false)
	ti.KeyMap.PrevSuggestion.SetEnabled(false)
	ti.SetValue(p.Text)
	ti.CursorEnd()
	m.input = &prompt{Prompt: p, ti: ti}
	m.fitInput()
	m.mode = Insert
	m.pending = nil
	return m.input.ti.Focus()
}

// inputMin is the room a label too wide for the line leaves for the text.
const inputMin = 10

// The hint beside the text being typed.
const (
	// hintedInputMin is the room for the text below which the hint gives way.
	hintedInputMin = 15
	// inputHintGap is the space between the text and the hint.
	inputHintGap = 2
)

// fitInput fits the line being typed to the screen's width, with the hint at
// its end where there is room (SC-008): Enter and Esc, or else Enter alone.
func (m *Model) fitInput() {
	if m.input == nil {
		return
	}
	ti := &m.input.ti
	label, room := m.input.Label, m.width-inputMin
	if m.input.Short != "" && lipgloss.Width(label) > room {
		label = m.input.Short
	}
	ti.Prompt = fitLabel(label, room)
	text := m.width - lipgloss.Width(ti.Prompt) - 1
	m.input.hint = ""
	if m.input.Enter != "" {
		enter := hintItem(KeyLabel("enter"), m.input.Enter)
		for _, hint := range []string{enter + "  " + hintItem(KeyLabel("esc"), "cancel"), enter} {
			if left := text - lipgloss.Width(hint) - inputHintGap; left >= hintedInputMin {
				m.input.hint, text = hint, left
				break
			}
		}
	}
	ti.SetWidth(max(text, 1))
}

// fitLabel cuts the middle out of a label wider than width, so a question's
// end, such as "[y/N]", shows with what is typed after it.
func fitLabel(label string, width int) string {
	w := lipgloss.Width(label)
	if w <= width || width < inputMin {
		return label
	}
	tail := width / 2
	return ansi.Truncate(label, width-tail, "…") + ansi.TruncateLeft(label, w-tail, "")
}

// typeKey handles a key in Insert mode: Esc and Ctrl-C cancel, Enter
// submits, Tab completes, and the rest edit the text.
func (m *Model) typeKey(msg tea.KeyPressMsg) tea.Cmd {
	p := m.input
	switch msg.String() {
	case "esc", "ctrl+c":
		m.cancelInput()
		return nil
	case "enter":
		m.input, m.mode = nil, Normal
		if p.OnSubmit != nil {
			return p.OnSubmit(m, p.ti.Value())
		}
		return nil
	case "tab":
		if p.Complete != nil {
			text := p.Complete(m, p.ti.Value())
			if text != p.ti.Value() {
				p.ti.SetValue(text)
				p.ti.CursorEnd()
				if p.OnChange != nil {
					p.OnChange(m, text)
				}
			}
		}
		return nil
	}
	return m.edit(msg)
}

// cancelInput leaves Insert mode as Esc does, dropping the text typed. In
// Normal mode it does nothing.
func (m *Model) cancelInput() {
	p := m.input
	if p == nil {
		return
	}
	m.input, m.mode = nil, Normal
	if p.OnCancel != nil {
		p.OnCancel(m)
	}
}

// edit passes a key or a paste to the text input.
func (m *Model) edit(msg tea.Msg) tea.Cmd {
	p := m.input
	before := p.ti.Value()
	var cmd tea.Cmd
	p.ti, cmd = p.ti.Update(msg)
	if after := p.ti.Value(); after != before && p.OnChange != nil {
		p.OnChange(m, after)
	}
	return cmd
}

// rect is a pane's place on the screen.
type rect struct{ x, y, w, h int }

func (r rect) contains(x, y int) bool {
	return x >= r.x && x < r.x+r.w && y >= r.y && y < r.y+r.h
}

// bodyHeight is the height left for the panes, above the hints and the
// status line.
func (m *Model) bodyHeight() int { return max(m.height-2, 0) }

// layout returns the place of each of the current view's panes, with an
// empty rect for a pane hidden by a zoom.
func (m *Model) layout() []rect {
	v := m.Current()
	panes := v.Panes()
	out := make([]rect, len(panes))
	h := m.bodyHeight()
	if m.zoom[v.ID()] {
		out[m.focused(v)] = rect{w: m.width, h: h}
		return out
	}
	x := 0
	for i, w := range paneWidths(panes, m.width) {
		out[i] = rect{x: x, w: w, h: h}
		x += w
	}
	return out
}

// click focuses the pane under the mouse and selects the row clicked.
func (m *Model) click(ms tea.Mouse) {
	if ms.Button != tea.MouseLeft || m.mode == Insert || m.overlay != nil {
		return
	}
	v := m.Current()
	for i, r := range m.layout() {
		if !r.contains(ms.X, ms.Y) {
			continue
		}
		m.focus[v.ID()] = i
		pg := v.Panes()[i].Page()
		if pg == nil || pg.List == nil {
			return
		}
		// The list starts below the top border, the header and what sits
		// above it; a click on the border selects nothing.
		top := paneTop + len(pg.above(r.w-paneChromeW, max(r.h-paneChromeH, 0)))
		if row, ok := pg.List.RowAt(ms.Y-r.y-top, r.w-paneChromeW); ok && ms.X > r.x && ms.X < r.x+r.w-1 {
			pg.List.Select(row)
		}
		return
	}
}

// wheel scrolls the list under the mouse by moving its selection, or the text
// there by a line.
func (m *Model) wheel(ms tea.Mouse) {
	if m.overlay != nil {
		return
	}
	delta := 0
	switch ms.Button {
	case tea.MouseWheelDown:
		delta = 1
	case tea.MouseWheelUp:
		delta = -1
	default:
		return
	}
	v := m.Current()
	for i, r := range m.layout() {
		if r.contains(ms.X, ms.Y) {
			switch pg := v.Panes()[i].Page(); {
			case pg == nil:
			case pg.List != nil:
				pg.List.Move(delta)
			case pg.Scroll != nil:
				pg.Scroll.Move(delta)
			}
			return
		}
	}
}

// View draws the screen: the panes, the key hints or the line being
// typed, and the status line.
func (m *Model) View() tea.View {
	v := tea.NewView(m.Render())
	v.AltScreen = true
	v.MouseMode = tea.MouseModeCellMotion
	// The terminal's focus reports say whether Focus is in front, for the
	// ui row (plan decision 2).
	v.ReportFocus = true
	v.WindowTitle = "Focus"
	if m.input != nil && m.height >= 2 {
		if c := m.input.ti.Cursor(); c != nil {
			c.Y = m.height - 2
			v.Cursor = c
		}
	}
	return v
}

// Render draws the screen as a string, without the cursor.
func (m *Model) Render() string {
	if m.width <= 0 || m.height <= 0 {
		return ""
	}
	var parts []string
	if h := m.bodyHeight(); h > 0 {
		parts = append(parts, m.renderBody(h))
	}
	if m.height >= 2 {
		parts = append(parts, m.renderLine())
	}
	parts = append(parts, m.renderStatus())
	return strings.Join(parts, "\n")
}

func (m *Model) renderBody(height int) string {
	v := m.Current()
	panes := v.Panes()
	focused, several := m.focused(v), shownPanes(panes) > 1
	var cols []string
	for i, r := range m.layout() {
		if r.w == 0 {
			continue
		}
		cols = append(cols, panes[i].render(r.w, height, i == focused && several))
	}
	body := lipgloss.JoinHorizontal(lipgloss.Top, cols...)
	if m.overlay != nil {
		body = m.overlayBody(body, m.width, height)
	}
	return body
}

// renderLine draws the line above the status line: what is being typed in
// Insert mode, and the key hints otherwise, the overlay's while one is open.
func (m *Model) renderLine() string {
	switch {
	case m.input != nil:
		return m.inputLine()
	case m.overlay != nil:
		return m.overlayHints()
	}
	return m.hintLine()
}

// inputLine draws the line being typed, and its hint at the right.
func (m *Model) inputLine() string {
	hint := m.input.hint
	if hint == "" {
		return ansi.Truncate(m.input.ti.View(), m.width, "")
	}
	room := m.width - lipgloss.Width(hint)
	line := ansi.Truncate(m.input.ti.View(), room-inputHintGap, "")
	return line + strings.Repeat(" ", room-lipgloss.Width(line)) + hint
}

// hintLine draws the current view's key hints, as many as fit before the key
// of help (FR-028).
func (m *Model) hintLine() string {
	v := m.Current()
	var items []string
	for _, name := range v.Hints() {
		key, ok := m.reg.Key(v.ID(), name)
		if !ok {
			continue
		}
		a, _ := m.reg.Action(name)
		items = append(items, hintItem(KeyLabel(key), a.hintNow()))
	}
	return m.fitHints(items)
}

// renderStatus draws the status line: the mode, where the developer is, a
// message, any keys of a key not yet finished, and the counts (FR-015).
func (m *Model) renderStatus() string {
	badge := styles.normal
	if m.mode == Insert {
		badge = styles.insert
	}
	var crumb []string
	for _, id := range m.stack {
		crumb = append(crumb, m.views[id].Title())
	}
	left := badge.Render(" "+m.mode.String()+" ") + " " + strings.Join(crumb, " › ")
	if text, failure := m.Message(); text != "" {
		style := styles.info
		if failure {
			style = styles.failure
		}
		left += "  " + style.Render(text)
	}
	right := m.countsText()
	if len(m.pending) > 0 {
		right = styles.pending.Render(strings.Join(m.pending, "")) + "  " + right
	}
	room := m.width - lipgloss.Width(right) - 1
	if room < 1 {
		return ansi.Truncate(right, m.width, "")
	}
	left = ansi.Truncate(left, room, "…")
	gap := m.width - lipgloss.Width(left) - lipgloss.Width(right)
	return left + strings.Repeat(" ", max(gap, 1)) + right
}

// countsText is the counts across all projects, as focus status prints
// them: amber when a session is blocked, blue when one is ready for
// review.
func (m *Model) countsText() string {
	if m.countsErr != nil {
		return styles.failure.Render(core.StatusUnavailable)
	}
	c := m.counts.Count
	style := styles.quiet
	switch {
	case c.Blocked > 0:
		style = styles.blocked
	case c.Review > 0:
		style = styles.review
	}
	return style.Render(c.StatusLine())
}
