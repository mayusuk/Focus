package tui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Timings of the Diff view.
const (
	// WorktreeDiffTimeout bounds reading a worktree's diff.
	WorktreeDiffTimeout = time.Minute
	// PRDiffTimeout bounds fetching the pull request, its diff and the
	// branch's pushed head, for the ahead flag.
	PRDiffTimeout = time.Minute
	// SendCheckTimeout bounds sending a failed check to the agent.
	SendCheckTimeout = time.Minute
)

// The Diff view's texts; Keys.Text fills in the keys.
const (
	// AheadText flags a worktree with work its pull request doesn't have
	// (US4.8).
	AheadText = "Worktree is ahead of the PR · {switch-diff} shows the worktree diff"
	// LogNotReadyText is what S says when GitHub has no log for the failed
	// check yet, because its workflow run is still going.
	LogNotReadyText = "Check %s's log isn't ready until its workflow run finishes; {send-check} again then"
	// OpenFileText is the hunk pane's before a file is opened.
	OpenFileText = "{open-file} opens the selected file's changes."
)

// DiffSource is what the Diff view reads from a session's worktree:
// workspace.Git meets it.
type DiffSource interface {
	// Diff is the session's own changes against the merge base (K8).
	Diff(w workspace.Worktree) (*diff.UnifiedDiff, error)
	// Heads fetches the branch's pushed head, so Ahead can compare with
	// the pull request's head.
	Heads(w workspace.Worktree) (local, pushed string, err error)
	// Ahead says whether the worktree has work prHead doesn't (US4.8).
	Ahead(w workspace.Worktree, prHead string) (bool, error)
	// OutsidePlace is where in git the folder of a session started outside
	// Focus is; zero outside git.
	OutsidePlace(dir string) (workspace.Place, error)
	// OutsideDiff is the changes there against base, or the repository's own
	// default branch when base is empty, and what they are compared with.
	OutsideDiff(p workspace.Place, base string) (*diff.UnifiedDiff, workspace.Compared, error)
}

var _ DiffSource = (*workspace.Git)(nil)

// DiffOptions configures the Diff view.
type DiffOptions struct {
	// Workspaces reads worktree diffs; nil when this Focus can't.
	Workspaces DiffSource
	// CodeHost reads pull request diffs; nil when this Focus can't.
	CodeHost codehost.CodeHost
	// RefreshPR reads a branch's pull request into the store now
	// (core.Poller's RefreshPR); nil uses what the poller last stored.
	RefreshPR func(ctx context.Context, repo, branch string) error
	// SendFailedCheck sends a failed check to a session's agent
	// (core.Dispatcher's SendFailedCheck); nil when this Focus can't.
	SendFailedCheck func(ctx context.Context, id, check string) (store.Session, error)
	// Editor is the developer's editor command, for e; $EDITOR's, or else
	// editor.Default, when it is nil or gives none.
	Editor func() string
	// Now is the clock, for a stale diff's age; time.Now when nil.
	Now func() time.Time
}

// diffMode is which diff the view shows.
type diffMode int

const (
	worktreeMode diffMode = iota
	prMode
	// noMode is no diff shown yet.
	noMode diffMode = -1
)

// diffState is one diff as far as it has loaded.
type diffState struct {
	d       *diff.UnifiedDiff
	err     error
	loading bool
	// at is when d was fetched, number the pull request it is of, and
	// head that pull request's head commit then.
	at     time.Time
	number int
	head   string
}

// The pages a Tab goes through: the file list, the hunks and, for a pull
// request, its checks.
const (
	filesPane = 0
	hunksPane = 1
	hunksPage = 0
	checkPage = 1
)

// DiffView is the Diff view (spec.md, Views; J5.2, US4): a session's
// worktree diff, or its pull request's once one exists, as a file list and
// the opened file's hunks, with the PR's checks on a page beside the hunks.
// It opens with D on a session's row. The file list shows at once; a
// file's hunks are parsed when it is opened (spec.md, Edge cases).
type DiffView struct {
	opts   DiffOptions
	files  *List
	hunks  *List
	checks *List
	panes  []*Pane
	// keys names the keys in the view's texts.
	keys Keys
	// hunksOf parses a file's hunks: File.Hunks, which tests count.
	hunksOf func(*diff.File) ([]diff.Hunk, error)

	// mu guards id and outside, which Load reads off the UI goroutine. outside
	// is the session shown as last read when it was started outside Focus, and
	// nil otherwise. id stays the one it was opened with, also after /clear.
	mu      sync.Mutex
	id      string
	outside *store.OutsideSession

	// What the view shows, changed only on the UI goroutine. gen counts the
	// loads started, so a late one is dropped.
	gen     int
	session store.Session
	// out is what the view knows of a session started outside Focus, whose
	// session then only stands in for it; nil on one of Focus's own. gone says
	// that it ended, for Shown.
	out  *outsideShown
	gone string
	// pr is the branch's pull request as the store caches it; nil when it
	// has none.
	pr *store.PullRequest
	// chose is set once the developer switches with w; until then the view
	// shows the PR's diff whenever there is a PR.
	chose bool
	mode  diffMode
	wt    diffState
	prd   diffState
	ahead bool
	// cache holds each branch's last PR diff, shown while a fetch runs
	// and, marked stale, when it fails.
	cache map[string]diffState
	// shownMode and shownDiff are the diff the file list was built from.
	shownMode diffMode
	shownDiff *diff.UnifiedDiff
	// open is the file whose hunks show, and openPath its path, which
	// stays open across a reload or a switch to the other diff.
	open      *diff.File
	openPath  string
	openHunks []diff.Hunk
	openErr   error
	// sending is the check being sent, empty when none is, and sendingID the
	// session it goes to, which may not be the one shown.
	sending, sendingID string
	// editing is set from when e opens an editor until it has exited.
	editing bool
	// checking is the press of e that waits for git before its editor opens
	// (editChecked); nil when none does.
	checking *editRequest
}

