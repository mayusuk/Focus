package core

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/process"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/text"
)

// What Focus does, while it is open, with the outside sessions its hooks
// recorded: which project each is in, whether it still runs, and its place in
// the jump order (Phase 4 plan decisions 8, 9, 12 and 26).

// ProcessReader reads one process: process.Table, narrowed. It returns
// process.ErrGone when there is none with that ID.
type ProcessReader interface {
	Process(pid int) (process.Process, error)
}

// OutsideProject is the name of the project an outside session is in: the
// first of projects with a repository at the session's main checkout, or at
// the very worktree it works in, compared as folders on disk. It is empty for
// none.
//
// A session whose place in git couldn't be read stays in the project it is in,
// while there is one of that name: a look-up that fails says nothing about
// where the session works, and leaving the project would end its link.
func OutsideProject(projects []config.Project, o store.OutsideSession) string {
	if o.PlaceUnread {
		if slices.ContainsFunc(projects, func(p config.Project) bool { return p.Name == o.Project }) {
			return o.Project
		}
		return ""
	}
	if o.CheckoutPath == "" {
		return ""
	}
	for _, p := range projects {
		for _, r := range p.Repos {
			if r.Path == "" {
				continue
			}
			if config.SamePath(r.Path, o.CheckoutPath) ||
				o.WorktreePath != o.CheckoutPath && config.SamePath(r.Path, o.WorktreePath) {
				return p.Name
			}
		}
	}
	return ""
}

// OutsideBase is the base branch that the config gives the repo an outside
// session works in: in its project, the repo at its very worktree before the
// one at its main checkout. It is empty for a session in no project.
func OutsideBase(projects []config.Project, o store.OutsideSession) string {
	name := OutsideProject(projects, o)
	for _, p := range projects {
		if p.Name != name {
			continue
		}
		for _, path := range []string{o.WorktreePath, o.CheckoutPath} {
			for _, r := range p.Repos {
				if path != "" && r.Path != "" && config.SamePath(r.Path, path) {
					return r.Base
				}
			}
		}
	}
	return ""
}

// Isolation is where an outside session works: whether in the developer's own
// checkout, which an agent can disturb.
type Isolation int

const (
	// IsolationUnknown: git couldn't be read in the folder.
	IsolationUnknown Isolation = iota
	// NotInGit: the folder isn't in a git worktree.
	NotInGit
	// InCheckout: in the developer's checkout.
	InCheckout
	// InWorktree: in a worktree of its own, beside the checkout.
	InWorktree
)

// OutsideIsolation tells where the session works. The developer's checkouts
// are the main ones and the repo paths of projects, which may be linked
// worktrees themselves. A worktree of a bare repository counts as a checkout,
// as there is no other.
func OutsideIsolation(projects []config.Project, o store.OutsideSession) Isolation {
	switch {
	case o.PlaceUnread:
		return IsolationUnknown
	case o.WorktreePath == "":
		return NotInGit
	case o.WorktreePath == o.CheckoutPath:
		return InCheckout
	}
	for _, p := range projects {
		for _, r := range p.Repos {
			if r.Path != "" && config.SamePath(r.Path, o.WorktreePath) {
				return InCheckout
			}
		}
	}
	return InWorktree
}

// assignedFrom is what a pass over the outside sessions went by: the store at
// a value of its change counter, and the projects of a call of SetProjects.
type assignedFrom struct {
	changes     int64
	projectsSet int
}

// assignOutside puts each outside session in its project, unless neither the
// store nor the projects have changed since the last pass.
func (p *Poller) assignOutside(ctx context.Context) error {
	p.mu.Lock()
	projects, configured, from := p.Projects, p.Configured, assignedFrom{projectsSet: p.projectsSet}
	p.mu.Unlock()
	if !configured {
		return nil
	}
	var err error
	if from.changes, err = p.Store.Changes(ctx); err != nil {
		return err
	}
	if p.assigned != nil && *p.assigned == from {
		return nil
	}
	sessions, err := p.Store.OutsideSessions(ctx)
	if err != nil {
		return err
	}
	var places []store.OutsidePlace
	for _, o := range sessions {
		project := OutsideProject(projects, o)
		if project == o.Project && (o.TicketProject == "" || o.TicketProject == project) {
			continue
		}
		places = append(places, store.OutsidePlace{Agent: o.Agent, AgentSessionID: o.AgentSessionID,
			WorktreePath: o.WorktreePath, CheckoutPath: o.CheckoutPath, Project: project})
	}
	if err := p.Store.AssignOutside(ctx, places); err != nil {
		return err
	}
	p.assigned = &from
	return nil
}

