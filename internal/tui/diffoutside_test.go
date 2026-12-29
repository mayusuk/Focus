package tui

import (
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/charmbracelet/x/exp/golden"

	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/diff"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// outsideGit is Focus over real repositories in a temporary folder: project
// api's checkout, dev, whose branch main is on origin.
type outsideGit struct {
	t        *testing.T
	dir, dev string
	st       *store.Store
	p        *program
	projects *ProjectsView
	project  *ProjectView
	dv       *DiffView
}

func newOutsideGit(t *testing.T) *outsideGit {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for k, v := range map[string]string{"HOME": dir, "GIT_CONFIG_GLOBAL": os.DevNull, "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_AUTHOR_NAME": "t", "GIT_AUTHOR_EMAIL": "t@example.com", "GIT_COMMITTER_NAME": "t", "GIT_COMMITTER_EMAIL": "t@example.com"} {
		t.Setenv(k, v)
	}
	f := &outsideGit{t: t, dir: dir, dev: filepath.Join(dir, "dev"), st: newStore(t)}
	origin := filepath.Join(dir, "origin.git")
	f.git(dir, "init", "-q", "--bare", "--initial-branch=main", origin)
	f.git(dir, "init", "-q", "--initial-branch=main", f.dev)
	f.git(f.dev, "remote", "add", "origin", origin)
	f.commit(f.dev, "README.md", "# Demo\n")
	f.git(f.dev, "push", "-q", "-u", "origin", "main")
	return f
}

func (f *outsideGit) git(dir string, args ...string) string {
	f.t.Helper()
	out, err := exec.Command("git", append([]string{"-C", dir}, args...)...).CombinedOutput()
	if err != nil {
		f.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return string(out)
}

func (f *outsideGit) commit(dir, file, text string) {
	f.t.Helper()
	writeFile(f.t, filepath.Join(dir, file), text)
	f.git(dir, "add", file)
	f.git(dir, "commit", "-q", "-m", file)
}

// linked is a worktree of its own on branch side, beside the checkout.
func (f *outsideGit) linked() string {
	w := filepath.Join(f.dir, "linked")
	f.git(f.dev, "worktree", "add", "-q", "-b", "side", w)
	return w
}

// begin stores session s, starts Focus, and selects the session in project api
// or, when it is in none, under Other sessions.
func (f *outsideGit) begin(s outsider, opts DiffOptions, size ...int) {
	f.t.Helper()
	putOutside(f.t, f.st, s)
	now := func() time.Time { return tNow }
	cfg := &config.Config{Attached: config.MergeAttached(nil, nil), Projects: []config.Project{{Name: "api", Agent: "claude",
		Repos: []config.Repo{{Path: f.dev, Base: "main", GitHub: config.GitHubRepo{Owner: "acme", Name: "api"}}}}}}
	f.projects = NewProjectsView(ProjectsOptions{Dir: f.dir, Now: now, LoadConfig: func(string) (*config.Config, error) {
		return cfg, nil
	}})
	f.project = NewProjectView(ProjectOptions{Now: now})
	opts.Workspaces, opts.Now = workspace.New(filepath.Join(f.dir, "worktrees")), now
	f.dv = NewDiffView(opts)
	f.p = start(f.t, Options{Store: f.st, Views: Views(f.projects, f.project, f.dv)}, size...)
	view, key := Project, sessionKey("outside:claude:"+s.id)
	if s.project == "" {
		view = Projects
	} else {
		f.p.look(func(m *Model) { f.project.ShowProject("api") })
		f.p.waitFor(5*time.Second, "the project to have a row", func(*Model) bool { return f.projects.list.Len() > 0 })
		f.p.keys("enter")
	}
	f.p.waitFor(5*time.Second, "the session's row", func(m *Model) bool {
		if m.Current().ID() != view || f.project.lastCfg == nil {
			return false
		}
		if view == Project {
			return pick(f.project, key)
		}
		l := m.Current().Panes()[0].Page().List
		i := slices.IndexFunc(l.Rows(), func(r Row) bool { return r.Key() == key })
		if i >= 0 {
			l.Select(i)
		}
		return i >= 0
	})
}

// loaded waits for the diff to be read, after its load number gen.
func (f *outsideGit) loaded(gen int) {
	f.t.Helper()
	f.p.waitFor(20*time.Second, "the diff", func(m *Model) bool {
		return m.Current().ID() == Diff && f.dv.gen > gen && !f.dv.wt.loading
	})
}

// key presses a key that reads the diff, and waits for it.
func (f *outsideGit) key(key string) {
	f.t.Helper()
	gen := 0
	f.p.look(func(*Model) { gen = f.dv.gen })
	f.p.keys(key)
	f.loaded(gen)
}

// files are the files listed, and head what the header says, on one line.
func (f *outsideGit) files() (files []string) {
	f.p.look(func(*Model) { files = fileNames(f.dv) })
	return files
}

func (f *outsideGit) head() (head string) {
	f.p.look(func(*Model) { head = f.dv.header(1000, 0) })
	return strings.Join(strings.Fields(ansi.Strip(head)), " ")
}

func (f *outsideGit) said() (text string) {
	f.p.look(func(m *Model) { text, _ = m.Message() })
	return text
}

// state is all of the checkout that Focus must leave alone: its files, and
// those of its git folder but for the objects, a lock file among them.
func (f *outsideGit) state() string {
	f.t.Helper()
	var b strings.Builder
	err := filepath.WalkDir(f.dev, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if path == filepath.Join(f.dev, ".git", "objects") {
				return filepath.SkipDir
			}
			return nil
		}
		data, err := os.ReadFile(path)
		fmt.Fprintf(&b, "%s %q\n", path, data)
		return err
	})
	if err != nil {
		f.t.Fatal(err)
	}
	return b.String()
}

