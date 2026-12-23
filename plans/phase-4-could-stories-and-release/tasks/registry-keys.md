# Put the dispatch picker's keys in the action registry, and take every key named in a text from it

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, FR-025, FR-028, FR-029, US11.5 ("the hints show it"). Plan decisions 3 and 4. It prepares `help-overlay` and `keymap-file`; nothing the developer sees changes.

## What it builds on

`internal/tui/registry.go`: `Action`, scopes by `ViewID`, `Lookup`, `Key` and `KeyLabel`. The hint line already takes its keys from there. Two things don't:

- the dispatch picker (`picker.Key` and `picker.Hints` in `internal/tui/dispatch.go`) switches on literal keys;
- about 40 messages and panel texts name a key literally, such as "u resumes it", "attach with a" and "c cleans up" (`peek.go`, `lifecycle.go`, `resume.go`, `merged.go`, `diff.go`, `projects.go`, `project.go`, `dispatch.go`, `ticket_group.go`, `actions.go`).

## What to build

- **A scope for the picker.** Its keys become actions with names, hints and keys in a scope of their own, `picker`. An overlay names its scope and gets its keys through the registry. An overlay's scope never falls through to the view's or the global keys, so a stray key does nothing, as today. The command line offers an action only where it can run.
- **One way to name a key in a text.** A helper gives the label of an action's key in a view, as things stand, and when it has no key there, its command, such as `:resume`, which always works. Every text that names a key uses it, including those that name two (`y` and `n`) or a sequence (Ctrl-W, then `j` and `k`). A text from `internal/core` that names a key gives the action instead, and the TUI adds the key.
- **A test that keeps it so:** it builds the model with every action on another key, goes through the views' texts, refusals and hints, and fails on one that still shows a default key.
- `KeyAction`, which SC-004's test reads, is told of the actions an overlay runs too, and the tour covers them.

## Acceptance criteria

- [ ] No golden file changes: with the default keys, every screen is as before.
- [ ] The picker behaves as before for every key, the arrow keys, Tab and Esc included, and in Insert mode.
- [ ] The remapping test above covers each refusal in `refusal`, each panel text by state, the lifecycle questions and messages, the merge announcement at 80 columns, the picker, and the Diff view's and Projects view's texts.
- [ ] An action with no key in the view shows as `:<name>` in texts and is left out of the hint line.
- [ ] Questions and messages still keep what matters at 80 columns when a key's label is long, such as `Ctrl-Shift-Up`.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
