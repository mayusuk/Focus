package tui

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// A loaded machine must not turn a snapshot into plain text.
func init() { markdownWait = time.Minute }

// everyElement is a description with each kind of Markdown element.
const everyElement = `Intro with *emphasis*, **strong**, ~~gone~~ and ` + "`code`" + `.
The next line of the ticket.

# First heading
## Second heading

- a list item that is long enough to go around the edge of a page of eighty columns
  - nested
- another

1. first
2. second

- [x] ticked
- [ ] open

> quoted
> twice

[a link](https://example.com/docs), https://example.com/bare and me@example.com.

![a screenshot](https://example.com/shot.png)

| Name | Count | 日本語 |
|------|------:|--------|
| rows | 12 | [cell](https://example.com/cell) |

` + "```go\nfunc main() {\n\tfmt.Println(\"a & b\")\n}\n```" + `

---

<details><summary>More</summary>

inside &amp; out

</details>

<!-- a comment -->
`

// rendered renders s, which must work.
func rendered(t *testing.T, s string, width int) string {
	t.Helper()
	out, err := renderMarkdown(s, width)
	if err != nil {
		t.Fatalf("%q: %v", s, err)
	}
	return out
}

// TestMarkdownElements: each element shows rendered, and an image as its
// alternative text and address (FR-052).
func TestMarkdownElements(t *testing.T) {
	out := rendered(t, everyElement, 76)
	plain := ansi.Strip(out)
	for _, want := range []string{
		"Intro with emphasis, strong, gone and code.\nThe next line of the ticket.\n",
		"\n# First heading\n\n## Second heading\n",
		"\n• a list item that is long enough to go around the edge of a page of eighty\n  columns\n  • nested\n• another\n",
		"\n1. first\n2. second\n", "\n[x] ticked\n[ ] open\n", "\n│ quoted\n│ twice\n",
		"\na link https://example.com/docs, https://example.com/bare and\nme@example.com.\n",
		"\nImage: a screenshot https://example.com/shot.png\n",
		"│", "┼", "日本語", "cell https://example.com/cell",
		"\n  func main() {\n      fmt.Println(\"a & b\")\n  }\n", "\n────────\n", "More", "inside & out",
	} {
		if !strings.Contains(plain, want) {
			t.Errorf("it lacks %q", want)
		}
	}
	for _, not := range []string{"**", "~~", "`", "![", "<", "a comment"} {
		if strings.Contains(plain, not) {
			t.Errorf("it still has %q", not)
		}
	}
	for _, want := range []string{"\x1b[3memphasis", "\x1b[1mstrong", "\x1b[9mgone"} {
		if !strings.Contains(out, want) {
			t.Errorf("it lacks the style %q", want)
		}
	}
	if t.Failed() {
		t.Log("\n" + plain)
	}
}

// hostile are pieces of text that would do something to the terminal, or change
// the order that text shows in, if they reached it as they are.
var hostile = map[string]string{
	"a colour":              "\x1b[31mred\x1b[0m",
	"clearing the screen":   "\x1b[2J\x1b[H",
	"the clipboard":         "\x1b]52;c;Zm9v\x07",
	"a link":                "\x1b]8;;http://evil.example\x1b\\text\x1b]8;;\x1b\\",
	"C1":                    "\u009b31mred \u009d52;c;Zm9v\u009c",
	"not UTF-8":             "\x9b31mred",
	"other controls":        "a\bb\x07c\x7fd\x00e\ff\vg",
	"a carriage return":     "shown\rhidden",
	"a sequence cut short":  "\x1b[",
	"reordering":            "\u202egnp.exe\u202c \u2066x\u2069 \u200f",
	"entities":              "&#27;[31mred &#x1b;[2J &#x1B;]52;c;Zm9v&#7;",
	"entities, zeros":       "&#0000000027;[31mred &#x000001b;[2J",
	"entities, overflowing": "&#4294967323;[31mred",
	"entities, no end":      "&#27[31mred &#x1b[2J",
	"entities, C1":          "&#x9b;31m &#155;31m &#x81; &#x90;",
	"entities, twice":       "&amp;#27;[31mred &amp;amp;#27;[31m",
	"entities, reordering":  "&#x202e;gnp.exe &rlm;x &lrm;y &#8238;z",
	"entities, blanks":      "a&Tab;b&#9;c&NewLine;d&#10;e&#13;f&#8;",
	"the mark":              "\ufdd0#27;[31mred",
	"tabs":                  "a\tb\t\tc",
}

