package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
)

// posted is one notification a fakeNotifier was given.
type posted struct{ group, title, body, click string }

// fakeNotifier records what it posts. before, when set, runs before each
// post is recorded, with its number from 0, and may delay or fail it.
type fakeNotifier struct {
	before func(n int) error

	mu    sync.Mutex
	calls int
	posts []posted
}

func (f *fakeNotifier) Notify(group, title, body, click string) error {
	f.mu.Lock()
	n := f.calls
	f.calls++
	f.mu.Unlock()
	if f.before != nil {
		if err := f.before(n); err != nil {
			return err
		}
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.posts = append(f.posts, posted{group, title, body, click})
	return nil
}

// take returns the notifications posted since the last take.
func (f *fakeNotifier) take() []posted {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := f.posts
	f.posts = nil
	return out
}

// fakeProbe answers whether Focus is in front, and counts being asked.
type fakeProbe struct {
	where terminal.Placement
	err   error
	asked []terminal.WindowRef
}

func (p *fakeProbe) Front(_ context.Context, w terminal.WindowRef) (terminal.Placement, error) {
	p.asked = append(p.asked, w)
	return p.where, p.err
}

const testHeartbeat = 5 * time.Second

// alertFixture is a fixture whose hook notifies through fakes.
type alertFixture struct {
	*fixture
	notes *fakeNotifier
	probe *fakeProbe
	errs  []string
}

func newAlertFixture(t *testing.T) *alertFixture {
	t.Helper()
	f := &alertFixture{fixture: newFixture(t, config.FinishDone), notes: &fakeNotifier{}, probe: &fakeProbe{where: terminal.NotInFront}}
	f.hook.Alerts = newAlerts(f.st, f.notes, f.clock)
	f.hook.Alerts.Front = f.probe.Front
	f.hook.Alerts.Errors = func(err error) { f.errs = append(f.errs, err.Error()) }
	return f
}

func newAlerts(st *store.Store, n *fakeNotifier, c *clock) *Alerts {
	return &Alerts{Store: st, Notifier: n, Group: "focus-test", HeartbeatEvery: testHeartbeat, Now: c.Now,
		Click: func(session string) (string, error) { return "focus open " + session, nil }}
}

// add inserts a session with a ticket.
func (f *alertFixture) add(id string, ticket int, title string) {
	f.t.Helper()
	s := session(id, config.FinishDone)
	s.TicketNumber, s.TicketTitle = ticket, title
	insert(f.t, f.st, s)
}

// on sends the hook an event of session id.
func (f *alertFixture) on(id string, e agent.Event) {
	f.t.Helper()
	if _, err := f.hook.Agent(ctx, id, e); err != nil {
		f.t.Fatal(err)
	}
}

// wantPosts checks the titles posted since the last check, and returns the
// posts.
func (f *alertFixture) wantPosts(step string, titles ...string) []posted {
	f.t.Helper()
	got := f.notes.take()
	var have []string
	for _, p := range got {
		have = append(have, p.title)
	}
	if fmt.Sprint(have) != fmt.Sprint(titles) {
		f.t.Fatalf("%s: posted %q, want %q (errors %q)", step, have, titles, f.errs)
	}
	return got
}

// repeat recomputes the session again, as another process would.
func (f *alertFixture) repeat(id string) {
	f.t.Helper()
	s, err := Recompute(ctx, f.st, f.hook.Drivers, id, f.clock.Now())
	if err != nil {
		f.t.Fatal(err)
	}
	f.hook.Alerts.Notify(ctx, s)
}

// testEachNewWaitNotifiesOnce walks one session through every kind of new
// wait (plan decision 6), with a repeat recompute after each.
func testEachNewWaitNotifiesOnce(t *testing.T) {
	f := newAlertFixture(t)
	f.add("fs-7", 7, "Add the store")
	const title = "demo · #7 Add the store"
	one := func(step, body string) {
		t.Helper()
		p := f.wantPosts(step, title)[0]
		if want := (posted{"focus-test", title, body, "focus open fs-7"}); p != want {
			t.Errorf("%s: posted %+v\nwant %+v", step, p, want)
		}
		f.repeat("fs-7")
		f.wantPosts(step + ", recomputed again")
	}

	f.on("fs-7", turnStarted("go"))
	f.wantPosts("Working")
	f.on("fs-7", stop("Which database?\nSQLite or Postgres."))
	one("Working to a question", "Which database?")
	f.on("fs-7", limit(rules.UsageLimit, "resets at 5pm"))
	one("a question to a limit", "usage limit: resets at 5pm")
	f.on("fs-7", turnStarted("go on"))
	f.wantPosts("back to Working")
	f.on("fs-7", stop("Which database?"))
	one("the same question again", "Which database?")
	if _, err := f.hook.PaneDied(ctx, "fs-7", "3", ""); err != nil {
		t.Fatal(err)
	}
	one("Blocked to Failed", "Exited (exit status 3)")

	s, err := f.st.GetSession(ctx, "fs-7")
	if err != nil {
		t.Fatal(err)
	}
	if s.NotifiedKey == "" || s.NotifiedKey != s.WaitKey || s.NotifiedAt.IsZero() {
		t.Errorf("the notified wait isn't recorded: key %q, notified %q at %v", s.WaitKey, s.NotifiedKey, s.NotifiedAt)
	}
	if len(f.errs) != 0 {
		t.Errorf("errors %q", f.errs)
	}
}

// testEachHeldPermissionNotifies: a second request held while the first
// waits is a new wait; answering one of them is not.
func testEachHeldPermissionNotifies(t *testing.T) {
	f := newAlertFixture(t)
	d := &Dispatcher{Store: f.st, Drivers: f.hook.Drivers, Now: f.clock.Now, Alerts: f.hook.Alerts}
	hold := func(tool, id string) {
		t.Helper()
		if _, err := f.hook.Permission(ctx, f.id, permission(tool, id)); err != nil {
			t.Fatal(err)
		}
	}
	answer := func(id string) {
		t.Helper()
		if _, err := d.notified(ctx)(Answer(ctx, f.st, d.Drivers, id, true, "", f.clock.Now())); err != nil {
			t.Fatal(err)
		}
	}
	f.agent(turnStarted("go"))
	hold("Bash", "a,1")
	if p := f.wantPosts("the first request", "demo"); p[0].body != "Wants to use Bash: rm -rf build" {
		t.Errorf("body %q", p[0].body)
	}
	hold("Write", "b 2")
	f.wantPosts("a second request", "demo")
	f.repeat(f.id)
	f.wantPosts("recomputed again")
	answer("b 2")
	f.wantPosts("the second answered, the first still held")
	hold("Edit", "c")
	f.wantPosts("a third request", "demo")
	answer("a,1")
	f.wantPosts("the first answered, the third still held")
	if _, err := Release(ctx, f.st, d.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.repeat(f.id)
	f.wantPosts("the third released, waiting in the agent's own dialog")
}

// testFrontDecidesWhetherToNotify is plan decision 8's front check.
func testFrontDecidesWhetherToNotify(t *testing.T) {
	ui := func(front bool, src store.FrontSource, rep store.FocusReporting) *store.UI {
		return &store.UI{PID: 42, TermProgram: "Apple_Terminal", TermBundleID: "com.apple.Terminal", TTY: "/dev/ttys003",
			Front: front, FrontSource: src, FocusReporting: rep}
	}
	yes, no, unknown := store.FocusReportingYes, store.FocusReportingNo, store.FocusReportingUnknown
	for name, c := range map[string]struct {
		ui    *store.UI
		stale time.Duration
		where terminal.Placement
		err   error
		asks  bool
		sends bool
	}{
		"no TUI":                        {nil, 0, terminal.InFront, nil, false, true},
		"front from a focus event":      {ui(true, store.FrontFocusEvent, yes), 0, terminal.NotInFront, nil, false, false},
		"front from tmux":               {ui(true, store.FrontTmux, yes), 0, terminal.NotInFront, nil, false, false},
		"behind":                        {ui(false, store.FrontFocusEvent, yes), 0, terminal.InFront, nil, false, true},
		"behind, attached":              {ui(false, store.FrontTmux, yes), 0, terminal.InFront, nil, false, true},
		"editor open":                   {ui(false, store.FrontEditor, yes), 0, terminal.InFront, nil, false, true},
		"editor open, no reporting":     {ui(false, store.FrontEditor, no), 0, terminal.InFront, nil, false, true},
		"stale heartbeat":               {ui(true, store.FrontFocusEvent, yes), 2*testHeartbeat + time.Second, terminal.InFront, nil, false, true},
		"no reporting, in front":        {ui(false, store.FrontNone, no), 0, terminal.InFront, nil, true, false},
		"no reporting, behind":          {ui(false, store.FrontNone, no), 0, terminal.NotInFront, nil, true, true},
		"no reporting, tab unknown":     {ui(false, store.FrontNone, no), 0, terminal.AppInFrontTabUnknown, terminal.ErrAutomationDenied, true, true},
		"no reporting, can't tell":      {ui(false, store.FrontNone, no), 0, terminal.Unknown, errors.New("no lsappinfo"), true, true},
		"not answered yet, in front":    {ui(false, store.FrontNone, unknown), 0, terminal.InFront, nil, true, false},
		"reports, but no event yet":     {ui(false, store.FrontNone, yes), 0, terminal.InFront, nil, true, false},
		"front with no source, unasked": {ui(true, store.FrontNone, yes), 0, terminal.NotInFront, nil, true, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAlertFixture(t)
			f.probe.where, f.probe.err = c.where, c.err
			if c.ui != nil {
				c.ui.Heartbeat = f.clock.Now().Add(-c.stale)
				if err := f.st.PutUI(ctx, *c.ui); err != nil {
					t.Fatal(err)
				}
			}
			f.agent(turnStarted("go"))
			f.agent(stop("Which?"))
			if got := len(f.notes.take()) == 1; got != c.sends {
				t.Errorf("notified = %v, want %v", got, c.sends)
			}
			if got := len(f.probe.asked) == 1; got != c.asks {
				t.Errorf("asked macOS %d times, want asked = %v", len(f.probe.asked), c.asks)
			}
			if c.asks && f.probe.asked[0] != (terminal.WindowRef{App: "Apple_Terminal", BundleID: "com.apple.Terminal", TTY: "/dev/ttys003"}) {
				t.Errorf("asked about %+v", f.probe.asked[0])
			}
			if got := len(f.errs) == 1; got != (c.err != nil) {
				t.Errorf("logged %q, want the probe's error %v", f.errs, c.err)
			}

			// Sent or seen, the wait is dealt with, whatever happens to the
			// window next.
			s := f.session()
			if s.NotifiedKey != s.WaitKey || s.NotifiedAt.IsZero() {
				t.Errorf("the wait isn't recorded as dealt with: %q, %q", s.WaitKey, s.NotifiedKey)
			}
			if _, err := f.st.ClearUI(ctx, 42); err != nil {
				t.Fatal(err)
			}
			f.repeat(f.id)
			f.wantPosts("recomputed with the TUI closed")
		})
	}
}

// testSessionsThatNeverNotify: only unarchived sessions Focus started do.
func testSessionsThatNeverNotify(t *testing.T) {
	f := newAlertFixture(t)
	outside, archived := session("outside", config.FinishDone), session("archived", config.FinishDone)
	outside.Origin, archived.Archived = "outside", true
	for _, s := range []store.Session{outside, archived} {
		insert(t, f.st, s)
		f.on(s.ID, turnStarted("go"))
		f.on(s.ID, stop("Which?"))
	}
	f.wantPosts("an outside and an archived session")

	var none *Alerts
	none.Notify(ctx, f.session()) // must not panic
}

// testWaitsWithinSecondsShareANotification is US9.5 and plan decision 7.
func testWaitsWithinSecondsShareANotification(t *testing.T) {
	f := newAlertFixture(t)
	for i, title := range []string{"Add the store", "Fix the login", "Trim logs", "Write docs"} {
		f.add(fmt.Sprintf("s%d", i+1), i+1, title)
	}
	ask := func(id string) {
		f.on(id, turnStarted("go"))
		f.on(id, stop("Which?"))
	}
	ask("s2")
	f.wantPosts("the first", "demo · #2 Fix the login")
	f.clock.Advance(6 * time.Second)
	ask("s1")
	f.wantPosts("the second", "Focus: 2 sessions need you")
	f.clock.Advance(6 * time.Second) // 12s after the first, 6s after the last
	ask("s3")
	p := f.wantPosts("the third", "Focus: 3 sessions need you")[0]
	if want := "demo · #2 Fix the login, and 2 more"; p.body != want || p.click != "focus open s2" {
		t.Errorf("posted %q, click %q; want %q and the longest waiting, s2", p.body, p.click, want)
	}

	f.clock.Advance(11 * time.Second)
	ask("s4")
	p = f.wantPosts("the fourth, in a new group", "demo · #4 Write docs")[0]
	if p.body != "Which?" || p.click != "focus open s4" {
		t.Errorf("posted %+v, want s4 alone", p)
	}
}

// testAMemberThatStoppedWaitingIsNotCounted: the count, the name and the
// click are of sessions that still wait.
func testAMemberThatStoppedWaitingIsNotCounted(t *testing.T) {
	f := newAlertFixture(t)
	for i := 1; i <= 4; i++ {
		f.add(fmt.Sprintf("s%d", i), i, "")
	}
	ask := func(id string) {
		f.on(id, turnStarted("go"))
		f.on(id, stop("Which?"))
	}
	ask("s1")
	ask("s2")
	f.wantPosts("two", "demo · #1", "Focus: 2 sessions need you")
	f.on("s1", turnStarted("answered"))
	ask("s3")
	if p := f.wantPosts("s1 went back to work", "Focus: 2 sessions need you")[0]; p.click != "focus open s2" || p.body != "demo · #2, and 1 more" {
		t.Errorf("posted %+v, want s2 to open", p)
	}
	f.on("s2", turnStarted("answered"))
	f.on("s3", turnStarted("answered"))
	ask("s4")
	f.wantPosts("only s4 waits", "demo · #4")
	ask("s1")
	if p := f.wantPosts("s1 waits again", "Focus: 2 sessions need you")[0]; p.click != "focus open s4" {
		t.Errorf("click %q, want s4, which has waited longer", p.click)
	}
}

// testRacingWaitsAreAllCounted: three processes, each with its own store
// connection, record new waits at once. However their posts overlap, the
// last one posted, which replaces the others, counts all three.
func testRacingWaitsAreAllCounted(t *testing.T) {
	for round := range 8 {
		path := filepath.Join(t.TempDir(), "focus.db")
		// Earlier posts take longer, so one made for fewer sessions ends
		// after a newer one.
		notes := &fakeNotifier{before: func(n int) error {
			time.Sleep(time.Duration(max(3-n, 0)*(round%4)*10) * time.Millisecond)
			return nil
		}}
		c := newClock()
		var hooks []*Hook
		var errs sync.Map
		for i := range 3 {
			st, err := store.Open(ctx, path)
			if err != nil {
				t.Fatal(err)
			}
			defer st.Close()
			insert(t, st, session(fmt.Sprintf("s%d", i), config.FinishDone))
			h := &Hook{Store: st, Now: c.Now, Alerts: newAlerts(st, notes, c)}
			h.Alerts.Errors = func(err error) { errs.Store(err.Error(), true) }
			hooks = append(hooks, h)
		}
		start := make(chan struct{})
		var wg sync.WaitGroup
		for i, h := range hooks {
			wg.Add(1)
			go func() {
				defer wg.Done()
				<-start
				if _, err := h.Agent(ctx, fmt.Sprintf("s%d", i), stop("Which?")); err != nil {
					t.Error(err)
				}
			}()
		}
		close(start)
		wg.Wait()
		errs.Range(func(k, _ any) bool { t.Errorf("round %d: %v", round, k); return true })
		posts := notes.take()
		if len(posts) == 0 || posts[len(posts)-1].title != "Focus: 3 sessions need you" {
			t.Errorf("round %d: posted %+v, want the last to count 3", round, posts)
		}
	}
}

// testOneWaitSeenByTwoProcesses: of two processes that recompute the same
// wait at once, one notifies.
func testOneWaitSeenByTwoProcesses(t *testing.T) {
	f := newAlertFixture(t)
	f.hook.Alerts = nil
	f.agent(turnStarted("go"))
	f.agent(stop("Which?"))
	s := f.session()
	a := newAlerts(f.st, f.notes, f.clock)
	var wg sync.WaitGroup
	for range 4 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			a.Notify(ctx, s)
		}()
	}
	wg.Wait()
	f.wantPosts("four at once", "demo")
}