// TestOutsideDiffPlaces opens the diff of a session in each place it can work,
// and reads what the view lists and its header says. Opening it, reading it
// again and closing it changes nothing in the checkout (SC-006).
func TestOutsideDiffPlaces(t *testing.T) {
	const (
		own     = "! " + OwnChangesText
		fetched = "Compared with origin/main as last fetched."
	)
	inDev := func(f *outsideGit, branch string) outsider {
		return outsider{id: "o", project: "api", pid: 1, status: working, worktree: f.dev, checkout: f.dev, branch: branch}
	}
	for _, tc := range []struct {
		name  string
		set   func(f *outsideGit) outsider
		files []string
		head  string
		// note is what the file list says instead of files.
		note string
	}{
		{name: "own worktree", set: func(f *outsideGit) outsider {
			w := f.linked()
			f.commit(w, "done.go", "package main\n")
			writeFile(f.t, filepath.Join(w, "new.go"), "package main\n")
			// The base moves on, and the developer has work of their own.
			f.commit(f.dev, "later.go", "package main\n")
			f.git(f.dev, "push", "-q")
			writeFile(f.t, filepath.Join(f.dev, "mine.go"), "package main\n")
			return outsider{id: "o", project: "api", pid: 1, status: working, worktree: w, checkout: f.dev, branch: "side"}
		}, files: []string{"done.go", "new.go"}, head: "Worktree · side " + fetched},
		{name: "checkout on a branch", set: func(f *outsideGit) outsider {
			writeFile(f.t, filepath.Join(f.dev, "mine.go"), "package main\n")
			f.git(f.dev, "checkout", "-q", "-b", "wip")
			f.commit(f.dev, "done.go", "package main\n")
			return inDev(f, "wip")
		}, files: []string{"done.go", "mine.go"}, head: "Your checkout · wip " + own + " " + fetched},
		{name: "checkout on the base branch", set: func(f *outsideGit) outsider {
			f.commit(f.dev, "done.go", "package main\n")
			writeFile(f.t, filepath.Join(f.dev, "mine.go"), "package main\n")
			return inDev(f, "main")
		}, files: []string{"done.go", "mine.go"}, head: "Your checkout · main " + own + " On main itself, compared with origin/main as last fetched."},
		{name: "detached HEAD", set: func(f *outsideGit) outsider {
			f.git(f.dev, "checkout", "-q", "--detach")
			f.commit(f.dev, "done.go", "package main\n")
			return inDev(f, "")
		}, files: []string{"done.go"}, head: "Your checkout · detached HEAD " + own + " " + fetched},
		{name: "no origin/HEAD, under Other sessions", set: func(f *outsideGit) outsider {
			dir := filepath.Join(f.dir, "site")
			f.git(f.dir, "init", "-q", "--initial-branch=trunk", dir)
			f.commit(dir, "done.go", "package main\n")
			writeFile(f.t, filepath.Join(dir, "new.go"), "package main\n")
			return outsider{id: "o", pid: 1, status: working, worktree: dir, checkout: dir, branch: "trunk"}
		}, files: []string{"new.go"}, head: "Your checkout · trunk " + own +
			" Compared with the last commit, so only uncommitted changes show: the repo has no origin/HEAD to say which branch is its base."},
		{name: "origin/HEAD, under Other sessions", set: func(f *outsideGit) outsider {
			dir := filepath.Join(f.dir, "clone")
			f.git(f.dir, "clone", "-q", filepath.Join(f.dir, "origin.git"), dir)
			f.git(dir, "checkout", "-q", "-b", "wip")
			f.commit(dir, "done.go", "package main\n")
			return outsider{id: "o", pid: 1, status: working, worktree: dir, checkout: dir, branch: "wip"}
		}, files: []string{"done.go"}, head: "Your checkout · wip " + own + " " + fetched},
		{name: "no commits yet", set: func(f *outsideGit) outsider {
			dir := filepath.Join(f.dir, "fresh")
			f.git(f.dir, "init", "-q", "--initial-branch=main", dir)
			writeFile(f.t, filepath.Join(dir, "new.go"), "package main\n")
			return outsider{id: "o", pid: 1, status: working, worktree: dir, checkout: dir, branch: "main"}
		}, files: []string{"new.go"}, head: "Your checkout · main " + own +
			" Compared with nothing: the branch has no commits yet, so every file is new."},
		{name: "no git", set: func(f *outsideGit) outsider {
			writeFile(f.t, filepath.Join(f.dir, "notes", "a.txt"), "a\n")
			return outsider{id: "o", pid: 1, status: working, folder: filepath.Join(f.dir, "notes")}
		}, head: "Folder · ~/notes", note: NoGitText},
		{name: "a folder that is gone", set: func(f *outsideGit) outsider {
			dir := filepath.Join(f.dir, "gone")
			return outsider{id: "o", pid: 1, status: working, worktree: dir, checkout: dir, branch: "main"}
		}, head: "Your checkout · main " + own, note: "Couldn't read the worktree diff: "},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutsideGit(t)
			s := tc.set(f)
			f.begin(s, DiffOptions{})
			before := f.state()
			for _, key := range []string{"D", "R"} {
				f.key(key)
				if got := f.files(); !slices.Equal(got, tc.files) {
					t.Errorf("after %s the files are %q, want %q", key, got, tc.files)
				}
				if got := f.head(); got != tc.head {
					t.Errorf("after %s the header is\n%q, want\n%q", key, got, tc.head)
				}
				f.p.look(func(*Model) {
					rows := f.dv.files.Rows()
					if n, ok := rows[0].(NoteRow); ok != (tc.note != "") || ok && !strings.HasPrefix(n.Label, tc.note) {
						t.Errorf("after %s the file list has %v, want the note %q", key, rows, tc.note)
					}
				})
			}
			f.p.keys("q")
			f.p.waitFor(5*time.Second, "the view before", func(m *Model) bool { return m.Current().ID() != Diff })
			if after := f.state(); after != before {
				t.Errorf("the checkout changed:\n%s\nwas:\n%s", after, before)
			}
		})
	}
}

