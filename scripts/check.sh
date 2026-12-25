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

# annotate_failures turns a failed go test's output into GitHub Actions error
# annotations, at most 10 of up to 40 lines each. Annotations can be read
# through the API (gh api repos/<owner>/<repo>/check-runs/<job id>/annotations),
# where a job's log may not be: a sandboxed agent-loop run can reach
# api.github.com but not the hosts that store the logs.
annotate_failures() {
	local log="$1" chunk="" n=0 count=0 line
	flush() {
		[ -z "$chunk" ] && return 0
		count=$((count + 1))
		chunk="${chunk//'%'/%25}"
		chunk="${chunk//$'\r'/%0D}"
		chunk="${chunk//$'\n'/%0A}"
		echo "::error title=go test failed (part $count)::$chunk"
		chunk=""
		n=0
	}
	# Passing packages and download notes say nothing about the failure.
	while IFS= read -r line; do
		chunk+="$line"$'\n'
		n=$((n + 1))
		if [ "$n" -ge 40 ]; then
			flush
			[ "$count" -ge 10 ] && return 0
		fi
	done < <(grep -Ev $'^(ok  \t|\\?   \t|go: downloading )' "$log" | cut -c1-500)
	flush
}

# run_tests runs go test with the given arguments. In GitHub Actions it also
# reports a failure as annotations (annotate_failures).
run_tests() {
	if [ "${GITHUB_ACTIONS:-}" != "true" ]; then
		go test "$@"
		return
	fi
	local log status
	log="$(mktemp)"
	set +e
	go test "$@" 2>&1 | tee "$log"
	status=${PIPESTATUS[0]}
	set -e
	if [ "$status" -ne 0 ]; then
		annotate_failures "$log"
	fi
	rm -f "$log"
	return "$status"
}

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
# The end-to-end suite alone takes most of go test's default 10 minutes for a
# package.
run_tests ${tags[@]+"${tags[@]}"} -race -timeout 20m -count=1 ./...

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
		# go test's time limit covers all of a package's repeats together, and
		# the default 10 minutes is too short for the slowest packages (#188).
		run_tests ${tags[@]+"${tags[@]}"} -race -timeout 30m -count="$stress" "${pkgs[@]}"
	fi
fi
