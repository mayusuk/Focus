package core

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/ghcli"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// pollTracker answers List from a per-project list or error, and Get from
// a map, counting the calls.
type pollTracker struct {
	mu       sync.Mutex
	lists    map[string][]tracker.Ticket
	listErr  map[string]error
	tickets  map[tracker.TicketID]tracker.Ticket
	getErr   error
	getErrs  map[tracker.TicketID]error // per ticket, after getErr
	listed   map[string]int
	got      []tracker.TicketID
	blocking bool // List waits for its context to end
}

func newTracker() *pollTracker {
	return &pollTracker{lists: map[string][]tracker.Ticket{}, listErr: map[string]error{},
		tickets: map[tracker.TicketID]tracker.Ticket{}, listed: map[string]int{}}
}

func (f *pollTracker) List(ctx context.Context, p config.Project) ([]tracker.Ticket, error) {
	f.mu.Lock()
	f.listed[p.Name]++
	blocking := f.blocking
	list, err := f.lists[p.Name], f.listErr[p.Name]
	f.mu.Unlock()
	if blocking {
		<-ctx.Done()
		return nil, ctx.Err()
	}
	return list, err
}

func (f *pollTracker) Get(_ context.Context, _ config.Project, id tracker.TicketID) (tracker.Ticket, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.got = append(f.got, id)
	if f.getErr != nil {
		return tracker.Ticket{}, f.getErr
	}
	if err := f.getErrs[id]; err != nil {
		return tracker.Ticket{}, err
	}
	t, ok := f.tickets[id]
	if !ok {
		return tracker.Ticket{}, errors.New("no such ticket")
	}
	return t, nil
}

func (f *pollTracker) set(project string, list []tracker.Ticket, err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.lists[project], f.listErr[project] = list, err
}

func (f *pollTracker) Listed(project string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.listed[project]
}

func (f *pollTracker) Got() []tracker.TicketID {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]tracker.TicketID(nil), f.got...)
}

func openTickets(repo string, numbers ...int) []tracker.Ticket {
	var out []tracker.Ticket
	for i, n := range numbers {
		out = append(out, tracker.Ticket{Repo: repo, Number: n, Title: "ticket", State: "OPEN", Position: i})
	}
	return out
}

// fakePanes answers Exit per target; a target it doesn't know runs.
type fakePanes struct {
	mu    sync.Mutex
	exits map[string]*PaneExit
	errs  map[string]error
	asked []string
}

func (f *fakePanes) Exit(target string) (*PaneExit, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, target)
	return f.exits[target], f.errs[target]
}

var rateLimit = &ghcli.Error{Kind: ghcli.RateLimited, Message: "GitHub's rate limit was hit"}

// poller is a Poller on the fixture's store, clock and code host.
func (f *fixture) poller(tr tracker.Tracker, projects ...string) *Poller {
	var ps []config.Project
	for _, name := range projects {
		ps = append(ps, config.Project{Name: name})
	}
	return &Poller{Store: f.st, Drivers: f.hook.Drivers, Tracker: tr, Host: f.host, Projects: ps,
		Signals: f.hook.Signals, Now: f.clock.Now}
}

func numbersOf(set store.TicketSet) []int {
	out := []int{}
	for _, t := range set.Tickets {
		out = append(out, t.Number)
	}
	return out
}

func TestPollTicketsReplacesEachProjectsSet(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 3, 1, 2), nil)
	tr.set("web", openTickets("acme/web", 9), nil)
	p := f.poller(tr, "demo", "web")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	set, err := f.st.Tickets(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := numbersOf(set); !reflect.DeepEqual(got, []int{3, 1, 2}) || set.Error != "" || set.FetchedAt.IsZero() {
		t.Errorf("demo's tickets %v, error %q, fetched %v; want [3 1 2] in order, fresh", got, set.Error, set.FetchedAt)
	}
	if set, _ := f.st.Tickets(ctx, "web"); !reflect.DeepEqual(numbersOf(set), []int{9}) {
		t.Errorf("web's tickets %v, want [9]", numbersOf(set))
	}

	tr.set("demo", openTickets("acme/demo", 4), nil)
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if set, _ := f.st.Tickets(ctx, "demo"); !reflect.DeepEqual(numbersOf(set), []int{4}) {
		t.Errorf("after the next pass, demo's tickets %v, want [4]", numbersOf(set))
	}
}

