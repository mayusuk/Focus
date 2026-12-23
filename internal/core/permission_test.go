package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math/rand/v2"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// hold records a permission request as focus hook does, and checks it is
// held.
func (f *fixture) hold(e agent.Event) {
	f.t.Helper()
	if _, err := f.hook.Permission(ctx, f.id, e); err != nil {
		f.t.Fatalf("Permission(%s): %v", e.RequestID, err)
	}
	r, err := f.st.GetRequest(ctx, e.RequestID)
	if err != nil {
		f.t.Fatal(err)
	}
	if r.Status != store.RequestHeld || r.Session != f.id {
		f.t.Fatalf("request %s is %q for %q, want held for %q", e.RequestID, r.Status, r.Session, f.id)
	}
}

// waitAsync starts a Hold's Wait on request id and returns where its
// outcome arrives.
func (f *fixture) waitAsync(c context.Context, h *Hold, id string) <-chan waited {
	ch := make(chan waited, 1)
	go func() {
		out, err := h.Wait(c, id)
		ch <- waited{out, err}
	}()
	return ch
}

type waited struct {
	out Outcome
	err error
}

func (f *fixture) newHold(deadline time.Duration) *Hold {
	return &Hold{Store: f.st, Poll: 5 * time.Millisecond, Deadline: deadline}
}

func receive(t *testing.T, ch <-chan waited) Outcome {
	t.Helper()
	select {
	case w := <-ch:
		if w.err != nil {
			t.Fatalf("Wait: %v", w.err)
		}
		return w.out
	case <-time.After(10 * time.Second):
		t.Fatal("Wait did not return within 10s")
	}
	return Outcome{}
}

func (f *fixture) answer(id string, allow bool, note string) (store.Session, error) {
	return Answer(ctx, f.st, f.hook.Drivers, id, allow, note, f.clock.Now())
}

func (f *fixture) status(id string) string {
	f.t.Helper()
	r, err := f.st.GetRequest(ctx, id)
	if err != nil {
		f.t.Fatal(err)
	}
	return r.Status
}

func testPermissionIsHeldAndAnswered(t *testing.T) {
	cases := []struct {
		name     string
		allow    bool
		note     string
		want     Outcome
		status   string
		decision string
	}{
		{"allow", true, "", Outcome{Answered: true, Allow: true}, store.RequestAllowed, "allow"},
		{"allow drops a note", true, "fine", Outcome{Answered: true, Allow: true}, store.RequestAllowed, "allow"},
		{"deny with a note", false, "  use the staging DB ", Outcome{Answered: true, Note: "use the staging DB"}, store.RequestDenied, "deny"},
		{"deny without a note", false, "", Outcome{Answered: true}, store.RequestDenied, "deny"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.prompt()
			e := permission("Bash", "req-1")
			e.OtherChoices = true
			f.hold(e)
			w := f.wantStatus(perm)
			if w.RequestID != "req-1" || w.Tool != "Bash" || !w.Held || !w.OtherChoices || string(w.ToolInput) != `{"command":"rm -rf build"}` {
				t.Errorf("waiting %+v, want the held request with its other choices", w)
			}
			held, err := HeldPermissions(ctx, f.st, f.id)
			if err != nil {
				t.Fatal(err)
			}
			if len(held) != 1 || held[0].RequestID != "req-1" || held[0].Tool != "Bash" || !held[0].OtherChoices {
				t.Errorf("HeldPermissions = %+v", held)
			}

			ch := f.waitAsync(ctx, f.newHold(time.Minute), "req-1")
			time.Sleep(30 * time.Millisecond) // a few polls with no answer
			s, err := f.answer("req-1", c.allow, c.note)
			if err != nil {
				t.Fatalf("Answer: %v", err)
			}
			if got := receive(t, ch); got != c.want {
				t.Errorf("outcome %+v, want %+v", got, c.want)
			}
			if st, _ := ParseStatus(s.State, s.Reason); st != working {
				t.Errorf("Answer returned the session %q %q, want Working", s.State, s.Reason)
			}
			f.wantStatus(working)
			if got := f.status("req-1"); got != c.status {
				t.Errorf("request is %q, want %q", got, c.status)
			}
			evs, _ := f.st.EventsSince(ctx, f.id, time.Time{})
			last := evs[len(evs)-1]
			var d Details
			_ = json.Unmarshal(last.Details, &d)
			if last.Kind != "permission-answered" || last.Source != store.SourceFocus || d.RequestID != "req-1" || d.Decision != c.decision || d.Message != c.want.Note {
				t.Errorf("last event %s %s %s, want permission-answered for req-1, %s", last.Source, last.Kind, last.Details, c.decision)
			}
			if held, _ := HeldPermissions(ctx, f.st, f.id); len(held) != 0 {
				t.Errorf("still held after the answer: %+v", held)
			}
		})
	}
}

