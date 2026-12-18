package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readTestdata(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestParseLsappinfoRecorded(t *testing.T) {
	asn, err := parseLsappinfoFront(readTestdata(t, "lsappinfo-front.txt"))
	if err != nil || asn != "ASN:0x0-0x28028:" {
		t.Fatalf("parseLsappinfoFront = %q, %v", asn, err)
	}
	app, err := parseLsappinfoInfo(readTestdata(t, "lsappinfo-info-terminal.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (frontApp{BundleID: bundleTerminal, Name: "Terminal", PID: 1322}); app != want {
		t.Errorf("parseLsappinfoInfo = %+v, want %+v", app, want)
	}

	if _, err := parseLsappinfoFront("[ NULL ]\n"); err == nil {
		t.Error("parseLsappinfoFront accepted output with no ASN")
	}
	if _, err := parseLsappinfoInfo(""); err == nil {
		t.Error("parseLsappinfoInfo accepted output with no bundle ID")
	}
}

func TestParseTabReply(t *testing.T) {
	tab, err := parseTabReply(bundleITerm2, "6A8D3C1E-0000-4B6F-9C11-2E0F5D1A7B42\t/dev/ttys004\n")
	if err != nil || tab != (termTab{SessionID: "6A8D3C1E-0000-4B6F-9C11-2E0F5D1A7B42", TTY: "/dev/ttys004"}) {
		t.Errorf("iTerm2 reply: %+v, %v", tab, err)
	}
	tab, err = parseTabReply(bundleTerminal, "/dev/ttys002\n")
	if err != nil || tab != (termTab{TTY: "/dev/ttys002"}) {
		t.Errorf("Terminal reply: %+v, %v", tab, err)
	}
	for _, bad := range []struct{ bundle, out string }{
		{bundleITerm2, "/dev/ttys004"},
		{bundleITerm2, "abc\tnot-a-tty"},
		{bundleTerminal, "missing value"},
		{"com.example.other", "/dev/ttys001"},
	} {
		if _, err := parseTabReply(bad.bundle, bad.out); err == nil {
			t.Errorf("parseTabReply(%s, %q) succeeded, want an error", bad.bundle, bad.out)
		}
	}
}

func TestExplainOsascriptError(t *testing.T) {
	for in, want := range map[string]string{
		"0:63: execution error: Not authorized to send Apple events to iTerm. (-1743)\n":     "Automation permission denied (-1743)",
		"execution error: Terminal got an error: Can’t get window 1. Invalid index. (-1719)": "no front window or tab",
		"execution error: Application isn’t running. (-600)":                                 "terminal not running (-600)",
		"": "osascript failed with no message",
	} {
		if got := explainOsascriptError(in); !strings.HasPrefix(got, want) {
			t.Errorf("explainOsascriptError(%q) = %q, want prefix %q", in, got, want)
		}
	}
}

func TestIdentityFrom(t *testing.T) {
	id := identityFrom("iTerm.app", "w0t1p0:6A8D3C1E-0000-4B6F-9C11-2E0F5D1A7B42", "/dev/ttys004")
	if id.BundleID != bundleITerm2 || id.ITermSession != "6A8D3C1E-0000-4B6F-9C11-2E0F5D1A7B42" || id.TTY != "/dev/ttys004" {
		t.Errorf("iTerm2 identity = %+v", id)
	}
	if id := identityFrom("Apple_Terminal", "", "/dev/ttys002"); id.BundleID != bundleTerminal || id.ITermSession != "" {
		t.Errorf("Terminal identity = %+v", id)
	}
	if id := identityFrom("tmux", "", "/dev/ttys009"); id.BundleID != "" {
		t.Errorf("inside tmux TERM_PROGRAM names no terminal app, got %+v", id)
	}
}

// TestDecideAgainstRecordedIdentity compares probe snapshots with a recorded
// window identity: Focus's Terminal.app tab on /dev/ttys002, or its iTerm2
// session.
func TestDecideAgainstRecordedIdentity(t *testing.T) {
	recordedApp, err := parseLsappinfoInfo(readTestdata(t, "lsappinfo-info-terminal.txt"))
	if err != nil {
		t.Fatal(err)
	}
	terminalSelf := identityFrom("Apple_Terminal", "", "/dev/ttys002")
	itermSelf := identityFrom("iTerm.app", "w0t0p0:AAAA", "/dev/ttys004")
	itermNoTTY := identityFrom("iTerm.app", "w0t0p0:AAAA", "")
	iterm := frontApp{BundleID: bundleITerm2, Name: "iTerm2", PID: 501}
	slack := frontApp{BundleID: "com.tinyspeck.slackmacgap", Name: "Slack", PID: 777}

	for _, tc := range []struct {
		name string
		s    snapshot
		self identity
		want verdict
	}{
		{"Terminal in front, our tab", snapshot{App: recordedApp, Tab: &termTab{TTY: "/dev/ttys002"}}, terminalSelf, verdictFront},
		{"Terminal in front, another tab", snapshot{App: recordedApp, Tab: &termTab{TTY: "/dev/ttys005"}}, terminalSelf, verdictBackground},
		{"Terminal in front, Automation denied", snapshot{App: recordedApp, TabErr: "Automation permission denied (-1743)"}, terminalSelf, verdictUnknown},
		{"Terminal in front, tab not asked", snapshot{App: recordedApp}, terminalSelf, verdictUnknown},
		{"another app in front", snapshot{App: slack}, terminalSelf, verdictBackground},
		{"iTerm2 in front while Focus runs in Terminal", snapshot{App: iterm, Tab: &termTab{TTY: "/dev/ttys002", SessionID: "X"}}, terminalSelf, verdictBackground},
		{"iTerm2 in front, our session by tty", snapshot{App: iterm, Tab: &termTab{TTY: "/dev/ttys004", SessionID: "AAAA"}}, itermSelf, verdictFront},
		{"iTerm2 in front, another session by tty", snapshot{App: iterm, Tab: &termTab{TTY: "/dev/ttys007", SessionID: "BBBB"}}, itermSelf, verdictBackground},
		{"iTerm2 in front, our session by ID", snapshot{App: iterm, Tab: &termTab{TTY: "/dev/ttys004", SessionID: "AAAA"}}, itermNoTTY, verdictFront},
		{"iTerm2 in front, another session by ID", snapshot{App: iterm, Tab: &termTab{TTY: "/dev/ttys007", SessionID: "BBBB"}}, itermNoTTY, verdictBackground},
		{"front app unknown", snapshot{AppErr: "lsappinfo front: exit status 1"}, terminalSelf, verdictUnknown},
		{"own terminal unknown", snapshot{App: recordedApp}, identityFrom("tmux", "", "/dev/ttys002"), verdictUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := decide(tc.s, tc.self)
			if d.Verdict != tc.want {
				t.Errorf("decide = %v (%s), want %v", d.Verdict, d.Reason, tc.want)
			}
			if d.Reason == "" {
				t.Error("decision has no reason")
			}
		})
	}
}

// fakeRunner answers the probe's commands from a table.
type fakeRunner struct {
	replies map[string]fakeReply
	calls   []string
}

type fakeReply struct {
	out    string
	err    error
	stderr string
	block  bool // wait until the context ends
}

func (f *fakeRunner) run(ctx context.Context, name string, args ...string) (string, error) {
	cmd := name + " " + strings.Join(args, " ")
	f.calls = append(f.calls, cmd)
	for prefix, r := range f.replies {
		if strings.HasPrefix(cmd, prefix) {
			if r.block {
				<-ctx.Done()
				return "", &commandError{Err: ctx.Err()}
			}
			if r.err != nil {
				return r.out, &commandError{Err: r.err, Stderr: r.stderr}
			}
			return r.out, nil
		}
	}
	return "", errors.New("unexpected command " + cmd)
}

func TestProberWithFakeCommands(t *testing.T) {
	front := fakeReply{out: "ASN:0x0-0x28028:\n"}
	info := func(bundle string) fakeReply {
		return fakeReply{out: `"CFBundleIdentifier"="` + bundle + "\"\n\"LSDisplayName\"=\"X\"\n\"pid\"=10\n"}
	}

	t.Run("Terminal tab", func(t *testing.T) {
		f := &fakeRunner{replies: map[string]fakeReply{
			"lsappinfo front": front, "lsappinfo info": info(bundleTerminal),
			"osascript -e " + terminalTabScript: {out: "/dev/ttys002\n"},
		}}
		p := &prober{run: f.run, timeout: time.Second, askTab: true, now: time.Now}
		s := p.probe(context.Background())
		if s.Tab == nil || s.Tab.TTY != "/dev/ttys002" || s.AppErr != "" {
			t.Fatalf("snapshot %+v (calls %q)", s, f.calls)
		}
	})

	t.Run("other app: no osascript", func(t *testing.T) {
		f := &fakeRunner{replies: map[string]fakeReply{"lsappinfo front": front, "lsappinfo info": info("com.apple.Safari")}}
		p := &prober{run: f.run, timeout: time.Second, askTab: true, now: time.Now}
		s := p.probe(context.Background())
		if s.Tab != nil || s.TabErr != "" || len(f.calls) != 2 {
			t.Fatalf("snapshot %+v, calls %q: want only the two lsappinfo calls", s, f.calls)
		}
	})

	t.Run("Automation denied", func(t *testing.T) {
		f := &fakeRunner{replies: map[string]fakeReply{
			"lsappinfo front": front, "lsappinfo info": info(bundleITerm2),
			"osascript": {err: errors.New("exit status 1"), stderr: "execution error: Not authorized to send Apple events to iTerm. (-1743)"},
		}}
		p := &prober{run: f.run, timeout: time.Second, askTab: true, now: time.Now}
		s := p.probe(context.Background())
		if s.Tab != nil || s.TabErr != "Automation permission denied (-1743)" {
			t.Fatalf("snapshot %+v", s)
		}
	})

	t.Run("prompt never answered", func(t *testing.T) {
		f := &fakeRunner{replies: map[string]fakeReply{
			"lsappinfo front": front, "lsappinfo info": info(bundleTerminal), "osascript": {block: true},
		}}
		p := &prober{run: f.run, timeout: 50 * time.Millisecond, askTab: true, now: time.Now}
		s := p.probe(context.Background())
		if !strings.Contains(s.TabErr, "timed out") {
			t.Fatalf("TabErr = %q, want a timeout", s.TabErr)
		}
	})

	t.Run("lsappinfo fails", func(t *testing.T) {
		f := &fakeRunner{replies: map[string]fakeReply{"lsappinfo front": {err: errors.New("exit status 1")}}}
		p := &prober{run: f.run, timeout: time.Second, askTab: true, now: time.Now}
		s := p.probe(context.Background())
		if s.AppErr == "" || decide(s, identityFrom("Apple_Terminal", "", "/dev/ttys002")).Verdict != verdictUnknown {
			t.Fatalf("snapshot %+v", s)
		}
	})
}

// TestLiveProbe runs the real fallback on this Mac and logs what it saw and
// how long it took. It needs a GUI session, and -ask-tab may show an
// Automation prompt.
func TestLiveProbe(t *testing.T) {
	if os.Getenv("FOCUS_SPIKE_LIVE") != "1" {
		t.Skip("set FOCUS_SPIKE_LIVE=1 to run the macOS fallback against this Mac")
	}
	if _, err := exec.LookPath("lsappinfo"); err != nil {
		t.Skip("lsappinfo not on PATH")
	}
	p := newProber(os.Getenv("FOCUS_SPIKE_ASK_TAB") == "1")
	self := identityFrom(os.Getenv("TERM_PROGRAM"), os.Getenv("ITERM_SESSION_ID"), "")
	var total time.Duration
	const runs = 10
	for i := 0; i < runs; i++ {
		s := p.probe(context.Background())
		if s.AppErr != "" {
			t.Fatalf("probe failed: %s", s.AppErr)
		}
		total += s.AppTook + s.TabTook
		if i == 0 {
			t.Logf("first run: %s", describe(s, decide(s, self)))
			if s.TabErr != "" {
				t.Logf("tab: %s", s.TabErr)
			}
		}
	}
	t.Logf("mean probe time over %d runs: %v", runs, (total / runs).Round(time.Microsecond))
}
