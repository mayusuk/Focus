package main

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/host/tmux"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/tui"
)

// automationNotice is what the running TUI's status line says when macOS
// didn't let focus open raise its window (plan decision 3). It starts with
// what to do, since a narrow window cuts the end off.
const automationNotice = "Allow Automation in System Settings, Privacy & Security, so a click can raise Focus"

// open is focus open <session>, which a click on a notification runs
// (FR-039, US9.2): it brings the running Focus up at the session, or opens
// Focus there in the main terminal. With no session, as from a test
// notification, it only raises a running Focus.
//
// It runs from launchd, with FOCUS_HOME set and little else, and nobody
// sees its output, so what it did goes to Focus's log.
func (a *app) open(session string) int {
	r := &run{a: a, start: a.now(), command: "open", session: session}
	paths, err := config.DefaultPaths()
	if err != nil {
		return r.fail(paths, err)
	}
	if _, err := os.Stat(paths.DB()); errors.Is(err, fs.ErrNotExist) {
		// No Focus has run here, so there is no session and no TUI.
		if _, err := os.Stat(paths.Dir); err == nil {
			r.logPath = paths.Log()
		}
		r.outcome = "no-database"
		r.log(core.Result{}, nil)
		return exitOK
	}
	r.logPath = paths.Log()
	ctx := context.Background()
	st, err := store.Open(ctx, paths.DB())
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	defer st.Close()

	known := false
	if session != "" {
		if known, err = a.sessionKnown(ctx, st, session); err != nil {
			return r.fail(paths, err)
		}
	}
	u, err := st.GetUI(ctx)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		return r.fail(paths, err)
	}
	if err == nil && u.Running(a.now(), tui.HeartbeatEvery) {
		return a.bringUp(ctx, r, paths, st, u, session, known)
	}
	switch {
	case session == "":
		r.outcome = "not-running"
	case !known && !isOutside(session):
		r.outcome = "unknown-session"
	default:
		// An outside session often ends before the click, as its row goes with
		// it, so Focus opens to say that it did.
		return a.openWindow(r, paths, session)
	}
	r.log(core.Result{}, nil)
	return exitOK
}

// sessionKnown reports whether Focus has the session and opens it. It
// doesn't open an archived one: a running TUI only says where that is. id may
// be an outside session's, which has ended when its agent's process is gone,
// though its row may still be there.
func (a *app) sessionKnown(ctx context.Context, st *store.Store, id string) (bool, error) {
	if agent, agentSessionID, ok := store.ParseOutsideID(id); ok {
		o, err := st.GetOutside(ctx, agent, agentSessionID)
		if errors.Is(err, store.ErrNotFound) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
		// A look-up that fails says nothing, so the row counts.
		ended, _ := core.OutsideEnded(a.processTable(), o)
		return !ended, nil
	}
	s, err := st.GetSession(ctx, id)
	if errors.Is(err, store.ErrNotFound) {
		return false, nil
	}
	return err == nil && !s.Archived, err
}

// isOutside reports whether id is an outside session's.
func isOutside(id string) bool {
	_, _, ok := store.ParseOutsideID(id)
	return ok
}

// handOver is focus --open <session> when another Focus, pid, holds the
// lock: the running one opens the session, and this one exits. It never
// opens a window: a new Focus there would find the lock held too.
func (a *app) handOver(paths config.Paths, session string, pid int) int {
	r := &run{a: a, start: a.now(), command: "--open", session: session, logPath: paths.Log()}
	ctx := context.Background()
	st, err := store.Open(ctx, paths.DB())
	if err != nil {
		return r.fail(paths, fmt.Errorf("open the store: %w", err))
	}
	defer st.Close()
	known, err := a.sessionKnown(ctx, st, session)
	if err != nil {
		return r.fail(paths, err)
	}
	u, err := st.GetUI(ctx)
	switch {
	case errors.Is(err, store.ErrNotFound) || (err == nil && pid > 0 && u.PID != pid):
		// The other Focus is still starting: it takes the request at its
		// first read, and hasn't said yet where its window is.
		if err := st.RequestOpen(ctx, session, a.now()); err != nil {
			return r.fail(paths, err)
		}
		r.outcome = "requested"
		r.log(core.Result{}, nil)
	case err != nil:
		return r.fail(paths, err)
	default:
		if code := a.bringUp(ctx, r, paths, st, u, session, known); code != exitOK {
			return code
		}
	}
	fmt.Fprintln(a.stdout, "Focus is already open; it has been asked to show the session")
	return exitOK
}

// bringUp asks the running TUI, u, to open session, brings it back from an
// attach (plan decision 9), and raises its window. Each step is tried
// whatever became of the one before. For a session Focus doesn't have, or an
// archived one, the TUI only says so, and an attach is left alone; with no
// session, the window is only raised.
func (a *app) bringUp(ctx context.Context, r *run, paths config.Paths, st *store.Store, u store.UI, session string, known bool) int {
	var did []string
	var errs []error
	if session != "" {
		if !known {
			did = append(did, "unknown-session")
		}
		if err := st.RequestOpen(ctx, session, a.now()); err != nil {
			errs = append(errs, err)
		} else {
			did = append(did, "requested")
		}
	}
	if known {
		detach := a.detach
		if detach == nil {
			detach = func(dataDir, tmpDir, tty string) (bool, error) {
				return tmux.Existing(dataDir, tmpDir).DetachClient(tty)
			}
		}
		detached, err := detach(paths.Dir, u.TmuxTmpDir, u.TTY)
		if err != nil {
			errs = append(errs, fmt.Errorf("detach Focus's terminal: %w", err))
		} else if detached {
			did = append(did, "detached")
		}
	}
	err := a.newTerminal("").Raise(terminal.WindowRef{App: u.TermProgram, BundleID: u.TermBundleID,
		TTY: u.TTY, ITermSession: u.ITermSession})
	if err == nil {
		did = append(did, "raised")
	} else {
		errs = append(errs, err)
		if errors.Is(err, terminal.ErrAutomationDenied) {
			if err := st.RequestNotice(ctx, automationNotice, a.now()); err != nil {
				errs = append(errs, err)
			}
		}
	}
	r.outcome = strings.Join(did, ",")
	if err := errors.Join(errs...); err != nil {
		return r.fail(paths, err)
	}
	r.log(core.Result{}, nil)
	return exitOK
}

// openWindow opens Focus at session in a new window of the main terminal.
func (a *app) openWindow(r *run, paths config.Paths, session string) int {
	bin, err := a.focusBin()
	if err != nil {
		return r.fail(paths, fmt.Errorf("find this focus binary: %w", err))
	}
	var res core.Result
	configured := config.DefaultTerminal
	if cfg, err := config.Load(paths.Dir); err == nil {
		configured = cfg.Defaults.Terminal
	} else {
		// The TUI shows what is wrong with the config once it is open.
		res.Problems = append(res.Problems, fmt.Sprintf("read the config, so opening in %s: %v", configured, err))
	}
	err = a.newTerminal(configured).OpenFocus([]string{"env", config.HomeEnv + "=" + paths.Dir, bin, "--open", session})
	if err != nil {
		return r.fail(paths, err)
	}
	r.outcome = "opened"
	r.log(res, nil)
	return exitOK
}

// newTerminal controls the terminal configured names: the test's, or the
// real one. Raising a window doesn't depend on configured.
func (a *app) newTerminal(configured string) terminal.Terminal {
	if a.terminal != nil {
		return a.terminal(configured)
	}
	return terminal.New(configured)
}
