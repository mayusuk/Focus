# Recorded PermissionRequest payloads

| File | Agent | Source |
| --- | --- | --- |
| `claude-permission-request.json` | Claude Code | The PermissionRequest input example in the Claude Code hooks reference (code.claude.com/docs/en/hooks.md), with the paths filled in |
| `claude-permission-request-write.json` | Claude Code | Built from the same reference for the Write tool, to cover a non-Bash summary |
| `codex-permission-request.json` | Codex | Built by hand from the Codex hook input fields (session_id, turn_id, transcript_path, cwd, hook_event_name, model, tool_name, tool_input). **Not captured from a live Codex**: see FINDINGS.md |
| `malformed-*.json` | none | Broken inputs for the error path |

None of these was captured from a live agent where the spike was built: Claude
Code could not sign in inside the build sandbox, the installed Codex (0.116,
below 0.124) did not start, and the Codex docs site was not reachable.
FINDINGS.md says so too, and its manual check captures real ones.

## Capturing real payloads

The hook saves every payload it receives, before parsing it, under
`$FOCUS_SPIKE_DIR/captured/<agent>-<unix nanoseconds>.json`. After the manual
check in FINDINGS.md, copy one file per agent here, scrub private paths, and
replace the hand-built samples:

```sh
ls "$FOCUS_SPIKE_DIR"/captured/
cp "$FOCUS_SPIKE_DIR"/captured/claude-<n>.json spikes/r1-permission-hold/testdata/claude-permission-request.json
cp "$FOCUS_SPIKE_DIR"/captured/codex-<n>.json  spikes/r1-permission-hold/testdata/codex-permission-request.json
go test ./spikes/r1-permission-hold/
```

The tests check the session ID and tool of each sample, so update the
expected values in `agents_test.go` when you swap a sample in.
