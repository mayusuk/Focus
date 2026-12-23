package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/workspace"
)

// noGit answers that no folder is in git.
type noGit struct{}

func (noGit) Place(string) (workspace.Place, error) { return workspace.Place{}, nil }

// outsideTab is the terminal the outside sessions of these tests run in.
var outsideTab = OutsideTerminal{Program: terminal.AppITerm2, BundleID: terminal.BundleITerm2, TTY: "/dev/ttys009", ITermSession: "UUID"}

// outside sends an event of outside session id, run by process pid, as its
// hook does.
func (f *alertFixture) outside(id string, pid int, e agent.Event) OutsideResult {
	f.t.Helper()
	o := &Outside{Store: f.st, Drivers: f.hook.Drivers, Places: noGit{}, Alerts: f.hook.Alerts, Now: f.clock.Now,
		Agent:    func() (process.Process, error) { return process.Process{PID: pid, TTY: 9, Started: t0}, nil },
		Terminal: func(process.Process) (OutsideTerminal, error) { return outsideTab, nil }}
	e.AgentSessionID, e.Cwd = id, "/code/"+id
	res, err := o.Record(ctx, "claude", e)
	if err != nil {
		f.t.Fatal(err)
	}
	return res
}

func TestOutsideEachNewWaitNotifiesOnce(t *testing.T) {
	f := newAlertFixture(t)
	const title = "shop · Claude Code outside Focus, in iTerm2"
	send := func(e agent.Event) { t.Helper(); f.outside("shop", 1, e) }
	one := func(step, body string) {
		t.Helper()
		want := posted{"focus-test", title, body, "focus open outside:claude:shop"}
		if p := f.wantPosts(step, title)[0]; p != want {
			t.Errorf("%s: posted %+v\nwant %+v", step, p, want)
		}
	}
	idle := agent.Event{Kind: rules.KindIdlePrompt, Message: "waiting"}

	send(turnStarted("go"))
	f.wantPosts("Working")
	send(stop("Which database?\nSQLite or Postgres."))
	one("a question", "Which database?")
	send(idle)
	send(stop("Which database?"))
	f.wantPosts("more events in the same wait")

	send(turnStarted("SQLite"))
	send(permission("Bash", "r1"))
	one("a permission", "Wants to use Bash: rm -rf build")
	send(permission("Bash", "r1"))
	f.wantPosts("the same request again")
	send(permission("Write", "r2"))
	if p := f.wantPosts("another request", title)[0]; !strings.HasPrefix(p.body, "Wants to use Write") {
		t.Errorf("another request: body %q", p.body)
	}

	send(limit(rules.UsageLimit, "resets at 5pm"))
	one("a usage limit", "usage limit: resets at 5pm")
	send(idle)
	f.wantPosts("the limit goes on")
	send(turnStarted("go on"))
	f.wantPosts("back to Working")
	send(stop("Which database?"))
	one("the next wait, with the same question", "Which database?")
	if len(f.errs) != 0 {
		t.Errorf("errors %q", f.errs)
	}
}

