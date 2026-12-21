package e2e

import (
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
)

// vt is a small terminal emulator: as much of xterm as Bubble Tea's renderer
// and a tmux client draw with, so a test reads the TUI's screen as the
// developer sees it. The renderer redraws only the cells that changed, so
// the bytes it writes don't hold whole lines of text; the screen does.
//
// It keeps text only: colours and other attributes are dropped. The tab
// stops are every eight columns, as a terminal starts with them.
type vt struct {
	mu sync.Mutex

	w, h int
	// screen is the buffer shown: main, or alt while the alternate screen
	// is on. A cell holds what is drawn in it; the cell after a wide
	// character holds "".
	screen    [][]string
	main, alt [][]string
	altOn     bool

	x, y int
	// wrapNext is set once a character was written in the last column:
	// the next one goes on the next line.
	wrapNext bool
	// top and bottom are the scrolling region's first and last lines.
	top, bottom int
	autowrap    bool
	insert      bool
	savedX      int
	savedY      int
	last        string // the last character drawn, for REP

	// The parser's state, and what it has gathered of a sequence.
	state  vtState
	params []byte
	inter  []byte
	priv   byte
	pend   []byte // the start of a UTF-8 character split across writes
}

type vtState int

const (
	vtGround vtState = iota
	vtEscape
	vtEscapeSkip // ESC ( and the like, which take one more byte
	vtCSI
	vtString    // OSC, DCS, APC, PM and SOS, up to the string terminator
	vtStringEsc // ESC inside a string, which may start the terminator
)

func newVT(w, h int) *vt {
	t := &vt{w: w, h: h}
	t.reset()
	return t
}

func (t *vt) blank() [][]string {
	b := make([][]string, t.h)
	for i := range b {
		b[i] = t.blankLine()
	}
	return b
}

func (t *vt) blankLine() []string {
	l := make([]string, t.w)
	for i := range l {
		l[i] = " "
	}
	return l
}

func (t *vt) reset() {
	t.main, t.alt = t.blank(), t.blank()
	t.screen, t.altOn = t.main, false
	t.x, t.y, t.wrapNext = 0, 0, false
	t.top, t.bottom = 0, t.h-1
	t.autowrap, t.insert = true, false
	t.savedX, t.savedY = 0, 0
	t.state = vtGround
}

// Write takes in what the program wrote.
func (t *vt) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	data := p
	if len(t.pend) > 0 {
		data = append(t.pend, p...)
		t.pend = nil
	}
	for i := 0; i < len(data); {
		b := data[i]
		if t.state == vtGround && b >= 0x80 {
			if !utf8.FullRune(data[i:]) {
				t.pend = append([]byte(nil), data[i:]...)
				break
			}
			r, n := utf8.DecodeRune(data[i:])
			i += n
			if r != utf8.RuneError {
				t.print(string(r))
			}
			continue
		}
		t.byte(b)
		i++
	}
	return len(p), nil
}

// byte handles one byte outside a UTF-8 character.
func (t *vt) byte(b byte) {
	switch t.state {
	case vtGround:
		switch {
		case b == 0x1b:
			t.state = vtEscape
		case b < 0x20 || b == 0x7f:
			t.control(b)
		default:
			t.print(string(rune(b)))
		}
	case vtEscape:
		t.escape(b)
	case vtEscapeSkip:
		t.state = vtGround
	case vtCSI:
		switch {
		case b == 0x1b:
			t.state = vtEscape
		case b < 0x20:
			t.control(b)
		case b >= 0x30 && b <= 0x3f:
			if len(t.params) == 0 && (b == '?' || b == '>' || b == '<' || b == '=') {
				t.priv = b
			} else {
				t.params = append(t.params, b)
			}
		case b >= 0x20 && b <= 0x2f:
			t.inter = append(t.inter, b)
		case b >= 0x40 && b <= 0x7e:
			t.state = vtGround
			t.csi(b)
		}
	case vtString:
		switch b {
		case 0x07:
			t.state = vtGround
		case 0x1b:
			t.state = vtStringEsc
		}
	case vtStringEsc:
		if b == '\\' {
			t.state = vtGround
		} else if b != 0x1b {
			t.state = vtString
		}
	}
}

func (t *vt) control(b byte) {
	switch b {
	case '\b':
		t.wrapNext = false
		if t.x > 0 {
			t.x--
		}
	case '\t':
		t.wrapNext = false
		t.x = min((t.x/8+1)*8, t.w-1)
	case '\n', '\v', '\f':
		t.wrapNext = false
		t.lineFeed()
	case '\r':
		t.wrapNext = false
		t.x = 0
	}
}