// markdownPlaces put a piece of text in every element of Markdown.
var markdownPlaces = map[string]string{
	"text": "%", "emphasis": "*a % b*", "strong": "**%**", "strike": "~~%~~", "heading": "# %", "item": "- %\n  - %", "task": "- [x] %",
	"quote": "> %", "code": "a `%` b", "code block": "```\n%\n```", "code language": "```%\nx\n```", "indented code": "    %",
	"link text": "[%](http://a.example)", "link address": "[a](http://a.example/%)", "link address, quoted": "[a](<http://a.example/%>)",
	"link title": "[a](http://a.example \"%\")", "bare link": "http://a.example/?q=%", "angle link": "<http://a.example/%>",
	"reference": "[a]\n\n[a]: http://a.example/% \"%\"", "image": "![%](http://a.example/%)", "table": "| % | b |\n|---|---|\n| % | [%](%) ![%](%) |",
	"HTML": "<p title=\"%\">%</p>", "HTML in text": "a <b title=\"%\">%</b>", "HTML image": "<img alt=\"%\" src=\"http://a.example/%\">",
	"HTML link": "a <a href=\"http://a.example/%\">%</a> b", "HTML link in a block": "<div>\n<a href='http://a.example/%'>%</a>\n</div>", "HTML link, open": "a <a href=\"%\"> b",
	"wide table":   "| % | " + strings.Repeat("wide ", 20) + "|\n|---|---|\n| [%][r] | <a href=\"http://a.example/%\">%</a> |\n\n[r]: <http://b.example/%>",
	"HTML comment": "a <!-- % --> b", "definition": "term %\n: %", "email": "a%@example.com",
}

// markdownColours are the attributes that markdownStyle sets, and the amber of the
// note that a ticket has gone.
var markdownColours = regexp.MustCompile(`^\x1b\[(?:(?:1|3|4|9|38;2;138;143;152|38;2;74;79;88|38;2;122;162;247|38;2;158;206;106|38;2;224;175;104)(?:;|m$))*m?$`)

// checkSafe checks that drawn text holds only the colours that Focus gives, and
// that each line ends without one, so that it can't reach the border.
func checkSafe(t *testing.T, what, out string) {
	t.Helper()
	for _, seq := range sgr.FindAllString(out, -1) {
		if !markdownColours.MatchString(seq) {
			t.Errorf("%s sets %q:\n%q", what, seq, out)
		}
	}
	rest := sgr.ReplaceAllString(out, "")
	for _, r := range rest {
		if r != '\n' && (unicode.IsControl(r) || visible(string(r)) != string(r)) || r == ampersand {
			t.Errorf("%s lets %q through:\n%q", what, r, out)
			return
		}
	}
	for _, l := range strings.Split(out, "\n") {
		if all := sgr.FindAllString(l, -1); len(all) > 0 && all[len(all)-1] != "\x1b[m" {
			t.Errorf("%s leaves %q set at the end of a line", what, all[len(all)-1])
		}
	}
}

// TestMarkdownIsSafe: whatever a description holds, in any element, nothing of it
// reaches the terminal as a command, a colour or a change of order, also when it
// is written with entities, or when a link carries it.
func TestMarkdownIsSafe(t *testing.T) {
	for what, bad := range hostile {
		for place, md := range markdownPlaces {
			for _, width := range []int{76, 20} {
				checkSafe(t, what+" in "+place, rendered(t, strings.ReplaceAll(md, "%", bad), width))
			}
		}
		checkSafe(t, what+", plain", plainMarkdown(bad))
	}
}

// TestMarkdownShowsWhatIsWritten: what is kept from the terminal still shows.
func TestMarkdownShowsWhatIsWritten(t *testing.T) {
	for in, want := range map[string]string{
		"a \x1b[31mred":          `a \x1b[31mred`,
		"a &#27;[31mred":         "a &#27;[31mred",
		"`&#27;` &amp; `&amp;`":  "&#27; & &amp;",
		"&lt;b&gt; &copy; &#65;": "<b> © A",
		"\u202eabc &#x202e;abc":  `\u202eabc &#x202e;abc`,
		"&#27 and &#x9b;":        "&#27 and ›",
		"a\r\nb\rc":              "a\nb\nc",
		"```\na\tb\n\tc\n```":    "  a   b\n      c",
		"term\n: meaning":        "term\n: meaning",
	} {
		if got := ansi.Strip(rendered(t, in, 76)); got != want {
			t.Errorf("%q shows %q, want %q", in, got, want)
		}
	}
}

// TestMarkdownFitsTheWidth: long words, addresses, code, tables and wide
// characters stay inside the width, and none of the text is lost.
func TestMarkdownFitsTheWidth(t *testing.T) {
	word, wide := strings.Repeat("abcdefghij", 30), strings.Repeat("日本語", 60)
	for what, s := range map[string]string{
		"a word": word, "wide characters": wide, "an address": "https://example.com/" + word,
		"a heading": "# " + word, "a list": "- " + word + "\n  - " + wide, "a quote": "> " + word,
		"code": "`" + word + "`", "a code block": "```\n" + word + "\n" + wide + "\n```", "a table": "| a | b |\n|---|---|\n| " + word + " | " + wide + " |",
	} {
		for _, width := range []int{196, 76, 30} {
			out := rendered(t, s, width)
			checkSafe(t, what, out)
			for _, l := range strings.Split(out, "\n") {
				if w := lipgloss.Width(l); w > width {
					t.Errorf("%s at %d columns has a line of %d", what, width, w)
				}
			}
			for _, part := range []string{word, wide} {
				r := []rune(part)[0]
				if got, want := strings.Count(ansi.Strip(out), string(r)), strings.Count(s, string(r)); got != want && what != "an address" {
					t.Errorf("%s at %d columns shows %q %d times, want %d", what, width, r, got, want)
				}
			}
		}
	}
}