// TestOutsideDiffEdit: e opens the file of the folder the session works in,
// read-only while it is Working, and writable otherwise, as once it has ended.
func TestOutsideDiffEdit(t *testing.T) {
	for _, tc := range []struct {
		name     string
		status   rules.Status
		ended    bool
		readOnly bool
	}{
		{"working", working, false, true},
		{"blocked", blockedOn(rules.Question), false, false},
		{"ended while working", working, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutsideGit(t)
			w := f.linked()
			f.commit(w, "done.go", "package main\n")
			log, vim := filepath.Join(f.dir, "editor.log"), filepath.Join(f.dir, "bin", "vim")
			writeFile(t, vim, "#!/bin/sh\necho \"$*\" >> '"+log+"'\n")
			if err := os.Chmod(vim, 0o755); err != nil {
				t.Fatal(err)
			}
			// It becomes so only after the view has read it.
			s := outsider{id: "o", project: "api", pid: 1, status: blockedOn(rules.Permission), worktree: w, checkout: f.dev, branch: "side"}
			if !tc.readOnly {
				s.status = working
			}
			f.begin(s, DiffOptions{Editor: func() string { return vim }})
			f.key("D")
			s.status = tc.status
			putOutside(t, f.st, s)
			if tc.ended {
				if err := f.st.DeleteOutside(ctx, "claude", "o"); err != nil {
					t.Fatal(err)
				}
			}
			f.key("e")
			b, _ := os.ReadFile(log)
			got := strings.TrimSpace(string(b))
			if !strings.HasSuffix(got, filepath.Join(w, "done.go")) || strings.HasPrefix(got, "-R ") != tc.readOnly {
				t.Errorf("the editor got %q, want done.go of %s, read-only: %v", got, w, tc.readOnly)
			}
		})
	}
}

