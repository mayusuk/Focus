package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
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

// lifeHost is a session host whose agents run until they are stopped.
type lifeHost struct {
	steerHost
	running map[string]bool
	exitErr error
	// onStop runs in each Stop of a running agent, before it ends, onClear in
	// each Stop of one that has ended, and onStart in each Start.
	onStop, onClear func()
	onStart         func(id string)
}

func (h *lifeHost) Start(id, _ string, _ []string, _ map[string]string) (host.Target, error) {
	if h.onStart != nil {
		h.onStart(id)
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[id] = true
	return host.Target(id), nil
}

func (h *lifeHost) Exit(t host.Target) (*host.Exit, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.exitErr != nil {
		return nil, h.exitErr
	}
	if h.running[string(t)] {
		return nil, nil
	}
	return &host.Exit{Lost: true}, nil
}

func (h *lifeHost) Stop(t host.Target) error {
	switch runs := h.runs(string(t)); {
	case runs && h.onStop != nil:
		h.onStop()
	case !runs && h.onClear != nil:
		h.onClear()
	}
	if err := h.steerHost.Stop(t); err != nil {
		return err
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running[string(t)] = false
	return nil
}

func (h *lifeHost) runs(id string) bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.running[id]
}

// fakeWork is a Workspaces with one worktree and branch, which Remove takes
// away.
type fakeWork struct {
	headsOnly
	check workspace.RemovalCheck
	// removeErr fails Remove after it did what fails says.
	removeErr error
	fails     workspace.Removed
	removes   int
	merged    []string // the merged heads CheckRemoval was given
}

func (w *fakeWork) CheckRemoval(_ workspace.Worktree, mergedHead string) (workspace.RemovalCheck, error) {
	w.merged = append(w.merged, mergedHead)
	return w.check, nil
}

func (w *fakeWork) Remove(wt workspace.Worktree, withBranch bool, opts workspace.RemoveOptions) (workspace.Removed, error) {
	w.removes++
	if err := w.check.Refusal(wt, withBranch, opts.LoseCommit); err != nil {
		return workspace.Removed{}, err
	}
	done := workspace.Removed{Worktree: !w.check.WorktreeGone, Branch: withBranch && w.check.BranchHead != ""}
	if w.removeErr != nil {
		done = w.fails
	}
	w.check.WorktreeGone = w.check.WorktreeGone || done.Worktree
	if done.Branch {
		w.check.BranchHead = ""
	}
	return done, w.removeErr
}

// lifeFixture is a steerFixture whose session works on ticket 7 in a fake
// worktree, with its agent running.
type lifeFixture struct {
	*steerFixture
	host *lifeHost
	work *fakeWork
}

func newLifeFixture(t *testing.T) *lifeFixture {
	t.Helper()
	f := &lifeFixture{steerFixture: newSteerFixture(t), host: &lifeHost{running: map[string]bool{"fs-1": true}}}
	f.work = &fakeWork{headsOnly: headsOnly{heads: f.heads}, check: workspace.RemovalCheck{BranchHead: "c1"}}
	f.d.Host, f.d.Workspaces = f.host, f.work
	repo := t.TempDir()
	f.change(func(s *store.Session) { s.RepoPath, s.TicketNumber = repo, 7 })
	f.ticket(store.Ticket{Repo: "acme/demo", Number: 7, State: "OPEN"})
	f.prompt()
	f.agent(turnStarted("Work on acme/demo#7"))
	return f
}

func (f *lifeFixture) ticket(t store.Ticket) {
	f.t.Helper()
	if err := f.st.ReplaceTickets(ctx, "demo", []store.Ticket{t}, t0); err != nil {
		f.t.Fatal(err)
	}
}

func (f *lifeFixture) change(edit func(s *store.Session)) {
	f.t.Helper()
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error {
		edit(s)
		return nil
	}); err != nil {
		f.t.Fatal(err)
	}
}

// merge leaves the session Done by its merged pull request, its agent idle.
func (f *lifeFixture) merge() {
	f.t.Helper()
	f.agent(stop("Merged."))
	pr := openPRWithChecks("abc")
	pr.State = codehost.Merged
	if err := savePR(ctx, f.st, "acme/demo", "pr-#7", pr, t0, f.id); err != nil {
		f.t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		f.t.Fatal(err)
	}
	f.wantStatus(done)
}

