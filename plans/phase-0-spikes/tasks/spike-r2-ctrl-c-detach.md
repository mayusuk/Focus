# Spike R2: one Ctrl-C to the agent, a quick second one detaches

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Risks and spikes R2, Key decisions K2 and K5, Configuration (`[attached]` in keymap.toml); `specs/001-focus-v1/spec.md`, FR-018, FR-019, US3.4, US3.5, J4.

## Question

On a private tmux server (`tmux -L <socket>`) with its own config and no prefix key, can a key table pass the first Ctrl-C to the agent and turn a second Ctrl-C within 500 ms into a detach that the agent never receives, leaving the session running? Does Ctrl-] detach without ever reaching the agent?

## What to build

In `spikes/r2-ctrl-c-detach/` (see `spikes/README.md`):

- A tmux config file for the private server: no prefix (`prefix None` or equivalent), `remain-on-exit on` so dead panes keep their exit status, a status bar that runs a command (a stand-in for `focus status`, such as a script that prints a fixed count), and the Ctrl-C and Ctrl-] bindings.
- The Ctrl-C mechanism. Ideas to try, record which works: a root-table `C-c` binding that sends `C-c` to the pane, records a timestamp (tmux option or user variable) and switches to a one-shot key table whose `C-c` detaches; a `run-shell` helper that compares times; tmux's `repeat-time`. The window must be configurable (500 ms default, from `detach_window_ms`).
- A demo `package main` that starts the private server with that config, starts a target program in a session (a small fake agent that counts SIGINTs and prints them), attaches in place in the current terminal, and prints whether the session is still alive after detach.
- An integration test using real tmux on a throwaway socket (CI installs tmux). Attaching needs a client with a terminal; use a pseudo-terminal (for example `github.com/creack/pty`) or tmux control mode, whichever really exercises the key bindings. The test must clean up its server.

## What to find out and record in FINDINGS.md

- Which mechanism works, and the exact config lines.
- Whether a single Ctrl-C reaches the agent with no extra delay the developer would notice.
- Whether a quick second Ctrl-C is ever delivered to the agent (it must not be).
- Behaviour of a third Ctrl-C after a slow second one (each slow press should reach the agent).
- How Ctrl-] is bound and that the agent never sees it.
- The tmux version tested, and any terminal settings needed in iTerm2 and Terminal.app.
- Recommendation for Phase 1's `internal/host/tmux`.

## Acceptance criteria

- [ ] The integration test passes in CI with real tmux and proves: one Ctrl-C reaches the fake agent and the client stays attached; two Ctrl-C within the window detach the client, the fake agent counts exactly one SIGINT, and the session is still alive; two Ctrl-C further apart than the window both reach the agent and the client stays attached; Ctrl-] detaches and the agent counts no SIGINT.
- [ ] The detach window is a parameter of the demo and the test, defaulting to 500 ms.
- [ ] The test uses its own socket name and kills its server even on failure; it never touches the developer's default tmux server.
- [ ] `FINDINGS.md` answers the questions above and has a manual check for the owner: run the demo in iTerm2 and in Terminal.app, press Ctrl-C once, twice quickly, twice slowly, and Ctrl-].
