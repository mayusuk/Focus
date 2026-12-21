package core

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/host"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// pasted is one SessionHost.Paste call.
type pasted struct {
	target host.Target
	text   string
}

// steerHost is a session host that records pastes and stops, and fails
// them when told.
type steerHost struct {
	host.SessionHost
	mu       sync.Mutex
	pastes   []pasted
	stops    []host.Target
	pasteErr error
	stopErr  error
}

func (h *steerHost) Where() string { return config.Host }

func (h *steerHost) Paste(t host.Target, text string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pasteErr != nil {
		return h.pasteErr
	}
	h.pastes = append(h.pastes, pasted{t, text})
	return nil
}

func (h *steerHost) Stop(t host.Target) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.stops = append(h.stops, t)
	return h.stopErr
}

// headsOnly is Workspaces with only Heads, for the prompt mark; any other
// call panics, so a test sees a command touch a worktree.
type headsOnly struct {
	workspace.Workspaces
	heads *fakeHeads
}

func (w headsOnly) Heads(wt workspace.Worktree) (string, string, error) { return w.heads.Heads(wt) }

// checksHost is a code host whose pull request and logs are set by the test.
// It also stands in for the pr finish signal.
type checksHost struct {
	codehost.CodeHost
	mu   sync.Mutex
	pr   *codehost.PullRequest
	err  error
	logs map[string]string
	// logErr is what FailedCheckLog returns as its error.
	logErr error
	asked  []string // the checks whose logs were read
}

func (h *checksHost) PRForBranch(context.Context, config.GitHubRepo, string) (*codehost.PullRequest, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.pr == nil {
		return nil, h.err
	}
	pr := *h.pr
	return &pr, h.err
}

func (h *checksHost) FailedCheckLog(_ context.Context, _ codehost.PullRequest, check string) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.asked = append(h.asked, check)
	if h.logErr != nil {
		return "", h.logErr
	}
	return h.logs[check], nil
}

func (h *checksHost) setPR(pr *codehost.PullRequest) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.pr = pr
}

// steerFixture is a fixture whose session runs on this Mac, with a
// Dispatcher for the steering commands.
type steerFixture struct {
	*fixture
	host  *steerHost
	codes *checksHost
	d     *Dispatcher
}

func newSteerFixture(t *testing.T) *steerFixture {
	t.Helper()
	f := &steerFixture{fixture: newFixture(t, config.FinishPR), host: &steerHost{}, codes: &checksHost{}}
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		s.Host = config.Host
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.hook.Signals[config.FinishPR] = &PRSignal{Host: f.codes, Store: f.st, Now: f.clock.Now}
	f.d = &Dispatcher{
		Store:      f.st,
		Drivers:    f.hook.Drivers,
		Workspaces: headsOnly{heads: f.heads},
		Host:       f.host,
		CodeHost:   f.codes,
		Now:        f.clock.Now,
	}
	return f
}

// blocked leaves the session Blocked: question after its first turn.
func (f *steerFixture) blocked() store.Session {
	f.t.Helper()
	f.prompt()
	f.agent(turnStarted("Work on acme/demo#7"))
	f.agent(stop("Which database should I use?"))
	f.wantStatus(question)
	return f.session()
}

// pastes are the texts pasted so far.
func (f *steerFixture) pastes() []pasted {
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	return append([]pasted(nil), f.host.pastes...)
}

// lastEvent is the session's latest event, decoded.
func (f *steerFixture) lastEvent() decoded {
	f.t.Helper()
	evs, err := f.st.EventsSince(ctx, f.id, time.Time{})
	if err != nil {
		f.t.Fatal(err)
	}
	if len(evs) == 0 {
		f.t.Fatal("no events")
	}
	return decode(evs)[len(evs)-1]
}

