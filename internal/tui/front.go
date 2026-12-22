package tui

import (
	"context"
	"errors"
	"io"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/store"
)

// FocusReportWait is how long the TUI waits for the terminal to answer
// whether it reports focus (DECRQM for mode 1004) before taking no answer
// as no (plan decision 2).
const FocusReportWait = time.Second

// The front state's messages.
type (
	// focusReportTimeout ends the wait for the DECRQM answer.
	focusReportTimeout struct{}
	// uiWriteFailed is a front state or focus reporting the ui row
	// didn't take.
	uiWriteFailed struct{ err error }
)

// frontState is whether the TUI is in front, and what said so.
type frontState struct {
	front  bool
	source store.FrontSource
}

// uiWriter writes one of the ui row's fields off the UI goroutine, in the
// order the model decided its values. Each write takes a number on the UI
// goroutine, and a write whose number is older than one already written is
// dropped, so two quick focus changes can't land in the wrong order.
type uiWriter struct {
	// next is the last number handed out, used on the UI goroutine only.
	next uint64

	mu   sync.Mutex
	done uint64
	// failed is whether write number done didn't reach the row.
	failed bool
}

// take hands out the next write's number. Call it on the UI goroutine.
func (w *uiWriter) take() uint64 {
	w.next++
	return w.next
}

// write runs fn as write number n, unless a later write ran already.
func (w *uiWriter) write(n uint64, fn func(ctx context.Context) error) error {
	w.mu.Lock()
	defer w.mu.Unlock()
	if n <= w.done {
		return nil
	}
	w.done = n
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	err := fn(ctx)
	w.failed = err != nil
	// The row is gone or another TUI's: the heartbeat puts it back.
	if errors.Is(err, store.ErrNotFound) {
		return nil
	}
	return err
}

// settled reports whether the last write handed out has reached the row,
// waiting for one that is running. It is false after a write that failed,
// until a later one succeeds. Call it on the UI goroutine.
func (w *uiWriter) settled() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.done == w.next && !w.failed
}

// recordsUI reports whether the model keeps the ui row: it has a store and
// knows its pid, as under Run.
func (m *Model) recordsUI() bool { return m.st != nil && m.pid > 0 }

// startFrontState asks the terminal whether it reports focus, and when to
// stop waiting for the answer.
func (m *Model) startFrontState() tea.Cmd {
	if !m.recordsUI() {
		return nil
	}
	return tea.Batch(
		tea.Raw(ansi.RequestModeFocusEvent),
		tea.Tick(m.focusWait, func(time.Time) tea.Msg { return focusReportTimeout{} }),
	)
}

// frontMsg handles the messages about the front state, and reports false
// for any other message.
func (m *Model) frontMsg(msg tea.Msg) (tea.Cmd, bool) {
	switch msg := msg.(type) {
	case tea.FocusMsg:
		return m.focusChanged(true), true
	case tea.BlurMsg:
		return m.focusChanged(false), true
	case tea.ModeReportMsg:
		if msg.Mode != ansi.ModeFocusEvent {
			return nil, false
		}
		m.focusAnswered = true
		// Set or reset can be changed, so focus events will come;
		// permanently reset, or not recognised, means they never will.
		r := store.FocusReportingYes
		if msg.Value.IsNotRecognized() || msg.Value == ansi.ModePermanentlyReset {
			r = store.FocusReportingNo
		}
		return m.recordFocusReporting(r), true
	case focusReportTimeout:
		if m.focusAnswered || m.reporting != store.FocusReportingUnknown {
			return nil, true
		}
		return m.recordFocusReporting(store.FocusReportingNo), true
	case uiWriteFailed:
		m.Fail("Couldn't record whether Focus is in front: " + msg.err.Error())
		return nil, true
	}
	return nil, false
}

// focusChanged takes a focus report: the TUI's window came to the front,
// or went behind. It is written at once, not at the next heartbeat. A
// focus report also shows that the terminal reports focus, whatever it
// answered to DECRQM.
func (m *Model) focusChanged(front bool) tea.Cmd {
	m.front = frontState{front: front, source: store.FrontFocusEvent}
	if !m.recordsUI() {
		return nil
	}
	cmds := []tea.Cmd{m.recordFront(m.front)}
	if m.reporting != store.FocusReportingYes {
		cmds = append(cmds, m.recordFocusReporting(store.FocusReportingYes))
	}
	return tea.Batch(cmds...)
}

