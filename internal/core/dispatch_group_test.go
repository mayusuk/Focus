package core

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
	"github.com/mayusuk/focus/internal/workspace"
)

// Dispatching one ticket into several repos (US10.1, FR-040; Phase 3 plan,
// decision 12).

// faultyWorkspaces is real git, with BranchName or Create failing in the
// repos named, and hooks that run before each.
type faultyWorkspaces struct {
	workspace.Workspaces
	branchErr, createErr map[string]error
	onBranch, onCreate   func(repo string)
}

func (w *faultyWorkspaces) BranchName(r workspace.Repo, issue int, used ...string) (string, error) {
	if w.onBranch != nil {
		w.onBranch(r.Name)
	}
	if err := w.branchErr[r.Name]; err != nil {
		return "", err
	}
	return w.Workspaces.BranchName(r, issue, used...)
}

func (w *faultyWorkspaces) Create(r workspace.Repo, branch string) (workspace.Worktree, error) {
	if w.onCreate != nil {
		w.onCreate(r.Name)
	}
	if err := w.createErr[r.Name]; err != nil {
		return workspace.Worktree{}, err
	}
	return w.Workspaces.Create(r, branch)
}

// groupFixture is a dispatchFixture whose project has more repos beside
// acme/demo, each with an origin and a checkout of its own.
type groupFixture struct {
	*dispatchFixture
	ws *faultyWorkspaces
}