// waitRenderings waits until no rendering that was given up runs any more, so
// that it takes no other test's place.
func waitRenderings() {
	for range markdownStuck {
		markdownRuns <- struct{}{}
	}
	for range markdownStuck {
		<-markdownRuns
	}
}

// TestMarkdownGivesUp: text that takes Glamour minutes fails instead.
func TestMarkdownGivesUp(t *testing.T) {
	defer waitRenderings()
	defer func(d time.Duration) { markdownWait = d }(markdownWait)
	markdownWait = 20 * time.Millisecond
	start := time.Now()
	if _, err := renderMarkdown(strings.Repeat("> ", 1000), 76); err != errMarkdownSlow {
		t.Errorf("it ended with %v", err)
	}
	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("it took %s", took)
	}
}

// TestMarkdownStyleColours: markdownColours names the palette's colours, so the
// tests above would see another one.
func TestMarkdownStyleColours(t *testing.T) {
	seen := strings.Join(sgr.FindAllString(rendered(t, everyElement, 76), -1), "")
	for _, c := range []string{"122;162;247", "158;206;106", "138;143;152", "74;79;88"} {
		if !strings.Contains(seen, c) {
			t.Errorf("nothing has the colour %s", c)
		}
	}
	for _, bad := range []string{"\x1b[31m", "\x1b[5m", "\x1b[38;2;1;2;3m", "\x1b[41m", "\x1b[8m"} {
		if markdownColours.MatchString(bad) {
			t.Errorf("%q would pass", bad)
		}
	}
}

// wideTable is a table of n columns, with a header and a row of three characters
// in each.
func wideTable(n int) string {
	head, line, row := "|", "|", "|"
	for i := range n {
		head += fmt.Sprintf(" h%02d |", i)
		line += "---|"
		row += fmt.Sprintf(" %03d |", i)
	}
	return head + "\n" + line + "\n" + row
}

