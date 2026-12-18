package main

// Focus reporting (xterm's DECSET 1004). A program turns it on with
// CSI ? 1004 h; from then on the terminal sends CSI I when its window or tab
// gains focus and CSI O when it loses it. CSI ? 1004 $ p asks whether the
// terminal knows the mode at all; the answer is the DECRPM report
// CSI ? 1004 ; Ps $ y. Bubble Tea v2 writes and decodes the same sequences
// (View.ReportFocus, FocusMsg, BlurMsg, ModeReportMsg).
const (
	enableFocusReporting  = "\x1b[?1004h"
	disableFocusReporting = "\x1b[?1004l"
	requestFocusMode      = "\x1b[?1004$p"
	focusIn               = "\x1b[I"
	focusOut              = "\x1b[O"
	focusMode             = 1004
)

type eventKind int

const (
	evKey        eventKind = iota // one input byte that is not part of a sequence
	evFocus                       // CSI I
	evBlur                        // CSI O
	evModeReport                  // CSI ? Pd ; Ps $ y
	evOtherCSI                    // any other complete CSI sequence (arrows and so on), dropped
)

// inputEvent is one decoded piece of terminal input.
type inputEvent struct {
	Kind  eventKind
	Key   byte // evKey
	Mode  int  // evModeReport
	Value int  // evModeReport: 0 not recognized, 1 set, 2 reset, 3 permanently set, 4 permanently reset
}

// modeValueText names a DECRPM value.
func modeValueText(v int) string {
	switch v {
	case 0:
		return "not recognized"
	case 1:
		return "set"
	case 2:
		return "reset"
	case 3:
		return "permanently set"
	case 4:
		return "permanently reset"
	}
	return "unknown value"
}

// maxSeq caps how long an unfinished sequence may grow before its bytes are
// passed through as keys.
const maxSeq = 64

// decoder splits terminal input into focus, blur, mode-report and key events.
// Input arrives in arbitrary chunks, so an unfinished sequence at the end of
// a chunk is held until the next one. A lone Escape key is therefore held
// until the next byte arrives; the spike only needs q and Ctrl-C as keys.
type decoder struct {
	pending []byte
}

// Feed decodes p, after anything held from earlier chunks.
func (d *decoder) Feed(p []byte) []inputEvent {
	buf := append(d.pending, p...)
	d.pending = nil
	var out []inputEvent
	for i := 0; i < len(buf); {
		if buf[i] != 0x1b {
			out = append(out, inputEvent{Kind: evKey, Key: buf[i]})
			i++
			continue
		}
		ev, n, st := matchCSI(buf[i:])
		switch st {
		case seqPartial:
			d.pending = append([]byte(nil), buf[i:]...)
			return out
		case seqNone:
			out = append(out, inputEvent{Kind: evKey, Key: buf[i]})
			i++
		case seqComplete:
			out = append(out, ev)
			i += n
		}
	}
	return out
}

type seqStatus int

const (
	seqNone seqStatus = iota
	seqPartial
	seqComplete
)

// matchCSI matches a CSI sequence at the start of b, which starts with ESC.
func matchCSI(b []byte) (inputEvent, int, seqStatus) {
	if len(b) < 2 {
		return inputEvent{}, 0, seqPartial
	}
	if b[1] != '[' {
		return inputEvent{}, 0, seqNone
	}
	// CSI: parameter bytes 0x30-0x3F, intermediate bytes 0x20-0x2F, one final byte 0x40-0x7E.
	i := 2
	for i < len(b) && b[i] >= 0x30 && b[i] <= 0x3f {
		i++
	}
	params := string(b[2:i])
	for i < len(b) && b[i] >= 0x20 && b[i] <= 0x2f {
		i++
	}
	inter := string(b[2+len(params) : i])
	if i >= len(b) {
		if i >= maxSeq {
			return inputEvent{}, 0, seqNone
		}
		return inputEvent{}, 0, seqPartial
	}
	final := b[i]
	if final < 0x40 || final > 0x7e {
		return inputEvent{}, 0, seqNone
	}
	n := i + 1
	switch {
	case params == "" && inter == "" && final == 'I':
		return inputEvent{Kind: evFocus}, n, seqComplete
	case params == "" && inter == "" && final == 'O':
		return inputEvent{Kind: evBlur}, n, seqComplete
	case inter == "$" && final == 'y' && len(params) > 1 && params[0] == '?':
		if mode, value, ok := parseModeReport(params[1:]); ok {
			return inputEvent{Kind: evModeReport, Mode: mode, Value: value}, n, seqComplete
		}
	}
	return inputEvent{Kind: evOtherCSI}, n, seqComplete
}

// parseModeReport parses "Pd;Ps".
func parseModeReport(s string) (mode, value int, ok bool) {
	var a, b int
	seenSep, digitsA, digitsB := false, 0, 0
	for _, c := range []byte(s) {
		switch {
		case c == ';' && !seenSep:
			seenSep = true
		case c >= '0' && c <= '9' && !seenSep:
			a = a*10 + int(c-'0')
			digitsA++
		case c >= '0' && c <= '9' && seenSep:
			b = b*10 + int(c-'0')
			digitsB++
		default:
			return 0, 0, false
		}
		if digitsA > 6 || digitsB > 6 {
			return 0, 0, false
		}
	}
	return a, b, seenSep && digitsA > 0 && digitsB > 0
}
