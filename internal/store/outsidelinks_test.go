package store

import (
	"errors"
	"reflect"
	"testing"
	"time"
)

// inRepo stores an outside session of project p whose main checkout is /r and
// whose worktree is /r/w.
func inRepo(t *testing.T, s *Store, id, project string, pid int) {
	t.Helper()
	upsert(t, s, id, OutsideProcess{PID: pid, Started: t0}, func(o *OutsideSession) {
		o.State, o.Folder, o.WorktreePath, o.CheckoutPath, o.Project = "working", "/r/w", "/r/w", "/r", project
	})
}

func getOutsideRow(t *testing.T, s *Store, id string) OutsideSession {
	t.Helper()
	o, err := s.GetOutside(ctx, "claude", id)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

func link(t *testing.T, s *Store, id string, number int) OutsideSession {
	t.Helper()
	o, err := s.LinkOutside(ctx, "claude", id, "mayusuk/focus", number)
	if err != nil {
		t.Fatal(err)
	}
	return o
}

// wantBacklog checks project p's backlog, and that its count agrees.
func wantBacklog(t *testing.T, s *Store, when string, want ...int) {
	t.Helper()
	set, err := s.Backlog(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if got := ticketNumbers(set); !reflect.DeepEqual(got, want) {
		t.Errorf("%s: backlog %v, want %v", when, got, want)
	}
	tallies, err := s.Tallies(ctx)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, tl := range tallies {
		if tl.Project == "p" {
			n = tl.Backlog
		}
	}
	if n != len(want) {
		t.Errorf("%s: the backlog counts %d, want %d", when, n, len(want))
	}
}

func TestAssignOutside(t *testing.T) {
	s := newStore(t)
	inRepo(t, s, "a", "", 1)
	inRepo(t, s, "b", "", 2)
	if err := s.ReplaceTickets(ctx, "p", tickets(1), t0); err != nil {
		t.Fatal(err)
	}
	place := func(id, project string) OutsidePlace {
		return OutsidePlace{Agent: "claude", AgentSessionID: id, WorktreePath: "/r/w", CheckoutPath: "/r", Project: project}
	}
	stale := place("b", "p")
	stale.CheckoutPath = "/elsewhere"
	for _, c := range []struct {
		name   string
		places []OutsidePlace
		bumps  int64
		a, b   string
	}{
		{"none", nil, 0, "", ""},
		{"both at once", []OutsidePlace{place("a", "p"), place("b", "q")}, 1, "p", "q"},
		{"the same again", []OutsidePlace{place("a", "p"), place("b", "q")}, 0, "p", "q"},
		{"one that moved since", []OutsidePlace{stale}, 0, "p", "q"},
		{"one that ended", []OutsidePlace{place("gone", "p")}, 0, "p", "q"},
		{"out of every project", []OutsidePlace{place("b", "")}, 1, "p", ""},
	} {
		before := changes(t, s)
		if err := s.AssignOutside(ctx, c.places); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
		if n := changes(t, s) - before; n != c.bumps {
			t.Errorf("%s bumped the counter by %d, want %d", c.name, n, c.bumps)
		}
		if a, b := getOutsideRow(t, s, "a").Project, getOutsideRow(t, s, "b").Project; a != c.a || b != c.b {
			t.Errorf("%s: a in %q, b in %q; want %q and %q", c.name, a, b, c.a, c.b)
		}
	}

	// A link outlives an assignment to its own project, and no other.
	link(t, s, "a", 1)
	if err := s.AssignOutside(ctx, []OutsidePlace{place("a", "p")}); err != nil {
		t.Fatal(err)
	}
	if o := getOutsideRow(t, s, "a"); o.TicketNumber != 1 {
		t.Errorf("the link ended in its own project: %+v", o)
	}
	if err := s.AssignOutside(ctx, []OutsidePlace{place("a", "q")}); err != nil {
		t.Fatal(err)
	}
	if o := getOutsideRow(t, s, "a"); o.Project != "q" || o.TicketProject != "" || o.TicketRepo != "" || o.TicketNumber != 0 {
		t.Errorf("moved to q: %+v, want no link", o)
	}
	wantBacklog(t, s, "after the move", 1)
}

func TestProjectOutsideSessions(t *testing.T) {
	s := newStore(t)
	inRepo(t, s, "a", "p", 1)
	inRepo(t, s, "b", "", 2)
	inRepo(t, s, "c", "p", 3)
	for project, want := range map[string][]string{"p": {"a", "c"}, "": {"b"}, "q": nil} {
		rows, err := s.ProjectOutsideSessions(ctx, project)
		if err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, o := range rows {
			got = append(got, o.AgentSessionID)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("in %q: %v, want %v", project, got, want)
		}
	}
}

// TestLinkOutside: a linked ticket leaves the backlog and its count, and is
// back at its place once the link ends, however it does.
func TestLinkOutside(t *testing.T) {
	for name, end := range map[string]func(s *Store) error{
		"unlinked": func(s *Store) error { _, err := s.UnlinkOutside(ctx, "claude", "a"); return err },
		"the agent exits": func(s *Store) error {
			_, err := s.DeleteOutsideProcess(ctx, "claude", OutsideProcess{PID: 1, Started: t0})
			return err
		},
		"the row is deleted":  func(s *Store) error { return s.DeleteOutside(ctx, "claude", "a") },
		"linked to another":   func(s *Store) error { _, err := s.LinkOutside(ctx, "claude", "a", "mayusuk/focus", 9); return err },
		"moved to no project": func(s *Store) error { return s.AssignOutside(ctx, []OutsidePlace{{"claude", "a", "/r/w", "/r", ""}}) },
	} {
		t.Run(name, func(t *testing.T) {
			s := newStore(t)
			inRepo(t, s, "a", "p", 1)
			closed := tickets(9)[0]
			closed.OffList = true
			if err := s.ReplaceTickets(ctx, "p", append(tickets(4, 2, 3), closed), t0); err != nil {
				t.Fatal(err)
			}
			o := link(t, s, "a", 2)
			if o.TicketProject != "p" || o.TicketRepo != "mayusuk/focus" || o.TicketNumber != 2 {
				t.Errorf("linked %+v", o)
			}
			if !reflect.DeepEqual(getOutsideRow(t, s, "a"), o) {
				t.Errorf("stored %+v, returned %+v", getOutsideRow(t, s, "a"), o)
			}
			wantBacklog(t, s, "linked", 4, 3)
			if err := end(s); err != nil {
				t.Fatal(err)
			}
			wantBacklog(t, s, name, 4, 2, 3)
			// Taken for good, so that no workflow takes it.
			taken, err := s.TakenTickets(ctx)
			if err != nil || len(taken) == 0 || taken[0] != (TakenTicket{"p", "mayusuk/focus", 2}) {
				t.Errorf("taken %v, %v; want ticket 2", taken, err)
			}
		})
	}
}

// TestLinkOutsideWithAnotherSession: a ticket that something else works on
// stays out of the backlog when a link to it ends, and the other way round.
func TestLinkOutsideWithAnotherSession(t *testing.T) {
	s := newStore(t)
	inRepo(t, s, "a", "p", 1)
	inRepo(t, s, "b", "p", 2)
	if err := s.ReplaceTickets(ctx, "p", tickets(1, 2), t0); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSession(ctx, Session{ID: "own", Project: "p", Repo: "mayusuk/focus", TicketNumber: 1}); err != nil {
		t.Fatal(err)
	}
	link(t, s, "a", 1)
	link(t, s, "b", 1)
	wantBacklog(t, s, "all three", 2)
	if _, err := s.UnlinkOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	wantBacklog(t, s, "one link and Focus's session", 2)
	if _, err := s.UnlinkOutside(ctx, "claude", "b"); err != nil {
		t.Fatal(err)
	}
	wantBacklog(t, s, "Focus's session", 2)
	link(t, s, "a", 1)
	if err := s.DeleteSession(ctx, "own"); err != nil {
		t.Fatal(err)
	}
	wantBacklog(t, s, "one link", 2)
	if err := s.DeleteOutside(ctx, "claude", "a"); err != nil {
		t.Fatal(err)
	}
	wantBacklog(t, s, "nothing left", 1, 2)
}

func TestLinkOutsideRefusals(t *testing.T) {
	s := newStore(t)
	inRepo(t, s, "a", "p", 1)
	inRepo(t, s, "other", "", 2)
	if err := s.ReplaceTickets(ctx, "p", tickets(1), t0); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceTickets(ctx, "q", []Ticket{{Repo: "acme/q", Number: 5}}, t0); err != nil {
		t.Fatal(err)
	}
	before := changes(t, s)
	for _, c := range []struct {
		name, id, repo string
		number         int
		want           error
	}{
		{"a session in no project", "other", "mayusuk/focus", 1, ErrNoProject},
		{"a session that ended", "gone", "mayusuk/focus", 1, ErrNotFound},
		{"another project's ticket", "a", "acme/q", 5, ErrNotFound},
		{"no such number", "a", "mayusuk/focus", 5, ErrNotFound},
		{"no number", "a", "mayusuk/focus", 0, ErrNotFound},
	} {
		if _, err := s.LinkOutside(ctx, "claude", c.id, c.repo, c.number); !errors.Is(err, c.want) {
			t.Errorf("%s: %v, want %v", c.name, err, c.want)
		}
	}
	if _, err := s.UnlinkOutside(ctx, "claude", "gone"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unlink a session that ended: %v, want ErrNotFound", err)
	}
	if o, err := s.UnlinkOutside(ctx, "claude", "a"); err != nil || o.AgentSessionID != "a" {
		t.Errorf("unlink without a link: %+v, %v", o, err)
	}
	if n := changes(t, s) - before; n != 0 {
		t.Errorf("calls that change nothing moved the counter by %d", n)
	}
	if taken, _ := s.TakenTickets(ctx); len(taken) != 0 {
		t.Errorf("taken %v after refusals", taken)
	}

	// GitHub's repo names have no letter case; the link has the cache's.
	if o, err := s.LinkOutside(ctx, "claude", "a", "Mayusuk/Focus", 1); err != nil || o.TicketRepo != "mayusuk/focus" {
		t.Errorf("linked in another case: %+v, %v", o, err)
	}
	wantBacklog(t, s, "linked in another case")
	before = changes(t, s)
	link(t, s, "a", 1)
	if n := changes(t, s) - before; n != 0 {
		t.Errorf("the same link again moved the counter by %d", n)
	}
}

// TestReplacedOutsideSessionKeepsItsPlace: after /clear the new session is in
// the old one's project, with its link, and doesn't pass through Other
// sessions. One that is in another project already keeps that, without the link.
func TestReplacedOutsideSessionKeepsItsPlace(t *testing.T) {
	s := newStore(t)
	if err := s.ReplaceTickets(ctx, "p", tickets(1), t0); err != nil {
		t.Fatal(err)
	}
	p := OutsideProcess{PID: 1, Started: t0}
	inRepo(t, s, "old", "p", 1)
	link(t, s, "old", 1)
	if o, _ := upsert(t, s, "new", p, nil); o.Project != "p" || o.TicketProject != "p" || o.TicketNumber != 1 {
		t.Errorf("the new session %+v, want the old one's project and link", o)
	}
	inRepo(t, s, "elsewhere", "q", 2)
	if o, _ := upsert(t, s, "elsewhere", p, nil); o.Project != "q" || o.TicketNumber != 0 {
		t.Errorf("a session of q %+v, want no ticket of p", o)
	}
}

func TestTalliesOutside(t *testing.T) {
	s := newStore(t)
	for i, r := range []struct{ project, state string }{
		{"p", "working"}, {"p", "blocked"}, {"p", "blocked"}, {"", "blocked"}, {"only", "working"},
	} {
		upsert(t, s, string(rune('a'+i)), OutsideProcess{PID: i + 1, Started: t0}, func(o *OutsideSession) {
			o.Project, o.State = r.project, r.state
		})
	}
	if _, err := s.InsertSession(ctx, Session{ID: "own", Project: "p", Repo: "r", State: "blocked"}); err != nil {
		t.Fatal(err)
	}
	got, err := s.Tallies(ctx)
	want := []Tally{
		{Project: "", States: map[string]int{}, Outside: map[string]int{"blocked": 1}},
		{Project: "only", States: map[string]int{}, Outside: map[string]int{"working": 1}},
		{Project: "p", States: map[string]int{"blocked": 1}, Outside: map[string]int{"working": 1, "blocked": 2}},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Tallies = %+v, %v\nwant %+v", got, err, want)
	}
}

func TestOutsideIsolation(t *testing.T) {
	for _, c := range []struct {
		worktree, checkout string
		want               Isolation
	}{
		{"", "", NotInGit},
		{"/r", "/r", InCheckout},
		{"/w", "/r", InWorktree},
	} {
		if got := (OutsideSession{WorktreePath: c.worktree, CheckoutPath: c.checkout}).Isolation(); got != c.want {
			t.Errorf("worktree %q of %q: %v, want %v", c.worktree, c.checkout, got, c.want)
		}
	}
}

// TestAssignOutsideKeepsTheState: assigning is no change of state.
func TestAssignOutsideKeepsTheState(t *testing.T) {
	s := newStore(t)
	inRepo(t, s, "a", "", 1)
	was := getOutsideRow(t, s, "a")
	s.now = func() time.Time { return t0.Add(time.Hour) }
	if err := s.AssignOutside(ctx, []OutsidePlace{{"claude", "a", "/r/w", "/r", "p"}}); err != nil {
		t.Fatal(err)
	}
	was.Project, was.Updated = "p", t0.Add(time.Hour)
	if got := getOutsideRow(t, s, "a"); !reflect.DeepEqual(got, was) {
		t.Errorf("assigned %+v\nwant %+v", got, was)
	}
}