// TestMarkdownWideTables: a table that fits is drawn as one, and one that would
// lose text shows as it is written, at any width and inside other elements.
func TestMarkdownWideTables(t *testing.T) {
	long := strings.Repeat("word ", 20)
	inside := func(first, rest, s string) string { return first + strings.ReplaceAll(s, "\n", "\n"+rest) }
	for what, tc := range map[string]struct {
		s       string
		width   int
		written bool
		want    []string
	}{
		"12 columns":         {wideTable(12), 76, false, []string{"h00", "h11", "000", "011"}},
		"14 columns":         {wideTable(14), 76, true, []string{"| h00 |", "h13", "| 000 |", "013"}},
		"20 columns":         {wideTable(20), 76, true, []string{"| h00 |", "h19", "| 000 |", "019"}},
		"20 columns, wider":  {wideTable(20), 196, false, []string{"h00", "h19", "000", "019"}},
		"30 columns":         {wideTable(30), 76, true, []string{"h29", "029"}},
		"a long header":      {"| " + long + "last | b |\n|--|--|\n| x | y |", 76, true, []string{"last | b |", "| x | y |"}},
		"a long cell":        {"| a | b |\n|--|--|\n| " + long + "last | y |", 76, false, []string{"last", "y"}},
		"a list of cells":    {"| a |\n|--|\n| … |\n| " + long + "|", 40, false, []string{"…", "word"}},
		"a reference":        {"| [a][r] " + long + "| b |\n|--|--|\n| x | y |\n\n[r]: http://e.example/r", 76, true, []string{"[a][r]", "http://e.example/r"}},
		"no pipes outside":   {strings.Trim(long, " ") + " | b\n--|--\nx | ~~~~ y", 40, true, []string{"x | ~~~~ y"}},
		"a row's own >":      {strings.Trim(long, " ") + " | b\n--|--\n    > x | y", 40, true, []string{"> x | y"}},
		"a row like a fence": {"text\n| hh0 | www.example.comh1 | [li](http://e.example/x)h2 |\n|--|--|--|\n     ~~~r0 | yes and no and so on for longr1 | xr2", 61, true, []string{"text\n", "[li](http://e.example/x)h2 |", "~~~r0 | yes"}},
		"an HTML link":       {"| <a href='http://e.example/h'>a</a> " + long + "| b |\n|--|--|\n| x | y |", 76, true, []string{"<a href='http://e.example/h'>a</a>"}},
		"in a quote":         {inside("> text\n>\n> ", "> ", wideTable(20)) + "\n\nafter", 76, true, []string{"│   | h00", "019", "\nafter"}},
		"in a list":          {inside("1. ", "   ", wideTable(20)) + "\n2. next", 76, true, []string{"| h00", "019", "\n2. next"}},
		"in a quoted list":   {inside("> - ", ">   ", wideTable(20)) + "\n> - next", 76, true, []string{"| h00", "019", "│ • next"}},
		"two":                {wideTable(3) + "\n\nbetween\n\n" + wideTable(20) + "\n\nafter", 76, true, []string{"┼", "\nbetween\n", "h19", "\nafter"}},
	} {
		out := rendered(t, tc.s, tc.width)
		checkSafe(t, what, out)
		plain := ansi.Strip(out)
		if got := strings.Contains(plain, "--|"); got != tc.written {
			t.Errorf("%s: as written is %v, want %v:\n%s", what, got, tc.written, plain)
		}
		for _, want := range tc.want {
			if !strings.Contains(plain, want) {
				t.Errorf("%s lacks %q:\n%s", what, want, plain)
			}
		}
	}
	// The lines after a mark's own needn't have its indent or marks, also when the
	// table's header is one of them. What is after the table is still rendered.
	table := "| " + long + "last | b |\n|--|--|\n| x | y |"
	for _, first := range []string{"- ", "1. ", "10. ", "> ", "> - ", "- > ", "> > ", "- - ", "  - ", "text\n: "} {
		for _, rest := range []string{"", " ", "> ", "  "} {
			if rest == "> " && !strings.Contains(first, ">") || rest == "  " && strings.HasSuffix(first, "> - ") {
				continue // Another element starts there, so there is no table.
			}
			for _, before := range []string{"", "before\n"} {
				out := rendered(t, inside(first, rest, before+table)+"\n\nafter *this*", 76)
				checkSafe(t, first, out)
				plain := ansi.Strip(out)
				if !strings.Contains(plain, "last | b |") || !strings.Contains(plain, "| x | y |") || !strings.HasSuffix(plain, "after this") || strings.Contains(plain, "~") {
					t.Errorf("after %q and %q, with %q before the other lines:\n%s", first, before, rest, plain)
				}
			}
		}
	}
	// At every width, inside each container, every character of the table shows.
	for _, n := range []int{2, 5, 9, 14} {
		for what, s := range map[string]string{
			"": wideTable(n), "quote": inside("> ", "> ", wideTable(n)), "list": inside("10. ", "    ", wideTable(n)),
			"nested": inside("- a\n  - ", "    ", wideTable(n)), "definition": inside("term\n\n: ", "  ", wideTable(n)),
		} {
			for width := 12; width < 120; width += 5 {
				plain := strings.Join(strings.FieldsFunc(ansi.Strip(rendered(t, s, width)), func(r rune) bool {
					return unicode.IsSpace(r) || r == '│'
				}), "")
				if got := strings.Count(plain, "h"); got != n || strings.Contains(plain, "…") {
					t.Errorf("%d columns in %q at %d show %d headers:\n%s", n, what, width, got, plain)
				}
			}
		}
	}
}

// TestMarkdownWideHeaders: a header isn't cut at any width, whatever is in it,
// also when it shows longer than it is written.
func TestMarkdownWideHeaders(t *testing.T) {
	table := func(a, b string) string { return "| Site | " + a + " | " + b + " |\n|---|---|---|\n| up | yes | no |" }
	for what, s := range map[string]string{
		"www. addresses": table("www.staging.example.com", "www.production.example.com"),
		"addresses":      table("https://staging.example.com", "<https://production.example.com>"),
		"emails":         table("someone@example.com", "<someone.else@example.com>"),
		"scp addresses":  table("git@example.com:team/repo.git", "[code](git@example.com:team/repo.git)"),
		"links":          table("[a](/one 'title')", "[b][r]") + "\n\n[r]: http://example.com/a/long/address",
		"images":         table("![a](/one.png)", "![](/two.png)"),
		"HTML":           table("<a href='/one'>a</a>", "<img src='/two.png' alt='two'>"),
		"entities":       table("&copy;&NotEqualTilde; a", "&#27;[2J b"),
		"styles":         table("**strong** `code`", "~~gone~~ *emphasis*"),
		"wide":           table("日本語 日本語", "日本語日本語"),
	} {
		whole := letters(rendered(t, s, 400))
		for width := 12; width <= 120; width++ {
			out := rendered(t, s, width)
			if !strings.Contains(ansi.Strip(out), "--|") && !bytes.Equal(letters(out), whole) {
				t.Errorf("%s are cut at %d columns:\n%s", what, width, ansi.Strip(out))
				break
			}
		}
	}
}