// NewDiffView returns the Diff view, showing no session until D opens one.
func NewDiffView(opts DiffOptions) *DiffView {
	if opts.Now == nil {
		opts.Now = time.Now
	}
	v := &DiffView{
		opts:      opts,
		files:     &List{},
		hunks:     &List{},
		checks:    &List{},
		hunksOf:   (*diff.File).Hunks,
		cache:     map[string]diffState{},
		shownMode: noMode,
	}
	v.panes = []*Pane{
		{Weight: 1, Pages: []*Page{{Title: "Files", List: v.files, Status: v.filesStatus}}},
		{Weight: 2, Pages: []*Page{
			{Title: "Hunks", List: v.hunks, Above: v.header, Status: v.hunksStatus},
			{Title: "Checks", List: v.checks, Above: v.checksHeader},
		}},
	}
	return v
}

// SetKeys implements KeyNamer.
func (v *DiffView) SetKeys(k Keys) { v.keys = k }

// text is a text of the view's, with the keys of the actions it names
// (Keys.Text).
func (v *DiffView) text(format string, args ...any) string {
	return v.keys.Text(Diff, format, args...)
}

func (v *DiffView) ID() ViewID     { return Diff }
func (v *DiffView) Panes() []*Pane { return v.panes }

// Title is "Diff", with the session's ticket once one is open.
func (v *DiffView) Title() string {
	if v.session.TicketNumber != 0 {
		return "Diff " + label(v.session)
	}
	return "Diff"
}

// Files, Hunks and Checks return the view's lists.
func (v *DiffView) Files() *List  { return v.files }
func (v *DiffView) Hunks() *List  { return v.hunks }
func (v *DiffView) Checks() *List { return v.checks }

// SessionID returns the ID of the session shown.
func (v *DiffView) SessionID() string {
	v.mu.Lock()
	defer v.mu.Unlock()
	return v.id
}

// Actions are the view's own, and D in the Project view, which opens it. On the
// Projects view D is check again's key, which runs diff on the Other sessions.
func (v *DiffView) Actions() []Action {
	in := []ViewID{Diff}
	return []Action{
		{Name: "diff", Views: []ViewID{Project, Projects}, KeyViews: []ViewID{Project}, Keys: []string{"D"}, Hint: "diff", Run: v.openSelected},
		{Name: "open-file", Views: in, Keys: []string{"enter"}, Hint: "open file", Run: v.openSelectedFile},
		{Name: "next-hunk", Views: in, Keys: []string{"]"}, Hint: "next hunk", Run: func(m *Model) tea.Cmd { return v.jumpHunk(m, 1) }},
		{Name: "prev-hunk", Views: in, Keys: []string{"["}, Hint: "previous hunk", Run: func(m *Model) tea.Cmd { return v.jumpHunk(m, -1) }},
		{Name: "diff-next-page", Views: in, Keys: []string{"tab"}, Hint: "files, hunks, checks", Run: func(m *Model) tea.Cmd { return v.cycle(m, 1) }},
		{Name: "diff-prev-page", Views: in, Keys: []string{"shift+tab"}, Hint: "back a page", Run: func(m *Model) tea.Cmd { return v.cycle(m, -1) }},
		{Name: "switch-diff", Views: in, Keys: []string{"w"}, Hint: "PR or worktree", Run: v.switchDiff},
		{Name: "edit-file", Views: in, Keys: []string{"e"}, Hint: "edit file", Run: v.editFile},
		{Name: "refresh-diff", Views: in, Keys: []string{"R"}, Hint: "reload", Run: v.refresh},
		{Name: "send-check", Views: in, Keys: []string{"S"}, Hint: "send failed check", Run: v.sendCheck},
		{Name: "close-diff", Views: in, Keys: []string{"q"}, Hint: "back", Run: func(m *Model) tea.Cmd {
			cmd, _ := m.Back()
			return cmd
		}},
	}
}

// Hints put the view's own actions first. An outside session has no pull
// request side, so its hints leave out the keys for one.
func (v *DiffView) Hints() []string {
	if v.out != nil {
		return []string{"open-file", "down", "up", "next-hunk", "prev-hunk", "diff-next-page", "edit-file", "refresh-diff", "close-diff", "jump-next-blocked", "zoom", "search"}
	}
	return []string{"open-file", "down", "up", "next-hunk", "prev-hunk", "diff-next-page", "switch-diff", "edit-file", "send-check", "refresh-diff", "close-diff", "jump-next-blocked", "zoom", "search"}
}

// diffData is what Load reads: the session and its branch's cached pull
// request.
type diffData struct {
	id      string
	session store.Session
	pr      *store.PullRequest
	// outside is the session instead when it was started outside Focus, and
	// ended whether it has ended since.
	outside *store.OutsideSession
	ended   bool
}

// Load reads the session and its branch's pull request as the store caches
// it.
func (v *DiffView) Load(ctx context.Context, st *store.Store) (any, error) {
	v.mu.Lock()
	id, outside := v.id, v.outside
	v.mu.Unlock()
	if id == "" {
		return diffData{}, nil
	}
	if outside != nil {
		o, ended, err := outsideNow(ctx, st, *outside)
		if err != nil {
			return nil, err
		}
		return diffData{id: id, outside: &o, ended: ended}, nil
	}
	s, err := st.GetSession(ctx, id)
	if err != nil {
		return nil, err
	}
	d := diffData{id: id, session: s}
	if d.pr, err = cachedPR(ctx, st, s); err != nil {
		return nil, err
	}
	return d, nil
}

