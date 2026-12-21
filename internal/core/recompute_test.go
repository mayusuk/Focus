package core

import (
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

func TestKindNames(t *testing.T) {
	seen := map[string]bool{}
	for k := rules.KindPrompt; k <= rules.KindExit; k++ {
		name := KindName(k)
		if name == "" {
			t.Errorf("rules kind %d has no stored name", k)
		}
		if seen[name] {
			t.Errorf("stored name %q is used twice", name)
		}
		seen[name] = true
		if back := kindsByName[name]; back != k {
			t.Errorf("%q reads back as kind %d, want %d", name, back, k)
		}
	}
	for _, name := range []string{KindOther, KindFinishCheck} {
		if seen[name] {
			t.Errorf("%q is also a rules kind's name", name)
		}
	}
}

func TestStoredEventsReadBack(t *testing.T) {
	status := 3
	cases := []struct {
		name string
		ev   store.Event
		want rules.Event
		read bool
	}{
		{"tool", AgentEvent("s", tool("Bash"), t0), rules.Event{Time: t0, Kind: rules.KindToolStarted, Tool: "Bash"}, true},
		{"permission", AgentEvent("s", permission("Bash", "r1"), t0), rules.Event{Time: t0, Kind: rules.KindPermissionRequest, Tool: "Bash"}, true},
		{"limit", AgentEvent("s", limit(rules.Billing, "API Error"), t0), rules.Event{Time: t0, Kind: rules.KindLimitOrLogin, Limit: rules.Billing}, true},
		{"session end", AgentEvent("s", sessionEnd(), t0), rules.Event{Time: t0, Kind: rules.KindExit, Exit: rules.Exit{Kind: rules.ExitedClean}}, true},
		{"crash", ExitEvent("s", rules.Exit{Kind: rules.ExitedCrashed, Status: 3}, &status, "", "boom", t0),
			rules.Event{Time: t0, Kind: rules.KindExit, Exit: rules.Exit{Kind: rules.ExitedCrashed, Status: 3}}, true},
		{"unknown hook", AgentEvent("s", agent.Event{Hook: "Mystery", Raw: json.RawMessage(`{"x":1}`)}, t0), rules.Event{}, false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			c.ev.Time = t0
			got := decode([]store.Event{c.ev})[0]
			if got.Read != c.read || got.Rules != c.want {
				t.Errorf("decoded %+v (read %v), want %+v (read %v)", got.Rules, got.Read, c.want, c.read)
			}
		})
	}

	// What is kept: a permission's input, not a tool's; an unknown hook's
	// whole payload.
	var d Details
	_ = json.Unmarshal(AgentEvent("s", permission("Bash", "r1"), t0).Details, &d)
	if d.RequestID != "r1" || string(d.ToolInput) != `{"command":"rm -rf build"}` {
		t.Errorf("permission details %+v", d)
	}
	d = Details{}
	_ = json.Unmarshal(AgentEvent("s", tool("Write"), t0).Details, &d)
	if d.ToolInput != nil || d.Tool != "Write" {
		t.Errorf("tool details %+v: want the tool without its input", d)
	}
	other := AgentEvent("s", agent.Event{Hook: "Mystery", Raw: json.RawMessage(`{"x":1}`)}, t0)
	d = Details{}
	_ = json.Unmarshal(other.Details, &d)
	if other.Kind != KindOther || string(d.Payload) != `{"x":1}` {
		t.Errorf("unknown hook stored as %q with %+v", other.Kind, d)
	}
}

func TestParseStatus(t *testing.T) {
	for s := rules.Working; s <= rules.Stopped; s++ {
		for r := rules.NoReason; r <= rules.Unclear; r++ {
			got, ok := ParseStatus(StateName(s), ReasonName(r))
			if !ok || got != (rules.Status{State: s, Reason: r}) {
				t.Errorf("ParseStatus(%q, %q) = %v, %v", StateName(s), ReasonName(r), got, ok)
			}
		}
	}
	if _, ok := ParseStatus("", ""); ok {
		t.Error("an empty row parsed as a status")
	}
	if _, ok := ParseStatus("blocked", "bored"); ok {
		t.Error("an unknown reason parsed")
	}
}