// dropEnded deletes the row of each outside session whose agent's process is
// gone, or whose process ID is another process's by now: a crash, a closed tab
// or a restart of the Mac, none of which runs a hook. A look-up that fails
// deletes nothing. Its error comes back once, and again when it changes, since
// this runs every few seconds.
func (p *Poller) dropEnded(ctx context.Context) error {
	if p.Processes == nil {
		return nil
	}
	sessions, err := p.Store.OutsideSessions(ctx)
	if err != nil {
		return err
	}
	var errs []error
	failed := ""
	for _, o := range sessions {
		ended, err := OutsideEnded(p.Processes, o)
		if err != nil && failed == "" {
			failed = fmt.Sprintf("check whether the outside sessions still run: %v", err)
		}
		if !ended {
			continue
		}
		// By its process, not its session ID: the conversation may go on in a
		// new process by now, and that one's row stays.
		_, err = p.Store.DeleteOutsideProcess(ctx, o.Agent, store.OutsideProcess{PID: o.PID, Started: o.PIDStarted})
		if err != nil && !errors.Is(err, store.ErrNotFound) {
			errs = append(errs, err)
		}
	}
	if failed != "" && failed != p.processErr {
		errs = append(errs, errors.New(failed))
	}
	p.processErr = failed
	return errors.Join(errs...)
}

// OutsideEnded reports whether the agent's process of an outside session is
// gone. It is false when no process is known or r is nil, since nothing can be
// said then, and with the error of a look-up that failed.
func OutsideEnded(r ProcessReader, o store.OutsideSession) (bool, error) {
	if r == nil || o.PID <= 0 || o.PIDStarted.IsZero() {
		return false, nil
	}
	proc, err := r.Process(o.PID)
	if errors.Is(err, process.ErrGone) {
		return true, nil
	}
	return err == nil && !proc.Same(o.PID, o.PIDStarted), err
}

// notifyOutside deals with the waits of outside sessions that nobody has dealt
// with, as when the hook that recorded one was killed before it could notify.
func (p *Poller) notifyOutside(ctx context.Context) error {
	if p.Alerts == nil {
		return nil
	}
	sessions, err := p.Store.OutsideSessions(ctx)
	if err != nil {
		return err
	}
	for _, o := range sessions {
		p.Alerts.NotifyOutside(ctx, o)
	}
	return nil
}

// OutsideNeedYou are the outside sessions that are Blocked, the longest waiting
// first. The jump key takes them after every session of NeedYou, which Focus
// can answer for (Phase 4 plan decision 12).
func OutsideNeedYou(sessions []store.OutsideSession) []store.OutsideSession {
	var out []store.OutsideSession
	for _, o := range sessions {
		if o.State == StateName(rules.Blocked) {
			out = append(out, o)
		}
	}
	slices.SortStableFunc(out, func(a, b store.OutsideSession) int {
		if c := outsideSince(a).Compare(outsideSince(b)); c != 0 {
			return c
		}
		return strings.Compare(a.Agent+" "+a.AgentSessionID, b.Agent+" "+b.AgentSessionID)
	})
	return out
}

// outsideSince is StateSince for an outside session.
func outsideSince(o store.OutsideSession) time.Time {
	if !o.StateSince.IsZero() {
		return o.StateSince
	}
	return o.Updated
}

// OutsideWhere says where an outside session runs, safe to draw: "in iTerm2
// (ttys004), in ~/code/shop".
func OutsideWhere(o store.OutsideSession) string {
	out := "in " + outsideApp(o)
	if o.TTY != "" {
		out += " (" + text.OneLine(strings.TrimPrefix(o.TTY, "/dev/")) + ")"
	}
	if o.Folder != "" {
		out += ", in " + text.OneLine(ShortPath(o.Folder))
	}
	return out
}

// outsideApp names the terminal app an outside session runs in, safe to draw.
func outsideApp(o store.OutsideSession) string {
	switch o.Terminal {
	case terminal.AppITerm2:
		return "iTerm2"
	case terminal.AppTerminal:
		return "Terminal.app"
	case "":
		return "another terminal"
	}
	return text.OneLine(o.Terminal)
}

// ShortPath is path with the home folder as ~.
func ShortPath(path string) string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && filepath.IsLocal(rel) {
		return filepath.Join("~", rel)
	}
	return path
}