// cachedPR is the session's branch's pull request as the store caches it,
// nil when there is none.
func cachedPR(ctx context.Context, st *store.Store, s store.Session) (*store.PullRequest, error) {
	if s.Repo == "" || s.Branch == "" {
		return nil, nil
	}
	pr, err := st.GetPR(ctx, s.Repo, s.Branch)
	switch {
	case errors.Is(err, store.ErrNotFound):
		return nil, nil
	case err != nil:
		return nil, err
	}
	return &pr, nil
}

// Show takes in what Load read, unless it is another session's.
func (v *DiffView) Show(data any) {
	d, ok := data.(diffData)
	if !ok || d.id == "" || d.id != v.SessionID() {
		return
	}
	if d.outside != nil {
		v.showOutside(*d.outside, d.ended)
		return
	}
	v.session, v.pr = d.session, d.pr
	v.setRows()
}

// The view's messages: what its loads found, and what sending a check did.
type (
	worktreeLoaded struct {
		gen int
		d   *diff.UnifiedDiff
		err error
		// outside is set for an outside session.
		outside *outsideRead
	}
	prLoaded struct {
		gen   int
		row   *store.PullRequest
		d     *diff.UnifiedDiff
		err   error
		ahead bool
	}
	checkSent struct {
		id    string
		check string
		// to is the agent the check went to, as messages name it.
		to  string
		err error
	}
)

// Receive takes in what the view's loads found and what a sent check did.
func (v *DiffView) Receive(m *Model, msg tea.Msg) tea.Cmd {
	switch msg := msg.(type) {
	case worktreeLoaded:
		if msg.gen == v.gen {
			v.wt = diffState{d: msg.d, err: msg.err}
			if msg.outside != nil {
				v.outsideLoaded(*msg.outside)
			}
			v.setRows()
		}
	case prLoaded:
		if msg.gen == v.gen {
			v.prLoaded(msg)
		}
	case checkSent:
		return v.checkSent(m, msg)
	case editChecked:
		return v.checked(m, msg)
	case fileEdited:
		return v.edited(m, msg)
	}
	return nil
}

// prLoaded takes in a pull request's fetch: its diff, which the cache keeps,
// or the cached diff marked stale when the fetch failed.
func (v *DiffView) prLoaded(msg prLoaded) {
	if msg.row != nil {
		v.pr = msg.row
	}
	v.ahead = msg.ahead
	key := v.cacheKey()
	switch {
	case msg.d != nil:
		v.prd = diffState{d: msg.d, at: v.opts.Now(), number: v.prNumber(), head: v.prHead()}
		v.cache[key] = v.prd
	case msg.err != nil:
		if c, ok := v.cache[key]; ok && c.number == v.prNumber() {
			c.err = msg.err
			v.prd = c
		} else {
			v.prd = diffState{err: msg.err}
		}
	default:
		v.prd = diffState{}
	}
	v.setRows()
}

// openSelected is D in the Project view, and on one of the Other sessions in
// the Projects view: it opens the Diff view on the selected session.
func (v *DiffView) openSelected(m *Model) tea.Cmd {
	if m.Current().ID() == Projects {
		if p, ok := m.Current().(OutsideSelector); ok {
			if o, ok := p.SelectedOutside(); ok {
				return v.OpenOutside(m, o)
			}
		}
		m.Inform("Select one of the Other sessions to see its diff, or open a project")
		return nil
	}
	pv, _ := m.ViewNamed(Project)
	sel, ok := pv.(SessionSelector)
	if !ok {
		m.Fail("There is no session to show the diff of")
		return nil
	}
	if g, ok := pv.(GroupSelector); ok {
		if advice, isGroup := g.SelectedGroup(); isGroup {
			m.Inform(advice)
			return nil
		}
	}
	if p, ok := pv.(OutsideSelector); ok {
		if o, isOutside := p.SelectedOutside(); isOutside {
			return v.OpenOutside(m, o)
		}
	}
	s, ok := sel.SelectedSession()
	if !ok {
		m.Inform("Select a session to see its diff")
		return nil
	}
	return v.Open(m, s)
}

// Open shows session s's diff on top of the current view: the worktree's
// diff loads at once, and the pull request's is fetched, each off the UI
// goroutine.
func (v *DiffView) Open(m *Model, s store.Session) tea.Cmd { return v.openOn(m, s, nil) }

// openOn is Open, with what the view knows of session s when it was started
// outside Focus.
func (v *DiffView) openOn(m *Model, s store.Session, out *outsideShown) tea.Cmd {
	v.mu.Lock()
	v.id, v.outside = s.ID, nil
	if out != nil {
		o := out.o
		v.outside = &o
	}
	v.mu.Unlock()
	v.out, v.gone = out, ""
	v.session, v.pr, v.chose, v.mode, v.ahead = s, nil, false, worktreeMode, false
	v.wt, v.prd = diffState{}, diffState{}
	// An editor asked for on the diff shown before doesn't open over this one.
	v.checking = nil
	v.shownMode, v.shownDiff, v.open, v.openPath, v.openHunks, v.openErr = noMode, nil, nil, "", nil, nil
	for _, l := range []*List{v.files, v.hunks, v.checks} {
		l.SetRows(nil)
		l.Select(0)
	}
	m.focus[Diff] = filesPane
	v.panes[hunksPane].page = hunksPage
	v.setRows()
	return tea.Batch(m.Open(Diff), v.load(m))
}

