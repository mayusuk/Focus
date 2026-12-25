package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// resumeHost is a steerHost that also starts agents.
type resumeHost struct {
	steerHost
	starts   []started
	startErr error
	// onStop runs in each Stop, and onStart in each Start.
	onStop, onStart func()
}

func (h *resumeHost) Start(id, dir string, argv []string, env map[string]string) (host.Target, error) {
	if h.onStart != nil {
		h.onStart()
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.starts = append(h.starts, started{id: id, dir: dir, argv: argv, env: env})
	if h.startErr != nil {
		return "", h.startErr
	}
	return host.Target(id), nil
}

func (h *resumeHost) Stop(t host.Target) error {
	if h.onStop != nil {
		h.onStop()
	}
	return h.steerHost.Stop(t)
}

// resumeFixture is a steerFixture whose session has a worktree folder and an
// agent session ID, with drivers that build the real commands.
type resumeFixture struct {
	*steerFixture
	host   *resumeHost
	claude *checkedDriver
}

const oldAgentID = "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10"

func newResumeFixture(t *testing.T, agentName string) *resumeFixture {
	t.Helper()
	f := &resumeFixture{steerFixture: newSteerFixture(t), host: &resumeHost{},
		claude: &checkedDriver{Driver: &claude.Driver{}, status: readyClaude}}
	f.hook.Drivers[claude.Name] = f.claude
	f.hook.Drivers[codex.Name] = checkedCodex{&codex.Driver{}}
	f.d.Host = f.host
	f.d.FocusBin = "/opt/focus/bin/focus"
	f.d.NewAgentSessionID = func() string { return "new-agent-id" }
	f.change(func(s *store.Session) {
		s.Agent, s.Model, s.AgentSessionID, s.WorktreePath = agentName, "m1", oldAgentID, t.TempDir()
	})
	return f
}

func (f *resumeFixture) change(edit func(s *store.Session)) {
	f.t.Helper()
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		edit(s)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// firstTurn is a session's start: Focus's first prompt, and the agent on it.
func (f *resumeFixture) firstTurn() {
	f.t.Helper()
	if _, err := f.d.Prompt(ctx, f.id, "Work on acme/demo#7"); err != nil {
		f.t.Fatal(err)
	}
	f.agent(turnStarted("Work on acme/demo#7"))
}

func (f *resumeFixture) crash() {
	f.t.Helper()
	if _, err := f.hook.PaneDied(ctx, f.id, "3", ""); err != nil {
		f.t.Fatal(err)
	}
	f.wantStatus(failed)
}

func (f *resumeFixture) stop() {
	f.t.Helper()
	if _, err := f.d.Stop(ctx, f.id); err != nil {
		f.t.Fatal(err)
	}
	f.wantStatus(stopped)
	f.host.stops = nil
}

func (f *resumeFixture) resume(opts ResumeOptions) store.Session {
	f.t.Helper()
	s, err := f.d.Resume(ctx, f.id, opts)
	if err != nil {
		f.t.Fatalf("Resume: %v", err)
	}
	return s
}

// recompute recomputes the session, as the poller does.
func (f *resumeFixture) recompute() {
	f.t.Helper()
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		f.t.Fatal(err)
	}
}

func (f *resumeFixture) kinds() []string {
	f.t.Helper()
	evs, err := f.st.EventsSince(ctx, f.id, time.Time{})
	if err != nil {
		f.t.Fatal(err)
	}
	var out []string
	for _, e := range evs {
		out = append(out, e.Kind)
	}
	return out
}

func testResume(t *testing.T) {
	commands := map[string]struct{ plain, prompted []string }{
		claude.Name: {
			[]string{"claude", "--resume", oldAgentID, "--model", "m1"},
			[]string{"claude", "--resume", oldAgentID, "--model", "m1", "--", "- go on"},
		},
		codex.Name: {
			[]string{"codex", "resume", "--model", "m1", "--", oldAgentID},
			[]string{"codex", "resume", "--model", "m1", "--", oldAgentID, "- go on"},
		},
	}
	ends := map[string]func(f *resumeFixture){
		"Stopped from Focus": (*resumeFixture).stop,
		"Failed":             (*resumeFixture).crash,
		"Stopped after a clean exit": func(f *resumeFixture) {
			f.agent(sessionEnd())
			f.wantStatus(stopped)
		},
	}
	for name, want := range commands {
		for how, end := range ends {
			t.Run(name+"/"+how, func(t *testing.T) {
				f := newResumeFixture(t, name)
				f.firstTurn()
				end(f)
				before := f.session()

				s := f.resume(ResumeOptions{Prompt: " \n"})
				if s.ID != f.id || s.Stopped || s.AgentSessionID != oldAgentID || s.WorktreePath != before.WorktreePath {
					t.Errorf("returned %+v", s)
				}
				if w := f.wantStatus(unclear); w.Hint != HintResumed {
					t.Errorf("hint %q, want %q", w.Hint, HintResumed)
				}
				if !s.PromptMark.At.Equal(before.PromptMark.At) {
					t.Error("a resume without a prompt took a new mark")
				}
				if !slices.Equal(f.host.stops, []host.Target{"fs-1"}) {
					t.Errorf("stopped %v, want the old pane once", f.host.stops)
				}
				if len(f.host.starts) != 1 {
					t.Fatalf("started %+v, want one agent", f.host.starts)
				}
				st := f.host.starts[0]
				if st.id != f.id || st.dir != before.WorktreePath || !slices.Equal(st.argv, want.plain) {
					t.Errorf("started %+v, want %q in %s", st, want.plain, before.WorktreePath)
				}
				if st.env[SessionEnv] != f.id || !strings.HasPrefix(st.env["PATH"], "/opt/focus/bin") {
					t.Errorf("env %v", st.env)
				}

				// The old exit doesn't come back, and the first event
				// settles the state.
				f.clock.Advance(time.Hour)
				f.recompute()
				f.wantStatus(unclear)
				f.agent(stop("Which database?"))
				if w := f.wantStatus(question); w.Question != "Which database?" {
					t.Errorf("waits on %+v", w)
				}
				f.crash() // and a new exit counts

				f.resume(ResumeOptions{Prompt: "- go on"})
				f.wantStatus(working)
				if got := f.host.starts[1].argv; !slices.Equal(got, want.prompted) {
					t.Errorf("started %q, want %q", got, want.prompted)
				}
			})
		}
	}
}

// testResumeHintEndsWithTheAgentsFirstEvent: also for an event that says
// nothing about the state.
func testResumeHintEndsWithTheAgentsFirstEvent(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	f.resume(ResumeOptions{})
	f.agent(agent.Event{Hook: "Notification"})
	if w := f.wantStatus(unclear); w.Hint != HintUnknown {
		t.Errorf("hint %q, want %q", w.Hint, HintUnknown)
	}
}

// testResumeWithAPromptNeedsTheFinishSignalAgain: the pull request opened
// before the resume isn't the finish signal of the new prompt.
func testResumeWithAPromptNeedsTheFinishSignalAgain(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.heads.set("abc", "abc")
	f.codes.setPR(openPRWithChecks("abc"))
	f.agent(stop("Opened #24."))
	f.wantStatus(ready)
	f.stop()
	before := f.session()

	s := f.resume(ResumeOptions{Prompt: "Add tests.\nAnd docs."})
	f.wantStatus(working)
	if !s.PromptMark.At.After(before.PromptMark.At) || s.PromptMark.PushedHead != "abc" || s.PromptMark.LocalHead != "abc" {
		t.Errorf("mark %+v, want a new one at abc", s.PromptMark)
	}
	if e := f.lastEvent(); e.Kind != "prompt" || e.Details.Message != "Add tests.\nAnd docs." {
		t.Errorf("last event %s %q, want the prompt", e.Kind, e.Details.Message)
	}
	f.agent(turnStarted("Add tests.\nAnd docs."))
	f.agent(stop("Which tests?"))
	f.wantStatus(question)

	f.codes.setPR(openPRWithChecks("def"))
	f.agent(turnStarted("all"))
	f.agent(stop("Pushed."))
	f.wantStatus(ready)
}

// testResumeAfterATurnCutShortStartsAgain: unlike "continue" after an interrupt,
// a resume needs new commits on the pull request, whether its prompt comes with
// it or is typed later, so a question isn't taken for finished work.
func testResumeAfterATurnCutShortStartsAgain(t *testing.T) {
	for name, end := range map[string]func(f *resumeFixture){"stopped": (*resumeFixture).stop, "crashed": (*resumeFixture).crash} {
		for how, opts := range map[string]ResumeOptions{"prompt": {Prompt: "also rename Foo"}, "no prompt": {}} {
			t.Run(name+"/"+how, func(t *testing.T) {
				f := newResumeFixture(t, claude.Name)
				f.firstTurn()
				f.heads.set("abc", "abc")
				f.codes.setPR(openPRWithChecks("abc"))
				end(f)
				f.resume(opts)
				f.agent(turnStarted("also rename Foo"))
				f.agent(stop("To what?"))
				f.wantStatus(question)
			})
		}
	}
}

// testResumeClearsMarkedDone: a session marked done and then stopped is
// Stopped, and its resumed agent counts.
func testResumeClearsMarkedDone(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	if _, err := f.d.MarkDone(ctx, f.id); err != nil {
		t.Fatal(err)
	}
	f.stop()
	f.resume(ResumeOptions{Prompt: "One more thing."})
	f.wantStatus(working)
}

func testResumeRefusals(t *testing.T) {
	loggedOut := agent.AgentStatus{Installed: true, Problems: []agent.Problem{
		{Area: agent.AreaLogin, Message: "Claude Code is not logged in", Fix: "Run claude"}}}
	tooOld := agent.AgentStatus{Installed: true, LoggedIn: true, Problems: []agent.Problem{
		{Area: agent.AreaInstall, Message: "Claude Code is too old", Fix: "Update it"}}}
	unavailable := func(err error) bool {
		var un *AgentUnavailableError
		return errors.As(err, &un) && un.Resuming
	}
	is := func(want error) func(error) bool { return func(err error) bool { return errors.Is(err, want) } }
	cases := []struct {
		name  string
		setup func(f *resumeFixture)
		opts  ResumeOptions
		is    func(error) bool
		in    string
	}{
		{"Working", func(f *resumeFixture) { f.firstTurn() }, ResumeOptions{}, is(ErrNotResumable), "stop it first"},
		{"Blocked", func(f *resumeFixture) { f.firstTurn(); f.agent(stop("Which?")) }, ResumeOptions{}, is(ErrNotResumable), "reply to it"},
		{"Done", func(f *resumeFixture) {
			f.firstTurn()
			if _, err := f.d.MarkDone(ctx, f.id); err != nil {
				f.t.Fatal(err)
			}
		}, ResumeOptions{}, is(ErrSessionDone), "dispatch its ticket again"},
		{"archived", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.Archived = true })
		}, ResumeOptions{}, is(ErrArchived), "bring it back"},
		{"another host", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.Host = "build-box" })
		}, ResumeOptions{}, is(ErrUnreachable), "build-box"},
		{"started outside Focus", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.Origin = "outside" })
		}, ResumeOptions{}, is(ErrUnreachable), "use the terminal it runs in"},
		{"worktree gone", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.WorktreePath = filepath.Join(s.WorktreePath, "gone") })
		}, ResumeOptions{}, is(ErrWorktreeGone), "dispatch its ticket again"},
		{"no worktree", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.WorktreePath = "" })
		}, ResumeOptions{StartOver: true}, is(ErrWorktreeGone), "dispatch its ticket again"},
		{"never had a worktree, without StartOver", func(f *resumeFixture) {
			f.prompt()
			f.crash()
			f.change(func(s *store.Session) { s.WorktreePath, s.Branch = "", "" })
		}, ResumeOptions{}, is(ErrNoConversation), "first prompt"},
		{"a file for a worktree", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) {
				s.WorktreePath = filepath.Join(s.WorktreePath, "file")
				if err := os.WriteFile(s.WorktreePath, nil, 0o644); err != nil {
					f.t.Fatal(err)
				}
			})
		}, ResumeOptions{}, is(ErrWorktreeGone), "dispatch its ticket again"},
		{"agent missing", func(f *resumeFixture) { f.firstTurn(); f.crash(); f.claude.status = agent.AgentStatus{} },
			ResumeOptions{}, unavailable, "can't start Claude Code"},
		{"agent too old", func(f *resumeFixture) { f.firstTurn(); f.crash(); f.claude.status = tooOld },
			ResumeOptions{}, unavailable, "Fix: Update it"},
		{"agent logged out", func(f *resumeFixture) { f.firstTurn(); f.stop(); f.claude.status = loggedOut },
			ResumeOptions{Prompt: "go on"}, unavailable, "Fix: Run claude"},
		{"no driver", func(f *resumeFixture) { f.firstTurn(); f.crash(); delete(f.d.Drivers, claude.Name) },
			ResumeOptions{}, func(error) bool { return true }, "can't start Claude Code"},
		{"focus path not absolute", func(f *resumeFixture) { f.firstTurn(); f.crash(); f.d.FocusBin = "focus" },
			ResumeOptions{}, func(error) bool { return true }, "not absolute"},
		{"heads unreadable", func(f *resumeFixture) { f.firstTurn(); f.crash(); f.heads.err = errors.New("not a git repository") },
			ResumeOptions{Prompt: "go on"}, func(error) bool { return true }, "not a git repository"},
		{"no agent session ID", func(f *resumeFixture) {
			f.firstTurn()
			f.crash()
			f.change(func(s *store.Session) { s.AgentSessionID = "" })
		}, ResumeOptions{Prompt: "go on"}, is(ErrNoConversation), "no earlier conversation"},
		{"no event from the agent", func(f *resumeFixture) { f.prompt(); f.crash() },
			ResumeOptions{}, is(ErrNoConversation), "first prompt"},
		{"start over without a first prompt", func(f *resumeFixture) { f.crash() },
			ResumeOptions{StartOver: true}, func(error) bool { return true }, "no first prompt"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newResumeFixture(t, claude.Name)
			c.setup(f)
			row, events := f.session(), f.kinds()
			changes, err := f.st.Changes(ctx)
			if err != nil {
				t.Fatal(err)
			}

			_, err = f.d.Resume(ctx, f.id, c.opts)
			if err == nil || !c.is(err) || !strings.Contains(err.Error(), c.in) {
				t.Fatalf("Resume: %v, want a refusal with %q", err, c.in)
			}
			if n, _ := f.st.Changes(ctx); n != changes {
				t.Errorf("wrote to the store: row %+v, was %+v; events %v, were %v", f.session(), row, f.kinds(), events)
			}
			if len(f.host.starts) != 0 || len(f.host.stops) != 0 {
				t.Errorf("started %+v, stopped %v", f.host.starts, f.host.stops)
			}
		})
	}

	f := newResumeFixture(t, claude.Name)
	if _, err := f.d.Resume(ctx, "fs-none", ResumeOptions{}); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown session: %v, want ErrNotFound", err)
	}
}

