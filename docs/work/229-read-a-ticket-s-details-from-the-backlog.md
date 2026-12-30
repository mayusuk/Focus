# Work plan: Read a ticket's details from the backlog

**Issue:** [#229](https://github.com/mayusuk/Focus/issues/229) (feature)
**Branch:** `issue/229-read-a-ticket-s-details-from-the-backlog`
**Base:** `origin/main @ bcfce66` (checked before branching)
**Status:** Done

## Summary

Enter on a ticket in the Backlog tab opens its details over the whole body of the Project view: its fields, and its description as rendered Markdown. `]` and `[` go through the tickets as filtered, `d` dispatches, and Esc goes back to the ticket's row. Ticket text comes from other people, so none of it can reach the terminal as a command.

## Context

- Spec: FR-052, FR-009, FR-028, FR-051. Plan: `docs/plans/2026-12-29-project-tabs-and-ticket-details.md`, task T5, with D2, D6, D7 and D13.
- `internal/store/tickets.go` keeps each ticket's body, author, labels, assignees and creation date, and `projectData.backlog` already holds them, so the page reads nothing new.
- A `Pane` can be hidden (`Pane.Hidden`, #225), but the first pane always showed until now, and the motions act on lists only.
- Work plan #226, D5, has Enter on a ticket say that there is nothing to peek at. This issue replaces that for a ticket, also for one that is being dispatched; for an empty tab it stands. The rest of #225 to #228 is unchanged.
- #230 opens the same page from a session. The page is a pane of its own over the others, which keep their tab, selection, panel and focus under it.
- Glamour v2, read at v2.2.0 and v2.3.0 and tried: it removes control characters, also ones written as entities, but lets marks that reorder text through (`&#x202e;`), and it puts the ticket's addresses in terminal hyperlinks. Thousands of nested quotes take it minutes.

## Approach

- `ticket_page.go`: the page is a third pane of the Project view, which hides the other two while it is open. It follows the list each time the rows are rebuilt.
- `markdown.go`: the source is cleaned (control characters and reordering marks show as escapes, tabs become spaces), references that would decode to such a character are kept as written, Glamour renders it, and only the sequences that set colours are kept from what comes out. A rendering that fails, panics or takes too long gives way to the plain text.
- `Page.Scroll` is content that the motions and the mouse wheel scroll, beside `Page.List`.

## Steps

- [x] Render untrusted Markdown with Glamour v2, and its tests.
- [x] Pages that scroll, and panes of which any can be hidden.
- [x] The ticket page with its keys, hints, Help and messages, and its tests.
- [x] Snapshots at 80 and 200 columns.
- [x] End-to-end tests.
- [x] `README.md`, the release checks, and the notes on earlier plans.

## Acceptance criteria

- Enter opens the details at full width without a network call, and Esc returns to the row of the ticket last shown.
- `]` and `[` follow the filtered order and stop at the ends with a message.
- `d` opens the dispatch picker for the ticket shown, and a dispatch returns to Backlog.
- A ticket with no description says so.
- Headings, emphasis, lists, task lists, links, quotes, tables and code blocks show rendered; an image shows its alternative text and link. If rendering fails, the plain text shows.
- A long description scrolls to its end at 80x24, and long lines, code, tables and wide characters stay inside the page.
- Control characters and escape sequences in any ticket field can't move the cursor or change colours, including ones written as HTML entities; a test covers each field.
- A ticket that leaves the backlog while it is open stays readable, and the page says it is gone from the list.
- The jump key and notifications leave the page and open their session.
- Snapshots at 80 and 200 columns are added, the hints, Help and `README.md` list the keys, the end-to-end tests are updated, and `scripts/check.sh` passes.

## Decisions

- **D1** [gap] FR-052, plan D6: Glamour v2.3.0, not the v2.2.0 that the plan tried. Why: v2.2.1 and v2.3.0 keep email addresses in tables and the numbers of numbered tasks, line up wrapped list items, and render deeply nested lists much faster. The plan chose Glamour v2, not a release.
- **D2** [gap] FR-052: The description's line breaks show as line breaks. Code has one colour, without highlighting by language. Emoji names such as `:tada:` show as written. A heading keeps its marks, as in `## Steps`, and an image shows as `Image: <alternative text> <address>`. Why: GitHub shows a ticket's line breaks too, the palette has no colours for syntax, a heading's level then shows without colour too, and an image's text would else pass for the ticket's own.
- **D3** [gap] FR-052: A control character, or a mark that reorders text, shows as an escape such as `\x1b`, as in the rest of Focus. A reference that stands for one, such as `&#27;`, shows as written. Addresses show as text, after the link's own, and aren't terminal hyperlinks; so does that of a link written in HTML, which Glamour leaves out, with a space after it when text would else run on from it. A link within the page, such as `#top`, shows only its text, since it leads nowhere here. Why: the developer sees what the ticket holds, and nothing from it is in an escape sequence. Opening links is #216's.
- **D4** [gap] FR-052: A description that takes over a second to render shows as plain text, and isn't tried again at any width while Focus runs. While three such renderings still run, other descriptions show as plain text too, until their page opens again or changes width. Why: text made for it can take Glamour minutes and Glamour can't be stopped, so Focus must neither hang on a ticket each time it is opened nor use up the processor.
- **D5** [gap] FR-052: The fields are Repository, Labels, Author, Assignees and Opened (its age), under the title, and scroll with the description. An empty one says `none`, `nobody` or `not known`. A description with nothing to show, such as only an HTML comment, counts as none. Why: the spec names the fields, not their form.
- **D6** [gap] FR-052: The line about comments stays at the bottom, and the one that says the ticket has gone stays at the top, while the rest scrolls. The header has the ticket's number, its place in the list, and which lines show when not all do. In a page of fewer than 6 rows, or one that the two would fill, neither shows, so that the ticket does. Why: they matter wherever the developer has scrolled to.
- **D7** [ambiguity] FR-052: A ticket that a refresh changes shows as changed, at the same place. "Gone from the list" also holds for one that no longer matches the filter, and the page says which it is. Why: the page shows what the store has.
- **D8** [gap] FR-052: `d` refuses a ticket that has left the backlog, and says why. `]` and `[` go on from the place it had, and Esc goes to the row nearest to it. Why: it may be closed, or have a session, which a dispatch again asks about first (US1.5).
- **D9** [gap] FR-052, FR-051: On the page, `1` to `4` leave it for their tab, `3` for the list; `f` and Enter say that Esc goes back to the list; and Tab says there is one page, as in the panel. Why: a key works or says why not.
- **D10** [gap] FR-052, #226 D5: Enter also opens a ticket that is being dispatched, whose header says `Starting…`. Why: reading it does no harm.
- **D11** [gap] FR-028: On a ticket's row the hints offer Enter right after dispatch, as `read`. Why: dispatch stays first for a first-time user (SC-008).
- **D12** [gap] FR-052: A table that would lose text at the page's width shows as it is written, in a code block, followed by any address that it only refers to. When quotes and lists around it leave it no room at all, the whole description shows as plain text. Why: Glamour cuts a header that is wider than its column and empties columns without room, and nothing would say so.

## Verification

The whole `scripts/check.sh`, without `--unit`, as the issue asks.

## Risks and open questions

- Glamour adds goldmark, chroma and others, and raises a few modules that Bubble Tea and Lip Gloss use too. The snapshots show whether any width changed.
- `focus hook` runs in the same binary at every event of an agent, so its start must not get slower.

## Outcome

Done as planned. The page is in `internal/tui/ticket_page.go` and the rendering in `internal/tui/markdown.go`, each with its tests.

23 snapshots changed and 8 are new, `TestTicketPageGolden` at 80 and 200 columns. The changed ones have `Enter read` in the hints of a ticket's row, and the new keys in Help; no width changed with the raised modules. `TestReadTickets` is a new end-to-end test, at 80 columns, and `TestSC004EveryActionByItsKey` runs the new actions by their keys. The end-to-end help tests press `G` to see the end of Help, which no longer fits in 50 rows.

The whole `scripts/check.sh` passed, with the integration tests, on its second run. The first failed in two tests: `TestQuestionsNotifyWithFocusClosed`, which is known to be flaky under load, and this change's `TestTicketFieldsAreSafe`. That one had tried only the repository, because the list's own ticket replaced the hostile one; it now tries every field.

Glamour's cost: the binary grows from 20.0 MB to 35.6 MB, and `focus --version` takes about 5 ms longer to start (200 runs: about 0.8 to 1.0 s before, 1.9 to 2.0 s after), which `focus hook` pays at each event of an agent.

A rendering that is given up on after a second (D4) goes on in the background until it ends, since Glamour can't be cancelled. That text isn't tried again, and at most three such renderings run (D4).

Review round 1: R1 and R3 to R6 changed the code and tests, and R2 and R6 the decisions. A slow description is remembered for as long as Focus runs, and slow renderings are limited to three (R1, D4). `internal/tui/markdown_source.go` is new: it shows a table that would lose text as it is written (R3, D12) and the address of a link written in HTML (R4, D3). It reads the Markdown with goldmark and `golang.org/x/net/html`, which Glamour already brought in, and which are now direct dependencies. R5 and R6 added tests for a panic in Glamour and for a page with few rows. R2 completed D2, and R7 rewrapped three comments. Nothing was pushed back on.

Review round 2: R8 fixed the check of a table's width for a bare `www.` address, which shows with `http://` in front, and added `TestMarkdownWideHeaders`, which tries ten kinds of header at each width. R9 completed D3. Nothing was pushed back on.

Review round 3: R10 put a space between the address of an HTML link and text that follows it at once, such as the next cell of an HTML table, and completed D3. Nothing was pushed back on.

Review round 4: R11 puts the prefix of a table's containers before each of its lines when it shows as written, so that it also works for lines without their list item's indent or quote's mark (D12). R12 looks at whether a mark after an HTML link ends the emphasis around it, so that text which opens with a mark is kept apart too (D3). Nothing was pushed back on.
