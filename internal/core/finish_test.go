package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

func openPR(head string) *codehost.PullRequest {
	return &codehost.PullRequest{Number: 12, URL: "https://github.com/acme/demo/pull/12", State: codehost.Open,
		HeadSHA: head, HeadBranch: "pr-#7", Checks: []codehost.Check{{Name: "test", State: "COMPLETED", Conclusion: "SUCCESS"}}}
}

func TestPRSignalWithAPROpenedAfterTheMark(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt() // nothing pushed at the first prompt
	f.agent(turnStarted("go"))
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	res := f.agent(stop("Opened the PR."))
	if len(res.Problems) > 0 {
		t.Errorf("problems: %v", res.Problems)
	}
	f.wantStatus(ready)

	s := f.session()
	if s.PRNumber != 12 || s.PRURL != "https://github.com/acme/demo/pull/12" {
		t.Errorf("session PR %d %q, want #12 and its URL", s.PRNumber, s.PRURL)
	}
	pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil {
		t.Fatal(err)
	}
	if pr.Number != 12 || pr.State != "OPEN" || pr.HeadSHA != "c1" || pr.Merged || pr.Error != "" ||
		!strings.Contains(string(pr.Checks), `"SUCCESS"`) {
		t.Errorf("cached PR %+v", pr)
	}

	// The signal counts until the next prompt: the agent ending after the
	// turn asks the host no more.
	calls := f.host.Calls()
	f.agent(sessionEnd())
	f.wantStatus(ready)
	if f.host.Calls() != calls {
		t.Errorf("the host was asked again after the signal was given")
	}
}

// FR-041 and US2.5: a follow-up the developer types while attached reaches
// Focus only as the agent's UserPromptSubmit, with no prompt from Focus.
// focus hook takes a new prompt mark for it, so the open PR counts only once
// new commits reach it (finding F1 on #69).
func TestPRSignalAfterAFollowUpTypedWhileAttached(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	first := f.prompt().PromptMark
	f.agent(turnStarted("go"))
	if got := f.session().PromptMark; !got.At.Equal(first.At) {
		t.Fatalf("the turn Focus's prompt started moved the mark: %+v, want %+v", got, first)
	}
	f.heads.set("c1", "c1") // the agent pushed and opened the PR
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	f.agent(stop("Opened the PR."))
	f.wantStatus(ready)

	// The developer attaches and types a follow-up.
	f.agent(turnStarted("also rename Foo to Bar"))
	typed := f.session().PromptMark
	if !typed.At.After(first.At) || typed.PushedHead != "c1" || typed.LocalHead != "c1" {
		t.Errorf("mark after a typed prompt %+v, want a later one at c1", typed)
	}
	f.wantStatus(working)

	// The agent commits, doesn't push, and asks.
	f.heads.set("c2", "c1")
	calls := f.host.Calls()
	f.agent(stop("Should I push this?"))
	if w := f.wantStatus(question); w.Question != "Should I push this?" {
		t.Errorf("question %q", w.Question)
	}
	if f.host.Calls() != calls+1 {
		t.Errorf("host asked %d times for the typed follow-up's turn, want once", f.host.Calls()-calls)
	}

	// The developer types the answer; the push reaches the PR.
	f.agent(turnStarted("yes"))
	f.heads.set("c2", "c2")
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c2"), nil }
	f.agent(stop("Pushed."))
	f.wantStatus(ready)
}

// Claude Code starts a turn by itself when a background task, such as a wait
// for CI, finishes. Nobody asked for anything new, so a PR opened before it
// still counts, and a session that wasn't ready is still checked against the
// developer's own prompt.
func TestPRSignalAfterABackgroundTask(t *testing.T) {
	note := turnStarted("<task-notification>done</task-notification>")
	note.Kind = rules.KindTurnContinued
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("The tests run in the background."))
	f.wantStatus(question)
	mark := f.session().PromptMark

	f.agent(note)
	f.wantStatus(working)
	f.heads.set("c1", "c1")
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	f.agent(stop("Opened the PR. I'm waiting for CI."))
	f.wantStatus(ready)

	f.agent(note)
	f.wantStatus(working)
	f.agent(tool("Bash"))
	f.agent(stop("CI is green."))
	f.wantStatus(ready)
	if got := f.session().PromptMark; got != mark {
		t.Errorf("mark %+v, want the prompt's own %+v", got, mark)
	}

	// A prompt from the developer still asks for new commits.
	f.agent(turnStarted("also rename Foo"))
	f.agent(stop("To what?"))
	f.wantStatus(question)
}