// testResumeAfterAnEarlierPromptsConversation: the agent's events may all be
// from before the latest prompt.
func testResumeAfterAnEarlierPromptsConversation(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.agent(stop("Which?"))
	f.prompt()
	f.crash()
	f.resume(ResumeOptions{})
	if w := f.wantStatus(unclear); w.Hint != HintResumed {
		t.Errorf("hint %q", w.Hint)
	}
}

func testStartOver(t *testing.T) {
	const first = "Work on acme/demo#7"
	for _, c := range []struct {
		name, agent, prompt string
		argv                []string
		id                  string
	}{
		{"Claude Code gets a new ID", claude.Name, "",
			[]string{"claude", "--session-id", "new-agent-id", "--model", "m1", "--", first}, "new-agent-id"},
		{"with a prompt of its own", claude.Name, "Use SQLite.",
			[]string{"claude", "--session-id", "new-agent-id", "--model", "m1", "--", first + "\n\nUse SQLite."}, "new-agent-id"},
		{"Codex chooses its own", codex.Name, "", []string{"codex", "--model", "m1", "--", first}, ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newResumeFixture(t, c.agent)
			// It never started: no hook call, and no tmux target.
			if _, err := f.d.Prompt(ctx, f.id, first); err != nil {
				t.Fatal(err)
			}
			f.crash()
			f.change(func(s *store.Session) { s.TmuxTarget = "" })

			if _, err := f.d.Resume(ctx, f.id, ResumeOptions{Prompt: c.prompt}); !errors.Is(err, ErrNoConversation) {
				t.Fatalf("Resume: %v, want ErrNoConversation", err)
			}
			before := f.session()
			s := f.resume(ResumeOptions{Prompt: c.prompt, StartOver: true})
			f.wantStatus(working)
			if s.AgentSessionID != c.id || s.TmuxTarget != f.id || !s.PromptMark.At.After(before.PromptMark.At) {
				t.Errorf("agent session ID %q, target %q, mark %v", s.AgentSessionID, s.TmuxTarget, s.PromptMark.At)
			}
			if got := f.host.starts; len(got) != 1 || !slices.Equal(got[0].argv, c.argv) || got[0].dir != s.WorktreePath {
				t.Errorf("started %+v, want %q", got, c.argv)
			}

			// Again, it is the first prompt alone, not the last one sent.
			f.crash()
			f.resume(ResumeOptions{StartOver: true})
			if argv := f.host.starts[1].argv; argv[len(argv)-1] != first {
				t.Errorf("the second start got %q, want the first prompt", argv[len(argv)-1])
			}
		})
	}
}

