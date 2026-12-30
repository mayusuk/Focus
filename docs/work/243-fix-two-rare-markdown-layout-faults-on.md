# Work plan: Fix two rare Markdown layout faults on the ticket page

**Issue:** [#243](https://github.com/mayusuk/Focus/issues/243) (bug)
**Branch:** `issue/243-fix-two-rare-markdown-layout-faults-on`
**Base:** `origin/main @ 5263bcb` (checked before branching)
**Status:** Done

## Summary

A table that shows as it is written on the ticket page no longer turns the rest of the description into code, and no table loses text there because its room was guessed wrong. The address of a link written in HTML keeps apart from whatever shows right after it, such as an image.

## Context

- Spec: FR-052. Work plan #229: D3 (the space after an HTML link's address) and D12 (a table that would lose text shows as written). The code is `internal/tui/markdown_source.go`.
- **Root cause, tables.** The code guesses, from the text of the lines, what the parser and Glamour know:
  - `fenceTables` puts the containers' prefix before every line but the one where the fence opens. When the header's line lacks the prefix, the fence opens outside the container and its end, inside it, isn't one. This is the issue's first scenario.
  - `tablePlace` finds a row's text by skipping blanks and `>`, and so drops a `>` that is the row's own, in a line indented by four or more.
  - `losesText` draws the rows alone from the start of a line, where one such as `- a | b` starts a list, so that the table isn't tried.
  - `losesText` guesses the room of a table too. It is wrong in a task, in a definition, in an item whose number has fewer digits than the list's last, and in a list in a quote in a list. A table can fit at one width and be cut at the next, so it then loses text, against D12.
- **Root cause, links.** `gapBefore` looks at one character of the source after the link, not at what shows. So `!` ends the address although `![` starts an image, `.` does although `.com` follows, and an `<img>`, an address in `<>` and a tag with a `>` in an attribute or comment are skipped as tags that show nothing.

Found by comparing thousands of generated descriptions with what D3 and D12 promise.

## Approach

- `fenceTables` writes the whole prefix before the opening fence too, unless a container starts on that line.
- `tablePlace` takes each row's start from the parser. `losesText` draws the rows as lines that go on a text.
- `tableRoom` works out the width as Glamour does.
- `gapBefore` reads on, over marks and tags that show nothing, until it knows whether something shows right after the address. `tagAt` reads a tag with the HTML tokenizer in place of a regular expression.

## Steps

- [x] Show only the table as written, whatever its lines lack: tests, then the fix.
- [x] Work out a table's room as Glamour does: test, then the fix.
- [x] Keep an HTML link's address apart from what shows after it: tests, then the fix.

## Acceptance criteria

- Both scenarios show the expected result, each with a test that fails before the fix.
- `scripts/check.sh` passes.

## Decisions

- **D1** [ambiguity] FR-052, #229 D3: "Text would run on from it" also holds when only marks such as `.`, `:` or `!` are between the address of an HTML link and what shows next: another link's text, an image, or the rest of a word. The space goes before the mark, as in `docs /docs .Next`. A closing bracket or quote ends the address, whatever follows. Why: `/docs.Next` reads as another address, and every one of those marks can be in one.

## Verification

- The whole `scripts/check.sh`, without `--unit`, as the issue asks.
- A run of about a minute over generated descriptions: tables after text, in nested quotes, lists, tasks and definitions, with and without matching indents, at 30 to 129 columns, and HTML links with every kind of element after them.

## Risks and open questions

- `tableRoom` follows Glamour v2.3.0. If a later version lays lists out in another way, the tests of tables in containers at every width fail.

## Outcome

Done as planned, in `internal/tui/markdown_source.go`. The tests are in `internal/tui/markdown_test.go`: more cases in `TestMarkdownWideTables` and `TestMarkdownHTMLLinks`, and `TestMarkdownTableRoom`, which draws a table in 18 kinds of container at every width from 30 to 120 columns. Both of the issue's scenarios are among the cases, and each of the three tests failed before its fix.

The comparison went further than the issue in one respect that matters: a table's header could be cut, with its text lost, in a task, a definition, or some lists.

The generated run is not a test here, since `TestMarkdownTableRoom` and the loops of `TestMarkdownWideTables` cover what it found, and always try the same. Its last run, of two minutes in all, tried 11,601 descriptions with a table, of which 2,391 show it as written, and none broke D12. An earlier form of the comparison found 266 faults in 2,921 with the code before this change. It also tried 137,078 with HTML links: no text ran on from an address. In 56, made of random unpaired `*` right after a link, the space before the marks changes which of them count as emphasis, so that a stray `*` shows or not. The code before this change does the same: another run found 40 such texts in 82,993, and it changed the emphasis of all 40 too. It is left as it is.

After an HTML link, the code looks at the next 300 bytes rather than 1000, since reading tags properly takes longer: 65 kB of empty links took half a second, and now take 0.2 s.

Not changed: text also runs on from the address of a link or image written in Markdown, as in `[a](/a)b`, which shows as `a /ab`. #229's D3 asks for the space after a link written in HTML only.

The whole `scripts/check.sh` passed, with the integration tests, on its second run. The first failed only in `TestQuestionsNotifyWithFocusClosed`, which is flaky under load (#244).

Review round 1: R1 keeps the space when the 300 bytes end right after a tag or a mark, since what follows isn't known then. R2 tests that a closing bracket or quote ends the address, whatever follows (D1). Nothing was pushed back on.