func TestPollTicketsFailureKeepsTheLastListStale(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1, 2), nil)
	tr.set("web", openTickets("acme/web", 9), nil)
	p := f.poller(tr, "demo", "web")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	fetched, _ := f.st.Tickets(ctx, "demo")

	tr.set("demo", nil, errors.New("gh: could not reach GitHub"))
	tr.set("web", openTickets("acme/web", 8), nil)
	err := p.pollTickets(ctx)
	if err == nil || !strings.Contains(err.Error(), "could not reach GitHub") {
		t.Errorf("pass error %v, want the list's", err)
	}
	set, _ := f.st.Tickets(ctx, "demo")
	if !reflect.DeepEqual(numbersOf(set), []int{1, 2}) {
		t.Errorf("tickets after a failure %v, want the last list [1 2]", numbersOf(set))
	}
	if !strings.Contains(set.Error, "could not reach GitHub") || set.FailedAt.IsZero() ||
		!set.FailedAt.After(set.FetchedAt) || !set.FetchedAt.Equal(fetched.FetchedAt) {
		t.Errorf("set after a failure: error %q, failed %v, fetched %v (was %v)", set.Error, set.FailedAt, set.FetchedAt, fetched.FetchedAt)
	}
	// Another project's failure doesn't hold web back.
	if set, _ := f.st.Tickets(ctx, "web"); !reflect.DeepEqual(numbersOf(set), []int{8}) || set.Error != "" {
		t.Errorf("web's tickets %v, error %q", numbersOf(set), set.Error)
	}

	tr.set("demo", openTickets("acme/demo", 1), nil)
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if set, _ := f.st.Tickets(ctx, "demo"); set.Error != "" || !set.FailedAt.IsZero() {
		t.Errorf("a good pass left the error: %q at %v", set.Error, set.FailedAt)
	}
}

func TestPollTicketsLeavesADispatchedTicketOutOfTheBacklog(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	s := session("fs-2", config.FinishPR)
	s.TicketNumber = 2
	insert(t, f.st, s)
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1, 2, 3), nil)
	if err := f.poller(tr, "demo").pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	// The dispatched ticket stays in the table, out of the list and count.
	if tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 2); err != nil || tk.OffList || tk.State != "OPEN" {
		t.Errorf("ticket 2 = %+v, %v; want it cached, on the list", tk, err)
	}
	backlog, err := f.st.Backlog(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if got := numbersOf(backlog); !reflect.DeepEqual(got, []int{1, 3}) {
		t.Errorf("backlog %v, want [1 3]", got)
	}
	tallies, err := f.st.Tallies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(tallies) != 1 || tallies[0].Backlog != 2 {
		t.Errorf("tallies %+v, want a backlog of 2", tallies)
	}
	if got := tr.Got(); len(got) != 0 {
		t.Errorf("Get called for %v; the session's ticket is still on the list", got)
	}
}

func TestPollTicketsShowsAClosedTicketOnItsSession(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	s := session("fs-2", config.FinishPR)
	s.TicketNumber = 2
	insert(t, f.st, s)
	f.prompt()
	f.agent(turnStarted("go"))
	f.wantStatus(working)

	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1, 2), nil)
	p := f.poller(tr, "demo")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}

	// Ticket 2 is closed: it leaves the open list, and Get says so.
	id := tracker.TicketID{Repo: "acme/demo", Number: 2}
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.tickets[id] = tracker.Ticket{Repo: "acme/demo", Number: 2, Title: "ticket", State: "CLOSED"}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 2)
	if err != nil {
		t.Fatal(err)
	}
	if tk.State != "CLOSED" || !tk.OffList {
		t.Errorf("session's ticket = %+v, want CLOSED, kept off the list", tk)
	}
	if backlog, _ := f.st.Backlog(ctx, "demo"); !reflect.DeepEqual(numbersOf(backlog), []int{1}) {
		t.Errorf("backlog %v, want [1]", numbersOf(backlog))
	}
	// The ticket's state never changes the session's.
	f.wantStatus(working)

	// One Get: the next pass keeps what it said.
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tr.Got(); !reflect.DeepEqual(got, []tracker.TicketID{id}) {
		t.Errorf("Get calls %v, want one for %v", got, id)
	}
	if tk, _ := f.st.Ticket(ctx, "demo", "acme/demo", 2); tk.State != "CLOSED" {
		t.Errorf("after the next pass, ticket 2 is %q", tk.State)
	}

	// Reopened, it is back on the list.
	tr.set("demo", openTickets("acme/demo", 1, 2), nil)
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if tk, _ := f.st.Ticket(ctx, "demo", "acme/demo", 2); tk.State != "OPEN" || tk.OffList {
		t.Errorf("reopened ticket = %+v, want OPEN on the list", tk)
	}
}