func newGroupFixture(t *testing.T, more ...string) *groupFixture {
	t.Helper()
	f := &groupFixture{dispatchFixture: newDispatchFixture(t)}
	f.ws = &faultyWorkspaces{Workspaces: f.d.Workspaces, branchErr: map[string]error{}, createErr: map[string]error{}}
	f.d.Workspaces = f.ws
	f.host.errIn = map[string]error{}
	for _, name := range more {
		// Its base branch is trunk, so a mix-up with acme/demo's main shows.
		tmp := filepath.Dir(f.dev)
		origin, dev := filepath.Join(tmp, name+".git"), filepath.Join(tmp, name)
		gitT(t, tmp, "init", "--quiet", "--bare", "--initial-branch=trunk", origin)
		gitT(t, tmp, "clone", "--quiet", origin, dev)
		if err := os.WriteFile(filepath.Join(dev, name+".txt"), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		gitT(t, dev, "checkout", "--quiet", "-B", "trunk")
		gitT(t, dev, "add", ".")
		gitT(t, dev, "commit", "--quiet", "-m", "first of "+name)
		gitT(t, dev, "push", "--quiet", "origin", "trunk")
		if err := os.WriteFile(filepath.Join(dev, "notes.txt"), []byte("mine\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		before := checkoutSnapshot(t, dev)
		t.Cleanup(func() {
			if after := checkoutSnapshot(t, dev); after != before {
				t.Errorf("the checkout of %s changed (SC-006):\nbefore:\n%s\nafter:\n%s", name, before, after)
			}
		})
		f.project.Repos = append(f.project.Repos, config.Repo{Path: dev, Base: "trunk", GitHub: config.GitHubRepo{Owner: "acme", Name: name}})
	}
	return f
}

// all is a dispatch into every repo of the project.
func (f *groupFixture) all() DispatchRequest {
	req := f.request()
	req.Repos = f.project.Repos
	return req
}

// repoBranches are the pr-# branches of one of the project's checkouts.
func (f *groupFixture) repoBranches(r config.Repo) string {
	f.t.Helper()
	return gitT(f.t, r.Path, "for-each-ref", "--format=%(refname:short)", "refs/heads/pr-#*")
}

func (f *groupFixture) nothingMade() {
	f.t.Helper()
	f.nothingCreated()
	for _, r := range f.project.Repos {
		if b := f.repoBranches(r); b != "" {
			f.t.Errorf("branches made in %s: %s", r.GitHub, b)
		}
	}
}

// startOf is the host's latest start of session id.
func (f *groupFixture) startOf(id string) started {
	f.t.Helper()
	f.host.mu.Lock()
	defer f.host.mu.Unlock()
	for _, st := range slices.Backward(f.host.starts) {
		if st.id == id {
			return st
		}
	}
	f.t.Fatalf("session %s was not started", id)
	return started{}
}

// firstPromptOf is the first prompt stored for session id.
func (f *groupFixture) firstPromptOf(id string) string {
	f.t.Helper()
	evs, err := f.st.EventsSince(ctx, id, time.Time{})
	if err != nil {
		f.t.Fatal(err)
	}
	return firstPrompt(decode(evs))
}

func statusOf(t *testing.T, s store.Session) rules.Status {
	t.Helper()
	st, ok := ParseStatus(s.State, s.Reason)
	if !ok {
		t.Fatalf("session %s has status %q %q", s.ID, s.State, s.Reason)
	}
	return st
}

func TestDispatchIntoTwoRepos(t *testing.T) {
	f := newGroupFixture(t, "web")
	req := f.all()
	req.Note = "Keep it small."
	out := f.dispatch(req)

	if len(out.Repos) != 2 || out.GroupID == "" || len(f.sessions()) != 2 {
		t.Fatalf("group %q, repos %+v, %d sessions; want two in a group", out.GroupID, out.Repos, len(f.sessions()))
	}
	if out.Session.ID != out.Repos[0].Session.ID {
		t.Errorf("the result's session is %s, want the first repo's %s", out.Session.ID, out.Repos[0].Session.ID)
	}
	others := []string{"acme/web", "acme/demo"}
	closings := []string{"Part of #7", "Part of acme/demo#7"}
	for i, r := range out.Repos {
		repo := f.project.Repos[i]
		s, err := f.st.GetSession(ctx, r.Session.ID)
		if err != nil {
			t.Fatal(err)
		}
		if r.Err != nil || r.Repo.Path != repo.Path || s.GroupID != out.GroupID || s.Repo != repo.GitHub.String() || s.RepoPath != repo.Path {
			t.Errorf("repo %d: error %v, session %+v", i, r.Err, s)
		}
		if s.TicketRepo != "acme/demo" || s.TicketNumber != 7 || s.TicketTitle != "Add the store" || s.Agent != "claude" || s.Model != "sonnet" {
			t.Errorf("session %+v is not on acme/demo#7 with the same agent and model", s)
		}
		if want := filepath.Join(f.root, "demo", repo.GitHub.Name, "pr-7"); s.WorktreePath != want || s.Branch != "pr-#7" || s.BaseBranch != repo.Base {
			t.Errorf("worktree %q on %q from %q, want %q on pr-#7 from %s", s.WorktreePath, s.Branch, s.BaseBranch, want, repo.Base)
		}
		head := gitT(t, repo.Path, "rev-parse", "origin/"+repo.Base)
		if got := gitT(t, s.WorktreePath, "rev-parse", "HEAD"); got != head || s.PromptMark.LocalHead != head || s.PromptMark.At.IsZero() {
			t.Errorf("%s starts at %s with mark %+v, want its base's %s", s.Repo, got, s.PromptMark, head)
		}
		if st := statusOf(t, s); st != working {
			t.Errorf("%s is %v, want Working", s.Repo, st)
		}
		start := f.startOf(s.ID)
		prompt := start.argv[len(start.argv)-1]
		if start.dir != s.WorktreePath || start.env[SessionEnv] != s.ID || prompt != f.firstPromptOf(s.ID) {
			t.Errorf("started %+v for session %+v", start, s)
		}
		assertInOrder(t, prompt, "Keep it small.", `"`+closings[i]+`"`, "This session works in "+s.Repo+":",
			others[i]+" has a session of its own", `"Part of acme/demo#7"`)
		if strings.Contains(prompt, "Fixes #7") || strings.Contains(prompt, "Fixes acme") {
			t.Errorf("the prompt in %s closes the ticket:\n%s", s.Repo, prompt)
		}
	}
}

// TestDispatchIntoOneOtherRepo: a list of one repo is no group.
func TestDispatchIntoOneOtherRepo(t *testing.T) {
	f := newGroupFixture(t, "web")
	req := f.request()
	req.Repos = f.project.Repos[1:]
	out := f.dispatch(req)
	if s := out.Session; s.Repo != "acme/web" || s.GroupID != "" || out.GroupID != "" {
		t.Errorf("session %+v in group %q, want acme/web in none", s, out.GroupID)
	}
	if p := f.firstPromptOf(out.Session.ID); !strings.Contains(p, "Fixes acme/demo#7") || strings.Contains(p, "spans several") {
		t.Errorf("first prompt:\n%s", p)
	}
}

func TestGroupDispatchRefusals(t *testing.T) {
	for name, tc := range map[string]struct {
		setup func(f *groupFixture, req *DispatchRequest)
		in    string
	}{
		"agent logged out": {func(f *groupFixture, _ *DispatchRequest) {
			f.driver.status = agent.AgentStatus{Installed: true, Problems: []agent.Problem{{Area: agent.AreaLogin, Message: "not logged in"}}}
		}, "not logged in"},
		"ticket unreadable": {func(f *groupFixture, _ *DispatchRequest) { f.tracker.err = errors.New("gh: rate limited") }, "rate limited"},
		"unknown repo": {func(_ *groupFixture, req *DispatchRequest) {
			req.Repos = append(slices.Clone(req.Repos), config.Repo{Path: "/src/api", GitHub: config.GitHubRepo{Owner: "acme", Name: "api"}})
		}, "has no repo acme/api"},
		"repo named twice": {func(_ *groupFixture, req *DispatchRequest) {
			req.Repos = append(slices.Clone(req.Repos), req.Repos[0])
		}, "acme/demo is named twice"},
		"another checkout of a repo": {func(f *groupFixture, req *DispatchRequest) {
			f.project.Repos[1].GitHub = config.GitHubRepo{Owner: "Acme", Name: "Demo"}
		}, "Acme/Demo is named twice"},
		"two repos of one name": {func(f *groupFixture, _ *DispatchRequest) {
			f.project.Repos[1].GitHub = config.GitHubRepo{Owner: "other", Name: "demo"}
		}, "acme/demo and other/demo"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGroupFixture(t, "web")
			req := f.all()
			tc.setup(f, &req)
			out, err := f.d.Dispatch(ctx, req)
			if err == nil || !strings.Contains(err.Error(), tc.in) {
				t.Fatalf("Dispatch: %v, want a refusal with %q", err, tc.in)
			}
			if len(out.Repos) != 0 {
				t.Errorf("result %+v", out)
			}
			f.nothingMade()
		})
	}

	t.Run("ticket already has a session", func(t *testing.T) {
		f := newGroupFixture(t, "web")
		insert(t, f.st, store.Session{ID: "old", Project: "demo", Repo: "acme/demo", TicketNumber: 7})
		if _, err := f.d.Dispatch(ctx, f.all()); !errors.Is(err, ErrHasSession) {
			t.Fatalf("Dispatch: %v, want ErrHasSession", err)
		}
		if n, w := len(f.sessions()), f.worktrees(); n != 1 || len(w) != 0 || f.repoBranches(f.project.Repos[0])+f.repoBranches(f.project.Repos[1]) != "" {
			t.Errorf("%d sessions, worktrees %v", n, w)
		}
	})
}

// TestGroupDispatchWhenOneFails: the second of three repos fails at each
// step; the others run, and its session is Failed and can be tried again.
func TestGroupDispatchWhenOneFails(t *testing.T) {
	cause := errors.New("no luck today")
	for name, tc := range map[string]struct {
		fail     func(f *groupFixture, err error)
		worktree bool
	}{
		"at its branch name": {func(f *groupFixture, err error) { f.ws.branchErr["web"] = err }, false},
		"at its worktree":    {func(f *groupFixture, err error) { f.ws.createErr["web"] = err }, false},
		"at its start":       {func(f *groupFixture, err error) { f.host.errIn["web"] = err }, true},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGroupFixture(t, "web", "api")
			tc.fail(f, cause)
			out, err := f.d.Dispatch(ctx, f.all())
			if !errors.Is(err, cause) || !strings.Contains(err.Error(), "acme/web: ") || strings.Contains(err.Error(), "acme/api") {
				t.Fatalf("Dispatch: %v, want acme/web's error alone", err)
			}
			if len(out.Repos) != 3 || len(f.sessions()) != 3 {
				t.Fatalf("result %+v, %d sessions; want three", out.Repos, len(f.sessions()))
			}
			var group []rules.Status
			for i, r := range out.Repos {
				s, err := f.st.GetSession(ctx, r.Session.ID)
				if err != nil {
					t.Fatal(err)
				}
				st := statusOf(t, s)
				group = append(group, st)
				if s.GroupID != out.GroupID || s.GroupID == "" {
					t.Errorf("%s is in group %q, want %q", s.Repo, s.GroupID, out.GroupID)
				}
				if i != 1 {
					if r.Err != nil || st != working {
						t.Errorf("%s: %v, %v; want it running", s.Repo, r.Err, st)
					}
					f.startOf(s.ID)
					continue
				}
				if !errors.Is(r.Err, cause) || st != failed || !strings.Contains(s.LastOutput, cause.Error()) || s.Repo != "acme/web" {
					t.Errorf("error %v, session %+v; want acme/web Failed with it", r.Err, s)
				}
				if w, _ := ReadWaiting(s.Waiting); w.Exit != "didn't start" {
					t.Errorf("waits on %+v", w)
				}
				if (s.WorktreePath != "") != tc.worktree || NeverHadWorktree(s) == tc.worktree {
					t.Errorf("worktree %q on %q, want one: %v", s.WorktreePath, s.Branch, tc.worktree)
				}
				if p := f.firstPromptOf(s.ID); !strings.Contains(p, "This session works in acme/web:") {
					t.Errorf("its first prompt is not kept: %q", p)
				}
			}
			if got := rules.GroupState(group); got != failed {
				t.Errorf("the group is %v, want Failed", got)
			}
		})
	}
}