// recordFront writes f to the ui row off the UI goroutine.
func (m *Model) recordFront(f frontState) tea.Cmd {
	st, pid, w := m.st, m.pid, m.frontW
	n := w.take()
	return func() tea.Msg {
		err := w.write(n, func(ctx context.Context) error {
			_, err := st.SetFront(ctx, pid, f.front, f.source)
			return err
		})
		if err != nil {
			return uiWriteFailed{err: err}
		}
		return nil
	}
}

// recordFocusReporting writes whether the terminal reports focus to the ui
// row off the UI goroutine.
func (m *Model) recordFocusReporting(r store.FocusReporting) tea.Cmd {
	m.reporting = r
	if !m.recordsUI() {
		return nil
	}
	st, pid, w := m.st, m.pid, m.reportW
	n := w.take()
	return func() tea.Msg {
		err := w.write(n, func(ctx context.Context) error {
			_, err := st.SetFocusReporting(ctx, pid, r)
			return err
		})
		if err != nil {
			return uiWriteFailed{err: err}
		}
		return nil
	}
}

// RunEditor hands the terminal to an editor, c, and sends done's message
// when it exits. Every editor the TUI opens goes through here.
//
// While the editor runs, the ui row says Focus is not in front, with
// source editor (US9.4), so a session that blocks meanwhile notifies. When
// the editor exits, the front state from just before it opened (frontNow) is
// put back, before the terminal is handed back: the next focus report, which
// comes after, then wins.
//
// Bubble Tea handles no messages meanwhile, so a click on a notification
// waits. The time the editor ran is kept in m.away, so that the click still
// opens its session however long the edit took (FR-039).
func (m *Model) RunEditor(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
	// Bubble Tea runs the editor on its event loop, between messages, so the
	// model can be read and written in before and after.
	var from time.Time
	e := &editorExec{
		cmd:    c,
		before: func() { from = m.now() },
		after:  func() { m.away = store.Away{From: from, Until: m.now()} },
	}
	if m.recordsUI() {
		st, pid, w := m.st, m.pid, m.frontW
		set := func(f frontState) {
			n := w.take()
			w.write(n, func(ctx context.Context) error { //nolint:errcheck // the editor runs whatever the row says
				_, err := st.SetFront(ctx, pid, f.front, f.source)
				return err
			})
		}
		began, ended := e.before, e.after
		e.before = func() {
			began()
			m.front = m.frontNow()
			set(frontState{front: false, source: store.FrontEditor})
		}
		e.after = func() {
			ended()
			set(m.front)
		}
	}
	return tea.Exec(e, done)
}

// frontNow is the front state as last reported. While the TUI is attached to
// a session, tmux's hooks report it to the ui row and m.front stays as it
// was before the attach, so the row is newer than m.front, unless the last
// write of m.front is still to run, or failed. A row that is unreadable,
// another TUI's, or still an editor's says nothing: then it is m.front. Call
// it on the UI goroutine.
func (m *Model) frontNow() frontState {
	if !m.frontW.settled() {
		return m.front
	}
	ctx, cancel := context.WithTimeout(context.Background(), readTimeout)
	defer cancel()
	u, err := m.st.GetUI(ctx)
	if err != nil || u.PID != m.pid || u.FrontSource == store.FrontEditor {
		return m.front
	}
	return frontState{front: u.Front, source: u.FrontSource}
}

// editorExec runs an editor with Bubble Tea stepped aside, with before
// and after around it.
type editorExec struct {
	cmd           *exec.Cmd
	before, after func()
}

func (e *editorExec) Run() error {
	// A terminal that resumes programs gives Focus a token in its
	// environment: the editor must not be resumed in Focus's place.
	e.cmd.Env = slices.DeleteFunc(e.cmd.Environ(), func(kv string) bool {
		return strings.HasPrefix(kv, ansi.ProgramResumeTokenEnv+"=")
	})
	if e.before != nil {
		e.before()
	}
	if e.after != nil {
		defer e.after()
	}
	return e.cmd.Run()
}

// The editor uses the program's terminal, unless it was given streams.
func (e *editorExec) SetStdin(r io.Reader) {
	if e.cmd.Stdin == nil {
		e.cmd.Stdin = r
	}
}

func (e *editorExec) SetStdout(w io.Writer) {
	if e.cmd.Stdout == nil {
		e.cmd.Stdout = w
	}
}

func (e *editorExec) SetStderr(w io.Writer) {
	if e.cmd.Stderr == nil {
		e.cmd.Stderr = w
	}
}