func testPermissionWithoutOtherChoices(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Write", "req-1"))
	if w := f.wantStatus(perm); w.OtherChoices || !w.Held {
		t.Errorf("waiting %+v, want held with no other choices", w)
	}
}

func testPermissionRefusesADuplicateRequest(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	before, _ := f.st.EventsSince(ctx, f.id, time.Time{})
	if _, err := f.hook.Permission(ctx, f.id, permission("Bash", "req-1")); err == nil {
		t.Error("holding a request ID twice succeeded")
	}
	if after, _ := f.st.EventsSince(ctx, f.id, time.Time{}); len(after) != len(before) {
		t.Errorf("a refused hold recorded an event")
	}
	if _, err := f.hook.Permission(ctx, f.id, agent.Event{Hook: "PermissionRequest", Kind: rules.KindPermissionRequest}); err == nil {
		t.Error("holding a request with no ID succeeded")
	}
}

func testAnswerRefusesWhatIsNotWaiting(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	if _, err := f.answer("never-held", true, ""); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("answer to an unknown request: %v, want ErrNotWaiting", err)
	}
	// A held request of another kind, such as a focus open request, is
	// not a permission the panel can answer.
	if _, err := f.st.InsertRequest(ctx, store.Request{ID: "open-1", Session: f.id, Kind: "open"}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.answer("open-1", true, ""); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("answer to an open request: %v, want ErrNotWaiting", err)
	}
	if got := f.status("open-1"); got != store.RequestHeld {
		t.Errorf("the open request is %q, want held still", got)
	}

	// Released before an attach, then answered late.
	f.hold(permission("Bash", "req-1"))
	ch := f.waitAsync(ctx, f.newHold(time.Minute), "req-1")
	ids, err := Release(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now())
	if err != nil || len(ids) != 1 || ids[0] != "req-1" {
		t.Fatalf("Release = %v, %v", ids, err)
	}
	if got := receive(t, ch); got != (Outcome{Released: ReleasedByFocus}) {
		t.Errorf("outcome %+v, want released by Focus", got)
	}
	before, _ := f.st.Changes(ctx)
	if _, err := f.answer("req-1", true, ""); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("answer after a release: %v, want ErrNotWaiting", err)
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Error("a refused answer wrote to the store")
	}
	if ErrNotWaiting.Error() != "this request is no longer waiting; attach to answer it" {
		t.Errorf("ErrNotWaiting says %q", ErrNotWaiting)
	}

	// A late answer never reaches the session's next request.
	f.hold(permission("Bash", "req-2"))
	if _, err := f.answer("req-1", true, ""); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("late answer: %v, want ErrNotWaiting", err)
	}
	if got := f.status("req-2"); got != store.RequestHeld {
		t.Errorf("the next request is %q, want still held", got)
	}

	// Answered once; a second answer is refused.
	if _, err := f.answer("req-2", false, "no"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.answer("req-2", true, ""); !errors.Is(err, ErrNotWaiting) {
		t.Errorf("second answer: %v, want ErrNotWaiting", err)
	}
	if r, _ := f.st.GetRequest(ctx, "req-2"); r.Status != store.RequestDenied || r.Note != "no" {
		t.Errorf("request after a refused second answer: %+v", r)
	}
}

// testHoldSurvivesWithoutAnAnswer: a request held at the default poll stays
// held with no answer, and reading the counter is all the hold does.
func testHoldSurvivesWithoutAnAnswer(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	c, cancel := context.WithCancel(ctx)
	ch := f.waitAsync(c, &Hold{Store: f.st, Deadline: time.Hour}, "req-1")
	before, _ := f.st.Changes(ctx)
	select {
	case w := <-ch:
		t.Fatalf("Wait returned %+v, %v with no answer", w.out, w.err)
	case <-time.After(2 * time.Second):
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Errorf("holding wrote to the store (%d to %d)", before, after)
	}
	if got := f.status("req-1"); got != store.RequestHeld {
		t.Errorf("request is %q after 2s, want held", got)
	}
	cancel()
	if got := receive(t, ch); got != (Outcome{Released: ReleasedSignal}) {
		t.Errorf("outcome %+v, want released on the signal", got)
	}
}

