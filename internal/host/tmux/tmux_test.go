package tmux

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"

	"github.com/mayusuk/focus/internal/host"
)

func TestParseVersion(t *testing.T) {
	for in, want := range map[string]Version{
		"tmux 3.3":       {3, 3, ""},
		"tmux 3.3a\n":    {3, 3, "a"},
		"tmux 3.5a":      {3, 5, "a"},
		"tmux 3.6":       {3, 6, ""},
		"tmux next-3.7":  {3, 7, ""},
		"tmux 10.0":      {10, 0, ""},
		"  tmux 3.4  \n": {3, 4, ""},
	} {
		got, err := ParseVersion(in)
		if err != nil || got != want {
			t.Errorf("ParseVersion(%q) = %+v, %v; want %+v", in, got, err, want)
		}
	}
	for _, in := range []string{"", "tmux", "tmux master", "tmux openbsd-7.4", "screen 4.9", "tmux 3"} {
		if got, err := ParseVersion(in); err == nil {
			t.Errorf("ParseVersion(%q) = %+v, want an error", in, got)
		}
	}
}

func TestVersionSupported(t *testing.T) {
	for v, want := range map[Version]bool{
		{2, 9, "a"}: false,
		{3, 2, "a"}: false,
		{3, 3, ""}:  true,
		{3, 3, "a"}: true,
		{3, 5, "a"}: true,
		{4, 0, ""}:  true,
	} {
		if got := v.Supported(); got != want {
			t.Errorf("%v.Supported() = %v, want %v", v, got, want)
		}
	}
	if got := (Version{3, 5, "a"}).String(); got != "3.5a" {
		t.Errorf("String() = %q, want 3.5a", got)
	}
}

func TestSocketName(t *testing.T) {
	a := SocketName("/Users/dev/Library/Application Support/Focus")
	if a != SocketName("/Users/dev/Library/Application Support/Focus/") {
		t.Error("SocketName differs for the same directory with a trailing slash")
	}
	if a == SocketName("/tmp/focus-test") {
		t.Error("SocketName is the same for two directories")
	}
	if !regexp.MustCompile(`^focus-[0-9a-f]{12}$`).MatchString(a) {
		t.Errorf("SocketName = %q, want focus- and 12 hex digits", a)
	}
}

