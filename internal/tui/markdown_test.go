package tui

import (
	"regexp"
	"strings"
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

// TestMarkdownGivesUp: text that takes Glamour minutes fails instead.
func TestMarkdownGivesUp(t *testing.T) {
	defer func(d time.Duration) { markdownWait = d }(markdownWait)
	markdownWait = 20 * time.Millisecond
	start := time.Now()
	if _, err := renderMarkdown(strings.Repeat("> ", 4000), 76); err != errMarkdownSlow {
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
