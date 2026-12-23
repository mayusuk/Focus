# Releasing Focus

A pushed version tag releases Focus. The workflow `release.yml` checks the tag, makes the GitHub release with a source archive, and puts the Homebrew formula in the tap `mayusuk/homebrew-tap`, from which `brew install mayusuk/tap/focus` builds it.

Only the owner can do the steps here: the set-up, the tag, and taking a release back.

## Set up once

1. **Copy the workflows,** in a commit of their own:

   ```sh
   mkdir -p .github/workflows
   cp packaging/workflows/release.yml packaging/workflows/formula.yml .github/workflows/
   git add .github/workflows
   git commit -m "Add the release and formula workflows"
   ```

   agent-loop's app may not push files under `.github/workflows/`, so they wait in `packaging/workflows/`. **Until you copy them, a pushed tag releases nothing, and CI doesn't install the formula.** Keep both copies: a unit test fails when they differ, so a later change to one goes into the other too.

2. **Make the tap,** a public repository `mayusuk/homebrew-tap` with a README, if it isn't there yet. If it already has formulae at its root, move them to a folder `Formula/` before the first release. Homebrew reads only that folder once it exists, so the release refuses to add it beside formulae at the root.

3. **Add the tap's token.** Make a [fine-grained personal access token](https://github.com/settings/personal-access-tokens) for the repository `mayusuk/homebrew-tap` only, with Contents: read and write. Save it as the Actions secret `HOMEBREW_TAP_TOKEN` of `mayusuk/Focus`:

   ```sh
   gh secret set HOMEBREW_TAP_TOKEN --repo mayusuk/Focus
   ```

   Without the secret the release still works, and you copy the formula over by hand (below). When the token expires, the release fails at the step "Put the formula in the tap": renew it and run the failed job again.

4. **Choose a licence** and add it as `LICENSE`. The repository is public without one, so nobody else has permission to use the code. The formula names the licence from then on. The script knows the texts of MIT and Apache 2.0; for another, add a line `SPDX-License-Identifier: <id>` to the file, with its [identifier](https://spdx.org/licenses). A unit test fails when the script can't tell which licence it is.

## Release

1. Check that CI passed on the commit of `main` you want to release.
2. Choose the version: `v<major>.<minor>.<patch>`, or with a pre-release part, such as `v1.0.0-rc.1`. Name a pre-release `alpha`, `beta` or `rc`: Homebrew sorts those before the version itself, but not other words, and then doesn't offer the upgrade.
3. Tag the commit and push the tag:

   ```sh
   git fetch origin
   git tag -a v0.9.0 -m "Focus 0.9.0" origin/main
   git push origin v0.9.0
   ```

The workflow then:

- refuses a tag that isn't such a version, or whose commit isn't on `main`;
- runs `scripts/check.sh --unit`;
- makes the release, as a draft until it has generated notes, `focus-<version>.tar.gz` and its `.sha256`;
- commits `Formula/focus.rb` to the tap.

A pre-release goes to the tap too, where it replaces the version before it: `brew upgrade` then gives it to everyone who installed Focus.

**Without `HOMEBREW_TAP_TOKEN`** the workflow attaches `focus.rb` to the release and says so in its summary. Copy that file to `Formula/focus.rb` in the tap, and push.

**When a run fails half-way,** run its failed jobs again: `gh run rerun <run id> --failed`. It does what is missing, and keeps an archive that was already uploaded. Don't run an old release's job again after a newer one, since that puts the old formula back in the tap.

## Check the release

1. `gh release view v0.9.0` shows the archive and its checksum, and it isn't a draft.
2. Install it, or `brew update && brew upgrade focus` if you have it from Homebrew already:

   ```sh
   brew install mayusuk/tap/focus
   focus --version              # focus 0.9.0
   brew test mayusuk/tap/focus
   focus doctor
   ```

To try the formula before a release, `packaging/homebrew/check-install.sh` installs it from a throwaway tap, against the commit checked out, and takes it away again. The tools it depends on, Go among them, stay installed. CI's job "install the formula" runs the same.

## Take a bad release back

1. Take it out of the tap first, so nobody else installs it. In a clone of `mayusuk/homebrew-tap`, `git revert` the commit `focus <version>` and push. For the first release that removes the formula.
2. Tell people not to use it: `gh release edit v0.9.0 --prerelease --notes "Don't use this version: <why>."`
3. Fix the fault on `main` and release a **new version**. Homebrew offers an upgrade only to a higher one, so whoever installed the bad version gets the fix that way.

Leave the bad release's archive and tag in place. Never move the tag or replace the archive: Homebrew checks the archive against the checksum in the formula, so an install from the old formula would fail. The workflow refuses it as well.

If the release must go altogether, such as after a secret got into it, delete it with its tag: `gh release delete v0.9.0 --cleanup-tag`. Then revoke the secret, since others may have a copy, and don't use that version again.
