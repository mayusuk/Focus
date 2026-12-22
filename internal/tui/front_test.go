package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/teatest/v2"

	"github.com/mayusuk/focus/internal/store"
)

const testPID = 4242

// uiStore is a store holding the TUI's record, as Run writes it at start.
func uiStore(t *testing.T) *store.Store {
	t.Helper()
	st := newStore(t)
	if err := st.PutUI(ctx, store.UI{PID: testPID, TTY: "/dev/ttys003"}); err != nil {
		t.Fatal(err)
	}
	return st
}

// waitUI waits until the TUI's record satisfies cond.
func waitUI(t *testing.T, st *store.Store, what string, cond func(u store.UI) bool) store.UI {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		u, err := st.GetUI(ctx)
		if err == nil && cond(u) {
			return u
		}
		if time.Now().After(deadline) {
			t.Fatalf("not %s within 5s: ui row %+v, %v", what, u, err)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func isFront(front bool, src store.FrontSource) func(store.UI) bool {
	return func(u store.UI) bool { return u.Front == front && u.FrontSource == src }
}

func hasReporting(r store.FocusReporting) func(store.UI) bool {
	return func(u store.UI) bool { return u.FocusReporting == r }
}

// TestFocusEventsUpdateTheRow: the terminal's focus reports set the ui
// row's front state at once, and show that the terminal reports focus.
func TestFocusEventsUpdateTheRow(t *testing.T) {
	st := uiStore(t)
	p := start(t, Options{Store: st, Views: []View{newListView("a", 3)}, PID: testPID, FocusReportWait: time.Hour})
	u := waitUI(t, st, "read", func(store.UI) bool { return true })
	if u.Front || u.FrontSource != store.FrontNone || u.FocusReporting != store.FocusReportingUnknown {
		t.Errorf("before any report, ui row = %+v; want not in front, no source, reporting unknown", u)
	}

	p.tm.Send(tea.FocusMsg{})
	waitUI(t, st, "in front from a focus event", isFront(true, store.FrontFocusEvent))
	u = waitUI(t, st, "focus reporting yes after a focus event", hasReporting(store.FocusReportingYes))
	if u.TTY != "/dev/ttys003" || u.PID != testPID {
		t.Errorf("a focus event changed the rest of the row: %+v", u)
	}
	p.tm.Send(tea.BlurMsg{})
	waitUI(t, st, "behind from a blur event", isFront(false, store.FrontFocusEvent))

	// Quick changes land in order.
	for range 10 {
		p.tm.Send(tea.FocusMsg{})
		p.tm.Send(tea.BlurMsg{})
	}
	p.tm.Send(tea.FocusMsg{})
	// The row is in front after some of the earlier changes too, so wait
	// until the last write has landed before checking it.
	p.waitFor(5*time.Second, "the last front state isn't in the ui row", func(m *Model) bool { return m.frontW.settled() })
	waitUI(t, st, "in front after quick changes", isFront(true, store.FrontFocusEvent))
	time.Sleep(50 * time.Millisecond) // an older write that isn't dropped would land by now
	if u := waitUI(t, st, "read", func(store.UI) bool { return true }); !u.Front {
		t.Errorf("after quick changes ending in front, ui row = %+v", u)
	}
}

// TestFocusEventsWithoutAPID: a model that doesn't know its pid, as in
// tests of keys alone, writes nothing.
func TestFocusEventsWithoutAPID(t *testing.T) {
	st := uiStore(t)
	p := start(t, Options{Store: st, Views: []View{newListView("a", 3)}})
	before, err := st.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	p.tm.Send(tea.FocusMsg{})
	p.tm.Send(tea.ModeReportMsg{Mode: ansi.ModeFocusEvent, Value: ansi.ModeReset})
	var front frontState
	p.look(func(m *Model) { front = m.front })
	if front != (frontState{front: true, source: store.FrontFocusEvent}) {
		t.Errorf("the model's front state = %+v, want in front from a focus event", front)
	}
	time.Sleep(50 * time.Millisecond)
	if after, _ := st.Changes(ctx); after != before {
		t.Errorf("the store changed (%d to %d)", before, after)
	}
}

// TestFocusReportingAnswers: the DECRQM answer for mode 1004 says whether
// the terminal reports focus. Not recognised, or permanently reset, is no.
func TestFocusReportingAnswers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		value ansi.ModeSetting
		want  store.FocusReporting
	}{
		{"not recognised", ansi.ModeNotRecognized, store.FocusReportingNo},
		{"permanently reset", ansi.ModePermanentlyReset, store.FocusReportingNo},
		{"reset", ansi.ModeReset, store.FocusReportingYes},
		{"set", ansi.ModeSet, store.FocusReportingYes},
	} {
		t.Run(tc.name, func(t *testing.T) {
			st := uiStore(t)
			p := start(t, Options{Store: st, Views: []View{newListView("a", 3)}, PID: testPID,
				FocusReportWait: 100 * time.Millisecond})
			// Another mode's answer says nothing about focus.
			p.tm.Send(tea.ModeReportMsg{Mode: ansi.ModeSynchronizedOutput, Value: ansi.ModeNotRecognized})
			p.tm.Send(tea.ModeReportMsg{Mode: ansi.ModeFocusEvent, Value: tc.value})
			waitUI(t, st, "the answer recorded", hasReporting(tc.want))
			// The answer came, so the wait's end changes nothing.
			time.Sleep(200 * time.Millisecond)
			u := waitUI(t, st, "read", func(store.UI) bool { return true })
			if u.FocusReporting != tc.want {
				t.Errorf("after the wait, focus reporting = %q, want %q", u.FocusReporting, tc.want)
			}
			if u.Front || u.FrontSource != store.FrontNone {
				t.Errorf("an answer set the front state: %+v", u)
			}
		})
	}
}

