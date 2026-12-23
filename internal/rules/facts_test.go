package rules

import (
	"reflect"
	"testing"
	"time"
)

// secs is t0 plus s seconds.
func secs(s float64) time.Time { return t0.Add(time.Duration(s * float64(time.Second))) }

func TestFactsFromIgnoresEventsBeforeTheLatestPrompt(t *testing.T) {
	events := []Event{
		at(-100, KindPrompt),
		at(-90, KindTurnStarted),
		{Time: secs(-80), Kind: KindPermissionRequest, Tool: "Bash"},
		{Time: secs(-70), Kind: KindLimitOrLogin, Limit: LoginExpired},
		at(-60, KindFinishSignal),
		at(-50, KindTurnEnded),
		at(-40, KindStop),
		{Time: secs(-30), Kind: KindExit, Exit: Exit{Kind: ExitedCrashed, Status: 1}},
		at(0, KindPrompt),
		at(2, KindTurnStarted),
	}
	want := Facts{MidTurn: true}

	t.Run("before the mark", func(t *testing.T) {
		got := FactsFrom(events, Mark{At: t0}, secs(5))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("FactsFrom = %+v, want %+v", got, want)
		}
	})
	// The same holds when the caller passes an older mark: the latest
	// prompt event starts the facts again.
	t.Run("before a later prompt event", func(t *testing.T) {
		got := FactsFrom(events, Mark{At: secs(-100)}, secs(5))
		if !reflect.DeepEqual(got, want) {
			t.Errorf("FactsFrom = %+v, want %+v", got, want)
		}
	})
}

// Spec US2.5: a follow-up after Ready for review returns to Working, and the
// session needs a new finish signal to be ready again.
func TestFactsFromFollowUpNeedsANewFinishSignal(t *testing.T) {
	events := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		at(60, KindTurnEnded),
		at(61, KindFinishSignal),
	}
	check := func(name string, mark Mark, now time.Time, want Status) {
		t.Helper()
		if got := Decide(FactsFrom(events, mark, now)); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("after the finish signal", Mark{At: t0}, secs(70), status(ReadyForReview))

	events = append(events, at(100, KindPrompt))
	followUp := Mark{At: secs(100), PushedHead: "aaa"}
	check("follow-up sent", followUp, secs(101), status(Working))
	// A caller that still passes the first mark gets the same answer.
	check("follow-up sent, old mark", Mark{At: t0}, secs(101), status(Working))

	events = append(events, at(102, KindTurnStarted))
	check("agent working on the follow-up", followUp, secs(150), status(Working))

	events = append(events, at(200, KindTurnEnded))
	check("question with no new finish signal", followUp, secs(201), blocked(Question))

	events = append(events, at(250, KindFinishSignal))
	check("new finish signal", followUp, secs(251), status(ReadyForReview))
}

// FR-041: a follow-up typed while attached arrives as a turn start, with no
// prompt event from Focus. The finish signal from before it no longer
// counts, so a question at the end of that turn is Blocked, not Ready for
// review (US2.5).
func TestFactsFromTypedFollowUpNeedsANewFinishSignal(t *testing.T) {
	mark := Mark{At: t0}
	events := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		at(60, KindTurnEnded),
		at(61, KindFinishSignal),
	}
	check := func(name string, want Status) {
		t.Helper()
		if got := Decide(FactsFrom(events, mark, secs(1000))); got != want {
			t.Errorf("%s: got %v, want %v", name, got, want)
		}
	}
	check("after the finish signal", status(ReadyForReview))

	events = append(events, at(100, KindTurnStarted))
	check("follow-up typed while attached", status(Working))
	if f := FactsFrom(events, mark, secs(1000)); f.FinishSignal {
		t.Errorf("FinishSignal is still set after a new turn started: %+v", f)
	}

	events = append(events, at(200, KindTurnEnded))
	check("question with no new finish signal", blocked(Question))

	events = append(events, at(201, KindFinishSignal))
	check("new finish signal", status(ReadyForReview))

	// A clean exit after the turn keeps only a signal given in it.
	events = append(events, at(300, KindTurnStarted), at(400, KindTurnEnded),
		Event{Time: secs(401), Kind: KindExit, Exit: Exit{Kind: ExitedClean}})
	check("clean exit with no signal since the typed prompt", status(Stopped))
}

