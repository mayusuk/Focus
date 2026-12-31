# Work plan: Text still runs on from some link addresses on the ticket page

**Issue:** [#250](https://github.com/mayusuk/Focus/issues/250) (bug)
**Branch:** `issue/250-text-still-runs-on-from-some-link`
**Base:** `origin/main @ 5b3a067` (checked before branching)
**Status:** Done

## Summary

On the ticket page, text right after a link no longer runs on from the link's address, so the page doesn't show an address that the ticket doesn't have. This now holds for links and images written in Markdown too, and after an HTML link that a stray `<` follows.

## Context

- Spec: FR-052. Work plans #229, D3 (an HTML link's address shows after its text, with a space when text would run on from it) and #243, D1 (what counts as running on). The code is `internal/tui/markdown_source.go`, which rewrites the Markdown before Glamour draws it.
- **Root cause, Markdown links.** `showLinks` looks only at links written in HTML. Glamour writes the address of any other link or image right before what follows.
- **Root cause, a stray `<`.** `gapBefore` asks the HTML tokenizer what a `<` starts, but in running text Markdown decides that, and takes fewer things for a tag. What Markdown shows as text was skipped up to a later `>`, as if nothing showed.
- goldmark doesn't keep where a link ends.

## Approach

- `inline` holds what the parser found in running text: its tags, and the places where addresses of HTML links go. `gapBefore` skips a `<` there only when a tag starts at it. In an HTML block it still asks the tokenizer.
- The parser of links is wrapped, so that each link and image has its end. `showLinks` then puts the same space after them as after an HTML link, with `gapAfter`, once all the places of addresses are known.
- `gapBefore` goes by the character that shows, for a character reference or one after a backslash, and knows closing marks beyond ASCII. Without that, marks that follow the address of a Markdown link directly today would move away from it.

## Steps

- [x] Go by the parser's tags after an HTML link: tests, then the fix.
- [x] Keep the address of a Markdown link or image apart from what shows after it: tests, then the fix.

## Acceptance criteria

- Every example in the issue shows a space after the address, each with a test that fails before the fix.
- Punctuation that ends a sentence, and a closing bracket or quote, still follow the address directly.
- `scripts/check.sh` passes.

## Decisions

- **D1** [ambiguity] FR-052, #243 D1: "A closing bracket or quote" and a mark "that ends the sentence" are what shows, so also one written as `&quot;` or `\.`, and also those of other scripts, such as `’`, `”`, `」` and `。`. A closing bracket, a closing quote or a full stop beyond ASCII ends the address, whatever follows it. A mark that closes in some languages or places and opens in others, such as `“`, `«`, `»`, `‹`, `›` and `>`, goes with the address only when nothing shows right after it, as a full stop does: `„docs /docs“ and`, but `docs /docs “and”`. Why: the reader sees the mark, not how it is written, and text in Chinese or Japanese has no space after its full stop.
- **D2** [gap] FR-052, #229 D3: The space after the address of an HTML link, by the rules of #243's D1, also goes after that of a link or image written in Markdown, by reference or in `<>` too, email addresses included. This widens #229's D3, which has it for HTML links only. None goes where no address shows: after a link within the page, an empty address, or a link in an image's alternative text. Why: the issue asks for it, and an address that the ticket doesn't have misleads whichever way the link was written.
- **D3** [gap] FR-052: A bare address, such as `https://example.com/a`, gets no space, also when a tag that shows nothing follows it. Why: it shows as the ticket has it.
- **D4** [open] FR-052, #229 D3: Text still runs on from the address of an image written in HTML, as in `<img src='/b'>c`, which shows `/bc`. Why: this issue is about links, and images written in Markdown; #252 has the rest.

## Verification

- The whole `scripts/check.sh`, without `--unit`, as the issue asks.
- A run over generated descriptions that compares what shows with the code before this change: only blanks may differ, and nothing may run on from an address.
- The time that 65 kB of links takes.

## Risks and open questions

- More text goes through the rewriting than before, since Markdown links are common. The space must not change how the rest of the Markdown reads.

## Outcome

Done as planned, in `internal/tui/markdown_source.go`. The tests are in `internal/tui/markdown_test.go`: more cases in `TestMarkdownHTMLLinks`, and `TestMarkdownLinkAddresses` for links and images written in Markdown, in tables too. All of the issue's examples are among the cases, and both tests failed before their fix.

Two more things changed after an HTML link. An empty link right after it no longer gets two spaces before its address, and in an HTML block a tag with a colon in its name, such as `<o:p>`, no longer counts as text.

The generated run is not a test here. Its last run, of a minute, drew 221,117 short descriptions made of links, images, tags, marks and containers, with the code before this change and after it. In 173, more than blanks differed: a random unpaired `*` right after an address reads another way with a space before it, so that a stray `*` shows or not, which #243 found and left too. In the ones it could judge, text ran on from an address in one: `[r][` right before an HTML link and a `]`, where the address that is put in makes a link of `[r]`, which wasn't one. It is left as it is.

65 kB of Markdown links takes about 5 to 20 ms more than before, and 65 kB of HTML links about as long as before.

Follow-up: #252, the address of an image written in HTML (D4).

The whole `scripts/check.sh` passed, with the integration tests, on its first run.

Review round 1: R1 puts a backslash before a `#` right after the new space, since a `#` after a space at the end of a heading closes it and doesn't show; the generated run above missed it. After an HTML link the `#` was lost before this change too, and now shows. R2 keeps closing quotes such as the German `“`, and `>`, with the address when nothing shows right after them (D1). R3 leaves out the space before a link or image that Glamour starts with one, such as an image without text. R4 tests an image whose address starts with `#`. Two more cases cover the branches that no test ran. Nothing was pushed back on.

A new run of a minute, with headings, `#`, these quotes, `>`, and links and images without text, but without `*`, `_` and `~`, tried 262,736 descriptions. Apart from the `#` that now shows, only blanks changed, no address got two spaces before it that had one, and nothing ran on, leaving out what follows an image written in HTML (#252).

The whole `scripts/check.sh` passed again after the fixes, on its first run.

Review round 3: R5 lets `»` and `›` go with the address only when nothing shows right after them, as D1 says of such marks, since German and Danish open quotes with them. Nothing was pushed back on.
