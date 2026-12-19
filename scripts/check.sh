#!/usr/bin/env bash
# Runs the checks CI runs. .github/workflows/ci.yml calls this script, so a
# local pass means what a CI pass means.
#
# usage: scripts/check.sh [--unit] [--stress N]
#
#   --unit      leaves out the integration tests, which drive real tmux on
#               pseudo-terminals. Use it where they can't run, such as an
#               agent-loop run: Claude Code's sandbox denies pseudo-terminals
#               and Unix sockets. CI still runs them on every pull request.
#   --stress N  then runs the tests of every package changed since the branch
#               left main N more times, to catch a flaky test before it
#               reaches main. CHECK_BASE names the base (default origin/main).
set -euo pipefail
cd "$(dirname "$0")/.."

usage="usage: scripts/check.sh [--unit] [--stress N]"
unit=0
stress=0
while [ $# -gt 0 ]; do
	case "$1" in
	--unit)
		unit=1
		shift
		;;
	--stress)
		stress="${2:?--stress needs a count}"
		shift 2
		;;
	*)
		echo "$usage" >&2
		exit 2
		;;
	esac
done

# Built with -tags integration, the tmux and pseudo-terminal tests run, and
# fail rather than skip when tmux or a pseudo-terminal is missing.
tags=(-tags integration)
if [ "$unit" -eq 1 ]; then
	tags=()
	echo "NOTE: --unit leaves out the integration tests (real tmux on pseudo-terminals)."
	echo "      They skip below; CI runs them. Without --unit they run here too."
elif ! command -v tmux >/dev/null 2>&1; then
	echo "tmux is not on PATH, and the integration tests need it: brew install tmux" >&2
	echo "(Or run scripts/check.sh --unit to leave them out, as in a sandboxed agent run.)" >&2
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
go vet ${tags[@]+"${tags[@]}"} ./...

echo "== go build"
go build ./...

# Focus cross-compiles as one binary, so nothing may need cgo: the SQLite
# driver is the pure-Go modernc.org/sqlite (plans/phase-1-core-loop/plan.md).
echo "== go build without cgo"
CGO_ENABLED=0 go build ./...

echo "== go test"
go test ${tags[@]+"${tags[@]}"} -race -count=1 ./...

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
		go test ${tags[@]+"${tags[@]}"} -race -count="$stress" "${pkgs[@]}"
	fi
fi
