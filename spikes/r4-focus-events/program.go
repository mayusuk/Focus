package main

import (
	"context"
	"fmt"
	"io"
	"os"
	"strings"
	"time"
)

// programConfig is what the focus program needs to run.
type programConfig struct {
	Label      string        // "direct" or "tmux", written in the log
	Log        *eventLog     // where focus and blur events go
	ProbeEvery time.Duration // run the fallback probe this often; 0 turns it off
	AskTab     bool          // let the probe ask the terminal for its selected tab
	Self       identity      // Focus's own window, for the probe
}

// programState is what the program shows.
type programState struct {
	Front     verdict // from focus events
	Events    int
	Last      string
	LastAt    time.Time
	ModeReply string // the answer to the DECRQM request, if any
	Probe     string // the fallback's latest decision
}

// apply updates the state for one decoded event. It reports whether the
// event is a focus change and whether it asks the program to quit.
func (s *programState) apply(ev inputEvent, at time.Time) (changed, quit bool) {
	switch ev.Kind {
	case evFocus:
		s.Front, s.Events, s.Last, s.LastAt = verdictFront, s.Events+1, "focus", at
		return true, false
	case evBlur:
		s.Front, s.Events, s.Last, s.LastAt = verdictBackground, s.Events+1, "blur", at
		return true, false
	case evModeReport:
		if ev.Mode == focusMode {
			s.ModeReply = modeValueText(ev.Value)
		}
	case evKey:
		return false, ev.Key == 'q' || ev.Key == 0x03
	}
	return false, false
}

// render draws the whole screen.
func (s *programState) render(label string) string {
	var b strings.Builder
	b.WriteString("\x1b[H\x1b[2J")
	line := func(format string, a ...any) { fmt.Fprintf(&b, format+"\r\n", a...) }
	line("Focus spike R4: focus events (%s)", label)
	line("")
	switch s.Front {
	case verdictFront:
		line("  >>> IN FRONT <<<")
	case verdictBackground:
		line("  ... in background ...")
	default:
		line("  ??? no focus event yet ???")
	}
	line("")
	reply := s.ModeReply
	if reply == "" {
		reply = "no reply"
	}
	line("Focus reporting (DECRQM 1004): %s", reply)
	if s.Events > 0 {
		line("Events: %d, last: %s at %s", s.Events, s.Last, s.LastAt.Format("15:04:05.000"))
	} else {
		line("Events: 0")
	}
	if s.Probe != "" {
		line("Fallback: %s", s.Probe)
	}
	line("")
	line("Switch apps, windows, tabs and Spaces, then come back. q quits.")
	return b.String()
}

// runProgram turns on focus reporting on the terminal, logs every focus and
// blur event until q or Ctrl-C, and turns focus reporting off again.
func runProgram(in *os.File, out io.Writer, cfg programConfig) error {
	restore, err := makeRaw(in)
	if err != nil {
		return err
	}
	defer restore()

	logEvent := func(event, detail string) {
		if _, err := cfg.Log.add(srcProgram, event, cfg.Label+" "+detail); err != nil {
			fmt.Fprintf(out, "\r\nlog: %v\r\n", err)
		}
	}
	logEvent("start", fmt.Sprintf("pid %d tty %s", os.Getpid(), cfg.Self.TTY))
	defer logEvent("stop", "")

	io.WriteString(out, enableFocusReporting+requestFocusMode)
	defer io.WriteString(out, disableFocusReporting+"\x1b[H\x1b[2J")

	type chunk struct {
		b   []byte
		err error
	}
	chunks := make(chan chunk)
	go func() {
		buf := make([]byte, 256)
		for {
			n, err := in.Read(buf)
			chunks <- chunk{append([]byte(nil), buf[:n]...), err}
			if err != nil {
				return
			}
		}
	}()

	var probeTick <-chan time.Time
	var p *prober
	if cfg.ProbeEvery > 0 {
		t := time.NewTicker(cfg.ProbeEvery)
		defer t.Stop()
		probeTick = t.C
		p = newProber(cfg.AskTab)
	}
	probeResults := make(chan string, 1)
	probing := false

	var st programState
	var dec decoder
	io.WriteString(out, st.render(cfg.Label))
	for {
		select {
		case c := <-chunks:
			now := time.Now()
			for _, ev := range dec.Feed(c.b) {
				changed, quit := st.apply(ev, now)
				switch {
				case quit:
					return nil
				case changed:
					logEvent(st.Last, "")
				case ev.Kind == evModeReport:
					logEvent("mode-report", fmt.Sprintf("mode %d: %s", ev.Mode, modeValueText(ev.Value)))
				}
			}
			io.WriteString(out, st.render(cfg.Label))
			if c.err != nil {
				return c.err
			}
		case <-probeTick:
			if probing {
				continue
			}
			probing = true
			go func() {
				s := p.probe(context.Background())
				probeResults <- describe(s, decide(s, cfg.Self))
			}()
		case res := <-probeResults:
			probing = false
			if verdictOf(res) != verdictOf(st.Probe) {
				cfg.Log.add(srcProbe, "change", res)
			}
			st.Probe = res
			io.WriteString(out, st.render(cfg.Label))
		}
	}
}

// verdictOf returns the verdict word that starts a describe line, so the
// program logs only the probe's changes.
func verdictOf(desc string) string {
	v, _, _ := strings.Cut(desc, ":")
	return v
}