// testANotifierThatFailsOrHangs changes nothing but the log.
func testANotifierThatFailsOrHangs(t *testing.T) {
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	for name, c := range map[string]struct {
		before func(int) error
		logs   string
	}{
		"fails": {func(int) error { return errors.New("no terminal-notifier") }, "no terminal-notifier"},
		"hangs": {func(int) error { <-hang; return errors.New("late") }, "wasn't posted within 100ms"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAlertFixture(t)
			f.notes.before = c.before
			f.hook.Alerts.postTimeout = 100 * time.Millisecond
			f.agent(turnStarted("go"))
			start := time.Now()
			if res := f.agent(stop("Which?")); len(res.Problems) != 0 {
				t.Errorf("problems %q", res.Problems)
			}
			if took := time.Since(start); took > 2*time.Second {
				t.Errorf("took %v", took)
			}
			f.wantStatus(question)
			if len(f.errs) != 1 || !strings.Contains(f.errs[0], c.logs) {
				t.Errorf("logged %q, want one line with %q", f.errs, c.logs)
			}
		})
	}
}

// testARepostThatHangsNamesTheWholeLimit: a post made again, for a session
// that joined meanwhile, has less than the limit left, and the log still
// names the limit.
func testARepostThatHangsNamesTheWholeLimit(t *testing.T) {
	f := newAlertFixture(t)
	f.add("s1", 1, "")
	f.add("s2", 2, "")
	hang := make(chan struct{})
	t.Cleanup(func() { close(hang) })
	other := &Hook{Store: f.st, Now: f.clock.Now} // another process, whose own post doesn't matter here
	f.notes.before = func(n int) error {
		if n > 0 {
			<-hang
			return errors.New("late")
		}
		time.Sleep(20 * time.Millisecond) // uses up some of the limit
		if _, err := other.Agent(ctx, "s2", stop("Which?")); err != nil {
			return err
		}
		_, err := f.st.StartNotification(ctx, "s2", f.clock.Now(), AlertGroupWindow)
		return err
	}
	f.hook.Alerts.postTimeout = time.Second
	f.on("s1", stop("Which?"))
	f.wantPosts("the first post", "demo · #1")
	if len(f.errs) != 1 || !strings.Contains(f.errs[0], "wasn't posted within 1s") {
		t.Errorf("logged %q, want one line that names the 1s limit", f.errs)
	}
}

