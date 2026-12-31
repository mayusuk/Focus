package tui

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/x/ansi"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	extast "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/parser"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
	"golang.org/x/net/html"
)

// Glamour leaves two things out of what it draws: the address of a link written
// in HTML, and the text of a table's columns that don't fit. This file finds both
// and rewrites the Markdown, so that everything in it shows.

// markdownParser reads Markdown as Glamour does, and keeps where each link ends.
var markdownParser = func() parser.Parser {
	inline := parser.DefaultInlineParsers()
	for i, p := range inline {
		if p.Value == parser.NewLinkParser() {
			inline[i].Value = linkParser{parser.NewLinkParser()}
		}
	}
	return goldmark.New(goldmark.WithParser(parser.NewParser(parser.WithBlockParsers(parser.DefaultBlockParsers()...),
		parser.WithInlineParsers(inline...), parser.WithParagraphTransformers(parser.DefaultParagraphTransformers()...))),
		goldmark.WithExtensions(extension.Linkify, extension.Table,
			extension.Strikethrough, extension.TaskList, extension.DefinitionList)).Parser()
}()

// linkParser is goldmark's parser of links and images, which doesn't say where one
// ends. This one sets it as the attribute linkEnd.
type linkParser struct{ parser.InlineParser }

const linkEnd = "end"

func (p linkParser) Parse(parent ast.Node, block text.Reader, pc parser.Context) ast.Node {
	n := p.InlineParser.Parse(parent, block, pc)
	switch n.(type) {
	case *ast.Link, *ast.Image:
		_, after := block.Position()
		n.SetAttributeString(linkEnd, after.Start)
	}
	return n
}

// CloseBlock is part of goldmark's parser, which would else keep a [ that opens no
// link.
func (p linkParser) CloseBlock(parent ast.Node, block text.Reader, pc parser.Context) {
	p.InlineParser.(parser.CloseBlocker).CloseBlock(parent, block, pc)
}

// parseMarkdown is s as a tree, and the addresses that it defines for its links.
func parseMarkdown(s string) (ast.Node, parser.Context) {
	pc := parser.NewContext()
	return markdownParser.Parse(text.NewReader([]byte(s)), parser.WithContext(pc)), pc
}

// showAll is Markdown s with what Glamour leaves out written in another way: the
// address of each HTML link follows its text, and a table that would lose text at
// width columns is a code block of the table as written. draw renders Markdown.
func showAll(s string, width int, draw func(s string, width int) (string, error)) (string, error) {
	linked := showLinks(s)
	doc, pc := parseMarkdown(linked)
	var lossy []int
	for i, t := range tablesOf(doc) {
		loses, err := losesText(linked, t, pc, width, draw)
		if err != nil {
			return "", err
		}
		if loses {
			lossy = append(lossy, i)
		}
	}
	if len(lossy) == 0 {
		return linked, nil
	}
	return showLinks(fenceTables(s, lossy)), nil
}

// insertion is text to put into Markdown at a place.
type insertion struct {
	at   int
	text string
}

func insertAll(s string, ins []insertion) string {
	slices.SortStableFunc(ins, func(a, b insertion) int { return cmp.Compare(a.at, b.at) })
	var b strings.Builder
	at := 0
	for _, i := range ins {
		b.WriteString(s[at:i.at])
		b.WriteString(i.text)
		at = i.at
	}
	b.WriteString(s[at:])
	return b.String()
}

