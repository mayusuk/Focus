package tui

import (
	"testing"

	"github.com/mayusuk/focus/internal/store"
)

// TestLoadReadsTheSessionsOwnTicket: a session working on acme/web#7 in
// acme/api shows acme/web#7's state, not acme/api#7's (#95 F1).
func TestLoadReadsTheSessionsOwnTicket(t *testing.T) {
	st := newStore(t)
	for _, s := range []store.Session{
		{ID: "cross", Project: "api", Repo: "acme/api", TicketRepo: "acme/web", TicketNumber: 7, Origin: store.OriginFocus},
		// Stored before ticket_repo: its repo is its ticket's.
		{ID: "old", Project: "api", Repo: "acme/api", TicketNumber: 8, Origin: store.OriginFocus},
	} {
		if _, err := st.InsertSession(ctx, s); err != nil {
			t.Fatal(err)
		}
	}
	tickets := []store.Ticket{
		{Repo: "acme/api", Number: 7, Title: "api's seven", State: "OPEN"},
		{Repo: "acme/web", Number: 7, Title: "web's seven", State: "CLOSED", OffList: true},
		{Repo: "acme/api", Number: 8, Title: "api's eight", State: "OPEN"},
	}
	if err := st.ReplaceTickets(ctx, "api", tickets, tNow); err != nil {
		t.Fatal(err)
	}
	v := NewProjectView(ProjectOptions{})
	v.ShowProject("api")
	got, err := v.Load(ctx, st)
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"cross": "web's seven", "old": "api's eight"}
	for _, sd := range got.(projectData).sessions {
		if sd.ticket == nil || sd.ticket.Title != want[sd.session.ID] {
			t.Errorf("session %s's ticket = %+v, want %q", sd.session.ID, sd.ticket, want[sd.session.ID])
		}
	}
}
