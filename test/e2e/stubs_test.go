package e2e

import (
	"os"
	"regexp"
	"sort"
	"strings"
	"testing"
)

// The programs the suite puts on PATH in place of the developer's own: gh,
// which replays recorded output; claude, which answers the Claude driver's
// checks and runs test/fakeagent; ssh, which git reaches the test's bare
// remotes through; an editor, which notes what it was asked to open; and a
// terminal-notifier, osascript and lsappinfo that do nothing, so the suite
// never puts a notification on the developer's screen.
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

// claudeStub is claude for the suite. It answers the Claude driver's checks
// as an installed, logged-in Claude Code does, and otherwise runs
// test/fakeagent with the script for the worktree it starts in: a session
// in worktrees/<project>/<repo>/<branch> runs scripts/<project>/<repo>/<branch>.
func claudeStub(fakeagent, worktrees, scripts string) string {
	return `#!/bin/sh
# claude for Focus's end-to-end suite (test/e2e/stubs_test.go, claudeStub).
case "$1" in
--version) echo '2.1.999 (Claude Code)'; exit 0 ;;
auth) echo '{"loggedIn": true, "authMethod": "claude.ai"}'; exit 0 ;;
esac
dir=$(pwd -P)
FAKEAGENT_SCRIPT=` + shellQuote(scripts) + `/"${dir#` + shellQuote(worktrees) + `/}"
export FAKEAGENT_SCRIPT
exec ` + shellQuote(fakeagent) + ` "$@"
`
}

// codexStub is codex for the suite: installed and logged in, as far as Focus's
// checks go, so they never reach a Codex on the Mac running the tests. No test
// starts a session with it.
func codexStub() string {
	return `#!/bin/sh
# codex for Focus's end-to-end suite (test/e2e/stubs_test.go, codexStub).
case "$1" in
--version) echo 'codex-cli 0.179.0'; exit 0 ;;
login) echo 'Logged in using ChatGPT' >&2; exit 0 ;;
esac
echo "codex stub: unexpected: $*" >&2
exit 1
`
}

// editorStub is $EDITOR for the suite: it appends its arguments to log and
// exits at once, as an editor the developer saved and quit would.
func editorStub(log string) string {
	return `#!/bin/sh
printf '%s\n' "$*" >> ` + shellQuote(log) + `
`
}
