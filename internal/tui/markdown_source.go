package tui

import (
	"bytes"
	"cmp"
	"fmt"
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
	"golang.org/x/net/html"
)

// Glamour leaves two things out of what it draws: the address of a link written
// in HTML, and the text of a table's columns that don't fit. This file finds both
// and rewrites the Markdown, so that everything in it shows.

// markdownParser reads Markdown as Glamour does.
var markdownParser = goldmark.New(goldmark.WithExtensions(extension.Linkify, extension.Table,
	extension.Strikethrough, extension.TaskList, extension.DefinitionList)).Parser()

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
// text, or its tag when nothing closes it.
func showLinks(s string) string {
	if !strings.Contains(strings.ToLower(s), "<a") {
		return s
	}
	doc, _ := parseMarkdown(s)
	src := []byte(s)
	var out []insertion
	// open is the link that waits for its </a>, and opened where its tag ends.
	open, opened := "", 0
	unclosed := func() {
		if open != "" {
			out = append(out, insertion{opened, emptyLink(open) + " "})
		}
		open = ""
	}
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.RawHTML:
			end := n.Segments.At(n.Segments.Len() - 1).Stop
			switch address, closes := anchor(string(n.Segments.Value(src))); {
			case closes && open != "":
				out = append(out, insertion{end, emptyLink(open) + gapBefore(s[end:], ".,;:!?)]}'\"*_~`")})
				open = ""
			case address != "":
				unclosed()
				open, opened = address, end
			}
		case *ast.HTMLBlock:
			unclosed()
			out = append(out, blockLinks(src, n)...)
		}
		return ast.WalkContinue, nil
	})
	unclosed()
	return insertAll(s, out)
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

// htmlTags are the tags that text starts with.
var htmlTags = regexp.MustCompile(`^(?:<[^>]*>)*`)

// gapBefore is the space that keeps an address apart from s, the source after
// it. Tags don't show, so what counts is the text after them. None is needed when
// that starts with white space or one of the marks in ends, which end an address
// for a reader, or which Markdown has after a word, as in **word**.
func gapBefore[T string | []byte](s T, ends string) string {
	near := string(s[:min(len(s), 1000)]) // so that thousands of tags take no time
	r, size := utf8.DecodeRuneInString(near[len(htmlTags.FindString(near)):])
	if size == 0 || unicode.IsSpace(r) || strings.ContainsRune(ends, r) {
		return ""
	}
	return " "
}

// blockLinks are the addresses of the links in an HTML block, whose text shows as
// it is, each before its </a> or at the block's end.
func blockLinks(src []byte, n *ast.HTMLBlock) []insertion {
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
			out = append(out, insertion{p, " " + html.EscapeString(open) + gapBefore(src[p:], ".,;:!?)]}'\"")})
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

// tableIn is where a table is in its Markdown: its lines, from its first row's
// text to the end of its last row, and what stands before each line but the
// first, such as a quote's marks.
type tableIn struct {
	start, stop int
	prefix      string
}

// linePrefix is the white space and quote marks that a line starts with.
var linePrefix = regexp.MustCompile(`^[ \t>]*`)

func tablePlace(s string, t *extast.Table) tableIn {
	p := tableIn{start: t.FirstChild().Pos()}
	// A header, the line under it, and a line for each other row.
	p.stop = p.start
	for i := range t.ChildCount() + 1 {
		if i == 1 {
			p.prefix = linePrefix.FindString(s[p.stop:])
		}
		if end := strings.IndexByte(s[p.stop:], '\n'); end >= 0 {
			p.stop += end + 1
		} else {
			p.stop = len(s)
		}
	}
	return p
}

// fenceTables is Markdown s with the tables of the numbers which as code blocks.
func fenceTables(s string, which []int) string {
	doc, _ := parseMarkdown(s)
	tables := tablesOf(doc)
	var out []insertion
	for _, i := range which {
		if i >= len(tables) {
			continue
		}
		p := tablePlace(s, tables[i])
		fence := "~~~"
		for strings.Contains(s[p.start:p.stop], fence) {
			fence += "~"
		}
		// An address that the table only refers to would show nowhere.
		end := ""
		for _, address := range addressesIn(tables[i]) {
			if !strings.Contains(s[p.start:p.stop]+end, address) {
				end += p.prefix + address + "\n"
			}
		}
		end += p.prefix + fence + "\n"
		if !strings.HasSuffix(s[:p.stop], "\n") {
			end = "\n" + end
		}
		out = append(out, insertion{p.start, fence + "\n" + p.prefix}, insertion{p.stop, end})
	}
	return insertAll(s, out)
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

// losesText reports whether Glamour leaves out text of table t of Markdown s when
// the page is width columns wide: it cuts a header that is wider than its column,
// and columns that get no room are empty. It draws the table alone, at its own
// width and at the page's, and compares what shows.
func losesText(s string, t *extast.Table, pc parser.Context, width int, draw func(s string, width int) (string, error)) (bool, error) {
	quoted := false
	for p := t.Parent(); p != nil; p = p.Parent() {
		switch p := p.(type) {
		case *ast.Blockquote:
			width -= 2
			quoted = true
		case *ast.ListItem:
			width -= 2
			if l, ok := p.Parent().(*ast.List); ok && l.IsOrdered() {
				width -= len(fmt.Sprint(l.Start + l.ChildCount()))
			}
		case *extast.DefinitionDescription:
			width -= 2
		}
	}
	natural := tableWidth(s, t)
	if natural <= width {
		return false, nil
	}
	if width < 1 {
		return true, nil
	}
	p := tablePlace(s, t)
	var b strings.Builder
	for l := range strings.Lines(s[p.start:p.stop]) {
		if quoted {
			l = strings.TrimLeft(l, " \t>")
		}
		b.WriteString(strings.TrimLeft(l, " \t"))
	}
	b.WriteString("\n")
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
