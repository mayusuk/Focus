// Package diff reads git's unified diff format: what `git diff --merge-base`
// prints in a session's worktree and what `gh pr diff` prints for its pull
// request. Both are git's format, so one parser serves the worktree and the
// PR views (plan.md, K8).
//
// The file list comes first. Parse reads the file headers and counts each
// file's added and removed lines without building any hunk lines, so a very
// large diff opens at once (spec.md, Edge cases). A File's hunks are parsed
// when they are first asked for, and kept.
//
// The input must use git's a/ prefix on old paths and b/ on new ones, which
// `git diff` prints unless diff.noprefix, diff.mnemonicPrefix or --no-prefix
// is set; any other prefix is an error. A developer's gitconfig can change
// git's output in other ways too, so callers that run `git diff` pin it with
// --src-prefix=a/ --dst-prefix=b/ --no-color --no-ext-diff --submodule=short
// -M. Without --submodule=short, diff.submodule=log or diff prints
// "Submodule ..." lines with no "diff --git" header, which Parse refuses.
// Combined diffs of merges ("@@@") are not read.
package diff

import (
	"bytes"
	"errors"
	"fmt"
	"sync"
)

// UnifiedDiff is a parsed diff: its files, in the order the diff lists them.
type UnifiedDiff struct {
	Files []*File
}

// Status says what happened to a file.
type Status int

// A file is Modified unless its header says otherwise. A file whose mode
// changed along with its content is Modified, with OldMode and NewMode set;
// ModeChanged means only the mode changed. Binary content is the File's
// Binary flag, since a binary file can also be added, deleted or renamed.
const (
	Modified Status = iota
	Added
	Deleted
	Renamed
	Copied
	ModeChanged
)

func (s Status) String() string {
	switch s {
	case Modified:
		return "modified"
	case Added:
		return "added"
	case Deleted:
		return "deleted"
	case Renamed:
		return "renamed"
	case Copied:
		return "copied"
	case ModeChanged:
		return "mode changed"
	}
	return fmt.Sprintf("Status(%d)", int(s))
}

// Range is a byte range [Start, End) in the raw diff.
type Range struct {
	Start, End int
}

// File is one file in a diff.
type File struct {
	// OldPath and NewPath are the file's paths in the repository, without
	// git's a/ and b/ prefixes. OldPath is empty for an added file and
	// NewPath for a deleted one.
	OldPath, NewPath string
	Status           Status
	// Binary is set when git printed "Binary files … differ" or a binary
	// patch instead of hunks.
	Binary bool
	// OldMode and NewMode are the octal modes git printed ("100644"), or
	// empty when the header gave none: a modified file whose mode did not
	// change has neither.
	OldMode, NewMode string
	// Similarity is the percentage git printed for a rename or copy.
	Similarity int
	// Added and Removed count the file's added and removed lines.
	Added, Removed int
	// HunkBytes is where the file's hunks are in the raw diff. It is empty,
	// at the end of the file's header, when the file has no hunks.
	HunkBytes Range

	raw   []byte
	line  int // line number of HunkBytes.Start
	once  sync.Once
	hunks []Hunk
	err   error
}

// Path is the file's path for display: the new path unless it was deleted.
func (f *File) Path() string {
	if f.Status == Deleted {
		return f.OldPath
	}
	return f.NewPath
}

// Hunk is one hunk of a file's changes.
type Hunk struct {
	// OldStart and OldLines give the hunk's lines in the old file, and
	// NewStart and NewLines in the new one. A count of zero (a file added
	// or deleted) has a start of 0.
	OldStart, OldLines int
	NewStart, NewLines int
	// Section is the text git prints after the second "@@": usually the
	// enclosing function's line.
	Section string
	Lines   []Line
}

// LineKind says what a Line of a hunk is.
type LineKind int

const (
	Context   LineKind = iota // in both files
	AddedLine                 // only in the new file
	Removed                   // only in the old file
	// NoNewline is git's "\ No newline at end of file". It belongs to the
	// line before it, and has no line numbers of its own.
	NoNewline
)

