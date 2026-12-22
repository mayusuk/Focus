package terminal

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"
)

// frontRun answers lsappinfo with the recorded files and osascript with tab.
func frontRun(t *testing.T, infoFile string, tab func() (string, error)) *fakeRun {
	front := readTestdata(t, "lsappinfo-front.txt")
	info := readTestdata(t, infoFile)
	asn := strings.TrimSpace(front)
	return &fakeRun{reply: func(c call) (string, error) {
		switch {
		case c.Name == "lsappinfo" && slices.Equal(c.Args, []string{"front"}):
			return front, nil
		case c.Name == "lsappinfo" && slices.Equal(c.Args, []string{"info", "-only", "bundleid", "-only", "name", "-only", "pid", asn}):
			return info, nil
		case c.Name == "osascript" && tab != nil:
			return tab()
		}
		t.Errorf("unexpected call %s %q", c.Name, c.Args)
		return "", errors.New("unexpected call")
	}}
}

func reply(s string) func() (string, error) { return func() (string, error) { return s, nil } }

func TestFront(t *testing.T) {
	termRef := WindowRef{App: AppTerminal, TTY: "/dev/ttys003"}
	itermRef := WindowRef{App: AppITerm2, BundleID: BundleITerm2, TTY: "/dev/ttys004", ITermSession: testUUID}
	for _, tt := range []struct {
		name       string
		ref        WindowRef
		info       string
		tab        func() (string, error)
		want       Placement
		wantScript []string // nil: no osascript call
		wantErr    error
	}{
		{name: "another app in front", ref: termRef, info: "lsappinfo-info-other.txt", want: NotInFront},
		{name: "screen locked", ref: termRef, info: "lsappinfo-info-loginwindow.txt", want: NotInFront},
		{name: "screen locked, iTerm2", ref: itermRef, info: "lsappinfo-info-loginwindow.txt", want: NotInFront},
		{name: "the other terminal in front", ref: itermRef, info: "lsappinfo-info-terminal.txt", want: NotInFront},

		{name: "Terminal.app, same tab", ref: termRef, info: "lsappinfo-info-terminal.txt",
			tab: reply("/dev/ttys003\n"), want: InFront, wantScript: frontTerminalScript},
		{name: "Terminal.app, another tab", ref: termRef, info: "lsappinfo-info-terminal.txt",
			tab: reply("/dev/ttys007\n"), want: NotInFront, wantScript: frontTerminalScript},
		{name: "Terminal.app, Automation denied", ref: termRef, info: "lsappinfo-info-terminal.txt",
			tab: func() (string, error) { return "", denied("Terminal") }, want: AppInFrontTabUnknown,
			wantScript: frontTerminalScript, wantErr: ErrAutomationDenied},
		{name: "Terminal.app, no window", ref: termRef, info: "lsappinfo-info-terminal.txt",
			tab: reply("\n"), want: AppInFrontTabUnknown, wantScript: frontTerminalScript},

		{name: "iTerm2, same session", ref: itermRef, info: "lsappinfo-info-iterm2.txt",
			tab: reply(strings.ToLower(testUUID) + "\n/dev/ttys004\n"), want: InFront, wantScript: frontITermScript},
		{name: "iTerm2, another session", ref: itermRef, info: "lsappinfo-info-iterm2.txt",
			tab: reply("0F0F0F0F-1111-2222-3333-444444444444\n/dev/ttys008\n"), want: NotInFront, wantScript: frontITermScript},
		{name: "iTerm2, compared by tty without a session", ref: WindowRef{App: AppITerm2, TTY: "/dev/ttys004"}, info: "lsappinfo-info-iterm2.txt",
			tab: reply(testUUID + "\n/dev/ttys004\n"), want: InFront, wantScript: frontITermScript},
		{name: "iTerm2, Automation denied", ref: itermRef, info: "lsappinfo-info-iterm2.txt",
			tab: func() (string, error) { return "", denied("iTerm2") }, want: AppInFrontTabUnknown,
			wantScript: frontITermScript, wantErr: ErrAutomationDenied},
		{name: "iTerm2, garbled reply", ref: itermRef, info: "lsappinfo-info-iterm2.txt",
			tab: reply("nonsense"), want: AppInFrontTabUnknown, wantScript: frontITermScript},
		{name: "nothing to compare with", ref: WindowRef{App: AppTerminal}, info: "lsappinfo-info-terminal.txt",
			tab: reply("/dev/ttys003"), want: AppInFrontTabUnknown, wantScript: frontTerminalScript},

		{name: "Focus in a terminal it can't ask", ref: WindowRef{App: "vscode", TTY: "/dev/ttys003"},
			info: "lsappinfo-info-terminal.txt", want: Unknown, wantErr: ErrUnsupported},
		// The ref's own bundle ID is the front app's, so only the check for a
		// supported terminal keeps Terminal.app's script from running.
		{name: "an unsupported terminal's bundle ID, in front", ref: WindowRef{App: "Safari", BundleID: "com.apple.Safari", TTY: "/dev/ttys003"},
			info: "lsappinfo-info-other.txt", want: Unknown, wantErr: ErrUnsupported},
		{name: "an unsupported terminal's bundle ID, not in front", ref: WindowRef{App: "ghostty", BundleID: "com.mitchellh.ghostty", TTY: "/dev/ttys003"},
			info: "lsappinfo-info-terminal.txt", want: NotInFront},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := frontRun(t, tt.info, tt.tab)
			got, err := mac(f, ConfigITerm2, true).Front(context.Background(), tt.ref)
			if got != tt.want {
				t.Errorf("Front = %v (%v), want %v", got, err, tt.want)
			}
			switch {
			case tt.wantErr != nil && !errors.Is(err, tt.wantErr):
				t.Errorf("err = %v, want %v", err, tt.wantErr)
			case (got == InFront || got == NotInFront) && err != nil:
				t.Errorf("err = %v, want nil", err)
			case (got == Unknown || got == AppInFrontTabUnknown) && err == nil:
				t.Error("err = nil, want the reason")
			}
			osa := f.osascriptCalls()
			if tt.wantScript == nil {
				if len(osa) != 0 {
					t.Errorf("osascript ran %+v, want no call", osa)
				}
				return
			}
			if len(osa) != 1 {
				t.Fatalf("osascript calls = %+v, want one", osa)
			}
			assertValuesOnlyInArgv(t, osa[0], tt.wantScript, []string{})
		})
	}
}