// TestOutsideDiffFollows: the diff goes on with the session after /clear, says
// when it works elsewhere, and once it has ended stays, says so and still reads
// the folder.
func TestOutsideDiffFollows(t *testing.T) {
	f := newOutsideGit(t)
	w := f.linked()
	f.commit(w, "done.go", "package main\n")
	s := outsider{id: "o", project: "api", pid: 1, status: blockedOn(rules.Question), worktree: w, checkout: f.dev, branch: "side"}
	f.begin(s, DiffOptions{})
	f.key("D")

	s.id, s.status = "next", working
	putOutside(t, f.st, s)
	f.p.waitFor(5*time.Second, "the session after /clear", func(*Model) bool { return f.dv.out.o.AgentSessionID == "next" })
	const head = "Worktree · side Compared with origin/main as last fetched."
	if got := f.head(); got != head || f.said() != "" {
		t.Errorf("after /clear the header is %q, and the message %q", got, f.said())
	}

	s.worktree, s.branch = f.dev, "main"
	putOutside(t, f.st, s)
	f.p.waitFor(5*time.Second, "the session in the checkout", func(*Model) bool { return f.dv.out.o.WorktreePath == f.dev })
	if got, want := f.head(), head+" It now works in ~/dev: R shows the changes there."; got != want {
		t.Errorf("the header is %q, want %q", got, want)
	}
	if got := f.files(); !slices.Equal(got, []string{"done.go"}) {
		t.Errorf("the files are %q, want those of the worktree still", got)
	}
	writeFile(t, filepath.Join(f.dev, "mine.go"), "package main\n")
	f.key("R")
	if got := f.files(); !slices.Equal(got, []string{"mine.go"}) || !strings.HasPrefix(f.head(), "Your checkout · main ! ") {
		t.Errorf("after R the files are %q under %q, want the checkout's", got, f.head())
	}

	if err := f.st.DeleteOutside(ctx, "claude", "next"); err != nil {
		t.Fatal(err)
	}
	f.p.waitFor(5*time.Second, "the end", func(*Model) bool { return f.dv.out.ended })
	if got := f.said(); got != "The Claude Code session ended: the diff stays as it was" {
		t.Errorf("the message is %q", got)
	}
	ended := byDefault(Diff, EndedText)
	if got := f.files(); !slices.Equal(got, []string{"mine.go"}) || !strings.HasSuffix(f.head(), ended) {
		t.Errorf("once it ended the files are %q under %q", got, f.head())
	}
	writeFile(t, filepath.Join(f.dev, "more.go"), "package main\n")
	f.key("R")
	if got := f.files(); !slices.Equal(got, []string{"mine.go", "more.go"}) || !strings.HasSuffix(f.head(), ended) {
		t.Errorf("after R the files are %q under %q", got, f.head())
	}
	f.p.keys("S")
	if got := f.said(); got != NoSendText {
		t.Errorf("S says %q, want %q", got, NoSendText)
	}
}

