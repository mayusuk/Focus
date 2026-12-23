package store

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"reflect"
	"testing"
	"time"
)

var ctx = context.Background()

func fullSession() Session {
	return Session{
		ID: "f-1", Project: "focus", RepoPath: "/src/focus", Repo: "mayusuk/focus", TicketRepo: "mayusuk/specs",
		TicketNumber: 40, TicketTitle: "SQLite store", GroupID: "g-1",
		Agent: "claude", Model: "opus", AgentSessionID: "a-1", Origin: OriginWorkflow, Workflow: "ship",
		Host: "tmux", TmuxTarget: "focus:1", WorktreePath: "/wt/focus/pr-40", Branch: "pr-40", BaseBranch: "main",
		State: "working", Reason: "mid-turn", StateSince: t0.Add(-30 * time.Minute), LastOutput: "running tests", Summary: "builds the store",
		PromptMark: PromptMark{At: t0.Add(-time.Minute), PushedHead: "abc", LocalHead: "def"},
		PRNumber:   41, PRURL: "https://github.com/mayusuk/focus/pull/41",
		Stopped: true, Done: true, Archived: false,
		WaitKey: "w-2", NotifiedKey: "w-1", NotifiedAt: t0.Add(-2 * time.Minute),
		Created: t0.Add(-time.Hour), Updated: t0.Add(-time.Hour),
	}
}

func TestSessionRoundTrip(t *testing.T) {
	s := newStore(t)
	want := fullSession()
	got, err := s.InsertSession(ctx, want)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("InsertSession returned\n%+v\nwant\n%+v", got, want)
	}
	read, err := s.GetSession(ctx, want.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, want) {
		t.Errorf("GetSession =\n%+v\nwant\n%+v", read, want)
	}
}

func TestInsertSessionDefaults(t *testing.T) {
	s := newStore(t)
	got, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"})
	if err != nil {
		t.Fatal(err)
	}
	if got.Origin != OriginFocus || !got.Created.Equal(t0) || !got.Updated.Equal(t0) || got.GroupID != "" {
		t.Errorf("defaults: %+v", got)
	}
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); err == nil {
		t.Error("inserting a duplicate ID succeeded")
	}
	if _, err := s.InsertSession(ctx, Session{Project: "p"}); err == nil {
		t.Error("inserting a session without an ID succeeded")
	}
}