func openPRWithChecks(head string, checks ...codehost.Check) *codehost.PullRequest {
	return &codehost.PullRequest{Repo: config.GitHubRepo{Owner: "acme", Name: "demo"}, Number: 24,
		URL: "https://github.com/acme/demo/pull/24", State: codehost.Open, HeadSHA: head, HeadBranch: "pr-#7",
		Checks: checks, FetchedAt: t0}
}

func TestReplyToABlockedSession(t *testing.T) {
	f := newSteerFixture(t)
	before := f.blocked()

	s, err := f.d.Reply(ctx, f.id, "Use SQLite, in WAL mode.")
	if err != nil {
		t.Fatalf("Reply: %v", err)
	}
	if st, _ := ParseStatus(s.State, s.Reason); st != working {
		t.Errorf("Reply returned %q %q, want Working", s.State, s.Reason)
	}
	f.wantStatus(working)
	if !s.PromptMark.At.After(before.PromptMark.At) {
		t.Errorf("mark %v, want one after %v", s.PromptMark.At, before.PromptMark.At)
	}
	if got := f.pastes(); len(got) != 1 || got[0] != (pasted{"fs-1", "Use SQLite, in WAL mode."}) {
		t.Errorf("pasted %+v, want the reply into fs-1", got)
	}
	if e := f.lastEvent(); e.Kind != "prompt" || e.Source != store.SourceFocus || e.Details.Message != "Use SQLite, in WAL mode." {
		t.Errorf("last event %s %s %q, want Focus's prompt with the reply", e.Source, e.Kind, e.Details.Message)
	}

	// The agent takes the reply and works on.
	f.agent(turnStarted("Use SQLite, in WAL mode."))
	f.clock.Advance(time.Minute)
	f.agent(tool("Bash"))
	f.wantStatus(working)
}

func TestReplyToALimitOrUnclearSession(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.agent(turnStarted("Work"))
	f.agent(limit(rules.UsageLimit, "rate limited"))
	f.wantStatus(limitOrIn)
	if _, err := f.d.Reply(ctx, f.id, "continue"); err != nil {
		t.Fatalf("Reply to Blocked: limit or login: %v", err)
	}
	f.wantStatus(working)

	// No hooks heard from: Blocked: unclear once the window closes.
	f.clock.Advance(time.Minute)
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(unclear)
	if _, err := f.d.Reply(ctx, f.id, "are you there?"); err != nil {
		t.Fatalf("Reply to Blocked: unclear: %v", err)
	}
	f.wantStatus(working)
	if n := len(f.pastes()); n != 2 {
		t.Errorf("%d pastes, want 2", n)
	}
}

func TestFollowUpNeedsTheFinishSignalAgain(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.agent(turnStarted("Work on acme/demo#7"))
	f.heads.set("abc", "abc")
	f.codes.setPR(openPRWithChecks("abc"))
	f.agent(stop("Opened #24."))
	f.wantStatus(ready)

	s, err := f.d.FollowUp(ctx, f.id, "Add tests for the store.")
	if err != nil {
		t.Fatalf("FollowUp: %v", err)
	}
	if st, _ := ParseStatus(s.State, s.Reason); st != working {
		t.Errorf("FollowUp returned %q %q, want Working", s.State, s.Reason)
	}
	if s.PromptMark.PushedHead != "abc" {
		t.Errorf("mark's pushed head %q, want abc", s.PromptMark.PushedHead)
	}
	if got := f.pastes(); len(got) != 1 || got[0].text != "Add tests for the store." {
		t.Errorf("pasted %+v", got)
	}

	// The PR is still open at abc: no new push, so no finish signal, and a
	// recompute from the cached PR doesn't bring it back either.
	f.agent(turnStarted("Add tests for the store."))
	f.agent(stop("Which test framework?"))
	f.wantStatus(question)
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(question)

	// New commits pushed to the PR give the signal again.
	f.agent(turnStarted("Use the standard library."))
	f.heads.set("def", "def")
	f.codes.setPR(openPRWithChecks("def"))
	f.agent(stop("Pushed the tests."))
	f.wantStatus(ready)
}

