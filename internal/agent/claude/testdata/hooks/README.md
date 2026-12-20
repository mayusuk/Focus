# Recorded Claude Code hook payloads

`TestParseHookContract` runs every payload here through `ParseHook`. Each case
in [`manifest.json`](manifest.json) names its file, says whether the payload
was **captured** from a live Claude Code or **hand-built**, says where it came
from, and gives what `ParseHook` must return, or that it must fail. The test
fails when a payload has no case, so every file says what it is (plan.md, R8).

All of today's payloads are **hand-built** from the Claude Code hooks reference
(code.claude.com/docs/en/hooks, read on 2026-12-19, Claude Code 2.1.353), and
the PermissionRequest ones start from the R1 spike's
(`spikes/r1-permission-hold/testdata/`). None was captured: Claude Code can't
sign in inside the sandbox where they were written.

## Capturing real payloads

The owner's R1 manual check (`spikes/r1-permission-hold/FINDINGS.md`) saves
the payloads a real Claude Code sends. To swap one in, copy it here under the
case's file name, scrub private paths and prompts, set the case's `source` to
`captured` and its `from` to the Claude Code version, and update `want` if the
payload differs. Then run `go test ./internal/agent/claude/`.
