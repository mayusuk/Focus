# Phase 1 release check

A manual run of Focus with real Claude Code, a sample repo and a real GitHub Projects board, for the owner, on their Mac. It walks J0 to J5 of [the spec](../specs/001-focus-v1/spec.md#user-journeys) for Phase 1's stories (US1 to US4 and US12) and ticks Phase 1's success criteria: SC-001 to SC-004, SC-006 and SC-007 ([plan.md, Delivery phases](../specs/001-focus-v1/plan.md#delivery-phases)). The end-to-end suite in [`test/e2e/`](../test/e2e) proves the same criteria in CI with a fake agent and a stubbed `gh`; this run is where real Claude Code, GitHub and terminals meet.

The same run also settles three of the Phase 0 manual checks still open in [spikes/FINDINGS.md](../spikes/FINDINGS.md#manual-checks-not-yet-run). Tick them there too:

- **R1 for Claude Code** (step 4.4): a permission request held for more than 10 minutes, answered late from the panel, and one released on attach so Claude Code's own dialog appears.
- **R2** (step 5, in both terminals): one Ctrl-C reaches the agent after half a second, two quick ones return to Focus without interrupting it, and Ctrl-] returns too.
- **R5** (step 2.3): the backlog lists the board's issues in the board's manual order.

Allow about an hour. Do it in iTerm2 first, then repeat step 5 in Terminal.app.

## What you need

- A Mac with iTerm2 and Terminal.app.
- Go (the version in `go.mod`), tmux (`brew install tmux`), the GitHub CLI logged in (`gh auth login`), and Claude Code logged in (`claude auth status`).
- A GitHub account where you can make a throwaway repository and a Projects board.

## Record

Fill this in as you go.

| What | Version or value |
| --- | --- |
| Focus commit (`git rev-parse --short HEAD`) | |
| macOS (`sw_vers -productVersion`) | |
| iTerm2 (iTerm2 › About iTerm2) | |
| Terminal.app (Terminal › About Terminal) | |
| tmux (`tmux -V`) | |
| Claude Code (`claude --version`) | |
| gh (`gh --version`) | |
| Go (`go version`) | |
| Sample repo and board (URLs) | |

**What differed** from these steps, or surprised you (steps, messages, timings, anything to file):

-

## Success criteria

Tick each when the steps named beside it went as written.

- [ ] **SC-001**: a ticket was dispatched, its agent unblocked, and its diff read without opening a browser or another terminal tab (steps 3, 4 and 6).
- [ ] **SC-002**: a session that started waiting showed as Blocked, and one that crashed showed as Failed, within 10 seconds (steps 4.1 and 7.1).
- [ ] **SC-003**: from another view, one `b` reached the longest-waiting Blocked session in another project, with its question open (step 4.2).
- [ ] **SC-004**: every step was done with the keyboard alone; the mouse was never needed (all steps).
- [ ] **SC-006**: the sample repo's own checkout kept its branch, its `git status` and its files (step 8).
- [ ] **SC-007**: quitting Focus left its sessions running, and reopening it showed their current state (step 7.2).

## 0. Prepare

1. Make a throwaway repository on GitHub, for example `<you>/focus-sample`, with a README and a failing check. Add `.github/workflows/lint.yml`:

   ```yaml
   name: lint
   on: [pull_request]
   jobs:
     lint:
       runs-on: ubuntu-latest
       steps:
         - run: echo "lint found a problem" && exit 1
   ```

2. Open four issues in it:
   - **A**: "Add a CONTRIBUTING file". Body: "Before you start, run `ls -la` and `git log --oneline -5` in the repo. Ask me which tone to write in before writing anything."
   - **B**: "Add a CODE_OF_CONDUCT file". Body: "Ask me which code of conduct to use before writing anything."
   - **C**: "Add a .editorconfig". Body: "Ask me which indent size to use before writing anything."
   - **D**: "Tidy the README". Body: "Any small tidy-up."
3. Make a Projects board (Projects › New project › Table), add A, B, C and D, and drag them by hand into the order **C, A, D, B**. Note the board's owner and number from its URL (`.../projects/<number>`).
4. Make a second throwaway repository, `<you>/focus-sample-2`, with a README and one issue, **E**: "Add a LICENSE file". Body: "Ask me which license to use before writing anything."
5. Clone both repositories somewhere of your own, for example `~/code/focus-sample` and `~/code/focus-sample-2`. In `~/code/focus-sample`, make a branch and leave work in it, so step 8 has something to compare:

   ```sh
   cd ~/code/focus-sample
   git switch -c my-own-work
   echo "my own edit" >> README.md
   echo "scratch" > notes.txt
   git status --porcelain > ~/focus-sample-before.txt
   git branch --show-current >> ~/focus-sample-before.txt
   ls -A >> ~/focus-sample-before.txt
   ```

6. Clone and build Focus from a fresh clone. `go install` puts `focus` in `$(go env GOPATH)/bin`; put that on your `PATH`. Keep the release check's state apart from any other Focus with `FOCUS_HOME`:

   ```sh
   git clone https://github.com/mayusuk/Focus.git ~/focus-release-check-src
   cd ~/focus-release-check-src
   go install ./cmd/focus
   export FOCUS_HOME=~/focus-release-check
   focus --version
   ```

   Every later step runs in a shell with this `FOCUS_HOME`.

## 1. Set up Focus (J0, US12)

1. Run `focus doctor`. It lists git, tmux, the GitHub CLI, Claude Code, Codex, terminal-notifier, the main terminal and Automation; the last three are for Phase 2's notifications, and a warning or a skipped check there doesn't matter here. Expected: Claude Code's hooks are missing, with the fix `focus hooks install`, and so are Codex's if you have Codex (if you don't, Codex is a warning); everything else is in place. Note anything else it flags.
2. Run `focus hooks install`. It shows the change to `~/.claude/settings.json` and asks first. Answer `y`. If you have Codex, it then asks the same for `~/.codex/hooks.json`; this check doesn't need it. Check that any hooks you had before are still in the file, beside Focus's, and that its `PermissionRequest` hook has `"timeout": 3600` (R1).
3. Run `focus doctor` again: Claude Code's rows are all `ok`. What is left to look at is the config, which has no projects yet, Codex if you don't use it or declined its hooks, and any of the three notification rows.
4. Run `focus`. With no projects, the Projects view says how to add one. Press `e`: `config.toml` opens in your editor. Add the two projects and save and quit:

   ```toml
   [[project]]
   name    = "sample"
   tracker = { kind = "github", board = "<owner>/<number>" }
   repos   = [{ path = "~/code/focus-sample" }]

   [[project]]
   name    = "sample-2"
   tracker = { kind = "github" }
   repos   = [{ path = "~/code/focus-sample-2" }]
   ```

   Both projects appear, with their counts. If `focus doctor` (or `D` in the Projects view) says the gh login lacks `read:project`, run `gh auth refresh -s read:project` and press `D` again.

## 2. Start the day (J1, US1)

1. The Projects view lists both projects with their working, blocked, ready for review and backlog counts. Move with `j` and `k`, `G` and `g g`; `/` searches.
2. Select `sample` and press Enter. The Project view opens on Backlog, since nothing is in Running, and shows its tickets. Press `1`: Running says there are no sessions yet. `3` goes back.
3. **R5:** the backlog lists C, A, D, B: the board's manual order. Drag D to the top of the board, wait a minute or press `R` in Focus, and check that the backlog follows.
4. Press `f`, type a label one of the issues has (add one on GitHub first if none has), and press Enter: the backlog narrows and its heading says how many of how many. Esc clears the filter.
5. Select A and press Enter: its details fill the view, with its description as rendered Markdown and a last line that says comments aren't shown. `]` and `[` go to the other tickets, and stop at the ends with a message. Esc goes back to the row of the last one shown.

## 3. Dispatch (J2, US1)

1. Select issue A and press `d`. The picker shows the agent (Claude Code, ready, with its version), the model and the repo. Press Enter.
2. The status line says Focus started Claude Code on the ticket in a new worktree, on branch `pr-#<A>`. A leaves the backlog, where you stay. Press `1`: its session is on Running, under Working, with its ticket and branch. Press `t`: A's details show as they did on Backlog, and Esc goes back to the session's row.
3. Without leaving Focus, check that the worktree exists: it is under `$FOCUS_HOME/worktrees/sample/focus-sample/`. (Read it later from another tab if you like; for SC-001 the point is that you don't need to.)

## 4. Unblock (J3, US2, US3)

1. **SC-002:** Claude Code asks to run `ls -la` (issue A's body). Within 10 seconds of the dialog appearing in the agent's pane, A's row shows **Blocked: permission**, with "Wants to use Bash". To time it, attach first (`a`), watch for the dialog, and detach with Ctrl-] at once: the row must already say Blocked, or say it within 10 seconds of the dialog.
2. **SC-003:** dispatch E in `sample-2` too (Esc to the Projects view, open `sample-2`, `3`, `d`, Enter), and wait for it to ask which license to use: **Blocked: question**. Then open `sample` again and move the cursor to D on Backlog (`3`). Press `b` once. Focus goes to the session that has waited longest, A, with its request open in the peek panel. Press `b` again from there: it goes on to E, in `sample-2`, with its question open.
3. **Approve and deny:** on A, Enter opens the peek panel: it shows the exact command. Press `y`: "Approved Bash for #<A>", and Claude Code runs `ls -la`. When it asks to run `git log`, press `n`, type a note such as "Skip the log, it isn't needed.", and press Enter: Claude Code reads the note and goes on. Both times the session goes back to Working.
4. **R1 for Claude Code:** let the next permission request wait, untouched, for more than 10 minutes. Then answer it with `y` from the panel: Claude Code goes on. For the release, wait for another request (ask for one with a reply such as "Run `pwd` before writing the file."), then press `a` to attach: the request is released, and Claude Code's own permission dialog is on screen. Answer it there, then detach with Ctrl-]. Copy the `PermissionRequest` payload Focus logged (`$FOCUS_HOME/focus.log`, the `event=PermissionRequest` lines) into the R1 findings if they need a captured one.
5. **Reply:** when A asks which tone to use, it shows as Blocked: question. In the peek panel press `r`, type "Friendly and short.", and press Enter: "Sent the reply to #<A>", and the session goes back to Working.

## 5. Steer (J4, US3; R2)

Do this once in iTerm2 and once in Terminal.app.

1. Select a Working or Blocked session and press `a`. The agent's own screen fills the terminal, with Focus's counts in the status bar.
2. Type a message to Claude Code and send it: the agent answers in its own interface.
3. **R2:** press Ctrl-C once. The status bar says a second Ctrl-C returns to Focus, and half a second later Claude Code gets the first (it interrupts or shows its own hint). Get it working on something again, then press Ctrl-C twice quickly: that must not interrupt it. Focus comes back: "Back from #<n>. It keeps running." The session is still running; attach again to see that Claude Code did not quit.
4. Attach again and press Ctrl-]: Focus comes back the same way.
5. Note in **What differed** if Claude Code ever quit on two Ctrl-C presses, and how far apart they were.

## 6. Review (J5, US4)

1. Let A finish. Its default workflow commits, pushes `pr-#<A>` and opens a draft PR. If Claude Code stops without opening one, reply from the panel: "Push the branch and open the draft PR now." Once the PR exists, the row shows **Ready for review**, with the PR's status.
2. **SC-001:** press `D`. The Diff view shows the PR's diff: its files, with Enter opening a file's hunks, `]` and `[` moving between hunks. `w` switches to the worktree's own diff and back; `R` reloads.
3. Press Tab until the checks page shows. The `lint` check shows as failed (wait for the run on GitHub to finish, then `R`). Select it and press `S`: Focus sends the failure to the agent, returns to the Project view, and the session shows Working again.
4. J5.3, opening a file at a line in the editor, is US7, a Phase 4 story: Phase 1's Diff view has no key for it, so skip it.
5. Back on A, press `r` and ask for a change ("Add a line about tests."): the session goes back to Working, and then Ready for review once it pushes.
6. Press `m`: "Marked #<A> done", and A moves below the line `✓ Done (1)`, still selected. `h` closes the line and Enter opens it. (Cleanup, archive and remove are Phase 3; A stays in the list.)
7. On a Done or Stopped session, Ctrl-D asks before starting a second session for the ticket; answer `y` and Esc out of the picker: "Dispatch cancelled".

## 7. Failures and closing Focus (US2)

1. **SC-002, Failed:** dispatch C. When it is Working, kill its Claude Code from another tab: find its process with `ps -ax -o pid,command | grep '[c]laude'` (C's runs in its worktree, `$FOCUS_HOME/worktrees/sample/focus-sample/pr-<C>`; `lsof -p <pid> | grep cwd` tells them apart) and `kill -9 <pid>`. Within 10 seconds of the kill, C's row shows **Failed**, with how it exited. (Opening that tab is part of the test's set-up, not of SC-001.)
2. **SC-007:** dispatch B and D, and wait until both are Working or Blocked. Type `:quit` and press Enter. Focus exits. Run `focus status` now and again in a minute: it prints the counts from Focus's database, and they move as the agents keep working (B asks its question meanwhile, and the blocked count rises). Run `focus` again and open `sample`: B and D show their current states, B as Blocked: question with its question. Attach to one to see that its conversation went on.
3. Press `s` on each remaining session and answer `y`: "Stopped #<n>; its worktree and branch stay".

## 8. The developer's checkout (SC-006)

Compare the sample repo's own checkout with what it held before:

```sh
cd ~/code/focus-sample
git status --porcelain > ~/focus-sample-after.txt
git branch --show-current >> ~/focus-sample-after.txt
ls -A >> ~/focus-sample-after.txt
diff ~/focus-sample-before.txt ~/focus-sample-after.txt && echo "unchanged"
```

Expected: `unchanged`. The checkout is still on `my-own-work`, with the same uncommitted edit and `notes.txt`, and no new files. (Focus adds its worktrees under `.git/worktrees`, which `git status` and `ls -A` don't show.)

## 9. Clean up

1. In Focus, stop any session still running (`s`, `y`), then quit with `q` on the Projects view.
2. `focus hooks remove` takes Focus's hooks out of `~/.claude/settings.json`, and out of Codex's `hooks.json`, if you don't want them there.
3. Delete `$FOCUS_HOME`, the clones, and the throwaway repositories and board.
4. Tick the success criteria above, and the R1 (Claude Code), R2 (iTerm2, Terminal.app) and R5 boxes in [spikes/FINDINGS.md](../spikes/FINDINGS.md) and in each spike's own `FINDINGS.md`, with anything that differed.
