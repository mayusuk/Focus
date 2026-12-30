package tui

import (
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// archivedRows are two archived sessions: one stopped, and one Done.
var archivedRows = []seeded{
	{id: "old", ticket: 2, title: "Handle a closed board", status: rules.Status{State: rules.Stopped}, since: 3 * time.Hour,
		summary: "Half of the board code", archived: true, target: "focus-old"},
	{id: "olddone", ticket: 9, title: "Print the version", status: rules.Status{State: rules.Done}, since: 48 * time.Hour,
		summary: "Merged with a test", archived: true, pr: &store.PullRequest{Number: 11, State: "MERGED", Merged: true}},
}

// onBranch is a check that finds a branch with nothing at stake.
var onBranch = workspace.RemovalCheck{BranchHead: "c1"}

// startLife is startPeek with a clean worktree, and any sessions beside
// peekStates.
func startLife(t *testing.T, s peekSetup, more ...seeded) (*program, *ProjectView, *fakeSteer) {
	t.Helper()
	if s.sessions == nil {
		s.sessions = append(peekStates(), more...)
	}
	if s.size == nil {
		s.size = []int{200, 40}
	}
	p, v, f, _ := startPeek(t, s)
	f.set(func(f *fakeSteer) { f.work = onBranch })
	return p, v, f
}

func (f *fakeSteer) set(fn func(f *fakeSteer)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

// waitAsk waits for the question that starts with text.
func waitAsk(p *program, text string) {
	p.t.Helper()
	p.waitFor(5*time.Second, "the question "+text, func(m *Model) bool {
		return m.input != nil && strings.HasPrefix(m.input.Label, text) && strings.HasSuffix(m.input.Label, "[y/N] ")
	})
}

// answer answers a question: "esc" cancels it, and anything else is typed.
func answer(p *program, text string) {
	if text == "esc" {
		p.keys("esc")
		return
	}
	p.typeText(text)
	p.keys("enter")
}

func wantCalls(p *program, f *fakeSteer, want ...steerCall) {
	p.t.Helper()
	if got := f.recorded(); !slices.Equal(got, want) {
		p.t.Errorf("calls %+v, want %+v", got, want)
	}
}

// waitSelected waits for the row with key to be selected on the page shown.
func waitSelected(p *program, v *ProjectView, key string) {
	p.t.Helper()
	p.waitFor(5*time.Second, key+" to be selected", func(m *Model) bool {
		r, ok := v.shown().Selected()
		return ok && r.Key() == key
	})
}

// waitNotListed waits for session id to leave the Running tab.
func waitNotListed(p *program, v *ProjectView, id string) {
	p.t.Helper()
	p.waitFor(5*time.Second, id+" to leave the list", func(m *Model) bool {
		return !slices.Contains(rowKeys(v), "session:"+id)
	})
}

// toArchived shows the Archived tab and selects session id there.
func toArchived(p *program, v *ProjectView, id string) {
	p.t.Helper()
	p.keys("4")
	p.look(func(m *Model) {
		i := slices.IndexFunc(v.lists[archivedPage].Rows(), func(r Row) bool { return r.Key() == "session:"+id })
		if !v.onTab(archivedPage) || i < 0 {
			p.t.Fatalf("%s is not on the page shown", id)
		}
		v.lists[archivedPage].Select(i)
	})
}

// TestArchive: A archives a session whose agent has ended at once, says when
// its ticket is back in the backlog, and moves the selection, with the open
// panel, to the next row, which is the Done line after the last other session.
func TestArchive(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	selectRow(p, v, "session:stopped")
	p.keys("enter", "A")
	waitMessage(p, "Archived #20; its worktree and branch stay")
	waitNotListed(p, v, "stopped")
	waitSelected(p, v, doneKey)
	if text := peekText(p); !strings.Contains(text, "✓ Done (1)") {
		t.Errorf("the panel doesn't show the selected row:\n%s", text)
	}
	if s := p.screen(); !strings.Contains(s, "Archived (1)") {
		t.Errorf("the page's title doesn't count it:\n%s", s)
	}

	// The last session in the list: the selection stays among the sessions.
	selectRow(p, v, "session:done")
	p.keys("A")
	waitMessage(p, "Archived #21; its ticket is back in the backlog")
	waitNotListed(p, v, "done")
	waitSelected(p, v, "session:working")
	wantCalls(p, f, steerCall{"Archive", "stopped", ""}, steerCall{"Archive", "done", ""})
}

// TestArchiveACleanedUpSession: the message never says that the worktree and
// branch stay, as both are gone.
func TestArchiveACleanedUpSession(t *testing.T) {
	cleaned := func(id string, ticket int, closed bool) seeded {
		return seeded{id: id, ticket: ticket, title: "Trim the logs", status: rules.Status{State: rules.Done},
			since: time.Hour, closed: closed, cleaned: true}
	}
	for _, tc := range []struct {
		name string
		more []seeded
		want string
	}{
		{"its ticket is closed", []seeded{cleaned("c1", 22, true)}, "Archived #22"},
		{"another session has its ticket", []seeded{cleaned("c1", 3, false), cleaned("c2", 3, false)}, "Archived #3"},
		{"its ticket is open", []seeded{cleaned("c1", 3, false)}, "Archived #3; its ticket is back in the backlog"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, v, f := startLife(t, peekSetup{}, tc.more...)
			selectRow(p, v, "session:c1")
			p.keys("A")
			waitMessage(p, "Archived #")
			p.look(func(m *Model) {
				if msg, _ := m.Message(); msg != tc.want {
					t.Errorf("the message is %q, want %q", msg, tc.want)
				}
			})
			wantCalls(p, f, steerCall{"Archive", "c1", ""})
		})
	}
}

// TestArchiveARunningSession: one whose agent runs is archived only on a yes.
func TestArchiveARunningSession(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	f.set(func(f *fakeSteer) { f.running = map[string]bool{"working": true} })
	selectRow(p, v, "session:working")
	for _, a := range []string{"n", "", "maybe", "esc"} {
		p.keys("A")
		waitAsk(p, "Archive #19? This stops its agent; its worktree and branch stay.")
		answer(p, a)
		waitMessage(p, "Nothing archived")
	}
	wantCalls(p, f)
	p.keys("A")
	waitAsk(p, "Archive #19?")
	answer(p, "y")
	waitMessage(p, "Archived #19; its worktree and branch stay")
	waitNotListed(p, v, "working")
	wantCalls(p, f, steerCall{"Archive", "working", ""})
}

func TestArchiveFails(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	f.set(func(f *fakeSteer) { f.checkErr = errors.New("read its pane: tmux: boom") })
	selectRow(p, v, "session:stopped")
	p.keys("A")
	if !waitMessage(p, "Couldn't archive #20: read its pane: tmux: boom") {
		t.Error("a check that failed isn't shown as a failure")
	}
	wantCalls(p, f)
	f.set(func(f *fakeSteer) { f.checkErr, f.err = nil, errors.New("disk full") })
	p.keys("A")
	if !waitMessage(p, "Couldn't archive #20: disk full") {
		t.Error("an archive that failed isn't shown as a failure")
	}
}

// TestArchivedPage: the Archived tab shows the archived sessions with their
// state and summary. The motions, search, peek and the hints work on its list, A
// brings a session back, and Tab goes round to the Running tab.
func TestArchivedPage(t *testing.T) {
	p, v, f := startLife(t, peekSetup{}, archivedRows...)
	selectRow(p, v, "session:working")
	p.keys("shift+tab")
	s := p.screen()
	for _, want := range []string{"Archived (2)", "Stopped", "#2 Handle a closed board", "Half of the board code",
		"#9 Print the version", "Merged with a test", "A bring back", "X remove", "D"} {
		if !strings.Contains(s, want) {
			t.Errorf("the page doesn't show %q:\n%s", want, s)
		}
	}
	if strings.Contains(s, "Show the board's order") || strings.Contains(s, "d dispatch") {
		t.Errorf("the page shows what is on the other one:\n%s", s)
	}

	p.keys("G", "enter")
	first, second := "", ""
	p.look(func(m *Model) {
		first, second = v.lists[archivedPage].Rows()[0].Key(), v.lists[archivedPage].Rows()[1].Key()
	})
	waitSelected(p, v, second)
	p.keys("k")
	waitSelected(p, v, first)
	p.keys("/")
	p.typeText("version")
	p.keys("enter")
	waitSelected(p, v, "session:olddone")
	if text := peekText(p); !strings.Contains(text, "#9 Print the version") || !strings.Contains(strings.Join(strings.Fields(text), " "), byDefault(Project, ArchivedText)) {
		t.Errorf("the panel:\n%s", text)
	}
	p.look(func(m *Model) {
		if s, ok := v.SelectedSession(); !ok || s.ID != "olddone" {
			t.Errorf("SelectedSession gives %q, %v", s.ID, ok)
		}
	})

	p.keys("A")
	waitMessage(p, "Brought #9 back to the Running tab")
	waitSelected(p, v, "session:old")
	wantCalls(p, f, steerCall{"Unarchive", "olddone", ""})
	p.waitFor(5*time.Second, "#9 on the Running tab", func(m *Model) bool {
		page, i, ok := rowOf(v, doneKey)
		return ok && page == runningPage && v.lists[page].Rows()[i].Text() == "✓ Done (2)"
	})
	p.look(func(*Model) {
		v.setDoneOpen(true)
		if page, _, ok := rowOf(v, "session:olddone"); !ok || page != runningPage {
			t.Errorf("below the open line the rows are %v, want session:olddone", rowKeys(v))
		}
		v.setDoneOpen(false)
	})
	p.keys("tab")
	waitSelected(p, v, "session:working")
}

// TestArchivedPageRefuses: the keys that need the session back say so and do
// nothing, and the hints leave them out.
func TestArchivedPageRefuses(t *testing.T) {
	p, v, f := startLife(t, peekSetup{}, archivedRows...)
	toArchived(p, v, "old")
	for key, name := range map[string]string{"u": "resume", "r": "reply", "y": "approve", "n": "deny", "s": "stop",
		"m": "mark-done", "a": "attach", "d": "dispatch", "ctrl+d": "dispatch-again"} {
		p.look(func(m *Model) {
			m.msg = message{}
			if slices.Contains(v.Hints(), name) {
				t.Errorf("the hints offer %s", name)
			}
		})
		p.keys(key)
		waitMessage(p, "#2 is archived: A brings it back first")
	}
	p.keys("f")
	waitMessage(p, "The filter narrows the backlog, on the Backlog tab: 3 goes there")
	p.look(func(m *Model) {
		if m.Mode() != Normal || m.Overlay() != nil {
			t.Error("a refused key opened something")
		}
	})
	wantCalls(p, f)
}

// TestArchivedPageRemoves: X works on the Archived tab too, and there it
// doesn't advise archiving.
func TestArchivedPageRemoves(t *testing.T) {
	p, v, f := startLife(t, peekSetup{}, archivedRows...)
	f.set(func(f *fakeSteer) { f.work.Uncommitted = []string{"a.go"} })
	toArchived(p, v, "old")
	p.keys("X")
	waitMessage(p, "Kept #2: 1 uncommitted file, so nothing was removed")
	p.look(func(m *Model) {
		if msg, _ := m.Message(); strings.Contains(msg, "archives") {
			t.Errorf("the message %q offers to archive an archived session", msg)
		}
	})
	f.set(func(f *fakeSteer) { f.work = onBranch })
	p.keys("X")
	waitAsk(p, "Remove #2 with its worktree and branch pr-#2?")
	answer(p, "y")
	waitMessage(p, "Removed #2 with its worktree and branch")
	waitSelected(p, v, "session:olddone")
	wantCalls(p, f, steerCall{"Remove", "old", ""})
}

// TestArchivedPageIsLeft: b and another project's view show the Running tab.
func TestArchivedPageIsLeft(t *testing.T) {
	p, v, _ := startLife(t, peekSetup{}, archivedRows...)
	toArchived(p, v, "old")
	p.keys("b")
	waitSelected(p, v, "session:failed")
	p.look(func(m *Model) {
		v.panes[0].ShowPage(archivedPage)
		v.ShowProject("web")
		if v.onTab(archivedPage) || len(v.lists[archivedPage].Rows()) != 0 {
			t.Error("another project opens on the Archived tab, or with this one's sessions")
		}
	})
}

// TestRemove: X on a session with nothing at stake asks once; only y or yes
// removes it.
func TestRemove(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	selectRow(p, v, "session:stopped")
	for _, a := range []string{"n", "", "esc"} {
		p.keys("X")
		waitAsk(p, "Remove #20 with its worktree and branch pr-#20? [y/N]")
		answer(p, a)
		waitMessage(p, "Nothing removed")
	}
	wantCalls(p, f)
	p.keys("enter", "X")
	waitAsk(p, "Remove #20")
	answer(p, "yes")
	waitMessage(p, "Removed #20 with its worktree and branch")
	waitNotListed(p, v, "stopped")
	waitSelected(p, v, doneKey)
	if text := peekText(p); !strings.Contains(text, "✓ Done (1)") {
		t.Errorf("the panel doesn't show the selected row:\n%s", text)
	}
	wantCalls(p, f, steerCall{"Remove", "stopped", ""})

	selectRow(p, v, "session:done")
	p.keys("X")
	waitAsk(p, "Remove #21")
	answer(p, "y")
	waitMessage(p, "Removed #21 with its worktree and branch; its ticket is back in the backlog")
}

// TestRemoveUncommitted: uncommitted work is never asked about: X says what
// there is and that A archives instead (US13.3).
func TestRemoveUncommitted(t *testing.T) {
	for _, tc := range []struct {
		work workspace.RemovalCheck
		want string
	}{
		{workspace.RemovalCheck{BranchHead: "c1", Uncommitted: []string{"a", "b", "c"}}, "Kept #20: A archives it. It has 3 uncommitted files, so nothing was removed"},
		{workspace.RemovalCheck{BranchHead: "c1", DetachedCommits: 2, InProgress: []string{"merge"}},
			"Kept #20: A archives it. It has 2 commits on no branch, a merge in progress, so nothing was removed"},
	} {
		p, v, f := startLife(t, peekSetup{})
		f.set(func(f *fakeSteer) { f.work = tc.work })
		selectRow(p, v, "session:stopped")
		p.keys("X")
		waitMessage(p, tc.want)
		p.look(func(m *Model) {
			if m.Mode() != Normal {
				t.Error("uncommitted work was asked about")
			}
		})
		wantCalls(p, f)
	}
}

// TestRemoveUnpushed: a branch with commits that are, or may be, on no remote
// gets a second question. y loses the commit that was checked, n keeps the
// branch and removes the rest, and Esc removes nothing (US13.4).
func TestRemoveUnpushed(t *testing.T) {
	const unpushed = "pr-#20 has 3 commits that are on no remote. Delete the branch too?"
	three := workspace.RemovalCheck{BranchHead: "c1", Unpushed: 3}
	offline := workspace.RemovalCheck{BranchHead: "c1", CantTell: fmt.Errorf("%w: ssh: no route", workspace.ErrStale)}
	for _, tc := range []struct {
		name, ask, answer, says string
		work                    workspace.RemovalCheck
		want                    []steerCall
	}{
		{"yes", unpushed, "y", "Removed #20 with its worktree and branch", three, []steerCall{{"Remove", "stopped", "lose c1"}}},
		{"no", unpushed, "n", "Removed #20 with its worktree; branch pr-#20 stays", three, []steerCall{{"Remove", "stopped", "keep the branch"}}},
		{"enter", unpushed, "", "Removed #20 with its worktree; branch pr-#20 stays", three, []steerCall{{"Remove", "stopped", "keep the branch"}}},
		{"esc", unpushed, "esc", "Nothing removed", three, nil},
		{"one", "pr-#20 has 1 commit that is on no remote. Delete", "esc", "Nothing removed", workspace.RemovalCheck{BranchHead: "c1", Unpushed: 1}, nil},
		{"offline yes", "Focus couldn't check whether pr-#20 has commits that are on no remote: a remote didn't answer.", "y",
			"Removed #20 with its worktree and branch", offline, []steerCall{{"Remove", "stopped", "lose c1"}}},
		{"offline no", "Focus couldn't check whether pr-#20", "n",
			"Removed #20 with its worktree; branch pr-#20 stays", offline, []steerCall{{"Remove", "stopped", "keep the branch"}}},
		{"can't tell", "Focus couldn't check whether pr-#20 has commits that are on no remote: the head is missing.", "esc", "Nothing removed",
			workspace.RemovalCheck{BranchHead: "c1", CantTell: errors.New("the head is missing")}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p, v, f := startLife(t, peekSetup{})
			f.set(func(f *fakeSteer) { f.work = tc.work })
			selectRow(p, v, "session:stopped")
			p.keys("X")
			waitAsk(p, "Remove #20 with its worktree and branch pr-#20?")
			answer(p, "y")
			waitAsk(p, tc.ask)
			wantCalls(p, f)
			answer(p, tc.answer)
			waitMessage(p, tc.says)
			wantCalls(p, f, tc.want...)
		})
	}
}

