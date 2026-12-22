package main

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// stated is a session of project in a stored state.
func stated(id, project string, st rules.State, archived bool) store.Session {
	return store.Session{ID: id, Project: project, Repo: "acme/" + project,
		State: core.StateName(st), Archived: archived}
}

// runStatus runs focus status in-process and returns its exit code and
// output.
func runStatus(t *testing.T) (int, string, string) {
	t.Helper()
	a, stdout, stderr := testApp("")
	code := a.run([]string{"status"})
	return code, stdout.String(), stderr.String()
}

func TestStatusMissingDataDirectory(t *testing.T) {
	h := newHome(t)
	code, out, errOut := runStatus(t)
	if code != exitOK || out != "Blocked 0 · Review 0\n" || errOut != "" {
		t.Errorf("focus status = %d, %q, stderr %q; want 0, zeros, no stderr", code, out, errOut)
	}
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was created (%v)", err)
	}
}

func TestStatusNoDatabaseYet(t *testing.T) {
	h := newHome(t)
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runStatus(t)
	if code != exitOK || out != "Blocked 0 · Review 0\n" || errOut != "" {
		t.Errorf("focus status = %d, %q, stderr %q; want 0, zeros, no stderr", code, out, errOut)
	}
	if _, err := os.Stat(h.db()); !os.IsNotExist(err) {
		t.Errorf("the database was created (%v)", err)
	}
	if _, err := os.Stat(h.log()); !os.IsNotExist(err) {
		t.Errorf("a success wrote the log (%v)", err)
	}
}

func TestStatusCounts(t *testing.T) {
	for _, tc := range []struct {
		name     string
		sessions []store.Session
		want     string
	}{
		{"empty store", nil, "Blocked 0 · Review 0\n"},
		{"blocked and failed", []store.Session{
			stated("a", "api", rules.Blocked, false),
			stated("b", "web", rules.Blocked, false),
			stated("c", "web", rules.Failed, false),
			stated("d", "web", rules.Working, false),
		}, "Blocked 3 (1 failed) · Review 0\n"},
		{"review across projects, archived left out", []store.Session{
			stated("a", "api", rules.ReadyForReview, false),
			stated("b", "web", rules.ReadyForReview, false),
			stated("c", "web", rules.ReadyForReview, true),
			stated("d", "web", rules.Failed, true),
			stated("e", "web", rules.Stopped, false),
			stated("f", "web", rules.Done, false),
		}, "Blocked 0 · Review 2\n"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHome(t, tc.sessions...)
			if len(tc.sessions) == 0 {
				h.open().Close()
			}
			before := h.changes()
			code, out, errOut := runStatus(t)
			if code != exitOK || out != tc.want || errOut != "" {
				t.Errorf("focus status = %d, %q, stderr %q; want 0, %q, no stderr", code, out, errOut, tc.want)
			}
			if after := h.changes(); after != before {
				t.Errorf("focus status wrote to the store: change counter %d to %d", before, after)
			}
		})
	}
}

func TestStatusUnreadableDatabase(t *testing.T) {
	for _, tc := range []struct {
		name  string
		setup func(t *testing.T, h *home)
		says  string
	}{
		{"not a database", func(t *testing.T, h *home) {
			if err := os.MkdirAll(h.dir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(h.db(), []byte(strings.Repeat("not a database\n", 512)), 0o600); err != nil {
				t.Fatal(err)
			}
		}, "not a database"},
		{"from a newer focus", func(t *testing.T, h *home) {
			h.open().Close()
			b, err := os.ReadFile(h.db())
			if err != nil {
				t.Fatal(err)
			}
			// PRAGMA user_version is the big-endian int at offset 60 of the header.
			b[60], b[61], b[62], b[63] = 0, 0, 0x7f, 0x7f
			if err := os.WriteFile(h.db(), b, 0o600); err != nil {
				t.Fatal(err)
			}
		}, "newer version of Focus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			h := newHome(t)
			tc.setup(t, h)
			code, out, errOut := runStatus(t)
			if code != exitError || out != core.StatusUnavailable+"\n" || errOut != "" {
				t.Errorf("focus status = %d, %q, stderr %q; want 1, %q, no stderr", code, out, errOut, core.StatusUnavailable)
			}
			log, err := os.ReadFile(h.log())
			if err != nil {
				t.Fatalf("no log: %v", err)
			}
			line := string(log)
			if strings.Count(line, "\n") != 1 || !strings.Contains(line, " status took=") ||
				!strings.Contains(line, "error=") || !strings.Contains(line, tc.says) || strings.Contains(line, "session=") {
				t.Errorf("log = %q, want one status line with the error, saying %q", line, tc.says)
			}
		})
	}
}

