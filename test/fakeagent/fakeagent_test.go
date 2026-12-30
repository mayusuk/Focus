package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	agentpkg "github.com/mayusuk/focus/internal/agent"
	"github.com/mayusuk/focus/internal/agent/claude"
	"github.com/mayusuk/focus/internal/agent/codex"
)

// The test binary plays three parts. Run with asAgentEnv set, it is the
// fake agent. Run as "<binary> hook claude" or "hook codex", the commands
// Focus's installed hooks run, it is the recording hook. Run as "<binary> done", it stands in
// for `focus done`. The hook and focus done check their arguments first,
// since they inherit the agent's environment.
const (
	asAgentEnv = "FAKEAGENT_TEST_AS_AGENT"
	// recordEnv is the directory where the hook and focus done write what
	// they were given, one file per call.
	recordEnv = "FAKEAGENT_TEST_RECORD"
	// permissionEnv says how the hook answers a PermissionRequest: allow,
	// deny:<message>, sleep:<seconds>, or nothing.
	permissionEnv = "FAKEAGENT_TEST_PERMISSION"
	markEnv       = "FAKEAGENT_TEST_MARK"
)

func TestMain(m *testing.M) {
	switch {
	case len(os.Args) == 3 && os.Args[1] == "hook" && (os.Args[2] == "claude" || os.Args[2] == "codex"):
		os.Exit(hookMain())
	case len(os.Args) == 2 && os.Args[1] == "done" && os.Getenv(recordEnv) != "":
		os.Exit(writeRecord(record{Args: os.Args[1:]}))
	case os.Getenv(asAgentEnv) == "1":
		os.Exit(run(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// record is one hook or focus done call.
type record struct {
	Args    []string          `json:"args"`
	Payload json.RawMessage   `json:"payload,omitempty"`
	Env     map[string]string `json:"env"`
	Cwd     string            `json:"cwd"`
	PID     int               `json:"pid"`
}

func (r record) event() string {
	if r.Payload == nil {
		return "focus " + strings.Join(r.Args, " ")
	}
	var p struct {
		Event string `json:"hook_event_name"`
	}
	_ = json.Unmarshal(r.Payload, &p)
	return p.Event
}

func (r record) field(name string) any {
	var m map[string]any
	_ = json.Unmarshal(r.Payload, &m)
	return m[name]
}

func writeRecord(r record) int {
	dir := os.Getenv(recordEnv)
	r.Env = map[string]string{}
	for _, k := range []string{"FOCUS_SESSION", markEnv, "CLAUDE_PROJECT_DIR"} {
		r.Env[k] = os.Getenv(k)
	}
	r.Cwd, _ = os.Getwd()
	r.PID = os.Getpid()
	b, err := json.Marshal(r)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	// Write a hidden file, then link it to the next free number, so a
	// reader never sees half a record.
	tmp := filepath.Join(dir, fmt.Sprintf(".tmp-%d", r.PID))
	if err := os.WriteFile(tmp, b, 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	defer os.Remove(tmp)
	for n := 0; ; n++ {
		err := os.Link(tmp, filepath.Join(dir, fmt.Sprintf("%04d.json", n)))
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		return 0
	}
}

// hookMain records the call, and answers a PermissionRequest as
// permissionEnv says, printing what Focus's driver prints.
func hookMain() int {
	payload, err := io.ReadAll(os.Stdin)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	r := record{Args: os.Args[1:], Payload: payload}
	if code := writeRecord(r); code != 0 {
		return code
	}
	if r.event() != "PermissionRequest" {
		return 0
	}
	var d agentpkg.AgentDriver = &claude.Driver{}
	if os.Args[2] == "codex" {
		d = &codex.Driver{}
	}
	mode := os.Getenv(permissionEnv)
	switch {
	case mode == "allow":
		os.Stdout.Write(d.PermissionAnswer(true, ""))
	case strings.HasPrefix(mode, "deny:"):
		os.Stdout.Write(d.PermissionAnswer(false, strings.TrimPrefix(mode, "deny:")))
	case strings.HasPrefix(mode, "sleep:"):
		secs, _ := strconv.Atoi(strings.TrimPrefix(mode, "sleep:"))
		time.Sleep(time.Duration(secs) * time.Second)
		os.Stdout.Write(d.PermissionAnswer(true, ""))
	}
	return 0
}

// syncBuffer is a bytes.Buffer safe for a writer and a reader at once.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// fixture is one fake agent run's directories and environment.
type fixture struct {
	t        *testing.T
	exe      string
	home     string
	cwd      string
	records  string
	script   string
	settings string // where the hooks are written; $HOME/.claude/settings.json by default
	env      []string
}

func newFixture(t *testing.T, script string) *fixture {
	t.Helper()
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	f := &fixture{
		t:       t,
		exe:     exe,
		home:    filepath.Join(root, "home"),
		cwd:     filepath.Join(root, "work"),
		records: filepath.Join(root, "records"),
		script:  filepath.Join(root, "script.txt"),
	}
	f.settings = filepath.Join(f.home, ".claude", "settings.json")
	for _, d := range []string{f.home, f.cwd, f.records} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(f.script, []byte(script), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, kv := range os.Environ() {
		k, _, _ := strings.Cut(kv, "=")
		if k == "HOME" || k == "CLAUDE_CONFIG_DIR" || k == "FOCUS_SESSION" || k == "GORACE" ||
			strings.HasPrefix(k, "FAKEAGENT_") || strings.HasPrefix(k, "GIT_") {
			continue
		}
		f.env = append(f.env, kv)
	}
	// Under -race, every run of the test binary would otherwise sleep a
	// second at exit, and each hook call is one.
	gorace := "atexit_sleep_ms=0"
	if v := os.Getenv("GORACE"); v != "" {
		gorace = v + " " + gorace
	}
	f.env = append(f.env,
		"GORACE="+gorace,
		"HOME="+f.home,
		"GIT_CONFIG_NOSYSTEM=1",
		"FAKEAGENT_SCRIPT="+f.script,
		"FAKEAGENT_FOCUS="+exe,
		asAgentEnv+"=1",
		recordEnv+"="+f.records,
		"FOCUS_SESSION=fs-1",
		markEnv+"=passed-through",
	)
	return f
}

// installHooks writes Focus's hooks, as `focus hooks install` writes them,
// with the test binary as focus, and lets edit change them first.
func (f *fixture) installHooks(edit func(map[string]any)) {
	f.t.Helper()
	b, _, err := claude.InstallHooks(nil, f.settings, f.exe)
	if err != nil {
		f.t.Fatal(err)
	}
	if edit != nil {
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			f.t.Fatal(err)
		}
		edit(m)
		if b, err = json.Marshal(m); err != nil {
			f.t.Fatal(err)
		}
	}
	if err := os.MkdirAll(filepath.Dir(f.settings), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(f.settings, b, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) setenv(kv ...string) { f.env = append(f.env, kv...) }

// proc is a running fake agent.
type proc struct {
	t      *testing.T
	cmd    *exec.Cmd
	stdin  io.WriteCloser
	stdout *syncBuffer
	stderr *syncBuffer
	done   chan struct{}
	err    error
}

func (f *fixture) start(args ...string) *proc {
	f.t.Helper()
	p := &proc{t: f.t, stdout: &syncBuffer{}, stderr: &syncBuffer{}, done: make(chan struct{})}
	p.cmd = exec.Command(f.exe, args...)
	p.cmd.Dir = f.cwd
	p.cmd.Env = f.env
	p.cmd.Stdout, p.cmd.Stderr = p.stdout, p.stderr
	var err error
	if p.stdin, err = p.cmd.StdinPipe(); err != nil {
		f.t.Fatal(err)
	}
	if err := p.cmd.Start(); err != nil {
		f.t.Fatal(err)
	}
	go func() {
		p.err = p.cmd.Wait()
		close(p.done)
	}()
	f.t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.done
	})
	return p
}

// run starts the fake agent, types input, closes its input and waits. With no
// input it writes nothing: the agent may have exited already, and macOS then
// refuses even an empty write.
func (f *fixture) run(input string, args ...string) *proc {
	f.t.Helper()
	p := f.start(args...)
	if input != "" {
		p.typeLines(input)
	}
	_ = p.stdin.Close()
	p.wait()
	return p
}

func (p *proc) typeLines(s string) {
	p.t.Helper()
	if _, err := io.WriteString(p.stdin, s); err != nil {
		p.t.Fatal(err)
	}
}

// wait waits for the agent to exit and returns its exit code.
func (p *proc) wait() int {
	p.t.Helper()
	select {
	case <-p.done:
	case <-time.After(30 * time.Second):
		p.t.Fatalf("the fake agent didn't exit\nstdout:\n%s\nstderr:\n%s", p.stdout, p.stderr)
	}
	var exit *exec.ExitError
	if errors.As(p.err, &exit) {
		return exit.ExitCode()
	}
	if p.err != nil {
		p.t.Fatal(p.err)
	}
	return 0
}

// waitFor waits for a line of output.
func (p *proc) waitFor(line string) {
	p.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for !slices.Contains(p.lines(), line) {
		if time.Now().After(deadline) {
			p.t.Fatalf("no line %q in the output:\n%s\nstderr:\n%s", line, p.stdout, p.stderr)
		}
		time.Sleep(10 * time.Millisecond)
	}
}

func (p *proc) lines() []string {
	return strings.Split(strings.TrimRight(p.stdout.String(), "\n"), "\n")
}

// records reads the calls the hooks and focus done saw, in order.
func (f *fixture) readRecords() []record {
	f.t.Helper()
	entries, err := os.ReadDir(f.records)
	if err != nil {
		f.t.Fatal(err)
	}
	var out []record
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".") {
			continue
		}
		b, err := os.ReadFile(filepath.Join(f.records, e.Name()))
		if err != nil {
			f.t.Fatal(err)
		}
		var r record
		if err := json.Unmarshal(b, &r); err != nil {
			f.t.Fatal(err)
		}
		out = append(out, r)
	}
	return out
}

func events(rs []record) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.event())
	}
	return out
}

