# Spike R4: tell whether Focus's window is in front

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Risks and spikes R4, Technical context (Terminal UI: focus reporting), What changed (Notifications: a front-state flag from terminal focus events), Data and state (table `ui`), Commands (`focus hook tmux`: focus changes while attached); `specs/001-focus-v1/spec.md`, FR-039, US9.3.

## Question

Does Bubble Tea v2's focus reporting tell Focus reliably when its window or tab gains and loses focus, in iTerm2 and in Terminal.app? While the developer is attached to a session through the private tmux server, can tmux's focus hooks carry the same signal? If a terminal doesn't report focus, can macOS say which window is in front instead?

## What to build

In `spikes/r4-focus-events/` (see `spikes/README.md`):

- A minimal Bubble Tea v2 program (check the current v2 import path and how to enable focus reporting) that shows "in front" or "in background" and logs each focus and blur event with a timestamp to a file.
- A tmux variant: the same program run inside a private tmux server (`tmux -L <socket>`, `focus-events on`) with `pane-focus-in` and `pane-focus-out` (or `client-focus-in` and `client-focus-out`) hooks that append to the same log, to see what reaches the program and what reaches the hooks while attached.
- A fallback probe: a command that asks macOS for the frontmost app and window (for example through `osascript` and System Events, or `lsappinfo`) and, for iTerm2, the current session ID, so it can be compared with the window the program runs in.
- Unit tests for what doesn't need a GUI: decoding the focus-in and focus-out escape sequences if the spike handles them directly, and comparing the fallback's output with a recorded window identity.

## What to find out and record in FINDINGS.md

- For iTerm2 and Terminal.app separately: are focus events reported when switching apps, switching windows of the same app, switching tabs, and switching Spaces? Any terminal setting needed.
- Inside tmux: which hooks fire, and whether the program inside still gets focus events.
- How the fallback performs: speed, permissions it needs (Automation or Accessibility), and whether it can tell Focus's tab from another tab of the same terminal.
- macOS, iTerm2, Terminal.app, tmux and Bubble Tea versions tested.
- Recommendation: rely on focus events, on the fallback, or on both (events where reported, fallback in Terminal.app, for example).

## Acceptance criteria

- [ ] The spike builds and its unit tests pass in CI; anything that needs a GUI terminal or osascript skips unless `FOCUS_SPIKE_LIVE=1` is set.
- [ ] `FINDINGS.md` has a filled-in matrix of terminal × switch kind (app, window, tab, Space) × direct or through tmux, with the observed result in each cell, or a manual check the owner runs to fill it, with exact steps.
- [ ] `FINDINGS.md` states the recommendation and, if it changes the plan (for example, adding the fallback as a requirement), says so plainly for the findings task to collect.
