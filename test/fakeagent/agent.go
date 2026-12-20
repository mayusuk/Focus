package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// errInputClosed is a wait for a typed line that met the end of input.
var errInputClosed = errors.New("input closed")

// printer writes whole lines to the pane, one at a time.
type printer struct {
	mu sync.Mutex
	w  io.Writer
}

func (p *printer) line(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, format+"\n", args...)
}

// readLines sends each line read from r, and closes the channel at the end.
func readLines(r io.Reader) <-chan string {
	ch := make(chan string)
	go func() {
		defer close(ch)
		sc := bufio.NewScanner(r)
		for sc.Scan() {
			ch <- strings.TrimRight(sc.Text(), "\r")
		}
	}()
	return ch
}

// agent runs a script.
type agent struct {
	opts     options
	cwd      string
	hooks    hookConfig
	focusBin string
	out      *printer
	lines    <-chan string
	p        *payloads

	promptUsed bool // the first prompt has been submitted
	commits    int

	mu      sync.Mutex
	sigints int
	cancel  context.CancelFunc // the running step's, nil between steps
}

// interrupt counts a SIGINT and interrupts the running step, if any.
func (a *agent) interrupt() {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.sigints++
	a.out.line("SIGINT %d", a.sigints)
	if a.cancel != nil {
		a.cancel()
		a.cancel = nil
	}
}

func (a *agent) setCancel(c context.CancelFunc) {
	a.mu.Lock()
	defer a.mu.Unlock()
	a.cancel = c
}

// run runs the steps, then stays at the prompt until input closes. It
// returns the exit code.
func (a *agent) run(steps []step) int {
	model := a.opts.Model
	if model == "" {
		model = "default"
	}
	verb := "session"
	if a.opts.Resume {
		verb = "resumed session"
	}
	a.out.line("fake agent: %s %s, model %s", verb, a.opts.SessionID, model)

	for _, st := range steps {
		ctx, cancel := context.WithCancel(context.Background())
		a.setCancel(cancel)
		code, exit, err := a.do(ctx, st)
		a.setCancel(nil)
		// interrupt cancels under a.mu, so after setCancel(nil) ctx.Err is
		// final: a SIGINT during the step is seen here.
		interrupted := ctx.Err() != nil
		cancel()
		if errors.Is(err, errInputClosed) {
			a.out.line("input closed")
			return 0
		}
		if exit {
			return code
		}
		if interrupted {
			a.out.line("interrupted")
			a.fire(context.Background(), "Notification", "idle_prompt", a.p.idlePrompt())
		}
	}

	a.out.line("idle")
	for line := range a.lines {
		a.out.line("prompt: %s", line)
		a.fire(context.Background(), "UserPromptSubmit", "", a.p.userPromptSubmit(line))
		reply := "You said: " + line
		a.out.line("%s", reply)
		a.fire(context.Background(), "Stop", "", a.p.stop(reply))
	}
	return 0
}

// do runs one step. exit says the agent ends now, with code.
func (a *agent) do(ctx context.Context, st step) (code int, exit bool, err error) {
	switch st.Op {
	case "prompt":
		text := a.opts.Prompt
		if a.promptUsed || !a.opts.HasPrompt {
			if text, err = a.readLine(ctx); err != nil {
				return 0, false, err
			}
		}
		a.promptUsed = true
		a.submit(ctx, text)
	case "wait":
		text, err := a.readLine(ctx)
		if err != nil {
			return 0, false, err
		}
		a.submit(ctx, text)
	case "tool":
		a.out.line("tool: %s", st.Arg)
		a.tool(ctx, st.Arg, toolInput(st.Arg, a.cwd), nil)
	case "ask":
		a.out.line("%s", st.Arg)
		a.fire(ctx, "Stop", "", a.p.stop(st.Arg))
	case "permission":
		return 0, false, a.permission(ctx, st.Arg)
	case "limit":
		a.out.line("limit: %s", st.Arg)
		a.fire(ctx, "StopFailure", st.Arg, a.p.stopFailure(st.Arg))
	case "crash":
		a.out.line("crash: exit %d", st.N)
		return st.N, true, nil
	case "exit":
		a.out.line("exit")
		a.fire(ctx, "SessionEnd", "prompt_input_exit", a.p.sessionEnd())
		return 0, true, nil
	case "commit":
		a.commit(ctx)
	case "push":
		a.bash(ctx, "push", "git", "push", "--set-upstream", "origin", "HEAD")
	case "done":
		a.bash(ctx, "done", a.focusBin, "done")
	case "sleep":
		a.out.line("sleep: %dms", st.N)
		t := time.NewTimer(time.Duration(st.N) * time.Millisecond)
		defer t.Stop()
		select {
		case <-t.C:
		case <-ctx.Done():
		}
	}
	return 0, false, nil
}

// readLine waits for a line typed into the pane.
func (a *agent) readLine(ctx context.Context) (string, error) {
	select {
	case <-ctx.Done():
		return "", ctx.Err()
	case line, ok := <-a.lines:
		if !ok {
			return "", errInputClosed
		}
		return line, nil
	}
}

func (a *agent) submit(ctx context.Context, text string) {
	a.out.line("prompt: %s", text)
	a.fire(ctx, "UserPromptSubmit", "", a.p.userPromptSubmit(text))
}

