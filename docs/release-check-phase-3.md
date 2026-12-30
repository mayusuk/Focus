# Phase 3 release check

A manual run of Focus with real Claude Code, real Codex, two throwaway repos and GitHub, for the owner, on their Mac. It covers what Phase 3 added to [the spec](../specs/001-focus-v1/spec.md#user-journeys): resuming and cleaning up sessions (US13, US4.5), one ticket across repositories (US10) and moving between projects (US6). The end-to-end suite in [`test/e2e/`](../test/e2e) proves the same in CI with a fake agent, a stubbed `gh` and local remotes; this run is where the agents' own conversations, a real restart and GitHub's merges meet. The release checks of [Phase 1](release-check-phase-1.md) and [Phase 2](release-check-phase-2.md) stay the checks for everything else.

It also settles what [the Phase 3 plan](../plans/phase-3-projects-and-lifecycle/plan.md#before-this-phase-starts) asks to try by hand: that both agents take a prompt when they resume.

Step 2 restarts the Mac, so save your other work first. Any one terminal will do.

## What you need

- A Mac you can restart.
- Go (the version in `go.mod`), tmux and the GitHub CLI logged in (`brew install tmux gh`, `gh auth login`).
- Claude Code, logged in (`claude auth status`).
- Codex 0.164 or later, logged in (`codex --version`, `codex login status`).
- A GitHub account where you can make two throwaway repositories.

## Record

Fill this in as you go.

| What | Version or value |
| --- | --- |
| Focus commit (`git rev-parse --short HEAD`) | |
| macOS (`sw_vers -productVersion`) | |
| Terminal, and its version | |
| tmux (`tmux -V`) | |
| Claude Code (`claude --version`) | |
| Codex (`codex --version`) | |
| gh (`gh --version`) | |
| git (`git --version`) | |
| The two repos (URLs) | |

**What differed** from these steps, or surprised you (steps, messages, timings, anything to file):

-

## Success criteria

Tick each when the steps named beside it went as written.

- [ ] **US13.1, Claude Code**: resumed after a crash, a stop and a restart, it remembered the conversation, and a prompt given at resume arrived (steps 1 and 2).
- [ ] **US13.1, Codex**: the same (steps 1 and 2).
- [ ] **US10**: one ticket ran in two repos under one row, GitHub shows both pull requests on the ticket, and merging the first left it open (step 3).
- [ ] **The right ticket closes (#132)**: a ticket dispatched into the other repo alone was closed by that pull request's merge (step 4).
- [ ] **US4.5, FR-049**: after squash merges whose branches GitHub deleted, clean up asked nothing about unpushed commits (steps 3.7 and 4.4).
- [ ] **US13.3**: a session with an uncommitted file was not removed, and the file is still there (step 5.1).
- [ ] **US13.4**: Focus asked before it deleted a branch with an unpushed commit, and n kept the branch (step 5.2).
- [ ] **US13.2, US13.6**: an archived session went to the Archived tab and its ticket to the backlog, and both came back (step 5.4).
- [ ] **US6, J0.5**: a project added while Focus ran got its backlog without a restart (step 6).
- [ ] **SC-006**: the repos' own checkouts kept their branch, `git status` and files (step 7).

## 0. Prepare

1. Make two throwaway repositories on GitHub, each with a README: `<you>/focus-api` and `<you>/focus-web`. In **both**, under Settings › General › Pull Requests, allow squash merging and turn on "Automatically delete head branches".
2. Open these issues, and note their numbers.

   In `focus-api`:
   - **A**: "Add a CONTRIBUTING file". Body: "The code word for this ticket is heron. Ask me which tone to write in before you do anything else, then stop and wait for my answer."
   - **B**: "Add a CODE_OF_CONDUCT file". Body: "The code word for this ticket is walnut. Ask me which tone to write in before you do anything else, then stop and wait for my answer."
   - **C**: "Say in the README which repo works with which". Body: "In each repo, add one line to the README that names the other repo."
   - **D**: "Add a line about colours to the web README". Body: "Add one line about colours to the README of the repo you are in."

   In `focus-web`:
   - **E**: "Add a .editorconfig". Body: "Ask me which indent size to use before you do anything else, then stop and wait for my answer."
   - **F**: "Add a LICENSE file". Body: "Ask me which license to use before you do anything else, then stop and wait for my answer."
3. Clone both, for example to `~/code/focus-api` and `~/code/focus-web`. Leave work of your own in each, so step 7 has something to compare:

   ```sh
   mkdir -p ~/code && cd ~/code
   git clone git@github.com:<you>/focus-api.git
   git clone git@github.com:<you>/focus-web.git
   for r in focus-api focus-web; do
     cd ~/code/$r
     git switch -c my-own-work
     echo "my own edit" >> README.md
     echo "scratch" > notes.txt
     { git branch --show-current; git status --porcelain; ls -A; } > ~/$r-before.txt
   done
   ```

4. Build Focus from a fresh clone, with its state apart from any other Focus. `go install` puts `focus` in `$(go env GOPATH)/bin`; put that on your `PATH`.

   ```sh
   git clone https://github.com/mayusuk/Focus.git ~/focus-release-check-src
   cd ~/focus-release-check-src
   go install ./cmd/focus
   export FOCUS_HOME=~/focus-release-check
   mkdir -p "$FOCUS_HOME"
   focus --version
   ```

   Every later step runs in a shell with this `FOCUS_HOME`, also after the restart: run the `export` again there.
5. Write `$FOCUS_HOME/config.toml`, with one project for now:

   ```toml
   [[project]]
   name    = "sample"
   tracker = { kind = "github" }
   repos   = [{ path = "~/code/focus-api" }, { path = "~/code/focus-web" }]
   ```

6. Run `focus hooks install`, and answer `y` for both agents. If Codex hasn't trusted Focus's hooks before, open `codex`, run `/hooks`, trust them and leave Codex. Then `focus doctor` finds nothing missing that this check needs; its rows about notifications don't matter here.

## 1. Resume after a crash and a stop (US13.1)

Run `focus`, open `sample`, and on Backlog (`3`) dispatch **A to Claude Code** (`d`, Enter) and **B to Codex** (`d`, `l`, Enter). On Running (`1`), wait until both are **Blocked: question**. Go through the list with A, then with B, and tick a cell when it went as written.

| # | Step | Claude Code (A) | Codex (B) |
| --- | --- | --- | --- |
| 1 | Kill the agent from another tab, as below. Within 10 seconds the row shows **Failed**, with how it exited | [ ] | [ ] |
| 2 | `u`, then "Which code word does the ticket give? Answer, then stop and wait." and Enter: "Resumed #\<n\> with your prompt", and Working at once | [ ] | [ ] |
| 3 | It answers with the ticket's code word (heron for A, walnut for B), without reading the ticket again. `a` attaches: the earlier conversation is there, with your prompt after it. Ctrl-] comes back | [ ] | [ ] |
| 4 | `r`, "Remember the number 41 for me, then stop and wait.", and wait for the answer. Then `s` and `y`: **Stopped** | [ ] | [ ] |
| 5 | `u` and Enter alone: "Resumed #\<n\>", and **Blocked: unclear**, with "Resumed with its earlier conversation: tell it what to do next" | [ ] | [ ] |
| 6 | `r`, "Which number did I ask you to remember? Answer, then stop and wait.": it says 41 | [ ] | [ ] |

To kill the agent, find the process that runs in the ticket's worktree:

```sh
ps -ax -o pid,command | grep -E '[c]laude|[c]odex'
lsof -a -d cwd -p <pid>       # A's and B's end in focus-api/pr-<n>
kill -9 <pid>
```

Codex installed with npm runs as a `node` process that starts another; kill the `node` one if the row doesn't change.

## 2. Resume after a restart of the Mac (US2.9, US13.1)

1. Leave A and B waiting for you, quit Focus with `:quit` and Enter, and **restart the Mac**.
2. Open the terminal, run `export FOCUS_HOME=~/focus-release-check`, then `focus`, and open `sample`. A and B both show **Stopped**.
3. On each, press `u`, type "Which code word and which number? Answer, then stop and wait." and press Enter. Each answers with its own code word and 41.

   | | Claude Code (A) | Codex (B) |
   | --- | --- | --- |
   | Stopped after the restart | [ ] | [ ] |
   | Remembered both | [ ] | [ ] |

4. Remove both with `X`: answer `y`. Neither wrote anything, so there is no second question, and A and B are back in the backlog.

## 3. One ticket across two repos (US10)

1. Select C and press `d`, then `j` twice to reach the repos. `l` moves to `focus-web`, and Space chooses it: both show `[x]`, and the footer says one session starts in each, and that their pull requests won't close the ticket. Press Enter.
2. One row shows C, with `focus-api` and `focus-web` and their own states on its second line. Enter opens it to its two sessions, and `h` closes it.
3. Let both finish. Answer their questions and permissions with `b`, `r` and `y` as they come. If one stops before its pull request, reply "Push the branch and open the draft PR now." The row shows **Ready for review** only once both have one.
4. On GitHub, open issue C: its timeline mentions **both pull requests**. Neither pull request lists C under "Development", as one that would close it does. Both bodies say `Part of <you>/focus-api#<C>` (`Part of #<C>` will do in `focus-api`).
5. Mark the `focus-api` pull request ready and **squash and merge** it. GitHub deletes its branch. **C is still open.** Within about 30 seconds the status line says that session is Done and that `c` on its row cleans it up, or only that `c` cleans up while the session is selected.
6. Squash and merge the other one. The row shows **Done**, and C is still open. A line under the closed row says that C is still open and no pull request closes it. The row is below the line `✓ Done (n)`, which Enter opens; closed, that line says `1 ticket still open`.
7. Open the row, and press `c` on each session. Each asks once, and says nothing about commits that are on no remote. Answer `y`: "Cleaned up #\<C\> in …", and the session stays in the list as Done. Check that the worktrees and local branches are gone:

   ```sh
   ls "$FOCUS_HOME"/worktrees/sample/*
   git -C ~/code/focus-api branch --list 'pr-#*'
   git -C ~/code/focus-web branch --list 'pr-#*'
   ```

8. Close C on GitHub. Within a minute the row says `closed`.

## 4. One ticket, in the other repo only (#132)

1. Select D, an issue of `focus-api`, and press `d`. Press `j` twice, then `l` and Space to choose `focus-web`, then `h` and Space to drop `focus-api`. The footer names `focus-web` alone. Press Enter.
2. Let it open its pull request, in `focus-web`. Its body says `Fixes <you>/focus-api#<D>`.
3. Squash and merge it. **D in `focus-api` closes**, and no issue of `focus-web` does.
4. When Focus says it is Done, select it, below the line `✓ Done (n)`, which has opened, press `c` and answer `y`. Again there is one question.

## 5. Remove and archive (US13.2 to US13.6)

1. **An uncommitted file.** Dispatch E to either agent and wait for its question. From another tab, `echo draft > "$FOCUS_HOME"/worktrees/sample/focus-web/pr-<E>/draft.txt`. Press `X` on E. It asks nothing, and says "Kept #\<E\>: A archives it. It has 1 uncommitted file, so nothing was removed". The file is still there, and the agent still runs. Delete `draft.txt`.
2. **An unpushed commit.** Dispatch F, and when it asks, commit in its worktree without pushing:

   ```sh
   cd "$FOCUS_HOME"/worktrees/sample/focus-web/pr-<F>
   git commit --allow-empty -m "not pushed"
   ```

   Press `X` on F and answer `y`. A second question says that `pr-#<F>` has 1 commit that is on no remote. Answer `n`: the session and its worktree go, F is back in the backlog, and `git -C ~/code/focus-web log -1 --format=%s 'pr-#<F>'` still prints "not pushed".
3. Dispatch F again. Its branch is `pr-#<F>-2`, since the first name is taken. Commit in `pr-<F>-2` as above, press `X`, and answer `y` to both questions: this time the branch goes too.
4. **Archive.** Press `A` on E and answer `y`. E is in the backlog again, and the tabs say `Archived (1)`. `4` shows the Archived tab, with E's state and what it last said. `A` there brings it back; `1` shows it **Stopped** on the Running tab, and E has left the backlog.
5. Remove E with `X`.

## 6. A project added while Focus runs (US6, J0.5)

1. On the Projects view, press `e`, add this block, save and quit the editor:

   ```toml
   [[project]]
   name    = "web-only"
   tracker = { kind = "github" }
   repos   = [{ path = "~/code/focus-web" }]
   ```

2. `web-only` appears, and within a few seconds its count goes from "Backlog loading" to the number of open issues in `focus-web`. Focus was not restarted.
3. Open `web-only` and dispatch E there. Go to `sample`. When E asks its question, the status line's blocked count goes up, and `b` goes to E in `web-only`. Remove it with `X`.

## 7. The developer's checkouts (SC-006)

```sh
for r in focus-api focus-web; do
  cd ~/code/$r
  { git branch --show-current; git status --porcelain; ls -A; } > ~/$r-after.txt
  diff ~/$r-before.txt ~/$r-after.txt && echo "$r unchanged"
done
```

Expected: both `unchanged`.

## 8. Clean up

1. In Focus, remove (`X`) or stop (`s`, `y`) any session left, then quit with `q` on the Projects view.
2. `focus hooks remove` takes Focus's hooks out of `~/.claude/settings.json` and `~/.codex/hooks.json`, if you don't want them there.
3. Delete `$FOCUS_HOME`, `~/focus-release-check-src`, `~/code/focus-api`, `~/code/focus-web`, the four `~/focus-*-before.txt` and `~/focus-*-after.txt` files, and the two repositories on GitHub.
4. Tick the success criteria above, and file what differed.