func TestFrontAppUnreadable(t *testing.T) {
	for _, tt := range []struct {
		name string
		run  func(c call) (string, error)
	}{
		{"lsappinfo fails", func(call) (string, error) {
			return "", &CommandError{Name: "lsappinfo", Err: errors.New("exit status 1")}
		}},
		{"lsappinfo front prints no ASN", func(call) (string, error) { return "[ NULL ] \n", nil }},
		{"lsappinfo info prints no bundle ID", func(c call) (string, error) {
			if c.Args[0] == "front" {
				return "ASN:0x0-0x28028:\n", nil
			}
			return "\n", nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			f := &fakeRun{reply: tt.run}
			got, err := mac(f, ConfigITerm2, true).Front(context.Background(), WindowRef{App: AppTerminal, TTY: "/dev/ttys003"})
			if got != Unknown || err == nil {
				t.Errorf("Front = %v, %v; want Unknown and the reason", got, err)
			}
			if len(f.osascriptCalls()) != 0 {
				t.Error("osascript ran without knowing the front app")
			}
		})
	}
}

func TestParseLsappinfoInfoRecorded(t *testing.T) {
	app, err := parseLsappinfoInfo(readTestdata(t, "lsappinfo-info-terminal.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if want := (FrontApp{BundleID: BundleTerminal, Name: "Terminal", PID: 1322}); app != want {
		t.Errorf("parseLsappinfoInfo = %+v, want %+v", app, want)
	}
}

func TestPlacementString(t *testing.T) {
	for p, want := range map[Placement]string{Unknown: "unknown", NotInFront: "not in front", InFront: "in front",
		AppInFrontTabUnknown: "app in front, tab unknown"} {
		if p.String() != want {
			t.Errorf("%d.String() = %q, want %q", p, p.String(), want)
		}
	}
}
