# Phase 0 spikes

Each spike proves one of the risks R1 to R5 in [plan.md, Risks and spikes](../specs/001-focus-v1/plan.md#risks-and-spikes) with a throwaway demo, or shows that the plan must change before Phase 1. Every spike follows the conventions below.

**[FINDINGS.md](FINDINGS.md) summarises all five spikes**: each one's result, the plan changes they propose, the inputs for Phase 1, and the open items, including the manual checks still to run.

## Folder

- One folder per risk: `spikes/<risk>-<name>/`, for example `spikes/r2-ctrl-c-detach/`.
- Each folder is a `package main` program, built and vetted by CI with the rest of the module, plus any helper scripts it needs.

## FINDINGS.md

Each spike folder has a `FINDINGS.md` with these sections, in this order:

1. **Question**: the risk being tested, in one or two sentences.
2. **Setup and versions**: macOS, Go, tmux, agent CLI and any other tool versions used.
3. **What was tried**: the approaches, including the ones that did not work.
4. **Result**: what happened, with evidence (output, logs, timings).
5. **Manual check**: steps the owner follows to see it work, ending with a checkbox, for example `- [ ] Owner ran the steps above and saw the expected result`.
6. **Recommendation for Phase 1**: what Phase 1 should build, or how the plan should change.

## Throwaway code

Spike code is throwaway. Nothing under `cmd/` or `internal/` imports anything under `spikes/`; Phase 1 rebuilds what a spike proves in its proper package.

## Tests that need tools CI lacks

CI has Go and tmux only. A test that needs anything else (Claude Code, Codex, a `gh` login, terminal-notifier, a GUI terminal) must call `t.Skip` with the reason when the tool is missing or the opt-in env var is unset, for example:

```go
if os.Getenv("FOCUS_SPIKE_LIVE") != "1" {
	t.Skip("set FOCUS_SPIKE_LIVE=1 to run against a live Claude Code")
}
if _, err := exec.LookPath("claude"); err != nil {
	t.Skip("claude not on PATH")
}
```
