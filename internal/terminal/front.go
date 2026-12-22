package terminal

import (
	"context"
	"fmt"
	"strconv"
	"strings"
)

// Placement is where Focus's window is, as Front tells it.
type Placement int

const (
	// Unknown: the front app couldn't be read, or Focus's terminal is one
	// Front can't compare with.
	Unknown Placement = iota
	// NotInFront: another app is in front, the screen is locked, or the
	// terminal shows another tab.
	NotInFront
	// InFront: the terminal is in front and shows Focus's tab.
	InFront
	// AppInFrontTabUnknown: the terminal is in front, but which tab it shows
	// couldn't be read, such as when Automation is denied.
	AppInFrontTabUnknown
)

func (p Placement) String() string {
	switch p {
	case NotInFront:
		return "not in front"
	case InFront:
		return "in front"
	case AppInFrontTabUnknown:
		return "app in front, tab unknown"
	}
	return "unknown"
}

// FrontApp is the app macOS has in front.
type FrontApp struct {
	BundleID string
	Name     string
	PID      int
}

// Front asks macOS whether w is the window and tab in front, for when the
// terminal doesn't report focus (FINDINGS change 2). It reads the front app
// with lsappinfo, which needs no permission. Only when that app is w's
// terminal does it ask the terminal for its current tab, which needs the
// Automation permission, and compare it with w by session UUID or tty.
//
// The error is nil for InFront and NotInFront. For Unknown it says why;
// for AppInFrontTabUnknown it says why the tab couldn't be read, and is
// ErrAutomationDenied when that is the reason.
func (m *Mac) Front(ctx context.Context, w WindowRef) (Placement, error) {
	app, err := m.FrontApp(ctx)
	if err != nil {
		return Unknown, err
	}
	bundle := w.bundle()
	switch {
	case app.BundleID == BundleLoginWindow:
		return NotInFront, nil
	case bundle == "":
		return Unknown, fmt.Errorf("%w, and Focus runs in %q", ErrUnsupported, w.App)
	case app.BundleID != bundle:
		return NotInFront, nil
	}

	var script []string
	switch bundle {
	case BundleITerm2:
		script = frontITermScript
	case BundleTerminal:
		script = frontTerminalScript
	default:
		return Unknown, fmt.Errorf("%w, and Focus runs in %q (%s)", ErrUnsupported, w.App, bundle)
	}
	tctx, cancel := context.WithTimeout(ctx, m.frontTimeout())
	defer cancel()
	out, err := m.run(tctx, "osascript", osascriptArgs(script)...)
	if err != nil {
		return AppInFrontTabUnknown, scriptError(tctx, "read "+appName(bundle)+"'s front tab", bundle, err)
	}
	tty, session, err := parseTabReply(bundle, out)
	if err != nil {
		return AppInFrontTabUnknown, err
	}
	switch {
	case w.ITermSession != "" && session != "":
		if strings.EqualFold(w.ITermSession, session) {
			return InFront, nil
		}
		return NotInFront, nil
	case w.TTY != "":
		if w.TTY == tty {
			return InFront, nil
		}
		return NotInFront, nil
	}
	return AppInFrontTabUnknown, fmt.Errorf("terminal: Focus's window has no tty or session to compare with %s's front tab", appName(bundle))
}

// FrontApp asks lsappinfo for the app in front.
func (m *Mac) FrontApp(ctx context.Context) (FrontApp, error) {
	ctx, cancel := context.WithTimeout(ctx, m.frontTimeout())
	defer cancel()
	out, err := m.run(ctx, "lsappinfo", "front")
	if err != nil {
		return FrontApp{}, fmt.Errorf("terminal: lsappinfo front: %w", err)
	}
	asn, err := parseLsappinfoFront(out)
	if err != nil {
		return FrontApp{}, err
	}
	out, err = m.run(ctx, "lsappinfo", "info", "-only", "bundleid", "-only", "name", "-only", "pid", asn)
	if err != nil {
		return FrontApp{}, fmt.Errorf("terminal: lsappinfo info: %w", err)
	}
	return parseLsappinfoInfo(out)
}

// parseLsappinfoFront parses `lsappinfo front`, such as "ASN:0x0-0x28028:".
func parseLsappinfoFront(out string) (string, error) {
	asn := strings.TrimSpace(out)
	if !strings.HasPrefix(asn, "ASN:") || strings.ContainsAny(asn, " \t\n") {
		return "", fmt.Errorf("terminal: lsappinfo front printed %q, want an ASN", asn)
	}
	return asn, nil
}

// parseLsappinfoInfo parses `lsappinfo info -only bundleid -only name -only pid <ASN>`:
//
//	"CFBundleIdentifier"="com.apple.Terminal"
//	"LSDisplayName"="Terminal"
//	"pid"=1322
func parseLsappinfoInfo(out string) (FrontApp, error) {
	var app FrontApp
	for _, line := range strings.Split(out, "\n") {
		k, v, ok := strings.Cut(strings.TrimSpace(line), "=")
		if !ok {
			continue
		}
		k, v = strings.Trim(k, `"`), strings.Trim(v, `"`)
		switch k {
		case "CFBundleIdentifier":
			app.BundleID = v
		case "LSDisplayName":
			app.Name = v
		case "pid":
			app.PID, _ = strconv.Atoi(v)
		}
	}
	if app.BundleID == "" {
		return app, fmt.Errorf("terminal: lsappinfo info printed no bundle ID: %q", strings.TrimSpace(out))
	}
	return app, nil
}

// parseTabReply parses the reply of frontITermScript (unique ID and tty on
// two lines) or frontTerminalScript (a tty).
func parseTabReply(bundle, out string) (tty, session string, err error) {
	out = strings.TrimSpace(out)
	if bundle == BundleITerm2 {
		id, t, ok := strings.Cut(out, "\n")
		t = strings.TrimSpace(t)
		if !ok || strings.TrimSpace(id) == "" || !strings.HasPrefix(t, "/dev/") {
			return "", "", fmt.Errorf("terminal: iTerm2 replied %q, want its session's unique ID and tty", out)
		}
		return t, strings.TrimSpace(id), nil
	}
	if !strings.HasPrefix(out, "/dev/") || strings.ContainsAny(out, "\n") {
		return "", "", fmt.Errorf("terminal: Terminal.app replied %q, want a tty", out)
	}
	return out, "", nil
}