func TestPollTicketsGetFailureTriesAgain(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	s := session("fs-2", config.FinishPR)
	s.TicketNumber = 2
	insert(t, f.st, s)
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.getErr = errors.New("gh: HTTP 502")
	p := f.poller(tr, "demo")
	if err := p.pollTickets(ctx); err == nil || !strings.Contains(err.Error(), "HTTP 502") {
		t.Errorf("pass error %v, want Get's", err)
	}
	// The list itself was good, and stored.
	set, _ := f.st.Tickets(ctx, "demo")
	if !reflect.DeepEqual(numbersOf(set), []int{1}) || set.Error != "" {
		t.Errorf("tickets %v, error %q; want [1], fresh", numbersOf(set), set.Error)
	}
	tr.getErr = nil
	tr.tickets[tracker.TicketID{Repo: "acme/demo", Number: 2}] = tracker.Ticket{Repo: "acme/demo", Number: 2, State: "CLOSED"}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 2); err != nil || tk.State != "CLOSED" {
		t.Errorf("ticket 2 = %+v, %v; want CLOSED", tk, err)
	}
}

// TestPollTicketsRereadsAnOpenTicketOffTheList: a ticket that left the
// list while still open (the list is capped) is read again on each pass,
// so its closing still shows; a failed read keeps what it said (#95 F2).
func TestPollTicketsRereadsAnOpenTicketOffTheList(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	s := session("fs-2", config.FinishPR)
	s.TicketNumber = 2
	insert(t, f.st, s)
	id := tracker.TicketID{Repo: "acme/demo", Number: 2}
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.tickets[id] = tracker.Ticket{Repo: "acme/demo", Number: 2, Title: "old", State: "OPEN"}
	p := f.poller(tr, "demo")
	state := func() string {
		t.Helper()
		tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 2)
		if err != nil {
			t.Fatal(err)
		}
		if !tk.OffList {
			t.Errorf("ticket 2 = %+v, want it off the list", tk)
		}
		return tk.State
	}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "OPEN" {
		t.Fatalf("ticket 2 is %q, want OPEN", got)
	}

	// A failed read keeps the row.
	tr.getErr = errors.New("gh: HTTP 502")
	if err := p.pollTickets(ctx); err == nil {
		t.Error("a pass with a failed Get returned no error")
	}
	if got := state(); got != "OPEN" {
		t.Errorf("after a failed read ticket 2 is %q, want OPEN kept", got)
	}

	// Closed by a merged "Fixes #2": the next pass reads it again.
	tr.getErr = nil
	tr.tickets[id] = tracker.Ticket{Repo: "acme/demo", Number: 2, Title: "old", State: "CLOSED"}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := state(); got != "CLOSED" {
		t.Errorf("ticket 2 is %q after it closed, want CLOSED", got)
	}
	// Closed, it is not asked again.
	n := len(tr.Got())
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := len(tr.Got()); got != n {
		t.Errorf("a closed off-list ticket was read again (%d reads, was %d)", got, n)
	}
}

// TestPollTicketsRateLimitKeepsAnOpenTicketOffTheList: once a Get in the
// pass is rate limited, the later off-list tickets are not asked, and one
// read OPEN before keeps its row, open and off the list (#95 F2, D5).
func TestPollTicketsRateLimitKeepsAnOpenTicketOffTheList(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	for _, n := range []int{2, 3} {
		s := session(fmt.Sprintf("fs-%d", n), config.FinishPR)
		s.TicketNumber = n
		insert(t, f.st, s)
	}
	two := tracker.TicketID{Repo: "acme/demo", Number: 2}
	three := tracker.TicketID{Repo: "acme/demo", Number: 3}
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.tickets[two] = tracker.Ticket{Repo: "acme/demo", Number: 2, Title: "two", State: "OPEN"}
	tr.tickets[three] = tracker.Ticket{Repo: "acme/demo", Number: 3, Title: "three", State: "OPEN"}
	p := f.poller(tr, "demo")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tr.Got(); !reflect.DeepEqual(got, []tracker.TicketID{two, three}) {
		t.Fatalf("first pass Get calls %v, want %v", got, []tracker.TicketID{two, three})
	}

	// #2's read is rate limited: #3 is not asked, and both rows stay.
	tr.getErrs = map[tracker.TicketID]error{two: rateLimit}
	before := len(tr.Got())
	if err := p.pollTickets(ctx); !rateLimited(err) {
		t.Errorf("pass error %v, want the rate limit", err)
	}
	if got := tr.Got()[before:]; !reflect.DeepEqual(got, []tracker.TicketID{two}) {
		t.Errorf("rate-limited pass Get calls %v, want only %v", got, two)
	}
	for _, n := range []int{2, 3} {
		tk, err := f.st.Ticket(ctx, "demo", "acme/demo", n)
		if err != nil {
			t.Fatalf("ticket %d after the rate limit: %v; want its row kept", n, err)
		}
		if tk.State != "OPEN" || !tk.OffList {
			t.Errorf("ticket %d = %+v, want OPEN and off the list", n, tk)
		}
	}

	// Negative: a ticket never read before has no row to keep. A third
	// session on #4 after the limit gets none until a later pass reads it.
	s := session("fs-4", config.FinishPR)
	s.TicketNumber = 4
	insert(t, f.st, s)
	if err := p.pollTickets(ctx); !rateLimited(err) {
		t.Errorf("pass error %v, want the rate limit", err)
	}
	if tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 4); err == nil {
		t.Errorf("ticket 4 = %+v, never read; want no row", tk)
	}
}