func (k LineKind) String() string {
	switch k {
	case Context:
		return "context"
	case AddedLine:
		return "added"
	case Removed:
		return "removed"
	case NoNewline:
		return "no newline"
	}
	return fmt.Sprintf("LineKind(%d)", int(k))
}

// Line is one line of a hunk.
type Line struct {
	Kind LineKind
	// Text is the line without git's leading marker and without its "\n".
	// A "\r" before the "\n" is part of the file's content, so it stays:
	// a file with CRLF line ends has lines that end in "\r". For NoNewline,
	// Text is git's message, without the leading "\ ".
	Text string
	// OldLine and NewLine are the line's numbers in the old and new files,
	// or 0 on the side the line is not in.
	OldLine, NewLine int
}

// ParseError is a diff that is not in git's format. It names the line.
type ParseError struct {
	Line int    // 1-based; one past the last line when the diff ends early
	Text string // the line, cut short when it is long; empty at the end
	Msg  string
}

func (e *ParseError) Error() string {
	if e.Text == "" {
		return fmt.Sprintf("diff: line %d: %s", e.Line, e.Msg)
	}
	return fmt.Sprintf("diff: line %d: %s: %q", e.Line, e.Msg, e.Text)
}

// Parse reads a diff's file list: each file's paths, status, modes, counts
// and where its hunks are. It checks every hunk against its header's counts
// but builds no hunk lines; File.Hunks does that for one file. The files
// keep a reference to raw, which must not change afterwards. An empty diff
// has no files.
func Parse(raw []byte) (*UnifiedDiff, error) {
	d := &UnifiedDiff{}
	s := &scanner{raw: raw}
	for s.next() {
		if !bytes.HasPrefix(s.line, []byte("diff --git ")) {
			return nil, s.errorf(`expected "diff --git"`)
		}
		f, err := parseFile(s, raw)
		if err != nil {
			return nil, err
		}
		d.Files = append(d.Files, f)
	}
	return d, nil
}

// Hunks returns the file's hunks, parsing them the first time it is called.
// It is safe to call from several goroutines.
func (f *File) Hunks() ([]Hunk, error) {
	f.once.Do(func() {
		r := f.HunkBytes
		if r.Start == r.End {
			return
		}
		s := &scanner{raw: f.raw[:r.End], pos: r.Start, lineNo: f.line - 1}
		text := string(f.raw[r.Start:r.End])
		f.hunks, _, _, f.err = parseHunks(s, text, r.Start)
		if f.err == nil && s.pos != r.End {
			f.err = s.errorf("unexpected line after the file's hunks")
		}
	})
	return f.hunks, f.err
}

