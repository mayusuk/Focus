package rules

import "testing"

func TestGroupState(t *testing.T) {
	working := status(Working)
	ready := status(ReadyForReview)
	done := status(Done)
	failed := status(Failed)
	stopped := status(Stopped)

	tests := []struct {
		name     string
		sessions []Status
		want     Status
	}{
		// "The group MUST show Blocked if any session is Blocked, or Failed
		// if any has failed."
		{"one blocked", []Status{working, blocked(Question), ready}, blocked(Question)},
		{"first blocked reason wins", []Status{blocked(Permission), blocked(Unclear)}, blocked(Permission)},
		{"one failed", []Status{done, failed, ready}, failed},
		{"blocked wins over failed", []Status{failed, blocked(LimitOrLogin)}, blocked(LimitOrLogin)},
		// "Otherwise it is Ready for review once every session is ready or
		// Done,"
		{"all ready", []Status{ready, ready}, ready},
		{"ready and done", []Status{done, ready, done}, ready},
		// "and Done once all are Done;"
		{"all done", []Status{done, done}, done},
		{"one session, done", []Status{done}, done},
		// "until then it is Working."
		{"one working", []Status{ready, working, done}, working},
		{"one stopped", []Status{done, stopped}, working},
		// No sessions: Focus can't tell.
		{"empty", nil, blocked(Unclear)},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := GroupState(tt.sessions); got != tt.want {
				t.Errorf("GroupState(%v) = %v, want %v", tt.sessions, got, tt.want)
			}
		})
	}
}
