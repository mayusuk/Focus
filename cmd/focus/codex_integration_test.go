package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
	"github.com/mayusuk/focus/internal/config"
	"github.com/mayusuk/focus/internal/core"
	"github.com/mayusuk/focus/internal/rules"
	"github.com/mayusuk/focus/internal/store"
)

// These tests run test/fakeagent under the name codex, which is how it is
// told to be Codex, with Focus's hooks in a hooks.json. They use only the
// steps whose payloads both agents share.

// fakeAgentDrivers are both agents' drivers, each pointed at test/fakeagent;
// Codex's through a symlink in root named codex.
func fakeAgentDrivers(t *testing.T, root string) core.Drivers {
	t.Helper()
	bin := filepath.Join(root, "codex-bin", "codex")
	if err := os.MkdirAll(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(fakeagentBin, bin); err != nil {
		t.Fatal(err)
	}
	return core.Drivers{claude.Name: &claude.Driver{Bin: fakeagentBin}, codex.Name: &codex.Driver{Bin: bin}}
}

// codexEnv writes a hooks.json in root and returns the environment that
// points the fake agent at it. Without hooks the file has none, which looks
// to Focus as Codex does until its hooks are trusted: it runs none and says
// nothing.
func codexEnv(t *testing.T, root string, hooks bool) []string {
	t.Helper()
	dir := filepath.Join(root, "codex-home")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "hooks.json")
	b := []byte("{}\n")
	if hooks {
		var err error
		if b, _, err = codex.InstallHooks(nil, file, focusBin); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(file, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return []string{"CODEX_HOME=" + dir, "FAKEAGENT_SETTINGS=" + file}
}

// stubGH puts a gh in a new directory of root that lists one open PR for
// pr-#7 once the branch is on root's origin, and returns the PATH with it.
func stubGH(t *testing.T, root string) string {
	t.Helper()
	dir := filepath.Join(root, "gh-bin")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf(`#!/bin/sh
[ "$1 $2" = "pr list" ] || { echo "gh stub: unexpected: $*" >&2; exit 1; }
sha=$(git --git-dir '%s' rev-parse --verify --quiet 'refs/heads/pr-#7') || { echo '[]'; exit 0; }
printf '[{"number":12,"url":"https://github.com/acme/demo/pull/12","state":"OPEN","isDraft":false,"headRefName":"pr-#7","headRefOid":"%%s","isCrossRepository":false,"reviewDecision":"","statusCheckRollup":[],"mergedAt":null}]\n' "$sha"
`, filepath.Join(root, "origin.git"))
	if err := os.WriteFile(filepath.Join(dir, "gh"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return dir + string(os.PathListSeparator) + os.Getenv("PATH")
}

// TestCodexStates walks a Codex session through Working, a question, a
// permission request approved and one denied from core, and a push with a
// PR. Its session ID stays the one its first hook call carried.
func TestCodexStates(t *testing.T) {
	bothWays(t, testCodexStates)
}

func testCodexStates(t *testing.T, viaTmux bool) {
	r := startAgentAs(t, codex.Name, true, viaTmux, "fs-codex", config.FinishPR, `
prompt
wait
ask Which database should I use?
wait
permission Bash
wait
permission Bash
wait
commit
push
ask Opened the pull request.
wait
`)
	id := r.expect(itWorking, turnStarted).AgentSessionID
	if id == "" {
		t.Error("the first hook call stored no agent session ID")
	}

	r.typeLine("go")
	r.expect(itQuestion, asked("Which database should I use?"))

	r.typeLine("postgres")
	w := r.expectHeld("Bash")
	r.answer(w.RequestID, true, "")
	r.waitOutput("approved", 1)
	r.expect(itWorking, answered(w.RequestID))

	r.typeLine("next")
	w = r.expectHeld("Bash")
	r.answer(w.RequestID, false, "use the staging DB")
	r.waitOutput("denied (use the staging DB)", 1)
	r.expect(itWorking, answered(w.RequestID))

	r.typeLine("ship it")
	s := r.expect(itReady, func(s store.Session, _ core.Waiting, evs []store.Event) bool {
		return hasEvent(s, evs, store.SourceFocus, "finish-signal")
	})
	if s.AgentSessionID != id {
		t.Errorf("agent session ID %q, want the first one, %q", s.AgentSessionID, id)
	}
}

// TestCodexCrash: Codex exits 3 with no SessionEnd, and the pane-died hook
// makes the session Failed.
func TestCodexCrash(t *testing.T) {
	bothWays(t, testCodexCrash)
}

func testCodexCrash(t *testing.T, viaTmux bool) {
	r := startAgentAs(t, codex.Name, true, viaTmux, "fs-codex-crash", config.FinishPR, "prompt\nwait\ncrash 3\n")
	r.expect(itWorking, turnStarted)
	r.typeLine("go")
	w, _ := core.ReadWaiting(r.expect(itFailed, nil).Waiting)
	if w.Exit != "exit status 3" {
		t.Errorf("exit %q, want exit status 3", w.Exit)
	}
}

// TestCodexUntrustedHooks: Codex runs, but none of Focus's hooks do. Once
// the window for the first one has passed, the session is Blocked: unclear
// and the hint names Codex's /hooks screen.
func TestCodexUntrustedHooks(t *testing.T) {
	bothWays(t, testCodexUntrustedHooks)
}

func testCodexUntrustedHooks(t *testing.T, viaTmux bool) {
	r := startAgentAs(t, codex.Name, false, viaTmux, "fs-codex-nohooks", config.FinishPR, "prompt\nask Done?\nwait\n")
	r.waitOutput("Done?", 1)
	// The poller's recompute, at a time after the window.
	if _, err := core.Recompute(context.Background(), r.st, r.drivers, r.id, time.Now().Add(rules.PromptWindow+time.Second)); err != nil {
		t.Fatal(err)
	}
	s, err := r.st.GetSession(context.Background(), r.id)
	if err != nil {
		t.Fatal(err)
	}
	w := wantStatus(t, s, rules.Status{State: rules.Blocked, Reason: rules.Unclear})
	if w.Hint != core.HintUntrustedHooks || !strings.Contains(w.Hint, "/hooks") {
		t.Errorf("hint %q, want %q", w.Hint, core.HintUntrustedHooks)
	}
}

// readyFakeCodex is Codex's driver with Check answering installed and
// logged in.
type readyFakeCodex struct{ *codex.Driver }

func (readyFakeCodex) Check(context.Context) (agent.AgentStatus, error) {
	return agent.AgentStatus{Installed: true, LoggedIn: true, HooksInstalled: true}, nil
}

// TestDispatchAndReplyToCodexInTmux dispatches a ticket to Codex in Focus's
// own tmux server, and a reply from the panel reaches it.
func TestDispatchAndReplyToCodexInTmux(t *testing.T) {
	wf := config.DefaultWorkflow()
	wf.Finish = config.FinishPush // needs no gh
	r := newTmuxDispatch(t, "prompt\nask Which database should I use?\nwait\n", wf)
	root := filepath.Dir(r.home)
	for _, kv := range codexEnv(t, root, true) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	r.d.Drivers[codex.Name] = readyFakeCodex{fakeAgentDrivers(t, root)[codex.Name].(*codex.Driver)}
	r.project.Agent = codex.Name

	s := r.dispatch("")
	if s.Agent != codex.Name {
		t.Fatalf("dispatched to %q, want codex", s.Agent)
	}
	got, _ := r.waitFor("Blocked: question", itQuestion, nil)
	if got.AgentSessionID == "" {
		t.Error("no agent session ID stored from Codex's hook calls")
	}
	const reply = "Use SQLite, in WAL mode."
	if _, err := r.d.Reply(context.Background(), s.ID, reply); err != nil {
		t.Fatalf("Reply: %v", err)
	}
	r.waitFor("Working on the reply", itWorking, func(evs []store.Event) bool {
		prompts := agentPrompts(evs)
		return len(prompts) > 1 && prompts[len(prompts)-1] == reply
	})
}
