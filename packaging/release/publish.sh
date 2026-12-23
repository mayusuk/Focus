#!/usr/bin/env bash
# Publishes the GitHub release of the commit checked out: generated notes, the
# source archive and its checksum. The release stays a draft until it has both.
#
# usage: publish.sh <tag> <folder>
#
# It leaves the released archive and its checksum in <folder>. Run again for a
# tag that failed half-way, it does what is still missing. It never replaces an
# archive that was uploaded: it downloads that one, and refuses to go on when
# the archive was made from another commit, as after a tag was moved.
#
# gh needs GH_TOKEN and GH_REPO.
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

if [ $# -ne 2 ]; then
	echo "usage: publish.sh <tag> <folder>" >&2
	exit 2
fi
tag="$1"
dir="$2"
version="$("$here/../homebrew/render-formula.sh" --version "$tag")"
archive="focus-$version.tar.gz"
checksum="$archive.sha256"
mkdir -p "$dir"

# read_release sets release to a line "draft <true|false>" and a line
# "asset <state> <name>" for each file, or to nothing when there is none.
read_release() {
	local errors="$dir/gh-errors"
	if ! release="$(gh release view "$tag" --json isDraft,assets \
		--jq '"draft \(.isDraft)", (.assets[] | "asset \(.state) \(.name)")' 2>"$errors")"; then
		if ! grep -q 'release not found' "$errors"; then
			cat "$errors" >&2
			exit 1
		fi
		release=""
	fi
	rm -f "$errors"
}

has() { grep -qxF "$1" <<<"$release"; }

# fetch_or_drop downloads a file of the release into dir, and fails when the
# release doesn't have it. An upload that was cut off leaves a file nobody can
# download, which would refuse the next upload, so that goes. It runs as a
# condition, where set -e doesn't count, so each command exits by itself.
fetch_or_drop() {
	if has "asset uploaded $1"; then
		gh release download "$tag" --pattern "$1" --dir "$dir" --clobber || exit 1
		return 0
	fi
	if grep -qE "^asset [a-z]+ ${1//./\\.}\$" <<<"$release"; then
		gh release delete-asset "$tag" "$1" --yes || exit 1
	fi
	return 1
}

read_release
if [ -z "$release" ]; then
	prerelease=()
	if [[ "$version" == *-* ]]; then
		prerelease=(--prerelease)
	fi
	gh release create "$tag" --verify-tag --draft --title "$tag" --generate-notes ${prerelease[@]+"${prerelease[@]}"}
	release="draft true"
fi

if fetch_or_drop "$archive"; then
	# git archive writes the commit's ID into the archive.
	made_from="$(gunzip -c "$dir/$archive" | git get-tar-commit-id || true)"
	if [ "$made_from" != "$(git rev-parse HEAD)" ]; then
		echo "publish.sh: $archive is already released, from commit ${made_from:-unknown}, not from this one, $(git rev-parse HEAD). A released archive is never replaced: release this commit under a new version." >&2
		exit 1
	fi
	echo "Kept the archive already uploaded."
else
	git archive --format=tar.gz --prefix="focus-$version/" -o "$dir/$archive" HEAD
	gh release upload "$tag" "$dir/$archive"
fi

(cd "$dir" && shasum -a 256 "$archive" >"$checksum.new")
if fetch_or_drop "$checksum"; then
	if ! cmp -s "$dir/$checksum" "$dir/$checksum.new"; then
		echo "publish.sh: the released $checksum doesn't match the released $archive. Look at the release before you go on." >&2
		exit 1
	fi
	rm "$dir/$checksum.new"
else
	mv "$dir/$checksum.new" "$dir/$checksum"
	gh release upload "$tag" "$dir/$checksum"
fi

if has "draft true"; then
	gh release edit "$tag" --draft=false
fi
echo "Released $tag."
