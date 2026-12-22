package core

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/notify"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/terminal"
	"github.com/mayusuk/focus/internal/text"
)

// Notifying (FR-039, US9; Phase 2 plan decisions 3, 6, 7, 8 and 11). The
// recompute gives a session a wait key when a new wait begins, in the
// transaction that stores its state. After the recompute, Alerts.Notify
// deals with a wait nobody has dealt with yet: it posts a notification, or
// records that the developer saw it, with Focus in front. The store hands
// each wait to one process only.

// Notifying's timings.
const (
	// AlertGroupWindow is how soon after a group's last new wait another
	// joins it, so sessions that block within seconds share a notification.
	AlertGroupWindow = 10 * time.Second
	// AlertPostTimeout bounds posting, reposts for sessions that raced this
	// one included: an agent waits for its hooks.
	AlertPostTimeout = notify.DefaultTimeout
	// AlertProbeTimeout bounds asking macOS whether Focus is in front.
	AlertProbeTimeout = time.Second
	// FinishCheckLimit is how long after a turn ended its finish check may
	// still be running: the pr signal's code host call, and the hook's work
	// around it. With no result by then, the agent killed the hook, and the
	// wait is notified about without one.
	FinishCheckLimit = codehost.HookTimeout + 2*time.Second
)

// The most characters a notification's title, and its message, show.
const (
	alertTitleMax   = 80
	alertMessageMax = 200
)

// Alerts decides about and posts notifications, for focus hook, the TUI's
// poller and the steering commands alike. A nil *Alerts notifies about
// nothing.
type Alerts struct {
	Store    *store.Store
	Notifier notify.Notifier
	// Front asks the system whether the TUI's window and tab are in front,
	// where its terminal hasn't said; terminal.Mac's Front does. Nil never
	// asks, so Focus then counts as not in front.
	Front func(ctx context.Context, w terminal.WindowRef) (terminal.Placement, error)
	// Group is the notifications' group: config.Paths.NotifyGroup.
	Group string
	// Click is the command a click on a session's notification runs:
	// notify.ClickCommand. Without one, or when it fails, a click does
	// nothing.
	Click func(session string) (string, error)
	// HeartbeatEvery is how often the TUI renews its heartbeat, which tells
	// whether it is running.
	HeartbeatEvery time.Duration
	// Now is the clock; time.Now when nil.
	Now func() time.Time
	// Errors gets what went wrong, for the log. Nothing else hears of it.
	Errors func(error)

	// postTimeout replaces AlertPostTimeout in tests.
	postTimeout time.Duration
}

// Notify deals with the wait s is in, if s, as a recompute just returned it,
// is in one that nobody has dealt with. It takes at most about
// AlertProbeTimeout and AlertPostTimeout together, plus short store
// transactions, and never fails: errors go to Errors.
//
// A wait whose finish check may still be running is left alone, since the
// check may make the session Ready for review. The hook that checks deals
// with it afterwards, or, if that was killed, the poller's time pass does.
//
// A post that fails is not tried again, since the wait counts as dealt with
// from the moment it is taken; the session still shows Blocked or Failed.
func (a *Alerts) Notify(ctx context.Context, s store.Session) {
	if !readWait(s.WaitKey).Checking {
		a.notify(ctx, s)
	}
}

// waitsUnnotified reports whether s is in a wait that nobody has dealt with.
func waitsUnnotified(s store.Session) bool {
	return s.WaitKey != "" && s.WaitKey != s.NotifiedKey && s.Origin == store.OriginFocus && !s.Archived
}

// notify is Notify for a wait no finish check can change.
func (a *Alerts) notify(ctx context.Context, s store.Session) {
	if a == nil || !waitsUnnotified(s) {
		return
	}
	if ctx.Err() != nil {
		return // quitting; the session's next recompute deals with it
	}
	// Once taken, a wait must reach the developer even if ctx ends.
	ctx = context.WithoutCancel(ctx)
	if a.inFront(ctx) {
		if _, err := a.Store.SeeWait(ctx, s.ID, a.now()); err != nil {
			a.report(err)
		}
		return
	}
	taken, err := a.Store.StartNotification(ctx, s.ID, a.now(), AlertGroupWindow)
	if err != nil {
		a.report(err)
		return
	}
	if taken {
		a.report(a.post(ctx))
	}
}

func (a *Alerts) now() time.Time {
	if a.Now == nil {
		return time.Now()
	}
	return a.Now()
}

func (a *Alerts) report(err error) {
	if err != nil && a.Errors != nil {
		a.Errors(err)
	}
}