func TestStop(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.agent(turnStarted("Work"))
	f.wantStatus(working)

	s, err := f.d.Stop(ctx, f.id)
	if err != nil {
		t.Fatalf("Stop: %v", err)
	}
	if !s.Stopped || s.State != "stopped" {
		t.Errorf("Stop returned stopped=%v state %q, want the flag and Stopped", s.Stopped, s.State)
	}
	f.wantStatus(stopped)
	if len(f.host.stops) != 1 || f.host.stops[0] != "fs-1" {
		t.Errorf("host stops %v, want fs-1", f.host.stops)
	}
	if e := f.lastEvent(); e.Kind != "stop" || e.Source != store.SourceFocus {
		t.Errorf("last event %s %s, want Focus's stop", e.Source, e.Kind)
	}
	if got := f.session(); got.WorktreePath != "/wt/demo/pr-7" || got.Branch != "pr-#7" {
		t.Errorf("worktree %q on %q after a stop, want them kept", got.WorktreePath, got.Branch)
	}

	// Rule 1 wins over whatever the dying agent reports.
	f.agent(sessionEnd())
	if _, err := f.hook.PaneDied(ctx, f.id, "", "hup"); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(stopped)
}

func TestStopReleasesHeldRequests(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	f.wantStatus(perm)
	if _, err := f.d.Stop(ctx, f.id); err != nil {
		t.Fatalf("Stop: %v", err)
	}
	f.wantStatus(stopped)
	if got := f.status("req-1"); got != store.RequestReleased {
		t.Errorf("request is %q after a stop, want released", got)
	}
	if _, err := f.d.Approve(ctx, "req-1"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("Approve after a stop: %v, want ErrNotWaiting", err)
	}
}

func TestStopASessionThatAlreadyExited(t *testing.T) {
	for _, c := range []struct {
		name   string
		exit   func(f *steerFixture)
		before rules.Status
	}{
		{"cleanly", func(f *steerFixture) { f.agent(sessionEnd()) }, stopped},
		{"crashed", func(f *steerFixture) {
			if _, err := f.hook.PaneDied(ctx, f.id, "1", ""); err != nil {
				f.t.Fatal(err)
			}
		}, failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newSteerFixture(t)
			f.prompt()
			f.agent(turnStarted("Work"))
			c.exit(f)
			f.wantStatus(c.before)
			s, err := f.d.Stop(ctx, f.id)
			if err != nil {
				t.Fatalf("Stop: %v", err)
			}
			if !s.Stopped {
				t.Error("the stopped flag is not set")
			}
			f.wantStatus(stopped)
		})
	}
}

func TestStopKeepsTheFlagWhenTheHostFails(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.host.stopErr = errors.New("tmux: server exited unexpectedly")
	_, err := f.d.Stop(ctx, f.id)
	if err == nil || !strings.Contains(err.Error(), "server exited unexpectedly") {
		t.Fatalf("Stop: %v, want the host's error", err)
	}
	if !f.session().Stopped {
		t.Error("the stopped flag is not set")
	}
	f.wantStatus(stopped)
}

func TestMarkDone(t *testing.T) {
	f := newSteerFixture(t)
	f.blocked()
	s, err := f.d.MarkDone(ctx, f.id)
	if err != nil {
		t.Fatalf("MarkDone: %v", err)
	}
	if !s.Done || s.State != "done" {
		t.Errorf("MarkDone returned done=%v state %q", s.Done, s.State)
	}
	f.wantStatus(done)
	if len(f.host.stops) != 0 || len(f.pastes()) != 0 {
		t.Errorf("MarkDone reached the agent: stops %v, pastes %v", f.host.stops, f.pastes())
	}
	// Rule 2: whatever the agent does next.
	f.agent(turnStarted("more"))
	f.agent(tool("Bash"))
	f.wantStatus(done)
}