func (f *lifeFixture) mark() {
	f.t.Helper()
	if _, err := f.d.MarkDone(ctx, f.id); err != nil {
		f.t.Fatal(err)
	}
	f.wantStatus(done)
}

// wantListed checks how many sessions the project's list has and how many
// tickets its backlog, and that the counts say the same.
func (f *lifeFixture) wantListed(sessions, backlog int) {
	f.t.Helper()
	list, err := f.st.ProjectSessions(ctx, "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	tickets, err := f.st.Backlog(ctx, "demo")
	if err != nil {
		f.t.Fatal(err)
	}
	tallies, err := f.st.Tallies(ctx)
	if err != nil {
		f.t.Fatal(err)
	}
	counted, inBacklog := 0, 0
	for _, ta := range tallies {
		inBacklog += ta.Backlog
		for _, n := range ta.States {
			counted += n
		}
	}
	if len(list) != sessions || counted != sessions {
		f.t.Errorf("%d sessions listed and %d counted, want %d", len(list), counted, sessions)
	}
	if n := len(tickets.Tickets); n != backlog || inBacklog != backlog {
		f.t.Errorf("%d tickets in the backlog and %d counted, want %d", n, inBacklog, backlog)
	}
}

func (f *lifeFixture) archive() store.Session {
	f.t.Helper()
	s, err := f.d.Archive(ctx, f.id)
	if err != nil {
		f.t.Fatalf("Archive: %v", err)
	}
	return s
}

func (f *lifeFixture) gone() bool {
	_, err := f.st.GetSession(ctx, f.id)
	return errors.Is(err, store.ErrNotFound)
}

func testArchive(t *testing.T) {
	cases := []struct {
		name  string
		setup func(f *lifeFixture)
		want  rules.Status
		flag  bool // the stopped flag
	}{
		{"Working", func(f *lifeFixture) {}, stopped, true},
		{"Blocked", func(f *lifeFixture) { f.agent(stop("Which?")) }, stopped, true},
		{"Blocked on a held permission", func(f *lifeFixture) {
			if _, err := f.hook.Permission(ctx, f.id, permission("Bash", "r1")); err != nil {
				f.t.Fatal(err)
			}
			f.wantStatus(perm)
		}, stopped, true},
		{"Done by mark", (*lifeFixture).mark, done, false},
		{"Done by merge", (*lifeFixture).merge, done, false},
		{"Working, but its pane is gone", func(f *lifeFixture) { f.host.running["fs-1"] = false }, stopped, true},
		{"Failed", func(f *lifeFixture) {
			f.host.running["fs-1"] = false
			if _, err := f.hook.PaneDied(ctx, f.id, "3", ""); err != nil {
				f.t.Fatal(err)
			}
		}, failed, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLifeFixture(t)
			c.setup(f)
			ran := f.host.runs(f.id)
			f.wantListed(1, 0)

			s := f.archive()
			if !s.Archived || s.Stopped != c.flag || s.WorktreePath == "" || s.Branch != "pr-#7" {
				t.Errorf("archived as %+v", s)
			}
			f.wantStatus(c.want)
			f.wantListed(0, 1)
			if f.host.runs(f.id) || (len(f.host.stops) == 1) != ran {
				t.Errorf("runs %v after the stops %v; ran before: %v", f.host.runs(f.id), f.host.stops, ran)
			}
			if held, err := f.st.HeldRequests(ctx, f.id); err != nil || len(held) != 0 {
				t.Errorf("still holds %v, %v", held, err)
			}
			if f.work.removes != 0 {
				t.Error("the worktree was removed")
			}

			// The agent's last event, and a second archive, change nothing.
			if c.want != failed {
				f.agent(sessionEnd())
			}
			f.archive()
			f.wantStatus(c.want)
			f.wantListed(0, 1)

			s, err := f.d.Unarchive(ctx, f.id)
			if err != nil || s.Archived {
				t.Fatalf("Unarchive: archived %v, %v", s.Archived, err)
			}
			f.wantStatus(c.want)
			f.wantListed(1, 0)
			if again, err := f.d.Unarchive(ctx, f.id); err != nil || again.Archived {
				t.Errorf("a second Unarchive: %+v, %v", again, err)
			}
		})
	}
}