// testAClickThatCantBeMadeStillNotifies.
func testAClickThatCantBeMadeStillNotifies(t *testing.T) {
	f := newAlertFixture(t)
	f.hook.Alerts.Click = func(string) (string, error) { return "", errors.New("no path") }
	f.agent(turnStarted("go"))
	f.agent(stop("Which?"))
	if p := f.wantPosts("no click command", "demo"); p[0].click != "" || len(f.errs) != 1 {
		t.Errorf("click %q, logged %q", p[0].click, f.errs)
	}
}

// testACancelledPassLeavesTheWait: a poller stopped before it could notify
// leaves the wait for the next recompute.
func testACancelledPassLeavesTheWait(t *testing.T) {
	f := newAlertFixture(t)
	a := f.hook.Alerts
	f.hook.Alerts = nil
	f.agent(turnStarted("go"))
	f.agent(stop("Which?"))
	gone, cancel := context.WithCancel(ctx)
	cancel()
	a.Notify(gone, f.session())
	f.wantPosts("cancelled")
	f.hook.Alerts = a
	f.repeat(f.id)
	f.wantPosts("the next recompute", "demo")
}

// testStoreFirstDoesNotNotifyBeforeTheCheck: the state stored in case the
// agent kills the hook isn't one to notify about while the check may still
// find the finish signal.
func testStoreFirstDoesNotNotifyBeforeTheCheck(t *testing.T) {
	f := newAlertFixture(t)
	sig := &countingSignal{given: true}
	f.hook.Signals = map[config.Finish]FinishSignal{config.FinishDone: sig}
	f.hook.StoreFirst = true
	f.agent(turnStarted("go"))
	f.agent(stop("All done."))
	f.wantStatus(ready)
	f.wantPosts("ready for review")
	if s := f.session(); s.WaitKey != "" {
		t.Errorf("a session that doesn't wait has the wait %q", s.WaitKey)
	}
}