// testTwoResumesStartOneAgent runs two resumes at once on store connections
// of their own.
func testTwoResumesStartOneAgent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "focus.db")
	h := &resumeHost{}
	var ds []*Dispatcher
	for range 2 {
		st, err := store.Open(ctx, path)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { st.Close() })
		ds = append(ds, &Dispatcher{Store: st, Host: h, FocusBin: "/opt/focus", Workspaces: headsOnly{heads: &fakeHeads{}},
			Drivers: Drivers{claude.Name: &checkedDriver{Driver: &claude.Driver{}, status: readyClaude}}})
	}
	s := session("fs-two", config.FinishPR)
	s.Host, s.State, s.AgentSessionID, s.WorktreePath = config.Host, "failed", oldAgentID, t.TempDir()
	insert(t, ds[0].Store, s)
	if _, err := ds[0].Store.AppendEvent(ctx, AgentEvent(s.ID, turnStarted("go"), t0)); err != nil {
		t.Fatal(err)
	}

	errs := make([]error, len(ds))
	var wg sync.WaitGroup
	for i, d := range ds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = d.Resume(ctx, s.ID, ResumeOptions{Prompt: "go on"})
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), ErrNotResumable) {
		t.Errorf("errors %v, want one refused with ErrNotResumable", errs)
	}
	// The one refused must not have stopped the other's agent either.
	if len(h.starts) != 1 || len(h.stops) != 1 {
		t.Errorf("%d starts and %d stops, want one each", len(h.starts), len(h.stops))
	}
}