// The agent pushed and opened its PR in a turn that was cut short. The prompt
// that takes it up again doesn't ask for new commits, whether the developer
// types it or sends it from the panel.
func TestPRSignalAfterATurnCutShort(t *testing.T) {
	idle := agent.Event{Hook: "Notification", Kind: rules.KindIdlePrompt, Message: "Claude is waiting for your input"}
	typed := func(f *fixture) { f.agent(turnStarted("continue")) }
	for name, tt := range map[string]struct {
		cut  []agent.Event
		then func(f *fixture)
	}{
		"interrupted, no event": {nil, typed},
		"interrupted, idle":     {[]agent.Event{idle}, typed},
		"Codex's Interrupt":     {[]agent.Event{{Hook: "Interrupt", Kind: rules.KindTurnEnded}}, typed},
		"a usage limit":         {[]agent.Event{limit(rules.UsageLimit, "limit reached")}, typed},
		"twice":                 {nil, func(f *fixture) { typed(f); typed(f) }},
		"from the panel":        {[]agent.Event{idle}, func(f *fixture) { f.prompt(); typed(f) }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.prompt()
			f.agent(turnStarted("go"))
			f.agent(tool("Bash"))
			f.heads.set("c1", "c1")
			for _, e := range tt.cut {
				f.agent(e)
			}
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
			tt.then(f)
			f.agent(stop("The PR is open."))
			f.wantStatus(ready)

			// The next request is a new one.
			f.agent(turnStarted("also rename Foo"))
			f.agent(stop("To what?"))
			f.wantStatus(question)
		})
	}
}

// Codex's Interrupt checks for the finish signal. With the pull request already
// open the session is ready, so the next prompt is a follow-up like any other.
func TestPRSignalGivenByTheInterrupt(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.heads.set("c1", "c1")
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	f.agent(agent.Event{Hook: "Interrupt", Kind: rules.KindTurnEnded})
	f.wantStatus(ready)
	f.agent(turnStarted("also rename Foo"))
	f.agent(stop("To what?"))
	f.wantStatus(question)
}

// A turn the agent started by itself can be cut short too. Before the finish
// signal it was still on the prompt's work; after it, that work was finished,
// and a new request needs new commits.
func TestPRSignalAfterABackgroundTurnCutShort(t *testing.T) {
	note := turnStarted("<task-notification>done</task-notification>")
	note.Kind = rules.KindTurnContinued
	idle := agent.Event{Hook: "Notification", Kind: rules.KindIdlePrompt, Message: "Claude is waiting for your input"}
	for name, tt := range map[string]struct {
		cut  agent.Event
		then func(f *fixture)
	}{
		"typed":         {idle, func(f *fixture) { f.agent(turnStarted("continue")) }},
		"panel":         {idle, func(f *fixture) { f.prompt(); f.agent(turnStarted("continue")) }},
		"a usage limit": {limit(rules.UsageLimit, "limit reached"), func(f *fixture) { f.agent(turnStarted("continue")) }},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.prompt()
			f.agent(turnStarted("go"))
			f.agent(stop("The tests run in the background."))
			f.agent(note)
			f.heads.set("c1", "c1")
			f.agent(tt.cut)
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
			tt.then(f)
			f.agent(stop("The PR is open."))
			f.wantStatus(ready)

			f.agent(note)
			f.agent(tt.cut)
			tt.then(f)
			f.agent(stop("Which name?"))
			f.wantStatus(question)
		})
	}
}

