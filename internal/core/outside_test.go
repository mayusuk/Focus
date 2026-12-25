package core

import (
	"encoding/json"
	"math/rand"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// TestOutsideKeepsWhatTheRulesNeed: after any run of events, the few an
// outside session keeps give the state that all of them give.
func TestOutsideKeepsWhatTheRulesNeed(t *testing.T) {
	kinds := []rules.Kind{rules.KindTurnStarted, rules.KindTurnContinued, rules.KindToolStarted, rules.KindToolEnded,
		rules.KindPermissionRequest, rules.KindTurnEnded, rules.KindIdlePrompt, rules.KindLimitOrLogin}
	rng := rand.New(rand.NewSource(1))
	for run := range 500 {
		var s store.OutsideSession
		var all []rules.Event
		var names []string
		for i := range 12 {
			at := time.Date(2026, 12, 23, 9, 0, i, 0, time.UTC)
			e := agent.Event{Kind: kinds[rng.Intn(len(kinds))], Tool: "Bash", Message: "text", Limit: rules.LoginExpired}
			ev, _ := e.Rules(at)
			all, names = append(all, ev), append(names, KindName(e.Kind))
			decideOutside(&s, e, at)

			want := rules.Decide(rules.FactsFrom(all, rules.Mark{}, at))
			if got, ok := ParseStatus(s.State, s.Reason); !ok || got != want {
				t.Fatalf("run %d, after %v: %v, want %v; kept %s", run, names, got, want, s.Events)
			}
			var kept []outsideEvent
			if err := json.Unmarshal(s.Events, &kept); err != nil || len(kept) > 3 {
				t.Fatalf("run %d, after %v: kept %s, %v; want at most a turn's start, a limit and the latest", run, names, s.Events, err)
			}
		}
	}
}

// TestOutsideUnreadableEvents: events that can't be read are left behind.
func TestOutsideUnreadableEvents(t *testing.T) {
	s := store.OutsideSession{Events: json.RawMessage(`{"not":"a list"}`)}
	decideOutside(&s, agent.Event{Kind: rules.KindTurnStarted}, time.Now())
	if s.State != StateName(rules.Working) {
		t.Errorf("state %q, want working", s.State)
	}
}