func TestFactsFromPromptWindow(t *testing.T) {
	mark := Mark{At: t0}
	tests := []struct {
		name   string
		events []Event
		now    time.Time
		want   bool
	}{
		{"opens on a prompt", []Event{at(0, KindPrompt)}, secs(0), true},
		{"still open just before 30 s", []Event{at(0, KindPrompt)}, secs(29.999), true},
		{"closed at 30 s", []Event{at(0, KindPrompt)}, secs(30), false},
		{"opens on the mark with no prompt event", nil, secs(10), true},
		{"closes on the first hook event", []Event{at(0, KindPrompt), at(3, KindTurnEnded)}, secs(10), false},
		{"closes on an exit", []Event{at(0, KindPrompt), {Time: secs(3), Kind: KindExit, Exit: Exit{Kind: ExitedClean}}}, secs(10), false},
		{"a Focus event keeps it open", []Event{at(0, KindPrompt), at(3, KindPermissionReleased)}, secs(10), true},
		{"a resume closes it", []Event{at(0, KindPrompt), at(3, KindResume)}, secs(10), false},
		{"reopens on a later prompt", []Event{at(0, KindPrompt), at(3, KindTurnEnded), at(40, KindPrompt)}, secs(60), true},
		{"later prompt's window closes too", []Event{at(0, KindPrompt), at(3, KindTurnEnded), at(40, KindPrompt)}, secs(70), false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := FactsFrom(tt.events, mark, tt.now).MidTurn; got != tt.want {
				t.Errorf("MidTurn = %v, want %v", got, tt.want)
			}
		})
	}

	// With no mark there was no prompt, so there is no window.
	if got := FactsFrom(nil, Mark{}, secs(1)); got.MidTurn {
		t.Errorf("no mark: MidTurn = true, want false")
	}
	// After the window closes with no hook event, Focus can't tell.
	if got := Decide(FactsFrom([]Event{at(0, KindPrompt)}, mark, secs(31))); got != blocked(Unclear) {
		t.Errorf("window closed with no hook event: got %v, want Blocked: unclear", got)
	}
}

func TestFactsFromPermission(t *testing.T) {
	mark := Mark{At: t0}
	asking := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		at(2, KindToolStarted),
		{Time: secs(3), Kind: KindPermissionRequest, Tool: "Bash"},
	}
	f := FactsFrom(asking, mark, secs(10))
	if f.Permission == nil || f.Permission.Tool != "Bash" {
		t.Fatalf("Permission = %+v, want pending for Bash", f.Permission)
	}
	if got := Decide(f); got != blocked(Permission) {
		t.Errorf("pending: got %v, want Blocked: permission", got)
	}

	tests := []struct {
		name string
		next Kind
		want Status
	}{
		{"clears on the next tool ending", KindToolEnded, status(Working)},
		{"clears on the next tool starting", KindToolStarted, status(Working)},
		{"clears when answered", KindPermissionAnswered, status(Working)},
		{"clears when released", KindPermissionReleased, status(Working)},
		{"clears when the turn ends", KindTurnEnded, blocked(Question)},
		{"clears on an idle prompt", KindIdlePrompt, blocked(Question)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			events := append(append([]Event(nil), asking...), at(4, tt.next))
			f := FactsFrom(events, mark, secs(10))
			if f.Permission != nil {
				t.Errorf("Permission = %+v, want nil", f.Permission)
			}
			if got := Decide(f); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}
}

// An interrupt brings no turn-ended event; the idle_prompt notification after
// it ends the turn.
func TestFactsFromIdlePromptAfterAnInterrupt(t *testing.T) {
	events := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		at(2, KindToolStarted),
		at(65, KindIdlePrompt),
	}
	f := FactsFrom(events, Mark{At: t0}, secs(70))
	if f.MidTurn || !f.TurnEnded {
		t.Errorf("MidTurn = %v, TurnEnded = %v; want false, true", f.MidTurn, f.TurnEnded)
	}
	if got := Decide(f); got != blocked(Question) {
		t.Errorf("got %v, want Blocked: question", got)
	}
}