// showLinks is Markdown s in which the address of each <a href> follows its
// text, or its tag when nothing closes it, and in which a space keeps the address
// of each link and image apart from what shows after it.
func showLinks(s string) string {
	if !strings.ContainsAny(s, "<]") {
		return s
	}
	doc, _ := parseMarkdown(s)
	src := []byte(s)
	var out []insertion
	in := inline{s, map[int]rawTag{}, map[int]bool{}, map[int]bool{}}
	// ends are the links and images that show their address, and where each ends.
	type end struct {
		n  ast.Node
		at int
	}
	var ends []end
	// open is the link that waits for its </a>, and opened where its tag ends.
	open, opened := "", 0
	unclosed := func() {
		if open != "" {
			out = append(out, insertion{opened, emptyLink(open) + space(s, opened)})
			in.addresses[opened] = true
		}
		open = ""
	}
	// image is the image that the walk is in. Its text shows without addresses.
	var image ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if n == image {
				image = nil
			}
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.RawHTML:
			at := n.Segments.At(n.Segments.Len() - 1).Stop
			tag := string(n.Segments.Value(src))
			name, _ := tagAt(tag)
			in.tags[n.Segments.At(0).Start] = rawTag{name, at}
			switch address, closes := anchor(tag); {
			case closes && open != "":
				out = append(out, insertion{at, emptyLink(open)})
				in.addresses[at] = true
				ends = append(ends, end{n, at})
				open = ""
			case address != "":
				unclosed()
				open, opened = address, at
			}
		case *ast.HTMLBlock:
			unclosed()
			out = append(out, blockLinks(s, src, n)...)
		case *ast.Link, *ast.Image:
			at, _ := n.AttributeString(linkEnd)
			if image == nil && showsAddress(n) {
				ends = append(ends, end{n, at.(int)})
				in.spaced[n.Pos()] = startsWithSpace(n, src)
			}
			if n.Kind() == ast.KindImage && image == nil {
				image = n
			}
		case *ast.AutoLink:
			// A bare address shows as it is written, with what follows it.
			if at := n.Pos(); image == nil && s[at] == '<' {
				ends = append(ends, end{n, at + len("<>") + len(n.Label(src))})
			}
		}
		return ast.WalkContinue, nil
	})
	unclosed()
	for _, e := range ends {
		out = append(out, in.gapAfter(e.n, e.at))
	}
	return insertAll(s, out)
}

// showsAddress reports whether Glamour shows the address of the link or image n:
// not an empty one, nor that of a link within the page.
func showsAddress(n ast.Node) bool {
	if n, ok := n.(*ast.Image); ok {
		return len(n.Destination) > 0
	}
	address := string(n.(*ast.Link).Destination)
	if !strings.HasPrefix(address, "#") {
		return address != ""
	}
	u, err := url.Parse(address)
	return err == nil && "#"+u.Fragment != address
}

// startsWithSpace reports whether Glamour draws a space first for the link or image
// n, which shows its address: the one before the address when it has no text, or the
// one that its text starts with.
func startsWithSpace(n ast.Node, src []byte) bool {
	child := n.FirstChild()
	for child != nil && child.Kind() == ast.KindRawHTML {
		child = child.NextSibling()
	}
	if child == nil {
		return true
	}
	if n.Kind() == ast.KindImage {
		return false // Its text has Image: before it.
	}
	switch child := child.(type) {
	case *ast.Text:
		return bytes.HasPrefix(child.Segment.Value(src), []byte(" "))
	case *ast.Image:
		return showsAddress(child) && startsWithSpace(child, src)
	}
	return false
}

// bareImage reports whether tag is an <img> of which only the address shows, with
// the space that Glamour writes before it.
func bareImage(tag string) bool {
	z := html.NewTokenizer(strings.NewReader(tag))
	z.Next()
	src, alt := "", ""
	for _, a := range z.Token().Attr {
		switch a.Key {
		case "src":
			src = strings.TrimSpace(a.Val)
		case "alt":
			alt = strings.TrimSpace(a.Val)
		}
	}
	return src != "" && alt == ""
}

// anchor reads an HTML tag: the address of an <a>, or whether it is an </a>. An
// address within the page leads nowhere here, and doesn't count.
func anchor(tag string) (address string, closes bool) {
	z := html.NewTokenizer(strings.NewReader(tag))
	z.Next()
	t := z.Token()
	if t.Data != "a" {
		return "", false
	}
	return href(t), t.Type == html.EndTagToken
}