// Claude Code's idle notification, a minute after a turn, doesn't replace what
// the agent said. After an interrupt there is only the notification.
func TestIdleNotificationKeepsTheQuestion(t *testing.T) {
	idle := agent.Event{Hook: "Notification", Kind: rules.KindIdlePrompt, Message: "Claude is waiting for your input"}
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Which database?"))
	f.agent(idle)
	if w := f.wantStatus(question); w.Question != "Which database?" {
		t.Errorf("question %q, want the agent's own", w.Question)
	}
	f.agent(turnStarted("SQLite"))
	f.agent(idle)
	if w := f.wantStatus(question); w.Question != idle.Message {
		t.Errorf("question after an interrupt %q, want %q", w.Question, idle.Message)
	}
}

func TestTypedPromptMark(t *testing.T) {
	t.Run("a turn Focus's prompt started keeps its mark", func(t *testing.T) {
		f := newFixture(t, config.FinishPR)
		f.prompt()
		f.agent(turnStarted("go"))
		f.agent(stop("Which one?"))
		f.heads.set("c1", "c1")
		mark := f.prompt().PromptMark // a reply from the panel
		f.agent(turnStarted("the first"))
		if got := f.session().PromptMark; !got.At.Equal(mark.At) || got.PushedHead != mark.PushedHead {
			t.Errorf("mark %+v, want Focus's %+v", got, mark)
		}
	})
	t.Run("heads that can't be read keep the old mark", func(t *testing.T) {
		f := newFixture(t, config.FinishPR)
		mark := f.prompt().PromptMark
		f.agent(turnStarted("go"))
		f.agent(stop("Which one?"))
		f.heads.err = errors.New("not a git repository")
		res := f.agent(turnStarted("the first"))
		if len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "not a git repository") {
			t.Errorf("problems %v, want the failed read", res.Problems)
		}
		if got := f.session().PromptMark; !got.At.Equal(mark.At) {
			t.Errorf("mark %+v, want the old %+v", got, mark)
		}
		f.wantStatus(working)
	})
	t.Run("no heads reader takes no mark", func(t *testing.T) {
		f := newFixture(t, config.FinishPR)
		f.hook.Heads = nil
		mark := f.prompt().PromptMark
		f.agent(turnStarted("go"))
		f.agent(turnStarted("and this"))
		if got := f.session().PromptMark; !got.At.Equal(mark.At) {
			t.Errorf("mark %+v, want the old %+v", got, mark)
		}
	})
	t.Run("a session with no worktree marks no heads", func(t *testing.T) {
		f := newFixture(t, config.FinishPR)
		if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error { s.WorktreePath = ""; return nil }); err != nil {
			t.Fatal(err)
		}
		f.heads.set("c1", "c1")
		mark := f.prompt().PromptMark
		f.agent(turnStarted("go"))
		f.agent(turnStarted("and this"))
		got := f.session().PromptMark
		if !got.At.After(mark.At) || got.PushedHead != "" || got.LocalHead != "" {
			t.Errorf("mark %+v, want a later one with no heads", got)
		}
	})
}

func TestPRSignalAfterAFollowUpNeedsNewCommits(t *testing.T) {
	// US2.5: after a follow-up, the open PR counts only once new commits
	// reach it.
	f := newFixture(t, config.FinishPR)
	f.heads.set("c1", "c1")
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	f.prompt()
	f.agent(turnStarted("add tests"))
	f.agent(stop("Should the tests cover the CLI too?"))
	if w := f.wantStatus(question); w.Question != "Should the tests cover the CLI too?" {
		t.Errorf("question %q", w.Question)
	}

	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c2"), nil }
	f.agent(turnStarted("yes"))
	f.agent(stop("Pushed the tests."))
	f.wantStatus(ready)
}

func TestPRSignalIgnoresAClosedPR(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	pr := openPR("c1")
	pr.State = codehost.Closed
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return pr, nil }
	f.agent(stop("Closed it."))
	f.wantStatus(question)
}

