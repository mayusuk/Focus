# Bootstrap the Go module, a stub focus binary and the spikes folder

Part of plan `phase-0-spikes`. Source: `specs/001-focus-v1/plan.md`, Technical context, Source layout and Delivery phases.

## Why

CI (`.github/workflows/ci.yml`, job `test`) skips everything until `go.mod` exists. Every later task, spikes included, should be built, vetted and tested by CI, so the module comes first.

## What to build

- `go.mod` at the repository root with module path `github.com/mayusuk/focus` and the current stable Go version. No third-party dependencies yet unless the stub needs one.
- `cmd/focus/main.go`: a stub `focus` binary. `focus --version` (and `focus version`) prints `focus <version>`, where the version defaults to `dev` and can be set with `-ldflags "-X main.version=..."`. Any other invocation prints a one-line message saying Focus is not built yet and exits non-zero. Keep it minimal; Phase 1 replaces it.
- A test for the version output (for example, by factoring the output into a function that takes an `io.Writer` and the args).
- `spikes/README.md` describing the convention the Phase 0 spikes follow:
  - one folder per risk, `spikes/<risk>-<name>/` (for example `spikes/r2-ctrl-c-detach/`), each a `package main` program with any helper scripts;
  - each has a `FINDINGS.md` with sections: Question, Setup and versions, What was tried, Result, Manual check (steps for the owner, with a checkbox), Recommendation for Phase 1;
  - spike code is throwaway: nothing under `cmd/` or `internal/` imports it;
  - tests that need a tool CI lacks (Claude Code, Codex, a `gh` login, terminal-notifier, a GUI terminal) must call `t.Skip` with the reason when the tool or an opt-in env var (such as `FOCUS_SPIKE_LIVE=1`) is missing.
- `.gitignore` for build output (such as `/focus`, `/dist/`).
- Update the README's Contents table only if needed to mention `spikes/`; don't change the specs.

## Acceptance criteria

- [ ] `go build ./...`, `go vet ./...`, `gofmt -l .` (empty) and `go test -race -count=1 ./...` all pass locally and in the CI job `test`.
- [ ] `go run ./cmd/focus --version` prints `focus dev`; with `-ldflags "-X main.version=1.2.3"` it prints `focus 1.2.3`.
- [ ] `go run ./cmd/focus` with no recognised arguments exits non-zero with a one-line message.
- [ ] A unit test covers the version output and the unrecognised-argument case.
- [ ] `spikes/README.md` exists and states the folder, FINDINGS and skip conventions above.