func TestNewWritesTheConfig(t *testing.T) {
	path := filepath.Join(t.TempDir(), "data", "tmux.conf")
	s, err := New("focus-unit", path, defaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := RenderConfig(defaultSettings())
	if string(got) != want {
		t.Error("the config file is not the rendered config")
	}
	if s.Socket() != "focus-unit" || s.ConfigPath() != path || s.Where() != "this Mac" {
		t.Errorf("Socket, ConfigPath, Where = %q, %q, %q", s.Socket(), s.ConfigPath(), s.Where())
	}
	cmd := s.command("list-sessions")
	if want := []string{"tmux", "-L", "focus-unit", "-f", path, "list-sessions"}; strings.Join(cmd.Args, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("command args = %q, want %q", cmd.Args, want)
	}
	for _, kv := range cmd.Env {
		if strings.HasPrefix(kv, "TMUX=") || strings.HasPrefix(kv, "TMUX_PANE=") {
			t.Errorf("tmux command environment holds %s", kv)
		}
	}

	// Rewriting replaces the file.
	other := defaultSettings()
	other.DetachWindowMS = 900
	if _, err := New("focus-unit", path, other); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(path); !strings.Contains(string(got), "repeat-time 900\n") {
		t.Error("New did not rewrite the config")
	}
	entries, _ := os.ReadDir(filepath.Dir(path))
	if len(entries) != 1 {
		t.Errorf("the config's folder holds %d entries, want only tmux.conf", len(entries))
	}
}

func TestForDataDir(t *testing.T) {
	dir := t.TempDir()
	s, err := ForDataDir(dir, defaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	if s.Socket() != SocketName(dir) || s.ConfigPath() != filepath.Join(dir, "tmux.conf") {
		t.Errorf("Socket, ConfigPath = %q, %q", s.Socket(), s.ConfigPath())
	}
}

func TestNewRefuses(t *testing.T) {
	path := filepath.Join(t.TempDir(), "tmux.conf")
	for _, socket := range []string{"", "a/b"} {
		if _, err := New(socket, path, defaultSettings()); err == nil {
			t.Errorf("New(%q) succeeded, want an error", socket)
		}
	}
	bad := defaultSettings()
	bad.DetachKey = "nope"
	if _, err := New("focus-unit", path, bad); err == nil {
		t.Error("New with an unknown detach key succeeded")
	}
	if _, err := os.Stat(path); !errors.Is(err, os.ErrNotExist) {
		t.Error("New wrote a config it could not render")
	}
}

// Start checks its arguments before it runs tmux, so these need no tmux.
func TestStartRefuses(t *testing.T) {
	s, err := New("focus-unit-never-started", filepath.Join(t.TempDir(), "tmux.conf"), defaultSettings())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name string
		id   string
		argv []string
		env  map[string]string
	}{
		{"empty id", "", []string{"true"}, nil},
		{"colon in id", "a:b", []string{"true"}, nil},
		{"dot in id", "a.b", []string{"true"}, nil},
		{"space in id", "a b", []string{"true"}, nil},
		{"no command", "s1", nil, nil},
		{"empty command", "s1", []string{""}, nil},
		{"dash command", "s1", []string{"-x"}, nil},
		{"empty env name", "s1", []string{"true"}, map[string]string{"": "x"}},
		{"= in env name", "s1", []string{"true"}, map[string]string{"A=B": "x"}},
	} {
		if _, err := s.Start(tc.id, t.TempDir(), tc.argv, tc.env); err == nil {
			t.Errorf("%s: Start succeeded, want an error", tc.name)
		}
	}
}

func TestTargets(t *testing.T) {
	if got := sessionTarget(host.Target("s1")); got != "=s1" {
		t.Errorf("sessionTarget = %q", got)
	}
	if got := paneTarget(host.Target("s1")); got != "=s1:" {
		t.Errorf("paneTarget = %q", got)
	}
}

func TestIsMissing(t *testing.T) {
	exitErr := exec.Command("/bin/sh", "-c", "exit 1").Run()
	var ee *exec.ExitError
	if !errors.As(exitErr, &ee) {
		t.Fatalf("sh exit 1 gave %v, want an ExitError", exitErr)
	}
	for out, want := range map[string]bool{
		"can't find session: =s1":                            true,
		"can't find pane: =s1:":                              true,
		"can't find window: 1":                               true,
		"no server running on /private/tmp/tmux-501/focus-x": true,
		"error connecting to /private/tmp/tmux-501/focus-x (No such file or directory)": true,
		"error connecting to /private/tmp/tmux-501/focus-x (Permission denied)":         false,
		"open terminal failed: not a terminal":                                          false,
		"":                                                                              false,
	} {
		err := &tmuxError{args: []string{"display-message"}, err: exitErr, output: out}
		if got := isMissing(err); got != want {
			t.Errorf("isMissing(%q) = %v, want %v", out, got, want)
		}
	}
	// tmux that could not run at all is never a missing session.
	notRun := &tmuxError{err: exec.ErrNotFound, output: "can't find session"}
	if isMissing(notRun) || isMissing(errors.New("can't find session")) {
		t.Error("isMissing is true for an error that is not tmux exiting")
	}
}

func TestParsePaneState(t *testing.T) {
	tg := host.Target("s1")
	for out, want := range map[string]paneState{
		"s1:0::\n":     {},
		"s1:0::":       {},
		"s1:1:0:\n":    {dead: true, status: "0"},
		"s1:1:3:\n":    {dead: true, status: "3"},
		"s1:1::kill\n": {dead: true, signal: "kill"},
		"s1:1::9\r\n":  {dead: true, signal: "9"},
		"s1:1::\n":     {dead: true},
	} {
		got, err := parsePaneState(tg, out)
		if err != nil || got != want {
			t.Errorf("parsePaneState(%q) = %+v, %v; want %+v", out, got, err, want)
		}
	}

	// A session the running server doesn't have: display-message exits 0
	// with every field empty, as tmux 3.8a does on CI. Another session's
	// name is never taken for s1's.
	for _, out := range []string{":::\n", ":::", "s10:0::\n", "s:1:0:\n", "other:1::kill\n"} {
		_, err := parsePaneState(tg, out)
		if !errors.Is(err, errNoPane) || !isMissing(err) {
			t.Errorf("parsePaneState(%q) error = %v; want a missing session", out, err)
		}
	}

	for _, out := range []string{"", "\n", "s1:0:\n", "s1:1:0::\n", "0::"} {
		_, err := parsePaneState(tg, out)
		if err == nil || isMissing(err) {
			t.Errorf("parsePaneState(%q) error = %v; want a format error, not a missing session", out, err)
		}
	}
}

func TestParseSignal(t *testing.T) {
	for in, want := range map[string]syscall.Signal{
		"9":       syscall.SIGKILL, // tmux without sys_signame, as on Linux
		"kill":    syscall.SIGKILL, // Homebrew's tmux on macOS
		"KILL":    syscall.SIGKILL,
		"SIGKILL": syscall.SIGKILL,
		"int":     syscall.SIGINT,
		"term":    syscall.SIGTERM,
		"hup":     syscall.SIGHUP,
		"segv":    syscall.SIGSEGV,
		"abrt":    syscall.SIGABRT,
		"15":      syscall.SIGTERM,
	} {
		got, err := ParseSignal(in)
		if err != nil || got != int(want) {
			t.Errorf("ParseSignal(%q) = %d, %v; want %d", in, got, err, int(want))
		}
	}
	for _, in := range []string{"", "0", "-9", "nosuchsignal", "SIG", "9x"} {
		if got, err := ParseSignal(in); err == nil {
			t.Errorf("ParseSignal(%q) = %d, want an error", in, got)
		}
	}
}

// TestAttachLoadsTheConfig: the server may have started with an older config,
// so Attach loads the current one first. One that can't be loaded doesn't
// stop the attach.
func TestAttachLoadsTheConfig(t *testing.T) {
	for name, script := range map[string]string{
		"loads":    "true",
		"can't be": "case \"$*\" in *source-file*) echo bad config >&2; exit 1;; esac",
	} {
		log := filepath.Join(t.TempDir(), "log")
		bin := filepath.Join(t.TempDir(), "tmux")
		body := "#!/bin/sh\necho \"$*\" >> " + shellQuote(log) + "\n" + script + "\n"
		if err := os.WriteFile(bin, []byte(body), 0o755); err != nil {
			t.Fatal(err)
		}
		s := &Server{socket: "sock", config: "/data [1]/tmux.conf", bin: bin}
		if err := s.Attach("s-1"); err != nil {
			t.Errorf("%s: Attach: %v", name, err)
		}
		got, err := os.ReadFile(log)
		if err != nil {
			t.Fatal(err)
		}
		const pre = "-L sock -f /data [1]/tmux.conf "
		if want := pre + `source-file /data \[1]/tmux.conf` + "\n" + pre + "attach-session -t =s-1\n"; string(got) != want {
			t.Errorf("%s: Attach ran\n%s\nwant\n%s", name, got, want)
		}
	}
}

func TestLastLines(t *testing.T) {
	for _, tc := range []struct {
		in   string
		n    int
		want string
	}{
		{"a\nb\nc\n", 2, "b\nc"},
		{"a  \nb\t \nc   \n\n\n   \n", 5, "a\nb\t\nc"},
		{"one\n", 3, "one"},
		{"\n\n\n", 2, ""},
		{"x\n\ny\n", 3, "x\n\ny"},
	} {
		if got := lastLines(tc.in, tc.n); got != tc.want {
			t.Errorf("lastLines(%q, %d) = %q, want %q", tc.in, tc.n, got, tc.want)
		}
	}
}