func git(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.name=T", "-c", "user.email=t@example.invalid"}, args...)...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL="+os.DevNull)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

// TestScriptStepsFireHooks runs a script with every step but crash, and
// checks each hook call's event, payload and environment, in order.
func TestScriptStepsFireHooks(t *testing.T) {
	f := newFixture(t, `# every step that goes on
prompt
tool Bash
ask Which database should I use?
wait
permission Write
limit rate_limit
commit
push
done
sleep 10
exit
`)
	f.installHooks(nil)
	f.setenv(permissionEnv + "=allow")
	remote := filepath.Join(filepath.Dir(f.cwd), "remote.git")
	git(t, filepath.Dir(f.cwd), "init", "--bare", "-b", "main", remote)
	git(t, f.cwd, "init", "-b", "main")
	git(t, f.cwd, "commit", "--allow-empty", "-m", "initial")
	git(t, f.cwd, "remote", "add", "origin", remote)

	const sid = "8d1f2a6e-3c4b-4f0a-9a57-0c2f1e7b9d10"
	p := f.run("use the test one\n", "--session-id", sid, "--model", "opus", "--", "Fix the bug")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, p.stdout, p.stderr)
	}

	wantLines := []string{
		"fake agent: session " + sid + ", model opus",
		"prompt: Fix the bug",
		"tool: Bash",
		"Which database should I use?",
		"prompt: use the test one",
		"permission: Write",
		"approved",
		"limit: rate_limit",
		"commit",
		"commit: ok",
		"push",
		"push: ok",
		"done",
		"done: ok",
		"sleep: 10ms",
		"exit",
	}
	if got := p.lines(); !slices.Equal(got, wantLines) {
		t.Errorf("output:\n got %q\nwant %q", got, wantLines)
	}

	rs := f.readRecords()
	wantEvents := []string{
		"UserPromptSubmit",
		"PreToolUse", "PostToolUse",
		"Stop",
		"UserPromptSubmit",
		"PermissionRequest",
		"StopFailure",
		"PreToolUse", "PostToolUse", // commit
		"PreToolUse", "PostToolUse", // push
		"PreToolUse", "focus done", "PostToolUse",
		"SessionEnd",
	}
	if got := events(rs); !slices.Equal(got, wantEvents) {
		t.Fatalf("events:\n got %q\nwant %q", got, wantEvents)
	}

	for i, r := range rs {
		wantEnv := map[string]string{"FOCUS_SESSION": "fs-1", markEnv: "passed-through", "CLAUDE_PROJECT_DIR": f.cwd}
		if r.Payload == nil { // focus done is a Bash command, not a hook
			wantEnv["CLAUDE_PROJECT_DIR"] = ""
		}
		for k, v := range wantEnv {
			if r.Env[k] != v {
				t.Errorf("call %d (%s): %s = %q, want %q", i, r.event(), k, r.Env[k], v)
			}
		}
		if r.Cwd != f.cwd {
			t.Errorf("call %d (%s): cwd %q, want %q", i, r.event(), r.Cwd, f.cwd)
		}
		if r.Payload == nil {
			continue
		}
		e, err := claude.ParseHook("", r.Payload)
		if err != nil {
			t.Errorf("call %d (%s): ParseHook: %v", i, r.event(), err)
			continue
		}
		if e.AgentSessionID != sid || e.Cwd != f.cwd {
			t.Errorf("call %d (%s): session %q cwd %q", i, r.event(), e.AgentSessionID, e.Cwd)
		}
		wantTranscript := filepath.Join(f.home, ".claude", "projects", nonAlnum.ReplaceAllString(f.cwd, "-"), sid+".jsonl")
		if e.TranscriptPath != wantTranscript {
			t.Errorf("call %d (%s): transcript_path %q, want %q", i, r.event(), e.TranscriptPath, wantTranscript)
		}
	}

	field := func(i int, name string) any { return rs[i].field(name) }
	check := func(i int, name string, want any) {
		t.Helper()
		if got := field(i, name); got != want {
			t.Errorf("call %d (%s): %s = %v, want %v", i, rs[i].event(), name, got, want)
		}
	}
	check(0, "prompt", "Fix the bug")
	check(1, "tool_name", "Bash")
	check(1, "prompt_id", field(0, "prompt_id"))
	check(2, "tool_name", "Bash")
	check(2, "tool_use_id", field(1, "tool_use_id"))
	check(3, "last_assistant_message", "Which database should I use?")
	check(4, "prompt", "use the test one")
	if field(4, "prompt_id") == field(0, "prompt_id") {
		t.Errorf("the second prompt has the first one's prompt_id")
	}
	check(5, "tool_name", "Write")
	check(6, "error", "rate_limit")
	check(6, "last_assistant_message", "API Error: Rate limit reached")
	for i, want := range map[int]string{7: "git commit", 9: "git push --set-upstream origin HEAD", 11: f.exe + " done"} {
		cmd, _ := field(i, "tool_input").(map[string]any)["command"].(string)
		if !strings.Contains(cmd, want) {
			t.Errorf("call %d: Bash command %q, want it to contain %q", i, cmd, want)
		}
		check(i+1+boolInt(i == 11), "tool_use_id", field(i, "tool_use_id"))
	}
	check(14, "reason", "prompt_input_exit")

	if got := git(t, remote, "log", "-1", "--format=%s", "main"); got != "fake agent commit 1" {
		t.Errorf("the remote's main is at %q, want the fake agent's commit", got)
	}
	if b, err := os.ReadFile(filepath.Join(f.cwd, "fakeagent.txt")); err != nil || string(b) != "commit 1\n" {
		t.Errorf("fakeagent.txt = %q, %v", b, err)
	}
}

