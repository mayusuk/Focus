#!/bin/sh
# Prepares the R1 manual check (FINDINGS.md) in a throwaway directory.
#
# It builds the hook into $FOCUS_SPIKE_DIR/bin and makes a throwaway
# CODEX_HOME with the spike's hooks.json in it. It writes nothing outside
# $FOCUS_SPIKE_DIR: never ~/.claude/settings.json or ~/.codex/hooks.json.
#
# Usage: sh spikes/r1-permission-hold/setup.sh
# then paste the two export lines it prints into each terminal you use.
set -eu

spike_src="$(cd "$(dirname "$0")" && pwd)"
FOCUS_SPIKE_DIR="${FOCUS_SPIKE_DIR:-${TMPDIR:-/tmp}/focus-r1-spike}"
FOCUS_SPIKE_BIN="$FOCUS_SPIKE_DIR/bin/r1-permission-hold"

mkdir -p "$FOCUS_SPIKE_DIR/bin" "$FOCUS_SPIKE_DIR/codex-home"
(cd "$spike_src" && go build -o "$FOCUS_SPIKE_BIN" .)
cp "$spike_src/settings/codex-hooks.json" "$FOCUS_SPIKE_DIR/codex-home/hooks.json"

cat <<EOF
Paste these into every terminal for the check (agent and answer terminals):
  export FOCUS_SPIKE_DIR="$FOCUS_SPIKE_DIR"
  export FOCUS_SPIKE_BIN="$FOCUS_SPIKE_BIN"

Claude Code, with the spike's hook layered on for this run only:
  claude --settings "$spike_src/settings/claude-settings.json"

Codex, with a throwaway CODEX_HOME (log in once inside it, then trust the hook in /hooks):
  CODEX_HOME="$FOCUS_SPIKE_DIR/codex-home" codex login
  CODEX_HOME="$FOCUS_SPIKE_DIR/codex-home" codex

Answer from another terminal:
  "\$FOCUS_SPIKE_BIN" pending
  "\$FOCUS_SPIKE_BIN" answer <request|session> allow|deny|release [note]
  tail -f "\$FOCUS_SPIKE_DIR/hook.log"

Clean up afterwards: rm -rf "$FOCUS_SPIKE_DIR"
EOF