// testResumeChecksTheStateInItsTransaction: a session another process
// resumed after the first look is refused, and nothing is written.
func testResumeChecksTheStateInItsTransaction(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	f.host.onStop = func() { f.change(func(s *store.Session) { s.State = "working" }) }
	before := f.kinds()
	if _, err := f.d.Resume(ctx, f.id, ResumeOptions{Prompt: "go on"}); !errors.Is(err, ErrNotResumable) {
		t.Fatalf("Resume: %v, want ErrNotResumable", err)
	}
	if len(f.host.starts) != 0 || !slices.Equal(f.kinds(), before) {
		t.Errorf("started %+v; events %v, were %v", f.host.starts, f.kinds(), before)
	}
}

func testResumeWhenTheOldPaneCantBeCleared(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	f.host.stopErr = errors.New("tmux: no answer")
	before := f.kinds()
	if _, err := f.d.Resume(ctx, f.id, ResumeOptions{}); err == nil || !strings.Contains(err.Error(), "no answer") {
		t.Fatalf("Resume: %v, want the host's error", err)
	}
	f.wantStatus(failed)
	if len(f.host.starts) != 0 || !slices.Equal(f.kinds(), before) {
		t.Errorf("started %+v; events %v, were %v", f.host.starts, f.kinds(), before)
	}
}