// TestPollTicketsReadsTheTicketsOwnRepo: a session working on acme/web#7 in
// acme/api is linked to acme/web#7, whatever acme/api#7 is (#95 F1).
func TestPollTicketsReadsTheTicketsOwnRepo(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	s := session("fs-2", config.FinishPR)
	s.Repo, s.TicketRepo, s.TicketNumber = "acme/api", "acme/web", 7
	insert(t, f.st, s)
	tr := newTracker()
	// On the list: web#7 stays out of the backlog; api#7 stays in it.
	tr.set("demo", append(openTickets("acme/web", 7), openTickets("acme/api", 7)...), nil)
	p := f.poller(tr, "demo")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	backlog, err := f.st.Backlog(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	if len(backlog.Tickets) != 1 || backlog.Tickets[0].Repo != "acme/api" {
		t.Errorf("backlog %+v, want acme/api#7 only", backlog.Tickets)
	}
	if got := tr.Got(); len(got) != 0 {
		t.Errorf("Get called for %v; the ticket is on the list", got)
	}

	// Off the list: Get asks for web#7, not api#7.
	tr.set("demo", nil, nil)
	web := tracker.TicketID{Repo: "acme/web", Number: 7}
	tr.tickets[web] = tracker.Ticket{Repo: "acme/web", Number: 7, State: "CLOSED"}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tr.Got(); !reflect.DeepEqual(got, []tracker.TicketID{web}) {
		t.Errorf("Get calls %v, want %v", got, web)
	}
	if tk, err := f.st.Ticket(ctx, "demo", "acme/web", 7); err != nil || tk.State != "CLOSED" {
		t.Errorf("acme/web#7 = %+v, %v; want CLOSED", tk, err)
	}
}

func TestPollTicketsRateLimitMarksEveryProjectStale(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.set("web", openTickets("acme/web", 9), nil)
	p := f.poller(tr, "demo", "web")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	tr.set("demo", nil, rateLimit)
	err := p.pollTickets(ctx)
	if !rateLimited(err) {
		t.Errorf("pass error %v, want the rate limit", err)
	}
	if n := tr.Listed("web"); n != 1 {
		t.Errorf("web was listed %d times; after the rate limit it is not asked", n)
	}
	for _, name := range []string{"demo", "web"} {
		set, _ := f.st.Tickets(ctx, name)
		if len(set.Tickets) != 1 || !strings.Contains(set.Error, "rate limit") {
			t.Errorf("%s: tickets %v, error %q; want the last list, stale with the rate limit", name, numbersOf(set), set.Error)
		}
	}
}

func TestBackoffDoublesAndCaps(t *testing.T) {
	b := backoff{base: time.Minute, max: 10 * time.Minute}
	var got []time.Duration
	for range 6 {
		got = append(got, b.next(rateLimit))
	}
	want := []time.Duration{2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 10 * time.Minute, 10 * time.Minute, 10 * time.Minute}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("waits after rate limits %v, want %v", got, want)
	}
	if d := b.next(errors.New("gh: HTTP 502")); d != time.Minute {
		t.Errorf("wait after another error %v, want the interval", d)
	}
	b.next(rateLimit)
	if d := b.next(nil); d != time.Minute {
		t.Errorf("wait after a good pass %v, want the interval", d)
	}
	if d := b.next(rateLimit); d != 2*time.Minute {
		t.Errorf("first rate limit after a good pass waits %v, want it doubled from the interval", d)
	}
	wrapped := errors.Join(errors.New("other"), errors.New("list: "+rateLimit.Error()), rateLimit)
	if !rateLimited(wrapped) {
		t.Error("a joined rate limit is not seen")
	}
}

func TestPollPRsMergeMakesReadyForReviewDone(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	f.agent(stop("Opened the PR."))
	f.wantStatus(ready)

	merged := openPR("c1")
	merged.State = codehost.Merged
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return merged, nil }
	if err := f.poller(nil).pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(done)
	pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil || !pr.Merged || pr.State != "MERGED" {
		t.Errorf("cached PR %+v, %v; want it merged", pr, err)
	}

	// A merge is final: the branch is not asked again.
	calls := f.host.Calls()
	if err := f.poller(nil).pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	if f.host.Calls() != calls {
		t.Error("a merged branch was asked again")
	}
}

