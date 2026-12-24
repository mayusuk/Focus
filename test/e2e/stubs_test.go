package e2e

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The programs the suite puts on PATH in place of the developer's own: gh,
// which replays recorded output; claude, which answers the Claude driver's
// checks and runs test/fakeagent; codex, which runs it in Codex mode; ssh,
// which git reaches the test's bare remotes through; an editor, which notes
// what it was asked to open; and a terminal-notifier, osascript and lsappinfo
// that note each call and answer as the test sets them, so the suite never
// puts a notification on the developer's screen or touches their windows.
// None needs tmux, so this file builds without -tags integration and its
// test runs everywhere.

// shellQuote quotes s for sh.
func shellQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// writeExec writes an executable file.
func writeExec(t *testing.T, path, content string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(content), 0o755); err != nil {
		t.Fatal(err)
	}
}

// ghKeyUnsafe is what a gh stub key can't hold.
var ghKeyUnsafe = regexp.MustCompile(`[^A-Za-z0-9._-]`)

// ghKey is the file name the gh stub replays for args: the command's words
// and positional arguments, with the values of --repo, --head and --job,
// and without the other flags or their values. So "pr list --repo acme/api
// --head pr-#7 --state all --limit 100 --json ..." is "pr_list_acme_api_pr-_7",
// and a recording doesn't change when Focus asks for another JSON field.
// ghStub computes the same key in sh.
func ghKey(args ...string) string {
	var words []string
	mode := ""
	for _, a := range args {
		switch mode {
		case "take":
			words = append(words, a)
			mode = ""
			continue
		case "skip":
			mode = ""
			continue
		}
		switch {
		case ghTakes[a]:
			mode = "take"
		case ghSkips[a]:
			mode = "skip"
		case strings.HasPrefix(a, "-"):
		default:
			words = append(words, a)
		}
	}
	return ghKeyUnsafe.ReplaceAllString(strings.Join(words, " "), "_")
}

// The gh flags whose values are part of the key, and those whose values are
// not.
var (
	ghTakes = map[string]bool{"--repo": true, "-R": true, "--head": true, "--job": true}
	ghSkips = map[string]bool{"--json": true, "--limit": true, "-L": true, "--state": true, "-s": true,
		"--color": true, "--hostname": true, "--jq": true, "-q": true, "--template": true, "-t": true}
)

// ghStub is gh for the suite, replaying the recordings in dir. For a key k
// (ghKey), it prints dir/k.out, then dir/k.err on stderr, and exits with the
// code in dir/k.exit, or 0. When dir/k.when exists, it names a bare
// repository and a ref, as "<git dir> <ref>": until the ref exists there,
// gh prints dir/k.else instead, as GitHub lists no pull request for a
// branch not yet pushed. Every call is appended to dir/calls.log, and one
// with no recording to dir/unknown.log; it fails.
func ghStub(dir string) string {
	takes, skips := flagCases(ghTakes), flagCases(ghSkips)
	return `#!/bin/sh
# gh for Focus's end-to-end suite: it replays recorded output by argument
# list (test/e2e/stubs_test.go, ghStub).
dir=` + shellQuote(dir) + `
printf '%s\n' "$*" >> "$dir/calls.log"
key=""
mode=""
for a in "$@"; do
	case "$mode" in
	take) key="$key $a"; mode=""; continue ;;
	skip) mode=""; continue ;;
	esac
	case "$a" in
	` + takes + `) mode=take ;;
	` + skips + `) mode=skip ;;
	-*) ;;
	*) key="$key $a" ;;
	esac
done
key=$(printf '%s' "${key# }" | tr -c 'A-Za-z0-9._-' '_')
f="$dir/$key"
if [ -f "$f.when" ]; then
	read -r gitdir ref < "$f.when"
	if ! git --git-dir="$gitdir" rev-parse --quiet --verify "$ref" >/dev/null 2>&1; then
		cat "$f.else"
		exit 0
	fi
fi
if [ ! -f "$f.out" ]; then
	printf '%s\n' "$*" >> "$dir/unknown.log"
	echo "gh stub: no recorded output for gh $* (key $key)" >&2
	exit 1
fi
cat "$f.out"
if [ -f "$f.err" ]; then cat "$f.err" >&2; fi
if [ -f "$f.exit" ]; then exit "$(cat "$f.exit")"; fi
exit 0
`
}

// flagCases joins flags into the pattern of a sh case.
func flagCases(flags map[string]bool) string {
	var out []string
	for f := range flags {
		out = append(out, f)
	}
	// Any order matches the same; sorted, the script reads the same each run.
	sort.Strings(out)
	return strings.Join(out, "|")
}

