package main

import (
	"context"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// codexSession is a Codex session as dispatch stores it.
func codexSession(id string, finish config.Finish) store.Session {
	s := focusSession(id, finish)
	s.Agent = codex.Name
	return s
}

// TestDriversOfferTheConfigsModels: there is a driver for every agent the
// config may name, and each offers the models of the config as last read for
// its own agent, which it gets only after the drivers are made.
func TestDriversOfferTheConfigsModels(t *testing.T) {
	a, _, _ := testApp("")
	var cfg *config.Config
	ds := a.drivers(func() *config.Config { return cfg })
	for _, name := range config.Agents {
		if d := ds[name]; d == nil || d.Name() != name {
			t.Errorf("no driver for %s: %v", name, d)
		}
	}
	models := func() (cl, cx []string) {
		return ds[claude.Name].(*claude.Driver).ModelsFrom(), ds[codex.Name].(*codex.Driver).ModelsFrom()
	}
	if cl, cx := models(); len(cl)+len(cx) != 0 {
		t.Errorf("models before a config is read = %q and %q, want none", cl, cx)
	}
	cfg = &config.Config{
		Defaults: config.Defaults{Agent: claude.Name, Model: "claude-opus-5-5"},
		Projects: []config.Project{
			{Name: "b", Agent: claude.Name, Model: "claude-sonnet-4-5"},
			{Name: "c", Agent: codex.Name, Model: "gpt-x"},
			{Name: "d", Agent: codex.Name},
		},
	}
	cl, cx := models()
	if want := []string{"claude-opus-5-5", "claude-sonnet-4-5"}; !slices.Equal(cl, want) {
		t.Errorf("Claude Code's models = %q, want %q", cl, want)
	}
	if want := []string{"gpt-x"}; !slices.Equal(cx, want) {
		t.Errorf("Codex's models = %q, want %q", cx, want)
	}
}

// TestHookCodexRecordsAndRecomputes runs focus hook codex with each recorded
// Codex payload but the permission requests, which are held
// (TestHookCodexPermissionAnswers).
func TestHookCodexRecordsAndRecomputes(t *testing.T) {
	question := rules.Status{State: rules.Blocked, Reason: rules.Question}
	limit := rules.Status{State: rules.Blocked, Reason: rules.LimitOrLogin}
	unclear := rules.Status{State: rules.Blocked, Reason: rules.Unclear}
	working := rules.Status{State: rules.Working}
	cases := map[string]struct {
		kind  string
		want  rules.Status
		limit string
	}{
		"user-prompt-submit.json":               {kind: "turn-started", want: working},
		"pre-tool-use.json":                     {kind: "tool-started", want: working},
		"post-tool-use.json":                    {kind: "tool-ended", want: working},
		"stop.json":                             {kind: "turn-ended", want: question},
		"stop-no-message.json":                  {kind: "turn-ended", want: question},
		"interrupt.json":                        {kind: "turn-ended", want: question},
		"post-model-request-usage-limit.json":   {kind: "limit-or-login", want: limit, limit: "usage limit"},
		"post-model-request-login-expired.json": {kind: "limit-or-login", want: limit, limit: "login expired"},
		"post-model-request-spend-cap.json":     {kind: "limit-or-login", want: limit, limit: "billing"},
		"post-model-request-rate-limit.json":    {kind: core.KindOther, want: unclear},
		"post-model-request-unauthorized.json":  {kind: core.KindOther, want: unclear},
		"post-model-request-completed.json":     {kind: core.KindOther, want: unclear},
		"unknown-event.json":                    {kind: core.KindOther, want: unclear},
		"session-end.json":                      {kind: "exit", want: rules.Status{State: rules.Stopped}},
	}
	files, err := filepath.Glob(filepath.Join("..", "..", "internal", "agent", "codex", "testdata", "hooks", "*.json"))
	if err != nil || len(files) == 0 {
		t.Fatalf("no recorded payloads: %v", err)
	}
	for _, path := range files {
		file := filepath.Base(path)
		if file == "manifest.json" || strings.HasPrefix(file, "malformed-") || strings.HasPrefix(file, "permission-request-") {
			continue
		}
		t.Run(file, func(t *testing.T) {
			c, ok := cases[file]
			if !ok {
				t.Fatal("no case for this recorded payload")
			}
			in := agentPayload(t, codex.Name, file)
			e, err := codex.ParseHook("", []byte(in))
			if err != nil {
				t.Fatal(err)
			}
			h := newHome(t, codexSession("fs-1", config.FinishDone))
			t.Setenv(SessionEnv, "fs-1")
			a, stdout, stderr := testApp(in)
			if code := a.run([]string{"hook", "codex"}); code != 0 {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if stdout.Len()+stderr.Len() != 0 {
				t.Errorf("printed %q %q, want nothing", stdout, stderr)
			}
			evs := h.events("fs-1")
			if len(evs) == 0 || evs[0].Kind != c.kind || evs[0].Source != store.SourceAgent {
				t.Fatalf("events %+v, want first a %s from the agent", evs, c.kind)
			}
			s := h.session("fs-1")
			want := core.Waiting{}
			switch c.want {
			case question:
				want.Question = e.Message
			case limit:
				want.Limit, want.Message = c.limit, e.Message
			case unclear:
				want.Hint = core.HintUnknown
			}
			if w := wantStatus(t, s, c.want); !reflect.DeepEqual(w, want) {
				t.Errorf("waiting %+v, want %+v", w, want)
			}
			if e.AgentSessionID == "" || s.AgentSessionID != e.AgentSessionID {
				t.Errorf("agent session ID %q, want the payload's %q", s.AgentSessionID, e.AgentSessionID)
			}
			if lines := h.logLines(); len(lines) != 1 || !strings.Contains(lines[0], " hook codex session=fs-1 event="+e.Hook+" ") {
				t.Errorf("log %q, want one hook codex line", lines)
			}
		})
	}
}

// TestHookIgnoresAnotherAgentsSession: a hook of one agent called for a
// session of the other records and prints nothing, holds nothing, exits 0
// and says so in the log.
func TestHookIgnoresAnotherAgentsSession(t *testing.T) {
	for _, c := range []struct {
		hook string
		s    store.Session
	}{
		{codex.Name, focusSession("fs-1", config.FinishPR)},
		{claude.Name, codexSession("fs-1", config.FinishPR)},
	} {
		for _, file := range []string{"stop.json", "permission-request-bash.json"} {
			t.Run(c.hook+" "+file, func(t *testing.T) {
				h := newHome(t, c.s)
				t.Setenv(SessionEnv, "fs-1")
				before := h.changes()
				a, stdout, stderr := testApp(agentPayload(t, c.hook, file))
				if code := a.run([]string{"hook", c.hook}); code != exitOK {
					t.Errorf("exit %d, want 0", code)
				}
				if stdout.Len()+stderr.Len() != 0 {
					t.Errorf("printed %q %q, want nothing", stdout, stderr)
				}
				if after := h.changes(); after != before {
					t.Errorf("the store changed (%d to %d)", before, after)
				}
				want := "ignored: the session's agent is " + c.s.Agent + ", not " + c.hook
				if lines := h.logLines(); len(lines) != 1 || !strings.Contains(lines[0], want) {
					t.Errorf("log %q, want one line with %q", lines, want)
				}
			})
		}
	}
}

// TestHookCodexPermissionAnswers: a Codex PermissionRequest, which carries no
// ID, is held under one Focus makes, and the answer is printed in Codex's
// shape.
func TestHookCodexPermissionAnswers(t *testing.T) {
	for _, c := range []struct {
		name, file, tool string
		allow            bool
		note, outcome    string
	}{
		{"allow", "permission-request-bash.json", "Bash", true, "", "outcome=allow state=Working"},
		{"deny with a note", "permission-request-apply-patch.json", "apply_patch", false, "use the staging DB", "outcome=deny state=Working"},
		{"deny without a note", "permission-request-bash.json", "Bash", false, "", "outcome=deny state=Working"},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t, codexSession("fs-1", config.FinishPR))
			t.Setenv(SessionEnv, "fs-1")
			done := holdAgent(t, codex.Name, c.file, nil)
			id := h.waitHeld(1)[0]
			if !strings.HasPrefix(id, "codex-") {
				t.Errorf("request ID %q, want one the Codex driver made", id)
			}
			w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Permission})
			if w.RequestID != id || w.Tool != c.tool || !w.Held {
				t.Errorf("waiting %+v, want the held %s request", w, c.tool)
			}
			if err := h.answer(id, c.allow, c.note); err != nil {
				t.Fatalf("Answer: %v", err)
			}
			r := ended(t, done)
			want := string((&codex.Driver{}).PermissionAnswer(c.allow, c.note)) + "\n"
			if r.code != 0 || r.stderr != "" || r.stdout != want {
				t.Errorf("exit %d, stderr %q, printed %q; want %q", r.code, r.stderr, r.stdout, want)
			}
			h.wantLogged(id, c.outcome)
		})
	}
}

