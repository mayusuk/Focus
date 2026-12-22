package claude

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
)

// fakeRun answers each command line from a table; any other command fails
// the test.
type fakeResult struct {
	out string
	err error
}

func fakeRun(t *testing.T, results map[string]fakeResult) Runner {
	return func(ctx context.Context, name string, args ...string) ([]byte, error) {
		line := strings.Join(append([]string{name}, args...), " ")
		r, ok := results[line]
		if !ok {
			t.Errorf("unexpected command %q", line)
			return nil, errors.New("unexpected command")
		}
		return []byte(r.out), r.err
	}
}

// exitError is an *exec.ExitError with the given status, from a real
// process, since its fields can't be set from outside os/exec.
func exitError(t *testing.T, status int) error {
	t.Helper()
	err := exec.Command("sh", "-c", fmt.Sprintf("exit %d", status)).Run()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("sh exit %d gave %v", status, err)
	}
	return err
}

const (
	loggedIn  = `{"loggedIn": true, "authMethod": "claude.ai", "apiProvider": "firstParty"}`
	loggedOut = `{"loggedIn": false, "authMethod": "none", "apiProvider": "firstParty", "loginExpiresAt": null}`
)

// checkDriver is a driver with Focus's hooks installed or not.
func checkDriver(t *testing.T, hooks bool, results map[string]fakeResult) *Driver {
	t.Helper()
	d := testDriver(t, nil)
	if hooks {
		apply(t, d.HookPatch(focusBin))
	}
	d.Models = []string{"claude-opus-5-5", "sonnet"}
	d.Run = fakeRun(t, results)
	return d
}

func messages(st []string) string { return strings.Join(st, " | ") }

func TestCheckInstalledAndReady(t *testing.T) {
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version":          {out: "2.1.353 (Claude Code)\n"},
		"claude auth status --json": {out: loggedIn},
	})
	st, err := d.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.Version != "2.1.353" || !st.LoggedIn || !st.HooksInstalled || len(st.Problems) != 0 {
		t.Errorf("Check = %+v", st)
	}
	if want := []string{"opus", "sonnet", "haiku", "claude-opus-5-5"}; !slices.Equal(st.Models, want) {
		t.Errorf("Models = %q, want %q", st.Models, want)
	}
}

func TestCheckModelsFrom(t *testing.T) {
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version":          {out: "2.1.353 (Claude Code)\n"},
		"claude auth status --json": {out: loggedIn},
	})
	var configured []string
	d.ModelsFrom = func() []string { return configured }
	for _, tc := range []struct {
		name       string
		configured []string
		want       []string
	}{
		{"no config read yet: the aliases only, not Models", nil, []string{"opus", "sonnet", "haiku"}},
		{"the config as read now", []string{"claude-sonnet-4-5", "opus"}, []string{"opus", "sonnet", "haiku", "claude-sonnet-4-5"}},
		{"a later read replaces it", []string{"claude-haiku-4-5"}, []string{"opus", "sonnet", "haiku", "claude-haiku-4-5"}},
	} {
		configured = tc.configured
		st, err := d.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !slices.Equal(st.Models, tc.want) {
			t.Errorf("%s: Models = %q, want %q", tc.name, st.Models, tc.want)
		}
	}
}

func TestCheckMissing(t *testing.T) {
	d := checkDriver(t, false, map[string]fakeResult{
		"claude --version": {err: &exec.Error{Name: "claude", Err: exec.ErrNotFound}},
	})
	st, err := d.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if st.Installed || st.LoggedIn || st.Version != "" || st.HooksInstalled {
		t.Errorf("Check = %+v", st)
	}
	if len(st.Problems) != 2 {
		t.Fatalf("problems: %+v, want not installed and no hooks", st.Problems)
	}
	if p := st.Problems[0]; p.Area != agent.AreaInstall || !strings.Contains(p.Message, "not installed") || !strings.Contains(p.Fix, "install") {
		t.Errorf("problem %+v", p)
	}
	if p := st.Problems[1]; p.Area != agent.AreaHooks || !strings.Contains(p.Message, "hooks") || p.Fix != fixHooks {
		t.Errorf("problem %+v", p)
	}
}

func TestCheckLoggedOut(t *testing.T) {
	// claude auth status exits 1 when logged out, with its JSON on stdout.
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version":          {out: "2.1.353 (Claude Code)\n"},
		"claude auth status --json": {out: loggedOut, err: exitError(t, 1)},
	})
	st, err := d.Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.LoggedIn || !st.HooksInstalled {
		t.Errorf("Check = %+v", st)
	}
	if len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaLogin || st.Problems[0].Warning ||
		st.Problems[0].Message != "Claude Code is not logged in" || st.Problems[0].Fix != "Run `claude` once and log in" {
		t.Errorf("problems: %+v", st.Problems)
	}
}