// signalFunc is a FinishSignal.
type signalFunc func() (bool, error)

func (f signalFunc) Given(context.Context, store.Session) (bool, error) { return f() }

// testNobodyNotifiesDuringTheFinishCheck: while a Stop hook checks the finish
// signal, the poller's passes and other processes' recomputes see a turn that
// ended without one. They must not notify, since the check may make the
// session Ready for review; if it doesn't, the hook notifies, once.
func testNobodyNotifiesDuringTheFinishCheck(t *testing.T) {
	for name, c := range map[string]struct {
		given, storeFirst bool
		err               error
		want              rules.Status
		posts             []string
	}{
		"given":                   {given: true, want: ready},
		"given, stored first":     {given: true, storeFirst: true, want: ready},
		"not given":               {want: question, posts: []string{"demo"}},
		"not given, stored first": {storeFirst: true, want: question, posts: []string{"demo"}},
		"can't tell":              {err: errors.New("no answer"), want: unclear, posts: []string{"demo"}},
	} {
		t.Run(name, func(t *testing.T) {
			f := newAlertFixture(t)
			p := f.poller(newTracker())
			p.Alerts = f.hook.Alerts
			f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("abc"), nil }
			checks := 0
			f.hook.StoreFirst = c.storeFirst
			f.hook.Signals = map[config.Finish]FinishSignal{config.FinishDone: signalFunc(func() (bool, error) {
				checks++
				if err := p.pollTime(ctx); err != nil {
					t.Error(err)
				}
				f.wantStatus(question) // the pass did recompute the session
				if err := p.RefreshPR(ctx, "acme/demo", "pr-#7"); err != nil {
					t.Error(err)
				}
				f.repeat(f.id)
				f.wantPosts("during the check")
				return c.given, c.err
			})}
			f.prompt()
			f.agent(turnStarted("open the PR"))
			f.agent(stop("I opened the pull request."))
			f.wantStatus(c.want)
			f.wantPosts("after the check", c.posts...)
			if checks != 1 {
				t.Errorf("%d finish checks, want 1", checks)
			}
			if err := p.pollTime(ctx); err != nil {
				t.Fatal(err)
			}
			f.repeat(f.id)
			f.wantPosts("recomputed again")
		})
	}
}