// load reads the worktree's diff and fetches the pull request's, each in
// its own command.
func (v *DiffView) load(m *Model) tea.Cmd {
	v.gen++
	gen, s := v.gen, v.session
	// The diff shown stays until the new one is read.
	v.wt.loading, v.wt.err = true, nil
	var cmds []tea.Cmd
	switch src := v.opts.Workspaces; {
	case src == nil:
		v.wt = diffState{err: errors.New("this Focus can't read worktrees")}
	case v.out != nil:
		cmds = append(cmds, v.loadOutside(m, gen))
	case s.WorktreePath == "":
		v.wt = diffState{err: errors.New("this session has no worktree")}
	default:
		cmds = append(cmds, func() tea.Msg {
			d, err := readWorktree(src, s)
			return worktreeLoaded{gen: gen, d: d, err: err}
		})
	}
	if st := m.Store(); st != nil && s.Repo != "" && s.Branch != "" {
		// What the cache holds shows while the fetch runs.
		v.prd = v.cache[v.cacheKey()]
		v.prd.err, v.prd.loading = nil, true
		refresh, host, src := v.opts.RefreshPR, v.opts.CodeHost, v.opts.Workspaces
		cmds = append(cmds, func() tea.Msg {
			ctx, cancel := context.WithTimeout(context.Background(), PRDiffTimeout)
			defer cancel()
			out := fetchPR(ctx, st, refresh, host, src, s)
			out.gen = gen
			return out
		})
	}
	v.setRows()
	return tea.Batch(cmds...)
}

// readWorktree reads the session's worktree diff, with a time limit.
func readWorktree(src DiffSource, s store.Session) (*diff.UnifiedDiff, error) {
	type result struct {
		d   *diff.UnifiedDiff
		err error
	}
	r, err := withinDiffTime(func() result {
		d, err := src.Diff(core.WorktreeOf(s))
		return result{d, err}
	})
	if err != nil {
		return nil, err
	}
	return r.d, r.err
}

// withinDiffTime is what read returns, unless it takes too long: git can't be
// cancelled, so it is then left to finish on its own.
func withinDiffTime[T any](read func() T) (T, error) {
	done := make(chan T, 1)
	go func() { done <- read() }()
	select {
	case r := <-done:
		return r, nil
	case <-time.After(WorktreeDiffTimeout):
		var none T
		return none, fmt.Errorf("git took more than %s", WorktreeDiffTimeout)
	}
}

// fetchPR reads the branch's pull request into the store, then fetches its
// diff and, with the branch's pushed head fetched, whether the worktree is
// ahead of it. A failed read keeps what the store cached; the diff is
// fetched for the cached PR all the same.
func fetchPR(ctx context.Context, st *store.Store, refresh func(context.Context, string, string) error,
	host codehost.CodeHost, src DiffSource, s store.Session) prLoaded {
	var out prLoaded
	var fetchErr error
	if refresh != nil {
		fetchErr = refresh(ctx, s.Repo, s.Branch)
	}
	row, err := cachedPR(ctx, st, s)
	if err != nil {
		out.err = err
		return out
	}
	out.row = row
	if row == nil || row.Number == 0 {
		out.err = fetchErr
		return out
	}
	if host == nil {
		out.err = errors.New("this Focus can't read pull requests")
	} else {
		owner, name, _ := strings.Cut(s.Repo, "/")
		pr := codehost.PullRequest{Repo: config.GitHubRepo{Owner: owner, Name: name}, Number: row.Number,
			HeadSHA: row.HeadSHA, HeadBranch: s.Branch, URL: row.URL}
		out.d, out.err = host.PRDiff(ctx, pr)
	}
	if out.err != nil && fetchErr != nil {
		out.err = fetchErr
	}
	if src != nil && s.WorktreePath != "" && row.HeadSHA != "" {
		// Heads fetches the pushed head, which Ahead needs in the
		// repository; a remote that can't be reached leaves the last one.
		// A worktree that can't be compared isn't flagged.
		w := core.WorktreeOf(s)
		_, _, _ = src.Heads(w)
		out.ahead, _ = src.Ahead(w, row.HeadSHA)
	}
	return out
}

// prHead is the branch's pull request's head commit as the store has it,
// empty when it has none.
func (v *DiffView) prHead() string {
	if v.pr == nil {
		return ""
	}
	return v.pr.HeadSHA
}

// outdated reports whether the pull request's diff shown was fetched for
// another pull request, or another head, than the one the store now has,
// as after the poller stores a new PR for the branch or a new push. R
// fetches it again.
func (v *DiffView) outdated() bool {
	return v.prd.d != nil && !v.prd.loading && (v.prd.number != v.prNumber() || v.prd.head != v.prHead())
}

// cacheKey names the session's branch in the cache.
func (v *DiffView) cacheKey() string { return v.session.Repo + "\x00" + v.session.Branch }

// prNumber is the branch's pull request's number, 0 when it has none.
func (v *DiffView) prNumber() int {
	if v.pr != nil {
		return v.pr.Number
	}
	return 0
}

// showing is the diff shown: the one the developer chose with w, or else
// the PR's once there is one (US4.2). A PR diff that failed with nothing
// cached gives way to the worktree's.
func (v *DiffView) showing() diffMode {
	want := v.mode
	if !v.chose {
		want = worktreeMode
		if v.prNumber() > 0 {
			want = prMode
		}
	}
	if want == prMode && (v.prNumber() == 0 || v.prd.d == nil && v.prd.err != nil) {
		return worktreeMode
	}
	return want
}

func (v *DiffView) state(mode diffMode) *diffState {
	if mode == prMode {
		return &v.prd
	}
	return &v.wt
}

// refresh is R: it reads the worktree's diff again and fetches the PR's.
func (v *DiffView) refresh(m *Model) tea.Cmd {
	m.Inform("Reloading the diff…")
	return v.load(m)
}

// switchDiff is w: it switches between the PR's diff and the worktree's
// (FR-022).
func (v *DiffView) switchDiff(m *Model) tea.Cmd {
	if v.out != nil {
		m.Inform(NoPRSideText)
		return nil
	}
	n := v.prNumber()
	if n == 0 {
		m.Inform("This session has no pull request yet, so there is only its worktree diff")
		return nil
	}
	next := prMode
	if v.showing() == prMode {
		next = worktreeMode
	}
	if next == prMode && v.prd.d == nil && v.prd.err != nil {
		m.Fail(v.text("PR #%d's diff didn't load: %v. {refresh-diff} tries again.", n, v.prd.err))
		return nil
	}
	v.chose, v.mode = true, next
	v.setRows()
	return nil
}