func TestGroupDispatchWhenEveryRepoFails(t *testing.T) {
	t.Run("before a worktree", func(t *testing.T) {
		f := newGroupFixture(t, "web")
		f.ws.branchErr["demo"], f.ws.createErr["web"] = errors.New("no name"), errors.New("disk full")
		out, err := f.d.Dispatch(ctx, f.all())
		if err == nil || !strings.Contains(err.Error(), "acme/demo: choose a branch name: no name") ||
			!strings.Contains(err.Error(), "acme/web: create the worktree: disk full") {
			t.Fatalf("Dispatch: %v, want both errors", err)
		}
		if out.Session.ID != "" || out.GroupID != "" || len(out.Repos) != 2 || out.Repos[0].Session.ID != "" || out.Repos[1].Err == nil {
			t.Errorf("result %+v", out)
		}
		f.nothingMade()

		// The ticket is still in the backlog, so it isn't dispatched again.
		clear(f.ws.branchErr)
		clear(f.ws.createErr)
		f.dispatch(f.all())
	})
	t.Run("one after its worktree", func(t *testing.T) {
		f := newGroupFixture(t, "web")
		f.ws.branchErr["demo"], f.host.errIn["web"] = errors.New("no name"), errors.New("no tmux")
		out, err := f.d.Dispatch(ctx, f.all())
		if err == nil || len(f.sessions()) != 2 {
			t.Fatalf("Dispatch: %v, %d sessions; want an error and two", err, len(f.sessions()))
		}
		for _, r := range out.Repos {
			if st := statusOf(t, r.Session); st != failed || r.Session.GroupID != out.GroupID {
				t.Errorf("%s is %v in %q", r.Session.Repo, st, r.Session.GroupID)
			}
		}
	})
}

