package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// notifyArgs are what a notifier was asked to post.
type notifyArgs struct{ group, title, body, click string }

// TestHookNotifies: focus hook claude and focus hook tmux pane-died notify,
// with the data directory's group and a click that opens the session there.
func TestHookNotifies(t *testing.T) {
	for name, c := range map[string]struct {
		args  []string
		input string
		body  string
	}{
		"claude":    {[]string{"hook", "claude"}, "stop.json", "I've completed the refactoring. Here's a summary..."},
		"pane-died": {[]string{"hook", "tmux", "pane-died", "fs-1", "3", ""}, "", "Exited (exit status 3)"},
	} {
		t.Run(name, func(t *testing.T) {
			s := focusSession("fs-1", config.FinishDone)
			s.TicketNumber, s.TicketTitle = 7, "Add the store"
			h := newHome(t, s)
			t.Setenv(SessionEnv, "fs-1")
			in := ""
			if c.input != "" {
				in = payload(t, c.input)
			}
			a, _, stderr := testApp(in)
			a.focusBin = func() (string, error) { return testFocusBin, nil }
			var got []notifyArgs
			a.notifier = notifierFunc(func(group, title, body, click string) error {
				got = append(got, notifyArgs{group, title, body, click})
				return nil
			})
			if code := a.run(c.args); code != exitOK {
				t.Fatalf("exit %d: %s", code, stderr)
			}
			click, err := notify.ClickCommand(h.dir, testFocusBin, "fs-1")
			if err != nil {
				t.Fatal(err)
			}
			want := notifyArgs{config.Paths{Dir: h.dir}.NotifyGroup(), "demo · #7 Add the store", c.body, click}
			if len(got) != 1 || got[0] != want {
				t.Errorf("posted %+v\nwant %+v", got, want)
			}
		})
	}
}

// TestTheTUIsWorkNotifies: the poller, the Diff view's pull request read and
// the steering commands, as the TUI makes them, notify as the hooks do. Each
// finds a wait no hook notified about.
func TestTheTUIsWorkNotifies(t *testing.T) {
	ctx := context.Background()
	// silent is a session whose agent never answered its prompt, which only
	// a recompute after the prompt's window finds.
	silent := func(s *store.Session) {
		s.State, s.PromptMark.At = "working", time.Now().Add(-time.Hour)
	}
	for name, c := range map[string]struct {
		session func(*store.Session)
		run     func(t *testing.T, a *app, paths config.Paths, st *store.Store)
		body    string
	}{
		"poller": {silent, func(t *testing.T, a *app, paths config.Paths, st *store.Store) {
			p := a.buildPoller(paths, st, a.drivers(nil))
			p.Panes = nil // no tmux in this test
			if err := p.Start(ctx); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(p.Stop)
		}, core.HintNoHooks},
		"pull request read": {silent, func(t *testing.T, a *app, paths config.Paths, st *store.Store) {
			a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) {
				return &codehost.PullRequest{Number: 9, State: codehost.Open, HeadSHA: "abc"}, nil
			}}
			if err := a.prPoller(paths, st, a.drivers(nil)).RefreshPR(ctx, "acme/demo", "pr-#7"); err != nil {
				t.Fatal(err)
			}
		}, core.HintNoHooks},
		"steering": {func(*store.Session) {}, func(t *testing.T, a *app, paths config.Paths, st *store.Store) {
			quiet := &core.Hook{Store: st}
			for _, id := range []string{"r1", "r2"} {
				if _, err := quiet.Permission(ctx, "fs-1", agent.Event{Kind: rules.KindPermissionRequest, Tool: "Bash " + id, RequestID: id}); err != nil {
					t.Fatal(err)
				}
			}
			steer := a.newTUISteer(paths, st, a.drivers(nil), func() *config.Config { return nil })
			if _, err := steer.Approve(ctx, "r1"); err != nil {
				t.Fatal(err)
			}
		}, "Wants to use Bash r2"},
	} {
		t.Run(name, func(t *testing.T) {
			a, paths, st, _ := pollApp(t)
			posts := make(chan notifyArgs, 10)
			a.notifier = notifierFunc(func(group, title, body, click string) error {
				posts <- notifyArgs{group, title, body, click}
				return nil
			})
			s := focusSession("fs-1", config.FinishDone)
			s.Host = config.Host
			c.session(&s)
			if _, err := st.InsertSession(ctx, s); err != nil {
				t.Fatal(err)
			}
			c.run(t, a, paths, st)
			click, err := notify.ClickCommand(paths.Dir, testFocusBin, "fs-1")
			if err != nil {
				t.Fatal(err)
			}
			want := notifyArgs{paths.NotifyGroup(), "demo", c.body, click}
			select {
			case got := <-posts:
				if got != want {
					t.Errorf("posted %+v\nwant %+v", got, want)
				}
			case <-time.After(10 * time.Second):
				t.Fatal("no notification")
			}
		})
	}
}

// brokenNotifiers fail, and take longer than a post may.
func brokenNotifiers(t *testing.T) map[string]notify.Notifier {
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	return map[string]notify.Notifier{
		"failing": notifierFunc(func(_, _, _, _ string) error { return errors.New("notifier broke") }),
		"slow":    notifierFunc(func(_, _, _, _ string) error { <-hang; return nil }),
	}
}

// wantNotifyError checks that focus.log has the notifier's failure.
func (h *home) wantNotifyError() {
	h.t.Helper()
	if !slices.ContainsFunc(h.logLines(), func(l string) bool { return strings.Contains(l, " notify error=") }) {
		h.t.Errorf("focus.log %q has no notify error", h.logLines())
	}
}