// openSelectedFile is Enter on the file list: it opens the selected file's
// hunks and moves to them.
func (v *DiffView) openSelectedFile(m *Model) tea.Cmd {
	if m.FocusedPane() != v.panes[filesPane] {
		m.Inform(v.text("{open-file} opens a file from the file list"))
		return nil
	}
	if !v.openSelectedRow() {
		m.Inform("Select a file to open it")
		return nil
	}
	v.focus(m, hunksPane, hunksPage)
	return nil
}

// openSelectedRow opens the file list's selected file, unless it is open
// already, and reports whether a file is selected.
func (v *DiffView) openSelectedRow() bool {
	r, _ := v.files.Selected()
	row, ok := r.(fileRow)
	if !ok {
		return false
	}
	if v.open != row.f {
		v.openFile(row.f, true)
		v.setRows()
	}
	return true
}

// openFile parses file f's hunks, the first time it is opened, and shows
// them, from the top when fresh.
func (v *DiffView) openFile(f *diff.File, fresh bool) {
	v.open, v.openPath = f, f.Path()
	v.openHunks, v.openErr = v.hunksOf(f)
	if fresh {
		v.hunks.SetRows(nil)
	}
	v.setHunkRows()
	if fresh {
		v.hunks.Select(0)
	}
}

// focus moves to pane and, on the hunk pane, its page.
func (v *DiffView) focus(m *Model, pane, page int) {
	m.focus[Diff] = pane
	if pane == hunksPane {
		v.panes[hunksPane].page = page
	}
}

// cycle is Tab and Shift-Tab: the file list, the hunks and, for a pull
// request, its checks. Reaching the hunks opens the selected file.
func (v *DiffView) cycle(m *Model, delta int) tea.Cmd {
	type place struct{ pane, page int }
	places := []place{{filesPane, 0}, {hunksPane, hunksPage}}
	if v.showing() == prMode {
		places = append(places, place{hunksPane, checkPage})
	}
	at := 0
	if m.focus[Diff] == hunksPane {
		at = 1
		if v.panes[hunksPane].page == checkPage && len(places) > 2 {
			at = 2
		}
	}
	next := places[((at+delta)%len(places)+len(places))%len(places)]
	v.focus(m, next.pane, next.page)
	if next.pane == hunksPane && next.page == hunksPage {
		v.openSelectedRow()
	}
	return nil
}

// jumpHunk is ] and [: the next hunk's header, or the one before, in the
// hunk pane.
func (v *DiffView) jumpHunk(m *Model, step int) tea.Cmd {
	if v.open == nil && !v.openSelectedRow() {
		m.Inform("Open a file to move between its hunks")
		return nil
	}
	v.focus(m, hunksPane, hunksPage)
	rows := v.hunks.Rows()
	for i := v.hunks.Index() + step; i >= 0 && i < len(rows); i += step {
		if _, ok := rows[i].(hunkRow); ok {
			v.hunks.Select(i)
			return nil
		}
	}
	if step > 0 {
		m.Inform("This is the file's last hunk")
	} else {
		m.Inform("This is the file's first hunk")
	}
	return nil
}

// sendCheck is S on the checks page: it sends the selected failed check
// to the session's agent (FR-042, US4.7), then goes back to the Project
// view. A check that didn't fail is refused.
func (v *DiffView) sendCheck(m *Model) tea.Cmd {
	if v.out != nil {
		text := NoSendText
		if !v.out.ended {
			text += ". It runs " + core.OutsideWhere(v.out.o)
		}
		m.Inform(text)
		return nil
	}
	if v.showing() != prMode || m.FocusedPane() != v.panes[hunksPane] || v.panes[hunksPane].page != checkPage {
		m.Inform(v.text("{send-check} sends a failed check from the PR's checks page: {diff-next-page} to it and select one"))
		return nil
	}
	r, _ := v.checks.Selected()
	row, ok := r.(checkRow)
	if !ok {
		m.Inform("Select a failed check to send it")
		return nil
	}
	name, to := row.c.Name, agentName(v.session)
	switch row.c.Result() {
	case codehost.Failed:
	case codehost.Pending:
		m.Fail(fmt.Sprintf("Check %s is still running; only a failed check can be sent to %s", name, to))
		return nil
	default:
		m.Fail(fmt.Sprintf("Check %s %s; only a failed check can be sent to %s", name, row.c.Result(), to))
		return nil
	}
	if v.opts.SendFailedCheck == nil {
		m.Fail("This Focus can't send checks to agents")
		return nil
	}
	if v.sending != "" {
		m.Inform(fmt.Sprintf("Check %s is being sent already", v.sending))
		return nil
	}
	v.sending, v.sendingID = name, v.session.ID
	// An editor still to open would open writable: the session is Working
	// only once the check's log is read and sent.
	v.checking = nil
	m.Inform(fmt.Sprintf("Sending check %s to %s…", name, to))
	id, send := v.session.ID, v.opts.SendFailedCheck
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), SendCheckTimeout)
		defer cancel()
		_, err := send(ctx, id, name)
		return checkSent{id: id, check: name, to: to, err: err}
	}
}

// checkSent takes in what sending a check did: on success, back to the
// Project view, where the session shows Working.
func (v *DiffView) checkSent(m *Model, msg checkSent) tea.Cmd {
	v.sending, v.sendingID = "", ""
	if errors.Is(msg.err, codehost.ErrLogNotReady) {
		// The whole error repeats its prefix before the advice, so the
		// status line would cut the advice off.
		m.Fail(v.text(LogNotReadyText, msg.check))
		return nil
	}
	if msg.err != nil {
		m.Fail(fmt.Sprintf("Couldn't send check %s: %v", msg.check, msg.err))
		return nil
	}
	m.Inform(fmt.Sprintf("Sent check %s to %s; the session is Working again", msg.check, msg.to))
	if m.Current().ID() == Diff && v.SessionID() == msg.id {
		cmd, _ := m.Back()
		return cmd
	}
	return m.Reload()
}