// TestOutsideDiffRepoMade: a repository made in the session's folder since its
// last turn shows its diff, and doesn't count as a move, neither before the
// store has it nor after. Work in another folder still does.
func TestOutsideDiffRepoMade(t *testing.T) {
	f := newOutsideGit(t)
	notes := filepath.Join(f.dir, "notes")
	writeFile(t, filepath.Join(notes, "a.txt"), "a\n")
	s := outsider{id: "o", pid: 1, status: working, folder: notes}
	f.begin(s, DiffOptions{})
	f.git(notes, "init", "-q", "--initial-branch=main")

	const head = "Your checkout · main ! " + OwnChangesText +
		" Compared with nothing: the branch has no commits yet, so every file is new."
	for _, key := range []string{"D", "R"} {
		f.key(key)
		if got := f.files(); !slices.Equal(got, []string{"a.txt"}) {
			t.Errorf("after %s the files are %q", key, got)
		}
		if got := f.head(); got != head {
			t.Errorf("after %s the header is\n%q, want\n%q", key, got, head)
		}
	}

	// The turn ends, and the store takes in the repository.
	s.worktree, s.checkout, s.branch = notes, notes, "main"
	putOutside(t, f.st, s)
	f.p.waitFor(5*time.Second, "the repository in the store", func(*Model) bool { return f.dv.out.o.WorktreePath == notes })
	if got := f.head(); got != head {
		t.Errorf("after the turn the header is\n%q, want\n%q", got, head)
	}

	s.folder, s.worktree, s.checkout = f.dev, f.dev, f.dev
	putOutside(t, f.st, s)
	f.p.waitFor(5*time.Second, "the session in the checkout", func(*Model) bool { return f.dv.out.o.WorktreePath == f.dev })
	if got, want := f.head(), head+" It now works in ~/dev: R shows the changes there."; got != want {
		t.Errorf("once it moved the header is\n%q, want\n%q", got, want)
	}
}

// TestOutsideDiffLeavesNoGit: once a session whose folder wasn't in git works in
// a repository, the view no longer says that its folder isn't in one, still
// names the folder it read, and points to R, which shows the diff.
func TestOutsideDiffLeavesNoGit(t *testing.T) {
	for _, tc := range []struct {
		name string
		// enter puts the session, stored in notes, in a repository.
		enter func(f *outsideGit, notes string, s *outsider)
		note  string
		files []string
	}{
		{"moves into a repository", func(f *outsideGit, _ string, s *outsider) {
			writeFile(f.t, filepath.Join(f.dev, "mine.go"), "package main\n")
			s.folder, s.worktree, s.checkout, s.branch = f.dev, f.dev, f.dev, "main"
		}, "It now works in ~/dev: R shows the changes there.", []string{"mine.go"}},
		{"a repository is made in its folder", func(f *outsideGit, notes string, s *outsider) {
			f.git(notes, "init", "-q", "--initial-branch=main")
			s.worktree, s.checkout, s.branch = notes, notes, "main"
		}, byDefault(Diff, RepoMadeText), []string{"a.txt"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newOutsideGit(t)
			notes := filepath.Join(f.dir, "notes")
			writeFile(t, filepath.Join(notes, "a.txt"), "a\n")
			s := outsider{id: "o", pid: 1, status: working, folder: notes}
			f.begin(s, DiffOptions{})
			says := func(when, head, label string) {
				t.Helper()
				if got := f.head(); got != head {
					t.Errorf("%s the header is\n%q, want\n%q", when, got, head)
				}
				f.p.look(func(*Model) {
					rows := f.dv.files.Rows()
					if n, ok := rows[0].(NoteRow); !ok || n.Label != label {
						t.Errorf("%s the file list has %v, want the note %q", when, rows, label)
					}
				})
			}
			f.key("D")
			says("outside git", "Folder · ~/notes", NoGitText)

			tc.enter(f, notes, &s)
			putOutside(t, f.st, s)
			f.p.waitFor(5*time.Second, "the repository in the store", func(*Model) bool { return f.dv.out.o.WorktreePath == s.worktree })
			says("in a repository", "Folder · ~/notes "+tc.note, WasNoGitText)

			f.key("R")
			if got := f.files(); !slices.Equal(got, tc.files) {
				t.Errorf("after R the files are %q, want %q", got, tc.files)
			}
			if got := f.head(); !strings.HasPrefix(got, "Your checkout · main ! ") || strings.Contains(got, tc.note) {
				t.Errorf("after R the header is %q", got)
			}
		})
	}
}