func TestPRSignalTimeoutLeavesBlockedUnclear(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	// gh never answers: the signal's own limit stops the wait.
	f.host.pr = func(ctx context.Context) (*codehost.PullRequest, error) {
		<-ctx.Done()
		return nil, fmt.Errorf("gh pr list: %w: %w", codehost.ErrTimeout, ctx.Err())
	}
	start := time.Now()
	res := f.agent(stop("Opened the PR."))
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("the hook took %v; the pr check's limit is 100ms here", took)
	}
	if len(res.Problems) != 1 || !strings.Contains(res.Problems[0], "timed out") {
		t.Errorf("problems %v, want the timeout", res.Problems)
	}
	if w := f.wantStatus(unclear); w.Hint != HintPRCheckFailed {
		t.Errorf("hint %q, want %q", w.Hint, HintPRCheckFailed)
	}
	pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil || !strings.Contains(pr.Error, "timed out") || pr.FailedAt.IsZero() {
		t.Errorf("cached PR %+v, %v; want the failure recorded", pr, err)
	}

	// A recompute alone, such as the TUI's mid-turn tick, keeps it.
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(unclear)

	// The TUI's next poll finds the PR and stores it: Ready for review.
	if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/demo", Branch: "pr-#7", Number: 12,
		State: "OPEN", HeadSHA: "c1", FetchedAt: f.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(ready)
}

func TestPRSignalTimeoutThenAPollWithNoPR(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, codehost.ErrTimeout }
	f.agent(stop("Which one?"))
	f.wantStatus(unclear)

	// The poll gets an answer, but the PR on file is an old closed one: the
	// question stands.
	if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/demo", Branch: "pr-#7", Number: 3,
		State: "CLOSED", HeadSHA: "c0", FetchedAt: f.clock.Now()}); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(question)
}

func TestPRSignalFailureClearsWithTheNextTurn(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, errors.New("gh: network down") }
	f.agent(stop("Which one?"))
	f.wantStatus(unclear)
	f.agent(turnStarted("the second"))
	f.wantStatus(working)
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, nil }
	f.agent(stop("Anything else?"))
	f.wantStatus(question)
}

// Finding F1 on #83: a pr check still asking the code host when a new
// prompt goes in found the signal for the old mark only. The follow-up's
// turn must not end Ready for review on it without a new push (US2.5).
func TestPRCheckDuringANewPromptCountsOnlyForTheOldMark(t *testing.T) {
	for _, tc := range []struct {
		name string
		// answer is what the slow check finds.
		answer func() (*codehost.PullRequest, error)
		// during sends the new prompt while the check waits on the host.
		during func(f *fixture)
	}{
		{"a reply from Focus", func() (*codehost.PullRequest, error) { return openPR("c1"), nil }, func(f *fixture) {
			f.prompt()
			f.agent(turnStarted("yes, and rename Foo"))
		}},
		{"a prompt typed while attached", func() (*codehost.PullRequest, error) { return openPR("c1"), nil }, func(f *fixture) {
			f.agent(turnStarted("also rename Foo"))
		}},
		{"a check that fails", func() (*codehost.PullRequest, error) { return nil, errors.New("gh: network down") }, func(f *fixture) {
			f.prompt()
			f.agent(turnStarted("yes, and rename Foo"))
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.hook.Signals[config.FinishPR].(*PRSignal).Timeout = 10 * time.Second
			f.prompt()
			f.agent(turnStarted("go"))
			f.heads.set("c1", "c1") // the agent pushed and opened the PR

			entered, release := make(chan struct{}), make(chan struct{})
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) {
				close(entered)
				<-release
				return tc.answer()
			}
			stopped := make(chan error, 1)
			go func() {
				_, err := f.hook.Agent(ctx, f.id, stop("Opened the PR. Anything else?"))
				stopped <- err
			}()
			<-entered
			tc.during(f)
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
			close(release)
			if err := <-stopped; err != nil {
				t.Fatalf("Stop: %v", err)
			}
			f.wantStatus(working)

			// The follow-up's turn ends with a question and no new push.
			calls := f.host.Calls()
			f.agent(stop("Should I push the rename?"))
			if w := f.wantStatus(question); w.Question != "Should I push the rename?" {
				t.Errorf("question %q", w.Question)
			}
			if f.host.Calls() != calls+1 {
				t.Errorf("host asked %d times for the follow-up's turn, want once", f.host.Calls()-calls)
			}
		})
	}
}