func (t *vt) escape(b byte) {
	t.state = vtGround
	switch b {
	case '[':
		t.state, t.params, t.inter, t.priv = vtCSI, t.params[:0], t.inter[:0], 0
	case ']', 'P', '_', '^', 'X':
		t.state = vtString
	case '(', ')', '*', '+', '-', '.', '/', '#', '%', ' ':
		t.state = vtEscapeSkip
	case '7':
		t.savedX, t.savedY = t.x, t.y
	case '8':
		t.moveTo(t.savedX, t.savedY)
	case 'D':
		t.wrapNext = false
		t.lineFeed()
	case 'E':
		t.wrapNext = false
		t.x = 0
		t.lineFeed()
	case 'M':
		t.wrapNext = false
		t.reverseIndex()
	case 'c':
		t.reset()
	}
}

// param returns the n-th parameter, or def when it is missing or zero.
func (t *vt) param(n, def int) int {
	fields := strings.Split(string(t.params), ";")
	if n >= len(fields) {
		return def
	}
	f, _, _ := strings.Cut(fields[n], ":")
	v, err := strconv.Atoi(f)
	if err != nil || v == 0 {
		return def
	}
	return v
}

func (t *vt) csi(final byte) {
	if len(t.inter) > 0 {
		return
	}
	if t.priv == '?' {
		switch final {
		case 'h', 'l':
			t.privateMode(final == 'h')
		}
		return
	}
	if t.priv != 0 {
		return
	}
	n := t.param(0, 1)
	switch final {
	case '@': // ICH
		t.insertCells(n)
	case 'A': // CUU
		t.wrapNext = false
		if t.y >= t.top {
			t.y = max(t.y-n, t.top)
		} else {
			t.y = max(t.y-n, 0)
		}
	case 'B', 'e': // CUD, VPR
		t.wrapNext = false
		if t.y <= t.bottom {
			t.y = min(t.y+n, t.bottom)
		} else {
			t.y = min(t.y+n, t.h-1)
		}
	case 'C', 'a': // CUF, HPR
		t.wrapNext = false
		t.x = min(t.x+n, t.w-1)
	case 'D': // CUB
		t.wrapNext = false
		t.x = max(t.x-n, 0)
	case 'E': // CNL
		t.moveTo(0, min(t.y+n, t.h-1))
	case 'F': // CPL
		t.moveTo(0, max(t.y-n, 0))
	case 'G', '`': // CHA, HPA
		t.moveTo(n-1, t.y)
	case 'H', 'f': // CUP
		t.moveTo(t.param(1, 1)-1, n-1)
	case 'I': // CHT
		t.wrapNext = false
		t.x = min((t.x/8+n)*8, t.w-1)
	case 'Z': // CBT
		t.wrapNext = false
		for ; n > 0 && t.x > 0; n-- {
			t.x = (t.x - 1) / 8 * 8
		}
	case 'd': // VPA
		t.moveTo(t.x, n-1)
	case 'J':
		t.eraseDisplay(t.param(0, 0))
	case 'K':
		t.eraseLine(t.param(0, 0))
	case 'L': // IL
		t.insertLines(n)
	case 'M': // DL
		t.deleteLines(n)
	case 'P': // DCH
		t.deleteCells(n)
	case 'S': // SU
		t.scrollUp(t.top, t.bottom, n)
	case 'T': // SD
		t.scrollDown(t.top, t.bottom, n)
	case 'X': // ECH
		t.wrapNext = false
		for i := t.x; i < min(t.x+n, t.w); i++ {
			t.screen[t.y][i] = " "
		}
	case 'b': // REP
		if t.last != "" {
			for range n {
				t.print(t.last)
			}
		}
	case 'h', 'l':
		if t.param(0, 0) == 4 { // IRM
			t.insert = final == 'h'
		}
	case 'r': // DECSTBM
		top, bottom := t.param(0, 1)-1, t.param(1, t.h)-1
		if top < bottom && bottom < t.h {
			t.top, t.bottom = top, bottom
		} else {
			t.top, t.bottom = 0, t.h-1
		}
		t.moveTo(0, 0)
	case 's':
		if len(t.params) == 0 {
			t.savedX, t.savedY = t.x, t.y
		}
	case 'u':
		if len(t.params) == 0 {
			t.moveTo(t.savedX, t.savedY)
		}
	}
}

func (t *vt) privateMode(on bool) {
	for _, f := range strings.Split(string(t.params), ";") {
		switch f {
		case "7":
			t.autowrap = on
		case "47", "1047", "1049":
			if on == t.altOn {
				continue
			}
			if on {
				if f == "1049" {
					t.savedX, t.savedY = t.x, t.y
				}
				t.alt = t.blank()
				t.screen, t.altOn = t.alt, true
			} else {
				t.screen, t.altOn = t.main, false
				if f == "1049" {
					t.moveTo(t.savedX, t.savedY)
				}
			}
		}
	}
}