func TestUpdateSession(t *testing.T) {
	s := newStore(t)
	orig := fullSession()
	if _, err := s.InsertSession(ctx, orig); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(time.Minute)
	s.now = func() time.Time { return later }
	got, err := s.UpdateSession(ctx, orig.ID, func(ss *Session) error {
		ss.State, ss.Reason = "blocked", "question"
		ss.GroupID = ""
		ss.ID = "ignored"
		ss.Created = time.Time{}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	want := orig
	want.State, want.Reason, want.GroupID, want.Updated = "blocked", "question", "", later
	// The state changed, so it has been in it since the write.
	want.StateSince = later
	if !reflect.DeepEqual(got, want) {
		t.Errorf("UpdateSession returned\n%+v\nwant\n%+v", got, want)
	}
	read, err := s.GetSession(ctx, orig.ID)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(read, want) {
		t.Errorf("after UpdateSession, GetSession =\n%+v\nwant\n%+v", read, want)
	}

	if _, err := s.UpdateSession(ctx, "missing", func(*Session) error { return nil }); !errors.Is(err, ErrNotFound) {
		t.Errorf("UpdateSession of a missing session: err = %v, want ErrNotFound", err)
	}
	boom := errors.New("boom")
	if _, err := s.UpdateSession(ctx, orig.ID, func(ss *Session) error { ss.State = "x"; return boom }); !errors.Is(err, boom) {
		t.Errorf("UpdateSession with a failing change: err = %v, want boom", err)
	}
	if read, _ := s.GetSession(ctx, orig.ID); read.State != "blocked" {
		t.Errorf("a failed change was written: state %q", read.State)
	}
}

// StateSince starts at Created, moves when the state changes and only
// then, and a write may set it itself.
func TestStateSince(t *testing.T) {
	s := newStore(t)
	created := t0.Add(-time.Hour)
	got, err := s.InsertSession(ctx, Session{ID: "a", Project: "p", State: "working", Created: created})
	if err != nil {
		t.Fatal(err)
	}
	if !got.StateSince.Equal(created) {
		t.Errorf("StateSince of a new session = %v, want its creation %v", got.StateSince, created)
	}
	if got, _ := s.InsertSession(ctx, Session{ID: "b", Project: "p"}); !got.StateSince.IsZero() {
		t.Errorf("StateSince of a session with no state = %v, want zero", got.StateSince)
	}

	at := func(d time.Duration) { s.now = func() time.Time { return t0.Add(d) } }
	since := func(want time.Time, what string) {
		t.Helper()
		read, err := s.GetSession(ctx, "a")
		if err != nil {
			t.Fatal(err)
		}
		if !read.StateSince.Equal(want) {
			t.Errorf("%s: StateSince = %v, want %v", what, read.StateSince, want)
		}
	}
	at(time.Minute)
	s.UpdateSession(ctx, "a", func(ss *Session) error { ss.Summary = "reads the code"; return nil })
	since(created, "after a write that keeps the state")
	s.UpdateSession(ctx, "a", func(ss *Session) error { ss.State, ss.Reason = "blocked", "question"; return nil })
	since(t0.Add(time.Minute), "after the state changed")
	at(2 * time.Minute)
	s.UpdateSession(ctx, "a", func(ss *Session) error { ss.Reason = "permission"; return nil })
	since(t0.Add(time.Minute), "after only the reason changed")

	at(3 * time.Minute)
	_, changed, err := s.UpdateSessionReading(ctx, "a", func(_ Reader, ss *Session) error { ss.State = "working"; return nil })
	if err != nil || !changed {
		t.Fatalf("UpdateSessionReading = %v, %v", changed, err)
	}
	since(t0.Add(3*time.Minute), "after a recompute changed the state")
	_, changed, _ = s.UpdateSessionReading(ctx, "a", func(_ Reader, ss *Session) error { return nil })
	if changed {
		t.Error("a recompute that changed nothing wrote")
	}
	since(t0.Add(3*time.Minute), "after a recompute that changed nothing")

	set := t0.Add(-5 * time.Hour)
	s.UpdateSession(ctx, "a", func(ss *Session) error { ss.State, ss.StateSince = "failed", set; return nil })
	since(set, "after a write that set it")
}

func TestGetSessionNotFound(t *testing.T) {
	s := newStore(t)
	if _, err := s.GetSession(ctx, "nope"); !errors.Is(err, ErrNotFound) {
		t.Errorf("err = %v, want ErrNotFound", err)
	}
}

func TestProjectSessions(t *testing.T) {
	s := newStore(t)
	for i, ss := range []Session{
		{ID: "b", Project: "p", Created: t0.Add(2 * time.Second)},
		{ID: "a", Project: "p", Created: t0.Add(1 * time.Second)},
		{ID: "archived", Project: "p", Archived: true, Created: t0},
		{ID: "other", Project: "q", Created: t0},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	got, err := s.ProjectSessions(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ss := range got {
		ids = append(ids, ss.ID)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ProjectSessions(p) = %v, want %v", ids, want)
	}
	if got, err := s.ProjectSessions(ctx, "none"); err != nil || len(got) != 0 {
		t.Errorf("ProjectSessions(none) = %v, %v; want empty", got, err)
	}
}

func TestActiveSessions(t *testing.T) {
	s := newStore(t)
	for i, ss := range []Session{
		{ID: "b", Project: "q", Created: t0.Add(2 * time.Second)},
		{ID: "a", Project: "p", Created: t0.Add(1 * time.Second)},
		{ID: "archived", Project: "p", Archived: true, Created: t0},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatalf("insert %d: %v", i, err)
		}
	}
	got, err := s.ActiveSessions(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, ss := range got {
		ids = append(ids, ss.ID)
	}
	if want := []string{"a", "b"}; !reflect.DeepEqual(ids, want) {
		t.Errorf("ActiveSessions = %v, want %v", ids, want)
	}
}

func TestEvents(t *testing.T) {
	s := newStore(t)
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertSession(ctx, Session{ID: "other", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	add := func(e Event) int64 {
		t.Helper()
		id, err := s.AppendEvent(ctx, e)
		if err != nil {
			t.Fatalf("AppendEvent(%+v): %v", e, err)
		}
		return id
	}
	id1 := add(Event{Session: "s", Time: t0.Add(-time.Second), Source: SourceAgent, Kind: "UserPromptSubmit", Details: json.RawMessage(`{"prompt":"go"}`)})
	id2 := add(Event{Session: "s", Time: t0, Source: SourceTmux, Kind: "pane-died", Details: json.RawMessage(`{"status":1}`)})
	id3 := add(Event{Session: "s", Source: SourceFocus, Kind: "stop"}) // time defaults to now (t0), details to {}
	add(Event{Session: "other", Time: t0, Source: SourceFocus, Kind: "prompt"})
	if !(id1 < id2 && id2 < id3) {
		t.Errorf("event IDs not increasing: %d %d %d", id1, id2, id3)
	}

	all, err := s.EventsSince(ctx, "s", time.Time{})
	if err != nil {
		t.Fatal(err)
	}
	want := []Event{
		{ID: id1, Session: "s", Time: t0.Add(-time.Second), Source: SourceAgent, Kind: "UserPromptSubmit", Details: json.RawMessage(`{"prompt":"go"}`)},
		{ID: id2, Session: "s", Time: t0, Source: SourceTmux, Kind: "pane-died", Details: json.RawMessage(`{"status":1}`)},
		{ID: id3, Session: "s", Time: t0, Source: SourceFocus, Kind: "stop", Details: json.RawMessage(`{}`)},
	}
	if !reflect.DeepEqual(all, want) {
		t.Errorf("EventsSince(zero) =\n%+v\nwant\n%+v", all, want)
	}
	since, err := s.EventsSince(ctx, "s", t0)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(since, want[1:]) {
		t.Errorf("EventsSince(t0) =\n%+v\nwant (at or after t0)\n%+v", since, want[1:])
	}
	if after, err := s.EventsSince(ctx, "s", t0.Add(time.Nanosecond)); err != nil || len(after) != 0 {
		t.Errorf("EventsSince(t0+1ns) = %v, %v; want none", after, err)
	}
}

func TestAppendEventRejects(t *testing.T) {
	s := newStore(t)
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	for name, e := range map[string]Event{
		"unknown source":  {Session: "s", Source: "screen", Kind: "k"},
		"no kind":         {Session: "s", Source: SourceAgent},
		"bad JSON":        {Session: "s", Source: SourceAgent, Kind: "k", Details: json.RawMessage(`{`)},
		"unknown session": {Session: "ghost", Source: SourceAgent, Kind: "k"},
	} {
		if _, err := s.AppendEvent(ctx, e); err == nil {
			t.Errorf("%s: AppendEvent succeeded, want an error", name)
		}
	}
	if got := changes(t, s); got != 1 {
		t.Errorf("Changes = %d after rejected events, want 1 (the session insert)", got)
	}
}

func tickets(numbers ...int) []Ticket {
	var out []Ticket
	for _, n := range numbers {
		out = append(out, Ticket{
			Repo: "mayusuk/focus", Number: n, Title: "t" + string(rune('0'+n)), Body: "b", Author: "mayusuk",
			Labels: []string{"feature"}, State: "open", URL: "https://example.com/" + string(rune('0'+n)),
			Created: t0.Add(-time.Duration(n) * time.Hour),
		})
	}
	return out
}

func ticketNumbers(set TicketSet) []int {
	var out []int
	for _, t := range set.Tickets {
		out = append(out, t.Number)
	}
	return out
}

func TestReplaceTickets(t *testing.T) {
	s := newStore(t)
	fetched := t0.Add(-time.Minute)
	if err := s.ReplaceTickets(ctx, "p", tickets(3, 1, 2), fetched); err != nil {
		t.Fatal(err)
	}
	if err := s.ReplaceTickets(ctx, "q", tickets(9), fetched); err != nil {
		t.Fatal(err)
	}
	set, err := s.Tickets(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if got, want := ticketNumbers(set), []int{3, 1, 2}; !reflect.DeepEqual(got, want) {
		t.Errorf("tickets in order %v, want board order %v", got, want)
	}
	first := set.Tickets[0]
	want := tickets(3)[0]
	want.Project, want.Position, want.FetchedAt, want.Assignees = "p", 0, fetched, []string{}
	if !reflect.DeepEqual(first, want) {
		t.Errorf("first ticket =\n%+v\nwant\n%+v", first, want)
	}
	if !set.FetchedAt.Equal(fetched) || set.Error != "" || !set.FailedAt.IsZero() {
		t.Errorf("set freshness: fetched %v, error %q, failed %v", set.FetchedAt, set.Error, set.FailedAt)
	}

	// A new set replaces the old one, and leaves other projects alone.
	if err := s.ReplaceTickets(ctx, "p", tickets(2), t0); err != nil {
		t.Fatal(err)
	}
	if set, _ := s.Tickets(ctx, "p"); !reflect.DeepEqual(ticketNumbers(set), []int{2}) || set.Tickets[0].Position != 0 {
		t.Errorf("after replacing: %v", ticketNumbers(set))
	}
	if set, _ := s.Tickets(ctx, "q"); !reflect.DeepEqual(ticketNumbers(set), []int{9}) {
		t.Errorf("project q changed: %v", ticketNumbers(set))
	}

	// A set that fails halfway (a ticket of another project) writes nothing.
	bad := append(tickets(5), Ticket{Project: "q", Repo: "r", Number: 6})
	if err := s.ReplaceTickets(ctx, "p", bad, t0); err == nil {
		t.Error("ReplaceTickets with another project's ticket succeeded")
	}
	if set, _ := s.Tickets(ctx, "p"); !reflect.DeepEqual(ticketNumbers(set), []int{2}) {
		t.Errorf("a failed replace changed the set: %v", ticketNumbers(set))
	}
}

func TestFailedTicketRefreshKeepsTickets(t *testing.T) {
	s := newStore(t)
	fetched := t0.Add(-time.Hour)
	if err := s.ReplaceTickets(ctx, "p", tickets(1, 2), fetched); err != nil {
		t.Fatal(err)
	}
	failed := t0.Add(-time.Minute)
	if err := s.RecordTicketError(ctx, "p", "gh: HTTP 502", failed); err != nil {
		t.Fatal(err)
	}
	set, err := s.Tickets(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if got := ticketNumbers(set); !reflect.DeepEqual(got, []int{1, 2}) {
		t.Errorf("tickets after a failed refresh = %v, want the old set [1 2]", got)
	}
	if set.Error != "gh: HTTP 502" || !set.FailedAt.Equal(failed) || !set.FetchedAt.Equal(fetched) {
		t.Errorf("set after failure: error %q, failed %v, fetched %v", set.Error, set.FailedAt, set.FetchedAt)
	}
	for _, tk := range set.Tickets {
		if tk.Error != "gh: HTTP 502" || !tk.FetchedAt.Equal(fetched) {
			t.Errorf("ticket %d: error %q, fetched %v", tk.Number, tk.Error, tk.FetchedAt)
		}
	}

	// The next good refresh clears the error.
	if err := s.ReplaceTickets(ctx, "p", tickets(1), t0); err != nil {
		t.Fatal(err)
	}
	set, _ = s.Tickets(ctx, "p")
	if set.Error != "" || !set.FailedAt.IsZero() || !set.FetchedAt.Equal(t0) || set.Tickets[0].Error != "" {
		t.Errorf("after a good refresh: %+v", set)
	}
}

func TestFailedFirstTicketRefreshIsRecorded(t *testing.T) {
	s := newStore(t)
	if err := s.RecordTicketError(ctx, "p", "gh: not logged in", time.Time{}); err != nil {
		t.Fatal(err)
	}
	set, err := s.Tickets(ctx, "p")
	if err != nil {
		t.Fatal(err)
	}
	if len(set.Tickets) != 0 || set.Error != "gh: not logged in" || !set.FailedAt.Equal(t0) || !set.FetchedAt.IsZero() {
		t.Errorf("set = %+v, want no tickets and the error at t0", set)
	}
	if set, err := s.Tickets(ctx, "never"); err != nil || len(set.Tickets) != 0 || set.Error != "" {
		t.Errorf("Tickets of an unknown project = %+v, %v", set, err)
	}
}

// TestTicketSetReadsOneSnapshot commits a refresh, from another Store on the
// same file, between a reader's read of the set's freshness and its read of
// the tickets. The reader must see the set as it was before that write, not
// the old error over the new tickets or the reverse. Its next read sees the
// write.
func TestTicketSetReadsOneSnapshot(t *testing.T) {
	readers := []struct {
		name string
		read func(*Store) (TicketSet, error)
	}{
		{"Tickets", func(s *Store) (TicketSet, error) { return s.Tickets(ctx, "p") }},
		{"Backlog", func(s *Store) (TicketSet, error) { return s.Backlog(ctx, "p") }},
	}
	writes := []struct {
		name string
		// setup leaves the project's set as the reader first sees it.
		setup func(*Store) error
		// write is the refresh that commits between the reader's reads.
		write func(*Store) error
	}{
		{
			name: "a good refresh after a failed one",
			setup: func(s *Store) error {
				if err := s.ReplaceTickets(ctx, "p", tickets(1, 2), t0.Add(-time.Hour)); err != nil {
					return err
				}
				return s.RecordTicketError(ctx, "p", "rate limited", t0.Add(-time.Minute))
			},
			write: func(s *Store) error { return s.ReplaceTickets(ctx, "p", tickets(3), t0) },
		},
		{
			name:  "a failed refresh after a good one",
			setup: func(s *Store) error { return s.ReplaceTickets(ctx, "p", tickets(1, 2), t0.Add(-time.Hour)) },
			write: func(s *Store) error { return s.RecordTicketError(ctx, "p", "rate limited", t0) },
		},
	}
	for _, r := range readers {
		for _, w := range writes {
			t.Run(r.name+"/"+w.name, func(t *testing.T) {
				path := filepath.Join(t.TempDir(), "focus.db")
				reader, writer := open(t, path), open(t, path)
				if err := w.setup(writer); err != nil {
					t.Fatal(err)
				}
				before, err := r.read(reader)
				if err != nil {
					t.Fatal(err)
				}

				calls := 0
				var writeErr error
				reader.betweenReads = func() {
					calls++
					writeErr = w.write(writer)
				}
				during, err := r.read(reader)
				reader.betweenReads = nil
				if err != nil {
					t.Fatal(err)
				}
				if calls != 1 || writeErr != nil {
					t.Fatalf("the write between the reads ran %d times, error %v; want once, no error", calls, writeErr)
				}
				if !reflect.DeepEqual(during, before) {
					t.Errorf("a write between the reads showed in the result:\n got %+v\nwant %+v (the set before it)", during, before)
				}

				after, err := r.read(reader)
				if err != nil {
					t.Fatal(err)
				}
				if reflect.DeepEqual(after, before) {
					t.Errorf("the next read missed the write: %+v", after)
				}
				for _, tk := range after.Tickets {
					if tk.Error != after.Error {
						t.Errorf("after the write, ticket %d's error %q differs from the set's %q", tk.Number, tk.Error, after.Error)
					}
				}
			})
		}
	}
}

func TestPullRequests(t *testing.T) {
	s := newStore(t)
	if _, err := s.GetPR(ctx, "o/r", "pr-1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetPR of nothing: err = %v, want ErrNotFound", err)
	}
	pr := PullRequest{
		Repo: "o/r", Branch: "pr-1", Number: 7, URL: "https://x/7", State: "OPEN", Draft: true, HeadSHA: "abc",
		Checks: json.RawMessage(`[{"name":"test","state":"SUCCESS"}]`), ReviewState: "APPROVED",
		FetchedAt: t0.Add(-time.Minute),
	}
	if err := s.UpsertPR(ctx, pr); err != nil {
		t.Fatal(err)
	}
	got, err := s.GetPR(ctx, "o/r", "pr-1")
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, pr) {
		t.Errorf("GetPR =\n%+v\nwant\n%+v", got, pr)
	}

	// A failed fetch keeps the cached state.
	if err := s.RecordPRError(ctx, "o/r", "pr-1", "gh: timeout", t0); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetPR(ctx, "o/r", "pr-1")
	want := pr
	want.Error, want.FailedAt = "gh: timeout", t0
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after a failed fetch =\n%+v\nwant\n%+v", got, want)
	}

	// The next upsert replaces the state and clears the error.
	pr2 := PullRequest{Repo: "o/r", Branch: "pr-1", Number: 7, State: "MERGED", Merged: true, HeadSHA: "def"}
	if err := s.UpsertPR(ctx, pr2); err != nil {
		t.Fatal(err)
	}
	got, _ = s.GetPR(ctx, "o/r", "pr-1")
	want = pr2
	want.Checks, want.FetchedAt = json.RawMessage(`null`), t0
	if !reflect.DeepEqual(got, want) {
		t.Errorf("after the second upsert =\n%+v\nwant\n%+v", got, want)
	}

	// A failure for a branch never fetched is still recorded.
	if err := s.RecordPRError(ctx, "o/r", "pr-2", "gh: boom", t0); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetPR(ctx, "o/r", "pr-2"); err != nil || got.Error != "gh: boom" || got.Number != 0 || !got.FetchedAt.IsZero() {
		t.Errorf("GetPR(pr-2) = %+v, %v", got, err)
	}
	if err := s.UpsertPR(ctx, PullRequest{Repo: "o/r", Branch: "b", Checks: json.RawMessage(`{`)}); err == nil {
		t.Error("UpsertPR with invalid checks JSON succeeded")
	}
}

func TestRequests(t *testing.T) {
	s := newStore(t)
	if _, err := s.InsertSession(ctx, Session{ID: "s", Project: "p"}); err != nil {
		t.Fatal(err)
	}
	r1, err := s.InsertRequest(ctx, Request{ID: "toolu_1", Session: "s", Payload: `{"tool":"Bash"}`, HeldAt: t0.Add(-time.Second)})
	if err != nil {
		t.Fatal(err)
	}
	if r1.Kind != RequestKindPermission || r1.Status != RequestHeld {
		t.Errorf("InsertRequest defaults: %+v", r1)
	}
	if _, err := s.InsertRequest(ctx, Request{ID: "toolu_2", Session: "s", Status: RequestAllowed}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertRequest(ctx, Request{ID: "toolu_1", Session: "s"}); err == nil {
		t.Error("inserting a duplicate request ID succeeded")
	}
	if _, err := s.InsertRequest(ctx, Request{ID: "toolu_9", Session: "ghost"}); err == nil {
		t.Error("inserting a request for an unknown session succeeded")
	}

	held, err := s.HeldRequests(ctx, "s")
	if err != nil {
		t.Fatal(err)
	}
	if len(held) != 2 || held[0].ID != "toolu_1" || held[1].ID != "toolu_2" || held[1].Status != RequestHeld {
		t.Fatalf("HeldRequests = %+v, want toolu_1 then toolu_2, both held", held)
	}
	if !reflect.DeepEqual(held[0], r1) {
		t.Errorf("held[0] = %+v, want %+v", held[0], r1)
	}

	// Two held requests of one session are answered on their own.
	if ok, err := s.ClaimRequest(ctx, "toolu_2", RequestDenied, "not that", t0); err != nil || !ok {
		t.Fatalf("ClaimRequest(toolu_2) = %v, %v; want true", ok, err)
	}
	got, err := s.GetRequest(ctx, "toolu_2")
	if err != nil {
		t.Fatal(err)
	}
	if got.Status != RequestDenied || got.Note != "not that" || !got.AnsweredAt.Equal(t0) {
		t.Errorf("after the claim: %+v", got)
	}
	if held, _ := s.HeldRequests(ctx, "s"); len(held) != 1 || held[0].ID != "toolu_1" {
		t.Errorf("HeldRequests after one claim = %+v", held)
	}

	// An answered request can't be claimed or withdrawn again.
	if ok, err := s.ClaimRequest(ctx, "toolu_2", RequestAllowed, "", t0); err != nil || ok {
		t.Errorf("second claim = %v, %v; want false", ok, err)
	}
	if ok, err := s.WithdrawRequest(ctx, "toolu_2", t0); err != nil || ok {
		t.Errorf("withdraw after the claim = %v, %v; want false", ok, err)
	}
	if got, _ := s.GetRequest(ctx, "toolu_2"); got.Status != RequestDenied || got.Note != "not that" {
		t.Errorf("a refused claim or withdraw changed the request: %+v", got)
	}

	// A withdrawn request refuses a late answer.
	if ok, err := s.WithdrawRequest(ctx, "toolu_1", t0); err != nil || !ok {
		t.Fatalf("WithdrawRequest(toolu_1) = %v, %v; want true", ok, err)
	}
	if ok, err := s.ClaimRequest(ctx, "toolu_1", RequestAllowed, "", t0); err != nil || ok {
		t.Errorf("claim after the withdraw = %v, %v; want false", ok, err)
	}
	if got, _ := s.GetRequest(ctx, "toolu_1"); got.Status != RequestReleased {
		t.Errorf("status after the withdraw = %q, want released", got.Status)
	}

	if ok, err := s.ClaimRequest(ctx, "missing", RequestAllowed, "", t0); err != nil || ok {
		t.Errorf("claim of a missing request = %v, %v; want false", ok, err)
	}
	if _, err := s.ClaimRequest(ctx, "toolu_1", RequestReleased, "", t0); err == nil {
		t.Error("ClaimRequest with status released succeeded")
	}
	if _, err := s.GetRequest(ctx, "missing"); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetRequest(missing): err = %v, want ErrNotFound", err)
	}
}

func TestReleaseHeld(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"s", "other"} {
		if _, err := s.InsertSession(ctx, Session{ID: id, Project: "p"}); err != nil {
			t.Fatal(err)
		}
	}
	for i, r := range []Request{
		{ID: "a", Session: "s"}, {ID: "b", Session: "s"}, {ID: "answered", Session: "s"}, {ID: "elsewhere", Session: "other"},
		{ID: "open", Session: "s", Kind: "open"},
	} {
		r.HeldAt = t0.Add(time.Duration(i) * time.Second)
		if _, err := s.InsertRequest(ctx, r); err != nil {
			t.Fatal(err)
		}
	}
	if ok, err := s.ClaimRequest(ctx, "answered", RequestAllowed, "", t0); err != nil || !ok {
		t.Fatalf("ClaimRequest = %v, %v", ok, err)
	}

	// The Reader sees the same held requests, inside the transaction.
	if _, _, err := s.UpdateSessionReading(ctx, "s", func(r Reader, _ *Session) error {
		held, err := r.HeldRequests("s")
		if err != nil {
			return err
		}
		if len(held) != 3 || held[0].ID != "a" || held[1].ID != "b" || held[2].ID != "open" {
			t.Errorf("Reader.HeldRequests = %+v, want a, b, open", held)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	at := t0.Add(time.Minute)
	ids, err := s.ReleaseHeld(ctx, "s", RequestKindPermission, at)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(ids, []string{"a", "b"}) {
		t.Errorf("ReleaseHeld = %v, want [a b]", ids)
	}
	for id, want := range map[string]string{"a": RequestReleased, "b": RequestReleased, "answered": RequestAllowed, "elsewhere": RequestHeld, "open": RequestHeld} {
		got, err := s.GetRequest(ctx, id)
		if err != nil {
			t.Fatal(err)
		}
		if got.Status != want {
			t.Errorf("request %s is %q, want %q", id, got.Status, want)
		}
		if want == RequestReleased && !got.AnsweredAt.Equal(at) {
			t.Errorf("request %s released at %v, want %v", id, got.AnsweredAt, at)
		}
	}
	// A released request refuses a late answer.
	if ok, err := s.ClaimRequest(ctx, "a", RequestAllowed, "", at); err != nil || ok {
		t.Errorf("claim after ReleaseHeld = %v, %v; want false", ok, err)
	}
	if ids, err := s.ReleaseHeld(ctx, "s", RequestKindPermission, at); err != nil || len(ids) != 0 {
		t.Errorf("second ReleaseHeld = %v, %v; want none", ids, err)
	}
}

func TestUI(t *testing.T) {
	s := newStore(t)
	if _, err := s.GetUI(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUI with no TUI: err = %v, want ErrNotFound", err)
	}
	if err := s.PutUI(ctx, UI{PID: 100, Front: true}); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetUI(ctx); err != nil || !reflect.DeepEqual(got,
		UI{PID: 100, Heartbeat: t0, FocusReporting: FocusReportingUnknown, Front: true, FrontSince: t0}) {
		t.Errorf("GetUI = %+v, %v", got, err)
	}
	if err := s.PutUI(ctx, UI{PID: 200, Heartbeat: t0.Add(time.Second)}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.ClearUI(ctx, 100); err != nil || ok {
		t.Errorf("ClearUI of an older pid = %v, %v; want false", ok, err)
	}
	if got, _ := s.GetUI(ctx); got.PID != 200 || got.Front {
		t.Errorf("GetUI = %+v, want pid 200 in the back", got)
	}
	if ok, err := s.ClearUI(ctx, 200); err != nil || !ok {
		t.Errorf("ClearUI(200) = %v, %v; want true", ok, err)
	}
	if _, err := s.GetUI(ctx); !errors.Is(err, ErrNotFound) {
		t.Errorf("GetUI after ClearUI: err = %v, want ErrNotFound", err)
	}
	if err := s.PutUI(ctx, UI{}); err == nil {
		t.Error("PutUI without a pid succeeded")
	}
}

// fullUI is a TUI record with every field set.
func fullUI() UI {
	return UI{
		PID:            4242,
		Heartbeat:      t0.Add(-time.Second),
		TermProgram:    "iTerm.app",
		TermBundleID:   "com.googlecode.iterm2",
		TTY:            "/dev/ttys003",
		ITermSession:   "6E2B7C1A-0D7F-4F7B-9E61-2B8D8C1C6A11",
		TmuxTmpDir:     "/Users/dev/.tmux",
		FocusReporting: FocusReportingYes,
		Front:          true,
		FrontSource:    FrontFocusEvent,
		FrontSince:     t0.Add(-time.Minute),
	}
}

func TestUIRoundTrip(t *testing.T) {
	s := newStore(t)
	want := fullUI()
	if err := s.PutUI(ctx, want); err != nil {
		t.Fatal(err)
	}
	if got, err := s.GetUI(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("GetUI = %+v, %v\nwant %+v", got, err, want)
	}
	// A fresh start, with nothing reported yet.
	start := UI{PID: 7, TTY: "/dev/ttys009"}
	if err := s.PutUI(ctx, start); err != nil {
		t.Fatal(err)
	}
	want = UI{PID: 7, Heartbeat: t0, TTY: "/dev/ttys009", FocusReporting: FocusReportingUnknown}
	if got, err := s.GetUI(ctx); err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("GetUI after a fresh start = %+v, %v\nwant %+v", got, err, want)
	}
}

// TestBeat: a heartbeat renews only the time, and only on pid's record.
func TestBeat(t *testing.T) {
	s := newStore(t)
	if ok, err := s.Beat(ctx, 4242, t0); err != nil || ok {
		t.Errorf("Beat with no record = %v, %v; want false", ok, err)
	}
	u := fullUI()
	if err := s.PutUI(ctx, u); err != nil {
		t.Fatal(err)
	}
	later := t0.Add(5 * time.Second)
	if ok, err := s.Beat(ctx, 4242, later); err != nil || !ok {
		t.Fatalf("Beat = %v, %v; want true", ok, err)
	}
	u.Heartbeat = later
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("after Beat, GetUI = %+v\nwant %+v", got, u)
	}
	if ok, err := s.Beat(ctx, 1, t0.Add(time.Hour)); err != nil || ok {
		t.Errorf("Beat of another pid = %v, %v; want false", ok, err)
	}
	if got, _ := s.GetUI(ctx); !got.Heartbeat.Equal(later) {
		t.Errorf("another pid's Beat moved the heartbeat to %v", got.Heartbeat)
	}
}

// TestSetFront: SetFront changes only the front fields, only on pid's
// record, and writes only a change.
func TestSetFront(t *testing.T) {
	s := newStore(t)
	if _, err := s.SetFront(ctx, 4242, true, FrontFocusEvent); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFront with no record: err = %v, want ErrNotFound", err)
	}
	u := fullUI()
	if err := s.PutUI(ctx, u); err != nil {
		t.Fatal(err)
	}

	// Blur, at the store's clock.
	before := changes(t, s)
	if ok, err := s.SetFront(ctx, 4242, false, FrontFocusEvent); err != nil || !ok {
		t.Fatalf("SetFront(false) = %v, %v; want true", ok, err)
	}
	u.Front, u.FrontSince = false, t0
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("after SetFront, GetUI = %+v\nwant %+v", got, u)
	}
	if n := changes(t, s) - before; n != 1 {
		t.Errorf("SetFront bumped the counter by %d, want 1", n)
	}

	// The same state again changes nothing, not even the time.
	s.now = func() time.Time { return t0.Add(time.Hour) }
	before = changes(t, s)
	if ok, err := s.SetFront(ctx, 4242, false, FrontFocusEvent); err != nil || ok {
		t.Errorf("SetFront to the same state = %v, %v; want false", ok, err)
	}
	if n := changes(t, s) - before; n != 0 {
		t.Errorf("SetFront to the same state bumped the counter by %d", n)
	}
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("SetFront to the same state changed the record: %+v", got)
	}

	// The same flag from another source is a change.
	if ok, err := s.SetFront(ctx, 4242, false, FrontEditor); err != nil || !ok {
		t.Errorf("SetFront from the editor = %v, %v; want true", ok, err)
	}
	u.FrontSource, u.FrontSince = FrontEditor, t0.Add(time.Hour)
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("after the editor's SetFront, GetUI = %+v\nwant %+v", got, u)
	}

	// Another pid's call is refused and changes nothing.
	before = changes(t, s)
	if _, err := s.SetFront(ctx, 1, true, FrontTmux); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFront of another pid: err = %v, want ErrNotFound", err)
	}
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("another pid's SetFront changed the record: %+v", got)
	}
	if n := changes(t, s) - before; n != 0 {
		t.Errorf("a refused SetFront bumped the counter by %d", n)
	}

	if _, err := s.SetFront(ctx, 4242, true, "mouse"); err == nil {
		t.Error("SetFront with an unknown source succeeded")
	}
}

