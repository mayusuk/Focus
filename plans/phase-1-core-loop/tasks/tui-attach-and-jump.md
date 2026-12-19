# Attach in place and detach back to Focus, and the jump key to the next blocked or failed session

Part of plan `phase-1-core-loop`. Source: `specs/001-focus-v1/spec.md`, J3.1, J3.4, J4, US3.3 to US3.5, FR-015 (counts while attached), FR-018, FR-019, FR-038, SC-003; `specs/001-focus-v1/plan.md`, Key decisions K5 and K7, What changed from the first plan ("Status line"; "Platform": attach runs in the same window), Configuration (keymap `a = attach`, `b = jump-next-blocked`).

## What to build

- **Attach (`a`, FR-018):** first mark every held permission request of the session `released` (K7), so the agent's own dialog shows on attach. Then suspend Bubble Tea (`tea.ExecProcess`) and run `SessionHost.Attach` in the same terminal window, never a new tab or window. tmux's status bar shows the counts while attached (FR-015). When the client detaches (Ctrl-C twice quickly, or the detach key), Focus resumes on the same view, with the cursor on the same session and its state reloaded.
- An attach to a session whose pane has died, or that has no tmux target, is refused with the reason.
- After the first Ctrl-C, tmux's status bar shows "Ctrl-C again to return to Focus" (from `tmux-host`). This task checks it shows while attached from the TUI.
- **Jump (`b`, FR-038, SC-003):** from any view, move to the next Blocked or Failed session, in any project, and open its peek panel. The order is longest-waiting first. Pressing `b` again cycles to the next one. With none, the message area says "Nothing is blocked". From the Diff view, `b` leaves the diff. It does nothing while attached, since keys go to the agent there.

## Acceptance criteria

- [ ] teatest: `b` from the Projects view lands on the longest-waiting Blocked session in another project with the peek panel open; `b` again moves to the next; with none, it shows the message.
- [ ] Attach releases held requests before it calls `Attach`, tested with a fake host and store.
- [ ] Integration (with `-tags integration`): the `focus` binary runs on a pty with `FOCUS_HOME` set to a temp dir and one session running `test/fakeagent`. `a` attaches and shows the agent's output; one Ctrl-C reaches the agent; two quick Ctrl-C return to Focus's Project view; the session is still running (US3.4, US3.5); Ctrl-] also returns.
- [ ] Integration: a held permission request is released on attach, and the fake agent's own dialog is on screen.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
