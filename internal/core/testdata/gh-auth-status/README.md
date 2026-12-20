# gh auth status test data

What `gh auth status --hostname github.com` prints, for `../../doctor_test.go`. gh 2.40 and later print it on stdout; older versions on stderr. It exits 1 when the login is missing or broken.

| File | Exit | What it stands for |
| --- | --- | --- |
| `with_read_project.txt` | 0 | A login whose token has `read:project`. |
| `without_read_project.txt` | 0 | A login whose token lacks it. |
| `no_scopes_line.txt` | 0 | A GitHub App's token in `GH_TOKEN`: gh prints no `Token scopes:` line, so `focus doctor` asks a probe query. |
| `two_accounts.txt` | 0 | Two accounts; the active one is second, and has `project`, which includes `read:project`. |
| `old_format.txt` | 0 | The form before gh 2.40: `as <name>`, and scopes without quotes. |
| `not_logged_in.txt` | 1 | No login. |
| `token_invalid.txt` | 1 | A stored token that was revoked. |

`no_scopes_line.txt` follows a live run of gh 2.86.0 with a GitHub App token, with the token taken out. The others are hand-written from gh's source, like `internal/ghcli/testdata`.
