package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/tui"
)

// fakeTerminal records what focus open does to the terminal and tmux.
type fakeTerminal struct {
	configured string
	raised     []terminal.WindowRef
	opened     [][]string
	detached   []string
	tmuxDirs   []string // the $TMUX_TMPDIR of each detach
	raiseErr   error
	detachErr  error
}

func (f *fakeTerminal) Raise(w terminal.WindowRef) error {
	f.raised = append(f.raised, w)
	return f.raiseErr
}

func (f *fakeTerminal) OpenFocus(args []string) error {
	f.opened = append(f.opened, args)
	return nil
}

func (f *fakeTerminal) use(a *app) {
	a.terminal = func(configured string) terminal.Terminal {
		f.configured = configured
		return f
	}
	a.detach = func(_, tmpDir, tty string) (bool, error) {
		f.tmuxDirs = append(f.tmuxDirs, tmpDir)
		f.detached = append(f.detached, tty)
		return f.detachErr == nil, f.detachErr
	}
	a.focusBin = func() (string, error) { return testFocusBin, nil }
}

var openSessions = []store.Session{{ID: "s1", Project: "api"}, {ID: "old", Project: "api", Archived: true}}

var testWindow = terminal.WindowRef{App: "iTerm.app", BundleID: "com.googlecode.iterm2", TTY: "/dev/ttys003",
	ITermSession: "6A1D2B9C-0000-4000-8000-000000000001"}

// testTmuxTmpDir is the recorded TUI's $TMUX_TMPDIR.
const testTmuxTmpDir = "/Users/dev/.tmux"

// putUI records a TUI of pid whose heartbeat was age ago.
func (h *home) putUI(pid int, age time.Duration) {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	if err := st.PutUI(context.Background(), store.UI{PID: pid, Heartbeat: time.Now().Add(-age), TermProgram: testWindow.App,
		TermBundleID: testWindow.BundleID, TTY: testWindow.TTY, ITermSession: testWindow.ITermSession,
		TmuxTmpDir: testTmuxTmpDir}); err != nil {
		h.t.Fatal(err)
	}
}

// asked takes the requests waiting for the TUI, as "kind payload".
func (h *home) asked() []string {
	h.t.Helper()
	st := h.open()
	defer st.Close()
	reqs, err := st.TakeUIRequests(context.Background(), time.Now(), store.Away{})
	if err != nil {
		h.t.Fatal(err)
	}
	var out []string
	for _, r := range reqs {
		out = append(out, r.Kind+" "+r.Payload)
	}
	return out
}

// TestOpenWithFocusRunning: focus open leaves the request, detaches the
// TUI's terminal from the session it shows, and raises its window.
func TestOpenWithFocusRunning(t *testing.T) {
	denied := fmt.Errorf("raise: %w", &terminal.AutomationError{Terminal: "iTerm2"})
	for name, c := range map[string]struct {
		args      []string
		raiseErr  error
		detachErr error
		code      int
		asked     []string
		detached  bool
		log       string
	}{
		"a session":         {[]string{"open", "s1"}, nil, nil, exitOK, []string{"open s1"}, true, "session=s1 outcome=requested,detached,raised"},
		"unknown session":   {[]string{"open", "nope"}, nil, nil, exitOK, []string{"open nope"}, false, "outcome=unknown-session,requested,raised"},
		"archived session":  {[]string{"open", "old"}, nil, nil, exitOK, []string{"open old"}, false, "outcome=unknown-session,requested,raised"},
		"no session":        {[]string{"open"}, nil, nil, exitOK, nil, false, "outcome=raised"},
		"Automation denied": {[]string{"open", "s1"}, denied, nil, exitError, []string{"open s1", "notice " + automationNotice}, true, "(Automation, -1743)"},
		"window gone":       {[]string{"open", "s1"}, terminal.ErrNotFound, nil, exitError, []string{"open s1"}, true, "Focus's window is not open"},
		"tmux fails":        {[]string{"open", "s1"}, nil, errors.New("lost server"), exitError, []string{"open s1"}, true, "lost server"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t, openSessions...)
			h.putUI(4242, 0)
			a, _, stderr := testApp("")
			f := &fakeTerminal{raiseErr: c.raiseErr, detachErr: c.detachErr}
			f.use(a)
			if code := a.run(c.args); code != c.code {
				t.Errorf("exit code = %d, want %d; stderr %q", code, c.code, stderr)
			}
			if got := h.asked(); !slices.Equal(got, c.asked) {
				t.Errorf("the TUI is asked %q, want %q", got, c.asked)
			}
			if !slices.Equal(f.raised, []terminal.WindowRef{testWindow}) {
				t.Errorf("raised %+v, want the TUI's window", f.raised)
			}
			var tty, tmuxDirs []string
			if c.detached {
				tty, tmuxDirs = []string{testWindow.TTY}, []string{testTmuxTmpDir}
			}
			if !slices.Equal(f.detached, tty) {
				t.Errorf("detached %q, want %q", f.detached, tty)
			}
			if !slices.Equal(f.tmuxDirs, tmuxDirs) {
				t.Errorf("detached with TMUX_TMPDIR %q, want the TUI's %q", f.tmuxDirs, tmuxDirs)
			}
			if len(f.opened) != 0 {
				t.Errorf("opened a window: %q", f.opened)
			}
			if log := strings.Join(h.logLines(), "\n"); !strings.Contains(log, c.log) {
				t.Errorf("focus.log = %q, want it to hold %q", log, c.log)
			}
		})
	}
}

