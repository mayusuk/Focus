# Test data for spike R4

| File | What it is | Source |
| --- | --- | --- |
| `lsappinfo-front.txt` | Output of `lsappinfo front` | Recorded on macOS 26.6.2 (25G83), 2026-12-17, with Terminal.app in front |
| `lsappinfo-info-terminal.txt` | Output of `lsappinfo info -only bundleid -only name -only pid <ASN>` for that ASN | Recorded at the same time |

The osascript replies used by `probe_test.go` (iTerm2's `unique id` and `tty`, Terminal.app's `tty`, and the `-1743` Automation error) are written inline in the test. They follow the documented formats but were **not** recorded, because the sandbox the spike was written in blocks Apple Events. The live test (`FOCUS_SPIKE_LIVE=1`) runs the real scripts and logs their replies; if a reply differs from the inline one, update the test.