// TestRemovalQuestions: the first question says what goes, and what else the
// developer should know of.
func TestRemovalQuestions(t *testing.T) {
	s := store.Session{Branch: "pr-#7"}
	for _, tc := range []struct {
		job   removal
		found core.Removal
		want  string
	}{
		{removal{}, core.Removal{HasWorktree: true, Running: true, Work: workspace.RemovalCheck{BranchHead: "c1", Ignored: 1}},
			"Remove #7 with its worktree and branch pr-#7? Its agent will stop. 1 file git ignores goes too. [y/N] "},
		{removal{}, core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{BranchHead: "c1", Ignored: 12}},
			"Remove #7 with its worktree and branch pr-#7? 12 files git ignores go too. [y/N] "},
		{removal{}, core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{BranchHead: "c1", CheckedOutAt: "/src/api"}},
			"Remove #7 with its worktree? Its branch stays: /src/api has it checked out. [y/N] "},
		{removal{}, core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{BranchHead: "c1", WorktreeGone: true}},
			"Remove #7 with its branch pr-#7? [y/N] "},
		{removal{}, core.Removal{}, "Remove #7? It has no worktree. [y/N] "},
		{removal{clean: true}, core.Removal{HasWorktree: true, Work: onBranch},
			"Clean up #7: delete its worktree and branch pr-#7? The session stays. [y/N] "},
		{removal{clean: true}, core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{WorktreeGone: true}},
			"Clean up #7? Its worktree is gone already. [y/N] "},
		{removal{clean: true, offered: true}, core.Removal{HasWorktree: true, Work: onBranch},
			"#7 is done. Clean up its worktree and branch pr-#7? The session stays. [y/N] "},
	} {
		tc.job.name, tc.found.Session = "#7", s
		if got := tc.job.question(tc.found); got != tc.want {
			t.Errorf("question\n%q\nwant\n%q", got, tc.want)
		}
	}
}