// sshStub is ssh for the suite's git, set as core.sshCommand with
// ssh.variant = simple, so git runs it as "ssh <host> <command>". A remote
// such as gh:acme/api.git is then the bare repository acme/api.git under
// remotes, reached with no network, while Focus reads owner/name from the
// remote's URL as it does from GitHub's.
func sshStub(remotes string) string {
	return `#!/bin/sh
# ssh for Focus's end-to-end suite (test/e2e/stubs_test.go, sshStub).
eval "cmd=\${$#}"
cd ` + shellQuote(remotes) + ` || exit 1
case "$cmd" in
git-upload-pack\ *|git-receive-pack\ *|git-upload-archive\ *)
	exec sh -c "git ${cmd#git-}" ;;
esac
echo "ssh stub: unexpected command: $cmd" >&2
exit 1
`
}

// outsideScriptEnv names the fake agent's script for a session started outside
// Focus, which has no worktree of Focus's to find it by.
const outsideScriptEnv = "FOCUS_E2E_SCRIPT"

// claudeStub is claude for the suite. It answers the Claude driver's checks
// as an installed, logged-in Claude Code does, and otherwise runs
// test/fakeagent with the script for the worktree it starts in: a session
// in worktrees/<project>/<repo>/<branch> runs scripts/<project>/<repo>/<branch>.
// A resumed one runs that name with .resumed after it, when there is one, so it
// doesn't replay the first run's. One the test starts outside Focus runs the
// script outsideScriptEnv names.
func claudeStub(fakeagent, worktrees, scripts string) string {
	return `#!/bin/sh
# claude for Focus's end-to-end suite (test/e2e/stubs_test.go, claudeStub).
case "$1" in
--version) echo '2.1.999 (Claude Code)'; exit 0 ;;
auth) echo '{"loggedIn": true, "authMethod": "claude.ai"}'; exit 0 ;;
esac
dir=$(pwd -P)
FAKEAGENT_SCRIPT=` + shellQuote(scripts) + `/"${dir#` + shellQuote(worktrees) + `/}"
if [ "$1" = --resume ] && [ -f "$FAKEAGENT_SCRIPT.resumed" ]; then
	FAKEAGENT_SCRIPT="$FAKEAGENT_SCRIPT.resumed"
fi
FAKEAGENT_SCRIPT="${` + outsideScriptEnv + `:-$FAKEAGENT_SCRIPT}"
export FAKEAGENT_SCRIPT
exec ` + shellQuote(fakeagent) + ` "$@"
`
}

// codexStub is codex for the suite: test/fakeagent in Codex mode, which also
// answers the Codex driver's checks as an installed, logged-in Codex does. It
// finds its script as claudeStub does.
func codexStub(fakeagent, worktrees, scripts string) string {
	return `#!/bin/sh
# codex for Focus's end-to-end suite (test/e2e/stubs_test.go, codexStub).
dir=$(pwd -P)
FAKEAGENT_SCRIPT=` + shellQuote(scripts) + `/"${dir#` + shellQuote(worktrees) + `/}"
if [ "$1" = resume ] && [ -f "$FAKEAGENT_SCRIPT.resumed" ]; then
	FAKEAGENT_SCRIPT="$FAKEAGENT_SCRIPT.resumed"
fi
FAKEAGENT_SCRIPT="${` + outsideScriptEnv + `:-$FAKEAGENT_SCRIPT}"
export FAKEAGENT_SCRIPT
exec ` + shellQuote(fakeagent) + ` --agent codex "$@"
`
}

// recorder is a stub on PATH that notes each call's arguments and answers as
// the test sets it. It keeps its files in dir, named after the program.
type recorder struct{ dir, name string }

// What ends an argument, and a call, in a recorder's file: no title, question
// or script holds either.
const (
	argEnd  = "\x1f"
	callEnd = "\x1e"
)

// script is the stub's program. It appends the call to <name>.calls in one
// write, so calls made at once don't mix, then prints the answer set for its
// first argument, or else the one set for any call. With no answer set, it
// fails.
func (r recorder) script() string {
	return `#!/bin/sh
# ` + r.name + ` for Focus's end-to-end suite (test/e2e/stubs_test.go, recorder).
base=` + shellQuote(filepath.Join(r.dir, r.name)) + `
arg_end=$(printf '\037')
call_end=$(printf '\036')
call=""
for a in "$@"; do call="$call$a$arg_end"; done
printf '%s' "$call$call_end" >> "$base.calls"
answer="$base"
if [ -n "$1" ] && [ -f "$base.$1.out" ]; then answer="$base.$1"; fi
if [ ! -f "$answer.out" ]; then
	echo "` + r.name + ` stub: the test set no answer" >&2
	exit 1
fi
cat "$answer.out"
if [ -f "$answer.exit" ]; then exit "$(cat "$answer.exit")"; fi
exit 0
`
}

