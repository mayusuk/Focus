# Phase 4 release check, and version 1's

A manual run of the released Focus with real Claude Code, real Codex, GitHub and the Mac's own terminals, for the owner. It covers what Phase 4 added to [the spec](../specs/001-focus-v1/spec.md#user-journeys): the editor (US7), sessions started elsewhere (US8), help and the keymap (US11), workflow starts (US14) and the Homebrew install. It ends with what version 1 as a whole still needs before `v1.0.0`.

Its heart is **SC-008 on a fresh Mac**: a first-time user who knows vim, with one project configured, dispatches and unblocks an agent using only the on-screen key hints. The end-to-end suite in [`test/e2e/`](../test/e2e) presses only hinted keys in CI, but it can't tell whether a person finds them. The release checks of [Phase 1](release-check-phase-1.md), [Phase 2](release-check-phase-2.md) and [Phase 3](release-check-phase-3.md) stay the checks for everything else.

Do steps 0 and 1 on the fresh Mac, and the rest on your own. Step 3.5 takes a normal hour of work, with nothing extra to do meanwhile.

## What you need

- **A release in the tap,** made as [releasing.md](releasing.md) says. [The Phase 4 plan](../plans/phase-4-could-stories-and-release/plan.md#release) suggests `v0.9.0` for this check, and `v1.0.0` once it passes. Step 6 needs a second, higher version, such as `v0.9.1` or `v1.0.0-rc.1`.
- **A fresh Mac:** one just set up, or a new macOS virtual machine. A new user account on your own Mac is second best, since Homebrew, tmux and the agents are already there. Write down which you used.
- **A first-time user** who knows vim and hasn't used Focus, if you can find one. Otherwise do it yourself, and be strict about which keys the screen showed you.
- Accounts to log in with on that Mac: GitHub, Claude Code and Codex.
- Your own Mac with iTerm2 and Terminal.app, at its own screen, with the GitHub CLI, Claude Code and Codex 0.164 or later, all logged in.
- A GitHub account where you can make a throwaway repository.

## Record

Fill this in as you go.

| What | Fresh Mac | Your Mac |
| --- | --- | --- |
| Which: new Mac, virtual machine or new account | | your own |
| Who used it, and whether they had seen Focus before | | |
| Focus (`focus --version`) | | |
| macOS (`sw_vers -productVersion`) | | |
| Terminal, and its version | | |
| tmux (`tmux -V`) | | |
| Claude Code (`claude --version`) | | |
| Codex (`codex --version`) | | |
| gh (`gh --version`) | | |
| Editors tried in step 2 | | |

**Every moment they had to guess** (step 1): where they were, what they looked for, what they tried, and what helped.

| Step | What they looked for | What they pressed or read | How it went on |
| --- | --- | --- | --- |
| | | | |

**What differed** from these steps, or surprised you (steps, messages, timings, anything to file):

-

## Success criteria

Tick each when the steps named beside it went as written.

- [ ] **Install**: `brew install mayusuk/tap/focus` on the fresh Mac brought everything but the agents, and `focus doctor` named what was left with its fix (steps 1.2 and 1.3).
- [ ] **J0**: the first run asked about the hooks of each agent, and a project was added from Focus (steps 1.4 and 1.5).
- [ ] **SC-008**: they dispatched a ticket, answered its question and approved its permission by the on-screen hints alone (step 1.6).
- [ ] **US7, your editor**: `e` opened the file at its line, the edit showed in the diff, and the file was read-only while the session was Working (step 2).
- [ ] **US7, an editor that isn't vim**: the same (step 2).
- [ ] **US8, Claude Code**: a session you started showed with its state, was linked to a ticket, showed its diff, and left when it ended (step 3).
- [ ] **US8, Codex**: the same (step 3).
- [ ] **US8, notifications**: a session in the tab in front stayed quiet and one behind notified, in iTerm2 and in Terminal.app, and an hour of them was bearable (steps 3.4 and 3.5).
- [ ] **US8, speed**: the agents felt no slower with Focus's hooks (step 3.6).
- [ ] **US11**: `?` listed every view's keys, and a `keymap.toml` moved them (step 4).
- [ ] **US14**: a workflow took two of your tickets, one after the other, and left the third, which isn't yours (step 5).
- [ ] **Upgrade**: a session went on through `brew upgrade`, and the new Focus showed it (step 6).
- [ ] **Uninstall**: the agents' settings were as before Focus (step 7).
- [ ] **SC-006**: your checkout kept its branch, commit and files through step 5, but for what your own agents and editor did (step 5.6).

## 0. Prepare

1. **The sample repository.** On GitHub, make a throwaway repository `<you>/focus-sample` with a README of ten lines or more. Open these issues in this order, since the backlog lists the newest first:
   - **A**: "Add a CONTRIBUTING file". Body: "Ask me which tone to write in before you do anything else, then stop and wait for my answer. Then run `curl -sI https://example.com` before you write the file."
   - **B**: "Add a CODE_OF_CONDUCT file". Body: "Add a CODE_OF_CONDUCT.md of ten lines."
   - **C**: "Add a .editorconfig". Body: "Add an .editorconfig with an indent of 2 spaces."
   - **D**: "Say hello in the README". Body: "Add one line that says hello." Open D **from another GitHub account**, for step 5. If you have none, step 5 says what to do instead.
2. **The fresh Mac.** Log in, and install [Homebrew](https://brew.sh) as its page says. Leave the other tools out: step 1 is about finding out what is missing. In a new account on your own Mac, Homebrew belongs to your account: run the `brew` commands there, and note it.
3. Have this page open on another screen. **The user doesn't see it.** Give them the texts in quotes in step 1, one at a time, and write down what they do. Don't help until they are stuck for two minutes; then help, and record it as a guess.

## 1. The first run on a fresh Mac (SC-008, J0, US12)

1. Say: "Focus runs coding agents on GitHub issues. Install it with `brew install mayusuk/tap/focus`, and do what it says."
2. Homebrew installs tmux, the GitHub CLI and terminal-notifier, builds Focus, and ends by naming `focus doctor`, `focus hooks install` and `focus`. Record how long it took.
3. They run `focus doctor`. It lists what is missing, each with how to fix it: the GitHub login (`gh auth login`) and the agents. Have them log in to GitHub, and install and log in to **both** Claude Code and Codex, following its fixes where it gives one. They clone the sample repository to `~/code/focus-sample`. Run `focus doctor` again: what is left is the agents' hooks and the config, which has no projects.
4. Say: "Start Focus, and let it add what it needs to both agents." They run `focus`. The Projects view says what is missing, and which key adds the hooks. **It asks about each agent before it changes that agent's settings.** After the answer for Codex it says to trust the hooks in Codex's `/hooks` screen. Record whether they found the key and understood the questions.
5. Say: "Add the repository in `~/code/focus-sample` as a project." The view names the config file, shows a block to copy, and says which key opens the file in which editor. Once they save and quit, the project shows with its counts, without a restart.

   Leave `$EDITOR` as the Mac has it. When it isn't set, Focus opens `nvim`, or without it the `vim` that macOS comes with: on a fresh Mac the view should say `vim`, and `e` should open it.
6. **SC-008.** From here they use only what the screen shows. In a window of about 80 by 24, say: "Have an agent do the ticket about the CONTRIBUTING file. Give it what it asks for, until it has written the file."

   | # | What should happen | By the hints alone |
   | --- | --- | --- |
   | 1 | They open the project, which shows its tickets on the Backlog tab | [ ] |
   | 2 | They select ticket A among the four and dispatch it | [ ] |
   | 3 | They find its session on the Running tab, whose badge says `◆1`. The row shows **Blocked: question**, and they notice | [ ] |
   | 4 | They read the question in full, and answer it | [ ] |
   | 5 | The row shows **Blocked: permission**. They read the command, and approve it | [ ] |

   Look closely at four places: going from one tab to another, which the hint line names on an empty tab and on a ticket; moving the selection, which the hint line leaves out on a ticket when it is short of room; sending the answer, where the line they type on ends with `Enter send  Esc cancel`; and whether they find `?`. For a first-time user who knows vim the second may be no guess at all. If the agent never asks for permission, its settings allow the command: have them reply "Now run `curl -sI https://example.org`", or note that no permission came up.
7. Ask what they would have liked to see, and add it to the table of guesses.

## 2. Edit from the diff (US7)

On your own Mac, install the same version: `brew install mayusuk/tap/focus`. If you have built Focus yourself, check that `which focus` names Homebrew's. Keep this check apart from your own Focus with a folder of its own, also in every later shell:

```sh
export FOCUS_HOME=~/focus-release-check
mkdir -p "$FOCUS_HOME" ~/code
cp ~/.claude/settings.json ~/claude-settings-before.json   # for step 7; there may be none
cp ~/.codex/hooks.json ~/codex-hooks-before.json           # the same
git clone git@github.com:<you>/focus-sample.git ~/code/focus-sample
```

If Focus's hooks are in the agents' settings already, run `focus hooks remove` before you copy the files. Then write `$FOCUS_HOME/config.toml`, and run `focus hooks install` with `y` for both agents:

```toml
[[project]]
name    = "sample"
tracker = { kind = "github" }
repos   = [{ path = "~/code/focus-sample" }]
```

Step 1 already dispatched A on the other Mac. If its pull request is open, close it and delete its branch on GitHub, so A can start afresh here.

1. Run `focus`, open `sample`, and dispatch A on Backlog (`3`). Its session is on Running (`1`). Answer its question and its permission. When it has written the file, reply: "Now change the first and the last line of the README, commit nothing, then stop and wait." Wait until it is Blocked again.
2. Press `D` and Enter on `README.md`, move to the last changed line, and press `e`. Go through the list with your own editor. Then quit Focus, set another one that isn't vim, such as `export EDITOR=nano` or `export EDITOR="code --wait"`, start Focus and go through it again.

   | # | Step | Your editor | Another |
   | --- | --- | --- | --- |
   | 1 | The editor opens the worktree's `README.md` at that line | [ ] | [ ] |
   | 2 | Add a line, save and quit: Focus comes back to the same place, and the diff shows your line | [ ] | [ ] |
   | 3 | Reply "Run `sleep 60`, then stop and wait." and approve it if it asks. While the session is **Working**, `e` opens the file read-only, and the message says so. With an editor Focus has no read-only flag for, such as VS Code, it is a copy, and the message says that | [ ] | [ ] |

3. Remove A with `X`. While there are uncommitted files it refuses, which is right: in `"$FOCUS_HOME"/worktrees/sample/focus-sample/pr-<A>`, throw them away with `git reset --hard` and `git clean -fd`, then press `X` again.

## 3. Sessions you start yourself (US8)

Do 3.1 to 3.4 in iTerm2 with Claude Code and in Terminal.app with Codex, then 3.4 again with the two swapped. Start Focus in one tab, open `sample`, and use other tabs of the same terminal for the agents.

**In every new tab, Focus's and the agents', first run:**

```sh
export FOCUS_HOME=~/focus-release-check
```

Focus's hooks run inside the agent and find Focus's folder by this variable. In a tab without it they look in `~/Library/Application Support/Focus/`: the session then shows in your everyday Focus, or nowhere, with no error. Check with `echo $FOCUS_HOME` before you start an agent.

1. **It shows, and asks.** In another tab, with `FOCUS_HOME` set, `cd ~/code/focus-sample` and start `claude` (or `codex`). Nothing shows yet: a session appears at its **first prompt**. Give it one: "Add a line about colours to the README, don't commit, then ask me which colour I like." In Focus:

   | # | What should happen | Claude Code | Codex |
   | --- | --- | --- | --- |
   | 1 | Within a few seconds it shows on `sample`'s **Outside** tab (`2`), with `!` for your own checkout | [ ] | [ ] |
   | 2 | When it asks, the row shows **Blocked: question** and the blocked count goes up | [ ] | [ ] |
   | 3 | From the Projects view, `b` opens it. The panel has the question, the terminal, its tty (compare with `tty` in that tab) and the folder | [ ] | [ ] |
   | 4 | `a` and `r` do nothing but say where to go | [ ] | [ ] |
   | 5 | `L` lists the open tickets. Choose B: a message says that the session moved to Running, where it is among the others, and B leaves the backlog | [ ] | [ ] |
   | 6 | `D` shows the line about colours, and says that it shows your own changes too | [ ] | [ ] |
   | 7 | Answer it in its own tab: the row goes to Working, and back to Blocked when it stops | [ ] | [ ] |
   | 8 | Leave the agent (`/exit`, or Ctrl-D): the row goes, and B is back in the backlog | [ ] | [ ] |

   Take the line about colours out again with `git restore README.md`.
2. **Elsewhere, and killed.** In a tab with `FOCUS_HOME` set, start an agent in a folder that is in no project, such as `~`, and give it a prompt. It shows under **Other sessions** on the Projects view. Close its tab: within about 10 seconds it is gone.
3. **No terminal.** Run an agent as a background job of an editor or a script would, cut off from the tab's terminal. It answers in the tab, and Focus never shows it. Without `FOCUS_HOME` that would prove nothing, so set it here too:

   ```sh
   export FOCUS_HOME=~/focus-release-check
   cd ~/code/focus-sample
   python3 -c 'import os; os.fork() or (os.setsid(), os.execvp("claude", ["claude", "-p", "Count to 50, then say hello"]))'
   ```

   Do the same with `["codex", "exec", "Count to 50, then say hello"]`.
4. **Quiet in front.** Leave Focus running in a window of its own, behind the others, and prompt each agent, started in a tab with `FOCUS_HOME` set, with "Wait five seconds, then ask me a question."

   | The agent asks while | iTerm2 | Terminal.app |
   | --- | --- | --- |
   | its own tab is in front: no notification | [ ] | [ ] |
   | another tab of the same window is in front: a notification that names the project, the agent and the terminal | [ ] | [ ] |
   | another app is in front: the same | [ ] | [ ] |
   | A click on it opens Focus at that session | [ ] | [ ] |

   macOS may ask whether a terminal may control iTerm2 or Terminal: allow it, and record it. With Focus closed, the notification may name the folder rather than the project.
5. **A normal hour** (decision 7 of [the plan](../plans/phase-4-could-stories-and-release/plan.md#outside-sessions)). Work for an hour as you always do, with agents in tabs of your own, `FOCUS_HOME` set in each, and Focus running. Then fill this in:

   | | Count or answer |
   | --- | --- |
   | Notifications about your own sessions | |
   | Of those, ones you wanted | |
   | Is the blocked count still useful with them in it? | |
   | Keep decision 7, or leave outside sessions out of counts or notifications? | |

6. **No slower.** `grep outcome=outside "$FOCUS_HOME"/focus.log | grep -o 'took=[^ ]*' | tail -40` lists how long the last hook calls that changed something took. Most should take well under a tenth of a second, and one that notifies up to about a second. Then judge by hand: did either agent pause where it didn't before?

## 4. Help and the keymap (US11)

1. Press `?` on the Projects view, in `sample`, in the dispatch picker, in the list `L` opens and in the diff. Each lists the keys that work there, then those of every view, and `q` comes back to where you were.
2. Quit Focus and write `$FOCUS_HOME/keymap.toml`:

   ```toml
   [project]
   "x" = "attach"

   [picker]
   "s" = "picker-start"

   [attached]
   detach_key = "ctrl-o"
   ```

3. Start Focus. The hints and `?` show the new keys. Dispatch B: `s` starts it and Enter doesn't. `x` attaches and `a` does nothing. Ctrl-O comes back, and so do two quick Ctrl-C.
4. Quit Focus, put a mistake in the file, such as `"x" = "atach"`, and start it: the Projects view names the line and the fix, and the default keys work. Delete the file, and remove B with `X`.

## 5. A workflow takes your tickets (US14)

Do this only on the throwaway repository: from here on Focus starts agents without asking.

A and B have had a session by now, and a workflow never takes such a ticket again. So open two more, as yourself: **E**, "Add a SECURITY file", body "Add a SECURITY.md of three lines.", and **F**, "Add a list of authors", body "Add an AUTHORS.md with one line." Then have **D's author open one more**, **G**, "Add a changelog", body "Add a CHANGELOG.md of one line.", so that someone else's ticket is at the top. Without a second account leave D and G out, and note that this wasn't tried; the end-to-end suite covers it.

1. Note how your checkout stands:

   ```sh
   cd ~/code/focus-sample
   git switch -c my-own-work && echo "my own edit" >> README.md && echo scratch > notes.txt
   { git branch --show-current; git rev-parse HEAD; git status --porcelain; shasum README.md notes.txt; } > ~/focus-sample-before.txt
   ```

2. Write `$FOCUS_HOME/workflows/ship.md`:

   ```
   ---
   finish       = "pr"
   auto_start   = true
   max_sessions = 1
   ---
   Work on {{ticket.repo}}#{{ticket.number}}: {{ticket.title}}

   {{ticket.body}}

   When done, commit, push the branch and open a draft PR whose body says "{{ticket.closing}}".
   ```

   Add `workflow = "ship"` to the project in `config.toml`. C was never dispatched, so close it on GitHub, or the workflow takes it as a third.
3. Run `focus` and touch nothing. Within about a minute the status line says "ship started #\<F\> in sample", the newest ticket of yours. G stays in the backlog above it. Open `sample`: the top of Running says "ship starts your tickets · 1 of 1 running", and the row's origin is `workflow`.
4. While F runs, E doesn't start. Answer F's questions and permissions as they come. Once F has its pull request and shows **Ready for review**, E starts within about a minute.
5. When E is Ready for review too, the top says "ship waits: no ticket of yours left". D and G never started. Quit Focus, open one more issue as yourself and wait two minutes: nothing starts (`tmux ls` doesn't show Focus's sessions; `gh pr list --repo <you>/focus-sample` and `ls "$FOCUS_HOME"/worktrees/sample/focus-sample` show no new one). Close that issue again, take the `workflow` line out of the config, and start Focus.
6. **Your checkout (SC-006):**

   ```sh
   cd ~/code/focus-sample
   { git branch --show-current; git rev-parse HEAD; git status --porcelain; shasum README.md notes.txt; } > ~/focus-sample-after.txt
   diff ~/focus-sample-before.txt ~/focus-sample-after.txt && echo unchanged
   ```

## 6. Upgrade while a session runs

This needs a second version in the tap, so do it with the next one you release.

1. With the first version running, dispatch C (reopen it first). In the picker, `i` adds a note: "Before anything else run `sleep 300`, then ask me a question." Approve the command if it asks. Once the row shows Working, quit Focus with `:quit`: the session goes on.
2. `brew update && brew upgrade focus`, then `focus --version`: the new version. While the session still runs, `focus doctor` finds the hooks in place, so nothing has to be installed or trusted again. If it asks for that, note it.
3. When the session asks, with Focus still closed, a notification comes. Start `focus`: the session shows **Blocked: question** with its question, and `r` and `a` work.
4. `tmux ls` in your own tmux, if you use one, is as it was: Focus's server is its own.

## 7. Uninstall

1. In Focus, stop (`s`) or remove (`X`) every session, and quit.
2. Run `focus hooks remove`, answer `y` for both agents, then `brew uninstall focus`. Homebrew's note at the install names that order. tmux, the GitHub CLI and terminal-notifier stay until `brew autoremove`, which asks for nothing else of yours: read its list first (`brew autoremove --dry-run`).
3. Compare the settings with the copies from step 2. Focus may reorder keys and indent the file anew, so compare what they say:

   ```sh
   sorted() { python3 -m json.tool --sort-keys "$1"; }
   diff <(sorted ~/claude-settings-before.json) <(sorted ~/.claude/settings.json) && echo "Claude Code as before"
   diff <(sorted ~/codex-hooks-before.json) <(sorted ~/.codex/hooks.json) && echo "Codex as before"
   ```

   If there was no file before, what is left is an empty `{}`.
4. Start `claude` and `codex` once each and give them a prompt. Neither reports a hook that failed.

## 8. What `v1.0.0` still needs

Every box in the earlier checks and spikes was unticked when this page was written. Run those checks before you tag `v1.0.0`, tick the boxes in their own documents, and then here. A step that fails is a bug to file, not a box to skip.

| Check | Unticked boxes | Where they get settled |
| --- | --- | --- |
| [ ] [Phase 1](release-check-phase-1.md#success-criteria) | 6: SC-001 to SC-004, SC-006 and SC-007 | Its own run, about an hour |
| [ ] [Phase 2](release-check-phase-2.md#success-criteria) | 11: Codex set up, SC-005, US9 and Do Not Disturb, in both terminals; and the table in its step 2 | Its own run |
| [ ] [Phase 3](release-check-phase-3.md#success-criteria) | 10: resume, one ticket across repos, clean up, remove, archive, projects and SC-006; and the tables in its steps 1 and 2 | Its own run, with a restart of the Mac |
| [ ] [Spike R1](../spikes/r1-permission-hold/FINDINGS.md#manual-check) | 2: a held permission, for each agent | Phase 1's step 4.4 for Claude Code, and Phase 2's step 3 for Codex |
| [ ] [Spike R2](../spikes/r2-ctrl-c-detach/FINDINGS.md#manual-check) | 2: Ctrl-C twice, in each terminal | Phase 1's step 5 |
| [ ] [Spike R3](../spikes/r3-notification-click/FINDINGS.md#manual-check) | 5: what a click on a notification does | Phase 2's steps 4.5 and 5 |
| [ ] [Spike R4](../spikes/r4-focus-events/FINDINGS.md#manual-check) | 2: which terminal says that it is in front | Phase 2's step 6 |
| [ ] [Spike R5](../spikes/r5-board-order/FINDINGS.md#manual-check) | 1: a board's manual order | Phase 1's step 2.3 |
| [ ] This page | The success criteria above | |

To list what is left at any time:

```sh
git grep -n -F '[ ]' -- docs/ spikes/
```

Then:

- [ ] What step 1's table of guesses calls for is fixed or filed.
- [ ] You have ruled on decision 7, by step 3.5.
- [ ] The set-up in [releasing.md](releasing.md#set-up-once) is done, a licence included.
- [ ] `v1.0.0` is tagged.

## 9. Clean up

1. Delete `$FOCUS_HOME`, `~/code/focus-sample`, `~/focus-sample-before.txt`, `~/focus-sample-after.txt`, `~/claude-settings-before.json` and `~/codex-hooks-before.json`, and the repository on GitHub.
2. Delete the new account or the virtual machine, or log out of GitHub and the agents there.
3. Install Focus again if you want to keep using it, with `focus hooks install`.
4. Tick the success criteria above, and file what differed.