// TestRemovalQuestionsAt80Columns: the line still says that the agent stops
// and, unless a long name or a branch that stays takes the room, how many
// ignored files go.
func TestRemovalQuestionsAt80Columns(t *testing.T) {
	remove, clean, offer := removal{}, removal{clean: true}, removal{clean: true, offered: true}
	busy := core.Removal{HasWorktree: true, Running: true, Work: workspace.RemovalCheck{BranchHead: "c1", Ignored: 12}}
	one, elsewhere := busy, busy
	one.Work.Ignored = 1
	elsewhere.Work.CheckedOutAt = "/Users/dev/src/acme/api"
	idle := core.Removal{HasWorktree: true, Work: onBranch}
	for _, tc := range []struct {
		job   removal
		name  string
		found core.Removal
		want  []string
	}{
		{remove, "#20", busy, []string{"Remove #20: worktree, branch? 12", "ignored files go, agent stops. [y/N]"}},
		{remove, "#20", one, []string{"Remove #20: worktree, branch? 1 ", "ignored file goes, agent stops. [y/N]"}},
		{clean, "#20", busy, []string{"Clean up #20: worktree, branch? 12", "red files go, agent stops. [y/N]"}},
		{offer, "#20", busy, []string{"Clean up #20: worktree, branch? 12", "red files go, agent stops. [y/N]"}},
		{clean, "#20", idle, []string{"Clean up #20: worktree, branch? session stays. [y/N]"}},
		{remove, "#20", idle, []string{"Remove #20 with its worktree and branch pr-#20? [y/N]"}},
		{remove, "#20", elsewhere, []string{"Remove #20: worktree? branch stays", "red files go, agent stops. [y/N]"}},
		{remove, "#20 in acme/a-long-repository-name", busy, []string{"Remove #20 in acme/", "files go, agent stops. [y/N]"}},
	} {
		tc.job.name, tc.found.Session = tc.name, store.Session{Branch: "pr-#20"}
		v := NewProjectView(ProjectOptions{})
		v.ShowProject("api")
		s := store.Session{ID: "a", Project: "api", TicketNumber: 20}
		v.Show(projectData{project: "api", sessions: []sessionData{{session: s}}})
		v.lists[runningPage].Select(1)
		m := newModel(t, Options{Views: []View{v}})
		m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
		tc.job.id = "a"
		v.removalFound(m, removalChecked{job: tc.job, found: tc.found})
		line := ansi.Strip(m.renderLine())
		for _, want := range tc.want {
			if !strings.Contains(line, want) {
				t.Errorf("the line shows\n%q\nwithout\n%q", line, want)
			}
		}
	}
}

