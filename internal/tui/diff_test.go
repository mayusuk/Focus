package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/codehost"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// diffText joins a diff's lines, each ended by a newline.
func diffText(lines ...string) string { return strings.Join(lines, "\n") + "\n" }

// The diffs the tests show. The worktree's has three files: one modified
// with additions and deletions in two hunks, one added and one deleted.
// The PR's has the modified file, a rename with a change and a binary file.
var (
	modifiedFile = diffText(
		"diff --git a/internal/store/store.go b/internal/store/store.go",
		"index 1111111..2222222 100644",
		"--- a/internal/store/store.go",
		"+++ b/internal/store/store.go",
		"@@ -10,6 +10,7 @@ func Open(path string) (*Store, error) {",
		" \tdb, err := sql.Open(\"sqlite\", path)",
		" \tif err != nil {",
		"-\t\treturn nil, err",
		"+\t\treturn nil, fmt.Errorf(\"store: open %s: %w\", path, err)",
		" \t}",
		"+\tdb.SetMaxOpenConns(1)",
		" \treturn &Store{db: db}, nil",
		" }",
		"@@ -40,6 +41,4 @@ func (s *Store) Close() error {",
		" \treturn s.db.Close()",
		" }",
		"-",
		"-// unused is left over.",
		"-func unused() {}",
		"+// The end of the store.",
		" // EOF",
	)
	addedFile = diffText(
		"diff --git a/internal/store/changes.go b/internal/store/changes.go",
		"new file mode 100644",
		"index 0000000..3333333",
		"--- /dev/null",
		"+++ b/internal/store/changes.go",
		"@@ -0,0 +1,3 @@",
		"+package store",
		"+",
		"+// Changes counts the writes.",
	)
	deletedFile = diffText(
		"diff --git a/old.txt b/old.txt",
		"deleted file mode 100644",
		"index 4444444..0000000",
		"--- a/old.txt",
		"+++ /dev/null",
		"@@ -1,2 +0,0 @@",
		"-first",
		"-second",
	)
	renamedFile = diffText(
		"diff --git a/docs/a.md b/docs/b.md",
		"similarity index 90%",
		"rename from docs/a.md",
		"rename to docs/b.md",
		"index 5555555..6666666 100644",
		"--- a/docs/a.md",
		"+++ b/docs/b.md",
		"@@ -1,3 +1,3 @@",
		" # Title",
		"-Old line",
		"+New line",
		" End",
	)
	binaryFile = diffText(
		"diff --git a/logo.png b/logo.png",
		"index 7777777..8888888 100644",
		"Binary files a/logo.png and b/logo.png differ",
	)
	worktreeRaw = modifiedFile + addedFile + deletedFile
	prRaw       = modifiedFile + renamedFile + binaryFile
)

// fakeSource is a worktree: its diff, and whether it is ahead of the PR.
// With gate set, Diff waits for it to close.
type fakeSource struct {
	mu       sync.Mutex
	raw      string
	err      error
	ahead    bool
	gate     chan struct{}
	diffs    int
	aheadOf  []string
	worktree workspace.Worktree
	// aheadGate, when set, holds Ahead until it is closed.
	aheadGate chan struct{}
	aheadErr  error
}

func (f *fakeSource) Diff(w workspace.Worktree) (*diff.UnifiedDiff, error) {
	f.mu.Lock()
	gate := f.gate
	f.diffs++
	f.worktree = w
	raw, err := f.raw, f.err
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	if err != nil {
		return nil, err
	}
	return diff.Parse([]byte(raw))
}

func (f *fakeSource) Heads(workspace.Worktree) (string, string, error) { return "", "", nil }

func (f *fakeSource) Ahead(_ workspace.Worktree, prHead string) (bool, error) {
	f.mu.Lock()
	gate := f.aheadGate
	f.mu.Unlock()
	if gate != nil {
		<-gate
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	f.aheadOf = append(f.aheadOf, prHead)
	return f.ahead, f.aheadErr
}

// OutsidePlace has every folder in a worktree of its own.
func (f *fakeSource) OutsidePlace(dir string) (workspace.Place, error) {
	return workspace.Place{Worktree: dir, Checkout: "/src/api", Branch: "wip"}, nil
}

func (f *fakeSource) OutsideDiff(p workspace.Place, base string) (*diff.UnifiedDiff, workspace.Compared, error) {
	d, err := f.Diff(workspace.Worktree{Path: p.Worktree, Branch: p.Branch, Repo: workspace.Repo{Path: p.Checkout, Base: base}})
	return d, workspace.Compared{With: "origin/" + base, Fetched: true, Base: base}, err
}

func (f *fakeSource) set(fn func(f *fakeSource)) {
	f.mu.Lock()
	defer f.mu.Unlock()
	fn(f)
}

func (f *fakeSource) calls() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.diffs
}

