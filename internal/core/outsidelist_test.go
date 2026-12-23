package core

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
	"github.com/mayusuk/focus/internal/workspace"
)

// outsideRow stores an outside session with ID id, run by process pid, with
// set applied, and returns it.
func outsideRow(t *testing.T, st *store.Store, id string, pid int, set func(*store.OutsideSession)) store.OutsideSession {
	t.Helper()
	o, _, err := st.UpsertOutside(ctx, "claude", id, store.OutsideProcess{PID: pid, Started: t0},
		func(o *store.OutsideSession, _ store.OutsideBefore) error {
			o.State = "working"
			if set != nil {
				set(o)
			}
			return nil
		})
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// at puts an outside session in the main checkout dir.
func at(dir string) func(*store.OutsideSession) {
	return func(o *store.OutsideSession) { o.Folder, o.WorktreePath, o.CheckoutPath = dir, dir, dir }
}

// inProjects are the projects the outside sessions are in, by session ID.
func inProjects(t *testing.T, st *store.Store) map[string]string {
	t.Helper()
	rows, err := st.OutsideSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]string{}
	for _, o := range rows {
		out[o.AgentSessionID] = o.Project
	}
	return out
}

func onRepos(name string, paths ...string) config.Project {
	p := config.Project{Name: name}
	for _, path := range paths {
		p.Repos = append(p.Repos, config.Repo{Path: path})
	}
	return p
}

