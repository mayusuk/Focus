package terminal

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
)

// call is one command a fakeRun was asked to run.
type call struct {
	Name string
	Args []string
}

// script splits an osascript call's arguments into its -e lines and argv.
func (c call) script() (lines, argv []string) {
	i := 0
	for i+1 < len(c.Args) && c.Args[i] == "-e" {
		lines = append(lines, c.Args[i+1])
		i += 2
	}
	return lines, c.Args[i:]
}

// fakeRun records calls and answers them with reply.
type fakeRun struct {
	mu    sync.Mutex
	calls []call
	reply func(c call) (string, error)
}

func (f *fakeRun) run(ctx context.Context, name string, args ...string) (string, error) {
	c := call{Name: name, Args: slices.Clone(args)}
	f.mu.Lock()
	f.calls = append(f.calls, c)
	f.mu.Unlock()
	if f.reply == nil {
		return "", nil
	}
	return f.reply(c)
}

func (f *fakeRun) osascriptCalls() []call {
	var out []call
	for _, c := range f.calls {
		if c.Name == "osascript" {
			out = append(out, c)
		}
	}
	return out
}

// denied is osascript failing as it does when macOS refuses Automation.
func denied(app string) error {
	return &CommandError{Name: "osascript", Err: errors.New("exit status 1"),
		Stderr: "0:85: execution error: Not authorized to send Apple events to " + app + ". (-1743)\n"}
}

// mac returns a Mac with the fake runner, and iTerm2 installed or not.
func mac(f *fakeRun, configured string, iterm bool) *Mac {
	return &Mac{
		Configured: configured,
		Run:        f.run,
		Home:       "/Users/dev",
		Exists: func(p string) bool {
			return iterm && p == "/Applications/iTerm.app"
		},
	}
}

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// assertValuesOnlyInArgv checks that no script line holds any of values
// and that argv is want.
func assertValuesOnlyInArgv(t *testing.T, c call, wantScript, wantArgv []string, values ...string) {
	t.Helper()
	lines, argv := c.script()
	if !slices.Equal(lines, wantScript) {
		t.Errorf("script lines =\n%s\nwant\n%s", strings.Join(lines, "\n"), strings.Join(wantScript, "\n"))
	}
	if !slices.Equal(argv, wantArgv) {
		t.Errorf("argv = %q, want %q", argv, wantArgv)
	}
	for _, l := range lines {
		for _, v := range values {
			if strings.Contains(l, v) {
				t.Errorf("script line %q holds the value %q", l, v)
			}
		}
	}
}