// setRows rebuilds the lists from the diff shown. A new diff keeps the
// opened file open when it is still there, and the same diff read again
// keeps the selection on the same line of it (sameLine).
func (v *DiffView) setRows() {
	mode := v.showing()
	ds := v.state(mode)
	if mode != v.shownMode || ds.d != v.shownDiff {
		old, at := v.hunks.Rows(), v.hunks.Index()
		_, keep := v.hunks.Selected()
		keep = keep && mode == v.shownMode
		v.shownMode, v.shownDiff = mode, ds.d
		v.open, v.openHunks, v.openErr = nil, nil, nil
		if ds.d != nil && v.openPath != "" {
			for _, f := range ds.d.Files {
				if f.Path() == v.openPath {
					v.openFile(f, false)
					if keep {
						v.hunks.Select(sameLine(old, at, v.hunks.Rows()))
					}
					break
				}
			}
			if v.open == nil {
				// The file is gone from this diff.
				v.openPath = ""
			}
		}
	}
	if mode != prMode && v.panes[hunksPane].page == checkPage {
		v.panes[hunksPane].page = hunksPage
	}
	v.setFileRows(mode, ds)
	v.setHunkRows()
	v.setCheckRows()
}

// setFileRows lists the diff's files, or says why there are none.
func (v *DiffView) setFileRows(mode diffMode, ds *diffState) {
	what := "worktree diff"
	if mode == prMode {
		what = fmt.Sprintf("PR #%d's diff", v.prNumber())
	}
	v.files.Empty = ""
	var rows []Row
	switch {
	case ds.d == nil && errors.Is(ds.err, errNotInGit):
		rows = []Row{NoteRow{ID: "note:files", Label: v.out.noGitText()}}
	case ds.d == nil && ds.err != nil:
		rows = []Row{NoteRow{ID: "note:files", Label: v.text("Couldn't read the %s: %v. {refresh-diff} tries again.", what, ds.err)}}
	case ds.d == nil:
		v.files.Empty = "Loading…"
	case len(ds.d.Files) == 0 && mode == prMode:
		rows = []Row{NoteRow{ID: "note:files", Label: "The pull request changes no files."}}
	case len(ds.d.Files) == 0:
		rows = []Row{NoteRow{ID: "note:files", Label: "No changes yet."}}
	}
	if ds.d != nil {
		for _, f := range ds.d.Files {
			rows = append(rows, fileRow{f: f, open: f == v.open})
		}
	}
	was, _ := v.files.Selected()
	v.files.SetRows(rows)
	// A file's status is part of its row's key, and an edit can change it.
	if was, ok := was.(fileRow); ok {
		for i, r := range rows {
			if r, ok := r.(fileRow); ok && r.f.Path() == was.f.Path() {
				v.files.Select(i)
				break
			}
		}
	}
}

// setHunkRows lists the opened file's hunks, line by line, under what its
// header says.
func (v *DiffView) setHunkRows() {
	f := v.open
	if f == nil {
		var rows []Row
		if len(v.files.Rows()) > 0 {
			if _, ok := v.files.Selected(); ok {
				rows = []Row{NoteRow{ID: "note:open", Label: v.text(OpenFileText)}}
			}
		}
		v.hunks.SetRows(rows)
		return
	}
	var rows []Row
	note := func(text string) { rows = append(rows, NoteRow{ID: fmt.Sprint("note:", len(rows)), Label: text}) }
	switch f.Status {
	case diff.Renamed:
		note(fmt.Sprintf("Renamed from %s (%d%% similar)", f.OldPath, f.Similarity))
	case diff.Copied:
		note(fmt.Sprintf("Copied from %s (%d%% similar)", f.OldPath, f.Similarity))
	case diff.Added:
		note("New file")
	case diff.Deleted:
		note("Deleted file")
	}
	if f.OldMode != "" && f.NewMode != "" && f.OldMode != f.NewMode {
		note(fmt.Sprintf("Mode %s → %s", f.OldMode, f.NewMode))
	}
	switch {
	case f.Binary:
		note("Binary file: there are no lines to show.")
	case v.openErr != nil:
		note("Couldn't read this file's hunks: " + v.openErr.Error())
	case len(v.openHunks) == 0:
		note("No changes to its lines.")
	}
	numW := 1
	for _, h := range v.openHunks {
		numW = max(numW, len(fmt.Sprint(h.OldStart+h.OldLines)), len(fmt.Sprint(h.NewStart+h.NewLines)))
	}
	for i, h := range v.openHunks {
		rows = append(rows, hunkRow{i: i, h: h})
		for j, l := range h.Lines {
			rows = append(rows, lineRow{key: fmt.Sprintf("line:%d:%d", i, j), hunk: i, line: j, l: l, numW: numW})
		}
	}
	v.hunks.SetRows(rows)
}

// setCheckRows lists the pull request's checks.
func (v *DiffView) setCheckRows() {
	if v.pr == nil || v.pr.Number == 0 {
		v.checks.SetRows(nil)
		v.checks.Empty = "There is no pull request, so there are no checks."
		return
	}
	v.checks.Empty = ""
	var cs []codehost.Check
	raw := v.pr.Checks
	if len(strings.TrimSpace(string(raw))) > 0 {
		if err := json.Unmarshal(raw, &cs); err != nil {
			v.checks.SetRows([]Row{NoteRow{ID: "note:checks", Label: "Couldn't read the checks: " + err.Error()}})
			return
		}
	}
	if len(cs) == 0 {
		v.checks.SetRows([]Row{NoteRow{ID: "note:checks", Label: "This pull request has no checks."}})
		return
	}
	rows := make([]Row, len(cs))
	for i, c := range cs {
		rows[i] = checkRow{c: c, i: i}
	}
	v.checks.SetRows(rows)
}