// TestOutsideProject matches folders to projects as the hook and Focus do
// together, on real checkouts.
func TestOutsideProject(t *testing.T) {
	root := t.TempDir()
	path := func(names ...string) string { return filepath.Join(append([]string{root}, names...)...) }
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@example.com"}, args...)...)
		cmd.Env = config.GitEnv()
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	for _, name := range []string{"shop", "shared", "stray"} {
		git("init", "--quiet", path(name))
		git("-C", path(name), "commit", "--quiet", "--allow-empty", "-m", "one")
	}
	git("-C", path("shop"), "worktree", "add", "--quiet", "-b", "side", path("elsewhere", "side"))
	git("-C", path("stray"), "worktree", "add", "--quiet", "-b", "named", path("named"))
	for _, dir := range []string{path("shop", "a", "b"), path("elsewhere", "side", "c"), path("plain")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for link, to := range map[string]string{"link": "shop", "shared-link": "shared"} {
		if err := os.Symlink(path(to), path(link)); err != nil {
			t.Fatal(err)
		}
	}
	projects := []config.Project{
		onRepos("first", path("shared-link")),
		onRepos("shop", path("shop"), path("shared")),
		onRepos("worktree", path("named")),
	}
	places := workspace.New(path("worktrees"))
	for _, c := range []struct {
		name, dir, want string
		isolation       store.Isolation
	}{
		{"the checkout", path("shop"), "shop", store.InCheckout},
		{"a subfolder", path("shop", "a", "b"), "shop", store.InCheckout},
		{"a worktree elsewhere on disk", path("elsewhere", "side"), "shop", store.InWorktree},
		{"a subfolder of that", path("elsewhere", "side", "c"), "shop", store.InWorktree},
		{"through a link", path("link"), "shop", store.InCheckout},
		{"a repo in two projects, one through a link", path("shared"), "first", store.InCheckout},
		{"a repo in no project", path("stray"), "", store.InCheckout},
		{"a worktree the config names itself", path("named"), "worktree", store.InWorktree},
		{"outside git", path("plain"), "", store.NotInGit},
	} {
		p, err := places.Place(c.dir)
		if err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		o := store.OutsideSession{Folder: c.dir, WorktreePath: p.Worktree, CheckoutPath: p.Checkout}
		if got := OutsideProject(projects, o); got != c.want {
			t.Errorf("%s: in %q, want %q (%+v)", c.name, got, c.want, p)
		}
		if got := o.Isolation(); got != c.isolation {
			t.Errorf("%s: isolation %v, want %v", c.name, got, c.isolation)
		}
	}
	// macOS's file system has no letter case, as a rule.
	if upper := path("SHOP"); config.SamePath(upper, path("shop")) {
		if got := OutsideProject([]config.Project{onRepos("shop", upper)}, store.OutsideSession{CheckoutPath: path("shop")}); got != "shop" {
			t.Errorf("in another letter case: in %q, want shop", got)
		}
	}
}

// TestAssignOutsideFollowsTheConfig: the sessions move with the projects,
// without a hook call, and stay while no config has loaded.
func TestAssignOutsideFollowsTheConfig(t *testing.T) {
	st := newStore(t)
	api, web := t.TempDir(), t.TempDir()
	outsideRow(t, st, "a", 1, at(api))
	outsideRow(t, st, "w", 2, at(web))
	p := &Poller{Store: st}
	pass := func(when, a, w string) {
		t.Helper()
		if err := p.assignOutside(ctx); err != nil {
			t.Fatal(err)
		}
		if got, want := inProjects(t, st), map[string]string{"a": a, "w": w}; !reflect.DeepEqual(got, want) {
			t.Errorf("%s: %v, want %v", when, got, want)
		}
	}
	pass("no config", "", "")
	p.SetProjects([]config.Project{onRepos("api", api)})
	pass("one project", "api", "")
	p.SetProjects([]config.Project{onRepos("api", api), onRepos("web", web)})
	pass("one added", "api", "web")
	p.SetProjects([]config.Project{onRepos("both", api, web), onRepos("web", web)})
	pass("a repo in two projects", "both", "both")
	p.SetProjects([]config.Project{onRepos("web", web)})
	pass("one taken out", "", "web")

	n, err := st.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	pass("again", "", "web")
	if after, _ := st.Changes(ctx); after != n {
		t.Errorf("a pass with nothing new moved the change counter by %d", after-n)
	}

	// A poller whose config doesn't load leaves them where they are.
	p = &Poller{Store: st}
	pass("a config that doesn't load", "", "web")
	p.SetProjects(nil)
	pass("a config with no projects", "", "")
}

// TestPollerAssignsWhileItRuns: a new row, and one whose folder changed, are
// in their project soon, and a new config counts at once.
func TestPollerAssignsWhileItRuns(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	api, web := t.TempDir(), t.TempDir()
	p := f.poller(newTracker())
	p.Configured, p.Projects = true, []config.Project{onRepos("api", api), onRepos("web", web)}
	p.Every.Outside = 20 * time.Millisecond
	if err := p.Start(ctx); err != nil {
		t.Fatal(err)
	}
	defer p.Stop()
	wait := func(want string) {
		t.Helper()
		for deadline := time.Now().Add(10 * time.Second); inProjects(t, f.st)["a"] != want; time.Sleep(5 * time.Millisecond) {
			if time.Now().After(deadline) {
				t.Fatalf("in %q, want %q", inProjects(t, f.st)["a"], want)
			}
		}
	}
	outsideRow(t, f.st, "a", 1, at(api))
	wait("api")
	outsideRow(t, f.st, "a", 1, at(web))
	wait("web")
	p.SetProjects([]config.Project{onRepos("new", web)})
	wait("new")
}

// TestCountsOutside: the projects' counts and Other sessions add up to the
// totals.
func TestCountsOutside(t *testing.T) {
	st := newStore(t)
	own := session("own", config.FinishPR)
	own.State = "failed"
	insert(t, st, own)
	for i, r := range []struct{ project, state string }{
		{"demo", "blocked"}, {"demo", "working"}, {"web", "blocked"}, {"", "blocked"}, {"", "working"}, {"", "working"},
	} {
		outsideRow(t, st, string(rune('a'+i)), i+1, func(o *store.OutsideSession) { o.Project, o.State = r.project, r.state })
	}
	got, err := Counts(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	want := Totals{Count: Count{Working: 3, Blocked: 4, Failed: 1},
		Projects: []ProjectCount{
			{Project: "demo", Count: Count{Working: 1, Blocked: 2, Failed: 1}, Sessions: 3, Outside: 2},
			{Project: "web", Count: Count{Blocked: 1}, Sessions: 1, Outside: 1},
		},
		Other: ProjectCount{Count: Count{Working: 2, Blocked: 1}, Sessions: 3, Outside: 3},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("Counts =\n%+v\nwant\n%+v", got, want)
	}
	sum := got.Other.Count
	for _, p := range got.Projects {
		sum.add(p.Count)
	}
	if sum != got.Count {
		t.Errorf("the parts add up to %+v, the totals are %+v", sum, got.Count)
	}
}

// TestPollTicketsKeepsALinkedTicketsState: a linked ticket that closes in the
// tracker shows as closed, and never comes back to the backlog.
func TestPollTicketsKeepsALinkedTicketsState(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	outsideRow(t, f.st, "a", 1, func(o *store.OutsideSession) { o.Project = "demo" })
	tr := newTracker()
	tr.set("demo", openTickets("acme/demo", 1, 2), nil)
	p := f.poller(tr, "demo", "web")
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.LinkOutside(ctx, "claude", "a", "acme/demo", 2); err != nil {
		t.Fatal(err)
	}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if got := tr.Got(); len(got) != 0 {
		t.Errorf("Get called for %v while the ticket is on the list", got)
	}

	id := tracker.TicketID{Repo: "acme/demo", Number: 2}
	tr.set("demo", openTickets("acme/demo", 1), nil)
	tr.tickets[id] = tracker.Ticket{Repo: "acme/demo", Number: 2, Title: "ticket", State: "CLOSED"}
	for range 2 {
		if err := p.pollTickets(ctx); err != nil {
			t.Fatal(err)
		}
		if tk, err := f.st.Ticket(ctx, "demo", "acme/demo", 2); err != nil || tk.State != "CLOSED" || !tk.OffList {
			t.Errorf("the linked ticket is %+v, %v; want it closed, off the list", tk, err)
		}
	}
	if got := tr.Got(); !reflect.DeepEqual(got, []tracker.TicketID{id}) {
		t.Errorf("Get called for %v, want ticket 2 once", got)
	}
	if _, err := f.st.UnlinkOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	if set, _ := f.st.Backlog(ctx, "demo"); !reflect.DeepEqual(numbersOf(set), []int{1}) {
		t.Errorf("backlog after the unlink %v, want [1]: ticket 2 is closed", numbersOf(set))
	}
	if err := p.pollTickets(ctx); err != nil {
		t.Fatal(err)
	}
	if _, err := f.st.Ticket(ctx, "demo", "acme/demo", 2); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("no row shows ticket 2 any more, and it is kept: %v", err)
	}
}

// processes answers Process from a map; an ID that isn't in it is gone.
type processes struct {
	running map[int]time.Time
	err     error
}

func (p *processes) Process(pid int) (process.Process, error) {
	if p.err != nil {
		return process.Process{}, p.err
	}
	started, ok := p.running[pid]
	if !ok {
		return process.Process{}, process.ErrGone
	}
	return process.Process{PID: pid, Started: started}, nil
}

// TestTimePassDropsEndedOutsideSessions: running, gone, and a process ID used
// again. The dropped session's ticket is back in the backlog.
func TestTimePassDropsEndedOutsideSessions(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	in := func(o *store.OutsideSession) { o.Project = "demo" }
	outsideRow(t, f.st, "running", 1, in)
	outsideRow(t, f.st, "gone", 2, in)
	outsideRow(t, f.st, "reused", 3, in)
	outsideRow(t, f.st, "unknown", 0, in)
	if err := f.st.ReplaceTickets(ctx, "demo", mine("demo", 1, 2), t0); err != nil {
		t.Fatal(err)
	}
	for id, n := range map[string]int{"running": 1, "gone": 2} {
		if _, err := f.st.LinkOutside(ctx, "claude", id, "acme/demo", n); err != nil {
			t.Fatal(err)
		}
	}
	table := &processes{running: map[int]time.Time{1: t0, 3: t0.Add(time.Minute)}, err: errors.New("operation not permitted")}
	p := f.poller(newTracker(), "demo")
	p.Processes = table

	// A failure deletes nothing, and is reported once.
	if err := p.pollTime(ctx); err == nil || !strings.Contains(err.Error(), "operation not permitted") {
		t.Errorf("a failed look-up: %v, want its error", err)
	}
	if err := p.pollTime(ctx); err != nil {
		t.Errorf("the same failure again: %v, want it said once", err)
	}
	if got := inProjects(t, f.st); len(got) != 4 {
		t.Errorf("left after a failure: %v, want all four", got)
	}

	table.err = nil
	if err := p.pollTime(ctx); err != nil {
		t.Fatal(err)
	}
	if got, want := inProjects(t, f.st), map[string]string{"running": "demo", "unknown": "demo"}; !reflect.DeepEqual(got, want) {
		t.Errorf("left %v, want %v", got, want)
	}
	if set, _ := f.st.Backlog(ctx, "demo"); !reflect.DeepEqual(numbersOf(set), []int{2}) {
		t.Errorf("backlog %v, want [2]: its session is gone", numbersOf(set))
	}

	// The failure is news again after a look-up that worked.
	table.err = errors.New("operation not permitted")
	if err := p.pollTime(ctx); err == nil {
		t.Error("a new failure isn't reported")
	}
}

func TestOutsideNeedYou(t *testing.T) {
	row := func(id, state string, since time.Duration) store.OutsideSession {
		return store.OutsideSession{Agent: "claude", AgentSessionID: id, State: state, StateSince: t0.Add(since)}
	}
	old := row("old", "blocked", 0)
	old.StateSince, old.Updated = time.Time{}, t0.Add(-time.Hour)
	got := OutsideNeedYou([]store.OutsideSession{row("b", "blocked", 2), row("w", "working", 0), row("c", "blocked", 1), row("a", "blocked", 2), old})
	var ids []string
	for _, o := range got {
		ids = append(ids, o.AgentSessionID)
	}
	if want := []string{"old", "c", "a", "b"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("order %v, want %v", ids, want)
	}
}

func TestOutsideWhere(t *testing.T) {
	t.Setenv("HOME", "/Users/dev")
	for _, c := range []struct {
		o    store.OutsideSession
		want string
	}{
		{store.OutsideSession{Terminal: "iTerm.app", TTY: "/dev/ttys004", Folder: "/Users/dev/code/shop"}, "in iTerm2 (ttys004), in ~/code/shop"},
		{store.OutsideSession{Terminal: "Apple_Terminal", TTY: "/dev/ttys001", Folder: "/srv/shop"}, "in Terminal.app (ttys001), in /srv/shop"},
		{store.OutsideSession{Terminal: "ghostty", Folder: "/Users/dev"}, "in ghostty, in ~"},
		{store.OutsideSession{Folder: "/Users/developer/x"}, "in another terminal, in /Users/developer/x"},
	} {
		if got := OutsideWhere(c.o); got != c.want {
			t.Errorf("OutsideWhere = %q, want %q", got, c.want)
		}
	}
	if got := OutsideWhere(store.OutsideSession{Terminal: "a\x1b[31mb", Folder: "/x\x1b]0;t\a"}); strings.ContainsAny(got, "\x1b\a") {
		t.Errorf("OutsideWhere kept control characters: %q", got)
	}
}

// TestSchedulerLeavesALinkedTicket: a workflow never takes a ticket linked to
// an outside session, not even once the link has ended and the ticket is back
// in the backlog, where the developer can dispatch it (Phase 4 plan decision
// 26).
func TestSchedulerLeavesALinkedTicket(t *testing.T) {
	f := newSchedFixture(t, 3)
	outsideRow(t, f.st, "a", 1, func(o *store.OutsideSession) { o.Project = "demo" })
	f.refresh("demo", mine("demo", 1, 2)...)
	if _, err := f.st.LinkOutside(ctx, "claude", "a", "acme/demo", 1); err != nil {
		t.Fatal(err)
	}
	pass := func() {
		t.Helper()
		f.refresh("demo", mine("demo", 1, 2)...)
		if err := f.s.Pass(ctx, f.current); err != nil {
			t.Fatal(err)
		}
		f.s.wg.Wait()
	}
	pass()
	pass()
	f.wantTickets("while it is linked", 2)

	if _, err := f.st.UnlinkOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	backlog := func(when string, want ...int) {
		t.Helper()
		set, err := f.st.Backlog(ctx, "demo")
		if err != nil {
			t.Fatal(err)
		}
		if got := numbersOf(set); !reflect.DeepEqual(got, append([]int{}, want...)) {
			t.Errorf("%s: backlog %v, want %v", when, got, want)
		}
		totals, err := Counts(ctx, f.st)
		if err != nil || totals.Project("demo").Backlog != len(want) {
			t.Errorf("%s: the backlog counts %d, %v; want %d", when, totals.Project("demo").Backlog, err, len(want))
		}
	}
	backlog("after the unlink", 1)
	pass()
	pass()
	f.wantTickets("after the unlink", 2)
	backlog("after more passes", 1)

	if _, err := f.d.Dispatch(ctx, DispatchRequest{Project: f.project, Origin: store.OriginFocus,
		Ticket: tracker.TicketID{Repo: "acme/demo", Number: 1}}); err != nil {
		t.Errorf("a dispatch by hand: %v", err)
	}
	// Linking the ticket that was dispatched meanwhile works, and both show.
	if _, err := f.st.LinkOutside(ctx, "claude", "a", "acme/demo", 1); err != nil {
		t.Errorf("link a dispatched ticket: %v", err)
	}
	f.wantTickets("both", 2, 1)
	rows, err := f.st.ProjectOutsideSessions(ctx, "demo")
	if err != nil || len(rows) != 1 || rows[0].TicketNumber != 1 {
		t.Errorf("outside sessions %+v, %v; want the one linked to ticket 1", rows, err)
	}
}