// TestOutsideFrontDecidesWhetherToNotify goes through terminal.Mac, with what
// macOS and the terminals answer.
func TestOutsideFrontDecidesWhetherToNotify(t *testing.T) {
	const uuid = "6A1D2B9C-0000-4000-8000-00000000000A"
	iterm := OutsideTerminal{Program: terminal.AppITerm2, BundleID: terminal.BundleITerm2, TTY: "/dev/ttys009", ITermSession: uuid}
	apple := OutsideTerminal{Program: terminal.AppTerminal, BundleID: terminal.BundleTerminal, TTY: "/dev/ttys009"}
	inTmux := iterm
	inTmux.Program = "tmux"
	for name, c := range map[string]struct {
		in    OutsideTerminal
		front string // the bundle ID of the app in front; empty when lsappinfo fails
		tab   string // what the terminal says of its front tab; empty when it fails
		focus bool   // Focus is in front
		sends bool
		logs  bool
	}{
		"Focus in front":              {in: iterm, front: "com.example.other", focus: true},
		"iTerm2, its tab":             {in: iterm, front: terminal.BundleITerm2, tab: uuid + "\n/dev/ttys009"},
		"iTerm2, another tab":         {in: iterm, front: terminal.BundleITerm2, tab: "6A1D2B9C-0000-4000-8000-00000000000B\n/dev/ttys002", sends: true},
		"Terminal.app, its tab":       {in: apple, front: terminal.BundleTerminal, tab: "/dev/ttys009"},
		"Terminal.app, another tab":   {in: apple, front: terminal.BundleTerminal, tab: "/dev/ttys002", sends: true},
		"another app":                 {in: iterm, front: "com.example.other", sends: true},
		"the other terminal":          {in: apple, front: terminal.BundleITerm2, sends: true},
		"a locked screen":             {in: iterm, front: terminal.BundleLoginWindow, sends: true},
		"the front app can't be read": {in: iterm, sends: true, logs: true},
		"the tab can't be read":       {in: apple, front: terminal.BundleTerminal, sends: true, logs: true},
		// The tab that started tmux is in front, but may show another pane.
		"a tmux pane, the tab in front": {in: inTmux, front: terminal.BundleITerm2, tab: uuid + "\n/dev/ttys001", sends: true},
		// Nothing can be asked there, which isn't worth a line each time.
		"a terminal Focus can't ask": {in: OutsideTerminal{Program: "ghostty", TTY: "/dev/ttys009"}, front: "com.mitchellh.ghostty", sends: true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAlertFixture(t)
			mac := &terminal.Mac{Run: func(_ context.Context, cmd string, args ...string) (string, error) {
				switch {
				case cmd == "lsappinfo" && c.front == "":
					return "", errors.New("no lsappinfo")
				case cmd == "lsappinfo" && args[0] == "front":
					return "ASN:0x0-0x28028:\n", nil
				case cmd == "lsappinfo":
					return fmt.Sprintf("\"CFBundleIdentifier\"=%q\n\"pid\"=1\n", c.front), nil
				case c.tab == "":
					return "", errors.New("no answer")
				}
				return c.tab + "\n", nil
			}}
			f.hook.Alerts.Front = mac.Front
			if c.focus {
				if err := f.st.PutUI(ctx, store.UI{PID: 42, Heartbeat: f.clock.Now(), Front: true,
					FrontSource: store.FrontFocusEvent, FocusReporting: store.FocusReportingYes}); err != nil {
					t.Fatal(err)
				}
			}
			was := outsideTab
			outsideTab = c.in
			defer func() { outsideTab = was }()
			f.outside("shop", 1, turnStarted("go"))
			f.outside("shop", 1, stop("Which?"))
			if got := len(f.notes.take()) == 1; got != c.sends {
				t.Errorf("notified = %v, want %v", got, c.sends)
			}
			if got := len(f.errs) != 0; got != c.logs {
				t.Errorf("logged %q, want something: %v", f.errs, c.logs)
			}
			o, err := f.st.GetOutside(ctx, "claude", "shop")
			if err != nil || o.WaitKey == "" || o.NotifiedKey != o.WaitKey {
				t.Errorf("the wait isn't dealt with: %q, %q, %v", o.WaitKey, o.NotifiedKey, err)
			}
			f.outside("shop", 1, stop("Which?"))
			f.wantPosts("the same wait, later")
		})
	}
}

// TestOutsideFrontCheckIsBounded: a macOS that never answers holds the agent up
// for AlertProbeTimeout in all, though Focus's own window is asked about too.
func TestOutsideFrontCheckIsBounded(t *testing.T) {
	f := newAlertFixture(t)
	if err := f.st.PutUI(ctx, store.UI{PID: 42, Heartbeat: f.clock.Now(), TermProgram: terminal.AppTerminal, TTY: "/dev/ttys001",
		FocusReporting: store.FocusReportingNo}); err != nil {
		t.Fatal(err)
	}
	asked := 0
	f.hook.Alerts.Front = func(ctx context.Context, _ terminal.WindowRef) (terminal.Placement, error) {
		asked++
		<-ctx.Done()
		return terminal.Unknown, ctx.Err()
	}
	f.outside("shop", 1, turnStarted("go"))
	start := time.Now()
	f.outside("shop", 1, stop("Which?"))
	if took := time.Since(start); took < AlertProbeTimeout || took >= 2*AlertProbeTimeout {
		t.Errorf("took %v, want about %v", took, AlertProbeTimeout)
	}
	if asked != 2 {
		t.Errorf("asked %d times, want about Focus and about the tab", asked)
	}
	f.wantPosts("no answer", "shop · Claude Code outside Focus, in iTerm2")
}

// TestOutsideAndFocusSessionsShareANotification: they count together, and the
// click opens the one the jump key would take first.
func TestOutsideAndFocusSessionsShareANotification(t *testing.T) {
	f := newAlertFixture(t)
	f.add("fs-7", 7, "Add the store")
	ask := func(id string, pid int) {
		t.Helper()
		f.outside(id, pid, turnStarted("go"))
		f.clock.Advance(3 * time.Second)
		f.outside(id, pid, stop("Which?"))
	}
	ask("shop", 1)
	f.wantPosts("one", "shop · Claude Code outside Focus, in iTerm2")
	ask("blog", 2)
	if p := f.wantPosts("two", "Focus: 2 sessions need you")[0]; p.click != "focus open outside:claude:shop" ||
		p.body != "shop · Claude Code outside Focus, in iTerm2, and 1 more" {
		t.Errorf("two: %+v, want shop, the longest waiting, named and opened", p)
	}
	f.on("fs-7", turnStarted("go"))
	f.on("fs-7", stop("Which?"))
	if p := f.wantPosts("three", "Focus: 3 sessions need you")[0]; p.click != "focus open fs-7" ||
		p.body != "demo · #7 Add the store, and 2 more" {
		t.Errorf("three: %+v, want Focus's own named and opened", p)
	}

	f.clock.Advance(AlertGroupWindow + time.Second)
	ask("wiki", 3)
	f.wantPosts("later, in a new group", "wiki · Claude Code outside Focus, in iTerm2")
}