func testHoldReleasesItself(t *testing.T) {
	cases := map[string]struct {
		hold   func(f *fixture) (*Hold, context.Context)
		reason string
	}{
		"deadline": {func(f *fixture) (*Hold, context.Context) { return f.newHold(50 * time.Millisecond), ctx }, ReleasedDeadline},
		"signal": {func(f *fixture) (*Hold, context.Context) {
			c, cancel := context.WithCancel(ctx)
			time.AfterFunc(50*time.Millisecond, cancel)
			return f.newHold(time.Minute), c
		}, ReleasedSignal},
		"parent gone": {func(f *fixture) (*Hold, context.Context) {
			h := f.newHold(time.Minute)
			var mu sync.Mutex
			calls := 0
			h.ParentGone = func() bool {
				mu.Lock()
				defer mu.Unlock()
				calls++
				return calls > 1
			}
			return h, ctx
		}, ReleasedParent},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.prompt()
			f.hold(permission("Bash", "req-1"))
			h, wctx := c.hold(f)
			start := time.Now()
			got := receive(t, f.waitAsync(wctx, h, "req-1"))
			if got != (Outcome{Released: c.reason}) {
				t.Errorf("outcome %+v, want released for %s", got, c.reason)
			}
			if name == "parent gone" {
				if took := time.Since(start); took < ParentPoll || took > 3*ParentPoll {
					t.Errorf("noticed the parent gone after %v, want about two checks of %v", took, ParentPoll)
				}
			}
			if got := f.status("req-1"); got != store.RequestReleased {
				t.Errorf("request is %q, want released", got)
			}
			if _, err := f.answer("req-1", true, ""); !errors.Is(err, ErrNotWaiting) {
				t.Errorf("answer after the release: %v, want ErrNotWaiting", err)
			}
			// The agent shows its own dialog: still Blocked: permission,
			// but no longer one the panel can answer.
			if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
				t.Fatal(err)
			}
			if w := f.wantStatus(perm); w.Held || w.RequestID != "req-1" {
				t.Errorf("waiting %+v, want req-1, not held", w)
			}
		})
	}
}

// testAnswerRacingTheDeadline: an answer that races the hold's deadline is
// either delivered, and Answer succeeds, or refused, and the hook releases.
// It is never lost silently, and never delivered after a refusal.
func testAnswerRacingTheDeadline(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	var answered, refused int
	for i := 0; i < 60; i++ {
		id := fmt.Sprintf("req-%d", i)
		f.hold(permission("Bash", id))
		deadline := 20 * time.Millisecond
		ch := f.waitAsync(ctx, &Hold{Store: f.st, Poll: time.Millisecond, Deadline: deadline}, id)
		time.Sleep(deadline - 5*time.Millisecond + time.Duration(rand.IntN(10_000))*time.Microsecond)
		allow := i%2 == 0
		_, err := f.answer(id, allow, "late")
		got := receive(t, ch)
		switch {
		case err == nil:
			answered++
			if !got.Answered || got.Allow != allow {
				t.Errorf("%s: Answer succeeded, but the hook got %+v", id, got)
			}
		case errors.Is(err, ErrNotWaiting):
			refused++
			if got != (Outcome{Released: ReleasedDeadline}) {
				t.Errorf("%s: Answer was refused, but the hook got %+v", id, got)
			}
		default:
			t.Fatalf("%s: Answer: %v", id, err)
		}
	}
	t.Logf("%d answers delivered, %d refused", answered, refused)
}

// testTwoAnswersRace: of two answers racing on one request, exactly one
// wins, and the hook prints the winner's.
func testTwoAnswersRace(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	for i := 0; i < 20; i++ {
		id := fmt.Sprintf("req-%d", i)
		f.hold(permission("Bash", id))
		ch := f.waitAsync(ctx, f.newHold(time.Minute), id)
		var wg sync.WaitGroup
		errs := make([]error, 2)
		start := make(chan struct{})
		for j, allow := range []bool{true, false} {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				_, errs[j] = Answer(ctx, f.st, f.hook.Drivers, id, allow, "no", f.clock.Now())
			}()
		}
		close(start)
		wg.Wait()
		got := receive(t, ch)
		switch {
		case errs[0] == nil && errors.Is(errs[1], ErrNotWaiting):
			if !got.Allow || !got.Answered {
				t.Errorf("%s: allow won, but the hook got %+v", id, got)
			}
		case errs[1] == nil && errors.Is(errs[0], ErrNotWaiting):
			if got.Allow || !got.Answered || got.Note != "no" {
				t.Errorf("%s: deny won, but the hook got %+v", id, got)
			}
		default:
			t.Errorf("%s: answers returned %v and %v, want exactly one to win", id, errs[0], errs[1])
		}
	}
}