// TestCommitsOfTwoSessionsDiffer: two sessions that make the same change on
// the same base in the same second make two commits. With one hash, pushing
// one session's branch would put the other's commit on the remote too.
func TestCommitsOfTwoSessionsDiffer(t *testing.T) {
	for _, agent := range []string{"claude", "codex"} {
		t.Run(agent, func(t *testing.T) {
			f := newFixture(t, "commit\nexit\n")
			git(t, f.cwd, "init", "-b", "main")
			git(t, f.cwd, "commit", "--allow-empty", "-m", "initial")
			base := git(t, f.cwd, "rev-parse", "HEAD")
			const date = "2026-12-01T10:00:00+00:00"
			f.setenv("CODEX_HOME=", "GIT_AUTHOR_DATE="+date, "GIT_COMMITTER_DATE="+date)

			var heads, trees []string
			for _, branch := range []string{"one", "two"} {
				git(t, f.cwd, "checkout", "-b", branch, base)
				p := f.run("", "--agent", agent)
				if code := p.wait(); code != 0 || !slices.Contains(p.lines(), "commit: ok") {
					t.Fatalf("exit code %d\nstdout:\n%s\nstderr:\n%s", code, p.stdout, p.stderr)
				}
				if got := git(t, f.cwd, "log", "-1", "--format=%P %at %ct"); got != base+" 1796119200 1796119200" {
					t.Fatalf("%s's parent and dates are %q, want base %s at %s", branch, got, base, date)
				}
				heads = append(heads, git(t, f.cwd, "rev-parse", "HEAD"))
				trees = append(trees, git(t, f.cwd, "rev-parse", "HEAD^{tree}"))
			}
			if trees[0] != trees[1] {
				t.Fatalf("the sessions' changes differ: trees %v", trees)
			}
			if heads[0] == heads[1] {
				t.Errorf("both sessions made commit %s", heads[0])
			}
		})
	}
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

// TestPermissionAnswers checks the fake agent acts on the PermissionRequest
// hook's allow or deny, and shows its own dialog when the hook prints
// nothing.
func TestPermissionAnswers(t *testing.T) {
	for _, tc := range []struct {
		name  string
		mode  string
		input string
		want  []string
	}{
		{"allow", "allow", "", []string{"permission: Bash", "approved"}},
		{"deny", "deny:Use the test database, not production.", "",
			[]string{"permission: Bash", "denied (Use the test database, not production.)"}},
		{"no answer, approved in the dialog", "", "y\n",
			[]string{"permission: Bash", "Allow Bash? (y/n)", "approved"}},
		{"no answer, denied in the dialog", "", "maybe\nn\n",
			[]string{"permission: Bash", "Allow Bash? (y/n)", "Answer y or n.", "denied"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, "permission Bash\n")
			f.installHooks(nil)
			f.setenv(permissionEnv + "=" + tc.mode)
			p := f.run(tc.input, "--session-id", "s1", "--", "go")
			if code := p.wait(); code != 0 {
				t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
			}
			want := append([]string{"fake agent: session s1, model default"}, tc.want...)
			want = append(want, "idle")
			if got := p.lines(); !slices.Equal(got, want) {
				t.Errorf("output:\n got %q\nwant %q", got, want)
			}
			rs := f.readRecords()
			if got := events(rs); !slices.Equal(got, []string{"PermissionRequest"}) {
				t.Fatalf("events %q, want one PermissionRequest", got)
			}
			if got := rs[0].field("tool_name"); got != "Bash" {
				t.Errorf("tool_name %v", got)
			}
			if got := rs[0].field("permission_suggestions"); got == nil {
				t.Errorf("a Bash request has no permission_suggestions")
			}
		})
	}
}

