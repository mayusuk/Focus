package notify

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent/hookfile"
)

// patient keeps a slow machine from failing the tests that aren't about the
// time limit.
var patient = System{Timeout: time.Minute}

// stubPath makes PATH a new, empty folder and returns it.
func stubPath(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	return dir
}

// writeStub writes a shell script that stands in for a program.
func writeStub(t *testing.T, path, script string) {
	t.Helper()
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"+script+"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
}

// recorder writes a stub in dir that records its arguments, and returns a
// function that reads them back: nil when the stub never ran.
func recorder(t *testing.T, dir, name string) func() []string {
	t.Helper()
	log := filepath.Join(t.TempDir(), "argv")
	writeStub(t, filepath.Join(dir, name), `printf '%s\0' "$@" >> `+hookfile.ShellQuote(log))
	return func() []string {
		t.Helper()
		b, err := os.ReadFile(log)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			t.Fatal(err)
		}
		return strings.Split(strings.TrimSuffix(string(b), "\x00"), "\x00")
	}
}

func TestNotifyRunsTerminalNotifier(t *testing.T) {
	dir := stubPath(t)
	argv := recorder(t, dir, TerminalNotifier)
	fallback := recorder(t, dir, AppleScript)

	body := "Which \"port\"?\n$(rm -rf) `x` 'y' é"
	if err := patient.Notify("focus", "shop · #12 Fix login", body, "env A=b focus open s1"); err != nil {
		t.Fatal(err)
	}
	want := []string{
		"-group", "focus",
		"-title", "shop · #12 Fix login",
		"-message", body,
		"-execute", "env A=b focus open s1",
	}
	got := argv()
	if !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
	for _, flag := range []string{"-ignoreDnD", "-sender", "-activate"} {
		if slices.Contains(got, flag) {
			t.Errorf("argv has %s: %q", flag, got)
		}
	}
	if got := fallback(); got != nil {
		t.Errorf("osascript ran too, with %q", got)
	}
}

func TestNotifyLeavesOutAnEmptyGroupAndClick(t *testing.T) {
	argv := recorder(t, stubPath(t), TerminalNotifier)
	if err := patient.Notify("", "Title", "Body", ""); err != nil {
		t.Fatal(err)
	}
	if got, want := argv(), []string{"-title", "Title", "-message", "Body"}; !slices.Equal(got, want) {
		t.Errorf("argv = %q, want %q", got, want)
	}
}