func TestResumeMakesTheMissingWorktree(t *testing.T) {
	f := newGroupFixture(t, "web")
	f.ws.createErr["web"] = errors.New("disk full")
	out, _ := f.d.Dispatch(ctx, f.all())
	before := out.Repos[1].Session
	if !NeverHadWorktree(before) {
		t.Fatalf("session %+v, want one without a worktree", before)
	}
	prompt := f.firstPromptOf(before.ID)

	if _, err := f.d.Resume(ctx, before.ID, ResumeOptions{}); !errors.Is(err, ErrNoConversation) {
		t.Fatalf("Resume: %v, want ErrNoConversation", err)
	}
	// It still can't be made: nothing changes.
	changes, _ := f.st.Changes(ctx)
	if _, err := f.d.Resume(ctx, before.ID, ResumeOptions{StartOver: true}); err == nil || !strings.Contains(err.Error(), "disk full") {
		t.Fatalf("Resume: %v, want the worktree's error", err)
	}
	if n, _ := f.st.Changes(ctx); n != changes {
		t.Error("a resume that made no worktree wrote to the store")
	}

	clear(f.ws.createErr)
	s, err := f.d.Resume(ctx, before.ID, ResumeOptions{StartOver: true})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(f.root, "demo", "web", "pr-7")
	if s.ID != before.ID || s.GroupID != out.GroupID || s.WorktreePath != want || s.Branch != "pr-#7" || statusOf(t, s) != working {
		t.Errorf("resumed %+v, want %s Working in %s", s, before.ID, want)
	}
	head := gitT(t, f.project.Repos[1].Path, "rev-parse", "origin/trunk")
	if got := gitT(t, want, "rev-parse", "HEAD"); got != head || s.PromptMark.LocalHead != head {
		t.Errorf("the worktree starts at %s, mark %+v; want trunk's %s", got, s.PromptMark, head)
	}
	if st := f.startOf(s.ID); st.dir != want || st.argv[len(st.argv)-1] != prompt {
		t.Errorf("started %+v, want the first prompt in %s", st, want)
	}

	// Once it had a worktree, one that is gone is refused.
	if _, err := f.d.failed(ctx, s, "", errors.New("crashed")); err == nil {
		t.Fatal("failed returned no cause")
	}
	gitT(t, f.project.Repos[1].Path, "worktree", "remove", want)
	if _, err := f.d.Resume(ctx, s.ID, ResumeOptions{StartOver: true}); !errors.Is(err, ErrWorktreeGone) {
		t.Errorf("Resume with its worktree gone: %v, want ErrWorktreeGone", err)
	}
}