func testResumeThatDoesntStart(t *testing.T) {
	for _, prompt := range []string{"", "go on"} {
		f := newResumeFixture(t, claude.Name)
		f.firstTurn()
		f.stop()
		f.host.startErr = errors.New("tmux: server exited")
		s, err := f.d.Resume(ctx, f.id, ResumeOptions{Prompt: prompt})
		if err == nil || !strings.Contains(err.Error(), "server exited") {
			t.Fatalf("Resume: %v, want the host's error", err)
		}
		if w := f.wantStatus(failed); w.Exit != "didn't start" || !strings.Contains(s.LastOutput, "server exited") || s.State != "failed" {
			t.Errorf("waits on %+v, returned %q with %q", w, s.State, s.LastOutput)
		}
		f.host.startErr = nil
		f.resume(ResumeOptions{Prompt: prompt})
	}
}

// unpromptedDriver takes no prompt with a resume.
type unpromptedDriver struct{ agent.AgentDriver }

func testResumeAnAgentThatTakesNoPrompt(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	mark := f.session().PromptMark
	f.d.Drivers[claude.Name] = unpromptedDriver{f.claude}
	s, err := f.d.Resume(ctx, f.id, ResumeOptions{Prompt: "go on"})
	if !errors.Is(err, ErrPromptNotSent) || !strings.Contains(err.Error(), "was not sent") {
		t.Fatalf("Resume: %v, want ErrPromptNotSent", err)
	}
	if s.ID != f.id || !s.PromptMark.At.Equal(mark.At) {
		t.Errorf("returned %q with mark %v, want the session with its old mark", s.ID, s.PromptMark)
	}
	if w := f.wantStatus(unclear); w.Hint != HintResumed {
		t.Errorf("hint %q", w.Hint)
	}
	if argv := f.host.starts[0].argv; slices.Contains(argv, "go on") {
		t.Errorf("started %q", argv)
	}
}