// fakeCodeHost gives a PR's diff, or an error.
type fakeCodeHost struct {
	mu  sync.Mutex
	raw string
	err error
	got []codehost.PullRequest
}

func (h *fakeCodeHost) PRForBranch(context.Context, config.GitHubRepo, string) (*codehost.PullRequest, error) {
	return nil, errors.New("the Diff view reads the PR from the store")
}

func (h *fakeCodeHost) PRDiff(_ context.Context, pr codehost.PullRequest) (*diff.UnifiedDiff, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.got = append(h.got, pr)
	if h.err != nil {
		return nil, h.err
	}
	return diff.Parse([]byte(h.raw))
}

func (h *fakeCodeHost) FailedCheckLog(context.Context, codehost.PullRequest, string) (string, error) {
	return "", nil
}

func (h *fakeCodeHost) setErr(err error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.err = err
}

func (h *fakeCodeHost) asked() []codehost.PullRequest {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]codehost.PullRequest(nil), h.got...)
}

// diffFixture is the Project and Diff views over a store with one session,
// and the fakes behind them.
type diffFixture struct {
	t       *testing.T
	st      *store.Store
	src     *fakeSource
	host    *fakeCodeHost
	p       *program
	pv      *ProjectView
	dv      *DiffView
	mu      sync.Mutex
	refresh []string
	sent    []string
}

func (f *diffFixture) refreshes() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.refresh...)
}

func (f *diffFixture) sends() []string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string(nil), f.sent...)
}

// reviewPR is the session's pull request: open, waiting for a review, with
// a passing and a failing check.
func reviewPR() *store.PullRequest {
	return &store.PullRequest{Number: 31, State: "OPEN", HeadSHA: "c0ffee", ReviewState: "REVIEW_REQUIRED",
		URL: "https://github.com/acme/api/pull/31", FetchedAt: tNow.Add(-time.Minute),
		Checks: []byte(`[{"name":"lint","workflow":"ci","state":"COMPLETED","conclusion":"SUCCESS"},` +
			`{"name":"test","workflow":"ci","state":"COMPLETED","conclusion":"FAILURE"},` +
			`{"name":"deploy","state":"IN_PROGRESS"}]`)}
}

// newDiffFixture stores session s18 of project api, on #18, Ready for
// review, with pr as its branch's pull request when it isn't nil.
func newDiffFixture(t *testing.T, pr *store.PullRequest) *diffFixture {
	t.Helper()
	f := &diffFixture{t: t, st: newStore(t), src: &fakeSource{raw: worktreeRaw}, host: &fakeCodeHost{raw: prRaw}}
	s := store.Session{ID: "s18", Project: "api", Repo: "acme/api", RepoPath: "/src/api", TicketNumber: 18,
		TicketTitle: "Show the PR's checks", Agent: "claude", Model: "opus", Branch: "pr-#18", BaseBranch: "main",
		WorktreePath: "/worktrees/api/api/pr-#18", Origin: store.OriginFocus,
		State: core.StateName(rules.ReadyForReview), StateSince: tNow.Add(-20 * time.Minute)}
	if _, err := f.st.InsertSession(ctx, s); err != nil {
		t.Fatal(err)
	}
	if pr != nil {
		row := *pr
		row.Repo, row.Branch = s.Repo, s.Branch
		if err := f.st.UpsertPR(ctx, row); err != nil {
			t.Fatal(err)
		}
	}
	if err := f.st.ReplaceTickets(ctx, "api", nil, tNow.Add(-time.Minute)); err != nil {
		t.Fatal(err)
	}
	return f
}

// options are the Diff view's options over the fixture's fakes.
func (f *diffFixture) options() DiffOptions {
	return DiffOptions{
		Workspaces: f.src,
		CodeHost:   f.host,
		RefreshPR: func(_ context.Context, repo, branch string) error {
			f.mu.Lock()
			defer f.mu.Unlock()
			f.refresh = append(f.refresh, repo+" "+branch)
			return nil
		},
		SendFailedCheck: func(ctx context.Context, id, check string) (store.Session, error) {
			f.mu.Lock()
			f.sent = append(f.sent, id+" "+check)
			f.mu.Unlock()
			return f.st.UpdateSession(ctx, id, func(s *store.Session) error {
				s.State, s.Reason = core.StateName(rules.Working), ""
				return nil
			})
		},
		Now: func() time.Time { return tNow },
	}
}