// TestResumePassesOverUsedBranches: a worktree made by Resume gets a branch
// that no pull request of its own repo was opened from, though git no longer
// has those branches. Under an old name its session would be Done at once.
func TestResumePassesOverUsedBranches(t *testing.T) {
	f := newGroupFixture(t, "web")
	// Two names, since acme/demo uses pr-#7 itself in this dispatch: a look at
	// the wrong repo's branches would give pr-#7-2.
	for i, branch := range []string{"pr-#7", "pr-#7-2"} {
		if err := f.st.UpsertPR(ctx, store.PullRequest{Repo: "acme/web", Branch: branch, Number: 20 + i, State: "MERGED", Merged: true}); err != nil {
			t.Fatal(err)
		}
	}
	f.ws.createErr["web"] = errors.New("disk full")
	out, _ := f.d.Dispatch(ctx, f.all())
	before := out.Repos[1].Session
	if !NeverHadWorktree(before) || out.Repos[0].Session.Branch != "pr-#7" {
		t.Fatalf("sessions %+v, want acme/demo's on pr-#7 and acme/web's without a worktree", out.Repos)
	}

	clear(f.ws.createErr)
	s, err := f.d.Resume(ctx, before.ID, ResumeOptions{StartOver: true})
	if err != nil {
		t.Fatal(err)
	}
	want := filepath.Join(f.root, "demo", "web", "pr-7-3")
	if s.ID != before.ID || s.Branch != "pr-#7-3" || s.WorktreePath != want || statusOf(t, s) != working {
		t.Errorf("resumed %+v, want %s Working on pr-#7-3 in %s", s, before.ID, want)
	}
	if got := f.repoBranches(f.project.Repos[1]); got != "pr-#7-3" {
		t.Errorf("branches in acme/web: %q, want pr-#7-3 alone", got)
	}
}

// TestResumeKeepsAWorktreeItMade: an agent that doesn't start leaves the
// session Failed with its new worktree, which the next try uses.
func TestResumeKeepsAWorktreeItMade(t *testing.T) {
	f := newGroupFixture(t, "web")
	f.ws.branchErr["web"] = errors.New("no name")
	out, _ := f.d.Dispatch(ctx, f.all())
	id := out.Repos[1].Session.ID
	clear(f.ws.branchErr)
	f.host.errIn["web"] = errors.New("no tmux")
	s, err := f.d.Resume(ctx, id, ResumeOptions{StartOver: true})
	if err == nil || s.WorktreePath == "" || statusOf(t, s) != failed {
		t.Fatalf("Resume: %v, session %+v; want it Failed with a worktree", err, s)
	}
	clear(f.host.errIn)
	again, err := f.d.Resume(ctx, id, ResumeOptions{StartOver: true})
	if err != nil || again.WorktreePath != s.WorktreePath || again.Branch != "pr-#7" {
		t.Errorf("Resume: %v, in %q on %q; want %q", err, again.WorktreePath, again.Branch, s.WorktreePath)
	}
}