// TestOpenWithFocusNotRunning: with a stale heartbeat, or no TUI, focus open
// opens Focus at the session in the configured terminal, carrying the data
// directory over; an unknown session, or none, opens nothing.
func TestOpenWithFocusNotRunning(t *testing.T) {
	stale := func(h *home) { h.putUI(4242, 2*tui.HeartbeatEvery+time.Second) }
	for name, c := range map[string]struct {
		args       []string
		before     func(h *home)
		toml       string
		configured string // empty: nothing opens
		log        string
	}{
		"never ran":        {[]string{"open", "s1"}, nil, "", "iterm2", "session=s1 outcome=opened"},
		"stale heartbeat":  {[]string{"open", "s1"}, stale, "", "iterm2", "outcome=opened"},
		"Terminal.app":     {[]string{"open", "s1"}, stale, "[defaults]\nterminal = \"terminal\"\n", "terminal", "outcome=opened"},
		"broken config":    {[]string{"open", "s1"}, nil, "[defaults\n", "iterm2", "problem="},
		"unknown session":  {[]string{"open", "nope"}, stale, "", "", "session=nope outcome=unknown-session"},
		"archived session": {[]string{"open", "old"}, nil, "", "", "outcome=unknown-session"},
		"no session":       {[]string{"open"}, stale, "", "", "outcome=not-running"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t, openSessions...)
			if c.before != nil {
				c.before(h)
			}
			if c.toml != "" {
				if err := os.WriteFile(filepath.Join(h.dir, "config.toml"), []byte(c.toml), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			a, _, stderr := testApp("")
			f := &fakeTerminal{}
			f.use(a)
			if code := a.run(c.args); code != exitOK {
				t.Errorf("exit code = %d, want 0; stderr %q", code, stderr)
			}
			var want [][]string
			if c.configured != "" {
				want = [][]string{{"env", "FOCUS_HOME=" + h.dir, testFocusBin, "--open", "s1"}}
			}
			if !slices.EqualFunc(f.opened, want, slices.Equal[[]string]) {
				t.Errorf("opened %q, want %q", f.opened, want)
			}
			if f.configured != c.configured {
				t.Errorf("opened in %q, want %q", f.configured, c.configured)
			}
			if len(f.raised)+len(f.detached) != 0 || len(h.asked()) != 0 {
				t.Errorf("raised %v, detached %v, or left a request; want none", f.raised, f.detached)
			}
			if log := strings.Join(h.logLines(), "\n"); !strings.Contains(log, c.log) {
				t.Errorf("focus.log = %q, want it to hold %q", log, c.log)
			}
		})
	}
}

// TestOpenWithoutITerm2: iTerm2 is configured and isn't installed, so Focus
// opens in Terminal.app (plan decision 4).
func TestOpenWithoutITerm2(t *testing.T) {
	newHome(t, openSessions...)
	a, _, stderr := testApp("")
	(&fakeTerminal{}).use(a)
	var ran []string
	a.terminal = func(configured string) terminal.Terminal {
		return &terminal.Mac{Configured: configured, Home: "/Users/dev", Exists: func(string) bool { return false },
			Run: func(_ context.Context, name string, args ...string) (string, error) {
				ran = append(ran, name+" "+strings.Join(args, " "))
				return "", nil
			}}
	}
	if code := a.run([]string{"open", "s1"}); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, stderr)
	}
	if len(ran) != 1 || !strings.Contains(ran[0], "com.apple.Terminal") || strings.Contains(ran[0], "iterm2") ||
		!strings.Contains(ran[0], "--open s1") {
		t.Errorf("ran %q, want one script that opens Terminal.app", ran)
	}
}