// testTwoRequestsHeldAtOnce: one session holds two requests; each is
// answered on its own, and the session stays Blocked: permission while one
// is still held, even after the other's tool runs.
func testTwoRequestsHeldAtOnce(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.hold(permission("Bash", "req-a"))
	f.hold(permission("Write", "req-b"))
	chA := f.waitAsync(ctx, f.newHold(time.Minute), "req-a")
	chB := f.waitAsync(ctx, f.newHold(time.Minute), "req-b")
	if w := f.wantStatus(perm); w.RequestID != "req-a" || !w.Held {
		t.Errorf("waiting %+v, want the oldest held, req-a", w)
	}
	if held, _ := HeldPermissions(ctx, f.st, f.id); len(held) != 2 || held[0].RequestID != "req-a" || held[1].RequestID != "req-b" {
		t.Errorf("HeldPermissions = %+v, want req-a then req-b", held)
	}

	if _, err := f.answer("req-b", false, "not that file"); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, chB); got != (Outcome{Answered: true, Note: "not that file"}) {
		t.Errorf("req-b outcome %+v", got)
	}
	select {
	case w := <-chA:
		t.Fatalf("req-a returned %+v after req-b's answer", w)
	case <-time.After(50 * time.Millisecond):
	}
	if w := f.wantStatus(perm); w.RequestID != "req-a" || w.Tool != "Bash" || !w.Held {
		t.Errorf("waiting %+v after req-b's answer, want req-a still", w)
	}
	// Another tool runs meanwhile; req-a still waits.
	f.agent(tool("Read"))
	if w := f.wantStatus(perm); w.RequestID != "req-a" {
		t.Errorf("waiting %+v after a tool event, want req-a still", w)
	}

	if _, err := f.answer("req-a", true, ""); err != nil {
		t.Fatal(err)
	}
	if got := receive(t, chA); got != (Outcome{Answered: true, Allow: true}) {
		t.Errorf("req-a outcome %+v", got)
	}
	f.wantStatus(working)
}

func testReleaseLetsEveryHeldRequestGo(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-a"))
	f.hold(permission("Write", "req-b"))
	chA := f.waitAsync(ctx, f.newHold(time.Minute), "req-a")
	chB := f.waitAsync(ctx, f.newHold(time.Minute), "req-b")
	ids, err := Release(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now())
	if err != nil || len(ids) != 2 {
		t.Fatalf("Release = %v, %v; want both", ids, err)
	}
	for _, ch := range []<-chan waited{chA, chB} {
		if got := receive(t, ch); got != (Outcome{Released: ReleasedByFocus}) {
			t.Errorf("outcome %+v, want released by Focus", got)
		}
	}
	// The agent's own dialog now waits on the developer: still Blocked:
	// permission, but not held, so the panel says to attach (#86 F1).
	if w := f.wantStatus(perm); w.Held {
		t.Errorf("waiting %+v after the release, want not held", w)
	}
	evs, _ := f.st.EventsSince(ctx, f.id, time.Time{})
	for _, e := range evs {
		if e.Kind == "permission-released" {
			t.Errorf("Release recorded a %s event", e.Kind)
		}
	}
	if ids, err := Release(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil || len(ids) != 0 {
		t.Errorf("a second Release = %v, %v; want nothing", ids, err)
	}
}

// testAnsweredInTheAgentsDialog: after a release, the tool event that
// follows the developer's answer in the agent's own dialog clears the
// permission.
func testAnsweredInTheAgentsDialog(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	if _, err := Release(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(perm)
	f.agent(tool("Bash"))
	f.wantStatus(working)
}

// testAHeldRowOutlivedByTheTurn: a held row whose hook died without
// withdrawing it doesn't keep the session Blocked: permission once the turn
// ends.
func testAHeldRowOutlivedByTheTurn(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	f.agent(stop("Anything else?"))
	f.wantStatus(question)
	f.agent(turnStarted("go on"))
	f.wantStatus(working)
}

func testWaitForARequestThatIsGone(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	got := receive(t, f.waitAsync(ctx, f.newHold(time.Minute), "never-held"))
	if got != (Outcome{Released: ReleasedByFocus}) {
		t.Errorf("outcome %+v, want a release", got)
	}
}

// A request read that fails is tried again at the next tick, though no
// write moved the change counter in between (#86 F2).
func testWaitRetriesAFailedRead(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.hold(permission("Bash", "req-1"))
	if _, err := f.answer("req-1", true, ""); err != nil {
		t.Fatal(err)
	}
	h := f.newHold(time.Hour)
	var mu sync.Mutex
	reads := 0
	h.read = func(c context.Context, id string) (store.Request, error) {
		mu.Lock()
		reads++
		n := reads
		mu.Unlock()
		if n == 1 {
			return store.Request{}, errors.New("database is locked")
		}
		return f.st.GetRequest(c, id)
	}
	got := receive(t, f.waitAsync(ctx, h, "req-1"))
	if !got.Answered || !got.Allow {
		t.Errorf("outcome %+v, want the allow answer after the failed read", got)
	}
	mu.Lock()
	defer mu.Unlock()
	if reads < 2 {
		t.Errorf("request read %d times, want a second read after the failure", reads)
	}
}