// parseFile reads one file, from its "diff --git" line, which s is on, to
// the line before the next file's.
func parseFile(s *scanner, raw []byte) (*File, error) {
	f := &File{raw: raw}
	headerLine := s.lineNo
	headerText := s.line
	if old, new, ok := gitHeaderNames(s.line[len("diff --git "):]); ok {
		f.OldPath = old
		f.NewPath = new
	}
	var sawPatch, sawBinary, sawDetail bool
header:
	for s.next() {
		line := trimCR(s.line)
		if bytes.HasPrefix(line, []byte("diff --git ")) {
			s.unread()
			break
		}
		sawDetail = true
		if ph, ok := matchPathHeader(line); ok {
			f.Status = ph.status
			p := &f.NewPath
			if ph.old {
				p = &f.OldPath
			}
			if err := setPlainPath(s, p, line[len(ph.prefix):]); err != nil {
				return nil, err
			}
			continue
		}
		switch {
		case hasPrefix(line, "old mode "):
			f.OldMode = string(line[len("old mode "):])
		case hasPrefix(line, "new mode "):
			f.NewMode = string(line[len("new mode "):])
		case hasPrefix(line, "deleted file mode "):
			f.Status = Deleted
			f.OldMode = string(line[len("deleted file mode "):])
		case hasPrefix(line, "new file mode "):
			f.Status = Added
			f.NewMode = string(line[len("new file mode "):])
		case hasPrefix(line, "similarity index "), hasPrefix(line, "dissimilarity index "):
			pct := line[bytes.LastIndexByte(line, ' ')+1:]
			n, ok := atoi(bytes.TrimSuffix(pct, []byte("%")))
			if !ok || len(pct) == 0 || pct[len(pct)-1] != '%' || n > 100 {
				return nil, s.errorf("bad similarity index")
			}
			if line[0] == 'd' {
				n = 100 - n
			}
			f.Similarity = n
		case hasPrefix(line, "index "):
			// Blob hashes, and the mode when it did not change: nothing the
			// viewer shows.
		case hasPrefix(line, "Binary files ") && bytes.HasSuffix(line, []byte(" differ")):
			f.Binary = true
			sawBinary = true
			break header
		case hasPrefix(line, "GIT binary patch"):
			// --binary output: base85 data up to the next file. Its
			// alphabet has no space, so no data line starts "diff --git ".
			f.Binary = true
			sawBinary = true
			for s.next() {
				if bytes.HasPrefix(s.line, []byte("diff --git ")) {
					s.unread()
					break
				}
			}
			break header
		case hasPrefix(line, "--- "):
			if err := setPatchPath(s, f, &f.OldPath, line[len("--- "):], 'a', Added); err != nil {
				return nil, err
			}
			if !s.next() {
				return nil, s.errorf(`expected "+++" after "---"`)
			}
			line = trimCR(s.line)
			if !hasPrefix(line, "+++ ") {
				return nil, s.errorf(`expected "+++" after "---"`)
			}
			if err := setPatchPath(s, f, &f.NewPath, line[len("+++ "):], 'b', Deleted); err != nil {
				return nil, err
			}
			sawPatch = true
			break header
		default:
			return nil, s.errorf("unexpected line in a file header")
		}
	}

	f.HunkBytes = Range{Start: s.pos, End: s.pos}
	f.line = s.lineNo + 1
	if sawPatch {
		var err error
		_, f.Added, f.Removed, err = parseHunks(s, "", 0)
		if err != nil {
			return nil, err
		}
		if s.pos == f.HunkBytes.Start {
			s.next()
			return nil, s.errorf(`expected a hunk ("@@") after "+++"`)
		}
		f.HunkBytes.End = s.pos
	}
	if !sawDetail {
		return nil, &ParseError{Line: headerLine, Text: clip(headerText), Msg: `"diff --git" with nothing after it`}
	}

	switch f.Status {
	case Added:
		f.OldPath = ""
	case Deleted:
		f.NewPath = ""
	case Modified:
		if !sawPatch && !sawBinary && f.OldMode != "" && f.NewMode != "" && f.OldMode != f.NewMode {
			f.Status = ModeChanged
		}
	}
	if f.OldPath == "" && f.NewPath == "" {
		return nil, &ParseError{Line: headerLine, Text: clip(headerText), Msg: "cannot tell the file's name"}
	}
	return f, nil
}