func TestHookCodexPermissionDeadline(t *testing.T) {
	h := newHome(t, codexSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	done := holdAgent(t, codex.Name, "permission-request-bash.json", func(a *app) { a.holdDeadline = 300 * time.Millisecond })
	id := h.waitHeld(1)[0]
	h.wantReleased(ended(t, done), id, core.ReleasedDeadline)
}

// TestHookCodexInterruptEndsBeforeItsTimeout: Codex kills an Interrupt hook
// after 3 seconds, so a code host that doesn't answer is given up in time to
// store the session's new state.
func TestHookCodexInterruptEndsBeforeItsTimeout(t *testing.T) {
	h := newHome(t, codexSession("fs-1", config.FinishPR))
	t.Setenv(SessionEnv, "fs-1")
	a, _, stderr := testApp(agentPayload(t, codex.Name, "interrupt.json"))
	a.codeHost = fakeHost{pr: func(ctx context.Context) (*codehost.PullRequest, error) {
		<-ctx.Done()
		return nil, ctx.Err()
	}}
	start := time.Now()
	if code := a.run([]string{"hook", "codex"}); code != exitOK {
		t.Fatalf("exit %d, stderr %q", code, stderr)
	}
	if took := time.Since(start); took >= codex.EndTimeout*time.Second {
		t.Errorf("took %v, and Codex would have killed it after %ds", took, codex.EndTimeout)
	}
	w := wantStatus(t, h.session("fs-1"), rules.Status{State: rules.Blocked, Reason: rules.Unclear})
	if w.Hint != core.HintPRCheckFailed {
		t.Errorf("hint %q, want the failed check's", w.Hint)
	}
}

// TestHookCodexStoresTheStateBeforeTheCheck: Codex may kill an Interrupt or
// SessionEnd hook while its finish check still runs, since the 3 seconds also
// cover the login shell it runs the hook through. The state without the
// signal is stored by then. A Stop hook has time to finish, so it stores its
// state once, after the check.
func TestHookCodexStoresTheStateBeforeTheCheck(t *testing.T) {
	working := rules.Status{State: rules.Working}
	question := rules.Status{State: rules.Blocked, Reason: rules.Question}
	stopped := rules.Status{State: rules.Stopped}
	ready := rules.Status{State: rules.ReadyForReview}
	open := &codehost.PullRequest{Number: 3, URL: "https://github.com/acme/demo/pull/3", State: codehost.Open, HeadSHA: "abc"}
	for _, c := range []struct {
		name, file    string
		pr            *codehost.PullRequest
		during, after rules.Status
	}{
		{"interrupt", "interrupt.json", nil, question, question},
		{"interrupt with the signal", "interrupt.json", open, question, ready},
		{"session end", "session-end.json", nil, stopped, stopped},
		{"stop", "stop.json", nil, working, question},
	} {
		t.Run(c.name, func(t *testing.T) {
			h := newHome(t, codexSession("fs-1", config.FinishPR))
			t.Setenv(SessionEnv, "fs-1")
			a, _, stderr := testApp(agentPayload(t, codex.Name, "user-prompt-submit.json"))
			if code := a.run([]string{"hook", "codex"}); code != exitOK {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			wantStatus(t, h.session("fs-1"), working)

			a, _, stderr = testApp(agentPayload(t, codex.Name, c.file))
			calls := 0
			a.codeHost = fakeHost{pr: func(context.Context) (*codehost.PullRequest, error) {
				// What a kill here would leave stored.
				calls++
				wantStatus(t, h.session("fs-1"), c.during)
				return c.pr, nil
			}}
			if code := a.run([]string{"hook", "codex"}); code != exitOK {
				t.Fatalf("exit %d, stderr %q", code, stderr)
			}
			if calls != 1 {
				t.Errorf("%d code host calls, want 1", calls)
			}
			wantStatus(t, h.session("fs-1"), c.after)
		})
	}
}

func TestFinishTimeout(t *testing.T) {
	a, _, _ := testApp("")
	ds := a.drivers(nil)
	for _, c := range []struct {
		agent, hook string
		want        time.Duration
	}{
		{codex.Name, "Interrupt", 2 * time.Second},
		{codex.Name, "SessionEnd", 2 * time.Second},
		{codex.Name, "Stop", 0},
		{claude.Name, "Stop", 0},
	} {
		if got := finishTimeout(ds[c.agent], c.hook); got != c.want {
			t.Errorf("finishTimeout(%s, %s) = %v, want %v", c.agent, c.hook, got, c.want)
		}
	}
}
