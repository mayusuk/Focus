package e2e

import (
	"bytes"
	"fmt"
	"math/rand"
	"strings"
	"testing"

	uv "github.com/charmbracelet/ultraviolet"
)

// The emulator is checked against the renderer Bubble Tea draws with: each
// frame the renderer draws must be the emulator's screen afterwards. The
// frames change the way a TUI's do: a few cells, whole lines, lists that
// scroll (which the renderer draws with scrolling regions and inserted or
// deleted lines), wide characters and colours.

func TestVTShowsWhatTheRendererDraws(t *testing.T) {
	const w, h = 60, 16
	for _, opts := range []struct {
		name            string
		tabs, backspace bool
	}{
		{"plain", false, false},
		{"hard tabs and backspace", true, true},
	} {
		t.Run(opts.name, func(t *testing.T) {
			var out bytes.Buffer
			r := uv.NewTerminalRenderer(&out, []string{"TERM=xterm-256color"})
			r.SetFullscreen(true)
			r.SetRelativeCursor(false)
			r.SetScrollOptim(true)
			if opts.tabs {
				r.SetTabStops(w)
			} else {
				r.SetTabStops(-1)
			}
			r.SetBackspace(opts.backspace)
			r.Resize(w, h)
			r.EnterAltScreen()

			term := newVT(w, h)
			rnd := rand.New(rand.NewSource(7))
			lines := make([]string, h)
			for i := range lines {
				lines[i] = randomLine(rnd, w)
			}
			for frame := 0; frame < 400; frame++ {
				lines = nextFrame(rnd, lines, w)
				want := draw(r, &out, term, lines, w, h)
				if got := term.Lines(); strings.Join(got, "\n") != strings.Join(want, "\n") {
					t.Fatalf("frame %d: the emulator shows\n%s\nwant\n%s", frame, strings.Join(got, "\n"), strings.Join(want, "\n"))
				}
			}
		})
	}
}

// draw renders lines and feeds what the renderer wrote to term. It returns
// the screen the renderer meant, with trailing blanks cut.
func draw(r *uv.TerminalRenderer, out *bytes.Buffer, term *vt, lines []string, w, h int) []string {
	buf := uv.NewScreenBuffer(w, h)
	uv.NewStyledString(strings.Join(lines, "\n")).Draw(buf, buf.Bounds())
	r.Render(buf.RenderBuffer)
	if err := r.Flush(); err != nil {
		panic(err)
	}
	term.Write(out.Bytes())
	out.Reset()
	want := strings.Split(buf.String(), "\n")
	for len(want) < h {
		want = append(want, "")
	}
	for i := range want {
		want[i] = strings.TrimRight(want[i], " ")
	}
	return want[:h]
}

var vtWords = []string{"Blocked:", "question", "#7", "Add the store", "◆", "○", "✓", "●", "│", "╭──╮", "世界",
	"acme/api", "Working", "Ready for review", "\x1b[1;33mamber\x1b[0m", "\x1b[38;5;39mblue\x1b[0m", "x", "  ", "\t"}

// randomLine is words up to about w columns.
func randomLine(rnd *rand.Rand, w int) string {
	var b strings.Builder
	for b.Len() < w/2 {
		word := vtWords[rnd.Intn(len(vtWords))]
		if word == "\t" {
			word = "    "
		}
		b.WriteString(word)
		b.WriteString(" ")
	}
	return truncateCols(b.String(), w)
}

// truncateCols keeps a line within w columns.
func truncateCols(s string, w int) string {
	buf := uv.NewScreenBuffer(w, 1)
	uv.NewStyledString(s).Draw(buf, buf.Bounds())
	return buf.Render()
}

// nextFrame changes the lines as a TUI's next frame might.
func nextFrame(rnd *rand.Rand, lines []string, w int) []string {
	out := append([]string(nil), lines...)
	switch rnd.Intn(7) {
	case 0: // one line changes
		out[rnd.Intn(len(out))] = randomLine(rnd, w)
	case 1: // the list scrolls up, a new line at the bottom
		out = append(out[1:], randomLine(rnd, w))
	case 2: // the list scrolls down
		out = append([]string{randomLine(rnd, w)}, out[:len(out)-1]...)
	case 3: // a row is inserted in the middle of a list
		i := 2 + rnd.Intn(len(out)-4)
		out = append(append(append([]string(nil), out[:i]...), randomLine(rnd, w)), out[i:len(out)-1]...)
	case 4: // a row is removed from the middle
		i := 2 + rnd.Intn(len(out)-4)
		out = append(append(append([]string(nil), out[:i]...), out[i+1:]...), randomLine(rnd, w))
	case 5: // a few characters change in place, as a timer ticks
		i := rnd.Intn(len(out))
		out[i] = truncateCols(fmt.Sprintf("◆ Blocked: question %dm  #7 Add the store", rnd.Intn(60)), w)
	case 6: // the screen empties, then fills
		for i := range out {
			if rnd.Intn(3) == 0 {
				out[i] = ""
			} else {
				out[i] = randomLine(rnd, w)
			}
		}
	}
	return out
}

func TestVTBasics(t *testing.T) {
	term := newVT(10, 3)
	// Autowrap after the last column; CUP; EL; a wide character.
	term.Write([]byte("0123456789ab\x1b[3;1Hxyz\x1b[1;5H\x1b[K世"))
	want := []string{"0123世", "ab", "xyz"}
	if got := term.Lines(); strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("got %q, want %q", got, want)
	}
	// The alternate screen starts blank and gives the main one back.
	term.Write([]byte("\x1b[?1049hALT\x1b[?1049l"))
	if got := term.Lines(); got[0] != "0123世" {
		t.Errorf("after the alternate screen the main one shows %q", got)
	}
	// Strings and private sequences draw nothing.
	term.Write([]byte("\x1b[H\x1b]0;title\x07\x1b[?2026h\x1b_apc\x1b\\\x1b[>1u\x1b[2 qQ"))
	if got := term.Lines(); got[0] != "Q123世" {
		t.Errorf("got %q, want Q123世", got[0])
	}
}