// TestHookTimeout checks a PermissionRequest hook that runs past its
// timeout is killed, and the fake agent shows its own dialog.
func TestHookTimeout(t *testing.T) {
	f := newFixture(t, "permission Write\n")
	f.installHooks(func(settings map[string]any) {
		group := settings["hooks"].(map[string]any)["PermissionRequest"].([]any)[0].(map[string]any)
		group["hooks"].([]any)[0].(map[string]any)["timeout"] = 1
	})
	f.setenv(permissionEnv + "=sleep:60")

	start := time.Now()
	p := f.start("--session-id", "s1", "--", "go")
	p.waitFor("Allow Write? (y/n)")
	if took := time.Since(start); took > 15*time.Second {
		t.Errorf("the dialog took %s; the hook's timeout is 1s", took)
	}
	if !slices.Contains(p.lines(), "hook PermissionRequest: timed out after 1s") {
		t.Errorf("no timeout line in the output:\n%s", p.stdout)
	}
	if slices.Contains(p.lines(), "approved") {
		t.Fatalf("approved before the dialog was answered:\n%s", p.stdout)
	}

	rs := f.readRecords()
	if len(rs) != 1 {
		t.Fatalf("%d hook calls, want 1", len(rs))
	}
	deadline := time.Now().Add(10 * time.Second)
	for syscall.Kill(rs[0].PID, 0) == nil {
		if time.Now().After(deadline) {
			t.Fatalf("the timed-out hook, pid %d, is still running", rs[0].PID)
		}
		time.Sleep(20 * time.Millisecond)
	}

	p.typeLines("y\n")
	p.waitFor("approved")
	_ = p.stdin.Close()
	if code := p.wait(); code != 0 {
		t.Errorf("exit code %d", code)
	}
}

