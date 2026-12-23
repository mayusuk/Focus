package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestPlace(t *testing.T) {
	f := newFixture(t, "main")
	tmp := filepath.Dir(f.dev)
	real := func(p string) string {
		r, err := filepath.EvalSymlinks(p)
		if err != nil {
			t.Fatal(err)
		}
		return r
	}
	mkdir := func(p string) string {
		if err := os.MkdirAll(p, 0o755); err != nil {
			t.Fatal(err)
		}
		return p
	}
	dev := real(f.dev)
	linked := filepath.Join(tmp, "linked")
	runGit(t, f.dev, "worktree", "add", "--quiet", "-b", "side", linked)
	detached := filepath.Join(tmp, "detached")
	runGit(t, f.dev, "worktree", "add", "--quiet", "--detach", detached)
	ofBare := filepath.Join(tmp, "of-bare")
	runGit(t, f.origin, "worktree", "add", "--quiet", "-b", "from-bare", ofBare)
	unborn := mkdir(filepath.Join(tmp, "unborn"))
	runGit(t, unborn, "init", "--quiet", "--initial-branch=trunk")
	link := filepath.Join(tmp, "link")
	if err := os.Symlink(f.dev, link); err != nil {
		t.Fatal(err)
	}
	sub := mkdir(filepath.Join(f.dev, "a", "b"))
	before := snapshot(t, f.dev)

	for name, tc := range map[string]struct {
		dir  string
		want Place
	}{
		"the checkout":             {f.dev, Place{dev, dev, "main"}},
		"a subfolder of it":        {sub, Place{dev, dev, "main"}},
		"through a link":           {link, Place{dev, dev, "main"}},
		"a linked worktree":        {linked, Place{real(linked), dev, "side"}},
		"a subfolder of that":      {mkdir(filepath.Join(linked, "a")), Place{real(linked), dev, "side"}},
		"a detached HEAD":          {detached, Place{real(detached), dev, ""}},
		"a bare repo's worktree":   {ofBare, Place{real(ofBare), real(ofBare), "from-bare"}},
		"a branch with no commits": {unborn, Place{real(unborn), real(unborn), "trunk"}},
		"outside git":              {mkdir(filepath.Join(tmp, "plain")), Place{}},
		"inside a git folder":      {filepath.Join(f.dev, ".git"), Place{}},
	} {
		if got, err := f.g.Place(tc.dir); err != nil || got != tc.want {
			t.Errorf("%s: %+v, %v; want %+v", name, got, err, tc.want)
		}
	}
	if after := snapshot(t, f.dev); after != before {
		t.Errorf("the checkout changed:\n%s\nwas:\n%s", after, before)
	}

	if got, err := f.g.Place(filepath.Join(tmp, "missing")); err == nil {
		t.Errorf("a folder that isn't there: %+v, want an error", got)
	}
	if got, err := (&Git{Bin: filepath.Join(tmp, "no-git")}).Place(f.dev); err == nil {
		t.Errorf("without git: %+v, want an error", got)
	}
}