// TestMarkdownTableRoom: inside any containers, at any width, a table's header
// isn't cut. It can fit at one width and be cut at the next, so this fails when
// Focus takes the table for only one column wider or narrower than Glamour does.
func TestMarkdownTableRoom(t *testing.T) {
	table := "| hh0 | www.example.comh1 | [li](http://e.example/x)h2 |\n|--|--|--|\n| r0 | yes and no and so on for longr1 | xr2 |"
	for _, first := range []string{"", "> ", "- ", "1. ", "9. a\n10. ", "- [x] a\n\n  ", "9. a\n10. [ ] a\n\n    ", "- 1. ", "10. - ", "- > ", "- > - ",
		"> - 1. > ", "- > - - ", "text\n: ", "- text\n  : ", "> text\n> : > ", "8. a\n9. a\n\n   ", "9. "} {
		last := first[strings.LastIndex(first, "\n")+1:]
		rest := regexp.MustCompile(`[^> ]`).ReplaceAllString(last, " ")
		s := first + strings.ReplaceAll(table, "\n", "\n"+rest)
		if first == "9. " {
			s += "\n10. next"
		}
		whole := letters(rendered(t, s, 400))
		for width := 30; width <= 120; width++ {
			out := ansi.Strip(rendered(t, s, width))
			if !strings.Contains(out, "--|") && !bytes.Equal(letters(out), whole) {
				t.Errorf("after %q it is cut at %d columns:\n%s", first, width, out)
				break
			}
		}
	}
}

// TestMarkdownTablesThatCantBeDrawn: showAll fails, so that the description shows
// as plain text, when a table can't be tried or has no room at all.
func TestMarkdownTablesThatCantBeDrawn(t *testing.T) {
	broken := errors.New("broken")
	for fails := 1; fails <= 2; fails++ {
		calls := 0
		_, err := showAll(wideTable(20), 76, func(s string, width int) (string, error) {
			if calls++; calls == fails {
				return "", broken
			}
			return drawMarkdown(s, width)
		})
		if err != broken || calls != fails {
			t.Errorf("when drawing %d fails: %v after %d", fails, err, calls)
		}
	}
	if _, err := showAll("> > > "+strings.ReplaceAll(wideTable(2), "\n", "\n> > > "), 6, nil); err != errNoRoom {
		t.Errorf("without room: %v", err)
	}
	if got := fenceTables("no table", []int{0}); got != "no table" {
		t.Errorf("a table that isn't there: %q", got)
	}
}