// TestOutsideMoved: the session counts as moved only when its stored place is
// another than the one the diff was read in, and has changed since. A
// repository made in a folder read outside git is told apart from a move.
func TestOutsideMoved(t *testing.T) {
	inGit := func(folder, worktree string) store.OutsideSession {
		return store.OutsideSession{Folder: folder, WorktreePath: worktree}
	}
	for _, tc := range []struct {
		name string
		// then is the session as stored when the diff was read in worktree at,
		// and now as stored since.
		then, now   store.OutsideSession
		at          string
		moved, made bool
	}{
		{"nothing read yet", store.OutsideSession{}, inGit("/x", "/x"), "", false, false},
		{"same place", inGit("/w", "/w"), inGit("/w", "/w"), "/w", false, false},
		{"another folder of the worktree", inGit("/w", "/w"), inGit("/w/sub", "/w"), "/w", false, false},
		{"another worktree", inGit("/w", "/w"), inGit("/x", "/x"), "/w", true, false},
		{"a folder outside git", inGit("/w", "/w"), inGit("/x", ""), "/w", true, false},
		{"repository made", inGit("/n", ""), inGit("/n", ""), "/n", false, false},
		{"repository made, then stored", inGit("/n", ""), inGit("/n", "/n"), "/n", false, false},
		{"repository made, then another folder outside git", inGit("/n", ""), inGit("/x", ""), "/n", true, false},
		{"git can't be read there", inGit("/w", "/w"), store.OutsideSession{Folder: "/x", PlaceUnread: true}, "/w", false, false},
		{"still outside git", inGit("/n", ""), inGit("/n", ""), "", false, false},
		{"from outside git into a repository", inGit("/n", ""), inGit("/w/sub", "/w"), "", true, false},
		{"from outside git to another folder outside it", inGit("/n", ""), inGit("/x", ""), "", true, false},
		{"from outside git to where git can't be read", inGit("/n", ""), store.OutsideSession{Folder: "/x", PlaceUnread: true}, "", true, false},
		{"git can't be read in the folder any more", inGit("/n", ""), store.OutsideSession{Folder: "/n", PlaceUnread: true}, "", false, false},
		{"read outside git, then in a repository", inGit("/n", ""), inGit("/n", "/n"), "", false, true},
		{"repository gone, not stored yet", inGit("/w", "/w"), inGit("/w", "/w"), "", false, false},
		{"repository gone, then stored", inGit("/w", "/w"), inGit("/w", ""), "", false, false},
	} {
		out := outsideShown{o: tc.now, read: outsideRead{place: workspace.Place{Worktree: tc.at},
			worktree: tc.then.WorktreePath, folder: tc.then.Folder}}
		if moved, made := out.moved(), out.repoMade(); moved != tc.moved || made != tc.made {
			t.Errorf("%s: moved is %v and repoMade %v, want %v and %v", tc.name, moved, made, tc.moved, tc.made)
		}
	}
}