func testArchiveWithAClosedTicket(t *testing.T) {
	f := newLifeFixture(t)
	f.ticket(store.Ticket{Repo: "acme/demo", Number: 7, State: "CLOSED", OffList: true})
	f.archive()
	f.wantListed(0, 0)
}

func testTicketOfTwoSessionsReturnsAfterBoth(t *testing.T) {
	f := newLifeFixture(t)
	other := session("fs-2", config.FinishPR)
	other.Host, other.TicketNumber, other.State, other.WorktreePath = config.Host, 7, "stopped", ""
	insert(t, f.st, other)
	f.archive()
	f.wantListed(1, 0)
	if _, err := f.d.Remove(ctx, "fs-2", RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	f.wantListed(0, 1)
}

func testArchiveWhenTheAgentCantBeStopped(t *testing.T) {
	boom := errors.New("tmux is stuck")
	cases := map[string]func(f *lifeFixture, err error){
		"stop":          func(f *lifeFixture, err error) { f.host.stopErr = err },
		"read the pane": func(f *lifeFixture, err error) { f.host.exitErr = err },
	}
	for name, fail := range cases {
		t.Run(name, func(t *testing.T) {
			f := newLifeFixture(t)
			fail(f, boom)
			if _, err := f.d.Archive(ctx, f.id); !errors.Is(err, boom) {
				t.Fatalf("Archive: %v, want %v", err, boom)
			}
			if f.session().Archived {
				t.Error("archived although its agent still runs")
			}
			f.wantListed(1, 0)
			fail(f, nil)
			f.archive()
			f.wantStatus(stopped)
		})
	}
}

func testLifecycleRefusesASessionElsewhere(t *testing.T) {
	f := newLifeFixture(t)
	f.change(func(s *store.Session) { s.Host = "build-box" })
	_, runs := f.d.AgentRuns(ctx, f.id)
	_, archive := f.d.Archive(ctx, f.id)
	_, check := f.d.CheckRemoval(ctx, f.id)
	_, remove := f.d.Remove(ctx, f.id, RemoveOptions{})
	_, clean := f.d.CleanUp(ctx, f.id, RemoveOptions{})
	for name, err := range map[string]error{"AgentRuns": runs, "Archive": archive, "CheckRemoval": check, "Remove": remove, "CleanUp": clean} {
		if !errors.Is(err, ErrUnreachable) {
			t.Errorf("%s: %v, want ErrUnreachable", name, err)
		}
	}
	if len(f.host.stops) != 0 || f.work.removes != 0 {
		t.Errorf("stops %v, removes %d", f.host.stops, f.work.removes)
	}
}

// testAgentRuns: it says whether an archive would stop the agent, and a pane
// that can't be read is an error, not a no.
func testAgentRuns(t *testing.T) {
	f := newLifeFixture(t)
	if runs, err := f.d.AgentRuns(ctx, f.id); err != nil || !runs {
		t.Errorf("a running agent: %v, %v", runs, err)
	}
	f.host.running["fs-1"] = false
	if runs, err := f.d.AgentRuns(ctx, f.id); err != nil || runs {
		t.Errorf("an ended agent: %v, %v", runs, err)
	}
	f.host.exitErr = errors.New("tmux: boom")
	if _, err := f.d.AgentRuns(ctx, f.id); err == nil {
		t.Error("a pane that can't be read gave no error")
	}
	if _, err := f.d.AgentRuns(ctx, "none"); !errors.Is(err, store.ErrNotFound) {
		t.Errorf("an unknown session: %v, want ErrNotFound", err)
	}
}

// testRemoveStepsFailing fails each step of a removal in turn: the row stays,
// the error says what is left, and a second Remove finishes.
func testRemoveStepsFailing(t *testing.T) {
	boom := errors.New("boom")
	mend := func(f *lifeFixture) { f.host.exitErr, f.host.stopErr, f.work.removeErr = nil, nil, nil }
	cases := []struct {
		name string
		fail func(f *lifeFixture)
		says string
	}{
		{"reading the pane", func(f *lifeFixture) { f.host.exitErr = boom }, "read its pane"},
		{"stopping the agent", func(f *lifeFixture) { f.host.stopErr = boom }, "stopping its agent"},
		{"the worktree", func(f *lifeFixture) { f.work.removeErr = boom },
			"its agent is stopped, and the session, its worktree and its branch are kept"},
		{"the branch", func(f *lifeFixture) {
			f.work.removeErr, f.work.fails = boom, workspace.Removed{Worktree: true}
		}, "its worktree is gone, but its branch pr-#7 is left"},
		{"the branch's config", func(f *lifeFixture) {
			f.work.removeErr, f.work.fails = boom, workspace.Removed{Worktree: true, Branch: true}
		}, "its worktree is gone; do it again"},
		{"closing the dead pane", func(f *lifeFixture) {
			f.host.running["fs-1"], f.host.stopErr = false, boom
		}, "closing its pane"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLifeFixture(t)
			c.fail(f)
			_, err := f.d.Remove(ctx, f.id, RemoveOptions{})
			if !errors.Is(err, boom) || !strings.Contains(err.Error(), c.says) {
				t.Fatalf("Remove: %v, want boom and %q", err, c.says)
			}
			if f.gone() {
				t.Fatal("the row is gone after a failure")
			}
			mend(f)
			if _, err := f.d.Remove(ctx, f.id, RemoveOptions{}); err != nil {
				t.Fatalf("the second Remove: %v", err)
			}
			if !f.gone() || f.host.runs(f.id) || !f.work.check.WorktreeGone || f.work.check.BranchHead != "" {
				t.Errorf("left over: row gone %v, runs %v, work %+v", f.gone(), f.host.runs(f.id), f.work.check)
			}
			f.wantListed(0, 1)
		})
	}
}

