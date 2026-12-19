package tracker

import (
	"reflect"
	"testing"
)

func backlog() []Ticket {
	return []Ticket{
		{Repo: "acme/api", Number: 1, Labels: []string{"bug"}, Assignees: []string{"dev1"}, Position: 0},
		{Repo: "acme/api", Number: 2, Labels: []string{"feature"}, Position: 1},
		{Repo: "acme/web", Number: 3, Labels: []string{"bug", "ui"}, Assignees: []string{"dev2"}, Position: 2},
		{Repo: "acme/web", Number: 4, Position: 3},
		{Repo: "acme/web", Number: 5, Labels: []string{"Feature"}, Assignees: []string{"dev1", "dev2"}, Position: 4},
	}
}

func numbers(ts []Ticket) []int {
	out := []int{}
	for _, t := range ts {
		out = append(out, t.Number)
	}
	return out
}

func TestFilter(t *testing.T) {
	tests := []struct {
		name string
		f    Filter
		want []int
	}{
		{"none", Filter{}, []int{1, 2, 3, 4, 5}},
		{"one label", Filter{Labels: []string{"bug"}}, []int{1, 3}},
		{"any of two labels", Filter{Labels: []string{"ui", "feature"}}, []int{2, 3, 5}},
		{"label without case", Filter{Labels: []string{"FEATURE"}}, []int{2, 5}},
		{"label nobody has", Filter{Labels: []string{"wontfix"}}, []int{}},
		{"one assignee", Filter{Assignees: []string{"dev1"}}, []int{1, 5}},
		{"any of two assignees", Filter{Assignees: []string{"dev1", "dev2"}}, []int{1, 3, 5}},
		{"assignee without case", Filter{Assignees: []string{"DEV2"}}, []int{3, 5}},
		{"unassigned", Filter{Unassigned: true}, []int{2, 4}},
		{"unassigned or an assignee", Filter{Assignees: []string{"dev2"}, Unassigned: true}, []int{2, 3, 4, 5}},
		{"label and assignee", Filter{Labels: []string{"bug"}, Assignees: []string{"dev2"}}, []int{3}},
		{"label and unassigned", Filter{Labels: []string{"feature"}, Unassigned: true}, []int{2}},
		{"labels and assignees", Filter{Labels: []string{"bug", "feature"}, Assignees: []string{"dev1"}}, []int{1, 5}},
		{"label and assignee, no ticket has both", Filter{Labels: []string{"ui"}, Assignees: []string{"dev1"}}, []int{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := tt.f.Apply(backlog())
			if !reflect.DeepEqual(numbers(got), tt.want) {
				t.Errorf("Apply = %v, want %v", numbers(got), tt.want)
			}
			if tt.f.Empty() != (tt.name == "none") {
				t.Errorf("Empty = %v", tt.f.Empty())
			}
		})
	}
}

func TestFilterKeepsPositions(t *testing.T) {
	got := Filter{Labels: []string{"bug"}}.Apply(backlog())
	if got[1].Position != 2 {
		t.Errorf("position = %d, want the ticket's own 2", got[1].Position)
	}
	if out := (Filter{}).Apply(nil); out == nil || len(out) != 0 {
		t.Errorf("Apply(nil) = %#v, want an empty slice", out)
	}
}

func TestTicketID(t *testing.T) {
	tk := Ticket{Repo: "acme/api", Number: 40}
	if tk.ID() != (TicketID{Repo: "acme/api", Number: 40}) || tk.ID().String() != "acme/api#40" {
		t.Errorf("ID = %v", tk.ID())
	}
}