func TestFactsFromLimitOrLogin(t *testing.T) {
	events := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		{Time: secs(2), Kind: KindLimitOrLogin, Limit: Billing},
	}
	f := FactsFrom(events, Mark{At: t0}, secs(3))
	if f.LimitOrLogin == nil || f.LimitOrLogin.Kind != Billing {
		t.Fatalf("LimitOrLogin = %+v, want billing", f.LimitOrLogin)
	}
	if got := Decide(f); got != blocked(LimitOrLogin) {
		t.Errorf("got %v, want Blocked: limit or login", got)
	}

	// The developer attaches and types a prompt: a new turn clears it.
	events = append(events, at(30, KindTurnStarted))
	f = FactsFrom(events, Mark{At: t0}, secs(31))
	if f.LimitOrLogin != nil {
		t.Errorf("after a new turn: LimitOrLogin = %+v, want nil", f.LimitOrLogin)
	}
	if got := Decide(f); got != status(Working) {
		t.Errorf("after a new turn: got %v, want Working", got)
	}
}

// A turn the agent starts by itself is mid-turn and clears what the agent waited
// on, but keeps the finish signal, which a turn from a prompt doesn't.
func TestFactsFromTurnContinued(t *testing.T) {
	events := []Event{
		at(0, KindPrompt),
		at(1, KindTurnStarted),
		at(5, KindFinishSignal),
		{Time: secs(6), Kind: KindPermissionRequest, Tool: "Bash"},
		{Time: secs(7), Kind: KindLimitOrLogin, Limit: UsageLimit},
		at(8, KindTurnEnded),
	}
	for kind, signal := range map[Kind]bool{KindTurnContinued: true, KindTurnStarted: false} {
		got := FactsFrom(append(events[:len(events):len(events)], at(20, kind)), Mark{At: t0}, secs(21))
		if want := (Facts{MidTurn: true, FinishSignal: signal}); !reflect.DeepEqual(got, want) {
			t.Errorf("kind %v: FactsFrom = %+v, want %+v", kind, got, want)
		}
	}
}

func TestFactsFromStopAndExit(t *testing.T) {
	mark := Mark{At: t0}
	crash := Event{Time: secs(10), Kind: KindExit, Exit: Exit{Kind: ExitedCrashed, Status: 1}}
	clean := Event{Time: secs(20), Kind: KindExit, Exit: Exit{Kind: ExitedClean}}
	tests := []struct {
		name   string
		events []Event
		want   Status
	}{
		{"stopped", []Event{at(0, KindPrompt), at(1, KindTurnStarted), at(5, KindStop)}, status(Stopped)},
		{"stopped, then resumed", []Event{at(0, KindPrompt), at(5, KindStop), at(30, KindResume)}, blocked(Unclear)},
		{"stopped, then a follow-up", []Event{at(0, KindPrompt), at(5, KindStop), at(30, KindPrompt)}, status(Working)},
		{"crashed", []Event{at(0, KindPrompt), at(1, KindTurnStarted), crash}, status(Failed)},
		{"crashed, then resumed", []Event{at(0, KindPrompt), crash, at(30, KindResume), at(31, KindTurnStarted)}, status(Working)},
		{"crashed, then a follow-up", []Event{at(0, KindPrompt), crash, at(30, KindPrompt)}, status(Working)},
		{"a clean exit doesn't hide a crash", []Event{at(0, KindPrompt), crash, clean}, status(Failed)},
		{"clean exit, no finish signal", []Event{at(0, KindPrompt), at(1, KindTurnStarted), clean}, status(Stopped)},
		{"clean exit after the finish signal", []Event{at(0, KindPrompt), at(1, KindTurnStarted), at(15, KindFinishSignal), clean}, status(ReadyForReview)},
		{"clean exit, then resumed", []Event{at(0, KindPrompt), clean, at(30, KindResume)}, blocked(Unclear)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(FactsFrom(tt.events, mark, secs(31))); got != tt.want {
				t.Errorf("got %v, want %v", got, tt.want)
			}
		})
	}

	f := FactsFrom([]Event{at(0, KindPrompt), crash}, mark, secs(11))
	if f.Exit.Status != 1 {
		t.Errorf("Exit.Status = %d, want 1", f.Exit.Status)
	}
}

func TestFactsFromNoMark(t *testing.T) {
	// A session with no prompt yet: every event counts, and there is no
	// prompt window.
	events := []Event{at(-10, KindTurnStarted), at(-5, KindTurnEnded)}
	f := FactsFrom(events, Mark{}, secs(0))
	if !reflect.DeepEqual(f, Facts{TurnEnded: true}) {
		t.Errorf("FactsFrom = %+v, want only TurnEnded", f)
	}
	if got := Decide(FactsFrom(nil, Mark{}, secs(0))); got != blocked(Unclear) {
		t.Errorf("no events, no mark: got %v, want Blocked: unclear", got)
	}
}