// testRemoveWhenTheRowCantBeDeleted: the store fails once all else is gone.
func testRemoveWhenTheRowCantBeDeleted(t *testing.T) {
	f := newLifeFixture(t)
	short, cancel := context.WithCancel(ctx)
	defer cancel()
	f.host.running["fs-1"] = false
	f.change(func(s *store.Session) { s.Stopped, s.State, s.Reason = true, "stopped", "" })
	f.host.onClear = cancel
	if _, err := f.d.Remove(short, f.id, RemoveOptions{}); err == nil || !strings.Contains(err.Error(), "remove it again to finish") {
		t.Fatalf("Remove: %v, want an error that says to remove it again", err)
	}
	if f.gone() || !f.work.check.WorktreeGone {
		t.Fatalf("row gone %v, worktree gone %v", f.gone(), f.work.check.WorktreeGone)
	}
	f.host.onClear = nil
	if _, err := f.d.Remove(ctx, f.id, RemoveOptions{}); err != nil || !f.gone() {
		t.Errorf("the second Remove: %v, row gone %v", err, f.gone())
	}
}

func testRemoveWithoutAWorktree(t *testing.T) {
	f := newLifeFixture(t)
	f.change(func(s *store.Session) { s.WorktreePath, s.TmuxTarget = "", "" })
	if r, err := f.d.CheckRemoval(ctx, f.id); err != nil || r.HasWorktree || !r.Running {
		t.Errorf("CheckRemoval = %+v, %v", r, err)
	}
	if _, err := f.d.Remove(ctx, f.id, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if !f.gone() || f.host.runs(f.id) || f.work.removes != 0 {
		t.Errorf("row gone %v, runs %v, workspace removals %d", f.gone(), f.host.runs(f.id), f.work.removes)
	}
}

func testRemoveWhenTheRepositoryMoved(t *testing.T) {
	f := newLifeFixture(t)
	path := filepath.Join(t.TempDir(), "moved")
	f.change(func(s *store.Session) { s.RepoPath = path })
	_, check := f.d.CheckRemoval(ctx, f.id)
	_, remove := f.d.Remove(ctx, f.id, RemoveOptions{})
	for name, err := range map[string]error{"CheckRemoval": check, "Remove": remove} {
		if !errors.Is(err, ErrRepoGone) || !strings.Contains(err.Error(), path) || !strings.Contains(err.Error(), "archive") {
			t.Errorf("%s: %v, want ErrRepoGone naming %s", name, err, path)
		}
	}
	if f.gone() || !f.host.runs(f.id) {
		t.Error("the refusal changed something")
	}
}

// testTwoRemovesAtOnce: one removes, the other finds nothing left to do.
func testTwoRemovesAtOnce(t *testing.T) {
	f := newLifeFixture(t)
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i] = f.d.Remove(ctx, f.id, RemoveOptions{})
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) || !errors.Is(errors.Join(errs...), store.ErrNotFound) {
		t.Errorf("errors %v, want one ErrNotFound", errs)
	}
	if !f.gone() || f.work.removes != 1 {
		t.Errorf("row gone %v after %d removals", f.gone(), f.work.removes)
	}
}