func TestSendFailedCheck(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.agent(turnStarted("Work"))
	f.heads.set("abc", "abc")
	lint := codehost.Check{Name: "lint", Workflow: "CI", State: "COMPLETED", Conclusion: "FAILURE",
		URL: "https://github.com/acme/demo/actions/runs/1/job/2"}
	f.codes.setPR(openPRWithChecks("abc", lint,
		codehost.Check{Name: "test", Workflow: "CI", State: "COMPLETED", Conclusion: "SUCCESS"}))
	f.codes.logs = map[string]string{"lint": "CI / lint failed: https://github.com/acme/demo/actions/runs/1/job/2\nstore.go:12: unused variable x\n"}
	f.agent(stop("Opened #24."))
	f.wantStatus(ready)
	before := f.session()

	s, err := f.d.SendFailedCheck(ctx, f.id, "lint")
	if err != nil {
		t.Fatalf("SendFailedCheck: %v", err)
	}
	if st, _ := ParseStatus(s.State, s.Reason); st != working {
		t.Errorf("returned %q %q, want Working", s.State, s.Reason)
	}
	f.wantStatus(working)
	if !s.PromptMark.At.After(before.PromptMark.At) || s.PromptMark.PushedHead != "abc" {
		t.Errorf("mark %+v, want a new one at abc", s.PromptMark)
	}
	want := "The pull request check lint failed. Fix it and push again.\n\n" +
		"CI / lint failed: https://github.com/acme/demo/actions/runs/1/job/2\nstore.go:12: unused variable x"
	if got := f.pastes(); len(got) != 1 || got[0] != (pasted{"fs-1", want}) {
		t.Errorf("pasted %+v,\nwant %q", got, want)
	}
	if e := f.lastEvent(); e.Kind != "prompt" || e.Details.Message != want {
		t.Errorf("last event %s %q, want the prompt", e.Kind, e.Details.Message)
	}
	if got := f.session(); got.PRNumber != 24 || got.PRURL != "https://github.com/acme/demo/pull/24" {
		t.Errorf("session's PR %d %q", got.PRNumber, got.PRURL)
	}
	if pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7"); err != nil || pr.HeadSHA != "abc" {
		t.Errorf("cached PR %+v, %v", pr, err)
	}

	// The fix is pushed: the signal comes again.
	f.agent(turnStarted(want))
	f.heads.set("def", "def")
	f.codes.setPR(openPRWithChecks("def"))
	f.agent(stop("Fixed lint."))
	f.wantStatus(ready)
}

func TestSendFailedCheckRefusals(t *testing.T) {
	passing := codehost.Check{Name: "test", State: "COMPLETED", Conclusion: "SUCCESS"}
	pending := codehost.Check{Name: "build", State: "IN_PROGRESS"}
	cases := []struct {
		name  string
		pr    *codehost.PullRequest
		err   error
		check string
		want  error
	}{
		{"no such check", openPRWithChecks("abc", passing), nil, "lint", ErrNoFailedCheck},
		{"a check that passed", openPRWithChecks("abc", passing), nil, "test", ErrNoFailedCheck},
		{"a check still running", openPRWithChecks("abc", pending), nil, "build", ErrNoFailedCheck},
		{"no pull request", nil, nil, "lint", ErrNoPR},
		{"the code host fails", nil, codehost.ErrTimeout, "lint", codehost.ErrTimeout},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newSteerFixture(t)
			before := f.blocked()
			f.codes.setPR(c.pr)
			f.codes.err = c.err
			_, err := f.d.SendFailedCheck(ctx, f.id, c.check)
			if !errors.Is(err, c.want) {
				t.Fatalf("SendFailedCheck: %v, want %v", err, c.want)
			}
			if len(f.pastes()) != 0 || len(f.codes.asked) != 0 {
				t.Errorf("pasted %+v, read logs of %v", f.pastes(), f.codes.asked)
			}
			if got := f.session(); !got.PromptMark.At.Equal(before.PromptMark.At) {
				t.Errorf("mark moved to %v", got.PromptMark.At)
			}
			f.wantStatus(question)
		})
	}
}