// parseHunks reads hunks from s until a line that does not start one, which
// it leaves unread. With text, which holds the raw diff from offset base on,
// it builds the hunks' lines; without, it only checks and counts them.
func parseHunks(s *scanner, text string, base int) (hunks []Hunk, added, removed int, err error) {
	build := text != ""
	for s.next() {
		if !bytes.HasPrefix(s.line, []byte("@@ ")) {
			s.unread()
			break
		}
		var h Hunk
		var section []byte
		var ok bool
		h.OldStart, h.OldLines, h.NewStart, h.NewLines, section, ok = parseHunkHeader(trimCR(s.line))
		if !ok {
			return nil, 0, 0, s.errorf("bad hunk header")
		}
		if build {
			h.Section = string(section)
			h.Lines = make([]Line, 0, h.OldLines+h.NewLines)
		}
		oldNo, newNo := h.OldStart, h.NewStart
		oldLeft, newLeft := h.OldLines, h.NewLines
		prevContent := false
		for oldLeft > 0 || newLeft > 0 || s.peekMarker() {
			if !s.next() {
				return nil, 0, 0, s.errorf("the diff ends inside a hunk: %d old and %d new lines are missing", oldLeft, newLeft)
			}
			kind := Context
			if len(s.line) > 0 {
				switch s.line[0] {
				case ' ':
				case '-':
					kind = Removed
				case '+':
					kind = AddedLine
				case '\\':
					kind = NoNewline
				default:
					return nil, 0, 0, s.errorf("unexpected line in a hunk")
				}
			}
			ln := Line{Kind: kind}
			switch kind {
			case Context:
				if oldLeft == 0 || newLeft == 0 {
					return nil, 0, 0, s.errorf("more lines than the hunk header counts")
				}
				ln.OldLine, ln.NewLine = oldNo, newNo
				oldNo++
				newNo++
				oldLeft--
				newLeft--
			case Removed:
				if oldLeft == 0 {
					return nil, 0, 0, s.errorf("more removed lines than the hunk header counts")
				}
				ln.OldLine = oldNo
				oldNo++
				oldLeft--
				removed++
			case AddedLine:
				if newLeft == 0 {
					return nil, 0, 0, s.errorf("more added lines than the hunk header counts")
				}
				ln.NewLine = newNo
				newNo++
				newLeft--
				added++
			case NoNewline:
				if !prevContent {
					return nil, 0, 0, s.errorf(`"\ No newline" does not follow a line`)
				}
			}
			prevContent = kind != NoNewline
			if build {
				from := s.start - base
				if len(s.line) > 0 {
					from++
				}
				if kind == NoNewline && len(s.line) > 1 && s.line[1] == ' ' {
					from++
				}
				ln.Text = text[from : s.start-base+len(s.line)]
				h.Lines = append(h.Lines, ln)
			}
		}
		if build {
			hunks = append(hunks, h)
		}
	}
	return hunks, added, removed, nil
}

// parseHunkHeader reads "@@ -a[,b] +c[,d] @@[ section]". A missing count
// is 1.
func parseHunkHeader(line []byte) (oldStart, oldLines, newStart, newLines int, section []byte, ok bool) {
	rest := line[len("@@ "):]
	if oldStart, oldLines, rest, ok = parseRange(rest, '-'); !ok {
		return
	}
	if len(rest) == 0 || rest[0] != ' ' {
		return 0, 0, 0, 0, nil, false
	}
	if newStart, newLines, rest, ok = parseRange(rest[1:], '+'); !ok {
		return
	}
	if !bytes.HasPrefix(rest, []byte(" @@")) {
		return 0, 0, 0, 0, nil, false
	}
	rest = rest[len(" @@"):]
	if len(rest) > 0 {
		if rest[0] != ' ' {
			return 0, 0, 0, 0, nil, false
		}
		rest = rest[1:]
	}
	return oldStart, oldLines, newStart, newLines, rest, true
}

func parseRange(b []byte, sign byte) (start, count int, rest []byte, ok bool) {
	if len(b) == 0 || b[0] != sign {
		return 0, 0, nil, false
	}
	b = b[1:]
	i := digits(b)
	if start, ok = atoi(b[:i]); !ok {
		return 0, 0, nil, false
	}
	b = b[i:]
	count = 1
	if len(b) > 0 && b[0] == ',' {
		b = b[1:]
		i = digits(b)
		if count, ok = atoi(b[:i]); !ok {
			return 0, 0, nil, false
		}
		b = b[i:]
	}
	return start, count, b, true
}

func digits(b []byte) int {
	i := 0
	for i < len(b) && b[i] >= '0' && b[i] <= '9' {
		i++
	}
	return i
}

// atoi reads a non-empty run of decimal digits, up to nine of them, so no
// count can overflow or ask for a huge allocation.
func atoi(b []byte) (int, bool) {
	if len(b) == 0 || len(b) > 9 {
		return 0, false
	}
	n := 0
	for _, c := range b {
		if c < '0' || c > '9' {
			return 0, false
		}
		n = n*10 + int(c-'0')
	}
	return n, true
}

