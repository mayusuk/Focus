package codex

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

// exitError is an *exec.ExitError with the given status and standard error,
// from a real process, since its fields can't be set from outside os/exec.
func exitError(t *testing.T, status int, stderr string) error {
	t.Helper()
	cmd := exec.Command("sh", "-c", fmt.Sprintf("printf '%%s\\n' %q >&2; exit %d", stderr, status))
	_, err := cmd.Output()
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatalf("sh exit %d gave %v", status, err)
	}
	return err
}

// checkDriver is a driver with Focus's hooks installed or not.
func checkDriver(t *testing.T, hooksIn bool, results map[string]fakeResult) *Driver {
	t.Helper()
	d := testDriver(t, nil)
	if hooksIn {
		apply(t, d.HookPatch(focusBin))
	}
	d.Models = []string{"o4-mini", "gpt-5.5"}
	d.Run = fakeRun(t, results)
	return d
}

func problemMessages(ps []agent.Problem) string {
	var ms []string
	for _, p := range ps {
		ms = append(ms, p.Message)
	}
	return strings.Join(ms, " | ")
}

// ready is a Codex of the version that is logged in.
func ready(version string) map[string]fakeResult {
	return map[string]fakeResult{
		"codex --version":    {out: "codex-cli " + version + "\n"},
		"codex login status": {out: ""}, // "Logged in using ChatGPT" goes to stderr
	}
}

func TestCheckInstalledAndReady(t *testing.T) {
	for _, version := range []string{"0.164.0", "0.179.0", "1.0.0", "0.164.0-alpha.4"} {
		d := checkDriver(t, true, ready(version))
		st, err := d.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !st.Installed || st.Version != version || !st.LoggedIn || !st.HooksInstalled || len(st.Problems) != 0 {
			t.Errorf("%s: Check = %+v", version, st)
		}
		want := append(append([]string{}, Models...), "o4-mini")
		if !slices.Equal(st.Models, want) {
			t.Errorf("Models = %q, want the catalog's then the config's new ones %q", st.Models, want)
		}
	}
}

func TestCheckModelsFrom(t *testing.T) {
	d := checkDriver(t, true, ready("0.179.0"))
	var configured []string
	d.ModelsFrom = func() []string { return configured }
	st, _ := d.Check(context.Background())
	if !slices.Equal(st.Models, Models) {
		t.Errorf("no config read yet: Models = %q, want the catalog's only, not Models", st.Models)
	}
	configured = []string{"gpt-oss-120b", "gpt-5.5"}
	st, _ = d.Check(context.Background())
	if want := append(append([]string{}, Models...), "gpt-oss-120b"); !slices.Equal(st.Models, want) {
		t.Errorf("Models = %q, want %q", st.Models, want)
	}
}