// start runs the Project view on api, with the Diff view behind it.
func (f *diffFixture) start(opts DiffOptions, size ...int) {
	f.t.Helper()
	f.pv = NewProjectView(ProjectOptions{Now: func() time.Time { return tNow }})
	f.pv.ShowProject("api")
	f.dv = NewDiffView(opts)
	f.p = start(f.t, Options{Store: f.st, Views: []View{f.pv, f.dv}}, size...)
	f.p.waitFor(5*time.Second, "the Project view to load", func(m *Model) bool {
		_, ok := f.pv.SelectedSession()
		return ok
	})
}

// open presses D on the session and waits for the files shown to be n.
func (f *diffFixture) open(n int) {
	f.t.Helper()
	f.p.keys("D")
	f.waitFiles(n)
}

// waitFiles waits for the file list to hold n files.
func (f *diffFixture) waitFiles(n int) {
	f.t.Helper()
	f.p.waitFor(5*time.Second, fmt.Sprintf("the Diff view to list %d files", n), func(m *Model) bool {
		return m.Current().ID() == Diff && len(fileNames(f.dv)) == n
	})
}

// waitIdle waits for both loads to finish.
func (f *diffFixture) waitIdle() {
	f.t.Helper()
	f.p.waitFor(5*time.Second, "the diffs to load", func(m *Model) bool {
		return !f.dv.wt.loading && !f.dv.prd.loading
	})
}

// fileNames are the paths the file list shows.
func fileNames(v *DiffView) []string {
	var out []string
	for _, r := range v.files.Rows() {
		if fr, ok := r.(fileRow); ok {
			out = append(out, fr.f.Path())
		}
	}
	return out
}

// TestDiffWorktree: before a PR exists, D opens the worktree diff, labelled
// Worktree, with its three files (US4.1). Enter opens a file's hunks, ]
// and [ move by hunk and j by line; Tab goes between the files and the
// hunks only; R reads the diff again; q returns to the Project view on the
// same session.
func TestDiffWorktree(t *testing.T) {
	f := newDiffFixture(t, nil)
	f.start(f.options())
	f.open(3)
	f.waitIdle()

	var label string
	f.p.look(func(m *Model) { label = f.dv.SourceLabel() })
	if label != "Worktree · pr-#18" {
		t.Errorf("label %q, want Worktree · pr-#18", label)
	}
	f.p.look(func(m *Model) {
		if got := strings.Join(fileNames(f.dv), " "); got != "internal/store/store.go internal/store/changes.go old.txt" {
			t.Errorf("files %q", got)
		}
	})
	if w := f.src.worktree; w.Path != "/worktrees/api/api/pr-#18" || w.Branch != "pr-#18" || w.Repo.Base != "main" || w.Repo.Path != "/src/api" {
		t.Errorf("diffed worktree %+v", w)
	}
	if got := f.refreshes(); len(got) != 1 || got[0] != "acme/api pr-#18" {
		t.Errorf("refreshes %q, want one fetch of acme/api pr-#18 on open", got)
	}
	if screen := f.p.screen(); !strings.Contains(screen, byDefault(Diff, OpenFileText)) || !strings.Contains(screen, "3 files · +6 −6") {
		t.Errorf("screen before a file is opened:\n%s", screen)
	}

	// Enter opens the first file and moves to its hunks.
	f.p.keys("enter")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[hunksPane] || f.dv.open == nil || f.dv.open.Path() != "internal/store/store.go" {
			t.Errorf("after Enter: focus on the hunks %v, open %v", m.FocusedPane() == f.dv.panes[hunksPane], f.dv.open)
		}
		if r, _ := f.dv.hunks.Selected(); r == nil || r.Key() != "hunk:0" {
			t.Errorf("selected %v, want the first hunk", r)
		}
	})
	f.p.keys("j", "j")
	f.p.look(func(m *Model) {
		if r, _ := f.dv.hunks.Selected(); r == nil || r.Key() != "line:0:1" {
			t.Errorf("after j j, selected %v, want the hunk's second line", r)
		}
	})
	f.p.keys("]")
	f.p.look(func(m *Model) {
		if r, _ := f.dv.hunks.Selected(); r == nil || r.Key() != "hunk:1" {
			t.Errorf("after ], selected %v, want the second hunk", r)
		}
	})
	f.p.keys("]")
	if msg := f.p.statusLine(); !strings.Contains(msg, "last hunk") {
		t.Errorf("] on the last hunk said %q", msg)
	}
	f.p.keys("[")
	f.p.look(func(m *Model) {
		if r, _ := f.dv.hunks.Selected(); r == nil || r.Key() != "hunk:0" {
			t.Errorf("after [, selected %v, want the first hunk", r)
		}
	})

	// Without a PR, Tab goes between the files and the hunks.
	f.p.keys("tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[filesPane] {
			t.Error("Tab from the hunks didn't go to the files")
		}
	})
	f.p.keys("tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[hunksPane] || f.dv.panes[hunksPane].page != hunksPage {
			t.Error("Tab from the files didn't go to the hunks")
		}
	})
	f.p.keys("w")
	if msg := f.p.statusLine(); !strings.Contains(msg, "no pull request") {
		t.Errorf("w without a PR said %q", msg)
	}

	// R reads the worktree again, and keeps the file open.
	f.p.keys("R")
	f.p.waitFor(5*time.Second, "the reload", func(m *Model) bool { return f.src.calls() == 2 && !f.dv.wt.loading })
	f.p.look(func(m *Model) {
		if f.dv.open == nil || f.dv.open.Path() != "internal/store/store.go" {
			t.Errorf("after R, open %v, want store.go still", f.dv.open)
		}
	})
	if got := f.refreshes(); len(got) != 2 {
		t.Errorf("%d PR fetches after R, want 2", len(got))
	}

	f.p.keys("q")
	f.p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("q went to %s, want the Project view", m.Current().ID())
		}
		if s, ok := f.pv.SelectedSession(); !ok || s.ID != "s18" {
			t.Errorf("selected %v, want the same session", s.ID)
		}
	})
	// Esc goes back too.
	f.open(3)
	f.p.keys("esc")
	f.p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("Esc went to %s, want the Project view", m.Current().ID())
		}
	})
}