// testResumeReleasesHeldRequests: a permission request still held when the
// agent died can't be answered on the resumed session.
func testResumeReleasesHeldRequests(t *testing.T) {
	for _, prompt := range []string{"", "go on"} {
		f := newResumeFixture(t, claude.Name)
		f.firstTurn()
		f.hold(permission("Bash", "req-1"))
		f.crash()
		if got := f.status("req-1"); got != store.RequestHeld {
			t.Fatalf("req-1 is %q before the resume, want held", got)
		}
		f.resume(ResumeOptions{Prompt: prompt})
		if got := f.status("req-1"); got != store.RequestReleased {
			t.Errorf("req-1 is %q, want released", got)
		}
		want := unclear
		if prompt != "" {
			want = working
		}
		if w := f.wantStatus(want); w.RequestID != "" {
			t.Errorf("waits on %+v", w)
		}
		if held, err := HeldPermissions(ctx, f.st, f.id); err != nil || len(held) != 0 {
			t.Errorf("held %+v, %v", held, err)
		}
	}
}

// testALatePaneDiedAfterAResume: tmux's hook for the old pane comes once the
// new agent runs, and doesn't count for it. The new pane's own does.
func testALatePaneDiedAfterAResume(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.stop()
	f.resume(ResumeOptions{Prompt: "go on"})
	pane := PaneRuns
	var asked string
	f.hook.Pane = func(target string) PaneState { asked = target; return pane }
	res, err := f.hook.PaneDied(ctx, f.id, "", "2")
	if err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
	if asked != f.id || len(res.Problems) != 1 || res.Session.ID != f.id {
		t.Errorf("asked about %q; result %+v", asked, res)
	}
	pane = PaneDead
	f.crash()
}

// testAPaneDiedDuringAResume: tmux's hook for the old pane runs beside the
// resume, before the new pane is up, and its exit still doesn't count.
func testAPaneDiedDuringAResume(t *testing.T) {
	// ignored checks a hook call that must have recorded nothing.
	ignored := func(t *testing.T, f *resumeFixture, res Result, err error) {
		t.Helper()
		if err != nil || !slices.Equal(res.Problems, []string{problemStartedAgain}) || res.Session.ID != f.id {
			t.Errorf("result %+v, %v", res, err)
		}
		f.wantStatus(working)
		if e := f.lastEvent(); e.Kind != "prompt" {
			t.Errorf("last event %s, want the resume's prompt", e.Kind)
		}
	}
	for _, status := range []string{"3", "0"} {
		t.Run("resumed after the look at the pane, status "+status, func(t *testing.T) {
			f := newResumeFixture(t, claude.Name)
			f.firstTurn()
			f.stop()
			f.hook.Pane = func(string) PaneState {
				f.resume(ResumeOptions{Prompt: "go on"})
				return PaneDead // as it was before the resume
			}
			res, err := f.hook.PaneDied(ctx, f.id, status, "")
			ignored(t, f, res, err)
		})
		t.Run("resumed before the look at the pane, status "+status, func(t *testing.T) {
			f := newResumeFixture(t, claude.Name)
			f.firstTurn()
			f.stop()
			f.hook.Pane = func(string) PaneState { return PaneGone }
			f.host.onStart = func() {
				res, err := f.hook.PaneDied(ctx, f.id, status, "")
				ignored(t, f, res, err)
			}
			f.resume(ResumeOptions{Prompt: "go on"})
			f.wantStatus(working)
		})
	}
}