func TestCheckMissing(t *testing.T) {
	d := checkDriver(t, false, map[string]fakeResult{
		"codex --version": {err: &exec.Error{Name: "codex", Err: exec.ErrNotFound}},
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
	if p := st.Problems[0]; p.Area != agent.AreaInstall || p.Warning || !strings.Contains(p.Message, "not installed") || p.Fix != fixInstall {
		t.Errorf("problem %+v", p)
	}
	if p := st.Problems[1]; p.Area != agent.AreaHooks || !strings.Contains(p.Message, "hooks") || p.Fix != fixHooks {
		t.Errorf("problem %+v", p)
	}
}

func TestCheckTooOld(t *testing.T) {
	for _, version := range []string{"0.123.0", "0.116.0", "0.123.9", "0.99.1"} {
		d := checkDriver(t, true, ready(version))
		st, err := d.Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		// Installed, so the rest is still checked, but refused with the
		// upgrade.
		if !st.Installed || st.Version != version || !st.LoggedIn || !st.HooksInstalled {
			t.Errorf("%s: Check = %+v", version, st)
		}
		want := "Codex " + version + " is older than 0.124, the first with the hooks Focus needs"
		if len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaInstall || st.Problems[0].Warning ||
			st.Problems[0].Message != want || st.Problems[0].Fix != fixUpgrade {
			t.Errorf("%s: problems %+v, want %q", version, st.Problems, want)
		}
	}
	if !strings.Contains(fixUpgrade, "0.124 or later") || !strings.Contains(fixUpgrade, "npm install -g @openai/codex@latest") {
		t.Errorf("the fix doesn't say how to upgrade: %q", fixUpgrade)
	}
}

// From MinVersion up to AllEventsVersion Codex is ready, with a warning that
// names what its hooks can't tell Focus.
func TestCheckMissingEvents(t *testing.T) {
	const limit = "a usage limit or an expired login"
	for version, unseen := range map[string]string{
		"0.124.0":         "an interrupted turn, " + limit,
		"0.124.0-alpha.2": "an interrupted turn, " + limit,
		"0.149.1":         "an interrupted turn, " + limit,
		"0.150.0":         limit,
		"0.163.0":         limit,
	} {
		st, err := checkDriver(t, true, ready(version)).Check(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !st.Installed || st.Version != version || !st.LoggedIn || !st.HooksInstalled {
			t.Errorf("%s: Check = %+v", version, st)
		}
		want := agent.Problem{Area: agent.AreaInstall, Warning: true, Fix: fixEvents,
			Message: "Codex " + version + " has no hook for " + unseen + ", so Focus shows the session as Working after one"}
		if len(st.Problems) != 1 || st.Problems[0] != want {
			t.Errorf("%s: problems %+v, want %+v", version, st.Problems, want)
		}
	}
	if !strings.Contains(fixEvents, "0.164 or later") {
		t.Errorf("the fix doesn't name the version: %q", fixEvents)
	}
}

func TestCheckVersionUnreadable(t *testing.T) {
	results := ready("")
	results["codex --version"] = fakeResult{out: "codex-cli dev\n"}
	st, _ := checkDriver(t, true, results).Check(context.Background())
	if !st.Installed || st.Version != "" || len(st.Problems) != 1 || !st.Problems[0].Warning ||
		st.Problems[0].Area != agent.AreaInstall || !strings.Contains(st.Problems[0].Message, `"codex-cli dev"`) {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckVersionFails(t *testing.T) {
	results := ready("")
	results["codex --version"] = fakeResult{err: exitError(t, 1, "Error: spawn codex ENOENT")}
	st, _ := checkDriver(t, true, results).Check(context.Background())
	if !st.Installed || !st.LoggedIn || len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaInstall || !st.Problems[0].Warning ||
		!strings.Contains(st.Problems[0].Message, "exit status 1: Error: spawn codex ENOENT") {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckLoggedOut(t *testing.T) {
	// codex login status exits 1 and says "Not logged in" on stderr.
	results := ready("0.179.0")
	results["codex login status"] = fakeResult{err: exitError(t, 1, "Not logged in")}
	st, err := checkDriver(t, true, results).Check(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if !st.Installed || st.LoggedIn || !st.HooksInstalled {
		t.Errorf("Check = %+v", st)
	}
	if len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaLogin || st.Problems[0].Warning ||
		st.Problems[0].Message != "Codex is not logged in" || st.Problems[0].Fix != "Run `codex login`" {
		t.Errorf("problems: %+v", st.Problems)
	}
}

func TestCheckLoginUnknown(t *testing.T) {
	results := ready("0.179.0")
	results["codex login status"] = fakeResult{err: exitError(t, 1, "Error checking login status: keyring locked")}
	st, _ := checkDriver(t, true, results).Check(context.Background())
	if st.LoggedIn || len(st.Problems) != 1 || st.Problems[0].Area != agent.AreaLogin || !st.Problems[0].Warning ||
		!strings.Contains(st.Problems[0].Message, "couldn't tell") || !strings.Contains(st.Problems[0].Message, "keyring locked") ||
		!strings.Contains(st.Problems[0].Fix, "codex login") {
		t.Errorf("Check = %+v", st)
	}
}

func TestCheckHooksProblems(t *testing.T) {
	// Hooks for another focus binary count as missing: they must point at
	// this one, and the problem names the one they run.
	d := checkDriver(t, true, ready("0.179.0"))
	d.FocusBin = "/usr/local/bin/focus"
	st, _ := d.Check(context.Background())
	want := "Focus's hooks in " + d.HooksFile + " run " + focusBin + ", not this focus (/usr/local/bin/focus)"
	if st.HooksInstalled || problemMessages(st.Problems) != want ||
		st.Problems[0].Area != agent.AreaHooks || !strings.Contains(st.Problems[0].Fix, "focus hooks install") {
		t.Errorf("Check = %+v, want the problem %q", st, want)
	}

	// Hooks missing: none at all.
	d = checkDriver(t, false, ready("0.179.0"))
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || problemMessages(st.Problems) != "Focus's hooks are not all in "+d.HooksFile || st.Problems[0].Fix != fixHooks {
		t.Errorf("Check = %+v", st)
	}

	// Only some of the hooks: one event's entry is gone.
	d = checkDriver(t, true, ready("0.179.0"))
	file, err := os.ReadFile(d.HooksFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.HooksFile, bytes.Replace(file, []byte(`"Interrupt":`), []byte(`"Interrupted":`), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || problemMessages(st.Problems) != "Focus's hooks are not all in "+d.HooksFile {
		t.Errorf("Check = %+v", st)
	}

	// A hooks file Focus can't read.
	d = checkDriver(t, false, ready("0.179.0"))
	if err := os.MkdirAll(filepath.Dir(d.HooksFile), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(d.HooksFile, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	st, _ = d.Check(context.Background())
	if st.HooksInstalled || len(st.Problems) != 1 || !strings.Contains(st.Problems[0].Fix, "Fix the JSON") {
		t.Errorf("Check = %+v", st)
	}

	// No focus path to look for.
	d = checkDriver(t, true, ready("0.179.0"))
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
		"codex --version": {err: context.Canceled},
	})
	if _, err := d.Check(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Check = %v, want context.Canceled", err)
	}
}

func TestOlderThan(t *testing.T) {
	for _, tc := range []struct {
		version   string
		older, ok bool
	}{
		{"0.124.0", false, true},
		{"0.124.1", false, true},
		{"0.125.0", false, true},
		{"1.0.0", false, true},
		{"0.123.99", true, true},
		{"0.24.0", true, true},
		{"0.124.0-alpha.1", false, true},
		{"0.124.0+build.5", false, true},
		{"0.124", false, false},
		{"", false, false},
		{"v0.124.0", false, false},
		{"0.x.0", false, false},
	} {
		older, ok := olderThan(tc.version, MinVersion)
		if older != tc.older || ok != tc.ok {
			t.Errorf("olderThan(%q) = %v, %v; want %v, %v", tc.version, older, ok, tc.older, tc.ok)
		}
	}
}

func TestParseVersion(t *testing.T) {
	for out, want := range map[string]string{
		"codex-cli 0.179.0\n":         "0.179.0",
		"codex-cli 0.124.0-alpha.2\n": "0.124.0-alpha.2",
		"0.124.0":                     "0.124.0",
		"codex-cli dev":               "",
		"":                            "",
	} {
		if got := parseVersion([]byte(out)); got != want {
			t.Errorf("parseVersion(%q) = %q, want %q", out, got, want)
		}
	}
}

func TestInstalled(t *testing.T) {
	for name, tc := range map[string]struct {
		err  error
		want bool
	}{
		"there":       {nil, true},
		"fails":       {errors.New("exit status 3"), true},
		"runs out":    {context.DeadlineExceeded, true},
		"not on PATH": {&exec.Error{Name: "codex", Err: exec.ErrNotFound}, false},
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
	out, err := ExecRunner(context.Background(), "sh", "-c", "echo 'codex-cli 0.179.0'; sleep 20 & exit 0")
	if err != nil || string(out) != "codex-cli 0.179.0\n" {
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
