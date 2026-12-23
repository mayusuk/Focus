package main

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/tracker"
)

// ticketList is a tracker with these tickets.
type ticketList []tracker.Ticket

func (l ticketList) List(context.Context, config.Project) ([]tracker.Ticket, error) { return l, nil }

func (l ticketList) Get(_ context.Context, _ config.Project, id tracker.TicketID) (tracker.Ticket, error) {
	for _, t := range l {
		if t.ID() == id {
			return t, nil
		}
	}
	return tracker.Ticket{}, errors.New("no such ticket")
}

// loginAs is a core.LoginReader.
type loginAs string

func (l loginAs) Login(context.Context) (string, error) { return string(l), nil }

// TestWorkflowStartsOneAfterAnotherInTmux: in Focus's own tmux server, a
// workflow with a limit of 1 takes the first of two tickets, and the second
// only once the first session is Ready for review (US14.4).
func TestWorkflowStartsOneAfterAnotherInTmux(t *testing.T) {
	wf := &config.Workflow{Name: "ship", Finish: config.FinishPush, AutoStart: true, MaxSessions: 1, Template: "Do {{ticket.title}}.\n"}
	r := newTmuxDispatch(t, "prompt\nsleep 1000\ncommit\npush\nask Pushed it.\nwait\n", wf)
	ctx := context.Background()
	tickets := ticketList{r.ticket, r.ticket}
	tickets[1].Number, tickets[1].Title = 8, "Read the store"
	r.d.Tracker = tickets
	var backlog []store.Ticket
	for _, k := range tickets {
		backlog = append(backlog, store.Ticket{Repo: k.Repo, Number: k.Number, Title: k.Title, Author: "dev", State: "OPEN"})
	}
	if err := r.st.ReplaceTickets(ctx, r.project.Name, backlog, time.Now()); err != nil {
		t.Fatal(err)
	}

	starts := &workflowStarts{
		build: func() *core.Scheduler {
			return &core.Scheduler{Store: r.st, Dispatch: r.d.Dispatch, Login: loginAs("dev")}
		},
		report: func(err error) { t.Errorf("a pass failed: %v", err) },
		kicked: make(chan struct{}, 1),
	}
	starts.Start(ctx)
	defer starts.Stop()
	starts.SetProjects([]config.Project{r.project})

	var all []store.Session
	for deadline := time.Now().Add(3 * stateDeadline); len(all) < 2; time.Sleep(50 * time.Millisecond) {
		starts.kick() // as the poller's passes do, but sooner
		var err error
		if all, err = r.st.ActiveSessions(ctx); err != nil {
			t.Fatal(err)
		}
		if len(all) > 0 {
			r.id = all[0].ID
		}
		if time.Now().After(deadline) {
			t.Fatalf("no second session; the first is %+v", all)
		}
	}
	if all[0].TicketNumber != 7 || all[1].TicketNumber != 8 {
		t.Errorf("started #%d, then #%d; want #7, then #8", all[0].TicketNumber, all[1].TicketNumber)
	}
	if all[0].State != core.StateName(itReady.State) {
		t.Errorf("the second session started while the first was %s", all[0].State)
	}
	for _, s := range all {
		if s.Origin != store.OriginWorkflow || s.Workflow != "ship" {
			t.Errorf("session %s has origin %q, workflow %q", s.ID, s.Origin, s.Workflow)
		}
	}
	r.id = all[1].ID
	r.waitFor("the second Ready for review", itReady, nil)
	for _, s := range starts.Take() {
		if s.Err != nil {
			t.Errorf("the start of %s failed: %v", s.Ticket, s.Err)
		}
	}
}