// TestDiffOnlySessions: D on a backlog ticket says to select a session.
func TestDiffOnlySessions(t *testing.T) {
	f := newDiffFixture(t, nil)
	if err := f.st.ReplaceTickets(ctx, "api", []store.Ticket{{Repo: "acme/api", Number: 3, Title: "Show the board"}}, tNow); err != nil {
		t.Fatal(err)
	}
	f.start(f.options())
	f.p.waitFor(5*time.Second, "the backlog", func(m *Model) bool { return len(rowKeys(f.pv)) == 2 })
	f.p.keys("j", "D")
	if msg := f.p.statusLine(); !strings.Contains(msg, "Select a session") {
		t.Errorf("D on a ticket said %q", msg)
	}
	f.p.look(func(m *Model) {
		if m.Current().ID() != Project {
			t.Errorf("D on a ticket opened %s", m.Current().ID())
		}
	})
}

// TestDiffPR: once a PR exists, D opens its diff, labelled with its number,
// state and review, and a checks page that Tab reaches (US4.2, FR-022); w
// switches to the worktree diff and back.
func TestDiffPR(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	f.start(f.options())
	f.open(3)
	f.waitIdle()

	f.p.look(func(m *Model) {
		if l := f.dv.SourceLabel(); l != "PR #31 · open · review required" {
			t.Errorf("label %q", l)
		}
		if got := strings.Join(fileNames(f.dv), " "); got != "internal/store/store.go docs/b.md logo.png" {
			t.Errorf("files %q, want the PR's", got)
		}
	})
	if got := f.host.asked(); len(got) != 1 || got[0].Number != 31 || got[0].Repo.String() != "acme/api" || got[0].HeadBranch != "pr-#18" {
		t.Errorf("PR diffs asked %+v", got)
	}

	f.p.keys("tab", "tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[hunksPane] || f.dv.panes[hunksPane].page != checkPage {
			t.Error("Tab Tab didn't reach the checks")
		}
		var keys []string
		for _, r := range f.dv.checks.Rows() {
			keys = append(keys, r.Key())
		}
		if strings.Join(keys, " ") != "check:ci/lint check:ci/test check:/deploy" {
			t.Errorf("checks %q", keys)
		}
	})
	screen := f.p.screen()
	for _, want := range []string{"✓ lint · ci", "✗ test · ci", "● deploy", "failed", "pending"} {
		if !strings.Contains(screen, want) {
			t.Errorf("the checks page lacks %q:\n%s", want, screen)
		}
	}
	f.p.keys("tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[filesPane] {
			t.Error("Tab from the checks didn't go to the files")
		}
	})

	f.p.keys("w")
	f.waitFiles(3)
	f.p.look(func(m *Model) {
		if l := f.dv.SourceLabel(); l != "Worktree · pr-#18" {
			t.Errorf("after w, label %q", l)
		}
		if got := strings.Join(fileNames(f.dv), " "); got != "internal/store/store.go internal/store/changes.go old.txt" {
			t.Errorf("after w, files %q, want the worktree's", got)
		}
	})
	// The worktree diff has no checks page.
	f.p.keys("tab", "tab", "tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[hunksPane] || f.dv.panes[hunksPane].page != hunksPage {
			t.Error("Tab ×3 on the worktree diff didn't come back to the hunks")
		}
	})
	if screen := f.p.screen(); !strings.Contains(screen, "w: PR #31") {
		t.Errorf("the worktree diff doesn't name w for the PR:\n%s", screen)
	}
	f.p.keys("w")
	f.p.look(func(m *Model) {
		if l := f.dv.SourceLabel(); !strings.HasPrefix(l, "PR #31") {
			t.Errorf("after w w, label %q", l)
		}
	})
}