// TestAnEndedOutsideSessionIsNotCounted: one that exited, and one that was
// killed with no hook and Focus closed, so its row is still there.
func TestAnEndedOutsideSessionIsNotCounted(t *testing.T) {
	f := newAlertFixture(t)
	table := &processes{running: map[int]time.Time{1: t0, 2: t0, 3: t0}}
	f.hook.Alerts.Processes = table
	for i, id := range []string{"exits", "killed"} {
		f.outside(id, i+1, turnStarted("go"))
		f.outside(id, i+1, stop("Which?"))
	}
	f.wantPosts("two", "exits · Claude Code outside Focus, in iTerm2", "Focus: 2 sessions need you")
	f.outside("exits", 1, agent.Event{Kind: rules.KindExit})
	delete(table.running, 1)
	delete(table.running, 2)
	f.outside("stays", 3, turnStarted("go"))
	f.outside("stays", 3, stop("Which?"))
	f.wantPosts("only the third is left", "stays · Claude Code outside Focus, in iTerm2")

	// A look-up that fails says nothing about a session, so all count.
	table.err = errors.New("operation not permitted")
	f.outside("stays", 3, turnStarted("go"))
	f.outside("stays", 3, stop("Which?"))
	f.wantPosts("processes can't be read", "Focus: 2 sessions need you")
}

// TestThePollerNotifiesAboutOutsideSessions: about a wait whose hook was killed
// before it notified, once, and not about one whose agent is gone.
func TestThePollerNotifiesAboutOutsideSessions(t *testing.T) {
	f := newAlertFixture(t)
	alerts := f.hook.Alerts
	f.hook.Alerts = nil
	for i, id := range []string{"shop", "gone"} {
		f.outside(id, i+1, turnStarted("go"))
		f.outside(id, i+1, stop("Which?"))
	}
	p := &Poller{Store: f.st, Drivers: f.hook.Drivers, Now: f.clock.Now, Alerts: alerts,
		Processes: &processes{running: map[int]time.Time{1: t0}}}
	for i, want := range [][]string{{"shop · Claude Code outside Focus, in iTerm2"}, nil} {
		if err := p.pollTime(ctx); err != nil {
			t.Fatal(err)
		}
		f.wantPosts(fmt.Sprintf("pass %d", i+1), want...)
	}
}

func TestOutsideAlertText(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	long := strings.Repeat("long ", 100)
	for name, c := range map[string]struct {
		o           store.OutsideSession
		title, body string
	}{
		"in a project": {store.OutsideSession{Agent: "claude", Project: "api", Folder: "/x/y", Terminal: terminal.AppITerm2, Reason: "question",
			Waiting: mustJSON(Waiting{Question: "Which one?\nMore."})}, "api · Claude Code outside Focus, in iTerm2", "Which one?"},
		"in a folder": {store.OutsideSession{Agent: "codex", Folder: "/Users/dev/code/shop", Terminal: terminal.AppTerminal, Reason: "permission",
			Waiting: mustJSON(Waiting{Tool: "Bash"})}, "shop · Codex outside Focus, in Terminal.app", "Wants to use Bash"},
		"in the home folder": {store.OutsideSession{Agent: "codex", Folder: "/Users/dev", Terminal: "ghostty", Reason: "question", Summary: "Tidies"},
			"~ · Codex outside Focus, in ghostty", "Tidies"},
		"nothing known": {store.OutsideSession{Agent: "claude", Reason: "question"},
			"Claude Code outside Focus, in another terminal", "Its agent stopped and waits for you"},
		"escapes": {store.OutsideSession{Agent: "claude", Folder: "/x/a\x1b[2Jb", Terminal: "t\x07", Reason: "question", Summary: "x\x07"},
			`a\x1b[2Jb · Claude Code outside Focus, in t\x07`, `x\x07`},
	} {
		t.Run(name, func(t *testing.T) {
			c.o.State = "blocked"
			n, ok := alertFor(nil, []store.OutsideSession{c.o})
			if !ok || n.title != c.title || n.body != c.body {
				t.Errorf("got %q, %q\nwant %q, %q", n.title, n.body, c.title, c.body)
			}
		})
	}
	n, _ := alertFor(nil, []store.OutsideSession{{Agent: "claude", Project: long, Terminal: terminal.AppITerm2, State: "blocked"}})
	if ansi.StringWidth(n.title) > alertTitleMax || !strings.HasSuffix(n.title, "… · Claude Code outside Focus, in iTerm2") {
		t.Errorf("a long name gives %q, want it cut and the rest whole", n.title)
	}
	n, _ = alertFor(nil, []store.OutsideSession{{Agent: "claude", Project: long, Terminal: long, State: "blocked"}})
	if ansi.StringWidth(n.title) > alertTitleMax {
		t.Errorf("a long terminal gives %q", n.title)
	}
}