// setPatchPath reads the name on a "---" (side 'a') or "+++" (side 'b') line
// into *p. /dev/null marks the file added (on "---") or deleted (on "+++").
func setPatchPath(s *scanner, f *File, p *string, name []byte, side byte, devNull Status) error {
	if len(name) > 0 && name[0] == '"' {
		unq, rest, err := unquote(name)
		if err != nil || len(rest) != 0 && rest[0] != '\t' {
			return s.errorf("bad quoted file name")
		}
		return setPrefixed(s, p, unq, side)
	}
	// git ends a name that holds a space with a tab; other tools put a
	// timestamp after the tab.
	if i := bytes.IndexByte(name, '\t'); i >= 0 {
		name = name[:i]
	}
	if string(name) == "/dev/null" {
		if f.Status == Modified {
			f.Status = devNull
		}
		return nil
	}
	return setPrefixed(s, p, name, side)
}

// setPrefixed sets *p to name without side's prefix (a/ or b/), reusing *p
// when it already holds that name.
func setPrefixed(s *scanner, p *string, name []byte, side byte) error {
	name, ok := stripPrefix(name, side)
	if !ok {
		return s.errorf("file name has no %c/ prefix", side)
	}
	if string(name) != *p {
		*p = string(name)
	}
	return nil
}

// setPlainPath reads the name on a "rename from" or "copy to" line, which
// has no prefix.
func setPlainPath(s *scanner, p *string, name []byte) error {
	if len(name) > 0 && name[0] == '"' {
		unq, rest, err := unquote(name)
		if err != nil || len(rest) != 0 {
			return s.errorf("bad quoted file name")
		}
		name = unq
	}
	if len(name) == 0 {
		return s.errorf("empty file name")
	}
	if string(name) != *p {
		*p = string(name)
	}
	return nil
}

// A pathHeader is a header line that names one side's path, without a prefix.
type pathHeader struct {
	prefix string
	old    bool
	status Status
}

var pathHeaders = [...]pathHeader{
	{"rename from ", true, Renamed},
	{"rename to ", false, Renamed},
	{"rename old ", true, Renamed}, // git before 1.5.x
	{"rename new ", false, Renamed},
	{"copy from ", true, Copied},
	{"copy to ", false, Copied},
}

func matchPathHeader(line []byte) (pathHeader, bool) {
	for _, ph := range pathHeaders {
		if hasPrefix(line, ph.prefix) {
			return ph, true
		}
	}
	return pathHeader{}, false
}

// gitHeaderNames reads the two names on a "diff --git" line. Unquoted names
// may hold spaces, so the line is ambiguous unless both names are the same,
// as they are for every file without a rename or copy; those have "rename"
// or "copy" lines that name them. ok is false when the line can't be read.
func gitHeaderNames(rest []byte) (old, new string, ok bool) {
	rest = trimCR(rest)
	if len(rest) > 0 && rest[0] == '"' {
		a, after, err := unquote(rest)
		if err != nil || len(after) < 2 || after[0] != ' ' {
			return "", "", false
		}
		after = after[1:]
		b := after
		if after[0] == '"' {
			var tail []byte
			if b, tail, err = unquote(after); err != nil || len(tail) != 0 {
				return "", "", false
			}
		}
		an, ok1 := stripPrefix(a, 'a')
		bn, ok2 := stripPrefix(b, 'b')
		if !ok1 || !ok2 {
			return "", "", false
		}
		return string(an), string(bn), true
	}
	if len(rest)%2 == 0 {
		return "", "", false
	}
	mid := len(rest) / 2
	if rest[mid] != ' ' {
		return "", "", false
	}
	an, ok1 := stripPrefix(rest[:mid], 'a')
	bn, ok2 := stripPrefix(rest[mid+1:], 'b')
	if !ok1 || !ok2 || !bytes.Equal(an, bn) {
		return "", "", false
	}
	name := string(an)
	return name, name, true
}

