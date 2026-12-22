# Resume a Stopped or Failed session in its own worktree with its earlier conversation, also after the Mac restarts

Part of plan `phase-3-projects-and-lifecycle`. Source: `specs/001-focus-v1/spec.md`, US13.1, FR-046, Session state rules ("Resuming a Stopped or Failed session … starts the rules again"), Edge cases ("An agent process crashes", "The machine sleeps or restarts"); `specs/001-focus-v1/plan.md`, Session state engine ("A resume also clears the stop and exit facts"), Interfaces (`ResumeCommand`). Plan decisions 1, 2 and 3.

## What it builds on

- `ResumeCommand` in `internal/agent/claude` and `internal/agent/codex`, both tested.
- `rules.KindResume`: `FactsFrom` starts the facts again on it, and `exitRecorded`, `stillHeld` and `failedCheck` in `internal/core` already read it. Nothing records one yet.
- `core.Poller.reconcile`: at start-up, a pane lost in a restart becomes a clean exit, so its session shows Stopped.
- `core.Dispatcher`: `checkAgent`, `agentEnv`, `failed` and `prompted`.
- The tmux host keeps a dead pane for its exit status (`remain-on-exit`), so the session's name is still taken when a Failed session resumes.

## What to build

- **`Dispatcher.Resume(ctx, id, ResumeOptions)`**, returning the session as stored. `ResumeOptions` has the optional `Prompt`, and `StartOver` for the second case below.
  - **Refuses,** each with an error that says what to do: a session that isn't Stopped or Failed, is archived, or is one Focus can't reach; one whose worktree folder is gone; an agent that is missing, too old or logged out (as a dispatch does). A refusal changes nothing.
  - **Clears the old pane** with `Host.Stop` before anything is recorded, so a late event of the old agent never counts for the new one. That covers a pane that is dead, gone, or still alive after a stop that failed.
  - **Clears the stopped flag and records a `KindResume` event,** then starts the agent on the host under the same Focus session ID, in the same worktree, with `agentEnv`, and stores the target. The check of the state and the change are one store transaction, so of two resumes at once only one starts an agent.
  - **With a prompt,** it takes a new prompt mark and records the prompt as `prompted` does, so the session shows Working at once and its finish signal must come again.
  - **Without one,** the session shows Blocked: unclear, with a hint of its own in place of `HintUnknown` and the no-hooks hint: "Resumed with its earlier conversation: tell it what to do next" (decision 2).
  - **A start that fails** records the session as Failed with the error, as a dispatch's does.
- **The prompt on the command line.** Add an optional driver interface beside `AgentDriver`, as Phase 2 did for its extras, that builds the resume command with a prompt: Claude Code as `--resume <id> [--model m] -- <prompt>`, Codex as `resume [--model m] -- <id> <prompt>`. plan.md's `AgentDriver` stays as written. Check both against the CLIs' own help or source, and note in the package comment what was checked. If one takes no prompt there, its driver doesn't implement the interface; `Resume` then starts it without one and returns an error that says the text was not sent.
- **No conversation to go back to** (decision 3): the session has no agent session ID, or none of its events came from the agent (`store.SourceAgent`), looking at all its events rather than those since its mark. `Resume` refuses with `ErrNoConversation`. With `StartOver` set, it launches the agent with `LaunchCommand` and the session's first prompt, read from its first prompt event, followed by the resume's own prompt if there is one. An agent that takes a session ID gets a new one, since the old may be in use.
- **`test/fakeagent`** accepts a prompt with a resume, in both modes, and uses it for its first `prompt` step.
- **`cmd/focus`:** `tuiSteer` gains `Resume`, for `tui-resume`.
- **`ErrResumeLater`** ("resume comes in a later version") now says to resume the session first; rename it to match, and update the comments that say resume is Phase 3.

## Acceptance criteria

- [ ] Unit tests with a fake host and the real store: a Stopped session and a Failed one each resume, with the driver's command, the same worktree and the same Focus ID; the stopped flag and the old exit no longer count.
- [ ] With a prompt: a new mark, Working at once, and a pull request opened before the resume no longer makes the session Ready for review. Without one: Blocked: unclear with the resume hint, until the agent's first event.
- [ ] Every refusal above has a test that also checks nothing was written and nothing was started.
- [ ] Two resumes at once, on separate store connections, start one agent.
- [ ] No agent session ID, and an ID with no event from the agent, each give `ErrNoConversation`. `StartOver` launches with the first prompt, and Claude Code gets a new session ID.
- [ ] A permission request still held when the agent died is released and doesn't show on the resumed session.
- [ ] Driver contract tests cover the resume command with a prompt that starts with `-`, one with several lines, and with and without a model.
- [ ] Integration tests (`-tags integration`) on real tmux, for the fake Claude Code and the fake Codex: crash, then resume, then a question shows Blocked: question; stop, then resume with a prompt, then Working; kill the tmux server, as a restart does, run the start-up check, see Stopped, and resume.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
