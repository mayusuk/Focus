package tui

import (
	"errors"
	"fmt"
	"html"
	"regexp"
	"strings"
	"time"

	"charm.land/glamour/v2"
	gansi "charm.land/glamour/v2/ansi"
	"github.com/charmbracelet/x/ansi"
)

// Markdown from outside Focus, such as a ticket's description, is rendered by
// Glamour (plan decision 6). Anybody can write it, so nothing in it may reach
// the terminal as a command: it is cleaned before Glamour reads it, and what
// comes out keeps only Glamour's own colours.

// markdownStuck is how many renderings that nobody waits for any more may run at
// a time: Glamour can't be stopped, so each uses the processor until it ends.
const markdownStuck = 3

// markdownRuns has an element for each rendering that runs.
var markdownRuns = make(chan struct{}, markdownStuck)

// errMarkdownBusy is a rendering that wasn't tried, since markdownStuck run.
var errMarkdownBusy = errors.New("too many slow renderings of Markdown still run")

// markdownWait is how long the UI waits for one rendering. Real tickets take
// milliseconds, but some text, such as thousands of nested quotes, takes minutes.
var markdownWait = time.Second

// errMarkdownSlow is a rendering that took longer than markdownWait.
var errMarkdownSlow = errors.New("rendering the Markdown takes too long")

// ampersand stands for the & of a character reference that must stay as it is
// written. It is a Unicode noncharacter, so no text needs it.
const ampersand = '\ufdd0'

// charRef is a character reference, such as &amp; or &#27;. Like a browser,
// Glamour also takes one without its semicolon.
var charRef = regexp.MustCompile(`&(?:#[0-9]+|#[xX][0-9a-fA-F]+|[A-Za-z][A-Za-z0-9]*);?`)

// sgr is the escape sequence that sets colours and other attributes.
var sgr = regexp.MustCompile(`\x1b\[[0-9;:]*m`)

// filler is the spaces that Glamour fills a line up with, and their colours.
var filler = regexp.MustCompile(`(?: |\x1b\[[0-9;:]*m)+$`)

// plainMarkdown is Markdown source made safe to draw: Visible, with its line
// breaks made alike and its tabs expanded to every fourth column, where Markdown
// has them.
func plainMarkdown(s string) string {
	s = strings.ToValidUTF8(s, "\ufffd")
	s = strings.NewReplacer("\r\n", "\n", "\r", "\n", string(ampersand), "\ufffd").Replace(s)
	var b strings.Builder
	col := 0
	for _, r := range s {
		switch r {
		case '\n':
			col = 0
		case '\t':
			n := 4 - col%4
			b.WriteString(strings.Repeat(" ", n))
			col += n
			continue
		default:
			col++
		}
		b.WriteRune(r)
	}
	return visible(b.String())
}

// markdownSource is s as Glamour gets it: plainMarkdown, in which the
// references that stand for a character it wouldn't hold, such as &#27;, are
// kept from being decoded, so that they show as they are written.
func markdownSource(s string) string {
	return charRef.ReplaceAllStringFunc(plainMarkdown(s), func(ref string) string {
		if c := html.UnescapeString(ref); c != "\n" && visible(c) == c {
			return ref
		}
		return string(ampersand) + ref[1:]
	})
}

// cleanRendered is Glamour's output without any escape sequence but those that
// set colours. That leaves out the links it makes, whose addresses are the
// ticket's: each address shows as text anyway, also of a link written in HTML
// (showLinks).
func cleanRendered(s string) string {
	var b strings.Builder
	text := func(s string) {
		b.WriteString(strings.ReplaceAll(visible(ansi.Strip(s)), string(ampersand), "&"))
	}
	at := 0
	for _, m := range sgr.FindAllStringIndex(s, -1) {
		text(s[at:m[0]])
		b.WriteString(s[m[0]:m[1]])
		at = m[1]
	}
	text(s[at:])
	return b.String()
}

