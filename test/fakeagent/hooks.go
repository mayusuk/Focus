package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"time"
)

// defaultHookTimeout is both agents' timeout for a command hook that sets
// none, in seconds; codexHooks sets the ones where Codex's differs.
const defaultHookTimeout = 600

// handler is one hook in Claude Code's settings or Codex's hooks file, which
// have the same shape.
type handler struct {
	Type    string `json:"type"`
	Command string `json:"command"`
	// Timeout is in seconds; 0 means defaultHookTimeout.
	Timeout float64 `json:"timeout"`
}

// matcherGroup is one entry in an event's list.
type matcherGroup struct {
	Matcher string    `json:"matcher"`
	Hooks   []handler `json:"hooks"`
}

// hookConfig is the settings file's "hooks" object, by event.
type hookConfig map[string][]matcherGroup

// loadHooks reads the hooks from Claude Code's settings file or Codex's
// hooks file. A missing file has none, as for the agents.
func loadHooks(path string) (hookConfig, error) {
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return hookConfig{}, nil
	}
	if err != nil {
		return nil, err
	}
	if len(bytes.TrimSpace(b)) == 0 {
		return hookConfig{}, nil
	}
	var s struct {
		Hooks hookConfig `json:"hooks"`
	}
	if err := json.Unmarshal(b, &s); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if s.Hooks == nil {
		s.Hooks = hookConfig{}
	}
	return s.Hooks, nil
}

// matches reports whether a group's matcher selects value, as Claude Code
// reads matchers: empty or "*" matches everything, and anything else is an
// exact name or a regular expression that must match all of value.
func matches(matcher, value string) bool {
	if matcher == "" || matcher == "*" || matcher == value {
		return true
	}
	re, err := regexp.Compile("^(?:" + matcher + ")$")
	return err == nil && re.MatchString(value)
}

// noMatcher are the events the fake agent fires that take no matcher.
// Claude Code ignores a group's matcher on these and runs its hooks every
// time.
var noMatcher = map[string]bool{
	"UserPromptSubmit": true,
	"Stop":             true,
}

// commands are the command hooks that run for an event whose matcher value
// is value, each command once even when several groups name it. On an
// event that takes no matcher, every group runs whatever its matcher says.
func (c hookConfig) commands(event, value string) []handler {
	var out []handler
	seen := map[string]bool{}
	for _, g := range c[event] {
		if !noMatcher[event] && !matches(g.Matcher, value) {
			continue
		}
		for _, h := range g.Hooks {
			if h.Type != "command" || h.Command == "" || seen[h.Command] {
				continue
			}
			seen[h.Command] = true
			out = append(out, h)
		}
	}
	return out
}

// hookResult is how one hook command ended.
type hookResult struct {
	Command  string
	Stdout   string
	Stderr   string
	ExitCode int
	// TimedOut is set when the hook ran past its timeout and was killed.
	TimedOut bool
	// Interrupted is set when the step was interrupted while it ran.
	Interrupted bool
	// Err is a failure to start or wait for the hook; ExitCode is -1.
	Err error
	// Timeout is the hook's timeout.
	Timeout time.Duration
}

// runHooks runs the commands in parallel, as the agents do, each through the
// shell with the payload on stdin, the agent's environment plus env, and its
// timeout. Results come back in the order of the commands.
func runHooks(ctx context.Context, cmds []handler, payload []byte, cwd string, env []string) []hookResult {
	results := make([]hookResult, len(cmds))
	var wg sync.WaitGroup
	for i, h := range cmds {
		wg.Add(1)
		go func() {
			defer wg.Done()
			results[i] = runHook(ctx, h, payload, cwd, env)
		}()
	}
	wg.Wait()
	return results
}

func runHook(ctx context.Context, h handler, payload []byte, cwd string, env []string) hookResult {
	timeout := time.Duration(h.Timeout * float64(time.Second))
	if h.Timeout <= 0 {
		timeout = defaultHookTimeout * time.Second
	}
	r := hookResult{Command: h.Command, Timeout: timeout}
	hctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()

	var stdout, stderr bytes.Buffer
	cmd := exec.CommandContext(hctx, "/bin/sh", "-c", h.Command)
	cmd.Dir = cwd
	cmd.Env = append(os.Environ(), env...)
	cmd.Stdin = bytes.NewReader(payload)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	// Its own process group, so a timeout or an interrupt ends the shell
	// and everything it started.
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error {
		pid := cmd.Process.Pid
		if ctx.Err() != nil {
			// Interrupted: ask first, as a held Focus hook releases on
			// SIGTERM, then make sure.
			_ = syscall.Kill(-pid, syscall.SIGTERM)
			time.AfterFunc(time.Second, func() { _ = syscall.Kill(-pid, syscall.SIGKILL) })
			return nil
		}
		return syscall.Kill(-pid, syscall.SIGKILL)
	}
	cmd.WaitDelay = 2 * time.Second

	err := cmd.Run()
	r.Stdout, r.Stderr = stdout.String(), stderr.String()
	r.Interrupted = ctx.Err() != nil
	r.TimedOut = !r.Interrupted && errors.Is(hctx.Err(), context.DeadlineExceeded)
	var exit *exec.ExitError
	switch {
	case err == nil:
	case errors.As(err, &exit):
		r.ExitCode = exit.ExitCode()
	default:
		r.ExitCode, r.Err = -1, err
	}
	return r
}

// permissionDecision reads the PermissionRequest hooks' answers as Claude
// Code does.
func permissionDecision(results []hookResult) (behavior, message string) {
	return decide(results, claudeAnswer)
}

// decide reads the PermissionRequest hooks' answers: a hook that exits 0 may
// print a decision as JSON, which answer reads, and one that exits 2 denies
// with its stderr as the message. A deny from any hook wins over an allow. A
// hook that timed out, was interrupted, failed or printed nothing has no
// answer; when no hook answers, behavior is "".
func decide(results []hookResult, answer func(stdout []byte) (behavior, message string)) (behavior, message string) {
	allowed := false
	for _, r := range results {
		if r.TimedOut || r.Interrupted || r.Err != nil {
			continue
		}
		switch r.ExitCode {
		case 0:
			switch b, m := answer([]byte(r.Stdout)); b {
			case "deny":
				return "deny", m
			case "allow":
				allowed = true
			}
		case 2:
			return "deny", strings.TrimSpace(r.Stderr)
		}
	}
	if allowed {
		return "allow", ""
	}
	return "", ""
}

// claudeAnswer reads one hook's output in Claude Code's shape. Output that
// isn't a PermissionRequest decision, or no output, is no answer.
func claudeAnswer(stdout []byte) (behavior, message string) {
	var o struct {
		HookSpecificOutput struct {
			HookEventName string `json:"hookEventName"`
			Decision      struct {
				Behavior string `json:"behavior"`
				Message  string `json:"message"`
			} `json:"decision"`
		} `json:"hookSpecificOutput"`
	}
	if json.Unmarshal(stdout, &o) != nil {
		return "", ""
	}
	if name := o.HookSpecificOutput.HookEventName; name != "" && name != "PermissionRequest" {
		return "", ""
	}
	return o.HookSpecificOutput.Decision.Behavior, o.HookSpecificOutput.Decision.Message
}