func TestPollPRsMergeLeavesAMidTurnSessionWorking(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(tool("Bash"))
	merged := openPR("c1")
	merged.State = codehost.Merged
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return merged, nil }
	if err := f.poller(nil).pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
	if s := f.session(); s.PRNumber != 12 {
		t.Errorf("session PR %d, want the link stored", s.PRNumber)
	}
	// Once the turn ends, rule 3 applies.
	f.agent(stop("Done."))
	f.wantStatus(done)
}

func TestPollPRsSettlesAFailedPRCheck(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, codehost.ErrTimeout }
	f.agent(stop("Opened the PR."))
	f.wantStatus(unclear)

	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	if err := f.poller(nil).pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(ready)
	if s := f.session(); s.PRNumber != 12 {
		t.Errorf("session PR %d, want #12", s.PRNumber)
	}
}

func TestPollPRsWithNoPRSettlesAFailedCheckAsAQuestion(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, codehost.ErrTimeout }
	f.agent(stop("Which approach?"))
	f.wantStatus(unclear)

	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, nil }
	if err := f.poller(nil).pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(question)
	pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil || pr.Error != "" || pr.Number != 0 {
		t.Errorf("cached PR %+v, %v; want an empty row without the error", pr, err)
	}
}

func TestPollPRsStoresOnlyChanges(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	p := f.poller(nil)

	// No PR and nothing cached: nothing to write.
	before, _ := f.st.Changes(ctx)
	if err := p.pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Errorf("a pass that found nothing wrote %d times", after-before)
	}

	pr := openPR("c1")
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return pr, nil }
	if err := p.pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	before, _ = f.st.Changes(ctx)
	if err := p.pollPRs(ctx); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Errorf("an unchanged PR wrote %d times", after-before)
	}

	// New checks, a new head, a review, a draft: each is a change.
	for name, change := range map[string]func(*codehost.PullRequest){
		"draft":  func(p *codehost.PullRequest) { p.Draft = !p.Draft },
		"checks": func(p *codehost.PullRequest) { p.Checks[0].Conclusion = "FAILURE" },
		"head":   func(p *codehost.PullRequest) { p.HeadSHA = "c2" },
		"review": func(p *codehost.PullRequest) { p.ReviewDecision = codehost.Approved },
	} {
		next := *pr
		next.Checks = append([]codehost.Check(nil), pr.Checks...)
		change(&next)
		pr = &next
		if err := p.pollPRs(ctx); err != nil {
			t.Fatal(err)
		}
		if after, _ := f.st.Changes(ctx); after == before {
			t.Errorf("a new %s was not stored", name)
		}
		before, _ = f.st.Changes(ctx)
	}
	cached, _ := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if cached.HeadSHA != "c2" || cached.ReviewState != "APPROVED" || !strings.Contains(string(cached.Checks), "FAILURE") || cached.Draft == openPR("c1").Draft {
		t.Errorf("cached PR %+v", cached)
	}
}

func TestPollPRsFailureKeepsTheCachedPRStale(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	other := session("fs-2", config.FinishPR)
	other.Branch = "pr-#8"
	insert(t, f.st, other)
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return openPR("c1"), nil }
	p := f.poller(nil)
	if err := p.pollPRs(ctx); err != nil {
		t.Fatal(err)
	}

	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, rateLimit }
	calls := f.host.Calls()
	if err := p.pollPRs(ctx); !rateLimited(err) {
		t.Errorf("pass error %v, want the rate limit", err)
	}
	if got := f.host.Calls() - calls; got != 1 {
		t.Errorf("%d calls after the rate limit, want 1: the rest wait", got)
	}
	for _, branch := range []string{"pr-#7", "pr-#8"} {
		pr, err := f.st.GetPR(ctx, "acme/demo", branch)
		if err != nil || pr.Number != 12 || pr.HeadSHA != "c1" || !strings.Contains(pr.Error, "rate limit") || pr.FailedAt.IsZero() {
			t.Errorf("%s: cached PR %+v, %v; want the last state, stale with the rate limit", branch, pr, err)
		}
	}
}