func href(t html.Token) string {
	for _, a := range t.Attr {
		if v := strings.Join(strings.Fields(a.Val), ""); a.Key == "href" && !strings.HasPrefix(v, "#") {
			return v
		}
	}
	return ""
}

// emptyLink is a Markdown link without text, of which only the address shows.
// Glamour shows a character reference in one as it is written, so an & needs no
// escape.
func emptyLink(address string) string {
	return "[](<" + strings.NewReplacer(`\`, `\\`, "<", `\<`, ">", `\>`, "|", `\|`).Replace(address) + ">)"
}

// tagAt is the name and the size of the HTML tag or comment that s starts with. The
// size is 0 when s starts with something else. It is for tags that the Markdown
// parser found, and for HTML blocks, since it takes more for a tag than Markdown
// does.
func tagAt(s string) (name string, size int) {
	z := html.NewTokenizer(strings.NewReader(s))
	if t := z.Next(); t == html.TextToken || t == html.ErrorToken || !bytes.HasSuffix(z.Raw(), []byte(">")) {
		return "", 0
	}
	size = len(z.Raw())
	tag, _ := z.TagName()
	return string(tag), size
}

// rawTag is an HTML tag or comment in running text, and where it ends.
type rawTag struct {
	name string
	end  int
}

// inline is Markdown whose links are being shown. tags are the tags in its running
// text, by where they start: Markdown takes fewer things for a tag than HTML does,
// and shows the < of any other. addresses are the places where the address of an
// HTML link goes, each with a space before it. spaced are the places where a link or
// image starts that Glamour draws with a space first.
type inline struct {
	s         string
	tags      map[int]rawTag
	addresses map[int]bool
	spaced    map[int]bool
}

// space is a space to put at the byte at of the running text s. A # that follows
// gets a backslash, since at the end of a heading a # after a space closes it, and
// doesn't show.
func space(s string, at int) string {
	if strings.HasPrefix(s[at:], "#") {
		return ` \`
	}
	return " "
}

// gapLook is how many bytes gapBefore looks at, so that thousands of tags take no
// time.
const gapLook = 300

// gapBefore is the space that keeps an address apart from what is at the byte at
// of s, by what of it shows. None is needed before white space, a mark that closes
// something, or marks such as a full stop that end the sentence or a part of it, or
// that close something in some languages and open it in others, such as “ and ». A
// mark with more right after it, as in .com or ![an image](/a), ends nothing. in is
// nil in an HTML block.
func gapBefore(s string, at int, in *inline) string {
	gap := " "
	if in != nil {
		gap = space(s, at)
	}
	stop := min(len(s), at+gapLook)
	marked := false
	for at < stop {
		if in != nil && in.spaced[at] {
			return ""
		}
		if s[at] == '<' {
			var tag rawTag
			if in != nil {
				tag = in.tags[at]
			} else if name, size := tagAt(s[at:stop]); size > 0 {
				tag = rawTag{name, at + size}
			}
			if tag.name == "img" && tag.end <= stop && bareImage(s[at:tag.end]) {
				return ""
			}
			if tag.name == "br" || in != nil && in.addresses[tag.end] {
				return ""
			}
			if tag.end == 0 || tag.end > stop || tag.name == "img" {
				return gap
			}
			at = tag.end
			continue
		}
		r, size, literal := shownAt(s[at:stop], in != nil)
		switch {
		case unicode.IsSpace(r) || closes(r):
			return ""
		case strings.ContainsRune(".,;:!?>＞", r) || unicode.Is(unicode.Quotation_Mark, r):
			marked = true
		case marked && !literal && strings.ContainsRune("*_~", r): // may end emphasis after the mark
		default:
			return gap
		}
		at += size
	}
	if len(s) > stop {
		return gap // What follows isn't known.
	}
	return ""
}

// closes reports whether r ends an address, whatever follows: a closing bracket or
// quote, or a mark that ends a sentence or a part of it and is in no address, such
// as the full stop of Chinese. German and Danish open quotes with » and ›, so those
// don't count.
func closes(r rune) bool {
	return strings.ContainsRune("'\"…", r) || unicode.In(r, unicode.Pe, unicode.Pf) && !strings.ContainsRune("»›", r) ||
		r > unicode.MaxASCII && unicode.Is(unicode.Terminal_Punctuation, r)
}

// shownAt is the character that shows for the start of s, and its size in s. It is
// literal when s has it as a character reference, or after a backslash if escapes.
func shownAt(s string, escapes bool) (r rune, size int, literal bool) {
	r, size = utf8.DecodeRuneInString(s)
	switch {
	case r == '\\' && escapes && len(s) > 1 && util.IsPunct(s[1]):
		return rune(s[1]), 2, true
	case r == '&':
		if ref := charRef.FindString(s); strings.HasPrefix(s, ref) && html.UnescapeString(ref) != ref {
			r, _ = utf8.DecodeRuneInString(html.UnescapeString(ref))
			return r, len(ref), true
		}
	}
	return r, size, false
}

// strike are the marks that end struck text.
var strike = regexp.MustCompile(`^~{1,2}`)

// gapAfter is gapBefore for the link, image or tag n, which ends at the byte at. It
// goes after the marks that end there with n, as in **<a>word</a>**, which a space
// before them would undo.
func (in *inline) gapAfter(n ast.Node, at int) insertion {
	tags, end := 0, at
	for {
		for next := n.NextSibling(); next != nil; next = next.NextSibling() {
			raw, ok := next.(*ast.RawHTML)
			// So many tags are no ordinary text, and to go over them for each link
			// would take long.
			if tags++; !ok || tags > 20 {
				return insertion{at, gapBefore(in.s, at, in)}
			}
			tag := in.tags[raw.Segments.At(0).Start]
			if tag.name == "img" || tag.name == "br" || in.addresses[tag.end] {
				return insertion{at, gapBefore(in.s, at, in)}
			}
			end = tag.end
		}
		n = n.Parent()
		switch p := n.(type) {
		case *ast.Emphasis:
			end += p.Level
		case *extast.Strikethrough:
			end += len(strike.FindString(in.s[end:]))
		default:
			return insertion{at, gapBefore(in.s, at, in)}
		}
		at = end
	}
}

// blockLinks are the addresses of the links in an HTML block, whose text shows as
// it is, each before its </a> or at the block's end. src is Markdown s.
func blockLinks(s string, src []byte, n *ast.HTMLBlock) []insertion {
	lines := slices.Clone(n.Lines().Sliced(0, n.Lines().Len()))
	if n.HasClosure() {
		lines = append(lines, n.ClosureLine)
	}
	var b strings.Builder
	for _, l := range lines {
		b.Write(l.Value(src))
	}
	// place is where the block's byte at is in src: the block's lines leave out
	// what is before them, such as a quote's marks.
	place := func(at int) int {
		for _, l := range lines {
			size := len(l.Value(src))
			if at < size {
				return max(l.Start, l.Start+at-l.Padding)
			}
			at -= size
		}
		return lines[len(lines)-1].Stop
	}
	var out []insertion
	open, at := "", 0
	show := func(at int) {
		if open != "" {
			p := place(at)
			out = append(out, insertion{p, " " + html.EscapeString(open) + gapBefore(s, p, nil)})
		}
		open = ""
	}
	z := html.NewTokenizer(strings.NewReader(b.String()))
	for z.Next() != html.ErrorToken {
		size := len(z.Raw())
		if t := z.Token(); t.Data == "a" {
			switch t.Type {
			case html.StartTagToken:
				show(at)
				open = href(t)
			case html.EndTagToken:
				show(at)
			}
		}
		at += size
	}
	show(len(strings.TrimRight(b.String(), "\n")))
	return out
}

// errNoRoom is a table so deep in quotes and lists that the page has no room for
// it. Nor does Focus write their marks before each of its lines, which thousands
// of them would make huge.
var errNoRoom = errors.New("a table has no room")

// tablesOf are the tables in doc, in order.
func tablesOf(doc ast.Node) []*extast.Table {
	var out []*extast.Table
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := n.(*extast.Table); ok && entering {
			out = append(out, t)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return out
}

// tableIn is where a table is in its Markdown: from its first row's text to the
// end of its last row. lines are its lines without what its containers put before
// them, and prefix is that, such as a quote's marks. A line needn't have it all.
type tableIn struct {
	start, stop int
	lines       []string
	prefix      string
}

// delimiterRow is the line under a table's header, after what is before its text.
var delimiterRow = regexp.MustCompile(`[-:|].*`)

func tablePlace(s string, t *extast.Table) tableIn {
	p := tableIn{start: t.FirstChild().Pos()}
	// The parser says where a row starts after its containers' marks. A > there is
	// the row's own.
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		line, _, _ := strings.Cut(s[row.Pos():], "\n")
		p.lines = append(p.lines, strings.TrimLeft(line, " "))
		p.stop = min(row.Pos()+len(line)+1, len(s))
		if row == t.FirstChild() {
			line, _, _ = strings.Cut(s[p.stop:], "\n")
			p.lines = append(p.lines, delimiterRow.FindString(line))
			p.stop = min(p.stop+len(line)+1, len(s))
		}
	}
	for n := t.Parent(); n != nil; n = n.Parent() {
		switch n := n.(type) {
		case *ast.Blockquote:
			p.prefix = "> " + p.prefix
		case *ast.ListItem:
			p.prefix = strings.Repeat(" ", n.Offset) + p.prefix
		case *extast.DefinitionList:
			p.prefix = strings.Repeat(" ", n.Offset) + p.prefix
		}
	}
	return p
}

// fenceTables is Markdown s with the tables of the numbers which as code blocks.
func fenceTables(s string, which []int) string {
	doc, _ := parseMarkdown(s)
	tables := tablesOf(doc)
	var b strings.Builder
	at := 0
	for _, i := range which {
		if i >= len(tables) {
			continue
		}
		p := tablePlace(s, tables[i])
		written := strings.Join(p.lines, "\n")
		// An address that the table only refers to would show nowhere.
		for _, address := range addressesIn(tables[i]) {
			if !strings.Contains(written, address) {
				written += "\n" + address
			}
		}
		fence := "~~~"
		for strings.Contains(written, fence) {
			fence += "~"
		}
		// The header's line needn't have the whole prefix either, unless its
		// containers start on it, as in - | a |.
		line := strings.LastIndexByte(s[:p.start], '\n') + 1
		if strings.Trim(s[line:p.start], " \t>") == "" {
			b.WriteString(s[at:line] + p.prefix)
		} else {
			b.WriteString(s[at:p.start])
		}
		b.WriteString(strings.ReplaceAll(fence+"\n"+written+"\n"+fence, "\n", "\n"+p.prefix) + "\n")
		at = p.stop
	}
	b.WriteString(s[at:])
	return b.String()
}

// addressesIn are the addresses of the links and images in n.
func addressesIn(n ast.Node) []string {
	var out []string
	_ = ast.Walk(n, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Link:
			out = append(out, string(n.Destination))
		case *ast.Image:
			out = append(out, string(n.Destination))
		}
		return ast.WalkContinue, nil
	})
	return out
}

// tableRoom is the width that Glamour gives table t on a page of width columns.
// It must be exact, since a table can lose text at one width and not at a smaller
// one. A list in another is indented by 2 from the marker of the item it is in,
// and other text in an item starts after the marker.
func tableRoom(t *extast.Table, width int) int {
	lists := 0
	var child ast.Node = t
	for p := t.Parent(); p != nil; child, p = p, p.Parent() {
		switch p := p.(type) {
		case *ast.Blockquote:
			width -= 2
		case *ast.List:
			if lists++; lists > 1 {
				width -= 2
			}
		case *ast.ListItem:
			if child.Kind() != ast.KindList {
				width -= markerWidth(p)
			}
		}
	}
	return width
}

// markerWidth is the width of what Glamour draws before the text of item: a bullet
// or its number, and its box if it is a task, which has no bullet.
func markerWidth(item *ast.ListItem) int {
	width := 0
	if l := item.Parent().(*ast.List); l.IsOrdered() {
		number := l.Start
		for prev := item.PreviousSibling(); prev != nil; prev = prev.PreviousSibling() {
			number++
		}
		width = len(fmt.Sprint(number)) + len(". ")
	}
	if first := item.FirstChild(); first != nil && first.FirstChild() != nil && first.FirstChild().Kind() == extast.KindTaskCheckBox {
		return width + len("[x] ")
	}
	return max(width, 2)
}

// losesText reports whether Glamour leaves out text of table t of Markdown s when
// the page is width columns wide: it cuts a header that is wider than its column,
// and columns that get no room are empty. It draws the table alone, at its own
// width and at the page's, and compares what shows.
func losesText(s string, t *extast.Table, pc parser.Context, width int, draw func(s string, width int) (string, error)) (bool, error) {
	width = tableRoom(t, width)
	natural := tableWidth(s, t)
	if natural <= width {
		return false, nil
	}
	if width < 1 {
		return false, errNoRoom
	}
	p := tablePlace(s, t)
	var b strings.Builder
	// Rows indented so after text are only text, and one such as "- a | b"
	// starts no list.
	b.WriteString("x\n    " + p.lines[0] + "\n" + strings.Join(p.lines[1:], "\n    ") + "\n")
	for _, r := range pc.References() {
		// The label is as written, and the address is read already.
		fmt.Fprintf(&b, "\n[%s]: %s\n", r.Label(), strings.TrimSuffix(strings.TrimPrefix(emptyLink(string(r.Destination())), "[]("), ")"))
	}
	all, err := draw(b.String(), natural)
	if err != nil {
		return false, err
	}
	shown, err := draw(b.String(), width)
	if err != nil {
		return false, err
	}
	return !bytes.Equal(letters(all), letters(shown)), nil
}

// tableWidth is a width in which table t of Markdown s surely fits.
func tableWidth(s string, t *extast.Table) int {
	columns := make([]int, len(t.Alignments))
	for row := t.FirstChild(); row != nil; row = row.NextSibling() {
		i := 0
		for cell := row.FirstChild(); cell != nil && i < len(columns); cell = cell.NextSibling() {
			w := 0
			if l := cell.Lines(); l.Len() > 0 {
				w = ansi.StringWidth(s[l.At(0).Start:l.At(l.Len()-1).Stop])
			}
			_ = ast.Walk(cell, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
				if !entering {
					return ast.WalkContinue, nil
				}
				switch n := n.(type) {
				case *ast.Link:
					w += 1 + len(n.Destination)
				case *ast.Image:
					w += len("Image: ") + 1 + len(n.Destination)
				case *ast.RawHTML:
					w += len("Image: ")
				case *ast.AutoLink:
					w += len("http://") // which a bare www. address gets
				}
				return ast.WalkContinue, nil
			})
			columns[i] = max(columns[i], w)
			i++
		}
	}
	width := 0
	for _, w := range columns {
		width += w + 3
	}
	return width
}

// letters is what a rendered table says, in no order: without colours, blanks
// and the table's lines.
func letters(s string) []byte {
	r := []rune(strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || strings.ContainsRune("│─┼", r) {
			return -1
		}
		return r
	}, ansi.Strip(s)))
	slices.Sort(r)
	return []byte(string(r))
}
