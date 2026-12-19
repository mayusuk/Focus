package codehost

import "testing"

func TestCheckResult(t *testing.T) {
	for _, tc := range []struct {
		state, conclusion string
		want              Result
	}{
		// Check runs: the status until they complete, then the conclusion.
		{"QUEUED", "", Pending},
		{"IN_PROGRESS", "", Pending},
		{"WAITING", "", Pending},
		{"REQUESTED", "", Pending},
		{"COMPLETED", "SUCCESS", Passed},
		{"COMPLETED", "FAILURE", Failed},
		{"COMPLETED", "CANCELLED", Failed},
		{"COMPLETED", "TIMED_OUT", Failed},
		{"COMPLETED", "ACTION_REQUIRED", Failed},
		{"COMPLETED", "STARTUP_FAILURE", Failed},
		{"COMPLETED", "SKIPPED", Skipped},
		{"COMPLETED", "NEUTRAL", Skipped},
		{"COMPLETED", "STALE", Pending},
		{"COMPLETED", "", Pending},
		// Commit statuses: the state alone.
		{"SUCCESS", "", Passed},
		{"FAILURE", "", Failed},
		{"ERROR", "", Failed},
		{"PENDING", "", Pending},
		{"EXPECTED", "", Pending},
		// Something GitHub adds later.
		{"SOMETHING_NEW", "", Pending},
	} {
		c := Check{Name: "x", State: tc.state, Conclusion: tc.conclusion}
		if got := c.Result(); got != tc.want {
			t.Errorf("%s/%s: %s, want %s", tc.state, tc.conclusion, got, tc.want)
		}
	}
}

func TestResultString(t *testing.T) {
	for r, want := range map[Result]string{Pending: "pending", Passed: "passed", Failed: "failed", Skipped: "skipped"} {
		if got := r.String(); got != want {
			t.Errorf("%d: %q, want %q", r, got, want)
		}
	}
}