func (t *vt) moveTo(x, y int) {
	t.wrapNext = false
	t.x = min(max(x, 0), t.w-1)
	t.y = min(max(y, 0), t.h-1)
}

func (t *vt) lineFeed() {
	switch {
	case t.y == t.bottom:
		t.scrollUp(t.top, t.bottom, 1)
	case t.y < t.h-1:
		t.y++
	}
}

func (t *vt) reverseIndex() {
	switch {
	case t.y == t.top:
		t.scrollDown(t.top, t.bottom, 1)
	case t.y > 0:
		t.y--
	}
}

// scrollUp moves lines top to bottom up by n, with blank lines below.
func (t *vt) scrollUp(top, bottom, n int) {
	n = min(n, bottom-top+1)
	copy(t.screen[top:bottom+1], t.screen[top+n:bottom+1])
	for i := bottom - n + 1; i <= bottom; i++ {
		t.screen[i] = t.blankLine()
	}
}

// scrollDown moves lines top to bottom down by n, with blank lines above.
func (t *vt) scrollDown(top, bottom, n int) {
	n = min(n, bottom-top+1)
	copy(t.screen[top+n:bottom+1], t.screen[top:bottom+1-n])
	for i := top; i < top+n; i++ {
		t.screen[i] = t.blankLine()
	}
}

func (t *vt) insertLines(n int) {
	t.wrapNext = false
	if t.y < t.top || t.y > t.bottom {
		return
	}
	t.scrollDown(t.y, t.bottom, n)
	t.x = 0
}

func (t *vt) deleteLines(n int) {
	t.wrapNext = false
	if t.y < t.top || t.y > t.bottom {
		return
	}
	t.scrollUp(t.y, t.bottom, n)
	t.x = 0
}

func (t *vt) insertCells(n int) {
	t.wrapNext = false
	line := t.screen[t.y]
	n = min(n, t.w-t.x)
	copy(line[t.x+n:], line[t.x:t.w-n])
	for i := t.x; i < t.x+n; i++ {
		line[i] = " "
	}
}

func (t *vt) deleteCells(n int) {
	t.wrapNext = false
	line := t.screen[t.y]
	n = min(n, t.w-t.x)
	copy(line[t.x:], line[t.x+n:])
	for i := t.w - n; i < t.w; i++ {
		line[i] = " "
	}
}

func (t *vt) eraseLine(mode int) {
	t.wrapNext = false
	from, to := 0, t.w
	switch mode {
	case 0:
		from = t.x
	case 1:
		to = t.x + 1
	}
	for i := from; i < to; i++ {
		t.screen[t.y][i] = " "
	}
}

func (t *vt) eraseDisplay(mode int) {
	t.wrapNext = false
	switch mode {
	case 0:
		t.eraseLine(0)
		for y := t.y + 1; y < t.h; y++ {
			t.screen[y] = t.blankLine()
		}
	case 1:
		t.eraseLine(1)
		for y := 0; y < t.y; y++ {
			t.screen[y] = t.blankLine()
		}
	default:
		for y := range t.screen {
			t.screen[y] = t.blankLine()
		}
	}
}

// print draws a character at the cursor and moves past it.
func (t *vt) print(s string) {
	width := ansi.StringWidth(s)
	if width == 0 {
		// A combining mark joins the character before it.
		if x := t.x - 1; x >= 0 && !t.wrapNext {
			t.screen[t.y][x] += s
		} else if t.wrapNext {
			t.screen[t.y][t.x] += s
		}
		return
	}
	if t.wrapNext {
		t.wrapNext = false
		if t.autowrap {
			t.x = 0
			t.lineFeed()
		}
	}
	if width > 1 && t.x+width > t.w {
		if !t.autowrap {
			t.x = t.w - width
		} else {
			t.screen[t.y][t.x] = " "
			t.x = 0
			t.lineFeed()
		}
	}
	line := t.screen[t.y]
	if t.insert {
		copy(line[t.x+width:], line[t.x:t.w-width])
	}
	// Overwriting half of a wide character blanks the other half.
	if line[t.x] == "" && t.x > 0 {
		line[t.x-1] = " "
	}
	if end := t.x + width; end < t.w && line[end] == "" {
		line[end] = " "
	}
	line[t.x] = s
	for i := 1; i < width; i++ {
		line[t.x+i] = ""
	}
	t.last = s
	t.x += width
	if t.x >= t.w {
		t.x = t.w - 1
		t.wrapNext = true
	}
}

// Lines returns the screen's lines, without their trailing blanks.
func (t *vt) Lines() []string {
	t.mu.Lock()
	defer t.mu.Unlock()
	out := make([]string, len(t.screen))
	for i, l := range t.screen {
		out[i] = strings.TrimRight(strings.Join(l, ""), " ")
	}
	return out
}

// String is the screen, one line after another.
func (t *vt) String() string { return strings.Join(t.Lines(), "\n") }
