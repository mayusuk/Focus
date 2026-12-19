package rules

import "testing"

func TestDecide(t *testing.T) {
	crashed := Exit{Kind: ExitedCrashed, Status: 1}
	clean := Exit{Kind: ExitedClean}
	perm := &PendingPermission{Tool: "Bash"}
	limit := &Limit{Kind: UsageLimit}

	tests := []struct {
		name  string
		facts Facts
		want  Status
	}{
		// One case per rule row.
		{"1 stopped by the developer", Facts{StoppedByUser: true, MidTurn: true}, status(Stopped)},
		{"2 marked done", Facts{MarkedDone: true, TurnEnded: true}, status(Done)},
		{"3 PR merged, not mid-turn", Facts{PRMerged: true, TurnEnded: true}, status(Done)},
		{"4 crashed", Facts{Exit: crashed}, status(Failed)},
		{"5 permission waiting", Facts{MidTurn: true, Permission: perm}, blocked(Permission)},
		{"6 limit or login", Facts{TurnEnded: true, LimitOrLogin: limit}, blocked(LimitOrLogin)},
		{"7 mid-turn", Facts{MidTurn: true}, status(Working)},
		{"8 turn ended after the finish signal", Facts{TurnEnded: true, FinishSignal: true}, status(ReadyForReview)},
		{"8 clean exit after the finish signal", Facts{Exit: clean, FinishSignal: true}, status(ReadyForReview)},
		{"9 clean exit, no finish signal", Facts{Exit: clean}, status(Stopped)},
		{"10 turn ended, no finish signal", Facts{TurnEnded: true}, blocked(Question)},
		{"11 no facts at all", Facts{}, blocked(Unclear)},

		// The order matters.
		{"1 before 2: stopped and marked done", Facts{StoppedByUser: true, MarkedDone: true}, status(Stopped)},
		{"2 before 4: marked done after a crash", Facts{MarkedDone: true, Exit: crashed}, status(Done)},
		{"3 before 4: merged, then crashed", Facts{PRMerged: true, Exit: crashed}, status(Done)},
		{"3 needs not mid-turn: merged while mid-turn", Facts{PRMerged: true, MidTurn: true}, status(Working)},
		{"4 before 5: crashed with a permission waiting", Facts{Exit: crashed, Permission: perm}, status(Failed)},
		{"5 before 6: permission and limit", Facts{Permission: perm, LimitOrLogin: limit}, blocked(Permission)},
		{"6 before 7: limit while mid-turn", Facts{MidTurn: true, LimitOrLogin: limit}, blocked(LimitOrLogin)},
		{"7 before 8: mid-turn with the finish signal", Facts{MidTurn: true, FinishSignal: true}, status(Working)},
		{"8 before 9: finish signal and clean exit", Facts{Exit: clean, FinishSignal: true}, status(ReadyForReview)},
		{"8 needs idle: finish signal alone", Facts{FinishSignal: true}, blocked(Unclear)},
		{"9 before 10: turn ended, then clean exit", Facts{TurnEnded: true, Exit: clean}, status(Stopped)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := Decide(tt.facts); got != tt.want {
				t.Errorf("Decide(%+v) = %v, want %v", tt.facts, got, tt.want)
			}
		})
	}
}

func TestIdle(t *testing.T) {
	tests := []struct {
		name  string
		facts Facts
		want  bool
	}{
		{"turn ended", Facts{TurnEnded: true}, true},
		{"clean exit", Facts{Exit: Exit{Kind: ExitedClean}}, true},
		{"crashed", Facts{Exit: Exit{Kind: ExitedCrashed, Status: 2}}, false},
		{"mid-turn", Facts{MidTurn: true}, false},
		{"nothing", Facts{}, false},
	}
	for _, tt := range tests {
		if got := tt.facts.Idle(); got != tt.want {
			t.Errorf("%s: Idle() = %v, want %v", tt.name, got, tt.want)
		}
	}
}

func TestExit(t *testing.T) {
	tests := []struct {
		exit           Exit
		crashed, clean bool
	}{
		{Exit{}, false, false},
		{Exit{Kind: ExitedClean}, false, true},
		{Exit{Kind: ExitedCrashed, Status: 137}, true, false},
	}
	for _, tt := range tests {
		if got := tt.exit.Crashed(); got != tt.crashed {
			t.Errorf("%+v.Crashed() = %v, want %v", tt.exit, got, tt.crashed)
		}
		if got := tt.exit.Clean(); got != tt.clean {
			t.Errorf("%+v.Clean() = %v, want %v", tt.exit, got, tt.clean)
		}
	}
}

func TestStatusString(t *testing.T) {
	tests := []struct {
		status Status
		want   string
	}{
		{status(Working), "Working"},
		{blocked(Permission), "Blocked: permission"},
		{blocked(LimitOrLogin), "Blocked: limit or login"},
		{blocked(Question), "Blocked: question"},
		{blocked(Unclear), "Blocked: unclear"},
		{status(ReadyForReview), "Ready for review"},
		{status(Done), "Done"},
		{status(Failed), "Failed"},
		{status(Stopped), "Stopped"},
	}
	for _, tt := range tests {
		if got := tt.status.String(); got != tt.want {
			t.Errorf("String() = %q, want %q", got, tt.want)
		}
	}
}

func TestLimitKindString(t *testing.T) {
	for k, want := range map[LimitKind]string{
		UsageLimit:   "usage limit",
		LoginExpired: "login expired",
		Billing:      "billing",
	} {
		if got := k.String(); got != want {
			t.Errorf("LimitKind(%d).String() = %q, want %q", k, got, want)
		}
	}
}