// TestSetFrontAt: a report older than the recorded front state is refused
// with ErrStale and changes nothing; one as new or newer is recorded, dated
// when it was made.
func TestSetFrontAt(t *testing.T) {
	s := newStore(t)
	if _, err := s.SetFrontAt(ctx, 4242, true, FrontTmux, t0); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFrontAt with no record: err = %v, want ErrNotFound", err)
	}
	// A record with no front state yet takes any report.
	if err := s.PutUI(ctx, UI{PID: 4242}); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetFrontAt(ctx, 4242, true, FrontTmux, t0.Add(-time.Hour)); err != nil || !ok {
		t.Fatalf("the first SetFrontAt = %v, %v; want true", ok, err)
	}
	if u, _ := s.GetUI(ctx); !u.FrontSince.Equal(t0.Add(-time.Hour)) {
		t.Errorf("FrontSince = %v, want the report's time", u.FrontSince)
	}

	// The TUI's blur, at t0.
	if ok, err := s.SetFront(ctx, 4242, false, FrontFocusEvent); err != nil || !ok {
		t.Fatalf("SetFront = %v, %v; want true", ok, err)
	}
	want, _ := s.GetUI(ctx)
	before := changes(t, s)
	if ok, err := s.SetFrontAt(ctx, 4242, true, FrontTmux, t0.Add(-time.Nanosecond)); !errors.Is(err, ErrStale) || ok {
		t.Errorf("an older SetFrontAt = %v, %v; want ErrStale", ok, err)
	}
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, want) {
		t.Errorf("an older SetFrontAt changed the record: %+v", got)
	}
	if n := changes(t, s) - before; n != 0 {
		t.Errorf("an older SetFrontAt bumped the counter by %d", n)
	}
	if _, err := s.SetFrontAt(ctx, 1, true, FrontTmux, t0.Add(-time.Hour)); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFrontAt of another pid: err = %v, want ErrNotFound", err)
	}

	if ok, err := s.SetFrontAt(ctx, 4242, true, FrontTmux, t0); err != nil || !ok {
		t.Errorf("SetFrontAt at the recorded time = %v, %v; want true", ok, err)
	}
	if u, _ := s.GetUI(ctx); !u.Front || u.FrontSource != FrontTmux {
		t.Errorf("after SetFrontAt, GetUI = %+v; want in front from tmux", u)
	}
}

