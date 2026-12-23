# Release Focus from a version tag, with a Homebrew formula that also installs tmux and terminal-notifier

Part of plan `phase-4-could-stories-and-release`. Source: `specs/001-focus-v1/plan.md`, Technical context (Distribution, Platforms), R10, Delivery phases (Phase 4); `specs/001-focus-v1/spec.md`, J0.1, SC-008. Plan decision 20.

## What it builds on

`main.version` is set with `-ldflags`, and `focus --version` prints it. Hooks name the focus binary by its path with symbolic links kept, so that Homebrew's `/opt/homebrew/bin/focus` survives an upgrade (Phase 1 plan, "A moved focus"). There is no release, tag, formula or licence yet.

## What to build

- **The formula's template,** in `packaging/homebrew/`: builds `./cmd/focus` from the release's source archive with the version set; depends on Go for the build, and on tmux, terminal-notifier and gh; macOS only; a `test` that runs `focus --version`; and caveats with the next steps (`focus doctor`, `focus hooks install`, then `focus`) and, for uninstalling, `focus hooks remove` first. It has a `license` line once the repository has a `LICENSE` file.
- **A script** that renders the formula for a version, a URL and a checksum, and refuses a tag that isn't `v<major>.<minor>.<patch>`, with an optional pre-release part. It runs the same locally and in CI.
- **A release workflow** in `.github/workflows/`, on a pushed `v*` tag: checks that the tag is on `main`, runs `scripts/check.sh --unit`, makes the source archive with `git archive`, creates the GitHub release with generated notes, the archive and its checksum, and renders the formula. With the secret `HOMEBREW_TAP_TOKEN` it commits the formula to `mayusuk/homebrew-tap`; without it, it attaches the formula to the release and says so in the job summary. A pre-release goes to the tap too, since the fresh-Mac check may need it. Give the job only the permissions it needs, and use the token only in the step that pushes. Don't change the CI job `test`: agent-loop waits for it by name.
- **Running it twice** for a tag that failed half-way finishes the job, and never replaces an archive already released.
- **`docs/releasing.md`:** the owner's one-time set-up (the tap, the secret, the licence), how to release, how to check it, and how to take a bad release back.
- **`README.md`:** installing with `brew install mayusuk/tap/focus`, with building from source as the other way; and updating and uninstalling.

Don't create the tap, a tag, a release or a secret: those are the owner's.

## Acceptance criteria

- [ ] Unit tests of the script: a good version, a pre-release, bad tags, and with and without `LICENSE`. The rendered formula is valid Ruby (`ruby -c`), and matches a golden file.
- [ ] CI installs the rendered formula from a throwaway local tap, against an archive made from the commit under test, and runs `brew test`. If that would push the `test` job past its time limit, it is a job of its own that runs when `packaging/` or the release workflow changes.
- [ ] A binary built the formula's way prints its version, and a plain `go install` still prints `dev`.
- [ ] After a simulated upgrade, where the target of the `bin` symbolic link changes, `focus doctor` finds the hooks still in place.
- [ ] The workflow never prints the token, and doesn't run on a pull request.
- [ ] `docs/releasing.md` names every step only the owner can do.
- [ ] If the workflow file couldn't be pushed for want of permission, the pull request says so and carries its text.
- [ ] `scripts/check.sh --unit` passes, and CI's `test` job passes.
