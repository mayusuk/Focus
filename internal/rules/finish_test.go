package rules

import (
	"testing"
	"time"
)

func TestPRSignal(t *testing.T) {
	first := Mark{At: t0}
	followUp := Mark{At: t0, PushedHead: "aaa"}
	tests := []struct {
		name string
		mark Mark
		pr   *PullRequest
		want bool
	}{
		{"nothing pushed at the first prompt, any PR", first, &PullRequest{Head: "aaa"}, true},
		{"first prompt, no PR", first, nil, false},
		{"PR opened before the latest prompt, no new commits", followUp, &PullRequest{Head: "aaa"}, false},
		{"new commits reached the open PR", followUp, &PullRequest{Head: "bbb"}, true},
		{"follow-up, no PR", followUp, nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PRSignal(tt.mark, tt.pr); got != tt.want {
				t.Errorf("PRSignal(%+v, %+v) = %v, want %v", tt.mark, tt.pr, got, tt.want)
			}
		})
	}
}

func TestPushSignal(t *testing.T) {
	tests := []struct {
		name   string
		mark   Mark
		pushed string
		want   bool
	}{
		{"first push after the first prompt", Mark{At: t0}, "aaa", true},
		{"nothing pushed yet", Mark{At: t0}, "", false},
		{"pushed head unchanged since the mark", Mark{At: t0, PushedHead: "aaa"}, "aaa", false},
		{"new push since the mark", Mark{At: t0, PushedHead: "aaa"}, "bbb", true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := PushSignal(tt.mark, tt.pushed); got != tt.want {
				t.Errorf("PushSignal(%+v, %q) = %v, want %v", tt.mark, tt.pushed, got, tt.want)
			}
		})
	}
}

func TestDoneSignal(t *testing.T) {
	mark := Mark{At: t0}
	tests := []struct {
		name   string
		events []Event
		want   bool
	}{
		{"focus done after the mark", []Event{at(0, KindPrompt), at(5, KindTurnStarted), at(60, KindAgentDone), at(61, KindTurnEnded)}, true},
		{"no focus done", []Event{at(0, KindPrompt), at(60, KindTurnEnded)}, false},
		{"focus done before the mark", []Event{at(-60, KindAgentDone), at(0, KindPrompt), at(60, KindTurnEnded)}, false},
		{"focus done, then a follow-up", []Event{at(10, KindAgentDone), at(20, KindPrompt), at(60, KindTurnEnded)}, false},
		{"focus done, then a resume", []Event{at(10, KindAgentDone), at(20, KindResume)}, false},
		{"focus done, then a prompt typed while attached", []Event{at(0, KindPrompt), at(1, KindTurnStarted),
			at(10, KindAgentDone), at(11, KindTurnEnded), at(20, KindTurnStarted), at(60, KindTurnEnded)}, false},
		{"focus done in a turn started by a typed prompt", []Event{at(0, KindPrompt), at(1, KindTurnStarted),
			at(11, KindTurnEnded), at(20, KindTurnStarted), at(50, KindAgentDone), at(60, KindTurnEnded)}, true},
		{"focus done, then a turn the agent started by itself", []Event{at(0, KindPrompt), at(1, KindTurnStarted),
			at(10, KindAgentDone), at(11, KindTurnEnded), at(20, KindTurnContinued), at(60, KindTurnEnded)}, true},
		{"no events", nil, false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := DoneSignal(tt.events, mark); got != tt.want {
				t.Errorf("DoneSignal = %v, want %v", got, tt.want)
			}
		})
	}
}

// at is an event of kind k, secs seconds after t0.
func at(secs int, k Kind) Event {
	return Event{Time: t0.Add(time.Duration(secs) * time.Second), Kind: k}
}

var t0 = time.Date(2026, 12, 19, 10, 0, 0, 0, time.UTC)