func TestSetFocusReporting(t *testing.T) {
	s := newStore(t)
	if _, err := s.SetFocusReporting(ctx, 4242, FocusReportingNo); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFocusReporting with no record: err = %v, want ErrNotFound", err)
	}
	u := fullUI()
	if err := s.PutUI(ctx, u); err != nil {
		t.Fatal(err)
	}
	if ok, err := s.SetFocusReporting(ctx, 4242, FocusReportingNo); err != nil || !ok {
		t.Fatalf("SetFocusReporting = %v, %v; want true", ok, err)
	}
	u.FocusReporting = FocusReportingNo
	if got, _ := s.GetUI(ctx); !reflect.DeepEqual(got, u) {
		t.Errorf("after SetFocusReporting, GetUI = %+v\nwant %+v", got, u)
	}
	if ok, err := s.SetFocusReporting(ctx, 4242, FocusReportingNo); err != nil || ok {
		t.Errorf("SetFocusReporting to the same = %v, %v; want false", ok, err)
	}
	if _, err := s.SetFocusReporting(ctx, 1, FocusReportingYes); !errors.Is(err, ErrNotFound) {
		t.Errorf("SetFocusReporting of another pid: err = %v, want ErrNotFound", err)
	}
	if _, err := s.SetFocusReporting(ctx, 4242, "maybe"); err == nil {
		t.Error("SetFocusReporting with an unknown value succeeded")
	}
}

