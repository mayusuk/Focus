package config

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestDirFocusHome(t *testing.T) {
	home := fakeHome(t)
	tests := []struct{ env, want string }{
		{filepath.Join(home, "elsewhere"), filepath.Join(home, "elsewhere")},
		{"~/focus-data", filepath.Join(home, "focus-data")},
	}
	for _, tt := range tests {
		t.Setenv(HomeEnv, tt.env)
		got, err := Dir()
		if err != nil || got != tt.want {
			t.Errorf("FOCUS_HOME=%s: Dir() = %q, %v; want %q", tt.env, got, err, tt.want)
		}
	}

	// A relative FOCUS_HOME is made absolute against the working directory.
	t.Setenv(HomeEnv, "rel")
	got, err := Dir()
	wd, _ := os.Getwd()
	if err != nil || got != filepath.Join(wd, "rel") {
		t.Errorf("FOCUS_HOME=rel: Dir() = %q, %v", got, err)
	}
}

func TestDirDefault(t *testing.T) {
	home := fakeHome(t)
	t.Setenv(HomeEnv, "")
	xdg := filepath.Join(home, "xdg")
	t.Setenv("XDG_CONFIG_HOME", xdg)
	got, err := Dir()
	if err != nil {
		t.Fatal(err)
	}
	var want string
	switch runtime.GOOS {
	case "darwin":
		want = filepath.Join(home, "Library", "Application Support", "Focus")
	case "windows":
		t.Skip("not a supported platform yet")
	default:
		want = filepath.Join(xdg, "focus")
	}
	if got != want {
		t.Errorf("Dir() = %q, want %q", got, want)
	}
	if _, err := os.Stat(got); !os.IsNotExist(err) {
		t.Errorf("Dir() created %s, or it was already there: %v", got, err)
	}
}

func TestPaths(t *testing.T) {
	p := Paths{Dir: "/data"}
	for got, want := range map[string]string{
		p.Config():            "/data/config.toml",
		p.Workflows():         "/data/workflows",
		p.Workflow("ship-it"): "/data/workflows/ship-it.md",
		p.DB():                "/data/focus.db",
		p.Worktrees():         "/data/worktrees",
		p.Log():               "/data/focus.log",
		p.NotifyLog():         "/data/notify.log",
	} {
		if got != filepath.FromSlash(want) {
			t.Errorf("got %q, want %q", got, want)
		}
	}

	home := fakeHome(t)
	t.Setenv(HomeEnv, filepath.Join(home, "fh"))
	dp, err := DefaultPaths()
	if err != nil || dp.Dir != filepath.Join(home, "fh") {
		t.Errorf("DefaultPaths() = %+v, %v", dp, err)
	}
}

// TestNotifyGroup: the default data directory's group is "focus", also when
// FOCUS_HOME names it, as a notification's click does. Any other has its own.
func TestNotifyGroup(t *testing.T) {
	home := fakeHome(t)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv(HomeEnv, "")
	def, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv(HomeEnv, def.Dir)
	named, err := DefaultPaths()
	if err != nil {
		t.Fatal(err)
	}
	if a, b := def.NotifyGroup(), named.NotifyGroup(); a != "focus" || b != "focus" {
		t.Errorf("the default directory's group is %q, and %q through FOCUS_HOME; want focus", a, b)
	}
	one, two := Paths{Dir: filepath.Join(home, "one")}, Paths{Dir: filepath.Join(home, "two")}
	a, b := one.NotifyGroup(), two.NotifyGroup()
	if a == b || !strings.HasPrefix(a, "focus-") || !strings.HasPrefix(b, "focus-") {
		t.Errorf("groups %q and %q, want two of their own", a, b)
	}
	if again := (Paths{Dir: one.Dir + "/"}).NotifyGroup(); again != a {
		t.Errorf("the same directory gives %q, then %q", a, again)
	}
}

func TestHost(t *testing.T) {
	if Host != "this Mac" {
		t.Errorf("Host = %q", Host)
	}
}