// TestMessagesAt80Columns: beside long counts, the status line still names
// the session and the key of a merge, and of a removal that kept uncommitted
// work.
func TestMessagesAt80Columns(t *testing.T) {
	kept := core.Removal{HasWorktree: true, Work: workspace.RemovalCheck{Uncommitted: []string{"a", "b", "c"}}}
	merged := func(numbers ...int) func(m *Model) {
		return func(m *Model) {
			for _, n := range numbers {
				m.merged.waiting = append(m.merged.waiting, store.Session{ID: fmt.Sprint(n), Project: "api", TicketNumber: n})
			}
			m.announceMerged()
		}
	}
	for name, tc := range map[string]struct {
		show func(m *Model)
		want string
	}{
		"a merge":    {merged(18), "#18 Done: c on its row"},
		"two merges": {merged(18, 19), "2 Done: c on each row"},
		"uncommitted": {func(m *Model) { m.Inform(removal{name: "#20"}.uncommitted(m.keys(), kept)) },
			"Kept #20: A archives"},
		"uncommitted, clean up": {func(m *Model) { m.Inform(removal{name: "#20", clean: true}.uncommitted(m.keys(), kept)) },
			"Kept #20: 3 uncommit"},
	} {
		t.Run(name, func(t *testing.T) {
			projects := NewProjectsView(ProjectsOptions{Dir: t.TempDir(), LoadConfig: configOf("api", 1)})
			v := NewProjectView(ProjectOptions{})
			v.ShowProject("api")
			m := newModel(t, Options{Views: Views(projects, v, nil)})
			m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
			m.Open(Project)
			m.counts.Count = core.Count{Blocked: 5, Failed: 1, Review: 1}
			tc.show(m)
			line := ansi.Strip(m.renderStatus())
			if !strings.Contains(line, "Projects › api  "+tc.want) || !strings.HasSuffix(line, "Blocked 5 (1 failed) · Review 1") {
				t.Errorf("the status line is %q, want %q in it", line, tc.want)
			}
		})
	}
}