func testCleanUp(t *testing.T) {
	cases := []struct {
		name       string
		finish     func(f *lifeFixture)
		mergedHead string
	}{
		{"by mark", (*lifeFixture).mark, ""},
		{"by merge", (*lifeFixture).merge, "abc"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newLifeFixture(t)
			if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); !errors.Is(err, ErrNotDone) {
				t.Fatalf("CleanUp of a Working session: %v, want ErrNotDone", err)
			}
			if !f.host.runs(f.id) || f.work.removes != 0 {
				t.Fatal("the refusal changed something")
			}
			c.finish(f)
			out, err := f.d.CleanUp(ctx, f.id, RemoveOptions{})
			if err != nil {
				t.Fatalf("CleanUp: %v", err)
			}
			if s := out.Session; s.WorktreePath != "" || s.Branch != "pr-#7" || s.Stopped || !out.Work.Worktree || !out.Work.Branch {
				t.Errorf("cleaned up as %+v", out)
			}
			if f.host.runs(f.id) {
				t.Error("its agent still runs")
			}
			if got := f.work.merged[len(f.work.merged)-1]; got != c.mergedHead {
				t.Errorf("checked with the merged head %q, want %q", got, c.mergedHead)
			}

			// It stays Done and listed after the agent's late events, one of
			// which takes a prompt mark and others check the finish signal,
			// and after a poll and a restart.
			f.heads.err = errors.New("no worktree to read")
			for _, e := range []func(){
				func() { f.agent(turnStarted("typed")) },
				func() { f.agent(stop("bye")) },
				func() { f.agent(sessionEnd()) },
			} {
				e()
				f.wantStatus(done)
			}
			f.clock.Advance(time.Hour)
			p := f.poller(newTracker(), "demo")
			p.Panes = &fakePanes{}
			for name, pass := range map[string]func() error{
				"start-up":      func() error { return p.reconcile(ctx) },
				"pull requests": func() error { return p.pollPRs(ctx) },
				"time":          func() error { return p.pollTime(ctx) },
			} {
				if err := pass(); err != nil {
					t.Errorf("%s: %v", name, err)
				}
			}
			f.wantStatus(done)
			f.wantListed(1, 0)
			if _, err := Prompted(ctx, f.st, f.hook.Drivers, f.heads, f.id, f.clock.Now()); err != nil {
				t.Errorf("a prompt mark with no worktree: %v", err)
			}

			if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); !errors.Is(err, ErrCleanedUp) {
				t.Errorf("a second CleanUp: %v, want ErrCleanedUp", err)
			}
			if _, err := f.d.Remove(ctx, f.id, RemoveOptions{}); err != nil || !f.gone() {
				t.Errorf("Remove after CleanUp: %v, gone %v", err, f.gone())
			}
		})
	}
}

// Marking a stopped session done leaves it Stopped, so the refusal must not
// advise that, but removing it, which works.
func testCleanUpOfAStoppedSession(t *testing.T) {
	f := newLifeFixture(t)
	if _, err := f.d.Stop(ctx, f.id); err != nil {
		t.Fatal(err)
	}
	refused := func(when string) {
		t.Helper()
		f.wantStatus(stopped)
		if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); !errors.Is(err, ErrNotDoneStopped) {
			t.Errorf("CleanUp %s: %v, want ErrNotDoneStopped", when, err)
		}
		if f.work.removes != 0 || f.session().WorktreePath == "" {
			t.Errorf("the refusal %s changed something", when)
		}
	}
	refused("after a stop")
	if _, err := f.d.MarkDone(ctx, f.id); err != nil {
		t.Fatal(err)
	}
	refused("after a stop and a done mark")
	if _, err := f.d.Remove(ctx, f.id, RemoveOptions{}); err != nil || !f.gone() {
		t.Errorf("Remove, as the refusal advises: %v, gone %v", err, f.gone())
	}
}