// TestRefreshPR: the Diff view's fetch on open reads one branch now, stores
// a change and recomputes the branch's sessions, and records a failure
// against the branch, keeping what was cached.
func TestRefreshPR(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Done for now."))
	merged := openPR("c1")
	merged.State = codehost.Merged
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return merged, nil }
	// A poller that was never started does it all the same.
	p := &Poller{Store: f.st, Drivers: f.hook.Drivers, Host: f.host, Now: f.clock.Now}
	if err := p.RefreshPR(ctx, "acme/demo", "pr-#7"); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(done)
	pr, err := f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil || pr.Number != 12 || !pr.Merged {
		t.Errorf("cached PR %+v, %v; want #12 merged", pr, err)
	}

	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return nil, rateLimit }
	if err := p.RefreshPR(ctx, "acme/demo", "pr-#7"); !rateLimited(err) {
		t.Errorf("RefreshPR error %v, want the rate limit", err)
	}
	pr, err = f.st.GetPR(ctx, "acme/demo", "pr-#7")
	if err != nil || pr.Number != 12 || !strings.Contains(pr.Error, "rate limit") {
		t.Errorf("cached PR %+v, %v; want #12, stale with the rate limit", pr, err)
	}

	if err := (&Poller{Store: f.st}).RefreshPR(ctx, "acme/demo", "pr-#7"); err == nil {
		t.Error("RefreshPR without a code host worked")
	}
	if err := p.RefreshPR(ctx, "", "pr-#7"); err == nil {
		t.Error("RefreshPR without a repo worked")
	}
}

func TestPollTimeEndsTheMidTurnWindow(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	other := session("fs-2", config.FinishPR)
	insert(t, f.st, other)
	f.prompt() // no hook call follows
	f.wantStatus(working)
	p := f.poller(nil)

	f.clock.Advance(10 * time.Second)
	if err := p.pollTime(ctx); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
	if !p.inWindow[f.id] || p.inWindow["fs-2"] {
		t.Errorf("in the window: %v, want only %s", p.inWindow, f.id)
	}

	// The machine slept past the window: the session seen in it last pass
	// is recomputed and leaves Working.
	f.clock.Advance(5 * time.Minute)
	if err := p.pollTime(ctx); err != nil {
		t.Fatal(err)
	}
	if w := f.wantStatus(unclear); w.Hint != HintNoHooks {
		t.Errorf("hint %q, want %q", w.Hint, HintNoHooks)
	}
	if len(p.inWindow) != 0 {
		t.Errorf("in the window after it closed: %v", p.inWindow)
	}
}

func TestPollTimeRecomputesOnlyTheWindow(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Which approach?"))
	f.wantStatus(question)
	before, _ := f.st.Changes(ctx)
	if err := f.poller(nil).pollTime(ctx); err != nil {
		t.Fatal(err)
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Errorf("a time pass with nothing in the window wrote %d times", after-before)
	}
}

