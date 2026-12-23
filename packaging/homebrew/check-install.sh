#!/usr/bin/env bash
# Installs the formula with Homebrew from a throwaway local tap, against an
# archive of the commit checked out, and runs brew test. It takes the tap and
# Focus away again; the tools the formula depends on stay installed.
#
# usage: check-install.sh
set -euo pipefail
here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here/../.."

# Homebrew would otherwise end the uninstall, and now and then an install, by
# removing every formula that was installed only as a dependency and that
# nothing needs any more, also those that have nothing to do with Focus.
export HOMEBREW_NO_AUTOREMOVE=1

tag="v0.0.1-rc.1"
tap="focus-check/local"
version="$("$here/render-formula.sh" --version "$tag")"

if [ -n "$(brew list --formula --versions focus 2>/dev/null)" ]; then
	echo "check-install.sh: Homebrew already has a focus here, which this check would replace and remove: brew uninstall focus first" >&2
	exit 1
fi

work="$(mktemp -d "${TMPDIR:-/tmp}/focus.XXXXXX")"
cleanup() {
	brew uninstall --formula "$tap/focus" >/dev/null 2>&1 || true
	brew untrust --formula "$tap/focus" >/dev/null 2>&1 || true
	brew untap "$tap" >/dev/null 2>&1 || true
	rm -rf "$work"
}
trap cleanup EXIT

archive="$work/focus-$version.tar.gz"
git archive --format=tar.gz --prefix="focus-$version/" -o "$archive" HEAD
sha256="$(shasum -a 256 "$archive" | cut -d ' ' -f 1)"

brew tap-new --no-git "$tap"
formula="$(brew --repository "$tap")/Formula/focus.rb"
"$here/render-formula.sh" "$tag" "file://$archive" "$sha256" >"$formula"

brew install --formula "$tap/focus"
brew test "$tap/focus"
"$(brew --prefix)/bin/focus" --version