// testAKilledFinishCheckStillNotifies: a hook its agent killed during the
// check records no result, so once the check can't still be running, the
// poller's time pass notifies, long after the prompt's window too.
func testAKilledFinishCheckStillNotifies(t *testing.T) {
	f := newAlertFixture(t)
	p := f.poller(newTracker())
	p.Alerts = f.hook.Alerts
	pass := func() {
		t.Helper()
		if err := p.pollTime(ctx); err != nil {
			t.Fatal(err)
		}
	}
	f.prompt()
	f.agent(turnStarted("go"))
	f.clock.Advance(rules.PromptWindow + time.Second)
	pass() // the session leaves the window

	// What StoreFirst leaves behind when the hook is killed.
	if _, err := f.st.AppendAgentEvent(ctx, AgentEvent(f.id, stop("Which?"), f.clock.Now()), ""); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(question)
	pass()
	f.wantPosts("the check may still run")
	f.clock.Advance(FinishCheckLimit)
	pass()
	f.wantPosts("the check can't still run", "demo")
	pass()
	f.wantPosts("the next pass")
}

// testWaitsFromBeforeTheUpdateStayQuiet: the store's migration 9 gives a
// session that waited already a key that counts as dealt with (its own test
// checks this text). The requests it names don't notify; one held later does.
func testWaitsFromBeforeTheUpdateStayQuiet(t *testing.T) {
	f := newAlertFixture(t)
	alerts := f.hook.Alerts
	f.hook.Alerts = nil
	hold := func(tool, id string) {
		t.Helper()
		if _, err := f.hook.Permission(ctx, f.id, permission(tool, id)); err != nil {
			t.Fatal(err)
		}
	}
	f.agent(turnStarted("go"))
	hold("Bash", "r1")
	hold("Write", "r2")
	const migrated = `{"state":"blocked","reason":"permission","at":0,"requests":["r1","r2"]}`
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		s.WaitKey, s.NotifiedKey = migrated, migrated
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.hook.Alerts = alerts
	f.repeat(f.id)
	f.wantPosts("two requests held before the update")
	if _, err := Answer(ctx, f.st, f.hook.Drivers, "r1", true, "", f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.repeat(f.id)
	f.wantPosts("one of them answered")
	hold("Edit", "r3")
	f.wantPosts("a request held after the update", "demo")
}

// testSteeringNotifies: the Dispatcher's own commands notify about a wait
// their recompute leaves the session in that nobody has dealt with.
func testSteeringNotifies(t *testing.T) {
	f := newSteerFixture(t)
	notes := &fakeNotifier{}
	f.d.Alerts = newAlerts(f.st, notes, f.clock)
	f.agent(turnStarted("go"))
	// Held by hooks that didn't notify, as when they were killed.
	f.hold(permission("Bash", "r1"))
	f.hold(permission("Write", "r2"))
	if _, err := f.d.Approve(ctx, "r1"); err != nil {
		t.Fatal(err)
	}
	if got := notes.take(); len(got) != 1 || !strings.HasPrefix(got[0].body, "Wants to use Write") || got[0].click != "focus open fs-1" {
		t.Errorf("approved one of two: posted %+v, want one about the other", got)
	}
	if _, err := f.d.Deny(ctx, "r2", "no"); err != nil {
		t.Fatal(err)
	}
	if got := notes.take(); len(got) != 0 {
		t.Errorf("denied the last: posted %+v, want nothing", got)
	}
}

// testAFailedDispatchNotifiesOnce: an agent that couldn't start leaves its
// session Failed.
func testAFailedDispatchNotifiesOnce(t *testing.T) {
	f := newDispatchFixture(t)
	f.host.err = errors.New("tmux: server exited")
	notes := &fakeNotifier{}
	f.d.Alerts = newAlerts(f.st, notes, f.clock)
	out, err := f.d.Dispatch(ctx, f.request())
	if err == nil {
		t.Fatal("the dispatch succeeded")
	}
	got := notes.take()
	if len(got) != 1 || got[0].title != "demo · #7 Add the store" ||
		!strings.HasPrefix(got[0].body, "Exited (didn't start): ") || got[0].click != "focus open "+out.Session.ID {
		t.Errorf("posted %+v, want one about the failed start", got)
	}
	s, err := Recompute(ctx, f.st, f.d.Drivers, out.Session.ID, f.clock.Now())
	if err != nil {
		t.Fatal(err)
	}
	f.d.Alerts.Notify(ctx, s)
	if got := notes.take(); len(got) != 0 {
		t.Errorf("recomputed again: posted %+v", got)
	}
}

// testThePollerNotifies: a session the poller's time pass finds silent
// becomes Blocked: unclear and notifies, once.
func testThePollerNotifies(t *testing.T) {
	f := newAlertFixture(t)
	p := &Poller{Store: f.st, Drivers: f.hook.Drivers, Now: f.clock.Now, Alerts: f.hook.Alerts}
	f.prompt()
	pass := func() {
		t.Helper()
		if err := p.pollTime(ctx); err != nil {
			t.Fatal(err)
		}
	}
	pass()
	f.wantPosts("in the prompt's window")
	f.clock.Advance(rules.PromptWindow + time.Second)
	pass()
	f.wantStatus(unclear)
	if got := f.wantPosts("the window closed", "demo")[0].body; got != HintNoHooks {
		t.Errorf("body %q, want the hint", got)
	}
	pass()
	f.wantPosts("the next pass")
}

// TestAlertText is what a notification says about one session.
func TestAlertText(t *testing.T) {
	long := strings.Repeat("long ", 100)
	raw := func(w Waiting) json.RawMessage { return mustJSON(w) }
	for name, c := range map[string]struct {
		s           store.Session
		title, body string
	}{
		"question": {store.Session{TicketTitle: "Add  it\n", State: "blocked", Reason: "question", Waiting: raw(Waiting{Question: "\n  Which one?\nMore."})},
			"api · #7 Add it", "Which one?"},
		"in a ticket group": {store.Session{TicketTitle: "Add it", Repo: "acme/web", GroupID: "g1", State: "blocked", Reason: "question", Waiting: raw(Waiting{Question: "Which one?"})},
			"api · #7 in acme/web · Add it", "Which one?"},
		"in a ticket group, no title": {store.Session{Repo: "acme/web", GroupID: "g1", State: "blocked", Reason: "question", Summary: "Adds the store"},
			"api · #7 in acme/web", "Adds the store"},
		"not in a group": {store.Session{TicketTitle: "Add it", Repo: "acme/web", State: "blocked", Reason: "question", Summary: "Adds the store"},
			"api · #7 Add it", "Adds the store"},
		"a question that isn't known": {store.Session{State: "blocked", Reason: "question", Summary: "Adds the store"}, "api · #7", "Adds the store"},
		"nothing known":               {store.Session{State: "blocked", Reason: "question"}, "api · #7", "Its agent stopped and waits for you"},
		"escapes": {store.Session{TicketTitle: "a\x1b[2Jb\u202e", State: "blocked", Reason: "question", Waiting: raw(Waiting{Question: "x\x07"})},
			`api · #7 a\x1b[2Jb\u202e`, `x\x07`},
		"permission": {store.Session{State: "blocked", Reason: "permission", Waiting: raw(Waiting{Tool: "Edit", ToolInput: json.RawMessage(`{"file_path":"/a.go"}`)})},
			"api · #7", "Wants to use Edit: /a.go"},
		"permission, no tool": {store.Session{State: "blocked", Reason: "permission"}, "api · #7", "Wants to use a tool"},
		"login":               {store.Session{State: "blocked", Reason: "limit-or-login", Waiting: raw(Waiting{Limit: "login expired"})}, "api · #7", "login expired"},
		"unclear":             {store.Session{State: "blocked", Reason: "unclear", Waiting: raw(Waiting{Hint: HintPRCheckFailed})}, "api · #7", HintPRCheckFailed},
		"failed": {store.Session{State: "failed", Waiting: raw(Waiting{Exit: "didn't start"}), LastOutput: "x\nno tmux\n\n"},
			"api · #7", "Exited (didn't start): no tmux"},
		"long": {store.Session{TicketTitle: long, State: "blocked", Reason: "question", Waiting: raw(Waiting{Question: long})},
			("api · #7 " + long)[:len("·")-1+alertTitleMax-1] + "…", long[:alertMessageMax-1] + "…"},
	} {
		t.Run(name, func(t *testing.T) {
			c.s.ID, c.s.Project, c.s.TicketNumber = "s", "api", 7
			n, ok := alertFor([]store.Session{c.s}, nil)
			if !ok || n.title != c.title || n.body != c.body {
				t.Errorf("got %q, %q\nwant %q, %q", n.title, n.body, c.title, c.body)
			}
		})
	}
	if _, ok := alertFor(nil, nil); ok {
		t.Error("a notification for no session")
	}
}