// notADatabase makes the home's database unreadable.
func notADatabase(t *testing.T, h *home) {
	t.Helper()
	if err := os.MkdirAll(h.dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(h.db(), []byte(strings.Repeat("not a database\n", 512)), 0o600); err != nil {
		t.Fatal(err)
	}
}

// statusAt runs focus status in-process with the clock at now, and returns
// its exit code and stderr.
func statusAt(t *testing.T, now time.Time) (int, string) {
	t.Helper()
	a, _, stderr := testApp("")
	a.now = func() time.Time { return now }
	return a.run([]string{"status"}), stderr.String()
}

// logLines counts the home's log lines, zero when there is no log.
func logLines(t *testing.T, h *home) int {
	t.Helper()
	b, err := os.ReadFile(h.log())
	if os.IsNotExist(err) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	return strings.Count(string(b), "\n")
}

func TestStatusLogsALastingFailureOnce(t *testing.T) {
	h := newHome(t)
	notADatabase(t, h)
	t0 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	for _, step := range []struct {
		name  string
		at    time.Duration
		lines int
	}{
		{"first failure is logged", 0, 1},
		{"the same failure a second later is not", time.Second, 1},
		{"nor just under a minute after the first", statusRelog - time.Millisecond, 1},
		{"a minute after the first, it is again", statusRelog, 2},
		{"and then not a second later", statusRelog + time.Second, 2},
		{"a clock that went back logs it", -time.Hour, 3},
	} {
		if code, errOut := statusAt(t, t0.Add(step.at)); code != exitError || errOut != "" {
			t.Fatalf("%s: focus status = %d, stderr %q; want 1, no stderr", step.name, code, errOut)
		}
		if got := logLines(t, h); got != step.lines {
			t.Errorf("%s: %d log lines, want %d", step.name, got, step.lines)
		}
	}
}

func TestStatusLogsAChangedFailure(t *testing.T) {
	h := newHome(t)
	notADatabase(t, h)
	t0 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	statusAt(t, t0)
	// Another failure: the database becomes a directory.
	if err := os.Remove(h.db()); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(h.db(), 0o700); err != nil {
		t.Fatal(err)
	}
	statusAt(t, t0.Add(time.Second))
	if got := logLines(t, h); got != 2 {
		t.Errorf("%d log lines after a different failure, want 2", got)
	}
}

func TestStatusLogsAFailureAgainAfterASuccess(t *testing.T) {
	h := newHome(t)
	notADatabase(t, h)
	t0 := time.Date(2026, 5, 1, 10, 0, 0, 0, time.UTC)
	statusAt(t, t0)
	if err := os.Remove(h.db()); err != nil {
		t.Fatal(err)
	}
	if code, _ := statusAt(t, t0.Add(time.Second)); code != exitOK {
		t.Fatalf("focus status with no database = %d, want 0", code)
	}
	if _, err := os.Stat(filepath.Join(h.dir, "status-error")); !os.IsNotExist(err) {
		t.Errorf("a success kept the last failure (%v)", err)
	}
	notADatabase(t, h)
	statusAt(t, t0.Add(2*time.Second))
	if got := logLines(t, h); got != 2 {
		t.Errorf("%d log lines, want 2: a failure after a success is logged again", got)
	}
}

func TestStatusUnwritableLogSaysNothingOnStderr(t *testing.T) {
	h := newHome(t)
	notADatabase(t, h)
	// A directory where the log should be: opening it to append fails.
	if err := os.Mkdir(h.log(), 0o700); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runStatus(t)
	if code != exitError || out != core.StatusUnavailable+"\n" || errOut != "" {
		t.Errorf("focus status = %d, %q, stderr %q; want 1, %q, no stderr", code, out, errOut, core.StatusUnavailable)
	}
}

// statusBudget is the most a median run of focus status may take: tmux
// runs it every second while a session is attached. A run is a process
// start, a SQLite open and one query, about 17 ms on the owner's Mac, so a
// developer's machine is held to the status-command task's 100 ms. CI (any
// non-empty CI variable, as GitHub Actions sets) gets 400 ms, still well
// under tmux's second: the test times whole process launches on a shared
// runner while go test runs other packages' race-instrumented tests, and a
// tighter bound there fails with no change to the code (D9). go test prints
// the logged median only with -v or on a failure, so a passing CI run
// doesn't show a slowdown that stays under 400 ms: a run without CI set,
// held to 100 ms, catches it.
func statusBudget() time.Duration {
	if os.Getenv("CI") != "" {
		return ciStatusBudget
	}
	return localStatusBudget
}

const (
	localStatusBudget = 100 * time.Millisecond
	ciStatusBudget    = 400 * time.Millisecond
)

// TestStatusBudget: 100 ms on a developer's machine, 400 ms only where the
// CI variable is set.
func TestStatusBudget(t *testing.T) {
	for _, tc := range []struct {
		ci   string
		want time.Duration
	}{
		{"", 100 * time.Millisecond},
		{"true", 400 * time.Millisecond},
		{"1", 400 * time.Millisecond},
	} {
		t.Setenv("CI", tc.ci)
		if got := statusBudget(); got != tc.want {
			t.Errorf("CI=%q: statusBudget() = %v, want %v", tc.ci, got, tc.want)
		}
	}
}

// TestStatusBinaryWith500Sessions runs the built binary, as tmux does,
// against a store of 500 sessions and a backlog, and checks the median run
// is under statusBudget.
func TestStatusBinaryWith500Sessions(t *testing.T) {
	h := newHome(t)
	st := h.open()
	states := []rules.State{rules.Working, rules.Blocked, rules.Failed, rules.ReadyForReview, rules.Stopped, rules.Done}
	var blocked, failed, review int
	for i := 0; i < 500; i++ {
		s := stated(fmt.Sprintf("s-%03d", i), fmt.Sprintf("p%d", i%7), states[i%len(states)], i%10 == 9)
		s.TicketNumber = i
		if _, err := st.InsertSession(context.Background(), s); err != nil {
			t.Fatal(err)
		}
		if s.Archived {
			continue
		}
		switch states[i%len(states)] {
		case rules.Blocked:
			blocked++
		case rules.Failed:
			blocked++
			failed++
		case rules.ReadyForReview:
			review++
		}
	}
	for p := 0; p < 7; p++ {
		var tickets []store.Ticket
		for n := 0; n < 100; n++ {
			tickets = append(tickets, store.Ticket{Repo: fmt.Sprintf("acme/p%d", p), Number: n * 7})
		}
		if err := st.ReplaceTickets(context.Background(), fmt.Sprintf("p%d", p), tickets, time.Time{}); err != nil {
			t.Fatal(err)
		}
	}
	st.Close()

	want := fmt.Sprintf("Blocked %d (%d failed) · Review %d\n", blocked, failed, review)
	env := append(environWithout(SessionEnv), "FOCUS_HOME="+h.dir)
	run := func() time.Duration {
		cmd := exec.Command(focusBin, "status")
		cmd.Env = env
		var stderr strings.Builder
		cmd.Stderr = &stderr
		start := time.Now()
		out, err := cmd.Output()
		took := time.Since(start)
		if err != nil || string(out) != want || stderr.Len() != 0 {
			t.Fatalf("focus status: %v, output %q, stderr %q; want %q", err, out, stderr.String(), want)
		}
		return took
	}
	run() // the first run of a new binary is slower on macOS
	var times []time.Duration
	for i := 0; i < 5; i++ {
		times = append(times, run())
	}
	sort.Slice(times, func(i, j int) bool { return times[i] < times[j] })
	took := times[len(times)/2]
	t.Logf("median run %v", took)
	if budget := statusBudget(); took > budget {
		t.Errorf("median run took %v, want under %v", took, budget)
	}
}

// TestStatusBinaryMissingDataDirectory runs the built binary with no data
// directory: zeros, exit 0, and nothing created.
func TestStatusBinaryMissingDataDirectory(t *testing.T) {
	h := newHome(t)
	cmd := exec.Command(focusBin, "status")
	cmd.Env = append(environWithout(SessionEnv), "FOCUS_HOME="+h.dir)
	out, err := cmd.CombinedOutput()
	if err != nil || string(out) != "Blocked 0 · Review 0\n" {
		t.Errorf("focus status: %v, output %q; want zeros", err, out)
	}
	if _, err := os.Stat(h.dir); !os.IsNotExist(err) {
		t.Errorf("the data directory was created (%v)", err)
	}
}