// TestMarkdownHTMLLinks: the address of a link written in HTML shows after its
// text, as that of any other link does.
func TestMarkdownHTMLLinks(t *testing.T) {
	for in, want := range map[string]string{
		`<a href="https://e.com/x">docs</a> and text`:                                                            "docs https://e.com/x and text",
		`see <A class=x HREF=https://e.com/x>docs</A>.`:                                                          "see docs https://e.com/x.",
		`**<a href="https://e.com/a_b_c">wow!</a>** x`:                                                           "wow! https://e.com/a_b_c x",
		`<a href="https://e.com/?a=1&amp;copy=2">q</a>`:                                                          "q https://e.com/?a=1&copy=2",
		`<a href="/a(b)|c&lt;d">q</a>`:                                                                           "q /a(b)|c<d",
		"<a href=\"https://e.com/x\">open":                                                                       " https://e.com/x open",
		`<a href="u1">a <a href="u2">b</a>`:                                                                      " u1 a b u2",
		`<a href="#top">up</a> <a name="n">here</a> <a href="">none</a> </a>`:                                    "up here none",
		"`<a href=\"x\">y</a>`":                                                                                  `<a href="x">y</a>`,
		"<p align=\"center\">\n<a href=\"https://e.com/x?a=1&amp;b=2\">docs</a>\n</p>":                           "docs https://e.com/x?a=1&b=2",
		"> <div>\n> <a href='/rel'>docs</a> more\n> </div>":                                                      "│ docs /rel more",
		"<div><a href='/one'>1</a>\n<a href='/two'>2":                                                            "1 /one\n2 /two",
		"<div>\n<a href='/one'>1 <a href='/two'>2</a></div>":                                                     "1  /one 2 /two",
		"| a |\n|--|\n| <a href='/cell'>docs</a> |":                                                              "docs /cell",
		"<table>\n<tr><td><a href=\"https://ci.example/run/1\">build</a></td><td>2 failures</td></tr>\n</table>": "build https://ci.example/run/1 2 failures",
		"<ul><li><a href=\"https://e.com/a\">one</a></li><li><a href=\"https://e.com/b\">two</a></li></ul>":      "one https://e.com/a two https://e.com/b",
		"<div>(<a href='/one'>1</a>), <a href='/two'>2</a>. <b><a href='/three'>3</a></b>/4</div>":               "(1 /one), 2 /two. 3 /three /4",
		"a <a href='/one'>1</a>" + strings.Repeat("<b></b>", 30) + "x":                                           "a 1 /one x",
		"<a href='/one'>![a](/a)</a>![b](/b)":                                                                    "Image: a /a /one Image: b /b",
		"<a href='/one'>1</a>!<a href='/two'>2</a>!":                                                             "1 /one !2 /two!",
		"<a href='/one'>1</a><img src='/b' alt='b'>":                                                             "1 /one Image: b /b",
		"**<a href='/one'>1</a><img src='/b' alt='b'>** c":                                                       "1 /one Image: b /b c",
		"<div><a href='/one'>1</a>.<img src='/b' alt='b'></div>":                                                 "1 /one .Image: b /b",
		"<a href='/one'>1</a><https://e.com>":                                                                    "1 /one https://e.com",
		"<a href='/one'>1</a>.com, <a href='/two'>2</a>.<b>x</b>":                                                "1 /one .com, 2 /two .x",
		"**<a href='/one'>1</a>.** <a href='/two'>2</a>?! (<a href='/three'>3</a>).":                             "1 /one. 2 /two?! (3 /three).",
		"<a href='/one'>1</a><!-- > --><b title='>'>x</b>":                                                       "1 /one x",
		"(<a href='/one'>1</a>)x <a href='/two'>2</a>'s":                                                         "(1 /one)x 2 /two's",
		"<a href='/one'>1</a><!--" + strings.Repeat("x", 293) + "-->![b](/b)":                                    "1 /one Image: b /b",
		"<a href='/one'>1</a>.<br>x <a href='/two'>2</a><!-- x":                                                  "1 /one.\nx 2 /two <!-- x",
		"<a href='/one'>1</a>**bold**":                                                                           "1 /one bold",
		"<a href='/one'>1</a>`code` ~~x~~":                                                                       "1 /one code x",
		"**<b><a href='/one'>1</a></b>**bold":                                                                    "**1 /one **bold",
		"~<a href='/one'>1</a>~“x” **<a href='/two'>2</a>**(y)":                                                  "1 /one “x” 2 /two (y)",
		"***<a href='/one'>1</a>*** ~~<a href='/two'>2</a>~~_x_":                                                 "1 /one 2 /two x",
		"~~*<a href='/one'>1</a>*~~x, *<a href='/two'>2</a> y*z":                                                 "~~1 /one ~~x, 2 /two yz", // no strike, since a letter follows it,
		"<div><a href='/one'>1</a>&amp;c</div>":                                                                  "1 /one &c",
		"> <div>\n> <a href='/one'>1</a><i>x</i>\n> </div>":                                                      "│ 1 /one x",
		"a <a href='/one'>1</a><b>2</b>, <a href='/two'>3</a>日本, z":                                              "a 1 /one 2, 3 /two 日本, z",
		"**<a href='/one'>1</a>**, *<a href='/two'>2</a>*":                                                       "1 /one, 2 /two",
		"<pre>\n<a href='/p'>1</a>\n</pre>":                                                                      "1 /p",
		"<pre>\n1\n<a href='/p'>2</pre>":                                                                         "1\n2 /p",
		"<a href='/one'>1</a><![b](/b)</span>":                                                                   "1 /one <Image: b /b",
		"<a href='/one'>1</a><x[c](/c)</b>":                                                                      "1 /one <xc /c",
		"<a href='/one'>1</a>.<x[c](/c)</b>":                                                                     "1 /one .<xc /c",
		"**<a href='/one'>1</a></b>**<x[c](/c)</b>":                                                              "1 /one <xc /c",
		"<a href='/one'>1</a>\\<b>":                                                                              "1 /one <b>",
		"<a href='/one'>1</a>\\. <a href='/two'>2</a>&quot; <a href='/three'>3</a>&nbsp;x":                       "1 /one. 2 /two\" 3 /three\u00a0x",
		"<a href='/one'>1</a>’s “<a href='/two'>2</a>” <a href='/three'>3</a>…":                                  "1 /one’s “2 /two” 3 /three…",
		"<div><a href='/one'>1</a>&quot; <a href='/two'>2</a>\\.</div>":                                          "1 /one\" 2 /two \\.",
		"<div><a href='/one'>1</a><o:p></o:p>.</div>":                                                            "1 /one.",
		"<a href='/one'>1</a><a href='/two'></a>x":                                                               "1 /one /two x",
		"<a href='/one'>1</a>»x« «<a href='/two'>2</a>» x":                                                       "1 /one »x« «2 /two» x",
		"<div><a href='/one'>1</a>›x‹ ‹<a href='/two'>2</a>› x</div>":                                            "1 /one ›x‹ ‹2 /two› x",
		`<abbr title="x">a</abbr>`:                                                                               "a",
	} {
		got := ansi.Strip(rendered(t, in, 60))
		if got != want && !(strings.HasPrefix(in, "|") && strings.Contains(got, want)) {
			t.Errorf("%q shows %q, want %q", in, got, want)
		}
	}
}