// Every value that NSUserDefaults would drop or not read as a string gets a
// backslash, which terminal-notifier strips again.
func TestNotifyEscapesLeadingCharacters(t *testing.T) {
	for _, tc := range []struct {
		text    string
		escaped bool
	}{
		{"-rf is a flag", true},
		{"-", true},
		{"--", true},
		{"[y/n]?", true},
		{`\n is a newline`, true},
		{`\\server`, true},
		{"(a, b)", true},
		{"{a = b;}", true},
		{"<ab>", true},
		{`"quoted" text`, true},
		{"  (a)", true},
		{"plain - [text] (here)", false},
		{" plain", false},
		{"'single'", false},
		{"émoji 🎉", false},
		{"", false},
	} {
		t.Run(tc.text, func(t *testing.T) {
			argv := recorder(t, stubPath(t), TerminalNotifier)
			if err := patient.Notify(tc.text, tc.text, tc.text, tc.text); err != nil {
				t.Fatal(err)
			}
			want := tc.text
			if tc.escaped {
				want = `\` + tc.text
			}
			got := argv()
			for i := 1; i < len(got); i += 2 {
				if got[i] != want {
					t.Errorf("%s = %q, want %q", got[i-1], got[i], want)
				}
				if shown := strings.TrimPrefix(got[i], `\`); shown != tc.text {
					t.Errorf("%s shows as %q, want %q", got[i-1], shown, tc.text)
				}
			}
		})
	}
}

func TestNotifyFallsBackToAppleScript(t *testing.T) {
	argv := recorder(t, stubPath(t), AppleScript)

	title, body := `-title" & (do shell script "id") & "`, `\ it's "here" [1]`
	if err := patient.Notify("focus", title, body, "focus open s1"); err != nil {
		t.Fatalf("the fallback is not an error, got %v", err)
	}
	got := argv()
	split := slices.Index(got, "--")
	if split < 0 {
		t.Fatalf(`argv has no "--": %q`, got)
	}
	if text := got[split+1:]; !slices.Equal(text, []string{title, body}) {
		t.Errorf("text = %q, want %q", text, []string{title, body})
	}
	want := []string{
		"-e", "on run argv",
		"-e", "display notification (item 2 of argv) with title (item 1 of argv)",
		"-e", "end run",
	}
	if script := got[:split]; !slices.Equal(script, want) {
		t.Errorf("script = %q, want %q", script, want)
	}
}

func TestAvailable(t *testing.T) {
	dir := stubPath(t)
	if tool, err := (System{}).Available(); err == nil {
		t.Errorf("with neither tool, Available = %+v, want an error", tool)
	}
	if err := patient.Notify("g", "t", "b", ""); err == nil {
		t.Error("with neither tool, Notify returned no error")
	}

	recorder(t, dir, AppleScript)
	tool, err := System{}.Available()
	if want := (Tool{Name: AppleScript, Path: filepath.Join(dir, AppleScript)}); err != nil || tool != want {
		t.Errorf("Available = %+v, %v, want %+v", tool, err, want)
	}
	if !tool.Fallback() {
		t.Error("osascript is not reported as the fallback")
	}

	recorder(t, dir, TerminalNotifier)
	tool, err = System{}.Available()
	if want := (Tool{Name: TerminalNotifier, Path: filepath.Join(dir, TerminalNotifier)}); err != nil || tool != want {
		t.Errorf("Available = %+v, %v, want %+v", tool, err, want)
	}
	if tool.Fallback() {
		t.Error("terminal-notifier is reported as the fallback")
	}
}

// A failing terminal-notifier is an error that says why, and doesn't use the
// fallback, which is only for a missing one.
func TestNotifyReportsAFailure(t *testing.T) {
	dir := stubPath(t)
	writeStub(t, filepath.Join(dir, TerminalNotifier), "echo 'not allowed' >&2; exit 3")
	fallback := recorder(t, dir, AppleScript)

	err := patient.Notify("g", "t", "b", "")
	if err == nil {
		t.Fatal("no error")
	}
	for _, want := range []string{TerminalNotifier, "exit status 3", "not allowed"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not say %q", err, want)
		}
	}
	if got := fallback(); got != nil {
		t.Errorf("osascript ran, with %q", got)
	}
}

func TestNotifyGivesUpWithinTheBound(t *testing.T) {
	if DefaultTimeout != 2*time.Second {
		t.Errorf("DefaultTimeout = %v, want 2s (plan decision 11)", DefaultTimeout)
	}
	for name, script := range map[string]string{
		"tool sleeps": "exec /bin/sleep 20",
		// The sleep outlives the killed shell and keeps its stderr open.
		"child sleeps": "/bin/sleep 20; exit 0",
	} {
		t.Run(name, func(t *testing.T) {
			writeStub(t, filepath.Join(stubPath(t), TerminalNotifier), script)
			s := System{Timeout: 4 * time.Second}
			start := time.Now()
			err := s.Notify("g", "t", "b", "")
			if took := time.Since(start); took > s.Timeout {
				t.Errorf("took %v, over the %v bound", took, s.Timeout)
			}
			if !errors.Is(err, context.DeadlineExceeded) {
				t.Errorf("err = %v, want a deadline error", err)
			}
		})
	}
}

// A tool that posted and exited 0 has succeeded, whatever it left running.
func TestNotifyIgnoresAChildLeftBehind(t *testing.T) {
	writeStub(t, filepath.Join(stubPath(t), TerminalNotifier), "/bin/sleep 20 &\nexit 0")
	if err := (System{Timeout: 5 * time.Second}).Notify("g", "t", "b", ""); err != nil {
		t.Error(err)
	}
}