// filesStatus is the file list's header: how many files, and the lines
// added and removed.
func (v *DiffView) filesStatus(int) string {
	d := v.shownDiff
	if d == nil {
		return ""
	}
	added, removed := 0, 0
	for _, f := range d.Files {
		added += f.Added
		removed += f.Removed
	}
	return styles.muted.Render(fmt.Sprintf("%s · ", plural(len(d.Files), "file"))) +
		styles.working.Render(fmt.Sprintf("+%d", added)) + " " + styles.failure.Render(fmt.Sprintf("−%d", removed))
}

// hunksStatus is the hunk pane's header: the opened file.
func (v *DiffView) hunksStatus(int) string {
	if v.open == nil {
		return ""
	}
	return styles.muted.Render(printable(v.open.Path()))
}

// SourceLabel says which diff shows: "Worktree · pr-#12", or "PR #31 · open
// · review required", with the PR's state and review (FR-022).
func (v *DiffView) SourceLabel() string {
	if v.out != nil {
		return v.outsideLabel()
	}
	if v.showing() == prMode {
		pr := v.pr
		parts := []string{fmt.Sprintf("PR #%d", pr.Number), prState(pr)}
		if r := reviewText(pr.ReviewState); r != "" {
			parts = append(parts, r)
		}
		return strings.Join(parts, " · ")
	}
	if b := v.session.Branch; b != "" {
		return "Worktree · " + b
	}
	return "Worktree"
}

// Ahead reports whether the header flags the worktree ahead of the PR. It
// is worked out against the head the diff was fetched for, so it isn't
// flagged once that head is out of date.
func (v *DiffView) Ahead() bool { return v.ahead && v.showing() == prMode && !v.outdated() }

// header is what sits above the hunks: which diff this is, the ahead flag,
// and why the diff is stale or isn't the PR's.
func (v *DiffView) header(width, _ int) string {
	mode := v.showing()
	label := styles.pageOn.Render(v.SourceLabel())
	n := v.prNumber()
	switch {
	case mode == prMode:
		label += styles.muted.Render(v.text(" · {switch-diff}: worktree"))
	case n > 0:
		label += styles.muted.Render(v.text(" · {switch-diff}: PR #%d", n))
	}
	lines := wrapItem("", label, width)
	if v.out != nil {
		lines = append(lines, v.outsideHeader(width)...)
	}
	add := func(style lipgloss.Style, text string) {
		lines = append(lines, wrapItem("", style.Render(text), width)...)
	}
	now := v.opts.Now()
	switch {
	case mode == prMode && v.prd.loading && v.prd.d != nil:
		add(styles.muted, "Fetching the latest…")
	case mode == prMode && v.outdated():
		add(styles.blocked, v.outdatedText(n))
	case mode == prMode && v.prd.err != nil && v.prd.d != nil:
		add(styles.blocked, v.text("Stale: this diff is from %s ago, and fetching it again failed: %v. {refresh-diff} tries again.",
			age(now.Sub(v.prd.at)), v.prd.err))
	case mode == worktreeMode && n > 0 && !v.chose && v.prd.err != nil:
		add(styles.failure, v.text("Couldn't load PR #%d's diff: %v. This is the worktree diff; {refresh-diff} tries again.", n, v.prd.err))
	case mode == worktreeMode && n == 0 && v.prd.err != nil:
		add(styles.blocked, fmt.Sprintf("Couldn't check for a pull request: %v", v.prd.err))
	}
	if v.Ahead() {
		add(styles.blocked, v.text(AheadText))
	}
	if mode == prMode && v.pr.Error != "" {
		add(styles.blocked, fmt.Sprintf("PR details stale %s: %s", age(now.Sub(v.pr.FetchedAt)), v.pr.Error))
	}
	return strings.Join(append(lines, ""), "\n")
}

// outdatedText says which pull request, or head, the diff shown is of,
// when the store has moved on to another (outdated).
func (v *DiffView) outdatedText(n int) string {
	d := v.prd
	if d.number != n {
		return v.text("Out of date: these files are PR #%d's, and the branch's pull request is now #%d. {refresh-diff} fetches its diff.", d.number, n)
	}
	return v.text("Out of date: these files are from the PR's head %s, and it has new commits since. {refresh-diff} fetches its diff.", shortSHA(d.head))
}

// checksHeader is the header, and what sends a check.
func (v *DiffView) checksHeader(width, height int) string {
	h := v.header(width, height)
	if v.showing() != prMode {
		return h
	}
	return h + strings.Join(wrapItem("", styles.muted.Render(v.text("{send-check} sends the selected failed check to %s.", agentName(v.session))), width), "\n") + "\n"
}

// prState is a pull request's state in words.
func prState(pr *store.PullRequest) string {
	switch {
	case pr.Merged || pr.State == string(codehost.Merged):
		return "merged"
	case pr.State == string(codehost.Open) && pr.Draft:
		return "draft"
	case pr.State == "":
		return "state unknown"
	}
	return strings.ToLower(pr.State)
}

// reviewText is a review decision in words; empty for a repository that
// needs no review.
func reviewText(s string) string {
	switch codehost.ReviewDecision(s) {
	case codehost.ReviewRequired:
		return "review required"
	case codehost.Approved:
		return "approved"
	case codehost.ChangesRequested:
		return "changes requested"
	case codehost.NoReview:
		return ""
	}
	return strings.ToLower(strings.ReplaceAll(s, "_", " "))
}