func TestMalformedScriptFailsWithLine(t *testing.T) {
	f := newFixture(t, "prompt\n\n# fine so far\nlimit sleepy\nexit\n")
	f.installHooks(nil)
	p := f.run("", "--session-id", "s1", "--", "go")
	if code := p.wait(); code != 2 {
		t.Errorf("exit code %d, want 2", code)
	}
	want := fmt.Sprintf("fakeagent: %s:4: unknown limit kind %q", f.script, "sleepy")
	if !strings.HasPrefix(p.stderr.String(), want) {
		t.Errorf("stderr %q, want it to start %q", p.stderr, want)
	}
	if p.stdout.String() != "" {
		t.Errorf("stdout %q, want nothing", p.stdout)
	}
	if rs := f.readRecords(); len(rs) != 0 {
		t.Errorf("hooks ran: %q", events(rs))
	}
}

func TestMissingScript(t *testing.T) {
	f := newFixture(t, "")
	f.setenv("FAKEAGENT_SCRIPT=")
	p := f.run("", "--", "go")
	if code := p.wait(); code != 2 || !strings.Contains(p.stderr.String(), "FAKEAGENT_SCRIPT is not set") {
		t.Errorf("exit code %d, stderr %q", code, p.stderr)
	}
}

func TestMalformedSettingsFail(t *testing.T) {
	f := newFixture(t, "prompt\n")
	if err := os.MkdirAll(filepath.Dir(f.settings), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f.settings, []byte(`{"hooks": [`), 0o644); err != nil {
		t.Fatal(err)
	}
	p := f.run("", "--", "go")
	if code := p.wait(); code != 2 || !strings.Contains(p.stderr.String(), f.settings) {
		t.Errorf("exit code %d, stderr %q", code, p.stderr)
	}
}

