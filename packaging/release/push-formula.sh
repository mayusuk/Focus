#!/usr/bin/env bash
# Commits a rendered formula to the Homebrew tap, as Formula/focus.rb. When the
# tap already has the same one, it changes nothing.
#
# usage: push-formula.sh <formula file> <version>
#
# HOMEBREW_TAP_TOKEN is a token that can write to the tap. git asks for it
# through a credential helper that reads the environment, so it is in no
# command, URL or file. TAP_URL names another tap, for the tests.
set -euo pipefail

if [ $# -ne 2 ]; then
	echo "usage: push-formula.sh <formula file> <version>" >&2
	exit 2
fi
formula="$1"
version="$2"
: "${HOMEBREW_TAP_TOKEN:?is not set}"
url="${TAP_URL:-https://github.com/mayusuk/homebrew-tap.git}"

work="$(mktemp -d "${TMPDIR:-/tmp}/focus.XXXXXX")"
trap 'rm -rf "$work"' EXIT
tap="$work/tap"

# The empty helper first drops the machine's own, which could answer instead.
# shellcheck disable=SC2016 # the helper expands the token, not this script
with_token=(-c credential.helper= -c 'credential.helper=!f() { echo username=x-access-token; echo "password=$HOMEBREW_TAP_TOKEN"; }; f')
export GIT_TERMINAL_PROMPT=0

git "${with_token[@]}" clone --quiet "$url" "$tap"

# Homebrew reads formulae from Formula/ alone once that folder exists.
if [ ! -d "$tap/Formula" ] && grep -qsE '^class .*< *Formula' "$tap"/*.rb; then
	echo "push-formula.sh: the tap has formulae at its root, which Homebrew would no longer find beside a Formula folder. Move them to Formula/ in the tap, then run this job again." >&2
	exit 1
fi

mkdir -p "$tap/Formula"
cp "$formula" "$tap/Formula/focus.rb"
git -C "$tap" add Formula/focus.rb
if git -C "$tap" diff --cached --quiet; then
	echo "The tap already has this formula."
	exit 0
fi
git -C "$tap" -c user.name="github-actions[bot]" \
	-c user.email="41898282+github-actions[bot]@users.noreply.github.com" \
	commit --quiet -m "focus $version"
git -C "$tap" "${with_token[@]}" push --quiet origin HEAD
echo "Put focus $version in the tap."
