package core

import (
	"errors"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// SchedulerState is what a Scheduler knows that the store doesn't
// (Scheduler.State).
type SchedulerState struct {
	// Login is the developer's login at the tracker, empty until it is read,
	// and LoginErr why the last read of it failed.
	Login    string
	LoginErr error
	// Down says of each agent that couldn't run when it was last tried why
	// not, by the agent's name.
	Down map[string]error
	// Waiting says of each workflow that waits after a failed start why that
	// failed, by the workflow's name.
	Waiting map[string]error
}

// Wait is why a workflow with auto_start starts nothing in a project now.
type Wait int

const (
	// NotWaiting: it starts the next ticket, or its limit is reached by
	// sessions that run.
	NotWaiting Wait = iota
	// WaitFailed: its slots are taken, one of them by a Failed session.
	WaitFailed
	// WaitLogin: the developer's login can't be read.
	WaitLogin
	// WaitBacklog: the backlog hasn't been read, or is stale.
	WaitBacklog
	// WaitTicket: the backlog has no ticket of the developer's that wasn't
	// dispatched before.
	WaitTicket
	// WaitAgent: the project's agent can't run.
	WaitAgent
	// WaitRetry: the last start failed less than SchedulerRetry ago.
	WaitRetry
)

// StandingFacts is all that StandingOf decides from.
type StandingFacts struct {
	Project config.Project
	// Sessions are every project's unarchived sessions, since projects can
	// share a workflow, and Taken every ticket ever dispatched.
	Sessions []store.Session
	Taken    []store.TakenTicket
	// Backlog is the project's.
	Backlog store.TicketSet
	State   SchedulerState
	Now     time.Time
}

// Standing is how a project's workflow with auto_start stands.
type Standing struct {
	Workflow string
	// Running are the sessions the workflow started that count toward its
	// limit, in any project, without the Failed ones.
	Running, Limit int
	Wait           Wait
	// Failed is the Failed session that holds a slot, for WaitFailed.
	Failed store.Session
	// Err is the failure behind WaitLogin, WaitAgent and WaitRetry.
	Err error
}

// StandingOf says how in.Project's workflow stands, and false when it has none
// with auto_start. It decides as nextStarts does, and is a pure function.
func StandingOf(in StandingFacts) (Standing, bool) {
	p := in.Project
	if !autoStarts(p) {
		return Standing{}, false
	}
	out := Standing{Workflow: p.Workflow.Name, Limit: p.Workflow.MaxSessions}
	var failed []store.Session
	for _, s := range in.Sessions {
		if s.Workflow != out.Workflow || !holdsSlot(s) {
			continue
		}
		if s.State == StateName(rules.Failed) {
			failed = append(failed, s)
			continue
		}
		out.Running++
	}
	login := in.State.Login
	switch {
	case out.Running >= out.Limit:
	case out.Running+len(failed) >= out.Limit:
		out.Wait, out.Failed = WaitFailed, failed[0]
	case login == "" && in.State.LoginErr != nil:
		out.Wait, out.Err = WaitLogin, in.State.LoginErr
	case !freshBacklog(in.Backlog, in.Now):
		out.Wait = WaitBacklog
	case login == "":
		// It is being read for the first time.
	default:
		if _, ok := nextTicket(p, in.Backlog, login, goneTickets(in.Sessions, in.Taken)); !ok {
			out.Wait = WaitTicket
		} else if err := in.State.Down[projectAgent(p)]; err != nil {
			out.Wait, out.Err = WaitAgent, err
		} else if err := in.State.Waiting[out.Workflow]; err != nil {
			out.Wait, out.Err = WaitRetry, err
		}
	}
	return out, true
}

// AgentProblem is why an agent couldn't run, in short: what is wrong with it,
// without the fix, when err is an *AgentUnavailableError.
func AgentProblem(err error) string {
	var un *AgentUnavailableError
	if !errors.As(err, &un) || len(un.Problems) == 0 {
		return err.Error()
	}
	var out []string
	for _, p := range un.Problems {
		out = append(out, p.Message)
	}
	return strings.Join(out, "; ")
}
