# Remap any key in keymap.toml, including the attached keys

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/spec.md`, US11.5, FR-019, FR-029; `specs/001-focus-v1/plan.md`, Configuration (`keymap.toml`), Data and state. Plan decisions 3 and 4.

## What it builds on

- `NewRegistry` already checks clashes and prefixes. After `registry-keys` the registry also holds the picker's keys, and all texts follow it.
- `internal/config`: `Problem` and `Problems`, `Paths`, and `[attached]` in `config.toml`, which `internal/host/tmux` turns into bindings with `TmuxKey`. Each attach loads that tmux config again.

## What to build

- **Loading** in `internal/config`: `Paths.Keymap()`, and a loader that returns the overrides by section, or every problem at once. A missing file means no overrides. Keys are written as in plan.md's example, `ctrl-]`, `shift-tab`, `g g`; the registry's `ctrl+w` form is accepted too.
- **Applying** in `internal/tui`, by the rules of decision 3: the sections and what each covers, `[peek]` as `[project]`, an action's keys replaced within a section, a key taken from its old action, and `""` to turn a key off.
- **Problems,** each naming the file, the section, the line's key and a fix: an unknown section, action or key; an action that doesn't work in that view; one key given twice; a key that starts a longer one; a key a terminal can't send; and `command-line` or `help` left with no key. With any problem, Focus starts on the default keys and shows the problems on the Projects view, as it does for `config.toml`. It never fails to start.
- **`help` may not exist yet** when this is built, since `help-overlay` runs beside it: whichever merges second adds the rule that it keeps a key.
- **`[attached]`** in `keymap.toml`: `detach_window_ms` and `detach_key`. `detach` accepts only `"ctrl-c ctrl-c"`, since FR-019 fixes it; anything else is a problem that says so. `config.toml`'s `[attached]` still works, with a warning that names the new place, and `keymap.toml` wins where both set a value. Every caller of `Config.Attached` gets the merged value from one function.
- **`focus doctor`** has a row for the keymap: none, fine with the number of keys changed, or its problems.
- **Documentation:** a short section in `README.md` with an example.

## Acceptance criteria

- [ ] US11.5: with `"x" = "attach"` under `[project]`, `x` attaches, `a` does nothing, and the hint line, the help overlay if it is built, and every text that named `a` show `x`.
- [ ] plan.md's own example loads without a problem and changes nothing but what it says.
- [ ] Every action of the registry can be moved to another key by the file. The test goes over the registry, picker included.
- [ ] Swapping two actions' keys works, in either order of the lines.
- [ ] Table test of every problem above, several in one file, and a file that isn't TOML. In each case the defaults are in force, whole.
- [ ] A multi-key override such as `"g d" = "diff"` works, and one that hides `g g` is reported.
- [ ] The merged `[attached]` values reach the rendered tmux config from each caller, with either file, both and neither.
- [ ] CI integration test: a changed `detach_key` detaches from a real tmux session, and the old one reaches the agent.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
