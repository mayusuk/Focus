package main

import (
	"reflect"
	"strings"
	"testing"
	"time"
)

func key(b byte) inputEvent { return inputEvent{Kind: evKey, Key: b} }

var (
	focusEv = inputEvent{Kind: evFocus}
	blurEv  = inputEvent{Kind: evBlur}
)

func TestDecoderWholeChunks(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   string
		want []inputEvent
	}{
		{"focus", focusIn, []inputEvent{focusEv}},
		{"blur", focusOut, []inputEvent{blurEv}},
		{"keys around events", "a" + focusOut + "b" + focusIn + "q", []inputEvent{key('a'), blurEv, key('b'), focusEv, key('q')}},
		{"back to back", focusOut + focusIn + focusOut, []inputEvent{blurEv, focusEv, blurEv}},
		{"mode report set", "\x1b[?1004;1$y", []inputEvent{{Kind: evModeReport, Mode: 1004, Value: 1}}},
		{"mode report not recognized", "\x1b[?1004;0$y", []inputEvent{{Kind: evModeReport, Mode: 1004, Value: 0}}},
		{"mode report other mode", "\x1b[?2004;2$y", []inputEvent{{Kind: evModeReport, Mode: 2004, Value: 2}}},
		{"arrow key is another CSI", "\x1b[A", []inputEvent{{Kind: evOtherCSI}}},
		{"CSI with params ending in I is not focus", "\x1b[1I", []inputEvent{{Kind: evOtherCSI}}},
		{"private CSI ending in O is not blur", "\x1b[?O", []inputEvent{{Kind: evOtherCSI}}},
		{"malformed mode report", "\x1b[?10x4;1$y", []inputEvent{{Kind: evOtherCSI}, key('4'), key(';'), key('1'), key('$'), key('y')}},
		{"ESC then letter is two keys", "\x1bx", []inputEvent{key(0x1b), key('x')}},
		{"SS3 is not CSI", "\x1bOA", []inputEvent{key(0x1b), key('O'), key('A')}},
		{"Ctrl-C", "\x03", []inputEvent{key(0x03)}},
		{"C1 control as final byte is passed through", "\x1b[\x07", []inputEvent{key(0x1b), key('['), key(0x07)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var d decoder
			got := d.Feed([]byte(tc.in))
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("Feed(%q) = %+v, want %+v", tc.in, got, tc.want)
			}
			if len(d.pending) != 0 {
				t.Errorf("pending = %q, want empty", d.pending)
			}
		})
	}
}

// A sequence split across reads, at every possible point, decodes the same.
func TestDecoderSplitAnywhere(t *testing.T) {
	in := "x" + focusOut + "\x1b[?1004;2$y" + focusIn + "\x1b[B" + "q"
	want := []inputEvent{key('x'), blurEv, {Kind: evModeReport, Mode: 1004, Value: 2}, focusEv, {Kind: evOtherCSI}, key('q')}
	for i := 0; i <= len(in); i++ {
		for j := i; j <= len(in); j++ {
			var d decoder
			var got []inputEvent
			for _, part := range []string{in[:i], in[i:j], in[j:]} {
				got = append(got, d.Feed([]byte(part))...)
			}
			if !reflect.DeepEqual(got, want) {
				t.Fatalf("split at %d,%d: got %+v, want %+v", i, j, got, want)
			}
		}
	}
	var d decoder
	var got []inputEvent
	for _, b := range []byte(in) {
		got = append(got, d.Feed([]byte{b})...)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("byte by byte: got %+v, want %+v", got, want)
	}
}

// An unfinished sequence is held; one that grows past maxSeq is passed through.
func TestDecoderPending(t *testing.T) {
	var d decoder
	if got := d.Feed([]byte("\x1b")); len(got) != 0 {
		t.Fatalf("lone ESC decoded to %+v, want it held", got)
	}
	if got := d.Feed([]byte("[")); len(got) != 0 {
		t.Fatalf("ESC [ decoded to %+v, want it held", got)
	}
	if got := d.Feed([]byte("O")); !reflect.DeepEqual(got, []inputEvent{blurEv}) {
		t.Fatalf("got %+v, want blur", got)
	}

	long := "\x1b[" + strings.Repeat("1", maxSeq)
	got := d.Feed([]byte(long))
	if len(got) == 0 || got[0] != key(0x1b) {
		t.Fatalf("overlong sequence decoded to %+v, want ESC passed through as a key", got)
	}
	if len(d.pending) > maxSeq {
		t.Fatalf("pending grew to %d bytes", len(d.pending))
	}
}

func TestProgramStateApply(t *testing.T) {
	var s programState
	at := time.Date(2026, 12, 17, 10, 0, 0, 0, time.UTC)
	if s.Front != verdictUnknown {
		t.Fatalf("initial state %v, want unknown", s.Front)
	}
	if changed, quit := s.apply(blurEv, at); !changed || quit || s.Front != verdictBackground || s.Last != "blur" {
		t.Fatalf("after blur: changed %v quit %v state %+v", changed, quit, s)
	}
	if changed, _ := s.apply(focusEv, at); !changed || s.Front != verdictFront || s.Events != 2 {
		t.Fatalf("after focus: changed %v state %+v", changed, s)
	}
	if changed, _ := s.apply(inputEvent{Kind: evModeReport, Mode: 1004, Value: 0}, at); changed || s.ModeReply != "not recognized" {
		t.Fatalf("after mode report: changed %v state %+v", changed, s)
	}
	if _, quit := s.apply(key('x'), at); quit {
		t.Fatal("x quit the program")
	}
	for _, k := range []byte{'q', 0x03} {
		if _, quit := s.apply(key(k), at); !quit {
			t.Fatalf("%q did not quit the program", k)
		}
	}
	screen := s.render("direct")
	for _, want := range []string{"IN FRONT", "DECRQM 1004): not recognized", "Events: 2, last: focus at 10:00:00.000"} {
		if !strings.Contains(screen, want) {
			t.Errorf("screen lacks %q:\n%s", want, screen)
		}
	}
}