// renderMarkdown renders Markdown s for width columns, safe to draw, without
// blank lines around it. It fails, rather than panics, on text that Glamour
// can't take, and after markdownWait. It doesn't start while markdownStuck others
// that were given up still run.
func renderMarkdown(s string, width int) (string, error) {
	type result struct {
		text string
		err  error
	}
	select {
	case markdownRuns <- struct{}{}:
	default:
		return "", errMarkdownBusy
	}
	done := make(chan result, 1)
	go func() {
		var r result
		defer func() {
			if p := recover(); p != nil {
				r = result{err: fmt.Errorf("rendering the Markdown: %v", p)}
			}
			<-markdownRuns
			done <- r
		}()
		r.text, r.err = glamourRender(s, width)
	}()
	timer := time.NewTimer(markdownWait)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.text, r.err
	case <-timer.C:
		return "", errMarkdownSlow
	}
}

// glamourRender is renderMarkdown without its guards.
func glamourRender(s string, width int) (string, error) {
	source, err := showAll(markdownSource(s), width, drawMarkdown)
	var out string
	if err == nil {
		out, err = drawMarkdown(source, width)
	}
	if err != nil {
		return "", err
	}
	lines := strings.Split(cleanRendered(out), "\n")
	for i, l := range lines {
		lines[i] = filler.ReplaceAllString(l, "")
		if sgr.MatchString(lines[i]) {
			lines[i] += ansi.ResetStyle
		}
	}
	return strings.Trim(strings.Join(lines, "\n"), "\n"), nil
}

// drawMarkdown is glamourDraw, which tests replace.
var drawMarkdown = glamourDraw

// glamourDraw is what Glamour makes of Markdown s. GitHub shows a line break in a
// ticket as one, so this does too.
func glamourDraw(s string, width int) (string, error) {
	r, err := glamour.NewTermRenderer(glamour.WithStyles(markdownStyle), glamour.WithWordWrap(width),
		glamour.WithPreservedNewLines(), glamour.WithInlineTableLinks(true), glamour.WithRemoteImageNotLoadedNote(""))
	if err != nil {
		return "", err
	}
	return r.Render(s)
}

// markdownStyle draws Markdown in the palette of style.go. The marks of
// headings, tasks and quotes stay, so they show without colour too. Code has one
// colour, whatever its language.
var markdownStyle = func() gansi.StyleConfig {
	on := true
	hex := func(color string) *string { return &color }
	columns := func(n uint) *uint { return &n }
	block := func(p gansi.StylePrimitive) gansi.StyleBlock { return gansi.StyleBlock{StylePrimitive: p} }
	heading := func(mark string) gansi.StyleBlock { return block(gansi.StylePrimitive{Prefix: mark}) }
	bar := "│ "
	address := gansi.StylePrimitive{Color: hex(hexMuted), Underline: &on}
	return gansi.StyleConfig{
		Heading:       block(gansi.StylePrimitive{Color: hex(hexAccent), Bold: &on, BlockSuffix: "\n"}),
		H1:            heading("# "),
		H2:            heading("## "),
		H3:            heading("### "),
		H4:            heading("#### "),
		H5:            heading("##### "),
		H6:            heading("###### "),
		BlockQuote:    gansi.StyleBlock{StylePrimitive: gansi.StylePrimitive{Color: hex(hexMuted)}, Indent: columns(1), IndentToken: &bar},
		List:          gansi.StyleList{LevelIndent: 2},
		Item:          gansi.StylePrimitive{BlockPrefix: "• "},
		Enumeration:   gansi.StylePrimitive{BlockPrefix: ". "},
		Task:          gansi.StyleTask{Ticked: "[x] ", Unticked: "[ ] "},
		Emph:          gansi.StylePrimitive{Italic: &on},
		Strong:        gansi.StylePrimitive{Bold: &on},
		Strikethrough: gansi.StylePrimitive{CrossedOut: &on},
		HorizontalRule: gansi.StylePrimitive{Color: hex(hexLine),
			Format: "\n────────\n"},
		Link:      address,
		LinkText:  gansi.StylePrimitive{Color: hex(hexAccent)},
		Image:     address,
		ImageText: gansi.StylePrimitive{Color: hex(hexAccent), Format: "Image: {{.text}}"},
		Code:      block(gansi.StylePrimitive{Color: hex(hexGreen)}),
		CodeBlock: gansi.StyleCodeBlock{StyleBlock: gansi.StyleBlock{
			StylePrimitive: gansi.StylePrimitive{Color: hex(hexGreen)}, Margin: columns(2)}},
		// GitHub has no definition lists, so one shows as it is written.
		DefinitionDescription: gansi.StylePrimitive{BlockPrefix: "\n: "},
	}
}()