// TestMarkdownLinkAddresses: the address of a link or image written in Markdown
// keeps apart from what shows right after it, but not from a mark that ends the
// sentence, a closing bracket or a closing quote (#250).
func TestMarkdownLinkAddresses(t *testing.T) {
	for in, want := range map[string]string{
		"[a](/a)b":                                            "a /a b",
		"[![a](/a)](/l)[![b](/b)](/m)":                        "Image: a /a /l Image: b /b /m",
		"![a](/a)b ![a](/a)![b](/b)":                          "Image: a /a b Image: a /a Image: b /b",
		"[a][r]b [r]b [r][]b\n\n[r]: /r":                      "a /r b r /r b r /r b",
		"[a](</a b> 'title')b":                                "a /a b b",
		"<https://e.com>x <me@e.com>x":                        "https://e.com x me@e.com x",
		"[a](/a)[b](/b)`c`":                                   "a /a b /b c",
		"[a ![b](/b)c](/l)d":                                  "a Image: b /b c /l d",
		"[a](/a).com [a](/a).[b](/b) [a](/a)/b [a](/a)&amp;b": "a /a .com a /a .b /b a /a /b a /a &b",
		"[a](/a)<b>b</b> [a](/a)<!-- > -->. [a](/a)<x":        "a /a b a /a. a /a <x",
		"[a](/a)<br>b":                                        "a /a\nb",
		"[a](/a)<a href='/b'>b</a>c":                          "a /a b /b c",
		"<a href='/l'>![a](/a)</a>b":                          "Image: a /a /l b",
		"[a](/a)<a href='/b'>":                                "a /a /b",
		"**[a](/a)**, *[a](/a)*(b) **[a](/a)<b></b>**“b”":     "a /a, a /a (b) a /a “b”",
		"~~[a](/a)~~. [a](/a)**b** [a](/a)_b_":                "a /a. a /a b a /a b",
		"[a](/a)\\\nb":                                        "a /a\nb",
		"[a](/a)\\":                                           "a /a \\",
		"> [a](/a)\n> b":                                      "│ a /a\n│ b",
		"# [a](/a)b":                                          "# a /a b",

		"[a](/a). [a](/a), [a](/a): [a](/a); [a](/a)?! [a](/a)...":       "a /a. a /a, a /a: a /a; a /a?! a /a...",
		"([a](/a)) [[a](/a)] {[a](/a)} \"[a](/a)\" '[a](/a)' ([a](/a)).": "(a /a) [a /a] {a /a} \"a /a\" 'a /a' (a /a).",
		"“[a](/a)” ‘[a](/a)’ «[a](/a)» [a](/a)’s [a](/a)…":               "“a /a” ‘a /a’ «a /a» a /a’s a /a…",
		"（[a](/a)）「[a](/a)」[a](/a)。[a](/a)，b":                            "（a /a）「a /a」a /a。a /a，b",
		"[a](/a)\\. [a](/a)&quot; [a](/a)&rsquo; [a](/a)\\*":             "a /a. a /a\" a /a’ a /a *",
		"<https://e.com>. (![a](/a)). **[a](/a).**":                      "https://e.com. (Image: a /a). a /a.",

		// A # at the end of a heading, after a space, would be a mark that closes it.
		"## Port of [C](/c)#":   "## Port of C /c #",
		"# <https://e.com>##":   "# https://e.com ##",
		"# ![b](/b)# #":         "# Image: b /b #",
		"# *[a](/a)*#":          "# a /a #",
		"# <a href='/a'>a</a>#": "# a /a #",
		"# x<a href='/a'>#":     "# x /a #",
		"[a](/a)#1 [a](/a)\\#1": "a /a #1 a /a #1",

		// These can close or open, so they go with the address when nothing follows.
		"[a](/a)»x« [a](/a)›x‹ [a](/a)&raquo;x&laquo;":                   "a /a »x« a /a ›x‹ a /a »x«",
		"«[a](/a)» x ‹[a](/a)›, «[a](/a)».":                              "«a /a» x ‹a /a›, «a /a».",
		"[a](/a)’s ”[a](/a)”x":                                           "a /a’s ”a /a”x",
		"„[a](/a)“ x ‚[a](/a)‘, »[a](/a)«. ›[a](/a)‹":                    "„a /a“ x ‚a /a‘, »a /a«. ›a /a‹",
		"&lt;[a](/a)&gt; <[a](/a)>. ＜[a](/a)＞ ＂[a](/a)＂":                 "<a /a> <a /a>. ＜a /a＞ ＂a /a＂",
		"(„[a](/a)“) **„[a](/a)“** x":                                    "(„a /a“) „a /a“ x",
		"[a](/a)“x” [a](/a)«x» [a](/a)>x [a](/a)&gt;x":                   "a /a “x” a /a «x» a /a >x a /a >x",
		"„<a href='/one'>1</a>“ x":                                       "„1 /one“ x",
		"<div>„<a href='/one'>1</a>“ &lt;<a href='/two'>2</a>&gt;</div>": "„1 /one“ <2 /two>",

		// One space is enough where Glamour writes one itself.
		"[a](/a)![](/b) [a](/a)[](/b) [a](/a)[][r]\n\n[r]: /r": "a /a /b a /a /b a /a /r",
		"[a](/a)<img src='/b'> [a](/a)<img alt='' src='/b'>":   "a /a /b a /a /b",
		"[a](/a)<img src='/b' alt='b'> [a](/a)<img alt='b'>":   "a /a Image: b /b a /a Image: b",
		"[a](/a)[<b></b>](/b) [a](/a)[![](/b)](/c)":            "a /a /b a /a /b /c",
		"[a](/a)[ b](/b) [a](/a).[](/b)":                       "a /a b /b a /a. /b",
		"[a](/a)[**b**](/b)":                                   "a /a b /b",
		"<div><a href='/a'>a</a>< x</div>":                     "a /a < x",
		"[a](/a)[](#top)b [a](/a)![]()b":                       "a /a b a /a b",
		"<a href='/a'>a</a>![](/b)":                            "a /a /b",
		"<div><a href='/a'>a</a><img src='/b'></div>":          "a /a /b",

		// These show no address after their text, or are as the ticket has them.
		"[a](#top)b ![a]()b `[a](/a)b` \\[a](/a)b": "ab Image: ab [a](/a)b [a](/a)b",
		"![[a](/a)b <https://e.com>c](/i)":         "Image: ab https://e.comc /i",
		"https://e.com/a":                          "https://e.com/a",
		"![a](#x)b [a](#x)b":                       "Image: a #x b ab", // An image shows any address.
		"[a](#%zz)b [a](#t%20p)b":                  "ab a #t%20p b",
	} {
		if got := ansi.Strip(rendered(t, in, 100)); got != want {
			t.Errorf("%q shows %q, want %q", in, got, want)
		}
	}
	// In a table too, also in one that shows as it is written.
	table := "| [a](/a)b | [![a](/a)](/l)[![b](/b)](/m) |\n|--|--|\n| ![a](/a)c | x |"
	plain := ansi.Strip(rendered(t, table, 76))
	for _, want := range []string{" a /a b ", " Image: a /a /l Image: b /b /m", " Image: a /a c "} {
		if !strings.Contains(plain, want) {
			t.Errorf("the table lacks %q:\n%s", want, plain)
		}
	}
	if plain = ansi.Strip(rendered(t, table, 20)); !strings.Contains(plain, "[a](/a)b |") {
		t.Errorf("the narrow table isn't as written:\n%s", plain)
	}
}