func TestCrashExitsWithoutSessionEnd(t *testing.T) {
	f := newFixture(t, "prompt\ncrash 3\nexit\n")
	f.installHooks(nil)
	p := f.run("", "--session-id", "s1", "--", "go")
	if code := p.wait(); code != 3 {
		t.Errorf("exit code %d, want 3", code)
	}
	if got := p.lines(); !slices.Contains(got, "crash: exit 3") || slices.Contains(got, "exit") {
		t.Errorf("output %q", got)
	}
	if got := events(f.readRecords()); !slices.Equal(got, []string{"UserPromptSubmit"}) {
		t.Errorf("events %q, want only UserPromptSubmit", got)
	}
}

// TestSIGINT checks a SIGINT is counted, interrupts the running step and
// fires Notification idle_prompt, and that the script goes on; one at the
// prompt after the script is only counted.
func TestSIGINT(t *testing.T) {
	f := newFixture(t, "prompt\nsleep 60000\nask after the sleep\n")
	f.installHooks(nil)
	p := f.start("--session-id", "s1", "--", "go")
	p.waitFor("sleep: 60000ms")
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	p.waitFor("idle")
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	p.waitFor("SIGINT 2")
	_ = p.stdin.Close()
	if code := p.wait(); code != 0 {
		t.Errorf("exit code %d", code)
	}

	want := []string{
		"fake agent: session s1, model default",
		"prompt: go",
		"sleep: 60000ms",
		"SIGINT 1",
		"interrupted",
		"after the sleep",
		"idle",
		"SIGINT 2",
	}
	if got := p.lines(); !slices.Equal(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
	rs := f.readRecords()
	if got, want := events(rs), []string{"UserPromptSubmit", "Notification", "Stop"}; !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
	if got := rs[1].field("notification_type"); got != "idle_prompt" {
		t.Errorf("notification_type %v, want idle_prompt", got)
	}
}

// TestSIGINTDuringHookReleasesIt checks an interrupt while a
// PermissionRequest hook runs ends the hook and shows no dialog.
func TestSIGINTDuringHook(t *testing.T) {
	f := newFixture(t, "permission Bash\n")
	f.installHooks(nil)
	f.setenv(permissionEnv + "=sleep:60")
	p := f.start("--session-id", "s1", "--", "go")
	p.waitFor("permission: Bash")
	deadline := time.Now().Add(10 * time.Second)
	for len(f.readRecords()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("the hook never ran")
		}
		time.Sleep(10 * time.Millisecond)
	}
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	p.waitFor("idle")
	_ = p.stdin.Close()
	p.wait()
	want := []string{"fake agent: session s1, model default", "permission: Bash", "SIGINT 1", "interrupted", "idle"}
	if got := p.lines(); !slices.Equal(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
	if got := events(f.readRecords()); !slices.Equal(got, []string{"PermissionRequest", "Notification"}) {
		t.Errorf("events %q", got)
	}
}

// TestResumeAndIdlePrompts checks a resumed session's prompt step waits for
// a typed line, and that lines typed after the script make whole turns.
func TestResumeAndIdlePrompts(t *testing.T) {
	f := newFixture(t, "prompt\n")
	f.settings = filepath.Join(filepath.Dir(f.home), "elsewhere.json")
	f.setenv("FAKEAGENT_SETTINGS=" + f.settings)
	f.installHooks(nil)
	p := f.run("hello\nand more\n", "--resume", "s9", "--model", "sonnet")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
	}
	want := []string{
		"fake agent: resumed session s9, model sonnet",
		"prompt: hello",
		"idle",
		"prompt: and more",
		"You said: and more",
	}
	if got := p.lines(); !slices.Equal(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
	rs := f.readRecords()
	if got, want := events(rs), []string{"UserPromptSubmit", "UserPromptSubmit", "Stop"}; !slices.Equal(got, want) {
		t.Fatalf("events %q, want %q", got, want)
	}
	if rs[0].field("prompt") != "hello" || rs[1].field("prompt") != "and more" || rs[0].field("session_id") != "s9" {
		t.Errorf("payloads %s %s", rs[0].Payload, rs[1].Payload)
	}
}

// TestNoSettingsNoHooks checks a missing settings file means no hooks.
func TestNoSettingsNoHooks(t *testing.T) {
	f := newFixture(t, "prompt\nask Done?\nexit\n")
	p := f.run("", "--session-id", "s1", "--", "go")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
	}
	if rs := f.readRecords(); len(rs) != 0 {
		t.Errorf("hooks ran: %q", events(rs))
	}
}