// One that is Stopped only because its agent exited can be marked done, so it
// keeps that advice.
func testCleanUpAfterACleanExit(t *testing.T) {
	f := newLifeFixture(t)
	f.agent(sessionEnd())
	f.wantStatus(stopped)
	if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); !errors.Is(err, ErrNotDone) {
		t.Errorf("CleanUp: %v, want ErrNotDone", err)
	}
	f.mark()
	if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); err != nil {
		t.Errorf("CleanUp once marked done: %v", err)
	}
}

func testCleanUpFailingFinishesOnASecondTry(t *testing.T) {
	f := newLifeFixture(t)
	f.mark()
	boom := errors.New("boom")
	f.work.removeErr, f.work.fails = boom, workspace.Removed{Worktree: true}
	if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); !errors.Is(err, boom) || f.session().WorktreePath == "" {
		t.Fatalf("CleanUp: %v; worktree %q", err, f.session().WorktreePath)
	}
	f.wantStatus(done)
	f.work.removeErr = nil
	if _, err := f.d.CleanUp(ctx, f.id, RemoveOptions{}); err != nil || f.session().WorktreePath != "" {
		t.Errorf("the second CleanUp: %v; worktree %q", err, f.session().WorktreePath)
	}
}

// realLife is a dispatchFixture, on real git, whose agents run until stopped,
// with its ticket dispatched.
type realLife struct {
	*dispatchFixture
	host *lifeHost
	s    store.Session
}

func newRealLife(t *testing.T) *realLife {
	t.Helper()
	f := &realLife{dispatchFixture: newDispatchFixture(t), host: &lifeHost{running: map[string]bool{}}}
	f.d.Host = f.host
	f.s = f.dispatch(f.request()).Session
	return f
}

func (f *realLife) write(name string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.s.WorktreePath, name), []byte("x\n"), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *realLife) commit() (head string) {
	f.t.Helper()
	f.write("new.go")
	gitT(f.t, f.s.WorktreePath, "add", ".")
	gitT(f.t, f.s.WorktreePath, "commit", "--quiet", "-m", "work")
	return gitT(f.t, f.s.WorktreePath, "rev-parse", "HEAD")
}

// wantKept checks that the row, the worktree and the branch are all there.
func (f *realLife) wantKept(state string) {
	f.t.Helper()
	s, err := f.st.GetSession(ctx, f.s.ID)
	if err != nil || s.State != state {
		f.t.Errorf("the session is %q, %v; want %s", s.State, err, state)
	}
	if _, err := os.Stat(f.s.WorktreePath); err != nil {
		f.t.Errorf("the worktree: %v", err)
	}
	if !slices.Contains(f.branches(), "pr-#7") {
		f.t.Errorf("branches %v, want pr-#7 kept", f.branches())
	}
}

func testRemoveRefusesUncommittedWork(t *testing.T) {
	var un *workspace.UncommittedError
	f := newRealLife(t)
	f.write("draft.txt")
	r, err := f.d.CheckRemoval(ctx, f.s.ID)
	if err != nil || !r.Running || !r.HasWorktree || !slices.Equal(r.Work.Uncommitted, []string{"draft.txt"}) {
		t.Errorf("CheckRemoval = %+v, %v", r, err)
	}
	if _, err := f.d.Remove(ctx, f.s.ID, RemoveOptions{}); !errors.As(err, &un) {
		t.Fatalf("Remove: %v, want an UncommittedError", err)
	}
	f.wantKept("working")
	if !f.host.runs(f.s.ID) || len(f.host.stops) != 0 {
		t.Error("the agent was stopped")
	}
}

func testRemoveRefusesWhatTheAgentWritesWhileItStops(t *testing.T) {
	var un *workspace.UncommittedError
	f := newRealLife(t)
	f.host.onStop = func() { f.write("late.txt") }
	_, err := f.d.Remove(ctx, f.s.ID, RemoveOptions{})
	if !errors.As(err, &un) || !strings.Contains(err.Error(), "its agent is stopped") || !strings.Contains(err.Error(), "are kept") {
		t.Fatalf("Remove: %v, want an UncommittedError that says the agent is stopped and all is kept", err)
	}
	f.wantKept("stopped")
}

