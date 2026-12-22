# Test data for internal/terminal

| File | What it is | Source |
| --- | --- | --- |
| `lsappinfo-front.txt` | Output of `lsappinfo front` | Recorded on macOS 26.6.2, 2026-12-17, with Terminal.app in front (spike R4), and the same again on 2026-12-21 |
| `lsappinfo-info-terminal.txt` | Output of `lsappinfo info -only bundleid -only name -only pid <ASN>` for that ASN | Recorded at the same times |
| `lsappinfo-info-iterm2.txt` | The same for iTerm2 in front | Written in the recorded format; the sandbox this was built in allowed only `lsappinfo front` and `info` on the front app |
| `lsappinfo-info-other.txt` | The same for another app (Safari) in front | Written in the recorded format |
| `lsappinfo-info-loginwindow.txt` | The same while the screen is locked, when `com.apple.loginwindow` is in front (spike R4) | Written in the recorded format |

The osascript replies in `front_test.go` (iTerm2's unique ID and tty, Terminal.app's tty, and the `-1743` error) follow the scripts' documented formats; the live test (`FOCUS_LIVE=1`) runs the real scripts.