// TestRemovedText names the branches that stay.
func TestRemovedText(t *testing.T) {
	out := core.Removed{Session: store.Session{Branch: "pr-#7"}, Work: workspace.Removed{Worktree: true,
		BranchKept: "in use", OtherBranches: []string{"try-2"}}}
	if got, want := (removal{name: "#7"}).did(out, false), "Removed #7 with its worktree; branches pr-#7, try-2 stay"; got != want {
		t.Errorf("%q, want %q", got, want)
	}
}

// TestCleanUp: c on a Done session deletes its worktree and branch after the
// same check and questions, and the session stays selected, as Done, with a
// panel that says so.
func TestCleanUp(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	selectRow(p, v, "session:done")
	p.keys("enter")
	for _, a := range []string{"n", "esc"} {
		p.keys("c")
		waitAsk(p, "Clean up #21: delete its worktree and branch pr-#21? The session stays.")
		answer(p, a)
		waitMessage(p, "Nothing cleaned up")
	}
	f.set(func(f *fakeSteer) { f.work.Uncommitted = []string{"a"} })
	p.keys("c")
	waitMessage(p, "Kept #21: 1 uncommitted file, so nothing was removed; c cleans it up once that is committed or gone")
	wantCalls(p, f)

	f.set(func(f *fakeSteer) { f.work = workspace.RemovalCheck{BranchHead: "c1", Unpushed: 2} })
	p.keys("c")
	waitAsk(p, "Clean up #21")
	answer(p, "y")
	waitAsk(p, "pr-#21 has 2 commits that are on no remote.")
	answer(p, "n")
	waitMessage(p, "Cleaned up #21: its worktree went; branch pr-#21 stays")
	wantCalls(p, f, steerCall{"CleanUp", "done", "keep the branch"})
	waitScreen(p, CleanedUpText)
	if text := peekText(p); !strings.Contains(text, "D still shows the diff of PR #27.") {
		t.Errorf("the panel:\n%s", text)
	}
	waitState(p, v, "done", rules.Done)
	p.look(func(m *Model) {
		if slices.Contains(v.Hints(), "clean-up") {
			t.Error("the hints still offer to clean up")
		}
	})
	p.keys("c")
	waitMessage(p, "#21 has no worktree left to clean up")
}