// TestDiffAhead: a worktree with work the PR doesn't have is flagged in the
// PR's header, which names w (US4.8); Ahead is asked about the PR's head.
func TestDiffAhead(t *testing.T) {
	for _, ahead := range []bool{true, false} {
		t.Run(fmt.Sprint("ahead=", ahead), func(t *testing.T) {
			f := newDiffFixture(t, reviewPR())
			f.src.ahead = ahead
			f.start(f.options())
			f.open(3)
			f.waitIdle()
			if got := f.src.aheadOf; len(got) != 1 || got[0] != "c0ffee" {
				t.Errorf("Ahead asked of %q, want the PR's head", got)
			}
			if screen := f.p.screen(); strings.Contains(screen, "Worktree is ahead of the PR") != ahead {
				t.Errorf("ahead %v, screen:\n%s", ahead, screen)
			}
			// The flag is the PR diff's; the worktree diff doesn't show it.
			f.p.keys("w")
			if screen := f.p.screen(); strings.Contains(screen, "Worktree is ahead of the PR") {
				t.Errorf("the worktree diff shows the flag:\n%s", screen)
			}
		})
	}
}

// TestDiffStalePR: a PR diff that fails to fetch shows the one fetched
// before, marked stale with the error; with nothing cached, the worktree
// diff shows, saying why.
func TestDiffStalePR(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	f.start(f.options())
	f.open(3)
	f.waitIdle()
	f.p.keys("q")

	f.host.setErr(errors.New("gh: HTTP 502 Bad Gateway"))
	f.p.keys("D")
	f.p.waitFor(5*time.Second, "the fetch to fail", func(m *Model) bool {
		return m.Current().ID() == Diff && f.dv.prd.err != nil
	})
	f.p.look(func(m *Model) {
		if l := f.dv.SourceLabel(); !strings.HasPrefix(l, "PR #31") {
			t.Errorf("label %q, want the cached PR diff", l)
		}
		if got := strings.Join(fileNames(f.dv), " "); got != "internal/store/store.go docs/b.md logo.png" {
			t.Errorf("files %q, want the cached PR's", got)
		}
	})
	screen := f.p.screen()
	if !strings.Contains(screen, "Stale:") || !strings.Contains(screen, "502") {
		t.Errorf("the stale diff isn't marked:\n%s", screen)
	}

	// A new Focus has nothing cached: the worktree diff shows, and w says
	// why it can't switch.
	g := newDiffFixture(t, reviewPR())
	g.host.err = errors.New("gh: HTTP 502 Bad Gateway")
	g.start(g.options())
	g.open(3)
	g.waitIdle()
	g.p.look(func(m *Model) {
		if l := g.dv.SourceLabel(); l != "Worktree · pr-#18" {
			t.Errorf("label %q, want the worktree diff", l)
		}
	})
	if screen := g.p.screen(); !strings.Contains(screen, "Couldn't load PR #31's diff") {
		t.Errorf("the fallback doesn't say why:\n%s", screen)
	}
	g.p.keys("w")
	if msg := g.p.statusLine(); !strings.Contains(msg, "didn't load") {
		t.Errorf("w to a PR diff that didn't load said %q", msg)
	}
}