// inFront reports whether the developer sees Focus, so its counts tell them
// about a wait (plan decision 8). The ui row says so when the terminal, or
// tmux while attached, reported it. Where nothing did, as in a terminal that
// doesn't report focus, it asks the system. Any doubt, such as macOS not
// letting Focus read which tab is in front, counts as not in front: a missed
// notification hides a waiting agent, an extra one costs a glance (decision
// 3).
func (a *Alerts) inFront(ctx context.Context) bool {
	u, err := a.Store.GetUI(ctx)
	if err != nil {
		if !errors.Is(err, store.ErrNotFound) {
			a.report(err)
		}
		return false
	}
	now := a.now()
	switch {
	case !u.Running(now, a.HeartbeatEvery):
		return false
	case u.InFront(now, a.HeartbeatEvery):
		return true
	case u.FrontSource == store.FrontEditor:
		// The terminal may well be in front, but it shows the editor (US9.4).
		return false
	case u.FocusReporting == store.FocusReportingYes && u.FrontSource != store.FrontNone:
		return false
	case a.Front == nil:
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, AlertProbeTimeout)
	defer cancel()
	where, err := a.Front(ctx, terminal.WindowRef{App: u.TermProgram, BundleID: u.TermBundleID, TTY: u.TTY, ITermSession: u.ITermSession})
	if err != nil {
		a.report(fmt.Errorf("ask whether Focus is in front, so notifying: %w", err))
	}
	return where == terminal.InFront
}

// post posts the notification for the group as the store has it now. When
// another session joined the group meanwhile, it posts again: its own post
// may have replaced the other process's newer one. So whichever process
// posts last, the notification left counts every session.
func (a *Alerts) post(ctx context.Context) error {
	timeout := a.postTimeout
	if timeout <= 0 {
		timeout = AlertPostTimeout
	}
	deadline := time.Now().Add(timeout)
	g, err := a.Store.GetNotifyGroup(ctx)
	if err != nil {
		return err
	}
	for {
		if n, ok := alertFor(NeedYou(g.Members)); ok {
			if err := a.send(n, deadline, timeout); err != nil {
				return fmt.Errorf("notify: %w", err)
			}
		}
		latest, err := a.Store.GetNotifyGroup(ctx)
		if err != nil {
			return err
		}
		if latest.Seq == g.Seq {
			return nil
		}
		if time.Until(deadline) <= 0 {
			return errors.New("notify: ran out of time to count a session that started waiting meanwhile")
		}
		g = latest
	}
}

// send posts n, waiting for the notifier until deadline. When that passes, the
// error names limit, the time post had in all: what was left of it for this
// post varies, and means nothing in the log.
func (a *Alerts) send(n alert, deadline time.Time, limit time.Duration) error {
	click := ""
	if a.Click != nil {
		var err error
		if click, err = a.Click(n.session); err != nil {
			a.report(fmt.Errorf("a notification's click won't open Focus: %w", err))
			click = ""
		}
	}
	sent := make(chan error, 1)
	go func() { sent <- a.Notifier.Notify(a.Group, n.title, n.body, click) }()
	t := time.NewTimer(time.Until(deadline))
	defer t.Stop()
	select {
	case err := <-sent:
		return err
	case <-t.C:
		return fmt.Errorf("the notification wasn't posted within %v", limit)
	}
}