// TestFocusReportingNoAnswer: no answer within the wait is no, and the TUI
// is still not in front: no focus event yet is never in front.
func TestFocusReportingNoAnswer(t *testing.T) {
	st := uiStore(t)
	start(t, Options{Store: st, Views: []View{newListView("a", 3)}, PID: testPID,
		FocusReportWait: 50 * time.Millisecond})
	u := waitUI(t, st, "no answer recorded as no", hasReporting(store.FocusReportingNo))
	if u.Front || u.FrontSource != store.FrontNone || u.InFront(time.Now(), HeartbeatEvery) {
		t.Errorf("with no focus event, ui row = %+v; want not in front", u)
	}
}

// TestFocusReportRequest: the TUI asks the terminal for mode 1004 at start
// and turns focus reporting on.
func TestFocusReportRequest(t *testing.T) {
	st := uiStore(t)
	p := start(t, Options{Store: st, Views: []View{newListView("a", 3)}, PID: testPID})
	var seen []byte
	teatest.WaitFor(t, p.tm.Output(), func(b []byte) bool {
		seen = append(seen, b...)
		return bytes.Contains(seen, []byte(ansi.RequestModeFocusEvent)) && bytes.Contains(seen, []byte(ansi.SetModeFocusEvent))
	}, teatest.WithDuration(5*time.Second))
	var report bool
	p.look(func(m *Model) { report = m.View().ReportFocus })
	if !report {
		t.Error("the view doesn't ask for focus reports")
	}
}

// blockingEditor writes an editor script that marks dir/started, then waits
// for dir/release before it exits.
func blockingEditor(t *testing.T, dir string) string {
	t.Helper()
	script := filepath.Join(dir, "editor")
	body := "#!/bin/sh\ntouch '" + filepath.Join(dir, "started") + "'\n" +
		"while [ ! -e '" + filepath.Join(dir, "release") + "' ]; do sleep 0.02; done\n"
	if err := os.WriteFile(script, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	return script
}

func waitFile(t *testing.T, path string) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		if _, err := os.Stat(path); err == nil {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("no %s within 10s", path)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

// TestEditorClearsTheFrontState: while the config's editor runs, Focus is
// not in front, with source editor (US9.4); when it exits, the TUI's own
// front state from before is put back, until the next focus report.
func TestEditorClearsTheFrontState(t *testing.T) {
	for _, tc := range []struct {
		name   string
		before tea.Msg
		want   frontState
	}{
		{"in front before", tea.FocusMsg{}, frontState{front: true, source: store.FrontFocusEvent}},
		{"behind before", tea.BlurMsg{}, frontState{front: false, source: store.FrontFocusEvent}},
		{"no report before", nil, frontState{front: false, source: store.FrontNone}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			editDir := t.TempDir()
			t.Setenv("EDITOR", blockingEditor(t, editDir))
			st := uiStore(t)
			v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), Getenv: os.Getenv, Now: func() time.Time { return tNow }})
			pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }})
			p := start(t, Options{Store: st, Views: Views(v, pv, nil), PID: testPID, FocusReportWait: time.Hour})
			p.waitSettled(v)
			if tc.before != nil {
				p.tm.Send(tc.before)
				waitUI(t, st, "the report before the editor", isFront(tc.want.front, tc.want.source))
			}

			p.keys("e")
			waitFile(t, filepath.Join(editDir, "started"))
			u := waitUI(t, st, "read", func(store.UI) bool { return true })
			if u.Front || u.FrontSource != store.FrontEditor {
				t.Errorf("while the editor runs, ui row = %+v; want not in front, from the editor", u)
			}
			if u.InFront(time.Now(), HeartbeatEvery) {
				t.Error("Focus counts as in front while the editor runs")
			}

			if err := os.WriteFile(filepath.Join(editDir, "release"), nil, 0o600); err != nil {
				t.Fatal(err)
			}
			waitUI(t, st, "the state from before put back", isFront(tc.want.front, tc.want.source))

			// The next focus report wins.
			p.tm.Send(tea.BlurMsg{})
			waitUI(t, st, "behind from the next report", isFront(false, store.FrontFocusEvent))
		})
	}
}