// TestOutsideDiffKeys: w and S say why they do nothing, and their hints don't
// show. On the Projects view D shows the diff of one of the Other sessions, and
// checks again on a project, as :doctor does anywhere.
func TestOutsideDiffKeys(t *testing.T) {
	r, st := outsideRouter(t, nil, askOutside, otherOutside)
	r.diff.opts.Workspaces = &fakeSource{raw: worktreeRaw}

	r.on(askKey)
	r.press("D")
	if r.m.Current().ID() != Diff || r.diff.Title() != "Diff" {
		t.Fatalf("D shows %s", r.m.Current().Title())
	}
	for key, want := range map[string]string{
		"w": NoPRSideText,
		"S": NoSendText + ". It runs in iTerm2 (ttys001), in /src/api",
	} {
		r.press(key)
		if r.said() != want {
			t.Errorf("%s says %q, want %q", key, r.said(), want)
		}
	}
	for _, name := range []string{"switch-diff", "send-check"} {
		if slices.Contains(r.diff.Hints(), name) {
			t.Errorf("the hints offer %s", name)
		}
	}
	r.press("q")

	// A linked one has its ticket in the title.
	if _, err := st.LinkOutside(ctx, "claude", "ask", "acme/api", 3); err != nil {
		t.Fatal(err)
	}
	r.load()
	r.on(askKey)
	r.press("D")
	if got := r.diff.Title(); got != "Diff #3" {
		t.Errorf("the title is %q", got)
	}
	// Focus's own sessions have the keys back.
	r.m.Update(r.diff.Open(r.m, store.Session{ID: "s"}))
	if r.diff.out != nil || !slices.Contains(r.diff.Hints(), "send-check") {
		t.Error("a session of Focus's own still shows as an outside one")
	}

	r.m.GoTo(Projects)
	r.load()
	r.on(otherKey)
	if got := r.m.hintLine(); !strings.Contains(ansi.Strip(got), "D diff") {
		t.Errorf("the hints are %q", ansi.Strip(got))
	}
	r.heard = nil
	r.press("D")
	if r.m.Current().ID() != Diff || r.diff.SessionID() != otherOutside.stored().ID() || !slices.Equal(r.heard, []string{"diff"}) {
		t.Errorf("D on one of the Other sessions shows %s, and ran %v", r.m.Current().Title(), r.heard)
	}
	r.press("q")
	r.load()
	r.on(otherKey)
	r.m.runCommand("doctor")
	if r.said() != "There are no checks to run" {
		t.Errorf(":doctor on one of the Other sessions says %q", r.said())
	}
	r.press("g", "g", "D")
	if r.m.Current().ID() != Projects || r.said() != "There are no checks to run" {
		t.Errorf("D on a project shows %s and says %q", r.m.Current().Title(), r.said())
	}
	r.m.runCommand("diff")
	if r.m.Current().ID() != Projects || !strings.HasPrefix(r.said(), "Select one of the Other sessions") {
		t.Errorf(":diff on a project says %q", r.said())
	}
}

// TestOutsideDiffGolden snapshots the diff of an outside session: in the
// developer's checkout with the warning and what it is compared with, in its
// own worktree, and once it has ended.
func TestOutsideDiffGolden(t *testing.T) {
	parsed, err := diff.Parse([]byte(worktreeRaw))
	if err != nil {
		t.Fatal(err)
	}
	base := workspace.Compared{With: "origin/main", Fetched: true, Base: "main"}
	onBase := base
	onBase.OnBase = true
	inCheckout := outsideRead{place: workspace.Place{Worktree: "/src/api", Checkout: "/src/api", Branch: "main"}, at: core.InCheckout, compared: onBase}
	for _, tc := range []struct {
		name string
		key  string
		read outsideRead
		end  bool
	}{
		{"checkout", askKey, inCheckout, false},
		{"worktree", workKey, outsideRead{place: workspace.Place{Worktree: "/src/api-docs", Checkout: "/src/api", Branch: "docs"},
			at: core.InWorktree, compared: base}, false},
		{"uncommitted", askKey, outsideRead{place: inCheckout.place, at: core.InCheckout, compared: workspace.Compared{Why: workspace.NoBase}}, false},
		{"ended", askKey, inCheckout, true},
	} {
		for _, size := range [][2]int{{80, 24}, {160, 30}} {
			t.Run(fmt.Sprintf("%s-%dx%d", tc.name, size[0], size[1]), func(t *testing.T) {
				r, st := outsideRouter(t, nil, askOutside, workOutside)
				r.m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
				r.on(tc.key)
				r.press("D")
				r.m.Update(worktreeLoaded{gen: r.diff.gen, d: parsed, outside: &tc.read})
				if tc.end {
					if err := st.DeleteOutside(ctx, "claude", "ask"); err != nil {
						t.Fatal(err)
					}
				}
				r.load()
				r.press("enter")
				out := stripped(r.m)
				checkSize(t, out, size[0], size[1])
				golden.RequireEqual(t, out)
			})
		}
	}
}