// TestSendFailedCheckLogNotReady: a check that failed while its run still
// runs has no log yet. SendFailedCheck says so and sends nothing.
func TestSendFailedCheckLogNotReady(t *testing.T) {
	f := newSteerFixture(t)
	before := f.blocked()
	lint := codehost.Check{Name: "lint", Workflow: "CI", State: "COMPLETED", Conclusion: "FAILURE",
		URL: "https://github.com/acme/demo/actions/runs/1/job/2"}
	f.codes.setPR(openPRWithChecks("abc", lint))
	f.codes.logErr = fmt.Errorf("read the log: %w: its run is still in progress", codehost.ErrLogNotReady)
	_, err := f.d.SendFailedCheck(ctx, f.id, "lint")
	if !errors.Is(err, codehost.ErrLogNotReady) {
		t.Fatalf("SendFailedCheck: %v, want ErrLogNotReady", err)
	}
	if !slices.Equal(f.codes.asked, []string{"lint"}) {
		t.Errorf("read logs of %v, want lint's", f.codes.asked)
	}
	if len(f.pastes()) != 0 {
		t.Errorf("pasted %+v", f.pastes())
	}
	if got := f.session(); !got.PromptMark.At.Equal(before.PromptMark.At) {
		t.Errorf("mark moved to %v", got.PromptMark.At)
	}
	f.wantStatus(question)
}

func TestSendFailedCheckWithoutACodeHost(t *testing.T) {
	f := newSteerFixture(t)
	f.blocked()
	f.d.CodeHost = nil
	if _, err := f.d.SendFailedCheck(ctx, f.id, "lint"); err == nil {
		t.Fatal("SendFailedCheck without a code host succeeded")
	}
}

