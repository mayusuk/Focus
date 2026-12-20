# Focus

Focus is a keyboard-driven terminal app for macOS that keeps a developer's coding-agent work in one place: each project's backlog, every Claude Code and Codex session with its live state, and what each session changed. The goal is a full day of agent work without hunting for a terminal tab or opening a browser.

The project follows spec-driven development: the product spec says what version 1 must do, the technical plan says how it will be built, and a task list comes next.

## Contents

| Path | What it is | Status |
| --- | --- | --- |
| [specs/001-focus-v1/brainstorm.md](specs/001-focus-v1/brainstorm.md) | Pain points, use cases, MVP scope and the early design debates | Source material |
| [specs/001-focus-v1/market-research.md](specs/001-focus-v1/market-research.md) | The closest existing tools, and what Focus plugs in or borrows | Source material, Nov 2026 |
| [specs/001-focus-v1/spec.md](specs/001-focus-v1/spec.md) | Product spec: problem, actors, journeys, user stories, requirements, state rules, success criteria | Ready |
| [specs/001-focus-v1/plan.md](specs/001-focus-v1/plan.md) | Technical plan: architecture, state engine, finish signals, interfaces, config, phases, risks | Ready |
| [prototype/index.html](prototype/index.html) | Interactive interaction prototype of version 1 | For agreeing the interaction |
| [spikes/](spikes/README.md) | Phase 0 throwaway spikes for risks R1 to R5, and their conventions | Built; owner's manual checks pending |
| [spikes/FINDINGS.md](spikes/FINDINGS.md) | Summary of the five spikes: results, proposed plan changes, Phase 1 inputs, open items | For the owner to decide |
| `specs/001-focus-v1/tasks.md` | Task breakdown, starting with the Phase 0 spikes | Next |

## The interaction prototype

Open `prototype/index.html` in a browser, click the terminal and use only the keyboard. Scripted agents block, fail and finish on their own, and a side rail counts your keystrokes and how long agents waited on you. Three interaction choices can be switched and compared across saved runs:

- whether the peek panel opens on Enter or stays beside the list,
- whether Focus stays on a session or jumps to the next one after you answer,
- whether replying to a question needs `r` first or starts as you type.

## In short

- **One Go binary.** The `focus` TUI is what you drive; `focus hook` is what Claude Code, Codex and tmux call.
- **Sessions outlive Focus.** Each agent runs in a hidden tmux server, in its own git worktree, with no daemon.
- **One door for state.** Both agents' hooks feed a single rule function that mirrors the spec's session state rules.
- **Read-only tracker.** GitHub Issues now, Jira later, behind a connector interface; the workflow, not Focus, updates tickets.

## Running the checks

Before you push, run the checks CI runs:

```sh
brew install tmux           # once: the integration tests drive real tmux
scripts/check.sh            # gofmt, vet, build, and all tests with -race
scripts/check.sh --stress 5 # also reruns your changed packages' tests 5 times, as CI does on a PR
scripts/check.sh --unit     # everything but the integration tests, for sandboxed agent runs
```

The integration tests drive real tmux on pseudo-terminals and are built only with `-tags integration`. Plain `go test ./...` skips them and says so. With the tag, which the script and CI use, a missing tmux or pseudo-terminal fails the test instead of skipping it.

Use `--unit` in an agent-loop run. Its Claude Code sandbox denies pseudo-terminals and Unix sockets, so tmux can't run there even when it's installed. CI runs the integration tests on every pull request.

When tests fail in CI, `scripts/check.sh` also reports their output as error annotations on the `test` job. The sandbox can't reach the hosts that store job logs, but it can read the annotations through the API: `gh api repos/mayusuk/Focus/check-runs/<job id>/annotations`, where `gh run view <run id> --json jobs` gives the job ID.

The specs were exported from their working copies in Claude Docs on 2026-11-15.
