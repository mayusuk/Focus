#!/usr/bin/env bash
# Records the git diffs in this folder from a scratch repository, so they can
# be made again with a newer git. The parser's golden files are then updated
# with: go test ./internal/diff -run Golden -update
#
# usage: internal/diff/testdata/record.sh [SCRATCH_PARENT]
#
# The scratch repository goes in a new folder under SCRATCH_PARENT, or under
# $TMPDIR when none is given.
#
# merge-base.diff is what Workspaces.Diff runs in a session's worktree:
# `git diff --merge-base main` with colour and external diff tools off and
# rename and copy detection on, after main has moved on and with uncommitted
# work in the worktree. gh-pr-24.diff is `gh pr diff 24` on this repository,
# recorded by hand; it is not remade here.
set -euo pipefail
out="$(cd "$(dirname "$0")" && pwd)"
work="$(mktemp -d "${1:-${TMPDIR:-/tmp}}/focus-diff.XXXXXX")"
trap 'rm -rf "$work"' EXIT

# Nothing from the developer's own git config may change the output.
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1
export GIT_AUTHOR_NAME=focus GIT_AUTHOR_EMAIL=focus@example.com
export GIT_COMMITTER_NAME=focus GIT_COMMITTER_EMAIL=focus@example.com
export GIT_AUTHOR_DATE=2026-12-19T00:00:00Z GIT_COMMITTER_DATE=2026-12-19T00:00:00Z

cd "$work"
git init -q -b main

lines() { # lines PREFIX FROM TO prints "PREFIX n" for each n
	local n
	for ((n = $2; n <= $3; n++)); do printf '%s %d\n' "$1" "$n"; done
}

# A file edited in three places: line 1, the middle, and its last line, which
# loses its trailing newline.
lines line 1 40 >multi.txt
lines rename 1 20 >rename-same.txt
lines moved 1 20 >rename-edit.txt
lines source 1 20 >copy-source.txt
printf '#!/bin/sh\necho mode\n' >mode.sh
lines gone 1 5 >deleted.txt
printf 'GIF89a\000\001\002binary\000' >image.bin
printf 'one\ntwo\n' >'with space.txt'
printf 'x\n' >"$(printf 'tab\tquote".txt')"
printf 'first\r\nsecond\r\nthird\r\n' >crlf.txt
git add -A
git commit -qm base

git switch -q -c feature
{
	echo 'line 1 changed'
	lines line 2 19
	echo 'inserted in the middle'
	lines line 20 39
	printf 'line 40 without a newline'
} >multi.txt
git mv rename-same.txt renamed-same.txt
git mv rename-edit.txt renamed-edit.txt
lines moved 1 19 >renamed-edit.txt
echo 'moved 20 edited' >>renamed-edit.txt
cp copy-source.txt copied.txt
lines source 1 19 >copy-edited.txt
echo 'source 20 edited' >>copy-edited.txt
chmod +x mode.sh
git rm -q deleted.txt
printf 'GIF89a\000\001\002changed\000' >image.bin
printf 'PNG\000new\000' >new.bin
: >empty.txt
git add -A
git commit -qm feature

# Uncommitted work is part of the session's diff too.
printf 'one\nthree\n' >'with space.txt'
chmod +x 'with space.txt' # a mode change with a content change
printf 'y' >"$(printf 'tab\tquote".txt')"
printf 'first\r\nsecond changed\r\nthird\r\n' >crlf.txt
printf 'café\n' >'naïve.txt'
git add -N 'naïve.txt'

# main moves on; the merge-base diff must not show this.
git switch -q main
echo 'only on main' >main-only.txt
git add main-only.txt
git commit -qm 'main moves on'
git switch -q feature

git diff --merge-base main --no-color --no-ext-diff -M -C --find-copies-harder >"$out/merge-base.diff"
# A session that has changed nothing yet.
git diff --merge-base main --no-color --no-ext-diff -M -C --find-copies-harder main >"$out/empty.diff"
echo "recorded merge-base.diff and empty.diff in $out"
