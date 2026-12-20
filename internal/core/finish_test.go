package core

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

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

	// The signal counts once: a later turn's end asks the host no more.
	calls := f.host.Calls()
	f.agent(turnStarted("tidy up"))
	f.agent(stop("Tidied."))
	f.wantStatus(ready)
	if f.host.Calls() != calls {
		t.Errorf("the host was asked again after the signal was given")
	}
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
	f.heads.set("c2", "c2")
	f.agent(turnStarted("yes"))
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
	f.agent(turnStarted("wait"))
	f.agent(stop("Yes?"))
	if n := sig.Calls(); n != 3 {
		t.Errorf("checked %d times; once given, the signal needs no more checks", n)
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
