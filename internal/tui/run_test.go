package tui

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/store"
)

// fakeBackground records its starts and stops.
type fakeBackground struct {
	mu          sync.Mutex
	started     int
	stopped     int
	ctx         context.Context
	failToStart error
}

func (b *fakeBackground) Start(ctx context.Context) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.failToStart != nil {
		return b.failToStart
	}
	b.started++
	b.ctx = ctx
	return nil
}

func (b *fakeBackground) Stop() {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.stopped++
}

// lockedBuffer is an output both the program and the test touch.
type lockedBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (l *lockedBuffer) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func TestRun(t *testing.T) {
	st := newStore(t)
	in, keys := io.Pipe()
	bg := &fakeBackground{}
	done := make(chan error, 1)
	term := Terminal{Program: "iTerm.app", BundleID: "com.googlecode.iterm2", TTY: "/dev/ttys003", ITermSession: testUUID,
		TmuxTmpDir: "/Users/dev/.tmux"}
	go func() {
		done <- Run(ctx, RunOptions{
			Options:        Options{Store: st},
			Background:     bg,
			PID:            4242,
			Terminal:       term,
			HeartbeatEvery: 20 * time.Millisecond,
			ProgramOptions: []tea.ProgramOption{tea.WithInput(in), tea.WithOutput(&lockedBuffer{}),
				tea.WithWindowSize(80, 24), tea.WithoutSignals()},
		})
	}()

	// The ui row is written at start, and its heartbeat renewed.
	var first store.UI
	deadline := time.Now().Add(5 * time.Second)
	for {
		u, err := st.GetUI(ctx)
		if err == nil && first.PID == 0 {
			first = u
		} else if err == nil && u.Heartbeat.After(first.Heartbeat) {
			if u.PID != 4242 {
				t.Errorf("ui row pid = %d, want 4242", u.PID)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the ui row wasn't written and renewed: %+v, %v", u, err)
		}
		time.Sleep(10 * time.Millisecond)
	}
	if first.TermProgram != term.Program || first.TermBundleID != term.BundleID || first.TTY != term.TTY ||
		first.ITermSession != term.ITermSession || first.TmuxTmpDir != term.TmuxTmpDir {
		t.Errorf("ui row at start = %+v, want the terminal %+v", first, term)
	}
	if first.Front || first.FrontSource != store.FrontNone {
		t.Errorf("ui row at start = %+v, want not in front until a focus report", first)
	}
	bg.mu.Lock()
	if bg.started != 1 || bg.stopped != 0 {
		t.Errorf("background started %d and stopped %d times while running, want 1 and 0", bg.started, bg.stopped)
	}
	bg.mu.Unlock()

	// A focus report as the terminal sends it is recorded, and the next
	// heartbeats keep it and the terminal.
	if _, err := keys.Write([]byte("\x1b[I")); err != nil {
		t.Fatal(err)
	}
	focused := waitUI(t, st, "in front from the terminal's report", isFront(true, store.FrontFocusEvent))
	waitUI(t, st, "a heartbeat after the report", func(u store.UI) bool { return u.Heartbeat.After(focused.Heartbeat) })
	if u, _ := st.GetUI(ctx); !u.Front || u.FrontSource != store.FrontFocusEvent || u.TTY != term.TTY {
		t.Errorf("after a heartbeat, ui row = %+v; want it still in front, with its terminal", u)
	}

	// :quit as the terminal sends it.
	if _, err := keys.Write([]byte(":quit\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("Run: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal(":quit didn't end Run")
	}
	keys.Close()
	if _, err := st.GetUI(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("after quitting, GetUI = %v, want ErrNotFound", err)
	}
	bg.mu.Lock()
	defer bg.mu.Unlock()
	if bg.stopped != 1 {
		t.Errorf("background stopped %d times, want once", bg.stopped)
	}
	if bg.ctx.Err() == nil {
		t.Error("the background's context is still live after Run")
	}
}

func TestRunEndsWithItsContext(t *testing.T) {
	st := newStore(t)
	in, keys := io.Pipe()
	defer keys.Close()
	c, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() {
		done <- Run(c, RunOptions{Options: Options{Store: st}, PID: 4242,
			ProgramOptions: []tea.ProgramOption{tea.WithInput(in), tea.WithOutput(&lockedBuffer{}),
				tea.WithWindowSize(80, 24), tea.WithoutSignals()}})
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		if _, err := st.GetUI(ctx); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the ui row wasn't written")
		}
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Errorf("Run after its context ended: %v, want nil", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Run didn't end with its context")
	}
	if _, err := st.GetUI(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetUI = %v, want the row cleared", err)
	}
}

func TestRunRefuses(t *testing.T) {
	st := newStore(t)
	if err := Run(ctx, RunOptions{PID: 1}); err == nil {
		t.Error("Run without a store: no error")
	}
	if err := Run(ctx, RunOptions{Options: Options{Store: st}}); err == nil {
		t.Error("Run without a pid: no error")
	}
	bg := &fakeBackground{failToStart: errors.New("no network")}
	err := Run(ctx, RunOptions{Options: Options{Store: st}, PID: 4242, Background: bg})
	if err == nil || err.Error() != "tui: start the background work: no network" {
		t.Errorf("Run with a background that fails = %v", err)
	}
	if _, err := st.GetUI(ctx); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("GetUI after a failed start = %v, want the row cleared", err)
	}
}