// A finish check names the mark it compared against, and counts for no
// other, whatever its time (finding F1 on #83). One recorded before checks
// named their mark counts as it did.
func TestFinishCheckCountsOnlyForItsMark(t *testing.T) {
	for _, tc := range []struct {
		name string
		mark func(old, now time.Time) *time.Time
		want rules.Status
	}{
		{"an older mark", func(old, _ time.Time) *time.Time { return &old }, question},
		{"the mark now", func(_, now time.Time) *time.Time { return &now }, ready},
		{"no mark", func(time.Time, time.Time) *time.Time { return nil }, ready},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.hook.Signals = map[config.Finish]FinishSignal{config.FinishPR: &countingSignal{}}
			old := f.prompt().PromptMark.At
			now := f.prompt().PromptMark.At
			f.agent(turnStarted("go"))
			d := Details{Finish: "pr", Mark: tc.mark(old, now)}
			if _, err := f.st.AppendEvent(ctx, FocusEvent(f.id, rules.KindFinishSignal, d, f.clock.Now())); err != nil {
				t.Fatal(err)
			}
			f.agent(stop("Which one?"))
			f.wantStatus(tc.want)
		})
	}
}

func TestFinishCheckRecordsItsMarkAndStart(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	mark := f.prompt().PromptMark.At
	f.agent(turnStarted("go"))
	var asked time.Time
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) {
		asked = f.clock.Now()
		return openPR("c1"), nil
	}
	f.agent(stop("Opened the PR."))
	f.wantStatus(ready)
	stored, err := f.st.EventsSince(ctx, f.id, mark)
	if err != nil {
		t.Fatal(err)
	}
	var e *decoded
	for _, d := range decode(stored) {
		if d.Kind == KindName(rules.KindFinishSignal) {
			e = &d
		}
	}
	if e == nil {
		t.Fatalf("no finish-signal event in %v", stored)
	}
	if e.Details.Mark == nil || !e.Details.Mark.Equal(mark) {
		t.Errorf("event's mark %v, want %v", e.Details.Mark, mark)
	}
	if !e.Time.Before(asked) {
		t.Errorf("event at %v, want the check's start, before the host was asked at %v", e.Time, asked)
	}
}

func TestPRSignalBadRepo(t *testing.T) {
	st := newStore(t)
	s := session("s", config.FinishPR)
	s.Repo = "not-a-repo"
	p := &PRSignal{Host: &fakeHost{}, Store: st}
	if _, err := p.Given(ctx, s); err == nil {
		t.Error("no error for a repo that is not owner/name")
	}
}

func TestPushSignal(t *testing.T) {
	f := newFixture(t, config.FinishPush)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(tool("Bash")) // the agent commits
	f.agent(stop("Committed, not pushed. Push?"))
	f.wantStatus(question)

	f.agent(turnStarted("yes"))
	f.heads.set("c1", "c1") // git push moved the tracking ref
	f.agent(stop("Pushed."))
	f.wantStatus(ready)

	// US2.5: a follow-up from Focus marks the pushed head again, so the
	// same push no longer counts.
	f.prompt()
	f.wantStatus(working)
	f.agent(turnStarted("add tests"))
	f.wantStatus(working)
	f.agent(stop("Should the tests cover the CLI too?"))
	if w := f.wantStatus(question); w.Question != "Should the tests cover the CLI too?" {
		t.Errorf("question %q", w.Question)
	}
	f.agent(turnStarted("yes"))
	f.heads.set("c2", "c2") // the agent pushes in the turn
	f.agent(stop("Pushed the tests."))
	f.wantStatus(ready)
}

func TestPushSignalCannotRead(t *testing.T) {
	f := newFixture(t, config.FinishPush)
	f.prompt()
	f.heads.err = errors.New("not a git repository")
	res := f.agent(stop("Pushed."))
	if len(res.Problems) != 1 {
		t.Errorf("problems %v, want the failed read", res.Problems)
	}
	if w := f.wantStatus(unclear); !strings.Contains(w.Hint, "push finish signal") || !strings.Contains(w.Hint, "not a git repository") {
		t.Errorf("hint %q", w.Hint)
	}
}