func TestCheckLoginUnknown(t *testing.T) {
	// An older claude without `auth status`.
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version":          {out: "1.0.0 (Claude Code)\n"},
		"claude auth status --json": {err: exitError(t, 1)},
	})
	st, _ := d.Check(context.Background())
	if st.LoggedIn || len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaLogin || !st.Problems[0].Warning ||
		!strings.Contains(st.Problems[0].Message, "couldn't tell") ||
		!strings.Contains(st.Problems[0].Fix, "claude update") {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckVersionFails(t *testing.T) {
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version":          {err: exitError(t, 3)},
		"claude auth status --json": {out: loggedIn},
	})
	st, _ := d.Check(context.Background())
	if !st.Installed || !st.LoggedIn || len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaInstall || !st.Problems[0].Warning ||
		!strings.Contains(st.Problems[0].Message, "exit status 3") {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckHooksProblems(t *testing.T) {
	results := map[string]fakeResult{
		"claude --version":          {out: "2.1.353 (Claude Code)\n"},
		"claude auth status --json": {out: loggedIn},
	}
	// Hooks for another focus binary count as missing: they must point at
	// this one, and the problem names the one they run, so a focus that
	// moved is caught.
	d := checkDriver(t, true, results)
	d.FocusBin = "/usr/local/bin/focus"
	st, _ := d.Check(context.Background())
	want := "Focus's hooks in " + d.SettingsFile + " run " + focusBin + ", not this focus (/usr/local/bin/focus)"
	if st.HooksInstalled || messages(problemMessages(st.Problems)) != want ||
		st.Problems[0].Area != agent.AreaHooks || !strings.Contains(st.Problems[0].Fix, "focus hooks install") {
		t.Errorf("Check = %+v, want the problem %q", st, want)
	}

	// Only some of the hooks: one event's entry is gone.
	d = checkDriver(t, true, results)
	settings, err := os.ReadFile(d.SettingsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.SettingsFile, bytes.Replace(settings, []byte(`"Stop":`), []byte(`"Stopped":`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || messages(problemMessages(st.Problems)) != "Focus's hooks are not all in "+d.SettingsFile {
		t.Errorf("Check = %+v", st)
	}

	// A settings file Focus can't read.
	d = checkDriver(t, false, results)
	if err := os.MkdirAll(filepath.Dir(d.SettingsFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.SettingsFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || len(st.Problems) != 1 || !strings.Contains(st.Problems[0].Fix, "Fix the JSON") {
		t.Errorf("Check = %+v", st)
	}

	// No focus path to look for.
	d = checkDriver(t, true, results)
	d.FocusBin = ""
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || len(st.Problems) != 1 || !st.Problems[0].Warning {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckCancelled(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	d := checkDriver(t, true, map[string]fakeResult{
		"claude --version": {err: context.Canceled},
	})
	if _, err := d.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Check = %v, want context.Canceled", err)
	}
}

func problemMessages(ps []agent.Problem) []string {
	var ms []string
	for _, p := range ps {
		ms = append(ms, p.Message)
	}
	return ms
}

func TestInstalled(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"there":       {nil, true},
		"fails":       {errors.New("exit status 3"), true},
		"runs out":    {context.DeadlineExceeded, true},
		"not on PATH": {&exec.Error{Name: "claude", Err: exec.ErrNotFound}, false},
	} {
		t.Run(name, func(t *testing.T) {
			d := &Driver{Run: func(context.Context, string, ...string) ([]byte, error) { return nil, tc.err }}
			if got := d.Installed(context.Background()); got != tc.want {
				t.Errorf("Installed = %v, want %v", got, tc.want)
			}
		})
	}
}

// A CLI that answers and exits 0 has succeeded, even if a child it left behind,
// such as an update check, still holds the output open; one that fails has not.
func TestExecRunnerLeavesAChildBehind(t *testing.T) {
	start := time.Now()
	out, err := ExecRunner(context.Background(), "sh", "-c", "echo '2.1.353 (Claude Code)'; sleep 20 & exit 0")
	if err != nil || string(out) != "2.1.353 (Claude Code)\n" {
		t.Errorf("ExecRunner = %q, %v; want the answer and no error", out, err)
	}
	var exit *exec.ExitError
	if _, err = ExecRunner(context.Background(), "sh", "-c", "sleep 20 & exit 3"); !errors.As(err, &exit) || exit.ExitCode() != 3 {
		t.Errorf("ExecRunner = %v, want exit status 3", err)
	}
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("ExecRunner took %v, want it not to wait for the children", took)
	}
}

// A wrapper's child can hold the output open after the wrapper is killed; the
// runner must still return soon after its context ends.
func TestExecRunnerEndsWithItsContext(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	start := time.Now()
	_, err := ExecRunner(ctx, "sh", "-c", "sleep 20 & wait")
	if took := time.Since(start); err == nil || took > 10*time.Second {
		t.Errorf("ExecRunner = %v after %v, want an error soon after its context ended", err, took)
	}
}