// TestRecomputeFollowsTheRules walks one session through each state the
// agent's hooks can give it, checking the stored state and what it waits on.
func TestRecomputeFollowsTheRules(t *testing.T) {
	f := newFixture(t, config.FinishPR)

	// Before any prompt or hook call, Focus can't tell.
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if w := f.wantStatus(unclear); w.Hint != HintNoHooks {
		t.Errorf("hint %q, want the no-hooks hint", w.Hint)
	}

	f.prompt()
	f.wantStatus(working)
	f.agent(turnStarted("go"))
	f.wantStatus(working)
	if got := f.session().Summary; got != "Adds the store" {
		t.Errorf("summary %q, want the driver's", got)
	}

	f.agent(stop("Which database should I use?"))
	if w := f.wantStatus(question); w.Question != "Which database should I use?" {
		t.Errorf("question %q", w.Question)
	}

	f.agent(turnStarted("postgres"))
	f.agent(permission("Bash", "req-1"))
	w := f.wantStatus(perm)
	if w.Tool != "Bash" || w.RequestID != "req-1" || string(w.ToolInput) != `{"command":"rm -rf build"}` {
		t.Errorf("permission waiting %+v", w)
	}

	f.agent(tool("Bash"))
	f.wantStatus(working)

	f.agent(limit(rules.UsageLimit, "API Error: Rate limit reached"))
	if w := f.wantStatus(limitOrIn); w.Limit != "usage limit" || w.Message != "API Error: Rate limit reached" {
		t.Errorf("limit waiting %+v", w)
	}

	f.agent(turnStarted("try again"))
	if s := f.session(); s.Waiting != nil {
		t.Errorf("Working session still waits on %s", s.Waiting)
	}
	f.agent(sessionEnd())
	f.wantStatus(stopped)
}

func TestRecomputeMidTurnWindowCloses(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.wantStatus(working)
	f.clock.Advance(rules.PromptWindow)
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	if w := f.wantStatus(unclear); w.Hint != HintNoHooks {
		t.Errorf("hint %q: a prompt with no hook call after it should point at the hooks", w.Hint)
	}
}

func TestRecomputeFlagsAndMerge(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(stop("Done, PR is up"))
	f.wantStatus(question) // no PR found by the check

	// The poll stores the merged PR: rule 3.
	if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/demo", Branch: "pr-#7", Number: 9, State: "MERGED", Merged: true}); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(done)

	// Stopped from Focus wins over everything (rule 1).
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error { s.Stopped = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(stopped)
}

func TestRecomputeMarkedDone(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	if _, err := f.st.UpdateSession(ctx, f.id, func(s *store.Session) error { s.Done = true; return nil }); err != nil {
		t.Fatal(err)
	}
	if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(done)
}

func TestRecomputeWritesNothingWhenNothingChanged(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(stop("Which one?"))
	before, err := f.st.Changes(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 3; i++ {
		if _, err := Recompute(ctx, f.st, f.hook.Drivers, f.id, f.clock.Now()); err != nil {
			t.Fatal(err)
		}
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Errorf("change counter moved from %d to %d on recomputes that changed nothing", before, after)
	}
}

func TestRecomputeUnknownSession(t *testing.T) {
	st := newStore(t)
	if _, err := Recompute(ctx, st, nil, "ghost", t0); err == nil || !strings.Contains(err.Error(), "not found") {
		t.Errorf("err = %v, want not found", err)
	}
}

func TestPaneDied(t *testing.T) {
	cases := []struct {
		name, status, signal string
		capture              func(string, int) (string, error)
		want                 rules.Status
		exit, output         string
		problem              bool
	}{
		{name: "crash", status: "3", want: failed, exit: "exit status 3", output: "line 1\nline 2\ncrash: exit 3",
			capture: func(target string, n int) (string, error) {
				if target != "fs-1" || n != OutputLines {
					return "", errString("wrong target or count")
				}
				return "line 1\nline 2\ncrash: exit 3\n\n\n", nil
			}},
		{name: "signal", signal: "9", want: failed, exit: "killed by signal 9", output: "bye",
			capture: func(string, int) (string, error) { return "bye", nil }},
		{name: "capture fails", status: "1", want: failed, exit: "exit status 1", problem: true,
			capture: func(string, int) (string, error) { return "", errString("no server") }},
		// A clean exit after a question with no finish signal: rule 9.
		{name: "clean", status: "0", want: stopped},
		{name: "unreadable", want: stopped},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := newFixture(t, config.FinishPR)
			f.hook.Capture = c.capture
			f.prompt()
			f.agent(stop("Anything else?"))
			res, err := f.hook.PaneDied(ctx, f.id, c.status, c.signal)
			if err != nil {
				t.Fatal(err)
			}
			w := f.wantStatus(c.want)
			if w.Exit != c.exit {
				t.Errorf("exit %q, want %q", w.Exit, c.exit)
			}
			if got := f.session().LastOutput; c.output != "" && got != c.output {
				t.Errorf("last output %q, want %q", got, c.output)
			}
			if (len(res.Problems) > 0) != c.problem {
				t.Errorf("problems %v, want some: %v", res.Problems, c.problem)
			}
		})
	}
}

type errString string

func (e errString) Error() string { return string(e) }

func TestPaneDiedRejectsABadStatus(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	before, _ := f.st.Changes(ctx)
	if _, err := f.hook.PaneDied(ctx, f.id, "three", ""); err == nil {
		t.Fatal("no error for a status that is not a number")
	}
	if after, _ := f.st.Changes(ctx); after != before {
		t.Error("a bad status wrote to the store")
	}
}

