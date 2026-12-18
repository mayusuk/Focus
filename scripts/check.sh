#!/usr/bin/env bash
# Runs the checks CI runs. .github/workflows/ci.yml calls this script, so a
# local pass means what a CI pass means.
#
# usage: scripts/check.sh [--stress N]
#
#   --stress N  then runs the tests of every package changed since the branch
#               left main N more times, to catch a flaky test before it
#               reaches main. CHECK_BASE names the base (default origin/main).
set -euo pipefail
cd "$(dirname "$0")/.."

stress=0
while [ $# -gt 0 ]; do
	case "$1" in
	--stress)
		stress="${2:?--stress needs a count}"
		shift 2
		;;
	*)
		echo "usage: scripts/check.sh [--stress N]" >&2
		exit 2
		;;
	esac
done

# The tmux and pty tests skip themselves when they can't run, except when CI
# is set, where a skip would hide a broken test. Run as CI does, so they fail
# here too instead of passing by skipping.
export CI="${CI:-1}"
if ! command -v tmux >/dev/null 2>&1; then
	echo "tmux is not on PATH, and the integration tests need it: brew install tmux" >&2
	exit 1
fi

echo "== gofmt"
unformatted="$(gofmt -l .)"
if [ -n "$unformatted" ]; then
	echo "These files need gofmt:"
	echo "$unformatted"
	exit 1
fi

echo "== go vet"
go vet ./...

echo "== go build"
go build ./...

echo "== go test"
go test -race -count=1 ./...

if [ "$stress" -gt 0 ]; then
	base="${CHECK_BASE:-origin/main}"
	fork="$(git merge-base "$base" HEAD)"
	# Committed, uncommitted and new Go files since the fork, in packages that still exist.
	pkgs=()
	while IFS= read -r dir; do
		[ -d "$dir" ] && pkgs+=("./$dir")
	done < <({
		git diff --name-only "$fork" -- '*.go'
		git ls-files --others --exclude-standard -- '*.go'
	} | xargs -n1 dirname | sort -u)

	if [ ${#pkgs[@]} -eq 0 ]; then
		echo "== stress: no Go package changed since $base"
	else
		echo "== stress: ${pkgs[*]}, $stress runs each"
		go test -race -count="$stress" "${pkgs[@]}"
	fi
fi