// TestCleanedUpSessionsDiff: D still opens the pull request's diff.
func TestCleanedUpSessionsDiff(t *testing.T) {
	st := newStore(t)
	done := everyState[len(everyState)-1]
	done.cleaned = true
	seedSessions(t, st, done)
	pv := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, PeekEvery: time.Hour})
	pv.ShowProject("api")
	dv := NewDiffView(DiffOptions{Now: func() time.Time { return tNow }})
	p := start(t, Options{Store: st, Views: []View{pv, dv}}, 200, 30)
	p.waitFor(5*time.Second, "the Project view to load", func(*Model) bool { return pv.loaded })
	selectRow(p, pv, "session:done")
	p.keys("D")
	p.waitFor(5*time.Second, "the Diff view with the PR", func(m *Model) bool {
		return m.Current().ID() == Diff && strings.Contains(stripped(m), "PR #27")
	})
}

// TestOfferAfterMarkDone: after m the clean-up question follows. n leaves the
// session in the list as Done, and y cleans it up (US4.5, US13.5).
func TestOfferAfterMarkDone(t *testing.T) {
	const ask = "#18 is done. Clean up its worktree and branch pr-#18? The session stays."
	for _, tc := range []struct {
		answer, says string
		calls        []steerCall
	}{
		{"n", "Nothing cleaned up: #18 keeps its worktree and branch", []steerCall{{"MarkDone", "review", ""}}},
		{"esc", "Nothing cleaned up: #18 keeps its worktree and branch", []steerCall{{"MarkDone", "review", ""}}},
		{"y", "Cleaned up #18: its worktree and branch went", []steerCall{{"MarkDone", "review", ""}, {"CleanUp", "review", ""}}},
	} {
		t.Run(tc.answer, func(t *testing.T) {
			p, v, f := startLife(t, peekSetup{})
			selectRow(p, v, "session:review")
			p.keys("m")
			waitAsk(p, ask)
			answer(p, tc.answer)
			waitMessage(p, tc.says)
			waitState(p, v, "review", rules.Done)
			wantCalls(p, f, tc.calls...)
		})
	}
}

// TestOfferAsksNothing: uncommitted work turns the offer into a message; a
// stopped session, which m leaves Stopped, and one with no worktree get none.
func TestOfferAsksNothing(t *testing.T) {
	bare := seeded{id: "bare", ticket: 50, title: "No worktree", status: rules.Status{State: rules.ReadyForReview}, cleaned: true}
	p, v, f := startLife(t, peekSetup{}, bare)
	f.set(func(f *fakeSteer) { f.work.Uncommitted = []string{"a", "b"} })
	selectRow(p, v, "session:review")
	p.keys("m")
	waitMessage(p, "Kept #18: 2 uncommitted files, so nothing was removed; c cleans it up")
	n := f.checked()
	for _, id := range []string{"stopped", "bare"} {
		selectRow(p, v, "session:"+id)
		p.keys("m")
		waitMessage(p, "Marked #")
		p.look(func(m *Model) { m.msg = message{} })
	}
	if got := f.checked(); got != n {
		t.Errorf("%d checks for sessions with nothing to clean up", got-n)
	}
	p.look(func(m *Model) {
		if m.Mode() != Normal {
			t.Error("a question opened")
		}
	})
}