// TestDiffOutdatedPR: when the store gets another pull request for the
// branch, or a new head for the same one, the diff fetched before is marked
// out of date, with no ahead flag, until R fetches it again.
func TestDiffOutdatedPR(t *testing.T) {
	for _, tc := range []struct {
		name   string
		number int
		head   string
		says   string
	}{
		{"new PR", 40, "beef", "these files are PR #31's, and the branch's pull request is now #40"},
		{"new head", 31, "deadbeef", "these files are from the PR's head c0ffee, and it has new commits since"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newDiffFixture(t, reviewPR())
			f.src.ahead = true
			f.start(f.options())
			f.open(3)
			f.waitIdle()
			if screen := f.p.screen(); strings.Contains(screen, "Out of date") || !strings.Contains(screen, byDefault(Diff, AheadText)) {
				t.Fatalf("a fresh diff is marked out of date, or not ahead:\n%s", screen)
			}
			pr := reviewPR()
			pr.Repo, pr.Branch, pr.Number, pr.HeadSHA = "acme/api", "pr-#18", tc.number, tc.head
			if err := f.st.UpsertPR(ctx, *pr); err != nil {
				t.Fatal(err)
			}
			f.p.waitFor(5*time.Second, "the out-of-date mark", func(m *Model) bool {
				return strings.Contains(stripANSI(f.dv.header(200, 0)), tc.says)
			})
			f.p.look(func(m *Model) {
				if f.dv.Ahead() {
					t.Error("the ahead flag, worked out for the old head, still shows")
				}
			})
			f.p.keys("R")
			f.p.waitFor(5*time.Second, "the diff fetched again", func(m *Model) bool {
				return !f.dv.prd.loading && f.dv.prd.d != nil && !strings.Contains(stripANSI(f.dv.header(200, 0)), "Out of date")
			})
			f.p.look(func(m *Model) {
				if f.dv.prd.number != tc.number || f.dv.prd.head != tc.head {
					t.Errorf("fetched for #%d at %q, want #%d at %q", f.dv.prd.number, f.dv.prd.head, tc.number, tc.head)
				}
			})
		})
	}
}

// TestDiffPRGoesAway: a PR chosen with w that leaves the store gives way to
// the worktree diff.
func TestDiffPRGoesAway(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	f.start(f.options())
	f.open(3)
	f.waitIdle()
	f.p.keys("w", "w")
	f.p.look(func(m *Model) {
		if !f.dv.chose || f.dv.showing() != prMode {
			t.Fatal("w w didn't choose the PR diff")
		}
	})
	if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/api", Branch: "pr-#18", FetchedAt: tNow}); err != nil {
		t.Fatal(err)
	}
	f.p.waitFor(5*time.Second, "the worktree diff", func(m *Model) bool {
		return f.dv.SourceLabel() == "Worktree · pr-#18"
	})
	f.p.screen()
}

// TestDiffStalePRDetails: a failed poll of the PR marks its details stale.
func TestDiffStalePRDetails(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	if err := f.st.RecordPRError(ctx, "acme/api", "pr-#18", "gh: no network", tNow); err != nil {
		t.Fatal(err)
	}
	f.start(f.options())
	f.open(3)
	f.waitIdle()
	if screen := f.p.screen(); !strings.Contains(screen, "PR details stale 1m: gh: no network") {
		t.Errorf("stale PR details aren't marked:\n%s", screen)
	}
}