// TestPromptRefusals covers what Reply, FollowUp and SendFailedCheck all
// refuse by the session's state. Nothing is pasted and the mark stays.
func TestPromptRefusals(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *steerFixture)
		text  string
		want  error
		in    string // in the error's text
	}{
		{"empty text", func(f *steerFixture) { f.blocked() }, "", ErrEmptyText, "empty"},
		{"blank text", func(f *steerFixture) { f.blocked() }, " \n\t", ErrEmptyText, "empty"},
		{"a Failed session", func(f *steerFixture) {
			f.prompt()
			if _, err := f.hook.PaneDied(ctx, f.id, "1", ""); err != nil {
				f.t.Fatal(err)
			}
			f.wantStatus(failed)
		}, "try again", ErrResumeLater, "resume comes in a later version"},
		{"a session that ended cleanly", func(f *steerFixture) {
			f.prompt()
			f.agent(sessionEnd())
			f.wantStatus(stopped)
		}, "try again", ErrResumeLater, "resume comes in a later version"},
		{"a session stopped from Focus", func(f *steerFixture) {
			f.prompt()
			if _, err := f.d.Stop(ctx, f.id); err != nil {
				f.t.Fatal(err)
			}
		}, "try again", ErrResumeLater, "resume comes in a later version"},
		{"a Done session", func(f *steerFixture) {
			f.blocked()
			if _, err := f.d.MarkDone(ctx, f.id); err != nil {
				f.t.Fatal(err)
			}
		}, "more", ErrSessionDone, "done"},
		{"a permission prompt waiting", func(f *steerFixture) {
			f.prompt()
			f.hold(permission("Bash", "req-1"))
			f.wantStatus(perm)
		}, "y", ErrPermissionWaiting, "approve or deny"},
		// A new mark mid-turn would let this turn's finish count for the
		// new prompt (#104 F1).
		{"a Working session", func(f *steerFixture) {
			f.prompt()
			f.agent(tool("Bash"))
			f.wantStatus(working)
		}, "also this", ErrStillWorking, "still working"},
		{"a session just prompted", func(f *steerFixture) {
			f.prompt() // in the prompt window, before the agent's first event
			f.wantStatus(working)
		}, "second", ErrStillWorking, "still working"},
	}
	sends := map[string]func(d *Dispatcher, id, text string) error{
		"Reply": func(d *Dispatcher, id, text string) error {
			_, err := d.Reply(ctx, id, text)
			return err
		},
		"FollowUp": func(d *Dispatcher, id, text string) error {
			_, err := d.FollowUp(ctx, id, text)
			return err
		},
		"SendFailedCheck": func(d *Dispatcher, id, _ string) error {
			_, err := d.SendFailedCheck(ctx, id, "lint")
			return err
		},
	}
	for _, c := range cases {
		for name, send := range sends {
			if name == "SendFailedCheck" && c.want == ErrEmptyText {
				continue // it sends no text of the developer's
			}
			t.Run(name+"/"+c.name, func(t *testing.T) {
				f := newSteerFixture(t)
				c.setup(f)
				// A failed check to send, so only the state refuses it.
				f.codes.setPR(openPRWithChecks("abc", codehost.Check{Name: "lint", State: "COMPLETED", Conclusion: "FAILURE"}))
				before := f.session()
				err := send(f.d, f.id, c.text)
				if !errors.Is(err, c.want) || !strings.Contains(err.Error(), c.in) {
					t.Fatalf("%s: %v, want %v with %q", name, err, c.want, c.in)
				}
				if got := f.pastes(); len(got) != 0 {
					t.Errorf("pasted %+v", got)
				}
				after := f.session()
				if !after.PromptMark.At.Equal(before.PromptMark.At) || after.State != before.State {
					t.Errorf("session changed: mark %v state %q, was %v %q", after.PromptMark.At, after.State, before.PromptMark.At, before.State)
				}
			})
		}
	}
}

func TestReplyWhenThePasteFails(t *testing.T) {
	f := newSteerFixture(t)
	f.blocked()
	f.host.pasteErr = errors.New("tmux: can't find pane")
	_, err := f.d.Reply(ctx, f.id, "Use SQLite.")
	if err == nil || !strings.Contains(err.Error(), "didn't reach its agent") || !strings.Contains(err.Error(), "can't find pane") {
		t.Fatalf("Reply: %v, want the paste's failure", err)
	}
	// The mark was taken, so the session waits on the agent, and with
	// nothing from it falls to Blocked: unclear, where a reply can go again.
	f.wantStatus(working)
	f.clock.Advance(time.Minute)
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(unclear)
	f.host.pasteErr = nil
	if _, err := f.d.Reply(ctx, f.id, "Use SQLite."); err != nil {
		t.Fatalf("Reply again: %v", err)
	}
}

func TestApproveAndDeny(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	f.hold(permission("Write", "req-2"))

	s, err := f.d.Approve(ctx, "req-1")
	if err != nil {
		t.Fatalf("Approve: %v", err)
	}
	if st, _ := ParseStatus(s.State, s.Reason); st != perm {
		t.Errorf("after one of two answers %q %q, want Blocked: permission", s.State, s.Reason)
	}
	if got := f.status("req-1"); got != store.RequestAllowed {
		t.Errorf("req-1 is %q, want allowed", got)
	}

	s, err = f.d.Deny(ctx, "req-2", " not that file ")
	if err != nil {
		t.Fatalf("Deny: %v", err)
	}
	if st, _ := ParseStatus(s.State, s.Reason); st != working {
		t.Errorf("after both answers %q %q, want Working", s.State, s.Reason)
	}
	r, err := f.st.GetRequest(ctx, "req-2")
	if err != nil {
		t.Fatal(err)
	}
	if r.Status != store.RequestDenied || r.Note != "not that file" {
		t.Errorf("req-2 is %q with note %q", r.Status, r.Note)
	}
	if len(f.pastes()) != 0 {
		t.Errorf("an answer pasted %+v", f.pastes())
	}
}

