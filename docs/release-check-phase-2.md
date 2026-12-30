# Phase 2 release check

A manual run of Focus with real Codex, real Claude Code and the Mac's own notifications, for the owner, on their Mac. It covers what Phase 2 added to [the spec](../specs/001-focus-v1/spec.md#user-journeys): both agents side by side (US5, SC-005) and notifications (US9, FR-039). The end-to-end suite in [`test/e2e/`](../test/e2e) proves the same in CI with a fake agent and stand-ins for `terminal-notifier` and `osascript`; this run is where the real agents, Notification Center and terminals meet. [Phase 1's release check](release-check-phase-1.md) stays the check for everything else.

The same run settles Phase 0 manual checks still open in [spikes/FINDINGS.md](../spikes/FINDINGS.md#manual-checks-not-yet-run). **Record the results there too:** tick each box in the spike's own `FINDINGS.md`, with what you saw.

| Spike check | Settled by |
| --- | --- |
| [R1](../spikes/r1-permission-hold/FINDINGS.md#manual-check): "Owner ran the steps above for Codex" | Step 3 |
| [R3](../spikes/r3-notification-click/FINDINGS.md#manual-check): "Click raised the right iTerm2 tab among at least two windows" | Step 5.1, in iTerm2 |
| R3: "Click raised the right Terminal.app tab" | Step 5.1, in Terminal.app |
| R3: "Click with the stand-in not running opened it in a new iTerm2 window at the session" | Step 5.3 |
| R3: "Two notifications in a row left one in Notification Center" | Step 4.5 |
| R3: "Owner recorded the click environment, versions and permission prompts" | Step 5.5 and the tables here |
| [R4](../spikes/r4-focus-events/FINDINGS.md#manual-check): "Owner ran the steps above in iTerm2 and filled in its cells" | Step 6, in iTerm2 |
| R4: "Owner ran the steps above in Terminal.app and filled in its cells" | Step 6, in Terminal.app |

Do steps 0 to 6 in iTerm2, then steps 4 to 6 again in Terminal.app. Step 3.2 holds a permission for over 10 minutes, with nothing to do meanwhile; it is the only long wait.

## What you need

- A Mac with iTerm2 and Terminal.app, at its own screen: notifications and Automation don't work over SSH.
- Go (the version in `go.mod`), tmux and the GitHub CLI logged in (`brew install tmux gh`, `gh auth login`).
- terminal-notifier: `brew install terminal-notifier`.
- Claude Code, logged in (`claude auth status`).
- Codex 0.164 or later, logged in (Focus runs 0.124 and later, but an older one lacks the hooks for an interrupted turn or a limit): `npm install -g @openai/codex`, `codex login`, then `codex --version` and `codex login status`.
- A GitHub account where you can make a throwaway repository.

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
| Codex (`codex --version`) | |
| terminal-notifier (`terminal-notifier -version`) | |
| Sample repo (URL) | |

| What macOS asked | Which app it named, and when |
| --- | --- |
| To send notifications | |
| To control iTerm2 (Automation) | |
| To control Terminal (Automation) | |

**What differed** from these steps, or surprised you (steps, messages, timings, anything to file):

-

## Success criteria

Tick each when the steps named beside it went as written.

- [ ] **J0 for Codex**: doctor, `focus hooks install` and `/hooks` set Codex up, and doctor saw its hooks run (step 1).
- [ ] **SC-005**: dispatch, status, peek, reply, approve, deny, attach and diff worked the same with Claude Code and with Codex (step 2).
- [ ] **R1 for Codex**: a permission held for more than 10 minutes was approved from the panel, and another was released by attaching (step 3).
- [ ] **US9.1**: a session that asked was notified about within 10 seconds, with Focus closed and with it behind another window (steps 4.1 and 4.2).
- [ ] **US9.3**: nothing was posted while Focus was in front (step 4.3).
- [ ] **US9.4**: a session that asked while the editor was open from Focus was notified about (step 4.4).
- [ ] **US9.5**: three sessions that asked together left one notification that counts them (step 4.5).
- [ ] **Do Not Disturb**: no banner, and the notification waited in Notification Center (step 4.6).
- [ ] **US9.2, iTerm2**: a click brought up the right tab among several windows, and opened Focus when it was closed (step 5).
- [ ] **US9.2, Terminal.app**: the same (step 5).
- [ ] **R4**: whether each terminal reports focus is recorded, and Focus was right about being in front in both (step 6).

## 0. Prepare

1. Make a throwaway repository on GitHub, for example `<you>/focus-sample`, with a README and a check that fails on pull requests. Add `.github/workflows/lint.yml`:

   ```yaml
   name: lint
   on: [pull_request]
   jobs:
     lint:
       runs-on: ubuntu-latest
       steps:
         - run: echo "lint found a problem" && exit 1
   ```

2. Open five issues in it:
   - **A**: "Add a CONTRIBUTING file". Body: "Ask me which tone to write in before you do anything else, then stop and wait for my answer."
   - **B**: "Add a CODE_OF_CONDUCT file". Same body.
   - **C**: "Add a .editorconfig". Body: "Ask me which indent size to use before you do anything else, then stop and wait for my answer."
   - **D**: "Add a LICENSE file". Body: "Ask me which license to use before you do anything else, then stop and wait for my answer."
   - **E**: "Tidy the README". Body: "Ask me what to tidy before you do anything else, then stop and wait for my answer."
3. Clone it somewhere of your own, for example `git clone git@github.com:<you>/focus-sample.git ~/code/focus-sample`.
4. Build Focus from a fresh clone, with its state apart from any other Focus. `go install` puts `focus` in `$(go env GOPATH)/bin`; put that on your `PATH`.

   ```sh
   git clone https://github.com/mayusuk/Focus.git ~/focus-release-check-src
   cd ~/focus-release-check-src
   go install ./cmd/focus
   export FOCUS_HOME=~/focus-release-check
   mkdir -p "$FOCUS_HOME"
   focus --version
   ```

   Every later step runs in a shell with this `FOCUS_HOME`.
5. Write `$FOCUS_HOME/config.toml`:

   ```toml
   [defaults]
   terminal = "iterm2"        # "terminal" for the Terminal.app round

   [[project]]
   name    = "sample"
   tracker = { kind = "github" }
   repos   = [{ path = "~/code/focus-sample" }]
   ```

## 1. Set up Codex (J0, US5)

1. Run `focus doctor`. macOS may ask whether iTerm2 may control iTerm2 or Terminal: allow it, and record what it said. Expected: Codex is installed and logged in, terminal-notifier and the main terminal are found, and what is missing is the hooks of each agent, with the fix `focus hooks install`.
2. Run `focus hooks install`. It shows the change to each agent's settings and asks about each: answer `y` to both. In `~/.codex/hooks.json`, check that hooks you had before are still there beside Focus's, and that its `PermissionRequest` hook has `"timeout": 3600`.
3. **Before trusting the hooks**, run `focus`, open `sample`, select E and press `d`. Press `l` to choose Codex, then Enter. Within about a minute E's row shows **Blocked: unclear**, with "Codex hasn't run Focus's hooks: trust them once in Codex's /hooks screen". If Codex asks at its start whether to trust the folder or the hooks, attach with `a`, trust only the folder, and note what it asked.
4. Attach to E with `a`, type `/hooks` and trust each of Focus's entries. Detach with Ctrl-], then reply with `r`: "Ask me again." E goes to Working and then to **Blocked: question**. If this Codex reads its hooks only when it starts, note it, stop E (`s`, `y`) and dispatch it again with Ctrl-D.
5. Quit Focus (type `:quit` and press Enter; `q` quits only on the Projects view) and run `focus doctor`: every Codex row is `ok`, and the hook trust row says Focus has seen its hooks run.
6. Run `focus doctor --notify`. A test notification appears; answer `y`. If macOS asked to allow terminal-notifier's notifications, record it. If nothing appears, look at System Settings › Notifications › terminal-notifier.

## 2. The same with both agents (US5, SC-005)

Run `focus` and open `sample`. On Backlog (`3`), dispatch **A to Claude Code** (`d`, Enter) and **B to Codex** (`d`, `l`; then `j` and `l` to choose a model; Enter). Their sessions are on Running (`1`). Go through the list below with A, then with B, and tick a cell when it went as written. The keys, the words and the results are the same for both; anything that isn't goes in **What differed**.

| # | Step | Claude Code (A) | Codex (B) |
| --- | --- | --- | --- |
| 1 | The row shows the agent, its model and the branch `pr-#<n>` (`z` gives the list the full width) | [ ] | [ ] |
| 2 | It asks which tone to use: **Blocked: question** within 10 seconds | [ ] | [ ] |
| 3 | Enter shows the question in the peek panel; `r`, "Friendly. Before writing, run `curl -sI https://example.com`, then `curl -sI https://example.org`.", Enter: back to Working | [ ] | [ ] |
| 4 | The first command shows **Blocked: permission**, with the exact command in the panel; `y` approves it and the agent runs it | [ ] | [ ] |
| 5 | On the second, `n` with the note "Skip that one." denies it, and the agent carries on without it | [ ] | [ ] |
| 6 | `a` attaches; one Ctrl-C reaches the agent; after a pause, two quick ones come back to Focus with the agent still running | [ ] | [ ] |
| 7 | `a`, then Ctrl-], comes back too | [ ] | [ ] |
| 8 | It commits, pushes and opens a pull request (reply "Push the branch and open the draft PR now." if it stops first): **Ready for review** | [ ] | [ ] |
| 9 | `D` shows the PR's diff, Enter a file's hunks, `w` the worktree's diff and back | [ ] | [ ] |
| 10 | Tab to the checks, `S` on the failed `lint`: it goes to that agent, which is Working again | [ ] | [ ] |

Codex asks permission only for what its sandbox doesn't allow, such as the network or writing outside the worktree; that is why the commands use `curl`. If your settings allow one of them already, ask for another. Afterwards mark both done (`m`).

## 3. A Codex permission held, and released (R1)

1. Dispatch **C to Codex**. When it asks its question, reply: "2 spaces. Before writing, run `curl -sI https://example.com`." It shows **Blocked: permission**.
2. Attach isn't needed yet: leave the request untouched for **more than 10 minutes**. The row's wait counts up. (Focus holds a request for 55 minutes, then gives it back to the agent.)
3. Press `y`: "Approved Bash for #\<C\>", and Codex runs the command and carries on. Record how long it was held.
4. Reply, or follow up, with "Now run `curl -sI https://example.org`." When it is Blocked: permission, press `a`. The request is released, and **Codex's own approval dialog** is on screen. Answer it there, then detach with Ctrl-].
5. Ask for one more command. While it is held, print what Codex shows from a second terminal, without attaching, and note it:

   ```sh
   socket=$(ls -t /private/tmp/tmux-$(id -u) | grep '^focus-' | head -1)
   tmux -L "$socket" list-sessions -F '#{session_name} #{session_path}'   # C's ends in pr-<C>
   tmux -L "$socket" capture-pane -p -t <session name>
   ```

   Back in Focus, press `n` and Enter to deny it.
6. Record in [R1's findings](../spikes/r1-permission-hold/FINDINGS.md): the Codex version, the time held, what Codex showed while held, and that the release brought its dialog back. That page also asks for a payload captured by its own spike and for Esc and Ctrl-C while held: run its step 6 for those, and copy the payload into its `testdata/`. Then tick its Codex box.

## 4. Notifications (US9)

A session asks again whenever you reply "Ask me another question about this, then stop and wait." Use D and E, dispatched to either agent, so that both agents are covered; dispatch D now. To let a session ask **after** you have left Focus, reply "Run `sleep 20`, then ask me another question and stop and wait." and leave within the 20 seconds. If the agent asks permission for the `sleep`, that notifies too: approve it once and allow it for the session in the agent's own dialog.

In the Terminal.app round, set `terminal = "terminal"` in `config.toml`, and run Focus in Terminal.app.

1. **Focus closed.** Give D the delayed reply, then quit Focus at once with `:quit` and Enter. Within 10 seconds of D's question a notification appears, titled `sample · #<D> Add a LICENSE file`, with the question as its text. No need to click it: step 5.3 checks the click, with a notification of its own, as each new one replaces the one before.
2. **Behind another window.** Run Focus, give D the delayed reply and switch to another app that covers the terminal. The notification appears. Do it again with another **window** of the same terminal in front, then with another **tab** of the same window.
3. **In front.** Give D the delayed reply and stay in Focus. When D shows Blocked, the status line's blocked count goes up, and **no** notification appears, on screen or in Notification Center. Do it again while attached to E with `a`: the status bar shows the count, and still nothing is posted.
4. **The editor open from Focus.** Give D the delayed reply, go to the Projects view (Esc, and again if the first one only closed the peek panel) and press `e`, which opens `config.toml` in your editor. The notification appears while you are in the editor. Quit the editor.
5. **Three at once.** Dispatch enough of the five tickets for three sessions to be waiting for a reply, with Ctrl-D for one that is Done, below the line `✓ Done (n)`, which Enter opens. Give each the delayed reply, one straight after another, then switch to another app. When all three have asked, Notification Center holds **one** Focus notification, "Focus: 3 sessions need you", which names the one that has waited longest. Questions more than 10 seconds apart start a new count, so if the agents took turns, try again. (R3: two in a row leave one.)
6. **Do Not Disturb.** Turn it on in Control Center, give D the delayed reply and switch to another app. No banner appears. Turn it off: the notification is in Notification Center, and a click on it still works.
7. **How text arrives.** Run the live test, which posts one notification. Its text reads "- this message starts with a dash", with no backslash before the dash:

   ```sh
   FOCUS_LIVE=1 go test -v -count=1 -run Live ./internal/notify
   ```

## 5. Clicks (US9.2; R3)

1. **The right tab.** Open two windows of the terminal with two tabs each, and run Focus in a tab that isn't the last one used. Give D the delayed reply, then switch to a tab of the **other** window. Click the notification: Focus's window and tab come to the front, on D, with its question in the peek panel. macOS may ask whether **terminal-notifier** may control the terminal: allow it, record it, and click a second notification if the first one only opened the session. Do it again with Focus's window minimised, then with it in another Space.
2. **While attached.** Attach to E, switch to another window and let D ask. The click brings Focus back from the attach, to D. E keeps running.
3. **Focus closed.** Give D the delayed reply and quit Focus with `:quit`, with the terminal still running. When the notification appears, click it. A **new window** of the main terminal opens Focus at D with its question open.
4. **The terminal closed.** Quit Focus and then the terminal app itself, with a delayed reply given just before. Click the notification. The terminal starts with Focus at D. Note whether it opened one window or two.
5. **The record R3 asks for.** Focus's own log has each click: `grep ' open ' "$FOCUS_HOME/focus.log"`, and `cat "$FOCUS_HOME/notify.log"` for what a failed one printed. R3 also wants the working directory, `PATH` and `TMPDIR` a click runs with, which its spike logs: run steps 1 to 3 of [its manual check](../spikes/r3-notification-click/FINDINGS.md#manual-check) once and copy the line from its `click.log`. Copy the versions and the prompts from the tables above.
6. **Automation denied (optional).** In System Settings › Privacy & Security › Automation, turn the terminal off under terminal-notifier, and click a notification with Focus running. The window doesn't come up, but Focus is on the session when you go to it, and its status line starts with "Allow Automation in System Settings". Turn it on again.

Tick R3's boxes in [its findings](../spikes/r3-notification-click/FINDINGS.md).

## 6. Focus reporting (R4)

Do this in iTerm2 and in Terminal.app, outside Focus.

1. Run R4's program from the clone, and make its four switches away and back: another app, another window, another tab, another Space. Then do the same through tmux.

   ```sh
   cd ~/focus-release-check-src
   go run ./spikes/r4-focus-events direct -log /tmp/focus-r4.log -probe-every 1s -ask-tab
   go run ./spikes/r4-focus-events tmux -log /tmp/focus-r4.log -probe-every 1s -ask-tab
   ```

2. Time the fallback, which Focus uses where the terminal doesn't report focus:

   ```sh
   go run ./spikes/r4-focus-events probe -ask-tab -count 3 -delay 3s -log /tmp/focus-r4.log
   ```

3. Record the answers here, and fill in the three tables in [R4's findings](../spikes/r4-focus-events/FINDINGS.md#the-terminal-matrix-owner-fills-in).

   | | iTerm2 | Terminal.app |
   | --- | --- | --- |
   | Reports focus ("Focus reporting (DECRQM 1004)") | | |
   | A setting it needed | | |
   | Steps 4.2 and 4.3 went as written | | |

4. If Terminal.app doesn't report focus, steps 4.2 and 4.3 in it are what check the fallback: Focus asks macOS which app and tab are in front. If it does report focus, the `probe` lines are the only check of the fallback. Say in **What differed** which it was.

## 7. Clean up

1. In Focus, stop the sessions still running (`s`, `y`), then quit with `q` on the Projects view.
2. Run `focus hooks remove` to take Focus's hooks out of `~/.claude/settings.json` and `~/.codex/hooks.json`, if you don't want them there.
3. Delete `$FOCUS_HOME`, the two clones, `/tmp/focus-r4.log` and the throwaway repository.
4. Remove any permission you don't want to keep: System Settings › Notifications, and Privacy & Security › Automation.
5. Tick the success criteria above, and the R1 (Codex), R3 and R4 boxes in each spike's own `FINDINGS.md`. Update their rows under "Manual checks not yet run" in [spikes/FINDINGS.md](../spikes/FINDINGS.md#manual-checks-not-yet-run) with what differed.