// TestDiffLargeIsLazy: a diff of 2,000 files lists them all without parsing
// a single file's hunks; opening one parses that one.
func TestDiffLargeIsLazy(t *testing.T) {
	var raw strings.Builder
	for i := range 2000 {
		fmt.Fprintf(&raw, "diff --git a/f%04d.go b/f%04d.go\nindex 1..2 100644\n--- a/f%04d.go\n+++ b/f%04d.go\n@@ -1 +1 @@\n-old\n+new\n", i, i, i, i)
	}
	f := newDiffFixture(t, nil)
	f.src.raw = raw.String()
	f.start(f.options())
	var mu sync.Mutex
	var parsed []string
	f.p.look(func(m *Model) {
		f.dv.hunksOf = func(file *diff.File) ([]diff.Hunk, error) {
			mu.Lock()
			parsed = append(parsed, file.Path())
			mu.Unlock()
			return file.Hunks()
		}
	})
	f.open(2000)
	f.waitIdle()
	f.p.screen()
	mu.Lock()
	if len(parsed) != 0 {
		t.Errorf("listing the files parsed the hunks of %q", parsed)
	}
	mu.Unlock()
	f.p.keys("G", "enter")
	f.p.look(func(m *Model) {
		mu.Lock()
		defer mu.Unlock()
		if len(parsed) != 1 || parsed[0] != "f1999.go" {
			t.Errorf("opening the last file parsed %q", parsed)
		}
	})
}

// TestDiffLoadingKeepsKeys: while the worktree diff loads, the view says
// Loading… and keys still work.
func TestDiffLoadingKeepsKeys(t *testing.T) {
	f := newDiffFixture(t, nil)
	gate := make(chan struct{})
	f.src.gate = gate
	f.start(f.options())
	f.p.keys("D")
	f.p.waitFor(5*time.Second, "the Diff view", func(m *Model) bool { return m.Current().ID() == Diff })
	if screen := f.p.screen(); !strings.Contains(screen, "Loading…") {
		t.Errorf("no Loading… while the diff loads:\n%s", screen)
	}
	f.p.keys("tab")
	f.p.look(func(m *Model) {
		if m.FocusedPane() != f.dv.panes[hunksPane] {
			t.Error("Tab did nothing while the diff loaded")
		}
	})
	close(gate)
	f.waitFiles(3)
}

// TestDiffWorktreeError: a worktree diff that fails says so in the file
// list, and R tries again.
func TestDiffWorktreeError(t *testing.T) {
	f := newDiffFixture(t, nil)
	f.src.err = errors.New("git: not a work tree")
	f.start(f.options())
	f.p.keys("D")
	f.p.waitFor(5*time.Second, "the error", func(m *Model) bool { return f.dv.wt.err != nil })
	if screen := f.p.screen(); !strings.Contains(screen, "Couldn't read the worktree") || !strings.Contains(screen, "not a work tree") {
		t.Errorf("the error doesn't show:\n%s", screen)
	}
	f.src.set(func(s *fakeSource) { s.err = nil })
	f.p.keys("R")
	f.waitFiles(3)
}

// TestDiffSendCheck: S on a failed check sends it to the agent with
// SendFailedCheck, then returns to the Project view, where the session
// shows Working (FR-042, US4.7). S on a check that passed, or one still
// running, is refused and sends nothing.
func TestDiffSendCheck(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	f.start(f.options())
	f.open(3)
	f.waitIdle()

	f.p.keys("S")
	if msg := f.p.statusLine(); !strings.Contains(msg, "checks page") {
		t.Errorf("S on the files said %q", msg)
	}
	f.p.keys("tab", "tab", "S")
	if msg := f.p.statusLine(); !strings.Contains(msg, "lint passed; only a failed check") {
		t.Errorf("S on a passing check said %q", msg)
	}
	f.p.keys("j", "j", "S")
	if msg := f.p.statusLine(); !strings.Contains(msg, "deploy is still running") {
		t.Errorf("S on a running check said %q", msg)
	}
	if got := f.sends(); len(got) != 0 {
		t.Fatalf("refused checks were sent: %q", got)
	}

	f.p.keys("k", "S")
	f.p.waitFor(5*time.Second, "the Project view", func(m *Model) bool { return m.Current().ID() == Project })
	if got := f.sends(); len(got) != 1 || got[0] != "s18 test" {
		t.Errorf("sent %q, want s18's check test", got)
	}
	f.p.waitFor(5*time.Second, "the session to show Working", func(m *Model) bool {
		s, ok := f.pv.SelectedSession()
		return ok && s.State == core.StateName(rules.Working)
	})
	if msg := f.p.statusLine(); !strings.Contains(msg, "Sent check test") {
		t.Errorf("after the send the status line says %q", msg)
	}
}

