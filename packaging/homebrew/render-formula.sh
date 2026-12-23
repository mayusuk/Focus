#!/usr/bin/env bash
# Prints the Homebrew formula for one release, from focus.rb.tmpl.
#
# usage: render-formula.sh [--license-file FILE] <tag> <url> <sha256>
#        render-formula.sh --version <tag>
#
#   <tag>           v<major>.<minor>.<patch>, with an optional pre-release
#                   part: v1.2.3 or v1.2.3-rc.1. Any other is refused.
#   <url>           where Homebrew downloads the source archive from.
#   <sha256>        the archive's checksum.
#   --license-file  the licence the formula names (default: the repository's
#                   LICENSE). Without that file the formula has no license line.
#   --version       only checks the tag, and prints its version, without the v.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

usage="usage: render-formula.sh [--license-file FILE] <tag> <url> <sha256>
       render-formula.sh --version <tag>"

fail() {
	echo "render-formula.sh: $*" >&2
	exit 1
}

# version_of prints the version a tag names, and refuses a tag that names none.
version_of() {
	local number='(0|[1-9][0-9]*)'
	local tag_form="^v$number\.$number\.$number(-[0-9A-Za-z]+([.-][0-9A-Za-z]+)*)?\$"
	[[ "$1" =~ $tag_form ]] ||
		fail "\"$1\" is not a release tag: it must be v<major>.<minor>.<patch>, with an optional pre-release part, such as v1.2.3 or v1.2.3-rc.1"
	echo "${1#v}"
}

# license_of prints the SPDX identifier of a licence file, which is what
# Homebrew wants: the one the file names itself, or that of a text known here.
license_of() {
	local id
	id="$(sed -nE 's/.*SPDX-License-Identifier:[[:space:]]*([A-Za-z0-9.+-]+)[[:space:]]*$/\1/p' "$1" | head -n 1)"
	if [ -n "$id" ]; then
		echo "$id"
	elif grep -q 'Permission is hereby granted, free of charge' "$1" && grep -q 'MIT License' "$1"; then
		echo "MIT"
	elif grep -q 'Apache License' "$1" && grep -q 'Version 2\.0, January 2004' "$1"; then
		echo "Apache-2.0"
	else
		fail "can't tell which licence $1 is: add a line \"SPDX-License-Identifier: <id>\" to it, with its identifier from https://spdx.org/licenses"
	fi
}

license_file="$here/../../LICENSE"
case "${1:-}" in
--version)
	[ $# -eq 2 ] || { echo "$usage" >&2; exit 2; }
	version_of "$2"
	exit
	;;
--license-file)
	[ $# -ge 2 ] || { echo "$usage" >&2; exit 2; }
	license_file="$2"
	shift 2
	;;
esac
[ $# -eq 3 ] || { echo "$usage" >&2; exit 2; }

version="$(version_of "$1")"
url="$2"
sha256="$3"
# Both go into Ruby strings, so nothing that ends one or starts code in it.
[[ "$url" =~ ^(https|file)://[A-Za-z0-9._~/%+@:-]+$ ]] || fail "\"$url\" is not an https or file URL"
[[ "$sha256" =~ ^[0-9a-f]{64}$ ]] || fail "\"$sha256\" is not a SHA-256 checksum"
license=""
if [ -f "$license_file" ]; then
	license="$(license_of "$license_file")"
fi

while IFS= read -r line; do
	if [[ "$line" == *@LICENSE@* && -z "$license" ]]; then
		continue
	fi
	line="${line//@URL@/$url}"
	line="${line//@VERSION@/$version}"
	line="${line//@SHA256@/$sha256}"
	line="${line//@LICENSE@/$license}"
	printf '%s\n' "$line"
done <"$here/focus.rb.tmpl"
