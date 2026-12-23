package tui

import (
	"fmt"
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
// shows. The key comes early, since a narrow status line cuts the end off.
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
	if len(ss) == 1 {
		m.Inform(fmt.Sprintf("%s Done: %s cleans up. Its pull request merged", names[0], key))
		return
	}
	m.Inform(fmt.Sprintf("%d Done: %s cleans up each: %s. Their pull requests merged", len(ss), key, strings.Join(names, ", ")))
}