// NeedYou are the sessions that need the developer, Blocked or Failed, the
// longest waiting first: the order the jump key takes them in (SC-003), and
// the first is the one a notification's click opens.
func NeedYou(sessions []store.Session) []store.Session {
	var out []store.Session
	for _, s := range sessions {
		if needsYou(s.State) && !s.Archived {
			out = append(out, s)
		}
	}
	slices.SortStableFunc(out, func(a, b store.Session) int {
		if c := StateSince(a).Compare(StateSince(b)); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
	return out
}

// StateSince is when the session entered its state, or when it was last
// written, for one stored before that was kept.
func StateSince(s store.Session) time.Time {
	if !s.StateSince.IsZero() {
		return s.StateSince
	}
	return s.Updated
}

// needsYou reports whether a stored state is Blocked or Failed.
func needsYou(state string) bool {
	return state == StateName(rules.Blocked) || state == StateName(rules.Failed)
}

// alert is one notification: its text, and the session a click opens.
type alert struct {
	session, title, body string
}

// alertFor is the notification for the sessions that wait, longest first,
// and false for none.
func alertFor(waiting []store.Session) (alert, bool) {
	if len(waiting) == 0 {
		return alert{}, false
	}
	s := waiting[0]
	n := alert{session: s.ID, title: trim(alertName(s), alertTitleMax), body: trim(alertWaitsOn(s), alertMessageMax)}
	if more := len(waiting) - 1; more > 0 {
		n.body = fmt.Sprintf("%s, and %d more", n.title, more)
		n.title = fmt.Sprintf("Focus: %d sessions need you", len(waiting))
	}
	return n, true
}

// trim cuts text to n characters' width, ending it with an ellipsis.
func trim(s string, n int) string { return ansi.Truncate(s, n, "…") }

// alertName names a session: "<project> · #<n> <ticket title>". A session of
// a ticket group shares its ticket with others, so its repo comes in between:
// "<project> · #<n> in <repo> · <ticket title>".
func alertName(s store.Session) string {
	name := text.OneLine(s.Project) + " ·"
	if s.TicketNumber != 0 {
		name += fmt.Sprintf(" #%d", s.TicketNumber)
	}
	if s.GroupID != "" && s.Repo != "" {
		name += " in " + text.OneLine(s.Repo) + " ·"
	}
	return strings.TrimSuffix(strings.TrimSpace(name+" "+text.OneLine(s.TicketTitle)), " ·")
}

// alertWaitsOn is what a Blocked or Failed session waits on, in one line:
// its question, the permission it asks for, or its error.
func alertWaitsOn(s store.Session) string {
	w, _ := ReadWaiting(s.Waiting) // unread, the fallbacks below say what they can
	st, _ := ParseStatus(s.State, s.Reason)
	if st.State == rules.Failed {
		out := "Exited"
		if w.Exit != "" {
			out += " (" + text.OneLine(w.Exit) + ")"
		}
		if last := text.LastLine(s.LastOutput); last != "" {
			out += ": " + last
		}
		return out
	}
	switch st.Reason {
	case rules.Permission:
		tool := text.OneLine(w.Tool)
		if tool == "" {
			tool = "a tool"
		}
		out := "Wants to use " + tool
		if in := text.ToolInput(w.ToolInput); in != "" {
			out += ": " + in
		}
		return out
	case rules.Question:
		if q := text.FirstLine(w.Question); q != "" {
			return q
		}
		if sum := text.OneLine(s.Summary); sum != "" {
			return sum
		}
		return "Its agent stopped and waits for you"
	case rules.LimitOrLogin:
		out := text.OneLine(w.Limit)
		if out == "" {
			out = "A limit or a login"
		}
		if m := text.FirstLine(w.Message); m != "" {
			out += ": " + m
		}
		return out
	}
	if h := text.FirstLine(w.Hint); h != "" {
		return h
	}
	return "Focus can't tell what the agent is doing"
}

// wait is a session's WaitKey: which wait it is in. Its time makes two
// waits for the same reason different.
type wait struct {
	State  string `json:"state"`
	Reason string `json:"reason,omitempty"`
	At     int64  `json:"at"`
	// Requests are the permission requests held when the wait began. One
	// held later begins another wait; one answered doesn't.
	//
	// The store's migration 9 writes this field too, for the sessions that
	// waited before there were keys.
	Requests []string `json:"requests,omitempty"`
	// Checking says the finish check of the turn that just ended may still
	// be running, so the session may yet be Ready for review.
	Checking bool `json:"checking,omitempty"`
}

// readWait reads a WaitKey; an empty or unreadable one is an empty wait.
func readWait(key string) wait {
	var w wait
	_ = json.Unmarshal([]byte(key), &w)
	return w
}

// waitKey is the WaitKey for a session a recompute moved from was to is, at
// now, with the permission requests held that block it, and whether its
// finish check may still be running. A new wait begins (plan decision 6) when
// the session becomes Blocked or Failed from neither, a Blocked one becomes
// Failed, its reason changes, or another permission request is held.
// Otherwise the key stays, except that Checking ends with the check.
func waitKey(was, is store.Session, held []store.Request, checking bool, now time.Time) string {
	if !needsYou(is.State) {
		return ""
	}
	blocked := StateName(rules.Blocked)
	var ids []string
	if is.State == blocked && is.Reason == ReasonName(rules.Permission) {
		for _, r := range held {
			ids = append(ids, r.ID)
		}
	}
	old := readWait(was.WaitKey)
	begins := !needsYou(was.State) ||
		(was.State == blocked && (is.State != blocked || is.Reason != was.Reason)) ||
		slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(old.Requests, id) })
	if !begins {
		if old.Checking && !checking && was.WaitKey != was.NotifiedKey {
			old.Checking = false
			return string(mustJSON(old))
		}
		return was.WaitKey
	}
	return string(mustJSON(wait{State: is.State, Reason: is.Reason, At: now.UnixNano(), Requests: ids, Checking: checking}))
}