// TestEditorPutsBackTmuxsFrontState: while the TUI is attached, tmux's hooks
// write the ui row and the model hears nothing. An editor opened after that
// puts tmux's state back, not the model's from before the attach.
func TestEditorPutsBackTmuxsFrontState(t *testing.T) {
	editDir := t.TempDir()
	t.Setenv("EDITOR", blockingEditor(t, editDir))
	st := uiStore(t)
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), Getenv: os.Getenv, Now: func() time.Time { return tNow }})
	p := start(t, Options{Store: st, Views: Views(v, NewProjectView(ProjectOptions{}), nil), PID: testPID, FocusReportWait: time.Hour})
	p.waitSettled(v)
	p.tm.Send(tea.BlurMsg{})
	waitUI(t, st, "behind before the attach", isFront(false, store.FrontFocusEvent))
	if _, err := st.SetFront(ctx, testPID, true, store.FrontTmux); err != nil {
		t.Fatal(err)
	}

	p.keys("e")
	waitFile(t, filepath.Join(editDir, "started"))
	waitUI(t, st, "not in front while the editor runs", isFront(false, store.FrontEditor))
	if err := os.WriteFile(filepath.Join(editDir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	waitUI(t, st, "tmux's state put back", isFront(true, store.FrontTmux))
}

// TestFrontNow: the row says what was last reported, unless a report of the
// model's has yet to reach it, or the row isn't the model's to go by.
func TestFrontNow(t *testing.T) {
	own := frontState{front: true, source: store.FrontFocusEvent}
	// write runs the model's next write, which ends with err.
	write := func(w *uiWriter, err error) {
		w.write(w.take(), func(context.Context) error { return err }) //nolint:errcheck // the case's own error
	}
	locked := errors.New("database is locked")
	for _, tc := range []struct {
		name   string
		row    store.UI
		writes func(w *uiWriter)
		want   frontState
	}{
		{"tmux's, newer", store.UI{PID: testPID, FrontSource: store.FrontTmux}, nil, frontState{source: store.FrontTmux}},
		{"a write still pending", store.UI{PID: testPID, FrontSource: store.FrontTmux},
			func(w *uiWriter) { w.take() }, own},
		{"the last write failed", store.UI{PID: testPID, FrontSource: store.FrontTmux},
			func(w *uiWriter) { write(w, locked) }, own},
		{"the last write found no row, since put back", store.UI{PID: testPID},
			func(w *uiWriter) { write(w, store.ErrNotFound) }, own},
		{"a write after the failed one", store.UI{PID: testPID, FrontSource: store.FrontTmux},
			func(w *uiWriter) { write(w, locked); write(w, nil) }, frontState{source: store.FrontTmux}},
		{"another TUI's", store.UI{PID: testPID + 1, FrontSource: store.FrontTmux}, nil, own},
		{"left by an editor", store.UI{PID: testPID, FrontSource: store.FrontEditor}, nil, own},
	} {
		st := newStore(t)
		if err := st.PutUI(ctx, tc.row); err != nil {
			t.Fatal(err)
		}
		m := &Model{st: st, pid: testPID, front: own, frontW: &uiWriter{}}
		if tc.writes != nil {
			tc.writes(m.frontW)
		}
		if got := m.frontNow(); got != tc.want {
			t.Errorf("%s: frontNow = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}

// TestEditorRunsWithoutARow: with no pid, the editor runs as before and
// nothing is written.
func TestEditorRunsWithoutARow(t *testing.T) {
	editDir := t.TempDir()
	t.Setenv("EDITOR", blockingEditor(t, editDir))
	st := uiStore(t)
	v := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), Getenv: os.Getenv, Now: func() time.Time { return tNow }})
	p := start(t, Options{Store: st, Views: Views(v, NewProjectView(ProjectOptions{}), nil)})
	p.waitSettled(v)
	before, _ := st.Changes(ctx)
	p.keys("e")
	waitFile(t, filepath.Join(editDir, "started"))
	if after, _ := st.Changes(ctx); after != before {
		t.Errorf("the store changed (%d to %d)", before, after)
	}
	if err := os.WriteFile(filepath.Join(editDir, "release"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
}

// TestEditorExecStreams: the editor gets the program's terminal unless it
// was given streams, and the terminal's resume token is kept from it.
func TestEditorExecStreams(t *testing.T) {
	t.Setenv(ansi.ProgramResumeTokenEnv, "secret")
	var out bytes.Buffer
	e := &editorExec{cmd: exec.Command("/bin/sh", "-c", `printf '%s' "${`+ansi.ProgramResumeTokenEnv+`:-none}"; cat`)}
	e.SetStdin(bytes.NewBufferString(" in"))
	e.SetStdout(&out)
	e.SetStderr(io.Discard)
	var order []string
	e.before = func() { order = append(order, "before") }
	e.after = func() { order = append(order, "after") }
	if err := e.Run(); err != nil {
		t.Fatal(err)
	}
	if out.String() != "none in" {
		t.Errorf("the editor printed %q, want %q: no resume token, and the program's input", out.String(), "none in")
	}
	if len(order) != 2 || order[0] != "before" || order[1] != "after" {
		t.Errorf("ran %v, want before and after", order)
	}
}