// TestABrokenNotifierLeavesTheHookAlone is plan decision 11: the hook's exit
// status, output and stored state are as with a working one.
func TestABrokenNotifierLeavesTheHookAlone(t *testing.T) {
	for name, n := range brokenNotifiers(t) {
		t.Run(name, func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishDone))
			t.Setenv(SessionEnv, "fs-1")
			a, stdout, stderr := testApp(payload(t, "stop.json"))
			a.notifier = n
			start := time.Now()
			if code := a.run([]string{"hook", "claude"}); code != exitOK {
				t.Errorf("exit %d, want 0", code)
			}
			if took := time.Since(start); took > core.AlertPostTimeout+3*time.Second {
				t.Errorf("took %v, want the post bounded to %v", took, core.AlertPostTimeout)
			}
			if stdout.Len()+stderr.Len() != 0 {
				t.Errorf("printed %q %q, want nothing", stdout, stderr)
			}
			wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Question})
			h.wantNotifyError()
		})
	}
}

// TestABrokenNotifierLeavesTheHoldAlone: a held request still holds, and the
// panel's answer still reaches the agent.
func TestABrokenNotifierLeavesTheHoldAlone(t *testing.T) {
	for name, n := range brokenNotifiers(t) {
		t.Run(name, func(t *testing.T) {
			h := newHome(t, focusSession("fs-1", config.FinishPR))
			t.Setenv(SessionEnv, "fs-1")
			done := holdInProcess(t, "permission-request-bash.json", func(a *app) { a.notifier = n })
			// The panel can answer while the notification is still being posted.
			if err := h.answer(h.waitHeld(1)[0], true, ""); err != nil {
				t.Fatal(err)
			}
			if r := ended(t, done); r.code != exitOK || r.stdout != printedAllow || r.stderr != "" {
				t.Errorf("exit %d, printed %q %q; want the approval", r.code, r.stdout, r.stderr)
			}
			h.wantNotifyError()
		})
	}
}

// TestHookNotifiesBeforeItHolds: the developer hears of a permission
// request while it can still be answered.
func TestHookNotifiesBeforeItHolds(t *testing.T) {
	h := newHome(t, focusSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	posted := make(chan string, 1)
	done := holdInProcess(t, "permission-request-bash.json", func(a *app) {
		a.notifier = notifierFunc(func(_, _, body, _ string) error { posted <- body; return nil })
	})
	select {
	case body := <-posted:
		if !strings.HasPrefix(body, "Wants to use Bash: ") {
			t.Errorf("body %q", body)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("no notification while the request is held")
	}
	if err := h.answer(h.waitHeld(1)[0], false, ""); err != nil {
		t.Fatal(err)
	}
	if r := ended(t, done); r.stdout != printedDenyNoNote {
		t.Errorf("printed %q", r.stdout)
	}
}

// TestQuestionsNotifyWithFocusClosed is US9.1 and SC-002 with the built
// binary: a fake Claude Code and a fake Codex each ask a question with no
// TUI running, and terminal-notifier, a stub here, gets a post within 10
// seconds with the right group, text and click command.
func TestQuestionsNotifyWithFocusClosed(t *testing.T) {
	for _, agentName := range []string{claude.Name, codex.Name} {
		t.Run(agentName, func(t *testing.T) {
			bothWays(t, func(t *testing.T, viaTmux bool) { testNotifiesWithFocusClosed(t, agentName, viaTmux) })
		})
	}
}

func testNotifiesWithFocusClosed(t *testing.T, agentName string, viaTmux bool) {
	// Each call's arguments go to a file of its own, whole once it is there.
	bin, posts := t.TempDir(), t.TempDir()
	stub := "#!/bin/sh\nprintf '%s\\0' \"$@\" > '" + posts + "'/tmp.$$ && mv '" + posts + "'/tmp.$$ '" + posts + "'/post.$$\n"
	notifier := filepath.Join(bin, notify.TerminalNotifier)
	if err := os.WriteFile(notifier, []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	// Focus gives a post 2 seconds and doesn't send it again, which the
	// stub's first start can outlast. That one is made here, and its record
	// removed.
	if err := runOnce(notifier, "first run"); err != nil {
		t.Fatal(err)
	}
	first, _ := filepath.Glob(filepath.Join(posts, "post.*"))
	if len(first) != 1 {
		t.Fatalf("the stub's first run left %d records, want 1", len(first))
	}
	if err := os.Remove(first[0]); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))

	id := "fs-alert-" + agentName
	r := startAgentAs(t, agentName, viaTmux, id, config.FinishDone, "prompt\nwait\nask Which database should I use?\nwait\n")
	r.expect(itWorking, turnStarted)
	if _, err := r.st.UpdateSession(context.Background(), id, func(s *store.Session) error {
		s.TicketTitle = "Add the store"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	r.typeLine("go")
	r.expect(itQuestion, asked("Which database should I use?"))

	var files []string
	for deadline := r.stepAt.Add(stateDeadline); len(files) == 0; time.Sleep(20 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("no notification within %v (SC-002)", stateDeadline)
		}
		files, _ = filepath.Glob(filepath.Join(posts, "post.*"))
	}
	t.Logf("notified %v after the agent's step", time.Since(r.stepAt).Round(time.Millisecond))
	b, err := os.ReadFile(files[0])
	if err != nil {
		t.Fatal(err)
	}
	click, err := notify.ClickCommand(r.home, focusBin, id)
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
	want := []string{"-group", config.Paths{Dir: r.home}.NotifyGroup(), "-title", "demo · #7 Add the store",
		"-message", "Which database should I use?", "-execute", click}
	if len(files) != 1 || !slices.Equal(got, want) {
		t.Errorf("%d posts, the first %q\nwant one, %q", len(files), got, want)
	}
}
