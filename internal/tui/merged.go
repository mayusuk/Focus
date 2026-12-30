package tui

import (
	"fmt"
	"slices"
	"strings"

	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// A merge that makes a session Done is noticed by polling, whatever the
// developer is doing then. So it is offered for cleanup with a message in the
// status line that names the key, never with a question (spec.md, J5.6,
// FR-049; Phase 3 plan decision 8).

// mergeWatch finds the sessions of every project that a merge made Done
// while the TUI runs.
type mergeWatch struct {
	// done says of each unarchived session whether it was Done when last
	// read. A session not in it is new to the TUI, so one that was Done
	// before Focus started, or before it was brought back, isn't announced.
	done map[string]bool
	// waiting are the sessions still to announce.
	waiting []store.Session
}

// read takes in the unarchived sessions of every project. A session that no
// longer has anything to clean up is not announced any more.
func (w *mergeWatch) read(sessions []store.Session) {
	was := w.done
	w.done = make(map[string]bool, len(sessions))
	waits := map[string]bool{}
	for _, s := range w.waiting {
		waits[s.ID] = true
	}
	w.waiting = nil
	for _, s := range sessions {
		done := statusOf(s).State == rules.Done
		w.done[s.ID] = done
		before, known := was[s.ID]
		// One the developer marked done was offered by m.
		merged := done && !s.Done && s.WorktreePath != ""
		if merged && (waits[s.ID] || known && !before) {
			w.waiting = append(w.waiting, s)
		}
	}
}

// announceMerged names the sessions that merges made Done, all in one
// message. It waits while the developer types, and while another message
// shows. The key comes early, since a narrow status line cuts the end off, and
// then where it works: on the session's row, unless that is selected. In the
// open project the sessions come out from behind the Done line.
func (m *Model) announceMerged() {
	ss := m.merged.waiting
	if len(ss) == 0 || m.mode != Normal || m.msg.text != "" {
		return
	}
	m.merged.waiting = nil
	names := make([]string, len(ss))
	for i, s := range ss {
		names[i] = label(s)
		if v := m.Current(); v.ID() != Project || v.Title() != s.Project {
			names[i] = oneLine(s.Project) + " " + names[i]
		}
	}
	key := m.keys().Tight(Project, "clean-up")
	text, why := fmt.Sprintf("%s Done: %s on its row cleans up", names[0], key), "Its pull request merged"
	if len(ss) > 1 {
		text = fmt.Sprintf("%d Done: %s on each row cleans up: %s", len(ss), key, strings.Join(names, ", "))
		why = "Their pull requests merged"
	}
	if v, ok := m.views[Project].(*ProjectView); ok && slices.Contains(m.stack, Project) {
		here := slices.DeleteFunc(slices.Clone(ss), func(s store.Session) bool { return s.Project != v.Project() })
		v.offer(here)
		switch r, _ := v.selectedSession(); {
		case m.Current().ID() != Project || len(here) == 0:
		case len(ss) == 1 && r.sd.session.ID == ss[0].ID && v.ticket == nil:
			text = fmt.Sprintf("%s Done: %s cleans up", names[0], key)
		default:
			text = v.there(runningPage, text)
		}
	}
	m.Inform(text + ". " + why)
}