func TestDoneSignal(t *testing.T) {
	f := newFixture(t, config.FinishDone)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Should I also update the docs?"))
	f.wantStatus(question)

	f.agent(turnStarted("yes"))
	if _, err := f.hook.Done(ctx, f.id); err != nil {
		t.Fatal(err)
	}
	f.agent(stop("Done."))
	f.wantStatus(ready)

	// focus done before a prompt typed while attached doesn't count for it.
	f.agent(turnStarted("and the changelog?"))
	f.agent(stop("Which section?"))
	f.wantStatus(question)

	// focus done before the follow-up's mark doesn't count for it.
	f.prompt()
	f.agent(turnStarted("one more thing"))
	f.agent(stop("Which file?"))
	f.wantStatus(question)
}

func TestFinishIsCheckedOncePerIdleSpell(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	sig := &countingSignal{}
	f.hook.Signals = map[config.Finish]FinishSignal{config.FinishPR: sig}
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Which one?"))
	f.agent(sessionEnd())
	if _, err := f.hook.PaneDied(ctx, f.id, "0", ""); err != nil {
		t.Fatal(err)
	}
	if n := sig.Calls(); n != 1 {
		t.Errorf("checked %d times for one Stop, SessionEnd and pane-died; want once", n)
	}
	f.wantStatus(stopped)
}

func TestFinishIsCheckedAgainAfterActivity(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	sig := &countingSignal{}
	f.hook.Signals = map[config.Finish]FinishSignal{config.FinishPR: sig}
	f.prompt()
	f.agent(stop("Which one?"))
	f.agent(turnStarted("the first"))
	f.agent(stop("Anything else?"))
	if n := sig.Calls(); n != 2 {
		t.Errorf("checked %d times for two turns; want twice", n)
	}
	sig.given = true
	f.agent(turnStarted("no"))
	f.agent(stop("Bye."))
	f.wantStatus(ready)
	f.agent(sessionEnd())
	if n := sig.Calls(); n != 3 {
		t.Errorf("checked %d times; once given, the signal needs no more checks in the idle spell", n)
	}
	// A new prompt, even one typed while attached, needs the signal again.
	f.agent(turnStarted("wait"))
	f.agent(stop("Yes?"))
	if n := sig.Calls(); n != 4 {
		t.Errorf("checked %d times; a new turn needs a new check", n)
	}
	f.wantStatus(ready)
}

func TestFinishIsNotCheckedForAStoppedOrCrashedSession(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	sig := &countingSignal{given: true}
	f.hook.Signals = map[config.Finish]FinishSignal{config.FinishPR: sig}
	f.prompt()
	if _, err := f.hook.PaneDied(ctx, f.id, "1", ""); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(failed)
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error { s.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	f.agent(stop("Bye."))
	if n := sig.Calls(); n != 0 {
		t.Errorf("checked %d times; want none after a crash or a stop", n)
	}
	f.wantStatus(stopped)
}

func TestPrompted(t *testing.T) {
	f := newFixture(t, config.FinishPush)
	f.heads.set("local1", "pushed1")
	s := f.prompt()
	if s.PromptMark.PushedHead != "pushed1" || s.PromptMark.LocalHead != "local1" || s.PromptMark.At.IsZero() {
		t.Errorf("mark %+v", s.PromptMark)
	}
	if got, _ := ParseStatus(s.State, s.Reason); got != working {
		t.Errorf("status after a prompt %v, want Working", got)
	}

	// A remote that can't be reached: the heads last fetched still mark it.
	f.heads.err = fmt.Errorf("%w: timeout", workspace.ErrStale)
	if s := f.prompt(); s.PromptMark.PushedHead != "pushed1" {
		t.Errorf("stale mark %+v", s.PromptMark)
	}

	// Any other failure records nothing.
	f.heads.err = errors.New("not a git repository")
	before, _ := f.st.Changes(ctx)
	if _, err := Prompted(ctx, f.st, f.hook.Drivers, f.heads, f.id, f.clock.Now()); err == nil {
		t.Error("no error when the heads can't be read")
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Error("a failed prompt mark wrote to the store")
	}
}

func TestPromptedClearsTheLastTurn(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(limit(rules.LoginExpired, "API Error: OAuth token has expired"))
	f.wantStatus(limitOrIn)
	f.prompt()
	f.wantStatus(working)
}
