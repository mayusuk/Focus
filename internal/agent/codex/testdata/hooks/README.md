# Recorded Codex hook payloads

`TestParseHookContract` runs every payload here through `ParseHook`. Each case
in [`manifest.json`](manifest.json) names its file, says whether the payload
was **captured** from a live Codex or **hand-built**, says where it came from,
and gives what `ParseHook` must return, or that it must fail. The test fails
when a payload has no case, so every file says what it is (plan.md, R8).

All of today's payloads are **hand-built** from Codex's generated hook input
schemas (`codex-rs/hooks/schema/generated/*.command.input.schema.json` in
github.com/openai/codex at `rust-v0.179.0`, read on 2026-12-21), with every
required field, and the error texts from the same release's
`codex-rs/protocol/src/error.rs` and `codex-rs/login/src/auth/manager.rs`. The
PermissionRequest one starts from the R1 spike's
(`spikes/r1-permission-hold/testdata/`). None was captured: the Codex
installed where they were written does not start, and Codex can't sign in
inside the sandbox.

## Capturing real payloads

The owner's R1 manual check (`spikes/r1-permission-hold/FINDINGS.md`) saves
the payloads a real Codex sends. To swap one in, copy it here under the case's
file name, scrub private paths and prompts, set the case's `source` to
`captured` and its `from` to the Codex version, and update `want` if the
payload differs. Then run `go test ./internal/agent/codex/`.