func TestUIInFront(t *testing.T) {
	const every = 5 * time.Second
	now := t0
	fresh, stale := now.Add(-2*every), now.Add(-2*every-time.Millisecond)
	for _, tc := range []struct {
		name             string
		u                UI
		running, inFront bool
	}{
		{"fresh, in front", UI{PID: 1, Heartbeat: fresh, Front: true, FrontSource: FrontFocusEvent}, true, true},
		{"fresh, in front through tmux", UI{PID: 1, Heartbeat: now, Front: true, FrontSource: FrontTmux}, true, true},
		{"fresh, behind", UI{PID: 1, Heartbeat: now, Front: false, FrontSource: FrontFocusEvent}, true, false},
		{"fresh, editor open", UI{PID: 1, Heartbeat: now, Front: false, FrontSource: FrontEditor}, true, false},
		{"fresh, nothing reported yet", UI{PID: 1, Heartbeat: now, Front: true}, true, false},
		{"stale, in front", UI{PID: 1, Heartbeat: stale, Front: true, FrontSource: FrontFocusEvent}, false, false},
		{"stale, behind", UI{PID: 1, Heartbeat: stale, FrontSource: FrontFocusEvent}, false, false},
		{"no heartbeat", UI{PID: 1, Front: true, FrontSource: FrontFocusEvent}, false, false},
		{"no record", UI{}, false, false},
	} {
		if got := tc.u.Running(now, every); got != tc.running {
			t.Errorf("%s: Running = %v, want %v", tc.name, got, tc.running)
		}
		if got := tc.u.InFront(now, every); got != tc.inFront {
			t.Errorf("%s: InFront = %v, want %v", tc.name, got, tc.inFront)
		}
	}
}