// stripPrefix drops side's prefix from a name: 'a' for git's a/ on the old
// side, 'b' for b/ on the new. Any other first element is refused, so a diff
// printed with diff.noprefix fails instead of losing each path's first
// directory.
func stripPrefix(name []byte, side byte) ([]byte, bool) {
	if len(name) < 3 || name[0] != side || name[1] != '/' {
		return nil, false
	}
	return name[2:], true
}

// unquote reads a C-style quoted name from the start of b, as git prints a
// name with special characters (core.quotePath), and returns what follows.
func unquote(b []byte) (name, rest []byte, err error) {
	if len(b) == 0 || b[0] != '"' {
		return nil, nil, errBad
	}
	out := make([]byte, 0, len(b))
	for i := 1; i < len(b); i++ {
		c := b[i]
		switch c {
		case '"':
			return out, b[i+1:], nil
		case '\\':
			i++
			if i == len(b) {
				return nil, nil, errBad
			}
			switch e := b[i]; e {
			case 'a':
				out = append(out, '\a')
			case 'b':
				out = append(out, '\b')
			case 'f':
				out = append(out, '\f')
			case 'n':
				out = append(out, '\n')
			case 'r':
				out = append(out, '\r')
			case 't':
				out = append(out, '\t')
			case 'v':
				out = append(out, '\v')
			case '\\', '"':
				out = append(out, e)
			case '0', '1', '2', '3':
				if i+2 >= len(b) || !isOctal(b[i+1]) || !isOctal(b[i+2]) {
					return nil, nil, errBad
				}
				out = append(out, (e-'0')<<6|(b[i+1]-'0')<<3|(b[i+2]-'0'))
				i += 2
			default:
				return nil, nil, errBad
			}
		default:
			out = append(out, c)
		}
	}
	return nil, nil, errBad
}

var errBad = errors.New("bad quoted name")

func isOctal(c byte) bool { return c >= '0' && c <= '7' }

func hasPrefix(b []byte, prefix string) bool {
	return len(b) >= len(prefix) && string(b[:len(prefix)]) == prefix
}

func trimCR(b []byte) []byte {
	return bytes.TrimSuffix(b, []byte("\r"))
}

// clip cuts a line short for an error message.
func clip(b []byte) string {
	const max = 80
	if len(b) > max {
		return string(b[:max]) + "…"
	}
	return string(b)
}

// scanner walks the raw diff a line at a time, without copying.
type scanner struct {
	raw    []byte
	pos    int    // offset of the next line
	start  int    // offset of the current line
	line   []byte // the current line, without its "\n"
	lineNo int    // the current line's number, from 1
}

func (s *scanner) next() bool {
	if s.pos >= len(s.raw) {
		s.start = s.pos
		s.line = nil
		return false
	}
	s.start = s.pos
	if i := bytes.IndexByte(s.raw[s.pos:], '\n'); i >= 0 {
		s.line = s.raw[s.pos : s.pos+i]
		s.pos += i + 1
	} else {
		s.line = s.raw[s.pos:]
		s.pos = len(s.raw)
	}
	s.lineNo++
	return true
}

// unread steps back to before the current line, so next reads it again.
func (s *scanner) unread() {
	s.pos = s.start
	s.lineNo--
	s.line = nil
}

// peekMarker says whether the next line is a "\ No newline" marker.
func (s *scanner) peekMarker() bool {
	return s.pos < len(s.raw) && s.raw[s.pos] == '\\'
}

// errorf reports a problem on the current line, or past the end of the
// diff when there is none.
func (s *scanner) errorf(format string, args ...any) error {
	if s.line == nil && s.start >= len(s.raw) {
		return &ParseError{Line: s.lineNo + 1, Msg: fmt.Sprintf(format, args...)}
	}
	return &ParseError{Line: s.lineNo, Text: clip(s.line), Msg: fmt.Sprintf(format, args...)}
}
