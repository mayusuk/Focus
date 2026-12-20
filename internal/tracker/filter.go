package tracker

import "strings"

// Filter narrows a backlog by label and assignee (FR-004). A ticket matches
// when it has any of the chosen labels, and any of the chosen assignees (or
// no assignee, when Unassigned is chosen). A side with nothing chosen
// matches every ticket. Labels and logins compare without case, as GitHub
// compares them.
type Filter struct {
	Labels    []string
	Assignees []string
	// Unassigned matches tickets with no assignee, alone or beside
	// Assignees.
	Unassigned bool
}

// Empty says whether the filter matches every ticket.
func (f Filter) Empty() bool {
	return len(f.Labels) == 0 && len(f.Assignees) == 0 && !f.Unassigned
}

// Match says whether t passes the filter.
func (f Filter) Match(t Ticket) bool {
	if len(f.Labels) > 0 && !anyIn(t.Labels, f.Labels) {
		return false
	}
	if len(f.Assignees) > 0 || f.Unassigned {
		unassigned := f.Unassigned && len(t.Assignees) == 0
		if !unassigned && !anyIn(t.Assignees, f.Assignees) {
			return false
		}
	}
	return true
}

// Apply returns the tickets that pass the filter, in their order. It
// leaves tickets as it found them, Position included, and allocates a new
// slice.
func (f Filter) Apply(tickets []Ticket) []Ticket {
	out := make([]Ticket, 0, len(tickets))
	for _, t := range tickets {
		if f.Match(t) {
			out = append(out, t)
		}
	}
	return out
}

func anyIn(have, want []string) bool {
	for _, h := range have {
		for _, w := range want {
			if strings.EqualFold(h, w) {
				return true
			}
		}
	}
	return false
}
