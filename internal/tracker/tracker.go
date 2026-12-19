// Package tracker holds the contract every ticket source meets, and the
// types they share (plan.md, Interfaces, Tracker). GitHub Issues is the one
// tracker in version 1, in tracker/github; Jira comes later as another
// folder, with nothing else changing (FR-005). Trackers only read: Focus
// never changes a ticket (FR-006).
package tracker

import (
	"context"
	"fmt"
	"time"

	"github.com/mayusuk/focus/internal/config"
)

// Tracker is written exactly as plan.md's Interfaces section gives it.
type Tracker interface {
	List(ctx context.Context, p config.Project) ([]Ticket, error)           // all repos, tracker order
	Get(ctx context.Context, p config.Project, id TicketID) (Ticket, error) // with comments
}

// TicketID names one ticket: its repository and its number there.
type TicketID struct {
	Repo   string // owner/name
	Number int
}

func (id TicketID) String() string { return fmt.Sprintf("%s#%d", id.Repo, id.Number) }

// Ticket is one ticket of a project's backlog.
type Ticket struct {
	// Repo is the repository's owner/name, spelled as the project's
	// config gives it, so it matches the project's repos as written.
	Repo      string
	Number    int
	Title     string
	Body      string
	Author    string // empty when the account was deleted
	Labels    []string
	Assignees []string
	State     string // OPEN or CLOSED, as GitHub writes it
	URL       string
	Created   time.Time
	// Comments are in the order they were written. List leaves them out;
	// Get fills them in.
	Comments []Comment
	// Position is the ticket's place in the order List returned, from 0,
	// which is what the store keeps (store.Ticket.Position).
	Position int
}

// ID returns the ticket's TicketID.
func (t Ticket) ID() TicketID { return TicketID{Repo: t.Repo, Number: t.Number} }

// Comment is one comment on a ticket.
type Comment struct {
	Author string // empty when the account was deleted
	Time   time.Time
	Body   string
}