// fileRow is one file of the list: its status letter, its path, cut from
// the left so the name shows, and its lines added and removed.
type fileRow struct {
	f    *diff.File
	open bool
}

func (r fileRow) Key() string { return fmt.Sprintf("file:%s:%s", r.f.Status, r.f.Path()) }

func (r fileRow) Text() string { return r.f.OldPath + " " + r.f.NewPath }

// statusLetter is git's letter for a file's status.
func statusLetter(f *diff.File) (string, lipgloss.Style) {
	switch f.Status {
	case diff.Added:
		return "A", styles.working
	case diff.Deleted:
		return "D", styles.failure
	case diff.Renamed:
		return "R", styles.review
	case diff.Copied:
		return "C", styles.review
	case diff.ModeChanged:
		return "T", styles.muted
	}
	return "M", styles.blocked
}

func (r fileRow) Render(width int, selected bool) string {
	letter, style := statusLetter(r.f)
	counts := fmt.Sprintf("+%d −%d", r.f.Added, r.f.Removed)
	if r.f.Binary {
		counts = "binary"
	}
	path := printable(r.f.Path())
	room := width - 2 - lipgloss.Width(counts) - 1
	if room < 8 {
		// Too narrow for the counts: the path takes it all.
		counts, room = "", width-2
	}
	if w := lipgloss.Width(path); w > room && room > 0 {
		path = ansi.TruncateLeft(path, w-room+1, "…")
	}
	gap := max(width-2-lipgloss.Width(path)-lipgloss.Width(counts), 0)
	if !selected {
		letter = style.Render(letter)
		counts = styles.muted.Render(counts)
		if r.open {
			path = styles.hintKey.Render(path)
		}
	}
	return letter + " " + path + strings.Repeat(" ", gap) + counts
}

// hunkRow is a hunk's header line.
type hunkRow struct {
	i int
	h diff.Hunk
}

func (r hunkRow) Key() string { return fmt.Sprint("hunk:", r.i) }

func (r hunkRow) Text() string {
	text := fmt.Sprintf("@@ -%d,%d +%d,%d @@", r.h.OldStart, r.h.OldLines, r.h.NewStart, r.h.NewLines)
	if r.h.Section != "" {
		text += " " + r.h.Section
	}
	return printable(text)
}

func (r hunkRow) Render(width int, selected bool) string {
	text := ansi.Truncate(r.Text(), width, "…")
	if selected {
		return text
	}
	return styles.review.Render(text)
}

// lineRow is one line of a hunk, with its numbers in the old and new file.
type lineRow struct {
	key string
	// hunk and line are its places among the file's hunks and the hunk's
	// lines.
	hunk, line int
	l          diff.Line
	numW       int
}

func (r lineRow) Key() string  { return r.key }
func (r lineRow) Text() string { return printable(r.l.Text) }

func (r lineRow) Render(width int, selected bool) string {
	num := func(n int) string {
		if n == 0 {
			return strings.Repeat(" ", r.numW)
		}
		return fmt.Sprintf("%*d", r.numW, n)
	}
	marker, style := " ", lipgloss.NewStyle()
	switch r.l.Kind {
	case diff.AddedLine:
		marker, style = "+", styles.working
	case diff.Removed:
		marker, style = "-", styles.failure
	case diff.NoNewline:
		marker, style = "\\", styles.muted
	}
	gutter := num(r.l.OldLine) + " " + num(r.l.NewLine) + " "
	text := ansi.Truncate(marker+r.Text(), max(width-lipgloss.Width(gutter), 0), "…")
	if selected {
		return gutter + text
	}
	return styles.muted.Render(gutter) + style.Render(text)
}

// checkRow is one check of the pull request: its result, name and
// workflow.
type checkRow struct {
	c codehost.Check
	i int
}

func (r checkRow) Key() string { return fmt.Sprintf("check:%s/%s", r.c.Workflow, r.c.Name) }

func (r checkRow) Text() string {
	return fmt.Sprintf("%s %s %s", r.c.Name, r.c.Workflow, r.c.Result())
}

// checkGlyph is a check result's mark and colour.
func checkGlyph(res codehost.Result) (string, lipgloss.Style) {
	switch res {
	case codehost.Passed:
		return "✓", styles.working
	case codehost.Failed:
		return "✗", styles.failure
	case codehost.Skipped:
		return "–", styles.muted
	}
	return "●", styles.blocked
}

func (r checkRow) Render(width int, selected bool) string {
	res := r.c.Result()
	glyph, style := checkGlyph(res)
	left := printable(r.c.Name)
	if r.c.Workflow != "" {
		left += " · " + printable(r.c.Workflow)
	}
	right := res.String()
	room := width - 2 - lipgloss.Width(right) - colGap
	if room < 8 {
		right, room = "", width-2
	}
	left = ansi.Truncate(left, max(room, 0), "…")
	gap := max(width-2-lipgloss.Width(left)-lipgloss.Width(right), 0)
	if !selected {
		glyph, right = style.Render(glyph), style.Render(right)
	}
	return glyph + " " + left + strings.Repeat(" ", gap) + right
}

// printable makes text from a diff safe to draw: tabs become spaces, a
// line's trailing carriage return goes, and other control characters show
// as �, so nothing in a file can move the cursor or change colours.
func printable(s string) string {
	s = strings.TrimSuffix(s, "\r")
	clean := true
	for _, r := range s {
		if r == '\t' || unicode.IsControl(r) {
			clean = false
			break
		}
	}
	if clean {
		return s
	}
	var b strings.Builder
	for _, r := range s {
		switch {
		case r == '\t':
			b.WriteString("    ")
		case unicode.IsControl(r):
			b.WriteRune('�')
		default:
			b.WriteRune(r)
		}
	}
	return b.String()
}

// shortSHA is a commit's first seven characters, as git shows it.
func shortSHA(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