// answers makes the stub print out and exit with code, for calls whose first
// argument is first, or for any other call when first is empty.
func (r recorder) answers(t *testing.T, first, out string, code int) {
	t.Helper()
	base := filepath.Join(r.dir, r.name)
	if first != "" {
		base += "." + first
	}
	// The answer counts once its .out exists, so that comes last.
	for _, f := range []struct{ ext, content string }{{".exit", strconv.Itoa(code)}, {".out", out}} {
		if err := os.WriteFile(base+f.ext, []byte(f.content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
}

// calls are the arguments of each call so far, oldest first.
func (r recorder) calls(t *testing.T) [][]string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(r.dir, r.name+".calls"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	records := strings.Split(string(b), callEnd)
	var out [][]string
	for _, rec := range records[:len(records)-1] { // nothing follows the last callEnd
		args := strings.Split(rec, argEnd)
		out = append(out, args[:len(args)-1])
	}
	return out
}

// lastArgs are the last argument of each call, which for osascript is what
// Focus passes to its script: the command to open, or the tty to raise.
func (r recorder) lastArgs(t *testing.T) []string {
	t.Helper()
	var out []string
	for _, args := range r.calls(t) {
		if len(args) > 0 {
			out = append(out, args[len(args)-1])
		}
	}
	return out
}

// notification is one that Focus posted through terminal-notifier.
type notification struct{ group, title, message, click string }

// notifications are those the terminal-notifier stub r was asked to post,
// oldest first. Its other calls, such as focus doctor's -version, are left
// out.
func (r recorder) notifications(t *testing.T) []notification {
	t.Helper()
	var out []notification
	for _, args := range r.calls(t) {
		vals := map[string]string{}
		for i := 0; i+1 < len(args); i += 2 {
			// terminal-notifier strips one leading backslash (internal/notify).
			vals[args[i]] = strings.TrimPrefix(args[i+1], `\`)
		}
		if _, ok := vals["-message"]; ok {
			out = append(out, notification{group: vals["-group"], title: vals["-title"], message: vals["-message"], click: vals["-execute"]})
		}
	}
	return out
}

// appInFront makes the lsappinfo stub r say which app is in front.
func appInFront(t *testing.T, r recorder, bundleID, name string) {
	t.Helper()
	r.answers(t, "front", "ASN:0x0-0x28028:\n", 0)
	r.answers(t, "info", fmt.Sprintf("\"CFBundleIdentifier\"=%q\n\"LSDisplayName\"=%q\n\"pid\"=1322\n", bundleID, name), 0)
}

// clickTimeout bounds the command a click runs.
const clickTimeout = 30 * time.Second

// runClick runs a notification's click command as terminal-notifier does,
// from launchd: through sh, in /, with none of the developer's environment.
// The one variable is the PATH launchd gives, with bin, the stubs' folder, in
// front, so the command can't reach the Mac's real osascript.
func runClick(t *testing.T, bin, command string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), clickTimeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, "/bin/sh", "-c", command)
	cmd.Dir = "/"
	cmd.Env = []string{"PATH=" + bin + ":/usr/bin:/bin:/usr/sbin:/sbin"}
	cmd.WaitDelay = time.Second
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("the click command %q: %v\n%s", command, err, out)
	}
}

// editorStub is $EDITOR for the suite: it appends its arguments to log and
// exits at once, as an editor the developer saved and quit would.
func editorStub(log string) string {
	return `#!/bin/sh
printf '%s\n' "$*" >> ` + shellQuote(log) + `
`
}

// lineEditorStub is an $EDITOR that edits as a developer would: it puts text
// on a line of its own under the line it is asked to open the file at, or at
// the end without one, saves and quits. It takes vim's arguments: "+12" is the
// line, and with "-R", read-only, it changes nothing. It appends its arguments
// to log, and "refused" when the file couldn't be written.
func lineEditorStub(log, text string) string {
	return `#!/bin/sh
# An editor for Focus's end-to-end suite (test/e2e/stubs_test.go, lineEditorStub).
log=` + shellQuote(log) + `
printf '%s\n' "$*" >> "$log"
line=0
for a in "$@"; do
	case "$a" in
	-R) exit 0 ;;
	+*) line=${a#+} ;;
	esac
	file=$a
done
new=$(TEXT=` + shellQuote(text) + ` awk -v at="$line" '
	{ print }
	NR == at { print ENVIRON["TEXT"]; put = 1 }
	END { if (!put) print ENVIRON["TEXT"] }' "$file")
if ! { printf '%s\n' "$new" > "$file"; } 2>/dev/null; then
	printf 'refused\n' >> "$log"
fi
`
}