// TestDiffNamesCodex: a Codex session's checks header, and the messages of
// sending a check, name Codex by its label.
func TestDiffNamesCodex(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	if _, err := f.st.UpdateSession(ctx, "s18", func(s *store.Session) error {
		s.Agent, s.Model = "codex", "gpt-5.5"
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.start(f.options())
	f.open(3)
	f.waitIdle()
	f.p.keys("tab", "tab")
	if s := f.p.screen(); !showsUnwrapped(s, "S sends the selected failed check to Codex.") {
		t.Errorf("the checks header doesn't name Codex:\n%s", s)
	}
	f.p.keys("S")
	f.p.look(func(m *Model) {
		if msg, _ := m.Message(); msg != "Check lint passed; only a failed check can be sent to Codex" {
			t.Errorf("S on a passing check said %q", msg)
		}
	})
	f.p.keys("j", "S")
	f.p.waitFor(5*time.Second, "the check sent to Codex", func(m *Model) bool {
		msg, _ := m.Message()
		return msg == "Sent check test to Codex; the session is Working again"
	})
}

// TestDiffSendCheckFails: a send that fails says why, and stays.
func TestDiffSendCheckFails(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	opts := f.options()
	opts.SendFailedCheck = func(context.Context, string, string) (store.Session, error) {
		return store.Session{}, core.ErrNotRunning
	}
	f.start(opts)
	f.open(3)
	f.waitIdle()
	f.p.keys("tab", "tab", "j", "S")
	f.p.waitFor(5*time.Second, "the failure", func(m *Model) bool {
		text, failure := m.Message()
		return failure && strings.Contains(text, "Couldn't send check test")
	})
	f.p.look(func(m *Model) {
		if m.Current().ID() != Diff {
			t.Errorf("a failed send went to %s", m.Current().ID())
		}
	})
}

// TestDiffSendCheckLogNotReady: when the check's log isn't ready yet, S
// says so in a short line that fits a 120-column status line whole, with
// the advice to try again, rather than the error's long chain.
func TestDiffSendCheckLogNotReady(t *testing.T) {
	f := newDiffFixture(t, reviewPR())
	opts := f.options()
	opts.SendFailedCheck = func(context.Context, string, string) (store.Session, error) {
		return store.Session{}, fmt.Errorf(`read the log of check "test": read the log of check "test" on acme/api#31: %w: `+
			"run 123 is still in progress; try again then, or open the check's page: https://github.com/acme/api/actions/runs/123",
			codehost.ErrLogNotReady)
	}
	f.start(opts, 120, 30)
	f.open(3)
	f.waitIdle()
	f.p.keys("tab", "tab", "j", "S")
	want := "Check test's log isn't ready until its workflow run finishes; S again then"
	f.p.waitFor(5*time.Second, "the short message", func(m *Model) bool {
		text, failure := m.Message()
		return failure && text == want
	})
	if line := f.p.statusLine(); !strings.Contains(line, want) {
		t.Errorf("status line %q cuts the message short", line)
	}
}

// TestDiffGolden snapshots the Diff view's hunks, at 80 and 160 columns:
// a modified file with additions and deletions, an added and a deleted
// file, a rename with a change, a binary file, and the PR's checks. Run
// with -update to rewrite the snapshots.
func TestDiffGolden(t *testing.T) {
	for _, tc := range []struct {
		name string
		pr   bool
		keys []string
	}{
		{name: "worktree-files"},
		{name: "modified", keys: []string{"enter", "j", "j"}},
		{name: "added", keys: []string{"j", "enter"}},
		{name: "deleted", keys: []string{"j", "j", "enter"}},
		{name: "rename", pr: true, keys: []string{"j", "enter"}},
		{name: "binary", pr: true, keys: []string{"G", "enter"}},
		{name: "checks", pr: true, keys: []string{"tab", "tab", "j"}},
	} {
		for _, size := range [][2]int{{80, 30}, {160, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				var pr *store.PullRequest
				if tc.pr {
					pr = reviewPR()
				}
				f := newDiffFixture(t, pr)
				f.src.ahead = true
				f.start(f.options(), size[0], size[1])
				f.open(3)
				f.waitIdle()
				f.p.keys(tc.keys...)
				out := f.p.screen()
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}

// TestPrintable: a diff's text can't move the cursor or change colours.
func TestPrintable(t *testing.T) {
	for in, want := range map[string]string{
		"plain":           "plain",
		"\tindented":      "    indented",
		"crlf\r":          "crlf",
		"esc\x1b[31mred":  "esc�[31mred",
		"bell\a and \x7f": "bell� and �",
	} {
		if got := printable(in); got != want {
			t.Errorf("printable(%q) = %q, want %q", in, got, want)
		}
	}
}