func TestParseExit(t *testing.T) {
	for _, c := range []struct {
		status, signal string
		want           rules.Exit
	}{
		{"0", "", rules.Exit{Kind: rules.ExitedClean}},
		{"", "", rules.Exit{Kind: rules.ExitedClean}},
		{"2", "", rules.Exit{Kind: rules.ExitedCrashed, Status: 2}},
		{"", "15", rules.Exit{Kind: rules.ExitedCrashed}},
		{" 0 ", " ", rules.Exit{Kind: rules.ExitedClean}},
	} {
		got, _, err := ParseExit(c.status, c.signal)
		if err != nil || got != c.want {
			t.Errorf("ParseExit(%q, %q) = %+v, %v; want %+v", c.status, c.signal, got, err, c.want)
		}
	}
	for _, bad := range []string{"x", "-1", "1.5"} {
		if _, _, err := ParseExit(bad, ""); err == nil {
			t.Errorf("ParseExit(%q) gave no error", bad)
		}
	}
}

func TestLastLines(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 50; i++ {
		b.WriteString(strings.Repeat("x", i%3) + "  \n")
	}
	b.WriteString("\n\n  \n")
	got := strings.Split(lastLines(b.String(), OutputLines), "\n")
	if len(got) != OutputLines {
		t.Errorf("%d lines, want %d", len(got), OutputLines)
	}
	if lastLines("", 40) != "" {
		t.Error("no output gave lines")
	}
}

func TestDoneOutsideAFinishCheck(t *testing.T) {
	// focus done alone changes no state: the done signal is checked when
	// the turn ends.
	f := newFixture(t, config.FinishDone)
	f.prompt()
	f.agent(turnStarted("go"))
	if _, err := f.hook.Done(ctx, f.id); err != nil {
		t.Fatal(err)
	}
	f.wantStatus(working)
	f.agent(stop("Finished."))
	f.wantStatus(ready)
}

// lockProbe is a driver whose Summary tries a write to the store from
// another goroutine and counts the reads during which it could not go
// through: those the caller made holding the write lock.
type lockProbe struct {
	agent.AgentDriver
	st      *store.Store
	other   string
	mu      sync.Mutex
	calls   int
	blocked int
}

func (p *lockProbe) Summary(string) (string, error) {
	wrote := make(chan error, 1)
	go func() {
		_, err := p.st.UpdateSession(ctx, p.other, func(s *store.Session) error {
			s.Summary = time.Now().String()
			return nil
		})
		wrote <- err
	}()
	p.mu.Lock()
	defer p.mu.Unlock()
	p.calls++
	select {
	case <-wrote:
	case <-time.After(time.Second):
		p.blocked++
	}
	return "Adds the store", nil
}

// Finding F2 on #83: the transcript is read before the recompute's write
// transaction, so another hook or the TUI never waits on a file read.
func TestSummaryIsReadOutsideTheWriteLock(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	insert(t, f.st, session("fs-2", config.FinishPR))
	probe := &lockProbe{st: f.st, other: "fs-2"}
	f.hook.Drivers = Drivers{"claude": probe}
	f.prompt()
	f.agent(turnStarted("go"))
	f.agent(stop("Which one?"))
	probe.mu.Lock()
	defer probe.mu.Unlock()
	if probe.calls == 0 {
		t.Fatal("the summary was never read")
	}
	if probe.blocked > 0 {
		t.Errorf("%d of %d summary reads ran while the write lock was held", probe.blocked, probe.calls)
	}
	if got := f.session().Summary; got != "Adds the store" {
		t.Errorf("summary %q, want the driver's", got)
	}
}

// failingDriver's transcript can't be read.
type failingDriver struct{ agent.AgentDriver }

func (failingDriver) Summary(string) (string, error) { return "", errors.New("transcript gone") }

func TestSummaryKeptWhenTheTranscriptCannotBeRead(t *testing.T) {
	f := newFixture(t, config.FinishPR)
	f.prompt()
	f.agent(turnStarted("go"))
	f.hook.Drivers = Drivers{"claude": failingDriver{}}
	f.agent(stop("Which one?"))
	if got := f.session().Summary; got != "Adds the store" {
		t.Errorf("summary %q, want the one stored before", got)
	}
}

func TestTranscriptSummaryFor(t *testing.T) {
	read := transcriptSummary{Path: "/t/a.jsonl", Text: "Adds the store"}
	for _, tc := range []struct {
		name   string
		sum    transcriptSummary
		latest string
		want   string
		ok     bool
	}{
		{"the transcript read", read, "/t/a.jsonl", "Adds the store", true},
		{"a newer transcript since the read", read, "/t/b.jsonl", "", false},
		{"no transcript in the events", read, "", "", false},
		{"nothing read", transcriptSummary{}, "/t/a.jsonl", "", false},
		{"no reply yet", transcriptSummary{Path: "/t/a.jsonl"}, "/t/a.jsonl", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, ok := tc.sum.For(tc.latest)
			if got != tc.want || ok != tc.ok {
				t.Errorf("For(%q) = %q, %v; want %q, %v", tc.latest, got, ok, tc.want, tc.ok)
			}
		})
	}
}