// fire runs the event's hooks with the payload, and prints any hook that
// failed. value is what the event's matchers are read against: the tool,
// notification type, error type or end reason.
func (a *agent) fire(ctx context.Context, event, value string, payload map[string]any) []hookResult {
	if ctx.Err() != nil {
		return nil
	}
	b, err := json.Marshal(payload)
	if err != nil {
		panic(err) // maps of strings, numbers and bools always marshal
	}
	results := runHooks(ctx, a.hooks.commands(event, value), b, a.cwd)
	for _, r := range results {
		switch {
		case r.Interrupted:
		case r.TimedOut:
			a.out.line("hook %s: timed out after %s", event, r.Timeout)
		case r.Err != nil:
			a.out.line("hook %s: %v", event, r.Err)
		case r.ExitCode != 0 && !(event == "PermissionRequest" && r.ExitCode == 2):
			a.out.line("hook %s: exit %d: %s", event, r.ExitCode, strings.TrimSpace(r.Stderr))
		}
	}
	return results
}

// tool fires PreToolUse, runs body (when not nil), and fires PostToolUse
// with body's output.
func (a *agent) tool(ctx context.Context, name string, input map[string]any, body func() (stdout, stderr string)) {
	id := newToolUseID()
	a.fire(ctx, "PreToolUse", name, a.p.preToolUse(name, input, id))
	if ctx.Err() != nil {
		return
	}
	start := time.Now()
	var stdout, stderr string
	if body != nil {
		stdout, stderr = body()
	}
	if ctx.Err() != nil {
		return
	}
	a.fire(ctx, "PostToolUse", name, a.p.postToolUse(name, input, toolResponse(name, input, stdout, stderr), id, time.Since(start).Milliseconds()))
}

// bash runs a command in the working directory as a Bash tool call, and
// prints "<label>: ok" or "<label> failed: <error>".
func (a *agent) bash(ctx context.Context, label, name string, args ...string) {
	a.out.line("%s", label)
	input := map[string]any{"command": shellJoin(append([]string{name}, args...)), "description": "Fake agent " + label}
	a.tool(ctx, "Bash", input, func() (string, string) {
		out, errOut, err := a.exec(ctx, name, args...)
		if err != nil {
			a.out.line("%s failed: %v: %s", label, err, strings.TrimSpace(errOut))
		} else {
			a.out.line("%s: ok", label)
		}
		return out, errOut
	})
}

// commit adds a line to fakeagent.txt and commits everything in the
// working directory, as a Bash tool call.
func (a *agent) commit(ctx context.Context) {
	a.commits++
	n := a.commits
	msg := fmt.Sprintf("fake agent commit %d", n)
	a.out.line("commit")
	input := map[string]any{
		"command":     fmt.Sprintf("echo 'commit %d' >> fakeagent.txt && git add -A && git commit -m '%s'", n, msg),
		"description": "Fake agent commit",
	}
	a.tool(ctx, "Bash", input, func() (string, string) {
		f, err := os.OpenFile(filepath.Join(a.cwd, "fakeagent.txt"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
		if err == nil {
			_, err = fmt.Fprintf(f, "commit %d\n", n)
			if cerr := f.Close(); err == nil {
				err = cerr
			}
		}
		if err != nil {
			a.out.line("commit failed: %v", err)
			return "", err.Error()
		}
		var stdout, stderr strings.Builder
		for _, args := range [][]string{
			{"add", "-A"},
			{"-c", "user.name=Fake Agent", "-c", "user.email=fakeagent@example.invalid", "commit", "-m", msg},
		} {
			out, errOut, err := a.exec(ctx, "git", args...)
			stdout.WriteString(out)
			stderr.WriteString(errOut)
			if err != nil {
				a.out.line("commit failed: %v: %s", err, strings.TrimSpace(errOut))
				return stdout.String(), stderr.String()
			}
		}
		a.out.line("commit: ok")
		return stdout.String(), stderr.String()
	})
}

// exec runs a command in the working directory, with no input.
func (a *agent) exec(ctx context.Context, name string, args ...string) (stdout, stderr string, err error) {
	var o, e strings.Builder
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = a.cwd
	cmd.Stdout, cmd.Stderr = &o, &e
	err = cmd.Run()
	return o.String(), e.String(), err
}

// permission fires PermissionRequest and acts on the hooks' answer, or
// shows its own dialog when there is none.
func (a *agent) permission(ctx context.Context, tool string) error {
	a.out.line("permission: %s", tool)
	results := a.fire(ctx, "PermissionRequest", tool, a.p.permissionRequest(tool, toolInput(tool, a.cwd)))
	if ctx.Err() != nil {
		return nil
	}
	switch behavior, message := permissionDecision(results); behavior {
	case "allow":
		a.out.line("approved")
		return nil
	case "deny":
		a.out.line("denied (%s)", message)
		return nil
	}
	a.out.line("Allow %s? (y/n)", tool)
	for {
		line, err := a.readLine(ctx)
		if err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
		switch strings.ToLower(strings.TrimSpace(line)) {
		case "y", "yes":
			a.out.line("approved")
			return nil
		case "n", "no":
			a.out.line("denied")
			return nil
		}
		a.out.line("Answer y or n.")
	}
}

// shellJoin quotes argv for a Bash tool call's command text.
func shellJoin(argv []string) string {
	quoted := make([]string, len(argv))
	for i, s := range argv {
		if s != "" && !strings.ContainsAny(s, " \t\n'\"\\$`!*?[]{}()<>|&;#~") {
			quoted[i] = s
			continue
		}
		quoted[i] = "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
	}
	return strings.Join(quoted, " ")
}