// TestLateChecks: a check that comes back after the row, the page, the view
// or the mode changed asks nothing and leaves what is typed alone. An offer
// then says nothing either.
func TestLateChecks(t *testing.T) {
	moves := map[string]func(p *program, v *ProjectView){
		"another row":  func(p *program, v *ProjectView) { selectRow(p, v, "session:ask") },
		"another page": func(p *program, v *ProjectView) { p.keys("tab") },
		"another view": func(p *program, v *ProjectView) { p.look(func(m *Model) { m.Open(Diff) }) },
		"typing":       func(p *program, v *ProjectView) { p.keys("/"); p.typeText("dark") },
		"an overlay": func(p *program, v *ProjectView) {
			p.look(func(m *Model) { m.OpenOverlay(blankOverlay{}) })
		},
	}
	for _, job := range []struct{ key, row, says string }{
		{"A", "review", "Didn't archive #18: you moved on while Focus checked it. A tries again."},
		{"X", "review", "Didn't remove #18: you moved on while Focus checked it. X tries again."},
		{"c", "done", "Didn't clean up #21: you moved on while Focus checked it. c tries again."},
		{"m", "review", ""},
	} {
		for name, move := range moves {
			t.Run(job.key+" "+name, func(t *testing.T) {
				st := newStore(t)
				seedSessions(t, st, peekStates()...)
				f := &fakeSteer{st: st, work: onBranch, running: map[string]bool{"review": true, "done": true}, checkHold: make(chan struct{})}
				v := NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }, Steer: f, PeekEvery: time.Hour})
				v.ShowProject("api")
				p := start(t, Options{Store: st, Views: []View{v, NewDiffView(DiffOptions{})}}, 200, 40)
				p.waitFor(5*time.Second, "the Project view to load", func(*Model) bool { return v.loaded })
				selectRow(p, v, "session:"+job.row)
				p.keys(job.key)
				p.waitFor(5*time.Second, "the check to start", func(*Model) bool { return f.checked() == 1 })
				move(p, v)
				typed := func(m *Model) string {
					if m.input == nil {
						return ""
					}
					return m.input.Label + m.input.ti.Value()
				}
				var before string
				p.look(func(m *Model) { before = typed(m); m.msg = message{} })
				close(f.checkHold)
				if job.says != "" {
					waitMessage(p, job.says)
				}
				p.waitFor(5*time.Second, "the check to end", func(*Model) bool { return len(v.busy) == 0 })
				p.look(func(m *Model) {
					if got := typed(m); got != before {
						t.Errorf("typing %q, want %q", got, before)
					}
					if msg, _ := m.Message(); job.says == "" && msg != "" {
						t.Errorf("the offer says %q", msg)
					}
				})
				for _, c := range f.recorded() {
					if c.method != "MarkDone" {
						t.Errorf("called %+v", c)
					}
				}
			})
		}
	}
}

// TestOneJobAtATime: while a check runs, another key on that session starts
// nothing.
func TestOneJobAtATime(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	f.set(func(f *fakeSteer) { f.checkHold = make(chan struct{}) })
	selectRow(p, v, "session:stopped")
	p.keys("X")
	p.waitFor(5*time.Second, "the check to start", func(*Model) bool { return f.checked() == 1 })
	for _, key := range []string{"X", "A", "u"} {
		p.look(func(m *Model) { m.msg = message{} })
		p.keys(key)
		waitMessage(p, "#20 is still being checked")
	}
	close(f.checkHold)
	waitAsk(p, "Remove #20")
	if n := f.checked(); n != 1 {
		t.Errorf("%d checks, want one", n)
	}
}

// TestRemovalFails: a check or a removal that fails says why.
func TestRemovalFails(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	f.set(func(f *fakeSteer) { f.checkErr = core.ErrRepoGone })
	selectRow(p, v, "session:done")
	for key, verb := range map[string]string{"X": "remove", "c": "clean up"} {
		p.keys(key)
		if !waitMessage(p, "Can't "+verb+" #21: its repository is no longer there; archive the session instead") {
			t.Errorf("%s: the check's error isn't shown as a failure", key)
		}
	}
	f.set(func(f *fakeSteer) { f.checkErr, f.err = nil, errors.New("git: boom") })
	p.keys("X")
	waitAsk(p, "Remove #21")
	answer(p, "y")
	if !waitMessage(p, "Couldn't remove #21: git: boom") {
		t.Error("the removal's error isn't shown as a failure")
	}
	waitState(p, v, "done", rules.Done)
}

// merge makes a session Done as its merged pull request does.
func merge(t *testing.T, st *store.Store, ids ...string) {
	t.Helper()
	for _, id := range ids {
		setState(t, st, id, rules.Status{State: rules.Done}, 0)
	}
}

// TestMergeIsAnnounced: a session a merge makes Done while Focus runs gets a
// message that names it and c, and never a question. Nothing is said of one
// that was Done at the start.
func TestMergeIsAnnounced(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	time.Sleep(2 * WatchEvery)
	p.look(func(m *Model) {
		if msg, _ := m.Message(); msg != "" {
			t.Errorf("at the start Focus says %q", msg)
		}
	})
	selectRow(p, v, "session:review")
	merge(t, f.st, "review")
	waitMessage(p, "#18 Done: c cleans up. Its pull request merged")
	waitState(p, v, "review", rules.Done)
	p.look(func(m *Model) {
		if m.Mode() != Normal {
			t.Error("a merge opened a question")
		}
	})
	if n := f.checked(); n != 0 {
		t.Errorf("a merge started %d checks", n)
	}
}