// TestMarkdownPanics: a panic in Glamour, which would end Focus, is an error.
func TestMarkdownPanics(t *testing.T) {
	defer func() { drawMarkdown = glamourDraw }()
	drawMarkdown = func(string, int) (string, error) { return "", errors.New("broken") }
	if out, err := renderMarkdown("x", 76); err == nil || err.Error() != "broken" || out != "" {
		t.Errorf("an error gives %q and %v", out, err)
	}
	drawMarkdown = func(string, int) (string, error) { panic("oh no") }
	out, err := renderMarkdown("x", 76)
	if err == nil || err.Error() != "rendering the Markdown: oh no" || out != "" {
		t.Errorf("it gives %q and %v", out, err)
	}
	r, _ := ticketRouter(t, "**written**")
	r.press("enter")
	if s := stripped(r.m); !strings.Contains(s, "**written**") {
		t.Errorf("the page lacks the plain text:\n%s", s)
	}
}

// TestMarkdownStuckRenderings: only so many renderings that were given up run at
// a time, and there is room again when they end.
func TestMarkdownStuckRenderings(t *testing.T) {
	defer func(d time.Duration) { drawMarkdown, markdownWait = glamourDraw, d }(markdownWait)
	end, runs := make(chan struct{}), atomic.Int32{}
	drawMarkdown = func(s string, _ int) (string, error) {
		runs.Add(1)
		if s == "slow" {
			<-end
		}
		return "drawn", nil
	}
	markdownWait = time.Millisecond
	for range markdownStuck {
		if _, err := renderMarkdown("slow", 76); err != errMarkdownSlow {
			t.Errorf("a slow one gives %v", err)
		}
	}
	markdownWait = time.Minute
	if _, err := renderMarkdown("quick", 76); err != errMarkdownBusy || runs.Load() != markdownStuck {
		t.Errorf("with %d running, one more gives %v", runs.Load(), err)
	}
	close(end)
	waitRenderings()
	if out, err := renderMarkdown("quick", 76); out != "drawn" || err != nil {
		t.Errorf("after they end it gives %q and %v", out, err)
	}
}