// TestOpenWithoutADatabase: before Focus ever ran, a click does nothing and
// makes nothing.
func TestOpenWithoutADatabase(t *testing.T) {
	h := newHome(t)
	a, _, stderr := testApp("")
	f := &fakeTerminal{}
	f.use(a)
	if code := a.run([]string{"open", "s1"}); code != exitOK || stderr.Len() != 0 {
		t.Errorf("exit code = %d, stderr %q; want 0 and nothing", code, stderr)
	}
	if _, err := os.Stat(h.dir); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the data directory was made: %v", err)
	}
	if len(f.raised)+len(f.opened) != 0 {
		t.Errorf("raised %v and opened %v, want nothing", f.raised, f.opened)
	}
}

func TestOpenUsage(t *testing.T) {
	for _, args := range [][]string{{"open", "a", "b"}, {"open", ""}, {"--open"}, {"--open", ""}, {"--open", "a", "b"}} {
		newHome(t)
		a, _, stderr := testApp("")
		(&fakeTerminal{}).use(a)
		if code := a.run(args); code != exitUsage || !strings.HasPrefix(stderr.String(), "usage: focus ") {
			t.Errorf("focus %q: exit code %d, stderr %q; want 2 and the usage", args, code, stderr)
		}
	}
}

// TestTUIOpensAtASession: focus --open starts the TUI with the request for
// the session waiting, which the TUI takes first (the tui package's
// TestOpenRequestWaitingAtStart).
func TestTUIOpensAtASession(t *testing.T) {
	a, fake, _ := tuiApp(t, "")
	var got []store.Request
	fake.during = func() {
		var err error
		if got, err = fake.opts.Store.TakeUIRequests(context.Background(), time.Now(), store.Away{}); err != nil {
			t.Error(err)
		}
	}
	if code := a.run([]string{"--open", "s1"}); code != exitOK {
		t.Fatalf("exit code = %d, want 0; stderr %q", code, a.stderr)
	}
	if fake.calls != 1 || len(got) != 1 || got[0].Kind != store.RequestKindOpen || got[0].Payload != "s1" {
		t.Errorf("the TUI ran %d times with requests %+v, want once with s1 to open", fake.calls, got)
	}
}

func TestTUIOpenRefusesInsideTmux(t *testing.T) {
	a, fake, _ := tuiApp(t, "/private/tmp/tmux-501/default,1234,0")
	if code := a.run([]string{"--open", "s1"}); code != exitError || fake.calls != 0 {
		t.Errorf("exit code = %d, TUI runs %d; want 1 and none", code, fake.calls)
	}
}

// TestTUIOpenHandsOver: with Focus already open, focus --open asks it to
// open the session and exits. It never opens another window, even when the
// running Focus's heartbeat is stale or its record isn't there yet.
func TestTUIOpenHandsOver(t *testing.T) {
	for name, c := range map[string]struct {
		pid    int
		age    time.Duration
		raises bool
	}{
		"running":          {4242, 0, true},
		"heartbeat stale":  {4242, time.Hour, true},
		"still starting":   {0, 0, false},
		"a dead one's row": {99, time.Hour, false},
	} {
		t.Run(name, func(t *testing.T) {
			a, fake, paths := tuiApp(t, "")
			h := &home{t: t, dir: paths.Dir}
			st := h.open()
			if _, err := st.InsertSession(context.Background(), openSessions[0]); err != nil {
				t.Fatal(err)
			}
			st.Close()
			if c.pid != 0 {
				h.putUI(c.pid, c.age)
			}
			first, err := tui.TakeLock(config.Paths{Dir: paths.Dir}.Lock(), 4242)
			if err != nil {
				t.Fatal(err)
			}
			defer first.Release()
			f := &fakeTerminal{}
			f.use(a)
			if code := a.run([]string{"--open", "s1"}); code != exitOK {
				t.Errorf("exit code = %d, want 0; stderr %q", code, a.stderr)
			}
			if fake.calls != 0 || len(f.opened) != 0 {
				t.Errorf("a second TUI ran %d times, windows opened %q; want none", fake.calls, f.opened)
			}
			if got := h.asked(); !slices.Equal(got, []string{"open s1"}) {
				t.Errorf("the running TUI is asked %q, want to open s1", got)
			}
			if raised := len(f.raised) == 1 && len(f.detached) == 1; raised != c.raises {
				t.Errorf("raised %v and detached %q, want it: %v", f.raised, f.detached, c.raises)
			}
			if !strings.Contains(fmt.Sprint(a.stdout), "Focus is already open") {
				t.Errorf("stdout = %q, want it to say Focus is already open", a.stdout)
			}
		})
	}
}