// TestMergeWaitsForTyping: while text is being typed nothing shows. The
// merges found meanwhile are then named in one message.
func TestMergeWaitsForTyping(t *testing.T) {
	p, v, f := startLife(t, peekSetup{})
	p.keys("/")
	p.typeText("dark")
	merge(t, f.st, "review", "working")
	p.waitFor(5*time.Second, "the merges to be read", func(m *Model) bool { return len(m.merged.waiting) == 2 })
	time.Sleep(2 * WatchEvery)
	p.look(func(m *Model) {
		if msg, _ := m.Message(); msg != "" || m.Mode() != Insert || m.input.ti.Value() != "dark" {
			t.Errorf("while typing: message %q, mode %v", msg, m.Mode())
		}
	})
	p.keys("esc")
	waitMessage(p, "2 Done: c on each row cleans up: ")
	p.look(func(m *Model) {
		msg, _ := m.Message()
		if !strings.Contains(msg, "#18") || !strings.Contains(msg, "#19") || !strings.HasSuffix(msg, "Their pull requests merged") {
			t.Errorf("the message is %q", msg)
		}
		if _, ok := v.selectedSession(); !ok {
			t.Error("no session is selected")
		}
	})
}

func TestMergeWatch(t *testing.T) {
	session := func(id string, st rules.State) store.Session {
		return store.Session{ID: id, State: core.StateName(st), WorktreePath: "/w/" + id}
	}
	working, done := session("a", rules.Working), session("a", rules.Done)
	marked, bare := done, done
	marked.Done, bare.WorktreePath = true, ""
	for name, tc := range map[string]struct {
		reads [][]store.Session
		want  int
	}{
		"done at the start":       {[][]store.Session{{done}}, 0},
		"merged":                  {[][]store.Session{{working}, {done}}, 1},
		"still waiting":           {[][]store.Session{{working}, {done}, {done}}, 1},
		"marked done":             {[][]store.Session{{working}, {marked}}, 0},
		"no worktree":             {[][]store.Session{{working}, {bare}}, 0},
		"cleaned up meanwhile":    {[][]store.Session{{working}, {done}, {bare}}, 0},
		"archived meanwhile":      {[][]store.Session{{working}, {done}, {}}, 0},
		"brought back":            {[][]store.Session{{working}, {}, {done}}, 0},
		"merged after more work":  {[][]store.Session{{done}, {working}, {done}}, 1},
		"back to work, unmerged?": {[][]store.Session{{working}, {done}, {working}}, 0},
	} {
		var w mergeWatch
		for _, r := range tc.reads {
			w.read(r)
		}
		if len(w.waiting) != tc.want {
			t.Errorf("%s: %d to announce, want %d", name, len(w.waiting), tc.want)
		}
	}
}

// TestMergeInAnotherProject names the project.
func TestMergeInAnotherProject(t *testing.T) {
	m := newModel(t, Options{Views: []View{NewProjectView(ProjectOptions{})}})
	m.merged.waiting = []store.Session{{ID: "a", Project: "web", TicketNumber: 7}}
	m.announceMerged()
	if msg, _ := m.Message(); msg != "web #7 Done: c on its row cleans up. Its pull request merged" {
		t.Errorf("the message is %q", msg)
	}
}

// TestLifecycleGolden snapshots the Archived tab with sessions and empty,
// and a Done row's hints and panel before and after a cleanup. Run with
// -update to rewrite the snapshots.
func TestLifecycleGolden(t *testing.T) {
	cleaned := peekStates()
	cleaned[len(cleaned)-1].cleaned = true
	for _, tc := range []struct {
		name     string
		sessions []seeded
		row      string
	}{
		{"archived", append(peekStates(), archivedRows...), "old"},
		{"archived-empty", nil, ""},
		{"done", nil, "done"},
		{"done-cleaned-up", cleaned, "done"},
	} {
		for _, width := range []int{80, 200} {
			t.Run(fmt.Sprintf("%s-%dx30", tc.name, width), func(t *testing.T) {
				p, v, _ := startLife(t, peekSetup{sessions: tc.sessions, size: []int{width, 30}})
				switch tc.row {
				case "":
					p.keys("4")
				case "old":
					toArchived(p, v, "old")
				default:
					selectRow(p, v, "session:"+tc.row)
				}
				if tc.row != "" {
					p.keys("enter")
				}
				if tc.name == "archived" || tc.name == "done" {
					p.waitFor(5*time.Second, "the pane's first read", func(m *Model) bool { return len(v.peek.output) > 0 })
				}
				out := p.screen()
				checkSize(t, out, width, 30)
				golden.RequireEqual(t, out)
			})
		}
	}
}