// testAPaneDiedJustBeforeAResumesRecord: the old pane's exit takes the write
// lock while the resume, which has cleared that pane, waits for it. The exit
// is recorded first, so it must also sort before the resume.
func testAPaneDiedJustBeforeAResumesRecord(t *testing.T) {
	for _, status := range []string{"3", "0"} {
		t.Run("status "+status, func(t *testing.T) {
			f := newResumeFixture(t, claude.Name)
			f.firstTurn()
			f.stop()
			f.hook.Pane = func(string) PaneState { return PaneDead }

			// The hook first reads the clock for the exit's time, holding the
			// write lock. There it waits until the resume has read its own
			// time; one that reads it only under the lock can't, so not long.
			locked, resumeRead := make(chan struct{}), make(chan struct{})
			var hookOnce, resumeOnce sync.Once
			f.hook.Now = func() time.Time {
				hookOnce.Do(func() {
					close(locked)
					select {
					case <-resumeRead:
					case <-time.After(100 * time.Millisecond):
					}
				})
				return f.clock.Now()
			}
			f.d.Now = func() time.Time {
				at := f.clock.Now()
				resumeOnce.Do(func() { close(resumeRead) })
				return at
			}
			hookEnded := make(chan error, 1)
			f.host.onStop = func() {
				go func() {
					_, err := f.hook.PaneDied(ctx, f.id, status, "")
					hookEnded <- err
				}()
				select {
				case <-locked:
				case <-time.After(5 * time.Second):
					t.Error("the hook didn't get to its write")
				}
			}

			f.resume(ResumeOptions{Prompt: "go on"})
			if err := <-hookEnded; err != nil {
				t.Fatal(err)
			}
			f.recompute()
			f.wantStatus(working)
			kinds := f.kinds()
			exit, resume := slices.Index(kinds, "exit"), slices.Index(kinds, "resume")
			if exit < 0 || resume < exit {
				t.Errorf("events %v, want the exit, then the resume", kinds)
			}
		})
	}
}

// testAPaneDiedWithItsPaneGone: a session never resumed has had only one
// pane, so its exit counts although the pane is gone.
func testAPaneDiedWithItsPaneGone(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.hook.Pane = func(string) PaneState { return PaneGone }
	f.crash()
}

// testResumeWaitsForAStop: a stop that still waits for the old agent when
// its session is resumed ends before the resume touches the pane.
func testResumeWaitsForAStop(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	stopping, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	f.host.onStop = func() {
		// Only the first waits: a sync.Once would hold up the second too.
		if calls.Add(1) == 1 {
			close(stopping)
			<-release
		}
	}
	stopEnded, resumeEnded := make(chan error, 1), make(chan error, 1)
	go func() {
		_, err := f.d.Stop(ctx, f.id)
		stopEnded <- err
	}()
	<-stopping
	f.wantStatus(stopped)
	go func() {
		_, err := f.d.Resume(ctx, f.id, ResumeOptions{Prompt: "go on"})
		resumeEnded <- err
	}()
	select {
	case err := <-resumeEnded:
		t.Errorf("the resume ended (%v) while the stop still ran", err)
		resumeEnded <- err
	case <-time.After(50 * time.Millisecond):
	}
	close(release)
	if err := errors.Join(<-stopEnded, <-resumeEnded); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
	if len(f.host.stops) != 2 || len(f.host.starts) != 1 {
		t.Errorf("stopped %v, started %+v; want the stop, then the resume's stop and start", f.host.stops, f.host.starts)
	}
}

// testStopWaitsForAResume: a stop between a resume's record and its start
// stops the agent the resume starts.
func testStopWaitsForAResume(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	stopEnded := make(chan error, 1)
	f.host.onStart = func() {
		go func() {
			_, err := f.d.Stop(ctx, f.id)
			stopEnded <- err
		}()
		time.Sleep(50 * time.Millisecond)
		if f.session().Stopped {
			t.Error("the stop was recorded before the agent started")
		}
	}
	f.resume(ResumeOptions{Prompt: "go on"})
	if err := <-stopEnded; err != nil {
		t.Fatal(err)
	}
	f.wantStatus(stopped)
	if len(f.host.stops) != 2 {
		t.Errorf("stopped %v, want the old pane and then the new one", f.host.stops)
	}
}