func testRemoveUnpushedCommits(t *testing.T) {
	var un *workspace.UnpushedError
	f := newRealLife(t)
	head := f.commit()
	if _, err := f.d.Remove(ctx, f.s.ID, RemoveOptions{}); !errors.As(err, &un) || un.Check.BranchHead != head || un.Check.Unpushed != 1 {
		t.Fatalf("Remove: %v, want an UnpushedError for one commit at %s", err, head)
	}
	f.wantKept("working")

	// No: the branch stays, with its commits.
	out, err := f.d.Remove(ctx, f.s.ID, RemoveOptions{KeepBranch: true})
	if err != nil || !out.Work.Worktree || out.Work.Branch {
		t.Fatalf("Remove keeping the branch: %+v, %v", out, err)
	}
	if got := gitT(t, f.dev, "rev-parse", "refs/heads/pr-#7"); got != head {
		t.Errorf("the branch is at %s, want %s", got, head)
	}
	if len(f.sessions()) != 0 || len(f.worktrees()) != 0 {
		t.Errorf("sessions %v and worktrees %v are left", f.sessions(), f.worktrees())
	}

	// The developer can dispatch the ticket again, on a branch of another name.
	req := f.request()
	req.Origin = store.OriginFocus
	f.s = f.dispatch(req).Session
	if f.s.Branch != "pr-#7-2" {
		t.Errorf("dispatched again on %s, want pr-#7-2", f.s.Branch)
	}

	// Yes: it goes too.
	head = f.commit()
	if _, err := f.d.Remove(ctx, f.s.ID, RemoveOptions{LoseCommit: head}); err != nil {
		t.Fatalf("Remove with a yes: %v", err)
	}
	if b := f.branches(); !slices.Equal(b, []string{"pr-#7"}) {
		t.Errorf("branches %v, want only the one kept", b)
	}
}

func TestDispatchAfterAnArchiveOrACleanUp(t *testing.T) {
	f := newRealLife(t)
	if _, err := f.d.Archive(ctx, f.s.ID); err != nil {
		t.Fatal(err)
	}
	f.wantKept("stopped")
	f.s = f.dispatch(f.request()).Session
	if f.s.Branch != "pr-#7-2" {
		t.Errorf("after an archive, dispatched on %s, want pr-#7-2", f.s.Branch)
	}

	// A cleaned up session's branch is gone from git, but the session still
	// finds its pull request by that name.
	if _, err := f.d.MarkDone(ctx, f.s.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.CleanUp(ctx, f.s.ID, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if b := f.branches(); !slices.Equal(b, []string{"pr-#7"}) {
		t.Fatalf("branches %v after the clean-up", b)
	}
	req := f.request()
	req.Again = true
	third := f.dispatch(req).Session
	if third.Branch != "pr-#7-3" {
		t.Errorf("after a clean-up, dispatched on %s, want pr-#7-3", third.Branch)
	}

	// The merged pull request of a removed session would make a new session
	// on a branch of that name Done.
	if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/demo", Branch: third.Branch, Number: 24,
		State: string(codehost.Merged), Merged: true, HeadSHA: f.mainHead}); err != nil {
		t.Fatal(err)
	}
	if _, err := f.d.Remove(ctx, third.ID, RemoveOptions{}); err != nil {
		t.Fatal(err)
	}
	if s := f.dispatch(req).Session; s.Branch != "pr-#7-4" {
		t.Errorf("after a remove, dispatched on %s, want pr-#7-4", s.Branch)
	}
}

// testArchiveWaitsForADispatch: a session stored but not started yet is
// archived only once its agent runs, and that agent is stopped.
func testArchiveWaitsForADispatch(t *testing.T) {
	f := &realLife{dispatchFixture: newDispatchFixture(t), host: &lifeHost{running: map[string]bool{}}}
	archived := make(chan error, 1)
	f.host.onStart = func(id string) {
		go func() {
			_, err := f.d.Archive(ctx, id)
			archived <- err
		}()
		select {
		case err := <-archived:
			t.Errorf("archived before the agent started: %v", err)
			archived <- err
		case <-time.After(50 * time.Millisecond):
		}
	}
	f.d.Host = f.host
	s := f.dispatch(f.request()).Session
	if err := <-archived; err != nil {
		t.Fatal(err)
	}
	if f.host.runs(s.ID) {
		t.Error("the agent of the archived session runs")
	}
}
