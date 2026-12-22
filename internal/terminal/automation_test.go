package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// answers replies to launchctl with manager, and to osascript with out and
// err.
func answers(manager, out string, err error) *fakeRun {
	return &fakeRun{reply: func(c call) (string, error) {
		if c.Name == "launchctl" {
			return manager + "\n", nil
		}
		return out, err
	}}
}

func TestCheckAutomation(t *testing.T) {
	for _, tc := range []struct {
		name       string
		configured string
		iterm      bool
		out        string
		err        error
		script     []string
		app        string
		want       error // nil: allowed
	}{
		{"iTerm2 allowed", ConfigITerm2, true, "2\n", nil, countITermScript, "iTerm2", nil},
		{"Terminal.app allowed", ConfigTerminal, true, "0\n", nil, countTerminalScript, "Terminal.app", nil},
		{"iTerm2 missing, so Terminal.app", ConfigITerm2, false, "1\n", nil, countTerminalScript, "Terminal.app", nil},
		{"iTerm2 denied", ConfigITerm2, true, "", denied("iTerm"), countITermScript, "iTerm2", ErrAutomationDenied},
		{"Terminal.app denied", ConfigTerminal, false, "", denied("Terminal"), countTerminalScript, "Terminal.app", ErrAutomationDenied},
		{"not running", ConfigITerm2, true, "not running\n", nil, countITermScript, "iTerm2", ErrNotRunning},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := answers(guiManager, tc.out, tc.err)
			var asked []string
			err := mac(f, tc.configured, tc.iterm).CheckAutomation(context.Background(), func(app string) {
				if n := len(f.osascriptCalls()); n != 0 {
					t.Errorf("told of the prompt after %d scripts ran, want before", n)
				}
				asked = append(asked, app)
			})
			if !errors.Is(err, tc.want) {
				t.Errorf("CheckAutomation = %v, want %v", err, tc.want)
			}
			if !slices.Equal(asked, []string{tc.app}) {
				t.Errorf("told of a prompt for %q, want %q once", asked, tc.app)
			}
			calls := f.osascriptCalls()
			if len(calls) != 1 {
				t.Fatalf("ran osascript %d times, want once", len(calls))
			}
			assertValuesOnlyInArgv(t, calls[0], tc.script, nil)
			if name := mac(f, tc.configured, tc.iterm).OpenAppName(); name != tc.app {
				t.Errorf("OpenAppName = %q, want %q", name, tc.app)
			}
		})
	}
}

// Another failure of the script is neither a refusal nor a skip.
func TestCheckAutomationOtherFailure(t *testing.T) {
	f := answers(guiManager, "", &CommandError{Name: "osascript", Err: errors.New("exit status 1"), Stderr: "Terminal got an error. (-600)"})
	err := mac(f, ConfigTerminal, false).CheckAutomation(context.Background(), nil)
	if err == nil || !strings.Contains(err.Error(), "(-600)") {
		t.Errorf("CheckAutomation = %v, want osascript's message", err)
	}
	for _, not := range []error{ErrAutomationDenied, ErrNoGUISession, ErrNotRunning} {
		if errors.Is(err, not) {
			t.Errorf("CheckAutomation = %v, want it not to be %v", err, not)
		}
	}
}

// Without a GUI session, nothing is asked and nothing is said.
func TestCheckAutomationWithoutAGUISession(t *testing.T) {
	for name, reply := range map[string]func(call) (string, error){
		"over SSH":     func(call) (string, error) { return "Background\n", nil },
		"a daemon":     func(call) (string, error) { return "System\n", nil },
		"no launchctl": func(call) (string, error) { return "", &CommandError{Name: "launchctl", Err: errors.New("not found")} },
	} {
		t.Run(name, func(t *testing.T) {
			f := &fakeRun{reply: reply}
			err := mac(f, ConfigTerminal, false).CheckAutomation(context.Background(), func(string) {
				t.Error("said macOS may ask")
			})
			if !errors.Is(err, ErrNoGUISession) {
				t.Errorf("CheckAutomation = %v, want ErrNoGUISession", err)
			}
			if n := len(f.osascriptCalls()); n != 0 {
				t.Errorf("ran osascript %d times, want none", n)
			}
		})
	}
}

// A prompt nobody answers ends with the timeout.
func TestCheckAutomationTimesOut(t *testing.T) {
	m := &Mac{Configured: ConfigTerminal, Timeout: 20 * time.Millisecond, Exists: func(string) bool { return false },
		Run: func(ctx context.Context, name string, _ ...string) (string, error) {
			if name == "launchctl" {
				return guiManager, nil
			}
			<-ctx.Done()
			return "", &CommandError{Name: name, Err: errors.New("signal: killed")}
		}}
	if err := m.CheckAutomation(context.Background(), nil); err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("CheckAutomation = %v, want a timeout", err)
	}
}