// testResumeWithAMergedPullRequest: idle, the session would be Done at once
// (rule 3), so it needs a prompt.
func testResumeWithAMergedPullRequest(t *testing.T) {
	merge := func(f *resumeFixture) {
		f.t.Helper()
		s := f.session()
		if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: s.Repo, Branch: s.Branch, Number: 24,
			State: string(codehost.Merged), Merged: true, FetchedAt: f.clock.Now()}); err != nil {
			f.t.Fatal(err)
		}
	}
	stoppedSession := func(t *testing.T) *resumeFixture {
		f := newResumeFixture(t, claude.Name)
		f.firstTurn()
		f.stop()
		return f
	}
	refused := func(t *testing.T, f *resumeFixture, opts ResumeOptions, in string) {
		t.Helper()
		before := f.kinds()
		if _, err := f.d.Resume(ctx, f.id, opts); !errors.Is(err, ErrMergedNeedsPrompt) || !strings.Contains(err.Error(), in) {
			t.Fatalf("Resume: %v, want ErrMergedNeedsPrompt with %q", err, in)
		}
		f.wantStatus(stopped)
		if len(f.host.starts) != 0 || !slices.Equal(f.kinds(), before) {
			t.Errorf("started %+v; events %v, were %v", f.host.starts, f.kinds(), before)
		}
	}
	t.Run("merged before", func(t *testing.T) {
		f := stoppedSession(t)
		merge(f)
		refused(t, f, ResumeOptions{Prompt: " \n"}, "resume it with a prompt")
		if len(f.host.stops) != 0 {
			t.Errorf("stopped %v", f.host.stops)
		}
		f.resume(ResumeOptions{Prompt: "One more thing."})
		f.wantStatus(working)
	})
	t.Run("merged during the resume", func(t *testing.T) {
		f := stoppedSession(t)
		f.host.onStop = func() { merge(f) }
		refused(t, f, ResumeOptions{}, "resume it with a prompt")
	})
	t.Run("agent takes no prompt", func(t *testing.T) {
		f := stoppedSession(t)
		merge(f)
		f.d.Drivers[claude.Name] = unpromptedDriver{f.claude}
		refused(t, f, ResumeOptions{Prompt: "go on"}, "dispatch its ticket again")
	})
}

// testStartUpCheckThenResume: a pane lost in a restart shows Stopped, and
// the check that runs after its resume leaves the new agent alone.
func testStartUpCheckThenResume(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	panes := &fakePanes{exits: map[string]*PaneExit{f.id: {Lost: true}}}
	p := f.poller(newTracker())
	p.Panes = panes
	if err := p.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(stopped)
	f.resume(ResumeOptions{Prompt: "go on"})
	panes.exits = nil
	if err := p.reconcile(context.Background()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
}

// testStartUpCheckWaitsForAResume: the check doesn't read the pane between a
// resume's record and its start.
func testStartUpCheckWaitsForAResume(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.crash()
	panes := &fakePanes{}
	p := f.poller(newTracker())
	p.Panes = panes
	checked := make(chan error, 1)
	f.host.onStop = func() {
		go func() { checked <- p.reconcile(ctx) }()
		time.Sleep(50 * time.Millisecond)
		panes.mu.Lock()
		defer panes.mu.Unlock()
		if len(panes.asked) != 0 {
			t.Error("the check read the pane during the resume")
		}
	}
	f.resume(ResumeOptions{Prompt: "go on"})
	if err := <-checked; err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
}

// testAPromptTypedAfterAResumeTakesAMark: the agent died before it took
// Focus's prompt, so the first turn after a resume without one is the
// developer's own.
func testAPromptTypedAfterAResumeTakesAMark(t *testing.T) {
	f := newResumeFixture(t, claude.Name)
	f.firstTurn()
	f.agent(stop("Which?"))
	f.prompt()
	f.crash()
	before := f.resume(ResumeOptions{}).PromptMark.At
	f.agent(turnStarted("typed while attached"))
	if got := f.session().PromptMark.At; !got.After(before) {
		t.Errorf("mark %v, want one after %v", got, before)
	}
	if st, _ := ParseStatus(f.session().State, f.session().Reason); st != (rules.Status{State: rules.Working}) {
		t.Errorf("status %v, want Working", st)
	}
}