func TestReconcileAtStartUp(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	p := f.poller(nil)
	panes := &fakePanes{exits: map[string]*PaneExit{}, errs: map[string]error{}}
	p.Panes = panes
	status3 := 3

	add := func(id string, finish config.Finish) {
		insert(t, f.st, session(id, finish))
	}
	// lost: working when the machine restarted; its pane is gone.
	add("lost", config.FinishPR)
	// running: mid-turn, still running.
	add("running", config.FinishPR)
	// crashed: its pane died with status 3 while nothing recorded it.
	add("crashed", config.FinishPR)
	// recorded: its exit is already recorded.
	add("recorded", config.FinishPR)
	// finished: done; its pane is not asked about.
	add("finished", config.FinishPR)
	// signalled: a done workflow whose agent ran focus done, then lost.
	add("signalled", config.FinishDone)
	// broken: its pane can't be read.
	add("broken", config.FinishPR)

	for _, id := range []string{"lost", "running", "crashed", "recorded", "finished", "signalled", "broken"} {
		f.id = id
		f.prompt()
		f.agent(turnStarted("go"))
	}
	f.id = "recorded"
	f.agent(sessionEnd())
	f.id = "finished"
	if _, err := f.st.UpdateSession(ctx, "finished", func(s *store.Session) error { s.Done = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, "finished", f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err := f.hook.Done(ctx, "signalled"); err != nil {
		t.Fatal(err)
	}
	panes.exits["lost"] = &PaneExit{Lost: true}
	panes.exits["crashed"] = &PaneExit{Status: &status3}
	panes.exits["recorded"] = &PaneExit{Lost: true}
	panes.exits["finished"] = &PaneExit{Lost: true}
	panes.exits["signalled"] = &PaneExit{Lost: true}
	panes.errs["broken"] = errors.New("tmux: no server")
	recordedEvents, _ := f.st.EventsSince(ctx, "recorded", time.Time{})

	err := p.reconcile(ctx)
	if err == nil || !strings.Contains(err.Error(), "no server") {
		t.Errorf("reconcile error %v, want the unreadable pane's", err)
	}

	want := map[string]rules.Status{
		"lost": stopped, "running": working, "crashed": failed, "recorded": stopped,
		"finished": done, "signalled": ready, "broken": working,
	}
	for id, st := range want {
		f.id = id
		f.wantStatus(st)
	}
	if s, _ := f.st.GetSession(ctx, "crashed"); s.LastOutput != "" {
		t.Errorf("crashed output %q; no capture was given", s.LastOutput)
	}
	if evs, _ := f.st.EventsSince(ctx, "recorded", time.Time{}); len(evs) != len(recordedEvents) {
		t.Errorf("recorded has %d events after reconcile, had %d: a second exit", len(evs), len(recordedEvents))
	}
	for _, target := range panes.asked {
		if target == "finished" {
			t.Error("a Done session's pane was asked about")
		}
	}
}

func TestReconcileRecordsALostPaneAsACleanExit(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	p := f.poller(nil)
	p.Panes = &fakePanes{exits: map[string]*PaneExit{f.id: {Lost: true}}}
	if err := p.reconcile(ctx); err != nil {
		t.Fatal(err)
	}
	evs, err := f.st.EventsSince(ctx, f.id, time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	// The exit, then the pr check a clean exit gets, as on pane-died.
	ds := decode(evs)
	if len(ds) < 2 {
		t.Fatalf("events %+v", ds)
	}
	exit, check := ds[len(ds)-2], ds[len(ds)-1]
	if exit.Kind != "exit" || exit.Details.Exit != "clean" || exit.Details.Hook != "start-up" || exit.Source != store.SourceTmux {
		t.Errorf("event %+v, want a clean exit found at start-up", exit)
	}
	if check.Kind != KindFinishCheck || check.Details.Finish != "pr" || f.host.Calls() != 1 {
		t.Errorf("event %+v after %d host calls, want one pr check", check, f.host.Calls())
	}
	f.wantStatus(stopped)
}

func TestPaneExitInTheRulesTerms(t *testing.T) {
	zero, three := 0, 3
	tests := []struct {
		name string
		e    PaneExit
		want rules.Exit
	}{
		{"lost", PaneExit{Lost: true}, rules.Exit{Kind: rules.ExitedClean}},
		{"status 0", PaneExit{Status: &zero}, rules.Exit{Kind: rules.ExitedClean}},
		{"status 3", PaneExit{Status: &three}, rules.Exit{Kind: rules.ExitedCrashed, Status: 3}},
		{"signal", PaneExit{Signal: "9"}, rules.Exit{Kind: rules.ExitedCrashed}},
		{"nothing to read", PaneExit{}, rules.Exit{Kind: rules.ExitedClean}},
	}
	for _, tt := range tests {
		if got, _ := tt.e.rules(); got != tt.want {
			t.Errorf("%s: %+v, want %+v", tt.name, got, tt.want)
		}
	}
}

// waitFor polls cond until it holds or a second passes.
func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(2 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestPollerStartRefreshStop(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	panes := &fakePanes{exits: map[string]*PaneExit{f.id: {Lost: true}}}
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	merged := openPR("c1")
	merged.State = codehost.Merged
	f.host.pr = func(context.Context) (*codehost.PullRequest, error) { return merged, nil }
	var mu sync.Mutex
	var reported []error
	p := f.poller(tr, "demo")
	p.Panes = panes
	// Long intervals: only the first pass, and Refresh, ask for tickets.
	p.Every = Intervals{Tickets: time.Hour, PRs: time.Hour, Time: time.Millisecond}
	p.Errors = func(err error) {
		mu.Lock()
		defer mu.Unlock()
		reported = append(reported, err)
	}

	baseline := runtime.NumGoroutine()
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	if err := p.Start(ctx); err == nil {
		t.Error("a second Start succeeded")
	}
	waitFor(t, "the first ticket pass", func() bool { return tr.Listed("demo") == 1 })
	waitFor(t, "the merge to be noticed", func() bool {
		s, _ := f.st.GetSession(ctx, f.id)
		return s.State == "done"
	})
	p.Refresh()
	waitFor(t, "the refresh", func() bool { return tr.Listed("demo") == 2 })
	p.Stop()

	if got := len(panes.asked); got != 1 {
		t.Errorf("panes asked %d times, want once, at start-up", got)
	}
	n := tr.Listed("demo")
	p.Refresh() // after Stop: nothing
	time.Sleep(20 * time.Millisecond)
	if tr.Listed("demo") != n {
		t.Error("the poller listed tickets after Stop")
	}
	waitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= baseline })
	mu.Lock()
	defer mu.Unlock()
	if len(reported) != 0 {
		t.Errorf("errors reported: %v", reported)
	}
	p.Stop() // twice is fine
}

func TestPollerStopCancelsACallInFlight(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	tr := newTracker()
	tr.blocking = true
	p := f.poller(tr, "demo")
	var mu sync.Mutex
	var reported []error
	p.Errors = func(err error) {
		mu.Lock()
		defer mu.Unlock()
		reported = append(reported, err)
	}
	baseline := runtime.NumGoroutine()
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the list call", func() bool { return tr.Listed("demo") == 1 })
	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop waited on a call in flight")
	}
	waitFor(t, "the goroutines to end", func() bool { return runtime.NumGoroutine() <= baseline })
	// A call cut short by Stop is no failure: nothing is marked stale.
	if set, _ := f.st.Tickets(ctx, "demo"); set.Error != "" {
		t.Errorf("Stop marked the tickets stale: %q", set.Error)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reported) != 0 {
		t.Errorf("errors reported: %v", reported)
	}

	// It starts again.
	tr.mu.Lock()
	tr.blocking = false
	tr.mu.Unlock()
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a pass after restarting", func() bool { return tr.Listed("demo") == 2 })
	p.Stop()
}

// TestPollerSetProjects: a running poller takes new projects and lists their
// tickets at once, stops listing one taken out, starts no pass for projects
// polled as before, and doesn't check the panes again.
func TestPollerSetProjects(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	panes := &fakePanes{}
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.set("web", openTickets("acme/web", 2, 3), nil)
	p := f.poller(tr, "demo")
	p.Panes = panes
	p.Every = Intervals{Tickets: time.Hour, PRs: time.Hour, Time: time.Hour}
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	waitFor(t, "the first pass", func() bool { return tr.Listed("demo") == 1 })

	p.SetProjects([]config.Project{{Name: "demo"}, {Name: "web"}})
	waitFor(t, "web's tickets", func() bool {
		set, _ := f.st.Tickets(ctx, "web")
		return len(set.Tickets) == 2
	})
	if got := tr.Listed("demo"); got != 2 {
		t.Errorf("demo listed %d times, want twice", got)
	}

	// The same projects, one with another agent, are polled as before.
	p.SetProjects([]config.Project{{Name: "demo", Agent: "codex"}, {Name: "web"}})
	time.Sleep(50 * time.Millisecond)
	if d, w := tr.Listed("demo"), tr.Listed("web"); d != 2 || w != 1 {
		t.Errorf("unchanged projects started a pass: demo listed %d times, web %d", d, w)
	}

	// A project's own change, such as another repo, does start one.
	p.SetProjects([]config.Project{{Name: "demo"}, {Name: "web", Repos: []config.Repo{{Path: "/src/web"}}}})
	waitFor(t, "a pass for web's new repo", func() bool { return tr.Listed("web") == 2 })

	p.SetProjects([]config.Project{{Name: "web", Repos: []config.Repo{{Path: "/src/web"}}}})
	waitFor(t, "a pass without demo", func() bool { return tr.Listed("web") == 3 })
	p.Refresh()
	waitFor(t, "another", func() bool { return tr.Listed("web") == 4 })
	if got := tr.Listed("demo"); got != 3 {
		t.Errorf("demo listed %d times, want 3: it was taken out", got)
	}
	panes.mu.Lock()
	defer panes.mu.Unlock()
	if got := len(panes.asked); got != 1 {
		t.Errorf("the panes were asked about %d times, want once, at start-up", got)
	}
}

// gatedTracker holds each List until the test lets it go or its context
// ends.
type gatedTracker struct {
	*pollTracker
	gate chan struct{}
}

func (g gatedTracker) List(ctx context.Context, p config.Project) ([]tracker.Ticket, error) {
	list, err := g.pollTracker.List(ctx, p)
	select {
	case <-g.gate:
		return list, err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// TestPollerSetProjectsDuringAPass: a pass that is running ends with the
// projects it started with, and one with the new projects follows; Stop
// still returns promptly while projects change.
func TestPollerSetProjectsDuringAPass(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	tr := gatedTracker{newTracker(), make(chan struct{})}
	p := f.poller(tr, "one", "two")
	p.Every = Intervals{Tickets: time.Hour, PRs: time.Hour, Time: time.Hour}
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the pass to start", func() bool { return tr.Listed("one") == 1 })
	p.SetProjects([]config.Project{{Name: "three"}})
	tr.gate <- struct{}{}
	waitFor(t, "the pass to go on to two", func() bool { return tr.Listed("two") == 1 })
	if tr.Listed("three") != 0 {
		t.Error("the running pass took the new projects")
	}
	tr.gate <- struct{}{}
	waitFor(t, "a pass with the new projects", func() bool { return tr.Listed("three") == 1 })
	if one, two := tr.Listed("one"), tr.Listed("two"); one != 1 || two != 1 {
		t.Errorf("the next pass listed the old projects: one %d times, two %d", one, two)
	}

	var changing sync.WaitGroup
	changing.Add(1)
	go func() {
		defer changing.Done()
		for i := range 200 {
			p.SetProjects([]config.Project{{Name: fmt.Sprint("p", i)}})
		}
	}()
	stopped := make(chan struct{})
	go func() {
		p.Stop()
		close(stopped)
	}()
	select {
	case <-stopped:
	case <-time.After(2 * time.Second):
		t.Fatal("Stop waited while the projects changed")
	}
	changing.Wait()
}