// TestResumeWarnsOfAStaleBase: a worktree made while origin can't be reached
// starts from what was last fetched, and Resume says so whether or not the
// agent then starts.
func TestResumeWarnsOfAStaleBase(t *testing.T) {
	for name, startErr := range map[string]error{"the agent starts": nil, "the agent doesn't start": errors.New("no tmux")} {
		t.Run(name, func(t *testing.T) {
			f := newGroupFixture(t, "web")
			f.ws.createErr["web"] = errors.New("disk full")
			out, _ := f.d.Dispatch(ctx, f.all())
			id := out.Repos[1].Session.ID
			clear(f.ws.createErr)
			if startErr != nil {
				f.host.errIn["web"] = startErr
			}
			origin := filepath.Join(filepath.Dir(f.dev), "web.git")
			if err := os.Rename(origin, origin+".away"); err != nil {
				t.Fatal(err)
			}

			s, err := f.d.Resume(ctx, id, ResumeOptions{StartOver: true})
			if err == nil || !strings.Contains(err.Error(), "could not fetch trunk") ||
				!strings.Contains(err.Error(), "chose the branch name without asking origin") {
				t.Fatalf("Resume: %v, want both warnings", err)
			}
			if s.ID != id || s.WorktreePath == "" {
				t.Errorf("session %+v, want %s with a worktree", s, id)
			}
			var warned *ResumeWarning
			if startErr != nil {
				if errors.As(err, &warned) || !errors.Is(err, startErr) || statusOf(t, s) != failed {
					t.Errorf("Resume: %v, %v; want it Failed with the start's error", err, statusOf(t, s))
				}
				return
			}
			if !errors.As(err, &warned) || len(warned.Warnings) != 2 || statusOf(t, s) != working {
				t.Errorf("Resume: %#v, %v; want it Working with two warnings", err, statusOf(t, s))
			}
			f.startOf(id)
		})
	}
}

func TestGroupDispatchAgain(t *testing.T) {
	f := newGroupFixture(t, "web")
	first := f.dispatch(f.all())
	before := f.sessions()
	req := f.all()
	if _, err := f.d.Dispatch(ctx, req); !errors.Is(err, ErrHasSession) {
		t.Fatalf("Dispatch: %v, want ErrHasSession", err)
	}
	req.Again = true
	second := f.dispatch(req)
	if second.GroupID == first.GroupID || second.GroupID == "" {
		t.Errorf("groups %q and %q, want two", first.GroupID, second.GroupID)
	}
	for _, r := range second.Repos {
		if r.Session.Branch != "pr-#7-2" || r.Session.GroupID != second.GroupID {
			t.Errorf("%s is on %q in %q", r.Session.Repo, r.Session.Branch, r.Session.GroupID)
		}
	}
	for _, old := range before {
		got, err := f.st.GetSession(ctx, old.ID)
		if err != nil {
			t.Fatal(err)
		}
		if !got.Updated.Equal(old.Updated) || got.Branch != "pr-#7" || got.GroupID != first.GroupID {
			t.Errorf("the first group's %s changed: %+v", old.Repo, got)
		}
	}
}

