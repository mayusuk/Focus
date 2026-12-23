package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// callWith is call with notifier n and the focus binary bin.
func (o *outsideCaller) callWith(in string, n notify.Notifier, bin string) {
	o.t.Helper()
	a, stdout, stderr := testApp(in)
	a.processes, a.ppid = o.tree, func() int { return shellPID }
	a.getenv = func(k string) string { return o.env[k] }
	a.notifier = n
	a.focusBin = func() (string, error) { return bin, nil }
	o.quiet(a, stdout, stderr)
}

// TestOutsideHookNotifies: with recorded payloads of both agents, and a session
// ID made to break out of the click command. The command is run as
// terminal-notifier runs it, and must give focus open one word that names the
// session.
func TestOutsideHookNotifies(t *testing.T) {
	const evil = `x'; touch pwned; echo "$(touch pwned)" & # --open`
	for _, c := range []struct{ agent, label, file, body string }{
		{"claude", "Claude Code", "stop.json", "I've completed the refactoring. Here's a summary..."},
		{"claude", "Claude Code", "permission-request-bash.json", "Wants to use Bash: rm -rf node_modules"},
		{"claude", "Claude Code", "stop-failure-rate-limit.json", "usage limit: API Error: Rate limit reached"},
		{"codex", "Codex", "stop.json", "Opened PR #24: the redirect now checks the session first."},
	} {
		t.Run(c.agent+" "+c.file, func(t *testing.T) {
			o := newOutside(t, c.agent)
			bin, args := filepath.Join(t.TempDir(), "focus"), filepath.Join(t.TempDir(), "args")
			script := "#!/bin/sh\nfor a in \"$@\"; do printf '%s\\n' \"$a\"; done > '" + args + "'\n"
			if err := os.WriteFile(bin, []byte(script), 0o755); err != nil {
				t.Fatal(err)
			}
			var got []notifyArgs
			n := notifierFunc(func(group, title, body, click string) error {
				got = append(got, notifyArgs{group, title, body, click})
				return nil
			})
			id := map[string]any{"session_id": evil}
			o.callWith(o.recorded("user-prompt-submit.json", id), n, bin)
			o.callWith(o.recorded(c.file, id), n, bin)
			if len(got) != 1 {
				t.Fatalf("posted %+v, want one; log %q", got, o.h.logLines())
			}
			title := filepath.Base(o.dir) + " · " + c.label + " outside Focus, in iTerm2"
			if got[0].group != (config.Paths{Dir: o.h.dir}).NotifyGroup() || got[0].title != title || !strings.HasPrefix(got[0].body, c.body) {
				t.Errorf("posted %+v\nwant %q, %q", got[0], title, c.body)
			}

			cmd := exec.Command("/bin/sh", "-c", got[0].click)
			cmd.Env, cmd.Dir = []string{}, t.TempDir()
			if out, err := cmd.CombinedOutput(); err != nil || len(out) != 0 {
				t.Fatalf("%s\n%v, output %q", got[0].click, err, out)
			}
			b, err := os.ReadFile(args)
			if err != nil {
				t.Fatal(err)
			}
			words := strings.Split(strings.TrimSuffix(string(b), "\n"), "\n")
			if len(words) != 2 || words[0] != "open" {
				t.Fatalf("the click ran focus %q, want open and one word", words)
			}
			if name, back, ok := store.ParseOutsideID(words[1]); !ok || name != c.agent || back != evil {
				t.Errorf("the click opens %q, %q; want the session", name, back)
			}
			if left, _ := os.ReadDir(cmd.Dir); len(left) != 0 {
				t.Errorf("the click made %v", left)
			}
		})
	}
}

// TestABrokenNotifierLeavesAnOutsideHookAlone: callWith checks the exit status
// and that nothing is printed.
func TestABrokenNotifierLeavesAnOutsideHookAlone(t *testing.T) {
	for name, n := range brokenNotifiers(t) {
		t.Run(name, func(t *testing.T) {
			o := newOutside(t, "claude")
			o.call(o.recorded("user-prompt-submit.json", nil))
			start := time.Now()
			o.callWith(o.recorded("stop.json", nil), n, testFocusBin)
			if took := time.Since(start); took > core.AlertPostTimeout+3*time.Second {
				t.Errorf("took %v, want the post bounded to %v", took, core.AlertPostTimeout)
			}
			if got := o.one(); got.Reason != core.ReasonName(rules.Question) {
				t.Errorf("state %q %q, want the question", got.State, got.Reason)
			}
			o.h.wantNotifyError()
		})
	}
}

// TestOpenAnOutsideSession: focus open takes its ID as it takes a session's.
// One that has ended, Focus opens too, to say so. One that was killed ran no
// hook, so its row is still there.
func TestOpenAnOutsideSession(t *testing.T) {
	for name, c := range map[string]struct {
		running, ended, killed, detaches bool
		log                              string
	}{
		"Focus open":                  {running: true, detaches: true, log: "outcome=requested,detached,raised"},
		"Focus open, it ended":        {running: true, ended: true, log: "outcome=unknown-session,requested,raised"},
		"Focus open, it was killed":   {running: true, killed: true, log: "outcome=unknown-session,requested,raised"},
		"Focus closed, it was killed": {killed: true, log: "outcome=opened"},
		"Focus closed":                {log: "outcome=opened"},
		"Focus closed, and it too":    {ended: true, log: "outcome=opened"},
	} {
		t.Run(name, func(t *testing.T) {
			h := newHome(t)
			st := h.open()
			o, _, err := st.UpsertOutside(context.Background(), "claude", "a b", store.OutsideProcess{PID: agentPID, Started: agentStarted},
				func(o *store.OutsideSession, _ store.OutsideBefore) error { o.State = "blocked"; return nil })
			if err == nil && c.ended {
				err = st.DeleteOutside(context.Background(), "claude", "a b")
			}
			if err != nil {
				t.Fatal(err)
			}
			st.Close()
			var asked []string
			var opened [][]string
			if c.running {
				h.putUI(4242, 0)
				asked = []string{"open outside:claude:a+b"}
			} else {
				opened = [][]string{{"env", "FOCUS_HOME=" + h.dir, testFocusBin, "--open", "outside:claude:a+b"}}
			}
			a, _, stderr := testApp("")
			tree := processTree{}
			if !c.killed {
				tree[agentPID] = process.Process{Name: "claude", Started: agentStarted}
			}
			a.processes = tree
			f := &fakeTerminal{}
			f.use(a)
			if code := a.run([]string{"open", o.ID()}); code != exitOK {
				t.Errorf("exit code %d; stderr %q", code, stderr)
			}
			if got := h.asked(); !slices.Equal(got, asked) {
				t.Errorf("the TUI is asked %q, want %q", got, asked)
			}
			if !slices.EqualFunc(f.opened, opened, slices.Equal[[]string]) {
				t.Errorf("opened %q, want %q", f.opened, opened)
			}
			if got := len(f.detached) != 0; got != c.detaches {
				t.Errorf("detached %q, want so: %v", f.detached, c.detaches)
			}
			if log := strings.Join(h.logLines(), "\n"); !strings.Contains(log, c.log) {
				t.Errorf("focus.log = %q, want it to hold %q", log, c.log)
			}
		})
	}
}