func TestAnswersToARequestNoLongerWaiting(t *testing.T) {
	f := newSteerFixture(t)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	f.hold(permission("Bash", "req-2"))
	if _, err := Release(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Approve(ctx, "req-1"); !errors.Is(err, ErrNotWaiting) || !strings.Contains(err.Error(), "attach to answer it") {
		t.Errorf("Approve of a released request: %v, want ErrNotWaiting", err)
	}
	if _, err := f.d.Deny(ctx, "req-2", "no"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("Deny of a released request: %v, want ErrNotWaiting", err)
	}
	if _, err := f.d.Approve(ctx, "req-unknown"); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("Approve of an unknown request: %v, want ErrNotWaiting", err)
	}
	if got := f.status("req-1"); got != store.RequestReleased {
		t.Errorf("req-1 is %q, want it left released", got)
	}
}

// TestUnreachableSessions: every command refuses a session Focus can't send
// keys to, and changes nothing.
func TestUnreachableSessions(t *testing.T) {
	cases := []struct {
		name   string
		change func(s *store.Session)
		in     string
	}{
		{"another host", func(s *store.Session) { s.Host = "build-box" }, `runs on "build-box"`},
		{"started outside Focus", func(s *store.Session) { s.Origin = "outside" }, "started outside Focus"},
		{"no tmux target", func(s *store.Session) { s.TmuxTarget = "" }, "no tmux target"},
	}
	commands := map[string]func(d *Dispatcher, id string) error{
		"Reply":           func(d *Dispatcher, id string) error { _, err := d.Reply(ctx, id, "hi"); return err },
		"FollowUp":        func(d *Dispatcher, id string) error { _, err := d.FollowUp(ctx, id, "hi"); return err },
		"Stop":            func(d *Dispatcher, id string) error { _, err := d.Stop(ctx, id); return err },
		"MarkDone":        func(d *Dispatcher, id string) error { _, err := d.MarkDone(ctx, id); return err },
		"SendFailedCheck": func(d *Dispatcher, id string) error { _, err := d.SendFailedCheck(ctx, id, "lint"); return err },
		"Approve":         func(d *Dispatcher, _ string) error { _, err := d.Approve(ctx, "req-1"); return err },
		"Deny":            func(d *Dispatcher, _ string) error { _, err := d.Deny(ctx, "req-1", "no"); return err },
	}
	for _, c := range cases {
		for name, run := range commands {
			t.Run(name+"/"+c.name, func(t *testing.T) {
				f := newSteerFixture(t)
				f.prompt()
				f.hold(permission("Bash", "req-1"))
				if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
					c.change(s)
					return nil
				}); err != nil {
					t.Fatal(err)
				}
				err := run(f.d, f.id)
				if !errors.Is(err, ErrUnreachable) || !strings.Contains(err.Error(), c.in) {
					t.Fatalf("%s: %v, want ErrUnreachable with %q", name, err, c.in)
				}
				s := f.session()
				if s.Stopped || s.Done || len(f.pastes()) != 0 || len(f.host.stops) != 0 {
					t.Errorf("changed: stopped=%v done=%v pastes %v stops %v", s.Stopped, s.Done, f.pastes(), f.host.stops)
				}
				if got := f.status("req-1"); got != store.RequestHeld {
					t.Errorf("req-1 is %q, want still held", got)
				}
			})
		}
	}
}

func TestFailedCheckPrompt(t *testing.T) {
	got := FailedCheckPrompt("CI / test", "line 1\nline 2\n\n")
	want := "The pull request check CI / test failed. Fix it and push again.\n\nline 1\nline 2"
	if got != want {
		t.Errorf("FailedCheckPrompt = %q, want %q", got, want)
	}
}