// TestGroupDispatchWithARepoThatHangs: the other repo starts meanwhile, and
// the one that used up the time is still recorded as Failed.
func TestGroupDispatchWithARepoThatHangs(t *testing.T) {
	for name, at := range map[string]func(f *groupFixture, hang func(string)){
		"at its branch name": func(f *groupFixture, hang func(string)) { f.ws.onBranch = hang },
		"at its worktree":    func(f *groupFixture, hang func(string)) { f.ws.onCreate = hang },
	} {
		t.Run(name, func(t *testing.T) {
			f := newGroupFixture(t, "web")
			dctx, cancel := context.WithCancel(ctx)
			defer cancel()
			at(f, func(repo string) {
				if repo != "demo" {
					return
				}
				// The time runs out only once the other repo's agent runs.
				for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					ss, err := f.st.ProjectSessions(ctx, "demo")
					if err == nil && len(ss) == 1 && ss[0].Repo == "acme/web" && ss[0].TmuxTarget != "" {
						break
					}
					if time.Now().After(deadline) {
						t.Error("acme/web didn't start while acme/demo hung")
						break
					}
				}
				cancel()
			})
			out, err := f.d.Dispatch(dctx, f.all())
			if !errors.Is(err, context.Canceled) || len(out.Repos) != 2 {
				t.Fatalf("Dispatch: %v, %+v", err, out)
			}
			hung, other := out.Repos[0].Session, out.Repos[1].Session
			if out.Repos[1].Err != nil || statusOf(t, other) != working || out.Session.ID != other.ID {
				t.Errorf("acme/web: %v, %+v; want it Working, and the result's session", out.Repos[1].Err, other)
			}
			if statusOf(t, hung) != failed || hung.GroupID != out.GroupID || f.firstPromptOf(hung.ID) == "" {
				t.Errorf("acme/demo: %+v, want it Failed in the group, with its first prompt", hung)
			}
			f.ws.onBranch, f.ws.onCreate = nil, nil
			if s, err := f.d.Resume(ctx, hung.ID, ResumeOptions{StartOver: true}); err != nil || statusOf(t, s) != working {
				t.Errorf("Resume: %v, %+v", err, s)
			}
		})
	}
}

// TestGroupDispatchStoresAFailureWhileARepoHangs: once one repo has a
// worktree, a repo that got none is stored as Failed though a third still
// hangs, whether it failed before that worktree was made or after.
func TestGroupDispatchStoresAFailureWhileARepoHangs(t *testing.T) {
	for _, failsFirst := range []bool{true, false} {
		name := "it fails after the first worktree"
		if failsFirst {
			name = "it fails before the first worktree"
		}
		t.Run(name, func(t *testing.T) {
			f := newGroupFixture(t, "web", "docs")
			cause := errors.New("no name")
			f.ws.branchErr["web"] = cause
			// until waits for a session of repo that ok accepts.
			until := func(problem, repo string, ok func(store.Session) bool) {
				for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
					ss, err := f.st.ProjectSessions(ctx, "demo")
					if err == nil && slices.ContainsFunc(ss, func(s store.Session) bool { return s.Repo == repo && ok(s) }) {
						return
					}
					if time.Now().After(deadline) {
						t.Errorf("%s while acme/docs hung", problem)
						return
					}
				}
			}
			webAsked := make(chan struct{})
			f.ws.onBranch = func(repo string) {
				if repo != "web" {
					return
				}
				if !failsFirst {
					until("acme/demo didn't start", "acme/demo", func(s store.Session) bool { return s.TmuxTarget != "" })
				}
				close(webAsked)
			}
			f.ws.onCreate = func(repo string) {
				switch {
				case repo == "docs":
					until("acme/web wasn't stored as Failed", "acme/web", func(s store.Session) bool {
						return s.State == StateName(rules.Failed) && strings.Contains(s.LastOutput, cause.Error())
					})
				case failsFirst:
					<-webAsked
					if ss, err := f.st.ProjectSessions(ctx, "demo"); err != nil || len(ss) != 0 {
						t.Errorf("%d sessions stored before any repo had a worktree, %v", len(ss), err)
					}
				}
			}
			out, err := f.d.Dispatch(ctx, f.all())
			if !errors.Is(err, cause) || len(out.Repos) != 3 || len(f.sessions()) != 3 {
				t.Fatalf("Dispatch: %v, %+v; want acme/web's error and three sessions", err, out.Repos)
			}
			for i, want := range []rules.Status{working, failed, working} {
				if s := out.Repos[i].Session; statusOf(t, s) != want || s.GroupID != out.GroupID {
					t.Errorf("%s is %v in %q, want %v in %q", s.Repo, statusOf(t, s), s.GroupID, want, out.GroupID)
				}
			}
		})
	}
}