// TestMatcherIgnoredOnEventsWithout checks that Focus's UserPromptSubmit
// and Stop hooks still run when a hand-written settings file gives them a
// matcher, since Claude Code ignores the matcher on events that take none.
func TestMatcherIgnoredOnEventsWithout(t *testing.T) {
	f := newFixture(t, "prompt\nask Done?\n")
	f.installHooks(func(settings map[string]any) {
		hooks := settings["hooks"].(map[string]any)
		for _, event := range []string{"UserPromptSubmit", "Stop"} {
			groups, _ := hooks[event].([]any)
			if len(groups) == 0 {
				t.Fatalf("InstallHooks wrote no %s hook", event)
			}
			for _, g := range groups {
				g.(map[string]any)["matcher"] = "Bash"
			}
		}
	})
	p := f.run("", "--", "go")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
	}
	if got, want := events(f.readRecords()), []string{"UserPromptSubmit", "Stop"}; !slices.Equal(got, want) {
		t.Errorf("events %q, want %q", got, want)
	}
}

// TestFailingHookIsShown checks a hook that exits non-zero is printed and
// doesn't stop the script.
func TestFailingHookIsShown(t *testing.T) {
	f := newFixture(t, "ask Done?\n")
	f.installHooks(func(settings map[string]any) {
		settings["hooks"] = map[string]any{"Stop": []any{map[string]any{
			"hooks": []any{map[string]any{"type": "command", "command": "echo broken >&2; exit 1"}},
		}}}
	})
	p := f.run("", "--", "go")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d", code)
	}
	if !slices.Contains(p.lines(), "hook Stop: exit 1: broken") {
		t.Errorf("output %q", p.lines())
	}
}

// TestResumeWithAPrompt checks the first prompt step takes the prompt given
// with a resume, and the next one a typed line.
func TestResumeWithAPrompt(t *testing.T) {
	f := newFixture(t, "prompt\nprompt\nexit\n")
	p := f.run("typed\n", "--resume", "s9", "--", "- go on")
	if code := p.wait(); code != 0 {
		t.Fatalf("exit code %d\nstderr:\n%s", code, p.stderr)
	}
	want := []string{"fake agent: resumed session s9, model default", "prompt: - go on", "prompt: typed", "exit"}
	if got := p.lines(); !slices.Equal(got, want) {
		t.Errorf("output:\n got %q\nwant %q", got, want)
	}
}