func TestLatestText(t *testing.T) {
	s := newStore(t)
	for _, id := range []string{"s", "other"} {
		if _, err := s.InsertSession(ctx, Session{ID: id, Project: "p"}); err != nil {
			t.Fatal(err)
		}
	}
	add := func(session string, at time.Time, details string) {
		t.Helper()
		if _, err := s.AppendEvent(ctx, Event{Session: session, Time: at, Source: SourceAgent, Kind: "x", Details: json.RawMessage(details)}); err != nil {
			t.Fatal(err)
		}
	}
	latest := func(since time.Time) string {
		t.Helper()
		v, err := s.LatestText(ctx, "s", since, "transcript_path")
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	if got := latest(time.Time{}); got != "" {
		t.Errorf("with no events: %q, want empty", got)
	}
	add("s", t0, `{"transcript_path":"/a.jsonl"}`)
	add("s", t0.Add(time.Second), `{"transcript_path":"/b.jsonl"}`)
	add("s", t0.Add(2*time.Second), `{"tool":"Bash"}`)              // names none
	add("s", t0.Add(3*time.Second), `{"transcript_path":""}`)       // empty
	add("s", t0.Add(4*time.Second), `{"transcript_path":7}`)        // not text
	add("other", t0.Add(5*time.Second), `{"transcript_path":"/o"}`) // another session
	if got := latest(time.Time{}); got != "/b.jsonl" {
		t.Errorf("latest = %q, want /b.jsonl", got)
	}
	if got := latest(t0.Add(time.Second)); got != "/b.jsonl" {
		t.Errorf("since the second event = %q, want /b.jsonl (at or after since)", got)
	}
	if got := latest(t0.Add(time.Second + time.Nanosecond)); got != "" {
		t.Errorf("since after the last path = %q, want empty", got)
	}
	// Two events at the same time: the later one wins.
	add("s", t0.Add(6*time.Second), `{"transcript_path":"/c.jsonl"}`)
	add("s", t0.Add(6*time.Second), `{"transcript_path":"/d.jsonl"}`)
	if got := latest(time.Time{}); got != "/d.jsonl" {
		t.Errorf("latest of two at one time = %q, want /d.jsonl", got)
	}
}

// TestAppendAgentEvent: the first event that carries the agent's session ID
// stores it, in the one write that records the event; it never changes.
func TestAppendAgentEvent(t *testing.T) {
	ctx := context.Background()
	s := newStore(t)
	for _, ss := range []Session{{ID: "s1", Project: "demo"}, {ID: "s2", Project: "demo", AgentSessionID: "chosen"}} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	for i, step := range []struct{ session, carries, want string }{
		{"s1", "", ""},
		{"s1", "first", "first"},
		{"s1", "second", "first"},
		{"s1", "", "first"},
		{"s2", "other", "chosen"},
	} {
		before := changes(t, s)
		if _, err := s.AppendAgentEvent(ctx, Event{Session: step.session, Source: SourceAgent, Kind: "turn-started"}, step.carries); err != nil {
			t.Fatal(err)
		}
		if after := changes(t, s); after != before+1 {
			t.Errorf("step %d: the counter went from %d to %d, want one write", i, before, after)
		}
		got, err := s.GetSession(ctx, step.session)
		if err != nil {
			t.Fatal(err)
		}
		if got.AgentSessionID != step.want {
			t.Errorf("step %d: agent session ID %q, want %q", i, got.AgentSessionID, step.want)
		}
	}
	if evs, err := s.EventsSince(ctx, "s1", time.Time{}); err != nil || len(evs) != 4 {
		t.Errorf("%d events, %v; want every one recorded", len(evs), err)
	}
	// An event that isn't recorded stores no ID either.
	if _, err := s.InsertSession(ctx, Session{ID: "s3", Project: "demo"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.AppendAgentEvent(ctx, Event{Session: "s3", Source: SourceAgent}, "lost"); err == nil {
		t.Error("an event with no kind was recorded")
	}
	if got, _ := s.GetSession(ctx, "s3"); got.AgentSessionID != "" {
		t.Errorf("agent session ID %q from an event that was refused", got.AgentSessionID)
	}
}

func TestAgentEventSeen(t *testing.T) {
	for _, origin := range []string{OriginFocus, OriginWorkflow} {
		t.Run(origin, func(t *testing.T) { testAgentEventSeen(t, origin) })
	}
}

func testAgentEventSeen(t *testing.T, origin string) {
	ctx := context.Background()
	s := newStore(t)
	for _, ss := range []Session{
		{ID: "cx", Project: "p", Agent: "codex", Origin: origin},
		{ID: "cl", Project: "p", Agent: "claude"},
		{ID: "out", Project: "p", Agent: "codex", Origin: "outside"},
	} {
		if _, err := s.InsertSession(ctx, ss); err != nil {
			t.Fatal(err)
		}
	}
	// Only the last of these is an event of the right source and kind from a
	// Codex session Focus started.
	for i, e := range []Event{
		{Session: "cl", Source: SourceAgent, Kind: "turn-started"},
		{Session: "out", Source: SourceAgent, Kind: "turn-started"},
		{Session: "cx", Source: SourceFocus, Kind: "prompt"},
		{Session: "cx", Source: SourceTmux, Kind: "exit"},
		{Session: "cx", Source: SourceAgent, Kind: "agent-done"},
		{Session: "cx", Source: SourceAgent, Kind: "other"},
	} {
		if _, err := s.AppendEvent(ctx, e); err != nil {
			t.Fatal(err)
		}
		got, err := s.AgentEventSeen(ctx, "codex", "agent-done")
		if err != nil || got != (i == 5) {
			t.Errorf("after event %d: AgentEventSeen = %v, %v", i, got, err)
		}
	}
}

// TestUpdateSessionWriting: the row, its events and its released requests
// are written together, the change's own reads see them, and an error writes
// none of them.
func TestUpdateSessionWriting(t *testing.T) {
	ctx := context.Background()
	s, err := Open(ctx, filepath.Join(t.TempDir(), "focus.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	if _, err := s.InsertSession(ctx, Session{ID: "s1", Project: "demo", State: "failed"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertRequest(ctx, Request{ID: "r1", Session: "s1"}); err != nil {
		t.Fatal(err)
	}
	refused := errors.New("refused")
	change := func(then error) func(Writer, *Session) error {
		return func(w Writer, ss *Session) error {
			ss.State = "working"
			if ids, err := w.ReleaseHeld("s1", RequestKindPermission, time.Time{}); err != nil || len(ids) != 1 {
				t.Errorf("released %v, %v; want r1", ids, err)
			}
			if err := w.AppendEvent(Event{Session: "s1", Source: SourceFocus, Kind: "resume"}); err != nil {
				t.Error(err)
			}
			if evs, err := w.EventsSince("s1", time.Time{}); err != nil || len(evs) != 1 || evs[0].Time.IsZero() {
				t.Errorf("the change reads %+v, %v; want its own event", evs, err)
			}
			for _, bad := range []Event{
				{Session: "s1", Source: "elsewhere", Kind: "x"},
				{Session: "s1", Source: SourceFocus},
				{Session: "s1", Source: SourceFocus, Kind: "x", Details: []byte("{")},
			} {
				if err := w.AppendEvent(bad); err == nil {
					t.Errorf("appended %+v", bad)
				}
			}
			return then
		}
	}
	stored := func() (state, request string, events int, changes int64) {
		ss, err := s.GetSession(ctx, "s1")
		if err != nil {
			t.Fatal(err)
		}
		r, err := s.GetRequest(ctx, "r1")
		if err != nil {
			t.Fatal(err)
		}
		evs, err := s.EventsSince(ctx, "s1", time.Time{})
		if err != nil {
			t.Fatal(err)
		}
		n, err := s.Changes(ctx)
		if err != nil {
			t.Fatal(err)
		}
		return ss.State, r.Status, len(evs), n
	}

	_, _, _, before := stored()
	if _, err := s.UpdateSessionWriting(ctx, "s1", change(refused)); !errors.Is(err, refused) {
		t.Errorf("err = %v, want the change's own", err)
	}
	if state, req, evs, n := stored(); state != "failed" || req != RequestHeld || evs != 0 || n != before {
		t.Errorf("a refused change left %s, %s, %d events, counter %d (was %d)", state, req, evs, n, before)
	}
	out, err := s.UpdateSessionWriting(ctx, "s1", change(nil))
	if err != nil || out.State != "working" {
		t.Fatalf("UpdateSessionWriting = %q, %v", out.State, err)
	}
	if state, req, evs, n := stored(); state != "working" || req != RequestReleased || evs != 1 || n != before+1 {
		t.Errorf("stored %s, %s, %d events, counter %d (was %d)", state, req, evs, n, before)
	}
	if _, err := s.UpdateSessionWriting(ctx, "none", change(nil)); !errors.Is(err, ErrNotFound) {
		t.Errorf("an unknown session: %v, want ErrNotFound", err)
	}
}
