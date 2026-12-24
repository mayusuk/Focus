package tui

import (
	"context"
	"errors"
	"fmt"

	tea "charm.land/bubbletea/v2"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// The Diff view on a session started outside Focus (spec.md, What works per
// session origin; Phase 4 plan decision 29): the changes in the folder it
// works in, read-only for Focus as any diff is. It has no pull request side.

const (
	// OwnChangesText warns, after checkoutMark, that the diff isn't the
	// session's alone.
	OwnChangesText = "It works in your own checkout, so this shows your own changes too."
	// EndedText heads the diff of a session that has ended.
	EndedText = "This session has ended. {refresh-diff} still reads the diff from its folder."
	// MovedText heads the diff once the session works in another worktree.
	MovedText = "It now works in %s: {refresh-diff} shows the changes there."
	// NoGitText stands for the diff of a session outside git.
	NoGitText = "This session's folder isn't in a git repository, so it has no diff."
	// WasNoGitText takes its place once that may no longer be so.
	WasNoGitText = "The folder wasn't in a git repository when Focus read it, so there is no diff to show."
	// RepoMadeText heads it once the same folder is in a repository.
	RepoMadeText = "Its folder is in a git repository now: {refresh-diff} shows the changes there."
	// NoPRSideText is what w says on an outside session.
	NoPRSideText = "Focus doesn't look up the pull request of a session it didn't start, so there is only this diff"
	// NoSendText is what S says on one.
	NoSendText = "Focus can't send a check to a session it didn't start"
)

// errNotInGit is why a session outside git has no diff.
var errNotInGit = errors.New("the folder isn't in a git repository")

// outsideShown is the outside session the Diff view shows.
type outsideShown struct {
	// o is the session as last read, and ended says that it has ended since.
	o     store.OutsideSession
	ended bool
	// read is where the diff shown was read, and what it is compared with.
	// Until one has been it has only at, as the store has it.
	read outsideRead
}

// outsideRead is where in git an outside session's diff was read, whether that
// is the developer's checkout, and what the diff is compared with.
type outsideRead struct {
	place    workspace.Place
	at       core.Isolation
	compared workspace.Compared
	// worktree and folder are where the session worked then as the store had it,
	// which place can be ahead of, as when a repository was made since the
	// session's last turn. Both are empty until a read got that far.
	worktree, folder string
}

// done reports whether git has been read, also when it found no repository.
func (r outsideRead) done() bool { return r.worktree != "" || r.folder != "" }

// noRepo reports whether git was read and the folder wasn't in a repository.
func (r outsideRead) noRepo() bool { return r.done() && r.place.Worktree == "" }

// moved reports whether the session works elsewhere than where the diff was
// read: its stored place is another one, and has changed since. One that only
// catches up with what git said then hasn't moved. Outside git there is only the
// folder to go by.
func (out *outsideShown) moved() bool {
	o, read := out.o, out.read
	if read.noRepo() {
		return o.Folder != read.folder
	}
	return read.place.Worktree != "" && !o.PlaceUnread && o.WorktreePath != read.place.Worktree &&
		(o.WorktreePath != read.worktree || o.Folder != read.folder)
}

// repoMade reports whether the folder that was read outside git is in a
// repository now, as the store has it.
func (out *outsideShown) repoMade() bool {
	o, read := out.o, out.read
	return read.noRepo() && !o.PlaceUnread && o.Folder == read.folder &&
		o.WorktreePath != "" && o.WorktreePath != read.worktree
}

// noGitText stands for the diff of a session whose folder wasn't in git.
func (out *outsideShown) noGitText() string {
	if out.moved() || out.repoMade() {
		return WasNoGitText
	}
	return NoGitText
}

// OpenOutside shows outside session o's diff on top of the current view.
func (v *DiffView) OpenOutside(m *Model, o store.OutsideSession) tea.Cmd {
	out := &outsideShown{o: o, read: outsideRead{at: core.OutsideIsolation(configured(m), o)}}
	return v.openOn(m, out.session(o.ID()), out)
}

// configured are the projects of the last config that loaded.
func configured(m *Model) []config.Project {
	pv, _ := m.ViewNamed(Project)
	if p, ok := pv.(interface{ projects() []config.Project }); ok {
		return p.projects()
	}
	return nil
}

// session is the outside session as the view holds any other: id names it, and
// its worktree is where the diff shown was read, which e opens files from. It
// has no repo, so nothing looks for a pull request. One that has ended is in no
// state, so its files open writable.
func (out *outsideShown) session(id string) store.Session {
	o := out.o
	s := store.Session{ID: id, Project: o.Project, Agent: o.Agent, Branch: out.read.place.Branch,
		WorktreePath: out.read.place.Worktree, TicketRepo: o.TicketRepo, TicketNumber: o.TicketNumber}
	if !out.ended {
		s.State, s.Reason = o.State, o.Reason
	}
	return s
}

// outsideNow reads the outside session that was o when last read: under its own
// ID, or as the one its process runs now, as after /clear. It returns o itself,
// and that it has ended, when there is neither.
func outsideNow(ctx context.Context, st *store.Store, o store.OutsideSession) (now store.OutsideSession, ended bool, err error) {
	now, err = st.GetOutside(ctx, o.Agent, o.AgentSessionID)
	if err == nil || !errors.Is(err, store.ErrNotFound) {
		return now, false, err
	}
	all, err := st.OutsideSessions(ctx)
	if err != nil {
		return o, false, err
	}
	for _, other := range all {
		if sameProcess(o, other) {
			return other, false, nil
		}
	}
	return o, true, nil
}

// showOutside takes in the outside session as Load read it.
func (v *DiffView) showOutside(o store.OutsideSession, ended bool) {
	if ended && !v.out.ended {
		v.gone = startSentence(outsideAgent(o)) + " ended: the diff stays as it was"
	}
	v.out.o, v.out.ended = o, ended
	v.mu.Lock()
	v.outside = &o
	v.mu.Unlock()
	v.session = v.out.session(v.session.ID)
	v.setRows()
}

// Shown implements ShownView: it says that the outside session shown ended.
func (v *DiffView) Shown(m *Model) {
	if v.gone != "" {
		m.Inform(v.gone)
		v.gone = ""
	}
}

// loadOutside reads the diff of the folder the outside session works in now.
func (v *DiffView) loadOutside(m *Model, gen int) tea.Cmd {
	src, o, projects := v.opts.Workspaces, v.out.o, configured(m)
	return func() tea.Msg {
		type result struct {
			d    *diff.UnifiedDiff
			read outsideRead
			err  error
		}
		r, err := withinDiffTime(func() result {
			d, read, err := readOutside(src, o, projects)
			return result{d, read, err}
		})
		if err == nil {
			err = r.err
		}
		return worktreeLoaded{gen: gen, d: r.d, err: err, outside: &r.read}
	}
}

// readOutside reads o's diff. Where o works in git is read afresh: the branch
// there, or the repository itself, may be newer than the session's last turn.
func readOutside(src DiffSource, o store.OutsideSession, projects []config.Project) (*diff.UnifiedDiff, outsideRead, error) {
	dir := orDefault(o.WorktreePath, o.Folder)
	if dir == "" {
		return nil, outsideRead{}, errors.New("Focus doesn't know the session's folder")
	}
	place, err := src.OutsidePlace(dir)
	if err != nil {
		return nil, outsideRead{}, err
	}
	read := outsideRead{place: place, worktree: o.WorktreePath, folder: o.Folder}
	if place.Worktree == "" {
		read.at = core.NotInGit
		return nil, read, errNotInGit
	}
	o.PlaceUnread, o.WorktreePath, o.CheckoutPath, o.Branch = false, place.Worktree, place.Checkout, place.Branch
	read.at = core.OutsideIsolation(projects, o)
	d, compared, err := src.OutsideDiff(place, core.OutsideBase(projects, o))
	read.compared = compared
	return d, read, err
}

// outsideLoaded takes in where the diff was read. A read that failed before it
// knew leaves what the header said.
func (v *DiffView) outsideLoaded(read outsideRead) {
	if read.at == core.IsolationUnknown {
		return
	}
	v.out.read = read
	v.session = v.out.session(v.session.ID)
}

// outsideLabel is SourceLabel for an outside session.
func (v *DiffView) outsideLabel() string {
	read, o := v.out.read, v.out.o
	branch := oneLine(orDefault(read.place.Branch, "detached HEAD"))
	if read.place.Worktree == "" {
		branch = oneLine(o.Branch)
	}
	what := "Worktree"
	switch read.at {
	case core.NotInGit:
		return "Folder · " + oneLine(core.ShortPath(orDefault(read.folder, o.Folder)))
	case core.InCheckout:
		what = "Your checkout"
	}
	if branch == "" {
		return what
	}
	return what + " · " + branch
}

// outsideHeader says, below the label, what an outside session's diff is: that
// it has the developer's own changes, what it is compared with, and whether it
// is still the session's.
func (v *DiffView) outsideHeader(width int) []string {
	out := v.out
	var lines []string
	if out.read.at == core.InCheckout {
		for _, l := range wrapItem(checkoutMark, OwnChangesText, width) {
			lines = append(lines, styles.blocked.Render(l))
		}
	}
	if v.wt.d != nil {
		for _, l := range wrapItem("", comparedText(out.read.compared), width) {
			lines = append(lines, styles.muted.Render(l))
		}
	}
	note := ""
	switch {
	case out.ended:
		note = v.text(EndedText)
	case out.moved():
		note = v.text(MovedText, oneLine(core.ShortPath(orDefault(out.o.WorktreePath, out.o.Folder))))
	case out.repoMade():
		note = v.text(RepoMadeText)
	}
	if note != "" {
		for _, l := range wrapItem("", note, width) {
			lines = append(lines, styles.blocked.Render(l))
		}
	}
	return lines
}

// comparedText says what an outside session's diff is compared with.
func comparedText(c workspace.Compared) string {
	base := oneLine(c.Base)
	why := ""
	switch c.Why {
	case workspace.NotOnly:
		text := "Compared with " + oneLine(c.With)
		if c.OnBase {
			text = fmt.Sprintf("On %s itself, compared with %s", base, oneLine(c.With))
		}
		if c.Fetched {
			text += " as last fetched"
		}
		return text + "."
	case workspace.NoCommits:
		return "Compared with nothing: the branch has no commits yet, so every file is new."
	case workspace.NoBase:
		why = "the repo has no origin/HEAD to say which branch is its base"
	case workspace.BaseMissing:
		why = "the base branch " + base + " isn't in the repo"
	case workspace.BaseIsLocal:
		why = "this is the base branch " + base + " itself, and origin doesn't have it"
	case workspace.Unrelated:
		why = "the branch shares no commit with the base branch " + base
	}
	return "Compared with the last commit, so only uncommitted changes show: " + why + "."
}

// SelectedOutside implements OutsideSelector.
func (v *ProjectsView) SelectedOutside() (store.OutsideSession, bool) {
	r, ok := v.selectedOther()
	return r.o, ok
}

// onOther is the action that check again's key runs on one of the Other
// sessions: D shows a session's diff wherever one is selected.
func (v *ProjectsView) onOther() string {
	if _, ok := v.selectedOther(); ok {
		return "diff"
	}
	return ""
}
